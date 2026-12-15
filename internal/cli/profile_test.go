package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"gymctl/internal/config"
)

func tempGymHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return filepath.Join(home, ".gym")
}

func writeGymFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runSub(t *testing.T, cmd *cobra.Command, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestProfileAndAgentCommands(t *testing.T) {
	gym := tempGymHome(t)
	writeGymFile(t, filepath.Join(gym, config.Filename), "agent: {backend: auto, model: keep-me}\n")
	writeGymFile(t, config.ProfilePath(gym, "night"), "description: Night shift\npractice: {target: gx-ia, minutes: 30}\nagent: terse\n")
	writeGymFile(t, config.ProfilePath(gym, "broken"), "practice: [\n")
	writeGymFile(t, config.AgentPath(gym, "terse"), "backend: auto\ninstructions: Short answers.\n")

	out, err := runSub(t, newProfileCmd(), "list")
	if err != nil || !strings.Contains(out, "night") || !strings.Contains(out, "broken") || !strings.Contains(out, "invalid") {
		t.Fatalf("profile list: %v\n%s", err, out)
	}
	if _, err := runSub(t, newProfileCmd(), "use", "broken"); err == nil {
		t.Fatal("selecting an invalid profile should fail")
	}
	if _, err := runSub(t, newProfileCmd(), "use", "../config"); err == nil {
		t.Fatal("path traversal name should fail")
	}
	if out, err := runSub(t, newProfileCmd(), "use", "night"); err != nil {
		t.Fatalf("profile use: %v\n%s", err, out)
	}
	out, err = runSub(t, newProfileCmd(), "show")
	if err != nil || !strings.Contains(out, "night (selected)") || !strings.Contains(out, "gx-ia") || !strings.Contains(out, "terse") {
		t.Fatalf("profile show: %v\n%s", err, out)
	}
	if out, err := runSub(t, newAgentCmd(), "use", "terse"); err != nil {
		t.Fatalf("agent use: %v\n%s", err, out)
	}
	out, err = runSub(t, newAgentCmd(), "show")
	if err != nil || !strings.Contains(out, "terse") || !strings.Contains(out, "Short answers.") {
		t.Fatalf("agent show: %v\n%s", err, out)
	}

	cfg, err := config.Load(gym)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "night" || cfg.Coach != "terse" || cfg.Agent.Model != "keep-me" {
		t.Fatalf("selections not saved or legacy agent lost: %+v", cfg)
	}

	for _, c := range []*cobra.Command{newProfileCmd(), newAgentCmd()} {
		if out, err := runSub(t, c, "use", "--clear"); err != nil {
			t.Fatalf("clear: %v\n%s", err, out)
		}
	}
	if cfg, _ = config.Load(gym); cfg.Profile != "" || cfg.Coach != "" {
		t.Fatalf("clear did not reset selections: %+v", cfg)
	}
}

func TestPracticeProfilePrecedence(t *testing.T) {
	gym := tempGymHome(t)
	writeGymFile(t, filepath.Join(gym, config.Filename), "practice: {target: cka, minutes: 35, cockpit: true}\nprofile: night\n")
	writeGymFile(t, config.ProfilePath(gym, "night"), "practice: {target: gx-ia, cockpit: false}\n")
	writeGymFile(t, config.ProfilePath(gym, "quick"), "practice: {minutes: 5}\n")

	for _, tc := range []struct {
		name string
		args []string
		want drillOptions
	}{
		{"selected profile over config", nil, drillOptions{exam: "gx-ia", durationMinutes: 35, profile: "night"}},
		{"flag profile", []string{"--profile", "quick"}, drillOptions{exam: "cka", durationMinutes: 5, openCockpit: true, profile: "quick"}},
		{"explicit flags over profile", []string{"cks", "15m", "--cockpit"}, drillOptions{exam: "cks", durationMinutes: 15, openCockpit: true, profile: "night"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newDrillCmd()
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			opts := drillOptions{}
			opts.profile, _ = cmd.Flags().GetString("profile")
			opts.openCockpit, _ = cmd.Flags().GetBool("cockpit")
			got, err := practiceSettings(cmd, cmd.Flags().Args(), opts)
			if err != nil || got != tc.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}

	cmd := newDrillCmd()
	if _, err := practiceSettings(cmd, nil, drillOptions{profile: "missing"}); err == nil {
		t.Fatal("unknown --profile should fail")
	}
}
