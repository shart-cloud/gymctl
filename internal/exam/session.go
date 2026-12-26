package exam

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"gymctl/internal/statefile"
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
	// Submitting is set while one process grades the session for submission.
	// The session stays active, so a strict exam stays locked, until the
	// results are committed.
	Submitting *SubmitClaim `yaml:"submitting,omitempty" json:"submitting,omitempty"`
}

// SubmitClaim names the process that is submitting a session. It is written
// by the holder of the session's operation lock; a claim whose process has
// died is recognised by that lock being free, and is replaced.
type SubmitClaim struct {
	Token     string `yaml:"token" json:"token"`
	PID       int    `yaml:"pid" json:"pid"`
	StartedAt string `yaml:"startedAt" json:"startedAt"`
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

// SaveSession writes a whole session. The CLI, the cockpit and the MCP server
// each hold their own copy of an exam session, so a save never undoes what
// ended the exam: a copy that is still active is refused once the session on
// disk has been submitted or aborted, and it keeps a submission that is in
// progress on disk. Use UpdateSession to change a session that exists.
func SaveSession(gymDir string, s *Session) error {
	unlock, err := lockSession(gymDir, s.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if s.Status == StatusActive {
		disk, err := LoadSession(gymDir, s.ID)
		switch {
		case err != nil && !errors.Is(err, os.ErrNotExist):
			return err
		case err != nil:
		case disk.Status == StatusSubmitted || disk.Status == StatusAborted:
			return fmt.Errorf("exam session %s was already %s by another gymctl process; this change was not saved", s.ID, disk.Status)
		case s.Submitting == nil && disk.Submitting != nil:
			claim := *disk.Submitting
			s.Submitting = &claim
		}
	}
	return writeSession(gymDir, s)
}

func lockSession(gymDir, sessionID string) (func(), error) {
	return statefile.Lock(SessionPath(gymDir, sessionID))
}

func writeSession(gymDir string, s *Session) error {
	if s.Version == 0 {
		s.Version = 2
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshal exam session: %w", err)
	}
	if err := statefile.WriteAtomic(SessionPath(gymDir, s.ID), data, 0o644); err != nil {
		return fmt.Errorf("write exam session: %w", err)
	}
	return nil
}

// UpdateSession runs one load-modify-save cycle on a session under its lock
// and returns the session as saved. A fn that returns an error saves nothing.
func UpdateSession(gymDir, sessionID string, fn func(*Session) error) (*Session, error) {
	unlock, err := lockSession(gymDir, sessionID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	s, err := LoadSession(gymDir, sessionID)
	if err != nil {
		return nil, err
	}
	if err := fn(s); err != nil {
		return nil, err
	}
	if err := writeSession(gymDir, s); err != nil {
		return nil, err
	}
	return s, nil
}

// operationPath is the lock of a session's long operations: submission,
// abort and opening a question. It is separate from the session file's own
// lock, which is only ever held for one read and write, so a submission that
// grades for minutes blocks another submission and nothing else.
func operationPath(gymDir, sessionID string) string {
	return filepath.Join(SessionDir(gymDir, sessionID), "operation")
}

// SubmittingError reports that another process is submitting the session.
type SubmittingError struct {
	SessionID string
	Claim     SubmitClaim
}

func (e *SubmittingError) Error() string {
	return fmt.Sprintf("exam session %s is being submitted by another gymctl process (pid %d, since %s): wait for it to finish, then run the command again. Nothing was changed",
		e.SessionID, e.Claim.PID, e.Claim.StartedAt)
}

// BeginOperation takes the session's operation lock for a submission, an
// abort or opening a question, and returns the function that ends it. While
// another process is submitting it fails at once with a SubmittingError;
// otherwise it waits for a shorter operation as statefile.Lock does.
//
// The lock belongs to the process, so one that is killed mid-operation
// blocks nobody. Whatever submission claim it left in the session is cleared
// here, by the next process to hold the lock.
func BeginOperation(ctx context.Context, gymDir, sessionID string) (end func(), err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	path := operationPath(gymDir, sessionID)
	unlock, ok, err := statefile.TryLock(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		if s, err := LoadSession(gymDir, sessionID); err == nil && s.Submitting != nil {
			return nil, &SubmittingError{SessionID: sessionID, Claim: *s.Submitting}
		}
		unlock, err = statefile.LockFile(ctx, path+".lock", "exam session "+sessionID)
		if err != nil {
			if s, loadErr := LoadSession(gymDir, sessionID); loadErr == nil && s.Submitting != nil {
				return nil, &SubmittingError{SessionID: sessionID, Claim: *s.Submitting}
			}
			return nil, err
		}
	}
	if s, err := LoadSession(gymDir, sessionID); err == nil && s.Submitting != nil {
		if _, err := UpdateSession(gymDir, sessionID, func(s *Session) error {
			s.Submitting = nil
			return nil
		}); err != nil {
			unlock()
			return nil, err
		}
	}
	return unlock, nil
}

// SubmissionInProgress returns the claim of a live submission of the
// session, or nil. A claim left by a process that died does not count.
func SubmissionInProgress(gymDir string, s *Session) *SubmitClaim {
	if s == nil || s.Submitting == nil {
		return nil
	}
	unlock, ok, err := statefile.TryLock(operationPath(gymDir, s.ID))
	if err != nil {
		return nil
	}
	if ok {
		unlock()
		return nil
	}
	return s.Submitting
}

// LockActivePointer serialises the commands that start an exam, so two of
// them cannot both find no active session and each create one.
func LockActivePointer(gymDir string) (unlock func(), err error) {
	return statefile.Lock(filepath.Join(gymDir, ActiveExamFilename))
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
	return statefile.WriteAtomic(filepath.Join(gymDir, ActiveExamFilename), []byte(sessionID+"\n"), 0o644)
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
