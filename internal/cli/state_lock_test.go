package cli

import (
	"path/filepath"
	"sync"
	"testing"

	"gymctl/internal/checks"
	"gymctl/internal/focus"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// The learner's CLI and the tutor's MCP server write the same learner files.
// Their load-modify-save cycles must queue up, not overwrite each other.
func TestConcurrentLearnerStateWriters(t *testing.T) {
	const writers = 12
	previous := progressFile
	progressFile = filepath.Join(t.TempDir(), "state", "progress.yaml")
	defer func() { progressFile = previous }()

	drill := &scenario.Exercise{}
	drill.Metadata.Name = "drill"
	drill.Spec.Environment.Type = "local"
	drill.Spec.Generator = &scenario.GeneratorSpec{Variants: &scenario.VariantSpec{}}
	other := &scenario.Exercise{}
	other.Metadata.Name = "other"

	var wg sync.WaitGroup
	errs := make(chan error, 3*writers)
	for range writers {
		wg.Go(func() { errs <- markReset(drill) })
		wg.Go(func() { errs <- markReset(other) })
		wg.Go(func() { errs <- markStopped(drill) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	file, err := progress.Load(progressFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"drill", "other"} {
		if got := file.Exercises[name].Resets; got != writers {
			t.Fatalf("%s: %d resets recorded, want %d", name, got, writers)
		}
	}

	// A missed check is recorded for focused practice while another process
	// keeps a focus book open across its own grading.
	fields := []scenario.AnswerField{{Key: "port", Prompt: "port", Type: "int", Skill: "ports", Expect: &scenario.AnswerExpect{FromKey: ".port"}}}
	drill.Spec.Answers = &scenario.AnswerSpec{Fields: fields}
	if keys, _ := focusFields(drill); len(keys) == 0 {
		t.Fatal("the fixture exercise has no focus fields")
	}
	report := checks.Report{Results: []checks.Result{{Name: "port", SubmittedField: "port"}}}
	held, err := focus.Load(progressFile)
	if err != nil {
		t.Fatal(err)
	}
	held.For("drill").Miss("port", practiceNow())
	for range writers {
		wg.Go(func() { observeFocus(drill, report) })
	}
	wg.Wait()
	if err := held.Save(progressFile); err != nil {
		t.Fatal(err)
	}
	book, err := focus.Load(progressFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.For("drill").Fields["port"].Misses; got != writers+1 {
		t.Fatalf("%d misses recorded, want %d", got, writers+1)
	}
}
