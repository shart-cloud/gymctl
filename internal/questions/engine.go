package questions

import (
	"fmt"
	"hash/fnv"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"gymctl/internal/exam"
	"gymctl/internal/scenario"
	"gymctl/internal/statefile"
)

const StateFilename = "tutor-state.yaml"

// LoadFromDirs scans each questionsDir for *.yaml / *.yml QuestionBank files.
func LoadFromDirs(dirs []string) ([]Question, error) {
	var all []Question
	seen := map[string]bool{}

	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
		yml, _ := filepath.Glob(filepath.Join(dir, "*.yml"))
		matches = append(matches, yml...)
		sort.Strings(matches)

		for _, path := range matches {
			bank, err := LoadBankFile(path)
			if err != nil {
				return nil, err
			}
			for _, q := range bank.Questions {
				if strings.TrimSpace(q.ID) == "" || seen[q.ID] {
					continue
				}
				seen[q.ID] = true
				if q.Track == "" {
					q.Track = bank.Metadata.Track
				}
				if q.Type == "" {
					if len(q.Choices) > 0 {
						q.Type = TypeMCQ
					} else {
						q.Type = TypeViva
					}
				}
				q.Source = path
				all = append(all, q)
			}
		}
	}
	return all, nil
}

func LoadBankFile(path string) (*BankFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var bank BankFile
	if err := yaml.Unmarshal(data, &bank); err != nil {
		return nil, fmt.Errorf("parse question bank %s: %w", path, err)
	}
	return &bank, nil
}

// Select chooses up to opts.Count questions stochastically (reproducible via Seed),
// prioritizing exact exercise matches when opts.Exercise is provided.
func Select(pool []Question, opts SelectOptions) []Question {
	count := opts.Count
	if count <= 0 {
		count = 3
	}
	seed := opts.Seed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}

	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if mode == "" {
		mode = "mixed"
	}

	var exactExercise []Question
	var trackMatches []Question
	var fallback []Question

	for _, q := range pool {
		if !matchesMode(q.Type, mode) || !matchesFilters(q, opts) {
			continue
		}
		if opts.Exercise != "" && strings.EqualFold(q.Exercise, opts.Exercise) {
			exactExercise = append(exactExercise, q)
			continue
		}
		if opts.Track != "" && strings.EqualFold(q.Track, opts.Track) {
			trackMatches = append(trackMatches, q)
			continue
		}
		if opts.Track == "" && opts.Exercise == "" {
			fallback = append(fallback, q)
		}
	}

	r := rand.New(rand.NewSource(seed))
	shuffle := func(s []Question) {
		r.Shuffle(len(s), func(i, j int) { s[i], s[j] = s[j], s[i] })
	}
	shuffle(exactExercise)
	shuffle(trackMatches)
	shuffle(fallback)

	var out []Question
	appendUpTo := func(src []Question) {
		for _, q := range src {
			if len(out) >= count {
				return
			}
			out = append(out, q)
		}
	}
	appendUpTo(exactExercise)
	appendUpTo(trackMatches)
	appendUpTo(fallback)
	return out
}

// SynthesizeFromExercise builds stochastic viva & counterfactual questions when
// a pack doesn't yet have hand-authored questions for an exercise.
func SynthesizeFromExercise(ex *scenario.Exercise) []Question {
	if ex == nil {
		return nil
	}
	return []Question{
		{
			ID:        "synth-viva-" + ex.Metadata.Name,
			Type:      TypeViva,
			Track:     ex.Metadata.Track,
			Objective: ex.Metadata.GXObjective,
			Exercise:  ex.Metadata.Name,
			Prompt:    fmt.Sprintf("Walk through your investigation method for %q (%s): which single signal or command most reliably separated the root cause from background noise, and why?", ex.Metadata.DisplayTitle(), ex.Metadata.Name),
			Rubric: []string{
				"Names a concrete tool, filter, or command relevant to the exercise",
				"Explains why that signal distinguishes the target condition from normal activity",
				"Demonstrates conceptual understanding rather than guesswork",
			},
		},
		{
			ID:        "synth-twist-" + ex.Metadata.Name,
			Type:      TypeCounterfactual,
			Track:     ex.Metadata.Track,
			Objective: ex.Metadata.GXObjective,
			Exercise:  ex.Metadata.Name,
			Prompt:    fmt.Sprintf("Counterfactual twist for %q: suppose one key observable from this scenario changed (e.g., port, IP, label, or encoding rotated). How would your detection or remediation break, and how would you harden it?", ex.Metadata.DisplayTitle()),
			Rubric: []string{
				"Identifies a brittle assumption in a naive solution",
				"Proposes a more resilient behavioral, structural, or invariant-based check",
			},
		},
	}
}

