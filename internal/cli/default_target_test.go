package cli

import (
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/scenario"
)

func TestDefaultCatalogTarget(t *testing.T) {
	entry := func(name, track string) scenario.CatalogEntry {
		ex := &scenario.Exercise{}
		ex.Metadata.Name, ex.Metadata.Track = name, track
		return scenario.CatalogEntry{Exercise: ex}
	}
	catalog := []scenario.CatalogEntry{entry("untracked", ""), entry("a-1", "alpha"), entry("b-1", "beta")}
	tests := []struct {
		name       string
		current    string
		entries    []scenario.CatalogEntry
		wantTarget string
		wantSource string
	}{
		{name: "current exercise's track wins", current: "b-1", entries: catalog, wantTarget: "beta", wantSource: "current exercise's track"},
		{name: "no current falls back to first track", entries: catalog, wantTarget: "alpha", wantSource: "first catalog track"},
		{name: "current outside catalog falls back", current: "gone-1", entries: catalog, wantTarget: "alpha", wantSource: "first catalog track"},
		{name: "prefer fundamentals to exams", entries: []scenario.CatalogEntry{entry("e", "cks"), entry("k", "k8s-fundamentals"), entry("d", "docker-fundamentals")}, wantTarget: "docker-fundamentals", wantSource: "fundamentals track"},
		{name: "Kubernetes only", entries: []scenario.CatalogEntry{entry("e", "cks"), entry("k", "k8s-fundamentals")}, wantTarget: "k8s-fundamentals", wantSource: "fundamentals track"},
		{name: "empty catalog", current: "b-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			if tt.current != "" {
				gym := filepath.Join(home, ".gym")
				if err := os.MkdirAll(gym, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(gym, "current"), []byte(tt.current+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			target, source := defaultCatalogTarget(tt.entries)
			if target != tt.wantTarget || source != tt.wantSource {
				t.Fatalf("got (%q, %q), want (%q, %q)", target, source, tt.wantTarget, tt.wantSource)
			}
		})
	}
}
