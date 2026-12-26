package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gymctl/internal/cockpit"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func cockpitTestEntry(t *testing.T, name string) (*scenario.CatalogEntry, []scenario.CatalogEntry) {
	t.Helper()
	entries, err := loadCatalogEntries()
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := scenario.FindByName(entries, name)
	if !ok {
		t.Fatalf("%s is not in the test pack", name)
	}
	return entry, entries
}

func exerciseStatus(t *testing.T, name string) progress.ExerciseStatus {
	t.Helper()
	path, err := resolveProgressFile()
	if err != nil {
		t.Fatal(err)
	}
	pf, err := progress.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return pf.Exercises[name]
}

// Opening the cockpit again on an exercise that stages no artifacts used to
// look like a first visit, so the learner's answers and work files were
// moved to previous-attempt/ every time.
func TestCockpitReopenKeepsWorkWithoutArtifacts(t *testing.T) {
	gymDir := newTutorPack(t)
	ctx := t.Context()
	entry, entries := cockpitTestEntry(t, "tutor-bpf-001")

	workDir, err := prepareCockpitWorkspace(ctx, gymDir, entry, entries, nil, -1, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st := exerciseStatus(t, "tutor-bpf-001"); st.Status != "in_progress" || st.StartedAt == "" {
		t.Fatalf("a first cockpit visit did not begin an attempt: %+v", st)
	}
	notes := filepath.Join(workDir, "notes.txt")
	if err := os.WriteFile(notes, []byte("my work"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := prepareCockpitWorkspace(ctx, gymDir, entry, entries, nil, -1, false, 0)
	if err != nil || again != workDir {
		t.Fatal(again, err)
	}
	if data, err := os.ReadFile(notes); err != nil || string(data) != "my work" {
		t.Fatalf("reopening the cockpit moved the learner's work: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(workDir, "previous-attempt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reopening the cockpit archived an attempt: %v", err)
	}

	for _, tc := range []struct {
		name  string
		entry string
		setup func(dir string)
		want  bool
	}{
		{"nothing prepared", "tutor-bpf-001", func(string) {}, false},
		{"question written, no artifacts by design", "tutor-bpf-001", func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, workspaceQuestionFile), []byte("q"), 0o644)
		}, true},
		{"artifacts expected but missing", "tutor-frag-001", func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, workspaceQuestionFile), []byte("q"), 0o644)
		}, false},
		{"artifacts staged", "tutor-frag-001", func(dir string) {
			_ = os.MkdirAll(filepath.Join(dir, workspaceArtifactsDir), 0o755)
			_ = os.WriteFile(filepath.Join(dir, workspaceArtifactsDir, "frag.pcap"), []byte("pcap"), 0o644)
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := cockpitTestEntry(t, tc.entry)
			dir := t.TempDir()
			tc.setup(dir)
			if got := cockpitWorkspaceReady(e.Exercise, e.Dir, dir); got != tc.want {
				t.Fatalf("cockpitWorkspaceReady = %v, want %v", got, tc.want)
			}
		})
	}
}

// `gymctl cockpit <exercise> --seed N` on a completed exercise is a new
// attempt. Without beginning one, its pass was not recorded at all and a
// worked example opened during it had no attempt to count against.
func TestCockpitFreshWorkspaceBeginsAnAttempt(t *testing.T) {
	gymDir := newTutorPack(t)
	ctx := t.Context()
	entry, entries := cockpitTestEntry(t, "tutor-frag-001")
	if _, err := prepareCockpitWorkspace(ctx, gymDir, entry, entries, nil, -1, false, 0); err != nil {
		t.Fatal(err)
	}
	path, err := resolveProgressFile()
	if err != nil {
		t.Fatal(err)
	}
	pf, err := progress.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	done := pf.Exercises["tutor-frag-001"]
	done.Status, done.HintsUsed = "completed", 1
	pf.Exercises["tutor-frag-001"] = done
	if err := progress.Save(path, pf); err != nil {
		t.Fatal(err)
	}

	// Looking at a finished exercise again is not a new attempt.
	if _, err := prepareCockpitWorkspace(ctx, gymDir, entry, entries, nil, -1, false, 0); err != nil {
		t.Fatal(err)
	}
	if st := exerciseStatus(t, "tutor-frag-001"); st.Status != "completed" {
		t.Fatalf("resuming reopened a completed exercise: %+v", st)
	}
	// New data is.
	if _, err := prepareCockpitWorkspace(ctx, gymDir, entry, entries, nil, -1, false, 7); err != nil {
		t.Fatal(err)
	}
	if st := exerciseStatus(t, "tutor-frag-001"); st.Status != "in_progress" || st.HintsUsed != 0 {
		t.Fatalf("a fresh cockpit attempt was not begun: %+v", st)
	}
}

