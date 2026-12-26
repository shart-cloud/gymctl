package cli

import (
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/scenario"
)

// examPlan is the question set for one exam run and the pace target of each
// question. PaceSeconds always sums to the exam duration.
type examPlan struct {
	Selected    []scenario.CatalogEntry
	PaceSeconds []int64
	// Target is the number of challenges asked for (--count, else the exam's
	// targetChallenges). Zero means the set was fitted to the duration by each
	// task's estimatedTime, for exams that publish no challenge count.
	Target int
	// Shortfall explains a set smaller than Target; empty otherwise.
	Shortfall string
}

// planExam picks the questions for an exam run.
//
// With a challenge target the exam has exactly that many questions when the
// pool allows: a real exam fixes the count and the clock, so a task's
// estimatedTime does not limit selection. It only weights the question's
// share of the clock (see examPaceTargets). Without a target the set is
// fitted to the duration by estimatedTime, as before.
func planExam(candidates []scenario.CatalogEntry, def internalexam.Definition, count, durationMinutes int, seed int64, domainBalanced bool) examPlan {
	target := count
	if target <= 0 {
		target = def.TargetChallenges
	}
	plan := examPlan{Target: target}
	if target > 0 {
		plan.Selected = selectExamChallenges(candidates, def, target, seed, domainBalanced)
	} else {
		plan.Selected = selectExamExercises(candidates, def, durationMinutes, seed, domainBalanced)
	}
	plan.PaceSeconds = examPaceTargets(plan.Selected, durationMinutes)
	if target > 0 && len(plan.Selected) < target {
		plan.Shortfall = fmt.Sprintf("only %d of the %d target challenges are available for %s; running %s at %s each on average",
			len(plan.Selected), target, def.ID, pluralCount(len(plan.Selected), "question"), averagePace(plan.PaceSeconds))
	}
	return plan
}

// selectExamChallenges picks up to target questions. Domain-balanced selection
// gives each domain a share of the target in proportion to its exam weight,
// passes a domain's unused share to the others when its pool runs out, and
// within a domain takes the exam's own track before crosswalked tracks. The
// same seed always gives the same questions in the same order.
func selectExamChallenges(candidates []scenario.CatalogEntry, def internalexam.Definition, target int, seed int64, domainBalanced bool) []scenario.CatalogEntry {
	pool := append([]scenario.CatalogEntry(nil), candidates...)
	sort.SliceStable(pool, func(i, j int) bool {
		return pool[i].Exercise.Metadata.Name < pool[j].Exercise.Metadata.Name
	})
	r := rand.New(rand.NewSource(seed))
	r.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })

	if !domainBalanced {
		return pool[:min(target, len(pool))]
	}

	domains := append([]string(nil), def.DomainOrder...)
	known := make(map[string]bool, len(domains))
	for _, d := range domains {
		known[d] = true
	}
	native := map[string][]scenario.CatalogEntry{}
	crosswalked := map[string][]scenario.CatalogEntry{}
	for _, entry := range pool {
		domain := classifyDomain(entry.Exercise, def)
		if !known[domain] {
			known[domain] = true
			domains = append(domains, domain)
		}
		if isCrosswalked(entry.Exercise, def) {
			crosswalked[domain] = append(crosswalked[domain], entry)
		} else {
			native[domain] = append(native[domain], entry)
		}
	}

	weights := make([]int, len(domains))
	capacity := make([]int, len(domains))
	for i, d := range domains {
		weights[i] = def.DomainWeights[d]
		capacity[i] = len(native[d]) + len(crosswalked[d])
	}
	// Ties between equally weighted domains fall to a seeded order, so the
	// extra question does not always land on the first domain listed.
	quotas := apportionByWeight(target, weights, capacity, r.Perm(len(domains)))

	selected := make([]scenario.CatalogEntry, 0, target)
	for i, d := range domains {
		bucket := append(append([]scenario.CatalogEntry(nil), native[d]...), crosswalked[d]...)
		selected = append(selected, bucket[:quotas[i]]...)
	}
	r.Shuffle(len(selected), func(i, j int) { selected[i], selected[j] = selected[j], selected[i] })
	return selected
}

