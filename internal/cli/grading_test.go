package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gymctl/internal/checks"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

func writeQuizFixture(t *testing.T, name string, correct bool) {
	t.Helper()
	dir := filepath.Join(tasksDir, name)
	yaml := "mcqs:\n  - id: quiz1\n    answer_hash: " + scenario.HashMCQAnswer("quiz1", "A") + "\n"
	lab := "```mcq id=quiz1\n- [ ] First\n- [ ] Second\n```\n"
	if correct {
		lab = strings.Replace(lab, "[ ]", "[x]", 1)
	}
	for file, data := range map[string]string{"checks.yaml": yaml, "lab.md": lab} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMixedCheckParity(t *testing.T) {
	h := newGradeHarness(t)
	const name = "grade-me"
	if err := os.WriteFile(filepath.Join(tasksDir, name, "task.yaml"), []byte(gradeTaskYAML+"  checks:\n    - name: ok\n      type: script\n      script: \"true\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeQuizFixture(t, name, false)
	t.Setenv("ANSWER_C2_DOMAIN", "evil.example")
	t.Setenv("ANSWER_SCAN_TYPE", "B")
	if out, err := h.run(newGradeCmd(), name); err == nil || !strings.Contains(out, "quiz1") {
		t.Fatalf("grade ignored quiz: %v %s", err, out)
	}
	outputFormat = "json"
	cmd := newCheckCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	out, err := h.run(cmd, name, "--no-cleanup")
	var got struct {
		PassedCount, TotalCount int
		Checks                  []checks.Result
		MCQs                    []checks.MCQResult
	}
	if err == nil || json.Unmarshal([]byte(out), &got) != nil || got.PassedCount != 3 || got.TotalCount != 4 || len(got.Checks) != 3 || len(got.MCQs) != 1 || got.MCQs[0].ID != "quiz1" {
		t.Fatalf("check: %v %s", err, out)
	}
	backend := liveMCPBackend{}
	entry, err := backend.resolveExercise(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, correct := range []bool{false, true} {
		writeQuizFixture(t, name, correct)
		sum, err := backend.RunCheck(t.Context(), name)
		if err != nil || sum.AllPassed != correct || sum.TotalCount != 4 || len(sum.Checks) != 4 || sum.Checks[3].Name != "quiz1" || sum.Checks[3].Passed != correct {
			t.Fatalf("preview: %+v %v", sum, err)
		}
		pf, err := progress.Load(h.progress)
		if err != nil || len(pf.AttemptLog) != 0 {
			t.Fatalf("unexpected attempt before watch: %+v %v", pf, err)
		}
		watch := newWatchCmd()
		var buf bytes.Buffer
		watch.SetOut(&buf)
		watch.SetIn(strings.NewReader("n\n"))
		done, count, err := runChecksAndRender(t.Context(), watch, entry, "", &watchOptions{}, -1)
		if err != nil || done != correct || count != sum.PassedCount || !strings.Contains(buf.String(), "quiz1") {
			t.Fatalf("watch: %v %s", err, buf.String())
		}
	}
	if _, err := h.run(newCheckCmd(), name, "--no-cleanup"); err != nil {
		t.Fatal(err)
	}
	pf, err := progress.Load(h.progress)
	if err != nil || len(pf.AttemptLog) != 1 || pf.AttemptLog[0].ChecksPassed != 4 || pf.AttemptLog[0].ChecksTotal != 4 {
		t.Fatalf("saved attempts: %+v %v", pf, err)
	}
}

func TestExamChecksAndSubmission(t *testing.T) {
	for _, ext := range []string{".yaml", ".db"} {
		t.Run(ext, func(t *testing.T) {
			h := newPracticeHarness(t)
			progressFile = filepath.Join(t.TempDir(), "progress"+ext)
			s := &internalexam.Session{ID: "sample", Status: internalexam.StatusActive, PassingScorePercent: 70, DurationMinutes: 20, Questions: []internalexam.QuestionState{
				{Exercise: "practice-alpha", Visited: true, Seed: 11}, {Exercise: "practice-beta", Visited: true, Seed: 12, Passed: true},
			}}
			activate := func() {
				if err := internalexam.SaveSession(h.gymDir, s); err != nil {
					t.Fatal(err)
				}
				if err := internalexam.SetActiveSession(h.gymDir, s.ID); err != nil {
					t.Fatal(err)
				}
			}
			activate()
			writeQuizFixture(t, "practice-beta", false)
			// The learner worked on beta without finishing it: a real failed attempt.
			betaDir, err := resolveWorkDir("practice-beta")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(betaDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(betaDir, "notes.txt"), []byte("partial work\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(tasksDir, "practice-beta", "lab.md")); err != nil {
				t.Fatal(err)
			}
			for _, cmd := range []*cobra.Command{newCheckCmd(), newWatchCmd()} {
				out, err := h.run(cmd, "practice-alpha")
				if err != nil || !strings.Contains(out, "Submit the exam") {
					t.Fatalf("preview: %s %v", out, err)
				}
			}
			if _, _, _, err := submitActiveExam(t.Context(), h.gymDir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing quiz: %v", err)
			}
			if _, err := internalexam.LoadActiveSession(h.gymDir); err != nil {
				t.Fatal(err)
			}
			pf, err := progress.Load(progressFile)
			if err != nil || len(pf.AttemptLog) != 0 || len(pf.Exercises) != 0 {
				t.Fatalf("premature progress: %+v %v", pf, err)
			}
			writeQuizFixture(t, "practice-beta", false)
			originalPath := progressFile
			progressFile = t.TempDir()
			if _, _, _, err := submitActiveExam(t.Context(), h.gymDir); err == nil {
				t.Fatal("submitted with unreadable progress")
			}
			if _, err := internalexam.LoadActiveSession(h.gymDir); err != nil {
				t.Fatal(err)
			}
			progressFile = originalPath
			// Put the active session back to simulate an interruption after
			// progress was saved and before the session was. (Saving an active
			// copy over a submitted session is refused, so the file goes first.)
			for range 2 {
				if err := os.Remove(internalexam.SessionPath(h.gymDir, s.ID)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				activate()
				result, _, _, err := submitActiveExam(t.Context(), h.gymDir)
				if err != nil || result.TotalScorePercent != 50 || result.Passed {
					t.Fatalf("scorecard: %+v %v", result, err)
				}
				pf, err = progress.Load(progressFile)
				if err != nil || len(pf.AttemptLog) != 2 || pf.Exercises["practice-alpha"].Attempts != 1 {
					t.Fatalf("attempts: %+v %v", pf, err)
				}
				for _, rec := range pf.AttemptLog {
					if rec.ExamSessionID != s.ID || rec.Passed != (rec.Seed == 11) || rec.ChecksPassed != 1 || (rec.Seed == 12 && rec.ChecksTotal != 2) {
						t.Fatalf("attempt: %+v", rec)
					}
				}
				writeQuizFixture(t, "practice-beta", true)
			}
		})
	}
}

func TestWatchSaveError(t *testing.T) {
	h := newPracticeHarness(t)
	progressFile = t.TempDir()
	cmd := newWatchCmd()
	out, err := h.run(cmd, "practice-alpha")
	if err == nil || strings.Contains(out, "Exercise complete!") {
		t.Fatalf("watch: %s %v", out, err)
	}
}

func TestCockpitExamPreviewOnlyForSessionQuestions(t *testing.T) {
	h := newPracticeHarness(t)
	session := &internalexam.Session{Status: internalexam.StatusActive, Questions: []internalexam.QuestionState{{Exercise: "practice-alpha"}}}
	for _, name := range []string{"practice-alpha", "practice-beta"} {
		entry, err := (liveMCPBackend{}).resolveExercise(name)
		if err != nil {
			t.Fatal(err)
		}
		report, err := evaluateExercise(t.Context(), entry.Exercise, entry.Dir)
		if err != nil {
			t.Fatal(err)
		}
		completion, err := finishCheck(entry.Exercise, report, 25, session)
		if err != nil || completion.exam != (name == "practice-alpha") || (completion.debrief == nil) != completion.exam {
			t.Fatalf("%s: %+v %v", name, completion, err)
		}
	}
	pf, err := progress.Load(h.progress)
	if err != nil || len(pf.AttemptLog) != 1 || pf.AttemptLog[0].Exercise != "practice-beta" || pf.AttemptLog[0].DurationSeconds != 25 {
		t.Fatalf("practice attempt: %+v %v", pf, err)
	}
}
