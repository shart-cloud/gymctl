package pack

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackRegistryLifecycle(t *testing.T) {
	gymDir := t.TempDir()
	packRoot := t.TempDir()

	if err := os.MkdirAll(filepath.Join(packRoot, "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(packRoot, "exams"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `apiVersion: gym.jerry.io/v1
kind: Pack
metadata:
  name: test-pack
  version: "0.1.0"
  title: "Test Pack"
spec:
  tasksDir: tasks
  examsDir: exams
  requires:
    tools: [sh]
    optional: [definitely-nonexistent-binary-xyz]
  workspaceEnv:
    - name: PCAP
      globs: ["artifacts/*.pcap"]
      whenSingle: true
    - name: EVTX
      globs: ["artifacts/*.evtx"]
      whenSingle: true
`
	if err := os.WriteFile(filepath.Join(packRoot, ManifestFilename), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	installed, err := Add(context.Background(), gymDir, packRoot, "")
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if installed.Binding.Name != "test-pack" {
		t.Fatalf("expected name test-pack, got %q", installed.Binding.Name)
	}
	if installed.ExamsDir != filepath.Join(packRoot, "exams") {
		t.Fatalf("unexpected exams dir: %s", installed.ExamsDir)
	}

	listed, err := ListInstalled(gymDir)
	if err != nil {
		t.Fatalf("ListInstalled failed: %v", err)
	}
	if len(listed) != 1 || listed[0].Binding.Name != "test-pack" {
		t.Fatalf("unexpected listed packs: %+v", listed)
	}

	// Doctor should find `sh` and mark the bogus optional binary missing.
	statuses := Doctor(listed[0])
	if len(statuses) != 2 {
		t.Fatalf("expected 2 doctor statuses, got %d", len(statuses))
	}
	if !statuses[0].Found || !statuses[0].Required {
		t.Fatalf("expected sh to be found & required, got %+v", statuses[0])
	}
	if statuses[1].Found || statuses[1].Required {
		t.Fatalf("expected bogus tool to be missing & optional, got %+v", statuses[1])
	}

	// FindPackRoot should walk up from tasks subdir.
	foundRoot, foundManifest := FindPackRoot(filepath.Join(packRoot, "tasks"))
	if foundRoot != packRoot || foundManifest == nil || foundManifest.Metadata.Name != "test-pack" {
		t.Fatalf("FindPackRoot failed: root=%q manifest=%+v", foundRoot, foundManifest)
	}

	// WorkspaceEnv should resolve single matching files.
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	evtxPath := filepath.Join(ws, "artifacts", "sysmon.evtx")
	if err := os.WriteFile(evtxPath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := ResolveWorkspaceEnv(ws, installed.Manifest.Spec.WorkspaceEnv)
	if env["EVTX"] != evtxPath {
		t.Fatalf("expected EVTX=%s, got %+v", evtxPath, env)
	}
	if _, ok := env["PCAP"]; ok {
		t.Fatalf("did not expect PCAP when no pcap exists")
	}

	if err := Remove(t.Context(), gymDir, "test-pack", false); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	listed, _ = ListInstalled(gymDir)
	if len(listed) != 0 {
		t.Fatalf("expected 0 packs after remove, got %d", len(listed))
	}
}

func TestAddRejectsDifferentOrigin(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	gymDir := t.TempDir()
	dest := filepath.Join(gymDir, "packs", "labs")
	for _, args := range [][]string{
		{"init", "-q", dest},
		{"-C", dest, "remote", "add", "origin", "https://packs.invalid/red/labs"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	_, err := Add(t.Context(), gymDir, "https://packs.invalid/blue/labs", "")
	if err == nil || !strings.Contains(err.Error(), "different origin") {
		t.Fatalf("expected origin conflict before pull, got %v", err)
	}
}

func TestConcurrentRegistryUpdates(t *testing.T) {
	gymDir, root := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := Add(ctx, gymDir, root, "old"); err != nil {
		t.Fatal(err)
	}
	const count = 8
	start := make(chan struct{})
	results := make(chan error, count+1)
	for i := range count {
		go func() {
			<-start
			_, err := Add(ctx, gymDir, root, fmt.Sprintf("new-%d", i))
			results <- err
		}()
	}
	go func() {
		<-start
		results <- Remove(ctx, gymDir, "old", false)
	}()
	close(start)
	for range count + 1 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	reg, err := LoadRegistry(gymDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Packs) != count {
		t.Fatalf("expected %d registrations, got %v", count, reg.Packs)
	}
	for i, binding := range reg.Packs {
		if binding.Name != fmt.Sprintf("new-%d", i) {
			t.Fatalf("unexpected registration at %d: %s", i, binding.Name)
		}
	}
}
