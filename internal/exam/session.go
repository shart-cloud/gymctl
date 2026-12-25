package exam

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

const (
	ActiveExamFilename = "active-exam"
	SessionFilename    = "session.yaml"
	ScorecardFilename  = "report.md"
	ModeStrict         = "strict"
	ModePractice       = "practice"
	StatusActive       = "active"
	StatusSubmitted    = "submitted"
	StatusAborted      = "aborted"
)

// Session tracks a live timed CyberLive / CKA exam run under ~/.gym/exams/<id>/.
type Session struct {
	Version             int    `yaml:"version" json:"version"`
	ID                  string `yaml:"id" json:"id"`
	ExamID              string `yaml:"examId" json:"examId"`
	ExamName            string `yaml:"examName" json:"examName"`
	Mode                string `yaml:"mode" json:"mode"` // strict | practice
	Backend             string `yaml:"backend" json:"backend"`
	DurationMinutes     int    `yaml:"durationMinutes" json:"durationMinutes"`
	PassingScorePercent int    `yaml:"passingScorePercent" json:"passingScorePercent"`
	Seed                int64  `yaml:"seed" json:"seed"`
	DomainBalanced      bool   `yaml:"domainBalanced" json:"domainBalanced"`
	Status              string `yaml:"status" json:"status"` // active | submitted | aborted
	StartedAt           string `yaml:"startedAt" json:"startedAt"`
	DeadlineAt          string `yaml:"deadlineAt" json:"deadlineAt"`
	SubmittedAt         string `yaml:"submittedAt,omitempty" json:"submittedAt,omitempty"`
	CurrentIndex        int    `yaml:"currentIndex" json:"currentIndex"`
	LastFocusAt         string `yaml:"lastFocusAt,omitempty" json:"lastFocusAt,omitempty"`
	// TargetChallenges is the question count the exam aimed for; it exceeds
	// len(Questions) only when the pool could not supply that many.
	TargetChallenges  int             `yaml:"targetChallenges,omitempty" json:"targetChallenges,omitempty"`
	Questions         []QuestionState `yaml:"questions" json:"questions"`
	TotalScorePercent int             `yaml:"totalScorePercent,omitempty" json:"totalScorePercent,omitempty"`
	Passed            bool            `yaml:"passed,omitempty" json:"passed,omitempty"`
}

// QuestionState tracks one question slot inside an exam Session.
type QuestionState struct {
	Index            int    `yaml:"index" json:"index"`
	Exercise         string `yaml:"exercise" json:"exercise"`
	Title            string `yaml:"title,omitempty" json:"title,omitempty"`
	Domain           string `yaml:"domain" json:"domain"`
	Difficulty       string `yaml:"difficulty,omitempty" json:"difficulty,omitempty"`
	EstimatedMinutes int    `yaml:"estimatedMinutes" json:"estimatedMinutes"`
	// PaceSeconds is this question's share of the exam clock. Across a
	// session the shares sum to the duration.
	PaceSeconds   int64 `yaml:"paceSeconds,omitempty" json:"paceSeconds,omitempty"`
	Seed          int64 `yaml:"seed" json:"seed"`
	Flagged       bool  `yaml:"flagged,omitempty" json:"flagged,omitempty"`
	Visited       bool  `yaml:"visited,omitempty" json:"visited,omitempty"`
	ActiveSeconds int64 `yaml:"activeSeconds,omitempty" json:"activeSeconds,omitempty"`
	ChecksPassed  int   `yaml:"checksPassed,omitempty" json:"checksPassed,omitempty"`
	ChecksTotal   int   `yaml:"checksTotal,omitempty" json:"checksTotal,omitempty"`
	Passed        bool  `yaml:"passed,omitempty" json:"passed,omitempty"`
	// PriorWork is the directory that holds whatever was in the question's
	// workspace before the exam first opened it. Empty when there was nothing.
	PriorWork string `yaml:"priorWork,omitempty" json:"priorWork,omitempty"`
}