// During an exam the cockpit opens a named question as the exam does, and a
// strict exam refuses any other exercise in the words `gymctl start` uses.
func TestCockpitOpensNamedExamQuestion(t *testing.T) {
	gymDir := newTutorPack(t)
	ctx := t.Context()
	if n, err := cockpitExamQuestion(gymDir, nil, "tutor-bpf-001"); n != -1 || err != nil {
		t.Fatal(n, err)
	}
	session := startTestExam(t, gymDir, internalexam.ModeStrict, map[string]bool{"tutor-frag-001": true}, "tutor-frag-001", "tutor-bpf-001")

	_, err := cockpitExamQuestion(gymDir, session, "tutor-kube-001")
	if err == nil || !strings.Contains(err.Error(), "opening exercises outside the exam is "+strictLockSuffix) {
		t.Fatalf("an exercise outside the strict exam was not refused: %v", err)
	}
	idx, err := cockpitExamQuestion(gymDir, session, "tutor-bpf-001")
	if idx != 1 || err != nil {
		t.Fatal(idx, err)
	}
	entry, entries := cockpitTestEntry(t, "tutor-bpf-001")
	if _, err := prepareCockpitWorkspace(ctx, gymDir, entry, entries, session, idx, false, 99); err != nil {
		t.Fatal(err)
	}
	saved, err := internalexam.LoadActiveSession(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if saved.CurrentIndex != 1 || !saved.Questions[1].Visited {
		t.Fatalf("the named question was not opened as an exam question: current %d, %+v", saved.CurrentIndex, saved.Questions[1])
	}
	if st := exerciseStatus(t, "tutor-bpf-001"); st.Status != "" {
		t.Fatalf("an exam question began a practice attempt: %+v", st)
	}

	// A practice-mode exam leaves other exercises open.
	session.Mode = internalexam.ModePractice
	if err := internalexam.SaveSession(gymDir, session); err != nil {
		t.Fatal(err)
	}
	if n, err := cockpitExamQuestion(gymDir, session, "tutor-kube-001"); n != -1 || err != nil {
		t.Fatal(n, err)
	}
}

// What the cockpit is told when a strict exam refuses: the locked state, not
// an error, with the wording of the shared helper.
func TestCockpitRefusalIsALockNotAnError(t *testing.T) {
	gymDir := newTutorPack(t)
	if err := cockpitRefusal(nil); err != nil {
		t.Fatal(err)
	}
	plain := errors.New("disk full")
	if err := cockpitRefusal(plain); !errors.Is(err, plain) {
		t.Fatal(err)
	}
	startTestExam(t, gymDir, internalexam.ModeStrict, nil, "tutor-frag-001")
	var locked cockpit.LockedError
	for feature, err := range map[string]error{
		"hints are":                              strictExamLock("hints are"),
		"coaching is":                            newCoachResolverLock(gymDir),
		"checking exercises outside the exam is": func() error { _, err := strictExamCheck("tutor-bpf-001"); return err }(),
	} {
		got := cockpitRefusal(err)
		if !errors.As(got, &locked) || !strings.Contains(locked.Message, feature+" "+strictLockSuffix) {
			t.Fatalf("%s: %v", feature, got)
		}
	}
	if got := cockpitRefusal(strictExamVerdictGate("tutor-frag-001")); !errors.As(got, &locked) || !strings.Contains(locked.Message, "graded when the exam is submitted") {
		t.Fatalf("exam question: %v", got)
	}
}

func newCoachResolverLock(gymDir string) error {
	return strictExamLockAt(gymDir, "coaching is", nowUTC())
}

// A worked example opened in the cockpit goes through recordDemonstration.
// The cockpit, not `gymctl start`, may be what began the attempt: the
// exercise it opened must then be an attempt the demo can be counted against.
func TestCockpitDemoCountsAgainstTheAttemptItOpened(t *testing.T) {
	newSkillPack(t)
	ctx := t.Context()
	gymDir, err := resolveGymDir()
	if err != nil {
		t.Fatal(err)
	}
	entry, entries := cockpitTestEntry(t, "pkt-fields")
	if _, err := prepareCockpitWorkspace(ctx, gymDir, entry, entries, nil, -1, false, 0); err != nil {
		t.Fatal(err)
	}
	marked, err := recordDemonstration(ctx, "tshark-fields")
	if err != nil || !slices.Equal(marked, []string{"exercise pkt-fields"}) {
		t.Fatalf("marked = %v, %v", marked, err)
	}
	ec, err := (liveMCPBackend{}).ExerciseContext(ctx, "pkt-fields")
	if err != nil || ec.Status != "in_progress" {
		t.Fatalf("%+v %v", ec, err)
	}
}
