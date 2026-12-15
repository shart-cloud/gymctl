package cli

import (
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/config"
)

func TestPracticePreferences(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".gym")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.Filename), []byte("practice: {target: cka, minutes: 35, cockpit: true}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Changing the coach must preserve the learner's practice settings.
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.Model = "new-model"
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want drillOptions
	}{
		{"defaults", nil, drillOptions{exam: "cka", durationMinutes: 35, openCockpit: true}},
		{"duration only", []string{"10m"}, drillOptions{exam: "cka", durationMinutes: 10, openCockpit: true}},
		{"explicit overrides", []string{"cks", "15m", "--cockpit=false"}, drillOptions{exam: "cks", durationMinutes: 15}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newDrillCmd()
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			got, err := practiceSettings(cmd, cmd.Flags().Args(), drillOptions{})
			if err != nil || got != tc.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}