func SessionDir(gymDir, sessionID string) string {
	return filepath.Join(gymDir, "exams", sessionID)
}

func SessionPath(gymDir, sessionID string) string {
	return filepath.Join(SessionDir(gymDir, sessionID), SessionFilename)
}

func SaveSession(gymDir string, s *Session) error {
	dir := SessionDir(gymDir, s.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create exam session dir: %w", err)
	}
	if s.Version == 0 {
		s.Version = 2
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshal exam session: %w", err)
	}
	path := SessionPath(gymDir, s.ID)
	tmp, err := os.CreateTemp(dir, ".session-*.yaml")
	if err != nil {
		return fmt.Errorf("write exam session: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // best-effort; gone after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func LoadSession(gymDir, sessionID string) (*Session, error) {
	data, err := os.ReadFile(SessionPath(gymDir, sessionID))
	if err != nil {
		return nil, err
	}
	var s Session
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse exam session: %w", err)
	}
	return &s, nil
}

func SetActiveSession(gymDir, sessionID string) error {
	if err := os.MkdirAll(gymDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(gymDir, ActiveExamFilename), []byte(sessionID+"\n"), 0o644)
}

func ClearActiveSession(gymDir string) error {
	err := os.Remove(filepath.Join(gymDir, ActiveExamFilename))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func LoadActiveSession(gymDir string) (*Session, error) {
	raw, err := os.ReadFile(filepath.Join(gymDir, ActiveExamFilename))
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(string(raw))
	if id == "" {
		return nil, os.ErrNotExist
	}
	s, err := LoadSession(gymDir, id)
	if err != nil {
		return nil, err
	}
	if s.Status != StatusActive {
		return nil, os.ErrNotExist
	}
	return s, nil
}

// IsStrictExamActive reports whether an active strict-mode exam is running.
// Used by `gymctl coach` and `gymctl mcp` to enforce a hard exam guardrail.
func IsStrictExamActive(gymDir string) (*Session, bool) {
	s, err := LoadActiveSession(gymDir)
	if err != nil || s == nil {
		return nil, false
	}
	if strings.EqualFold(s.Mode, ModeStrict) && s.Status == StatusActive {
		return s, true
	}
	return nil, false
}

// Remaining returns time left before DeadlineAt (clamped at 0).
func (s *Session) Remaining(now time.Time) time.Duration {
	deadline, err := time.Parse(time.RFC3339, s.DeadlineAt)
	if err != nil {
		return 0
	}
	rem := deadline.Sub(now)
	if rem < 0 {
		return 0
	}
	return rem.Round(time.Second)
}

// AccrueCurrentTime adds elapsed seconds since LastFocusAt onto CurrentIndex.
func (s *Session) AccrueCurrentTime(now time.Time) {
	if s.CurrentIndex >= 0 && s.CurrentIndex < len(s.Questions) && s.LastFocusAt != "" {
		if t, err := time.Parse(time.RFC3339, s.LastFocusAt); err == nil {
			delta := int64(now.Sub(t).Seconds())
			if delta > 0 {
				s.Questions[s.CurrentIndex].ActiveSeconds += delta
			}
		}
	}
	s.LastFocusAt = now.UTC().Format(time.RFC3339)
}

// PaceSecondsAt returns the pace target of question i: its recorded share of
// the clock, or an even split for sessions saved before shares were recorded.
func (s *Session) PaceSecondsAt(i int) int64 {
	if i < 0 || i >= len(s.Questions) {
		return 0
	}
	if p := s.Questions[i].PaceSeconds; p > 0 {
		return p
	}
	if s.DurationMinutes > 0 {
		return int64(s.DurationMinutes*60) / int64(len(s.Questions))
	}
	return int64(s.Questions[i].EstimatedMinutes) * 60
}

// PaceSecondsFor returns the pace target of the named exercise's question.
func (s *Session) PaceSecondsFor(exercise string) (int64, bool) {
	for i, q := range s.Questions {
		if q.Exercise == exercise {
			return s.PaceSecondsAt(i), true
		}
	}
	return 0, false
}

// RenderScorecard generates a persistent Markdown scorecard for a submitted exam.
func (s *Session) RenderScorecard() string {
	var b strings.Builder
	verdict := "FAIL"
	if s.Passed {
		verdict = "PASS"
	}
	fmt.Fprintf(&b, "# Exam Scorecard — %s\n\n", s.ExamName)
	fmt.Fprintf(&b, "- **Session:** `%s`\n", s.ID)
	fmt.Fprintf(&b, "- **Verdict:** **%s** (%d%%; passing threshold %d%%)\n", verdict, s.TotalScorePercent, s.PassingScorePercent)
	fmt.Fprintf(&b, "- **Mode:** %s | **Seed:** `%d` | **Duration budget:** %dm\n", s.Mode, s.Seed, s.DurationMinutes)
	questions := fmt.Sprintf("%d", len(s.Questions))
	if s.TargetChallenges > len(s.Questions) {
		questions = fmt.Sprintf("%d of %d target", len(s.Questions), s.TargetChallenges)
	}
	unopened := 0
	for _, q := range s.Questions {
		if !q.Visited {
			unopened++
		}
	}
	fmt.Fprintf(&b, "- **Questions:** %s | **Never opened (scored zero):** %d\n", questions, unopened)
	fmt.Fprintf(&b, "- **Started:** %s | **Submitted:** %s\n\n", s.StartedAt, s.SubmittedAt)

	type domainStat struct {
		passed int
		total  int
		secs   int64
	}
	byDomain := map[string]*domainStat{}
	var domains []string
	for _, q := range s.Questions {
		ds, ok := byDomain[q.Domain]
		if !ok {
			ds = &domainStat{}
			byDomain[q.Domain] = ds
			domains = append(domains, q.Domain)
		}
		ds.total++
		ds.secs += q.ActiveSeconds
		if q.Passed {
			ds.passed++
		}
	}
	sort.Strings(domains)

	b.WriteString("## Domain Breakdown\n\n")
	b.WriteString("| Domain | Passed | Accuracy | Time Spent |\n")
	b.WriteString("|---|---:|---:|---:|\n")
	for _, d := range domains {
		ds := byDomain[d]
		pct := 0
		if ds.total > 0 {
			pct = (ds.passed * 100) / ds.total
		}
		fmt.Fprintf(&b, "| %s | %d/%d | %d%% | %s |\n", d, ds.passed, ds.total, pct, formatSeconds(ds.secs))
	}

	b.WriteString("\n## Question Results\n\n")
	b.WriteString("| # | Result | Checks | Time | Pace | Flag | Domain | Exercise | Seed |\n")
	b.WriteString("|---:|:---:|---:|---:|---:|:---:|---|---|---:|\n")
	for i, q := range s.Questions {
		res := "FAIL"
		checks := fmt.Sprintf("%d/%d", q.ChecksPassed, q.ChecksTotal)
		switch {
		case !q.Visited:
			// Never opened in this session: nothing was graded.
			res, checks = "NOT OPENED", "—"
		case q.Passed:
			res = "PASS"
		}
		flag := ""
		if q.Flagged {
			flag = "★"
		}
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %s | %s | `%s` | `%d` |\n",
			q.Index, res, checks, formatSeconds(q.ActiveSeconds), formatSeconds(s.PaceSecondsAt(i)), flag, q.Domain, q.Exercise, q.Seed)
	}
	b.WriteString("\n---\nTip: run `gymctl coach` or `gymctl quiz` on any failed exercise to debrief.\n")
	return b.String()
}

func formatSeconds(secs int64) string {
	if secs <= 0 {
		return "0s"
	}
	m := secs / 60
	s := secs % 60
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}
