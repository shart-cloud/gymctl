//go:build ghostty

package instruction

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveDemo(t *testing.T) {
	if d, err := StartDemo("unrecognized", 80, 24); err == nil {
		d.Close()
		t.Fatal("allowed unknown demo")
	}
	for _, skill := range []string{"row-filtering", "weighted-totals"} {
		t.Run(skill, func(t *testing.T) {
			d, err := StartDemo(skill, 88, 40)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			wait := func(want string) {
				t.Helper()
				deadline := time.Now().Add(3 * time.Second)
				for time.Now().Before(deadline) {
					snap, _ := d.Snapshot(40)
					if strings.Contains(snap.Text, want) {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				snap, _ := d.Snapshot(40)
				t.Fatalf("missing %q in %s", want, snap.Text)
			}
			examples, err := Demonstrate(t.Context(), skill)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range examples {
				wait("$ " + e.Command)
				if _, err := d.WriteInput([]byte("\r")); err != nil {
					t.Fatal(err)
				}
			}
			wait("[practice] $")
			if _, err := d.WriteInput([]byte("wc -l < rentals.csv > count\r")); err != nil {
				t.Fatal(err)
			}
			wait("wc -l < rentals.csv")
			if _, err := d.WriteInput([]byte("echo done-$(cat count)\r")); err != nil {
				t.Fatal(err)
			}
			wait("done-5")
			d.Close()
			if _, err := os.Stat(d.dir); !os.IsNotExist(err) {
				t.Fatal("demo workspace remains")
			}
		})
	}
}