// SynthesizeFromExam builds objective-grounded viva prompts from an exam.yaml.
func SynthesizeFromExam(def exam.Definition) []Question {
	var out []Question
	for _, domain := range def.Domains {
		for _, obj := range domain.Objectives {
			title := strings.TrimSpace(obj.Title)
			if title == "" {
				title = obj.Text
			}
			out = append(out, Question{
				ID:        fmt.Sprintf("synth-%s-%s", def.ID, obj.ID),
				Type:      TypeViva,
				Track:     def.ID,
				Objective: obj.ID,
				Prompt:    fmt.Sprintf("[%s · %s] Under exam time pressure, what is your concrete command-line workflow to: %s? Call out one common pitfall to avoid.", domain.Name, obj.ID, title),
				Rubric: []string{
					"Gives an actionable, concrete tool/command workflow",
					"Correctly addresses the objective without hand-waving",
					"Identifies a realistic edge case or pitfall",
				},
			})
		}
	}
	return out
}

// GradeDeterministic grades MCQ and deterministic short_answer questions locally.
// An MCQ accepts the choice letter or the choice text. Short answers ignore
// case and whitespace, so `ip.flags.rb==1` matches `ip.flags.rb == 1`.
func GradeDeterministic(q Question, userAnswer string) (passed bool, detail string) {
	got := normalizeAnswer(userAnswer)
	if got == "" {
		return false, "no answer provided"
	}

	switch q.Type {
	case TypeMCQ:
		want := strings.TrimSpace(q.Answer)
		if got == normalizeAnswer(want) {
			return true, "correct"
		}
		for _, c := range q.Choices {
			if got == normalizeAnswer(c.Text) {
				if strings.EqualFold(strings.TrimSpace(c.Key), want) {
					return true, "correct"
				}
				break
			}
		}
		return false, fmt.Sprintf("expected %s", strings.ToUpper(want))

	case TypeShortAnswer:
		if q.Answer != "" && got == normalizeAnswer(q.Answer) {
			return true, "correct"
		}
		for _, accepted := range q.Accept {
			if got == normalizeAnswer(accepted) {
				return true, "correct"
			}
		}
		return false, "answer did not match expected value"

	default:
		return false, "requires rubric evaluation"
	}
}

// Deterministic reports whether gymctl can grade the question without a rubric.
func (q Question) Deterministic() bool {
	return q.Type == TypeMCQ || q.Type == TypeShortAnswer
}

// CorrectAnswer is the answer to show once a deterministic question has been
// graded. It must never be sent before the learner has answered.
func (q Question) CorrectAnswer() string {
	want := strings.TrimSpace(q.Answer)
	if q.Type == TypeMCQ {
		for _, c := range q.Choices {
			if strings.EqualFold(strings.TrimSpace(c.Key), want) {
				return strings.ToUpper(want) + ": " + c.Text
			}
		}
		return strings.ToUpper(want)
	}
	if want == "" && len(q.Accept) > 0 {
		return strings.TrimSpace(q.Accept[0])
	}
	return want
}

