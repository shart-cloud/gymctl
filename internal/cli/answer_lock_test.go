package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gymctl/internal/statefile"
)

func init() { lockHelperModes["answers"] = lockHelperAnswers }

const (
	lockAnswerExercise = "lock-answers"
	lockAnswerWriters  = 6
	lockAnswerRounds   = 25
)

// lockHelperAnswers is one writer process. arg is its number: it owns the
// field f<n> and saves it lockAnswerRounds times through one of the three
// ways gymctl saves answers.
func lockHelperAnswers(arg string) error {
	n, err := strconv.Atoi(arg)
	if err != nil {
		return err
	}
	entry, err := (liveMCPBackend{}).resolveExercise(lockAnswerExercise)
	if err != nil {
		return err
	}
	workDir, err := resolveWorkDir(lockAnswerExercise)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("f%d", n)
	for round := range lockAnswerRounds {
		value := fmt.Sprintf("p%d-r%d", n, round)
		switch n % 3 {
		case 0: // gymctl answer --set
			cmd := newAnswerCmd()
			cmd.SetOut(new(strings.Builder))
			cmd.SetArgs([]string{lockAnswerExercise, "--set", key + "=" + value})
			err = cmd.Execute()
		case 1: // the tutor's gym_answer_submit
			_, err = (liveMCPBackend{}).SubmitAnswers(context.Background(), lockAnswerExercise, map[string]string{key: value})
		default: // the cockpit and coach-deck forms: load, edit, save the set
			values := loadExerciseAnswers(entry.Exercise, workDir)
			// The form sits open while other writers save.
			time.Sleep(time.Millisecond)
			values[key] = value
			err = saveExerciseAnswers(entry.Exercise, workDir, values)
		}
		if err != nil {
			return fmt.Errorf("writer %d round %d: %w", n, round, err)
		}
	}
	return nil
}

func writeLockAnswerTask(t *testing.T) {
	t.Helper()
	var fields strings.Builder
	for i := range lockAnswerWriters {
		fmt.Fprintf(&fields, "      - key: f%d\n        prompt: Field %d\n        type: text\n        expect:\n          value: x\n", i, i)
	}
	spec := "apiVersion: gym.jerry.io/v1\nkind: Exercise\nmetadata:\n  name: " + lockAnswerExercise + "\n  title: Lock answers\n  track: zz-practice\n  order: 8\n" +
		"spec:\n  difficulty: beginner\n  estimatedTime: 5m\n  points: 10\n  description: several writers\n  environment:\n    type: local\n  answers:\n    fields:\n" + fields.String() +
		"  hints:\n    - cost: 0\n      content: hint\n"
	dir := filepath.Join(tasksDir, lockAnswerExercise)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "task.yaml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestConcurrentAnswerWritersLoseNoField: six processes each save their own
// field of one exercise 25 times, through `gymctl answer --set`, the MCP
// answer tool and the form's load-edit-save. Before the answers file had a
// lock and an atomic write, a writer that read the file just before another
// saved wrote the other's field back to its old value or dropped it.
func TestConcurrentAnswerWritersLoseNoField(t *testing.T) {
	newPracticeHarness(t)
	writeLockAnswerTask(t)
	workDir, err := resolveWorkDir(lockAnswerExercise)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	answerFile := filepath.Join(workDir, "answer.txt")

	// A reader watches the file the whole time: every line it ever sees is a
	// whole key=value, and a field that was saved never disappears again.
	stop := make(chan struct{})
	watched := make(chan error, 1)
	go func() {
		line := regexp.MustCompile(`^f(\d)=p(\d)-r\d+$`)
		seen := map[string]bool{}
		for {
			select {
			case <-stop:
				watched <- nil
				return
			default:
			}
			data, err := os.ReadFile(answerFile)
			if err != nil {
				continue
			}
			now := map[string]bool{}
			for l := range strings.Lines(string(data)) {
				l = strings.TrimSuffix(l, "\n")
				m := line.FindStringSubmatch(l)
				if m == nil || m[1] != m[2] {
					watched <- fmt.Errorf("torn or foreign line %q in:\n%s", l, data)
					return
				}
				now["f"+m[1]] = true
			}
			for key := range seen {
				if !now[key] {
					watched <- fmt.Errorf("field %s was saved and then lost:\n%s", key, data)
					return
				}
			}
			seen = now
		}
	}()

	var wg sync.WaitGroup
	failures := make(chan string, lockAnswerWriters)
	for n := range lockAnswerWriters {
		wg.Go(func() {
			if out, err := lockHelper("answers", strconv.Itoa(n)).CombinedOutput(); err != nil {
				failures <- err.Error() + ": " + string(out)
			}
		})
	}
	wg.Wait()
	close(stop)
	close(failures)
	for failure := range failures {
		t.Fatal(failure)
	}
	if err := <-watched; err != nil {
		t.Fatal(err)
	}

	got := readExistingKV(answerFile)
	for n := range lockAnswerWriters {
		key, want := fmt.Sprintf("f%d", n), fmt.Sprintf("p%d-r%d", n, lockAnswerRounds-1)
		if got[key] != want {
			t.Errorf("%s = %q, want %q (a write was lost)", key, got[key], want)
		}
	}
	if len(got) != lockAnswerWriters {
		t.Errorf("answers file has %d fields, want %d: %v", len(got), lockAnswerWriters, got)
	}
	entries, err := os.ReadDir(workDir)
	if err != nil || len(entries) != 1 {
		t.Errorf("workspace should hold only answer.txt, no lock or temporary files: %v %v", entries, err)
	}
}

// TestArchivingWaitsForAnswerWriter: a workspace is not set aside for an
// exam, nor archived for a fresh attempt, while a writer holds its answers.
func TestArchivingWaitsForAnswerWriter(t *testing.T) {
	newPracticeHarness(t)
	writeLockAnswerTask(t)
	entry, err := (liveMCPBackend{}).resolveExercise(lockAnswerExercise)
	if err != nil {
		t.Fatal(err)
	}
	workDir, err := resolveWorkDir(lockAnswerExercise)
	if err != nil {
		t.Fatal(err)
	}
	for name, archive := range map[string]func() error{
		"exam":  func() error { _, err := setAsideForExam(workDir, entry.Exercise, "sess-1"); return err },
		"fresh": func() error { return archivePreviousAttempt(workDir) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := saveExerciseAnswers(entry.Exercise, workDir, map[string]string{"f0": name}); err != nil {
				t.Fatal(err)
			}
			unlock, err := lockWorkspaceAnswers(workDir)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- archive() }()
			select {
			case err := <-done:
				unlock()
				t.Fatalf("archived while a writer held the answers: %v", err)
			case <-time.After(150 * time.Millisecond):
			}
			if _, err := os.Stat(filepath.Join(workDir, "answer.txt")); err != nil {
				t.Fatalf("answer file moved under the writer: %v", err)
			}
			unlock()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(workDir, "answer.txt")); !os.IsNotExist(err) {
				t.Fatalf("answer file was not archived after the writer finished: %v", err)
			}
		})
	}
}

