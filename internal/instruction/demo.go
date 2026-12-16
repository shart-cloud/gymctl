package instruction

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gymctl/internal/runner"
	"gymctl/internal/termemu"
)

type Example struct {
	Explanation string `json:"explanation"`
	Command     string `json:"command"`
	Output      string `json:"output"`
}

// Demonstrate works exclusively on a fictional rental ledger. The command
// arguments are fixed here, including the awk programs.
func Demonstrate(ctx context.Context, skill string) ([]Example, error) {
	dir, err := os.MkdirTemp("", "gymctl-rentals-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	steps, err := prepareDemo(dir, skill)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var examples []Example
	for _, step := range steps {
		name, args := "cat", []string{"rentals.csv"}
		if step.program != "" {
			name, args = "awk", []string{"-F,", step.program, "rentals.csv"}
		}
		output, err := runner.RunDemo(ctx, dir, name, args...)
		if err != nil {
			return nil, err
		}
		if output != step.want {
			return nil, fmt.Errorf("unexpected output from %s demonstration", name)
		}
		examples = append(examples, Example{step.why, step.command(), output})
	}
	return examples, nil
}

const data = "desk,state,hours,rate\nLake,open,8,5\nHill,closed,9,4\nLake,closed,3,7\nLake,closed,2,6\n"

type demoStep struct{ why, program, want string }

func prepareDemo(dir, skill string) ([]demoStep, error) {
	if err := os.WriteFile(filepath.Join(dir, "rentals.csv"), []byte(data), 0o600); err != nil {
		return nil, err
	}
	steps := []demoStep{
		{"Read the header. Which rows are closed rentals at Lake?", "", data[:len(data)-1]},
		{"Check both conditions before adding anything.", `$1=="Lake" && $2=="closed"`, "Lake,closed,3,7\nLake,closed,2,6"},
		{"Add the hours on just those two rows.", `$1=="Lake" && $2=="closed" { hours += $3 } END { print hours }`, "5"},
		{"Each rental has its own rate. Multiply within each row before summing the charges.", `$1=="Lake" && $2=="closed" { total += $3 * $4 } END { print total }`, "33"},
	}
	if skill == "row-filtering" {
		steps = steps[:3]
	} else if skill != "weighted-totals" {
		return nil, fmt.Errorf("no demo for %s", skill)
	}
	return steps, nil
}

func (s demoStep) command() string {
	if s.program == "" {
		return "cat rentals.csv"
	}
	return "awk -F, '" + s.program + "' rentals.csv"
}

// DemoTerminal owns a disposable directory and a PTY independent of the exercise.
type DemoTerminal struct {
	termemu.Terminal
	dir   string
	Skill string
}

func (d *DemoTerminal) Close() {
	d.Terminal.Close()
	_ = os.RemoveAll(d.dir)
}

func StartDemo(skill string, cols, rows uint16) (*DemoTerminal, error) {
	dir, err := os.MkdirTemp("", "gymctl-teaching-*")
	if err != nil {
		return nil, err
	}
	steps, err := prepareDemo(dir, skill)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	// Shell source is built exclusively from the fixed examples above.
	var script strings.Builder
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	for i, s := range steps {
		fmt.Fprintf(&script, "printf '%%s\\n' %s %s\n", quote(fmt.Sprintf("%d/%d  %s", i+1, len(steps), s.why)), quote("$ "+s.command()))
		script.WriteString("printf 'Predict the output. Enter to run > '\nIFS= read -r || exit\n")
		fmt.Fprintf(&script, "out=$(%s) && [[ $out == %s ]] || { echo 'Demo failed verification. Press F9 to close.'; exit 1; }\nprintf '%%s\\n\\n' \"$out\"\n", s.command(), quote(s.want))
	}
	script.WriteString("echo 'Your turn. Try the commands here. F8 returns to your exercise.'\nexport PS1='[practice] $ ' HISTFILE=/dev/null\nexec bash --noprofile --norc -i")
	term, err := termemu.Start(termemu.Options{Command: "bash", Args: []string{"--noprofile", "--norc", "-c", script.String()}, Dir: dir, Cols: cols, Rows: rows, CleanEnv: true, Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "LC_ALL=C"}})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &DemoTerminal{Terminal: term, dir: dir, Skill: skill}, nil
}