func normalizeAnswer(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

// positionalChoiceRe finds wording that depends on the authored choice order.
var positionalChoiceRe = regexp.MustCompile(`(?i:\b(all|none|both|any|neither) of the (above|below)\b)|(?i:\b(options?|choices?|answers?)) [A-F]\b|\b[A-F] (and|or) [A-F]\b`)

// ShuffleChoices reorders an MCQ's choices, relabels them A, B, C... and moves
// the answer key with the correct choice. The same seed and question ID always
// give the same order. Questions whose wording refers to choice positions
// ("all of the above", "option B") keep their authored order.
func ShuffleChoices(q Question, seed int64) Question {
	if q.Type != TypeMCQ || len(q.Choices) < 2 || len(q.Choices) > 26 {
		return q
	}
	if positionalChoiceRe.MatchString(q.Explanation) {
		return q
	}
	correct := -1
	for i, c := range q.Choices {
		if positionalChoiceRe.MatchString(c.Text) {
			return q
		}
		if strings.EqualFold(strings.TrimSpace(c.Key), strings.TrimSpace(q.Answer)) {
			correct = i
		}
	}
	if correct < 0 {
		return q
	}

	h := fnv.New64a()
	_, _ = h.Write([]byte(q.ID))
	r := rand.New(rand.NewSource(seed ^ int64(h.Sum64())))
	order := r.Perm(len(q.Choices))
	choices := make([]Choice, len(order))
	for pos, from := range order {
		key := string(rune('A' + pos))
		choices[pos] = Choice{Key: key, Text: q.Choices[from].Text}
		if from == correct {
			q.Answer = key
		}
	}
	q.Choices = choices
	return q
}

// Describe lists the filter values the pool can satisfy. Objectives, types,
// difficulties and skills are limited to track when it is set and present.
func Describe(pool []Question, track string) Availability {
	tracks := map[string]bool{}
	for _, q := range pool {
		if q.Track != "" {
			tracks[strings.ToLower(q.Track)] = true
		}
	}
	scoped := track != "" && tracks[strings.ToLower(track)]
	objectives, types, difficulties, skills := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, q := range pool {
		if scoped && !strings.EqualFold(q.Track, track) {
			continue
		}
		types[string(q.Type)] = true
		if q.Objective != "" {
			objectives[q.Objective] = true
		}
		if q.Difficulty != "" {
			difficulties[strings.ToLower(q.Difficulty)] = true
		}
		if q.Skill != "" {
			skills[q.Skill] = true
		}
	}
	return Availability{
		Tracks:       sortedKeys(tracks),
		Objectives:   sortedKeys(objectives),
		Types:        sortedKeys(types),
		Difficulties: sortedKeys(difficulties),
		Skills:       sortedKeys(skills),
	}
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// MatchesObjective reports whether objective is want or lies in domain want,
// so "7" matches "7.2" but not "17.2".
func MatchesObjective(objective, want string) bool {
	objective, want = strings.TrimSpace(objective), strings.TrimSuffix(strings.TrimSpace(want), ".")
	if want == "" {
		return true
	}
	return strings.EqualFold(objective, want) || strings.HasPrefix(strings.ToLower(objective), strings.ToLower(want)+".")
}

func matchesFilters(q Question, opts SelectOptions) bool {
	if t := strings.TrimSpace(opts.Type); t != "" && !strings.EqualFold(string(q.Type), t) {
		return false
	}
	if d := strings.TrimSpace(opts.Difficulty); d != "" && !strings.EqualFold(q.Difficulty, d) {
		return false
	}
	if !MatchesObjective(q.Objective, opts.Objective) {
		return false
	}
	skill := strings.TrimSpace(opts.Skill)
	if skill == "" {
		return true
	}
	topics := append([]string{q.Skill}, q.Tags...)
	if q.Exercise != "" {
		topics = append(topics, opts.ExerciseTopics[q.Exercise]...)
	}
	for _, topic := range topics {
		if strings.EqualFold(strings.TrimSpace(topic), skill) {
			return true
		}
	}
	return false
}

func matchesMode(t QuestionType, mode string) bool {
	switch mode {
	case "", "mixed", "all":
		return true
	case "viva":
		return t == TypeViva || t == TypeCounterfactual
	default:
		return strings.EqualFold(string(t), mode)
	}
}

// LockTutorState takes the cross-process lock of the tutor state for one
// load-modify-save cycle and returns the function that releases it. The
// coach, the CLI and the MCP server all update the file. The lock is not
// reentrant.
func LockTutorState(gymDir string) (unlock func(), err error) {
	return statefile.Lock(filepath.Join(gymDir, StateFilename))
}

// UpdateTutorState runs one load-modify-save cycle under the state's lock.
// A fn that returns an error saves nothing.
func UpdateTutorState(gymDir string, fn func(*TutorStateFile) error) error {
	unlock, err := LockTutorState(gymDir)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := LoadTutorState(gymDir)
	if err != nil {
		return err
	}
	if err := fn(st); err != nil {
		return err
	}
	return SaveTutorState(gymDir, st)
}

func LoadTutorState(gymDir string) (*TutorStateFile, error) {
	path := filepath.Join(gymDir, StateFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &TutorStateFile{Version: 1, CoachTiers: map[string]int{}}, nil
		}
		return nil, fmt.Errorf("read tutor state: %w", err)
	}
	var st TutorStateFile
	if err := yaml.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse tutor state: %w", err)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.CoachTiers == nil {
		st.CoachTiers = map[string]int{}
	}
	return &st, nil
}

func SaveTutorState(gymDir string, st *TutorStateFile) error {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return fmt.Errorf("create gym dir: %w", err)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	data, err := yaml.Marshal(st)
	if err != nil {
		return fmt.Errorf("marshal tutor state: %w", err)
	}
	if err := statefile.WriteAtomic(filepath.Join(gymDir, StateFilename), data, 0o644); err != nil {
		return fmt.Errorf("write tutor state: %w", err)
	}
	return nil
}
