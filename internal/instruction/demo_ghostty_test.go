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

// A pack-authored demo runs its catalog steps against the staged capture and
// leaves a shell with the capture variables exported.
func TestLivePackDemo(t *testing.T) {
	dir := t.TempDir()
	capture := dir + "/artifacts/demo.pcap"
	if err := os.MkdirAll(dir+"/artifacts", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capture, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := StartDemoTerminal(Demo{Skill: "tshark-fields", Dir: dir, Capture: capture, UserEnv: true, Steps: []DemoStep{
		{Say: "Size of the capture's file.", Command: `wc -c < "$DEMO_CAPTURE"`},
		{Say: "A failing command shows its status.", Command: `ls "$CAPTURE_FILE.missing" 2>/dev/null`},
	}}, 100, 40)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	wait := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if snap, _ := d.Snapshot(40); strings.Contains(snap.Text, want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		snap, _ := d.Snapshot(40)
		t.Fatalf("missing %q in %s", want, snap.Text)
	}
	wait("1/2  Size of the capture's file.")
	wait(`$ wc -c < "$DEMO_CAPTURE"`)
	if snap, _ := d.Snapshot(40); strings.Contains(snap.Text, "2/2") {
		t.Fatal("ran ahead of the learner")
	}
	if _, err := d.WriteInput([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	wait("2/2  A failing command shows its status.")
	if _, err := d.WriteInput([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	wait("exit status 2")
	wait("[practice] $")
	if _, err := d.WriteInput([]byte("echo same-$([ \"$DEMO_CAPTURE\" = \"$CAPTURE_FILE\" ] && cat \"$DEMO_CAPTURE\")\r")); err != nil {
		t.Fatal(err)
	}
	wait("same-0123456789")
	d.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("demo directory remains")
	}
}
