package cli

import (
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/config"
	"gymctl/internal/progress"
)

func TestPracticeCockpit(t *testing.T) {
	on, off := true, false
	tests := []struct {
		name      string
		setting   *bool
		available bool
		want      bool
	}{
		{"unset with embedded terminal", nil, true, true},
		{"unset without embedded terminal", nil, false, false},
		{"turned off", &off, true, false},
		{"turned on", &on, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prev := cockpitAvailable
			t.Cleanup(func() { cockpitAvailable = prev })
			cockpitAvailable = func() bool { return tc.available }
			if got := practiceCockpit(config.PracticeConfig{Cockpit: tc.setting}); got != tc.want {
				t.Fatalf("practiceCockpit = %v, want %v", got, tc.want)
			}
		})
	}
}

func setCurrentExercise(t *testing.T, h *practiceHarness, name string) {
	t.Helper()
	if err := os.MkdirAll(h.gymDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.gymDir, "current"), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPickRootLaunchCurrentExercise(t *testing.T) {
	h := newPracticeHarness(t)
	cockpitAvailable = func() bool { return true }

	if _, ok := pickRootLaunch(); ok {
		t.Fatal("nothing in progress should leave bare gymctl on the dashboard")
	}

	setCurrentExercise(t, h, "practice-alpha")
	launch, ok := pickRootLaunch()
	if !ok || launch.command != "gymctl cockpit practice-alpha" || len(launch.args) != 1 || launch.args[0] != "practice-alpha" {
		t.Fatalf("launch = %+v, %v; want the cockpit on practice-alpha", launch, ok)
	}

	if err := os.WriteFile(filepath.Join(h.gymDir, config.Filename), []byte("practice: {cockpit: false}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := pickRootLaunch(); ok {
		t.Fatal("practice.cockpit: false should keep the dashboard")
	}
	if err := os.Remove(filepath.Join(h.gymDir, config.Filename)); err != nil {
		t.Fatal(err)
	}

	for _, status := range []string{"completed", "stopped"} {
		setExerciseStatus(t, h, "practice-alpha", status)
		if _, ok := pickRootLaunch(); ok {
			t.Fatalf("a %s current exercise should not reopen", status)
		}
	}
	setExerciseStatus(t, h, "practice-alpha", "in_progress")
	if _, ok := pickRootLaunch(); !ok {
		t.Fatal("an in-progress current exercise should reopen")
	}
}

func setExerciseStatus(t *testing.T, h *practiceHarness, name, status string) {
	t.Helper()
	file, err := progress.Load(h.progress)
	if err != nil {
		t.Fatal(err)
	}
	file.Exercises[name] = progress.ExerciseStatus{Status: status}
	if err := progress.Save(h.progress, file); err != nil {
		t.Fatal(err)
	}
}

func TestPickRootLaunchWithoutEmbeddedTerminal(t *testing.T) {
	h := newPracticeHarness(t)
	setCurrentExercise(t, h, "practice-alpha")
	if _, ok := pickRootLaunch(); ok {
		t.Fatal("a build without the cockpit should keep the dashboard")
	}
}

func TestPickRootLaunchResumesPractice(t *testing.T) {
	h := newPracticeHarness(t)
	if _, err := h.run(newDrillCmd(), "20m", "zz-practice"); err != nil {
		t.Fatal(err)
	}
	cockpitAvailable = func() bool { return true }

	launch, ok := pickRootLaunch()
	if !ok || launch.command != "gymctl resume --cockpit" {
		t.Fatalf("launch = %+v, %v; want resume in the cockpit", launch, ok)
	}

	item, err := h.session().Current()
	if err != nil {
		t.Fatal(err)
	}
	h.pass(item.Exercise)
	if _, ok := pickRootLaunch(); ok {
		t.Fatal("a verified practice item should leave bare gymctl on the dashboard")
	}
}
