package agent

import (
	"slices"
	"testing"
)

func TestTeachingMCPArgs(t *testing.T) {
	r := RunRequest{TasksDir: "/pack"}
	if got := r.mcpArgs(); !slices.Equal(got, []string{"--tasks-dir", "/pack", "mcp"}) {
		t.Fatal(got)
	}
	r.Teaching = true
	r.ProgressFile = "/practice.db"
	if got := r.mcpArgs(); !slices.Equal(got, []string{"--tasks-dir", "/pack", "--progress-file", "/practice.db", "mcp", "--teach", "--learner"}) {
		t.Fatal(got)
	}
}
