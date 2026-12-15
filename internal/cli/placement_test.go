package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gymctl/internal/learning"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
)

func TestPlacementSession(t *testing.T) {
	for _, ext := range []string{".yaml", ".db"} {
		t.Run(ext, func(t *testing.T) {
			h := newPracticeHarness(t)
			h.progress = filepath.Join(t.TempDir(), "pinned"+ext)
			h.now = time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
			outputFormat = "json"
			out, err := h.run(newPlacementCmd(), "20m", "zz-practice", "--plan", "--progress-file", h.progress)
			var plan placementPlan
			if err != nil || json.Unmarshal([]byte(out), &plan) != nil || len(plan.Items) != 2 || plan.Estimated != 20 {
				t.Fatalf("plan: %s %v", out, err)
			}
			if _, err := practice.Load(h.gymDir); !errors.Is(err, practice.ErrNoSession) {
				t.Fatal(err)
			}
			if _, err := os.Stat(h.progress); !os.IsNotExist(err) {
				t.Fatal("preview wrote progress")
			}
			outputFormat = "table"
			if out, err := h.run(newPlacementCmd(), "zz-practice", "20m", "--progress-file", h.progress); err != nil {
				t.Fatalf("start: %s %v", out, err)
			}
			if !h.session().Placement || len(h.launches) != 1 {
				t.Fatal("placement did not launch")
			}
			if _, err := h.run(newDrillCmd(), "--next"); err == nil {
				t.Fatal("unverified pass")
			}
			if _, err := h.run(newDrillCmd(), "--skip"); err != nil {
				t.Fatal(err)
			}
			s := h.session()
			if s.Cursor != 1 || !s.Items[0].Skipped {
				t.Fatalf("skip: %+v", s)
			}
			h.pass(s.Items[1].Exercise)
			progressFile = filepath.Join(t.TempDir(), "different.yaml")
			outputFormat = "json"
			out, err = h.run(newSkillsCmd())
			var skills []learning.Skill
			if err != nil || json.Unmarshal([]byte(out), &skills) != nil || len(skills) != 1 || skills[0].Level != "demonstrated" {
				t.Fatalf("skills: %s %v", out, err)
			}
			if _, err := h.run(newDrillCmd(), "--skip"); err == nil {
				t.Fatal("skipped a solved item")
			}
			out, err = h.run(newDrillCmd(), "--next")
			var summary practice.Summary
			if err != nil || json.Unmarshal([]byte(out), &summary) != nil || !summary.Placement || summary.Focus != "zz-practice" || summary.Passed != 1 || summary.OnPace != 1 || summary.Items[0].State != practice.ResultSkipped {
				t.Fatalf("summary: %s %v", out, err)
			}
			pf, err := progress.Load(h.progress)
			if err != nil || len(pf.AttemptLog) != 1 {
				t.Fatalf("unexpected attempts %+v %v", pf, err)
			}
			if _, err := h.run(newDrillCmd(), "zz-practice", "20m"); err != nil {
				t.Fatal(err)
			}
			if _, err := h.run(newDrillCmd(), "--skip"); err == nil {
				t.Fatal("skipped regular practice")
			}
		})
	}
}

func TestSkillFocusAndPlacementPrerequisites(t *testing.T) {
	h := newPracticeHarness(t)
	for _, name := range []string{"practice-alpha", "practice-beta"} {
		path := filepath.Join(tasksDir, name, "task.yaml")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		extra := "  skills: [storage]\n"
		if name == "practice-beta" {
			extra = "  skills: [networking]\n  prerequisites: [practice-alpha]\n"
		}
		if err := os.WriteFile(path, append(data, extra...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.run(newPlacementCmd(), "5m", "zz-practice"); err == nil || len(h.launches) != 0 {
		t.Fatal("over-budget launch")
	}
	out, err := h.run(newPlacementCmd(), "20m", "zz-practice", "--plan")
	if err != nil || strings.Contains(out, "practice-beta") || !strings.Contains(out, "storage") {
		t.Fatalf("plan: %s %v", out, err)
	}
	if _, err := h.run(newDrillCmd(), "zz-practice", "--skill", "networking", "--plan"); err == nil {
		t.Fatal("planned locked skill")
	}
	h.pass("practice-alpha")
	out, err = h.run(newDrillCmd(), "zz-practice", "--skill", "Networking", "--plan")
	if err != nil || !strings.Contains(out, "practice-beta") || strings.Contains(out, "practice-alpha ") {
		t.Fatalf("focus: %s %v", out, err)
	}
}