// isCrosswalked reports whether the exercise reaches this exam through
// objectiveAliases rather than belonging to the exam's own track.
func isCrosswalked(ex *scenario.Exercise, def internalexam.Definition) bool {
	if ex == nil || strings.TrimSpace(ex.Metadata.GXObjective) == "" {
		return false
	}
	_, ok := def.AliasDomainID(ex.Metadata.Track, ex.Metadata.GXObjective)
	return ok
}

// apportionByWeight splits total seats across weighted groups, never giving a
// group more than its capacity. It hands out one seat at a time to the group
// with the highest weight/(2*seats+1) (the Sainte-Laguë method), so shares
// track the weights and a full group's remainder flows to the others.
// tieOrder ranks groups with equal quotients; lower rank wins.
func apportionByWeight(total int, weights, capacity, tieOrder []int) []int {
	seats := make([]int, len(weights))
	for range total {
		best := -1
		var bestNum, bestDen int
		for i := range weights {
			if seats[i] >= capacity[i] {
				continue
			}
			num, den := max(weights[i], 1), 2*seats[i]+1
			// Compare num/den with bestNum/bestDen without floats.
			switch {
			case best < 0, num*bestDen > bestNum*den:
			case num*bestDen == bestNum*den && tieOrder[i] < tieOrder[best]:
			default:
				continue
			}
			best, bestNum, bestDen = i, num, den
		}
		if best < 0 {
			break
		}
		seats[best]++
	}
	return seats
}

// examPaceTargets gives each question its share of the exam clock, in
// seconds, in proportion to its estimatedTime. The shares sum exactly to the
// duration: 25 tasks estimated at 20 minutes each get 9m36s apiece in a
// 240-minute exam, and a 40-minute task among them gets twice a 20-minute one.
func examPaceTargets(selected []scenario.CatalogEntry, durationMinutes int) []int64 {
	if len(selected) == 0 || durationMinutes <= 0 {
		return nil
	}
	total := int64(durationMinutes) * 60
	weights := make([]int64, len(selected))
	var sum int64
	for i, entry := range selected {
		weights[i] = int64(estimatedMinutes(entry.Exercise.Spec.EstimatedTime))
		sum += weights[i]
	}
	pace := make([]int64, len(selected))
	remainders := make([]int64, len(selected))
	var assigned int64
	for i, w := range weights {
		pace[i] = total * w / sum
		remainders[i] = total * w % sum
		assigned += pace[i]
	}
	// Largest remainders take the seconds lost to rounding down.
	order := make([]int, len(selected))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return remainders[order[a]] > remainders[order[b]] })
	for i := int64(0); i < total-assigned; i++ {
		pace[order[i]]++
	}
	return pace
}

func averagePace(pace []int64) string {
	if len(pace) == 0 {
		return "0s"
	}
	var sum int64
	for _, p := range pace {
		sum += p
	}
	return formatSecondsBrief(sum / int64(len(pace)))
}

// examDomainCounts counts the selected questions per exam domain.
func examDomainCounts(selected []scenario.CatalogEntry, def internalexam.Definition) map[string]int {
	counts := map[string]int{}
	for _, entry := range selected {
		counts[classifyDomain(entry.Exercise, def)]++
	}
	return counts
}

// examQuestionSeed derives a question's artifact seed from the exam seed.
func examQuestionSeed(seed int64, index int) int64 {
	qSeed := (seed + int64(index+1)*7919) % 999999999
	if qSeed <= 0 {
		qSeed = int64(index+1) * 101
	}
	return qSeed
}

