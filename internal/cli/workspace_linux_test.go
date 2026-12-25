package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelocateWorkspaces(t *testing.T) {
	gym := filepath.Join(t.TempDir(), ".gym")
	old := filepath.Join(gym, "workdir")
	dir := filepath.Join(old, "mail")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	answer := filepath.Join(dir, "answer.txt")
	if err := os.WriteFile(answer, []byte("draft"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(answer)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := relocateWorkspaces(gym); err != nil {
			t.Fatal(err)
		}
	}
	target := captureWorkspaces(gym)
	if info, err := os.Stat(filepath.Dir(target)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("workspace parent: %v %v", info, err)
	}
	for _, path := range []string{answer, filepath.Join(target, "mail", "answer.txt")} {
		if info, err := os.Stat(path); err != nil || !os.SameFile(before, info) {
			t.Fatalf("lost original answer at %s: %v", path, err)
		}
	}
	if err := cleanWorkspaces(gym); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{old, target} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, got %v", path, err)
		}
	}
}

func TestRelocateWorkspacesCollision(t *testing.T) {
	gym := filepath.Join(t.TempDir(), ".gym")
	old := filepath.Join(gym, "workdir")
	dst := captureWorkspaces(gym)
	for _, dir := range []string{old, filepath.Join(dst, "kept")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := relocateWorkspaces(gym); err == nil || !strings.Contains(err.Error(), "move it aside") {
		t.Fatalf("expected existing destination to block migration, got %v", err)
	}
	if info, err := os.Lstat(old); err != nil || !info.IsDir() {
		t.Fatal("original workspace replaced")
	}
	if err := cleanWorkspaces(gym); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal("cleanup removed unrelated destination")
	}
}

func TestRelocateWorkspacesStaleEmptyDestination(t *testing.T) {
	gym := filepath.Join(t.TempDir(), ".gym")
	old := filepath.Join(gym, "workdir")
	dst := captureWorkspaces(gym)
	for _, dir := range []string{filepath.Join(old, "mail"), dst} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := relocateWorkspaces(gym); err != nil {
		t.Fatalf("empty leftover destination blocked migration: %v", err)
	}
	if target, err := os.Readlink(old); err != nil || target != dst {
		t.Fatalf("workdir link = %q, %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "mail")); err != nil {
		t.Fatalf("workspace not moved: %v", err)
	}
}