func TestAnswerLockTimeoutNamesTheWorkspace(t *testing.T) {
	newPracticeHarness(t)
	writeLockAnswerTask(t)
	workDir, err := resolveWorkDir(lockAnswerExercise)
	if err != nil {
		t.Fatal(err)
	}
	lockPath, err := answersLockPath(workDir)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := lockWorkspaceAnswers(workDir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err = statefile.LockFile(ctx, lockPath, "the answers in "+workDir)
	if err == nil {
		t.Fatal("held answers lock was taken twice")
	}
	for _, want := range []string{workDir, "another gymctl process", lockPath, "run the command again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if strings.HasPrefix(lockPath, workDir) {
		t.Errorf("the lock %s is inside the workspace it guards", lockPath)
	}
}

// TestAnswerLockIsTheSameByEveryPath: the lock of a workspace does not
// depend on whether the workspace exists yet or on which side of the
// ~/.gym/workdir link a process names it by. Two names would be two locks.
func TestAnswerLockIsTheSameByEveryPath(t *testing.T) {
	h := newPracticeHarness(t)
	workDir, err := resolveWorkDir("practice-alpha")
	if err != nil {
		t.Fatal(err)
	}
	before, err := answersLockPath(workDir)
	if err != nil {
		t.Fatal(err)
	}
	// Workspaces are relocated: ~/.gym/workdir becomes a link.
	real := filepath.Join(t.TempDir(), "workspaces")
	if err := os.MkdirAll(filepath.Join(real, "practice-alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.gymDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(h.gymDir, "workdir")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, path := range []string{workDir, filepath.Join(real, "practice-alpha"), workDir + string(filepath.Separator)} {
		got, err := answersLockPath(path)
		if err != nil || got != before {
			t.Errorf("lock of %s = %s, want %s (%v)", path, got, before, err)
		}
	}
	other, err := answersLockPath(filepath.Join(real, "practice-beta"))
	if err != nil || other == before {
		t.Errorf("two workspaces share the lock %s (%v)", other, err)
	}
}