func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// examDomainSpread renders the per-domain question counts in exam order.
func examDomainSpread(selected []scenario.CatalogEntry, def internalexam.Definition) string {
	counts := examDomainCounts(selected, def)
	parts := make([]string, 0, len(def.DomainOrder))
	for _, domain := range def.DomainOrder {
		parts = append(parts, fmt.Sprintf("%s %d", domain, counts[domain]))
	}
	return strings.Join(parts, " · ")
}

// examArchiveName is the directory, inside a question's workspace, that
// holds what was there before the exam session first opened the question.
// It is named after the session, so no exam ever reuses or replaces another's
// archive, and ordinary fresh attempts leave it alone (isWorkspaceArchive).
func examArchiveName(sessionID string) string {
	return workspacePreviousDir + "-" + sessionID
}

// setAsideForExam gives an exam question a clean workspace on its first
// visit. Everything the learner left there moves into the session's archive
// directory inside the same workspace; nothing is deleted and nothing already
// archived is overwritten, including the previous-attempt/ of ordinary
// practice. It returns the archive directory, or "" when there was nothing to
// set aside. Running it again finishes an interrupted move.
//
// A container or cluster workspace holds its running environment, so only
// the typed-answer file is set aside there.
func setAsideForExam(workDir string, ex *scenario.Exercise, sessionID string) (string, error) {
	if info, err := os.Stat(workDir); err != nil || !info.IsDir() {
		return "", nil
	}
	var names []string
	if ex.Spec.Environment.Type == "local" {
		entries, err := os.ReadDir(workDir)
		if err != nil {
			return "", fmt.Errorf("read workspace: %w", err)
		}
		for _, e := range entries {
			if e.Name() == workspaceArtifactsDir || e.Name() == workspaceQuestionFile || isWorkspaceArchive(e.Name()) {
				continue
			}
			names = append(names, e.Name())
		}
	} else if ex.Spec.Answers != nil {
		name := strings.TrimSpace(ex.Spec.Answers.File)
		if name == "" {
			name = "answer.txt"
		}
		if !filepath.IsAbs(name) {
			if _, err := os.Lstat(filepath.Join(workDir, name)); err == nil {
				names = append(names, filepath.Clean(name))
			}
		}
	}
	// No answer may be saved into a file that is being moved away.
	unlock, err := lockWorkspaceAnswers(workDir)
	if err != nil {
		return "", err
	}
	defer unlock()
	archive := filepath.Join(workDir, examArchiveName(sessionID))
	for _, name := range names {
		dst, err := unusedPath(filepath.Join(archive, name))
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", fmt.Errorf("create %s: %w", filepath.Dir(dst), err)
		}
		if err := os.Rename(filepath.Join(workDir, name), dst); err != nil {
			return "", fmt.Errorf("keep %s: %w", name, err)
		}
	}
	if info, err := os.Stat(archive); err != nil || !info.IsDir() {
		return "", nil
	}
	return archive, nil
}

// unusedPath returns path, or path with the first numeric suffix that names
// nothing, so a move into an archive can never replace a file kept earlier.
func unusedPath(path string) (string, error) {
	candidate := path
	for n := 1; ; n++ {
		_, err := os.Lstat(candidate)
		if os.IsNotExist(err) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
		candidate = fmt.Sprintf("%s.%d", path, n)
	}
}

// printExamPriorWork tells the learner where the files they had before the
// exam are. Only opened questions have any: unopened workspaces are untouched.
func printExamPriorWork(w io.Writer, session *internalexam.Session) {
	var lines []string
	for _, q := range session.Questions {
		if q.PriorWork != "" {
			lines = append(lines, fmt.Sprintf("  %s: %s", q.Exercise, q.PriorWork))
		}
	}
	if len(lines) == 0 {
		ColorDim.Fprintln(w, "No files from earlier practice were moved by this exam.")
		return
	}
	fmt.Fprintln(w, "Files that were in these workspaces before the exam were moved, not deleted:")
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
	ColorDim.Fprintln(w, "Your exam work is still in each workspace. Move files back from the directories above if you want them there; unopened questions were not touched.")
}
