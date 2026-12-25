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

// DemoStep is one command of a worked example and what to tell the learner
// before it runs.
type DemoStep struct {
	Say     string
	Command string
	// Want is the exact output a built-in step must produce. Pack-authored
	// steps leave it empty and are shown as they run.
	Want string
}

// Demo is a worked example. Its commands come from this package or from an
// installed pack's skill catalog, never from a coach or an MCP caller: callers
// name a skill and the commands are looked up.
type Demo struct {
	Skill string
	Steps []DemoStep
	// Files are written into the demo directory before the first step.
	Files map[string]string
	// Dir is an existing directory to run in. It is deleted when the demo
	// ends. Empty means a new temporary directory.
	Dir string
	// Capture is a capture file the steps read, exported to them as
	// $DEMO_CAPTURE and $CAPTURE_FILE.
	Capture string
	// UserEnv runs the steps with the learner's own HOME and PATH. Pack demos
	// need it to find tools such as tshark; built-in demos run in a bare
	// environment.
	UserEnv bool
}

const data = "desk,state,hours,rate\nLake,open,8,5\nHill,closed,9,4\nLake,closed,3,7\nLake,closed,2,6\n"

// BuiltinDemo returns the fixed worked example for a built-in skill. It works
// exclusively on a fictional rental ledger, and the awk programs are fixed
// here.
func BuiltinDemo(skill string) (Demo, bool) {
	if !IsBuiltinSkill(skill) {
		return Demo{}, false
	}
	awk := func(program string) string { return "awk -F, '" + program + "' rentals.csv" }
	steps := []DemoStep{
		{"Read the header. Which rows are closed rentals at Lake?", "cat rentals.csv", data[:len(data)-1]},
		{"Check both conditions before adding anything.", awk(`$1=="Lake" && $2=="closed"`), "Lake,closed,3,7\nLake,closed,2,6"},
		{"Add the hours on just those two rows.", awk(`$1=="Lake" && $2=="closed" { hours += $3 } END { print hours }`), "5"},
		{"Each rental has its own rate. Multiply within each row before summing the charges.", awk(`$1=="Lake" && $2=="closed" { total += $3 * $4 } END { print total }`), "33"},
	}
	if skill == SkillRowFiltering {
		steps = steps[:3]
	}
	return Demo{Skill: skill, Steps: steps, Files: map[string]string{"rentals.csv": data}}, true
}

// prepare creates or adopts the demo directory and writes the demo's files.
// The caller owns the returned directory and removes it.
func (d Demo) prepare(pattern string) (string, error) {
	if len(d.Steps) == 0 {
		if d.Dir != "" {
			_ = os.RemoveAll(d.Dir)
		}
		return "", fmt.Errorf("no demo for %s", d.Skill)
	}
	dir := d.Dir
	if dir == "" {
		var err error
		if dir, err = os.MkdirTemp("", pattern); err != nil {
			return "", err
		}
	}
	for name, content := range d.Files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// env is the environment of the demo's commands. home is used unless the
// demo runs with the learner's own environment.
func (d Demo) env(home string) []string {
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C"}
	if d.UserEnv {
		env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
		for _, name := range []string{"LANG", "LC_ALL", "USER", "LOGNAME"} {
			if value := os.Getenv(name); value != "" {
				env = append(env, name+"="+value)
			}
		}
	}
	if d.Capture != "" {
		env = append(env, "DEMO_CAPTURE="+d.Capture, "CAPTURE_FILE="+d.Capture)
	}
	return env
}

// Run executes every step without a terminal and returns what each printed.
// A built-in step must print exactly what it was written to print.
func (d Demo) Run(ctx context.Context) ([]Example, error) {
	dir, err := d.prepare("gymctl-demo-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var examples []Example
	for i, step := range d.Steps {
		args := append(d.env(dir), "bash", "--noprofile", "--norc", "-c", step.Command)
		output, err := runner.RunDemo(ctx, dir, "env", args...)
		if err != nil {
			return nil, fmt.Errorf("demo step %d: %w", i+1, err)
		}
		if step.Want != "" && output != step.Want {
			return nil, fmt.Errorf("unexpected output from demonstration step %d", i+1)
		}
		examples = append(examples, Example{step.Say, step.Command, output})
	}
	return examples, nil
}

// Demonstrate runs the built-in worked example for a skill.
func Demonstrate(ctx context.Context, skill string) ([]Example, error) {
	d, ok := BuiltinDemo(skill)
	if !ok {
		return nil, fmt.Errorf("no demo for %s", skill)
	}
	return d.Run(ctx)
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

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

// script is the shell source of the interactive demo. It is built only from
// the demo's own steps.
func (d Demo) script() string {
	var script strings.Builder
	for i, s := range d.Steps {
		say := fmt.Sprintf("%d/%d", i+1, len(d.Steps))
		if s.Say != "" {
			say += "  " + s.Say
		}
		fmt.Fprintf(&script, "printf '%%s\\n' %s %s\n", shellQuote(say), shellQuote("$ "+s.Command))
		script.WriteString("printf 'Predict the output. Enter to run > '\nIFS= read -r || exit\n")
		run := "bash --noprofile --norc -c " + shellQuote(s.Command)
		if s.Want != "" {
			fmt.Fprintf(&script, "out=$(%s) && [[ $out == %s ]] || { echo 'Demo failed verification. Press F9 to close.'; exit 1; }\nprintf '%%s\\n\\n' \"$out\"\n", run, shellQuote(s.Want))
			continue
		}
		fmt.Fprintf(&script, "%s\nstatus=$?\n[[ $status -eq 0 ]] || printf 'exit status %%s\\n' \"$status\"\nprintf '\\n'\n", run)
	}
	script.WriteString("echo 'Your turn. Try the commands here. F8 returns to your exercise.'\n")
	if d.Capture != "" {
		script.WriteString("echo 'The capture is $DEMO_CAPTURE.'\n")
	}
	script.WriteString("export PS1='[practice] $ ' HISTFILE=/dev/null\nexec bash --noprofile --norc -i")
	return script.String()
}

// StartDemoTerminal runs a demo step by step in its own PTY. The learner
// presses Enter before each command and gets a shell in the demo directory
// afterwards.
func StartDemoTerminal(d Demo, cols, rows uint16) (*DemoTerminal, error) {
	dir, err := d.prepare("gymctl-teaching-*")
	if err != nil {
		return nil, err
	}
	term, err := termemu.Start(termemu.Options{Command: "bash", Args: []string{"--noprofile", "--norc", "-c", d.script()}, Dir: dir, Cols: cols, Rows: rows, CleanEnv: true, Env: d.env(dir)})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &DemoTerminal{Terminal: term, dir: dir, Skill: d.Skill}, nil
}

// StartDemo opens the built-in worked example for a skill.
func StartDemo(skill string, cols, rows uint16) (*DemoTerminal, error) {
	d, ok := BuiltinDemo(skill)
	if !ok {
		return nil, fmt.Errorf("no demo for %s", skill)
	}
	return StartDemoTerminal(d, cols, rows)
}
