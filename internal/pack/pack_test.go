package pack

import (
	"context"
	"os"
	"path/filepath"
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

	if err := Remove(gymDir, "test-pack", false); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	listed, _ = ListInstalled(gymDir)
	if len(listed) != 0 {
		t.Fatalf("expected 0 packs after remove, got %d", len(listed))
	}
}
