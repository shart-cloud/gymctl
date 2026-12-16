package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/focus"
	"gymctl/internal/runner"
)

func (g guidedStep) reload(path string) (*focus.Book, error) {
	b, err := focus.Load(path)
	if err != nil {
		return nil, err
	}
	rep := b.For(g.Step.Exercise).Active
	if b.Goal == nil || *b.Goal != g.Design || rep == nil || rep.Workspace != g.Workspace {
		return nil, fmt.Errorf("lesson changed; resume with gymctl learn")
	}
	return b, nil
}

func readSubmission(dir, file string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if os.IsNotExist(err) {
		return "", nil
	}
	return strings.TrimSpace(string(raw)), err
}

func practiceInShell(ctx context.Context, g guidedStep) (string, error) {
	answer, err := readSubmission(g.Workspace, "answer.txt")
	if err != nil {
		return "", err
	}
	checkpoint, err := readSubmission(g.Workspace, "checkpoint.txt")
	if err != nil {
		return "", err
	}
	if err := runner.PracticeShell(ctx, g.Workspace); err != nil {
		return "", fmt.Errorf("practice shell closed; resume with gymctl learn --live: %w", err)
	}
	next, err := readSubmission(g.Workspace, "answer.txt")
	if err != nil {
		return "", err
	}
	if next != "" && next != answer {
		return "check", nil
	}
	intermediate, err := readSubmission(g.Workspace, "checkpoint.txt")
	if err != nil {
		return "", err
	}
	if intermediate != "" && intermediate != checkpoint {
		return "p", nil
	}
	return "q", nil
}

func runGuidedShell(cmd *cobra.Command, path string, b *focus.Book, coach bool) error {
	out := cmd.OutOrStdout()
	solved, assisted, misses := 0, 0, 0
	defer func() {
		fmt.Fprintf(out, "Session · %d first-try passes · %d corrected or assisted · %d missed submissions\n", solved, assisted, misses)
	}()
	input := bufio.NewReader(cmd.InOrStdin())
	for {
		g, err := (learnOptions{}).activity(cmd, path, b)
		if err != nil {
			return err
		}
		if g.Step == nil {
			fmt.Fprintln(out, g.Feedback)
			return nil
		}
		g.Feedback = "Edit answer.txt and exit Bash to check. Change only checkpoint.txt to test a prerequisite. No change pauses the lesson."
		menu := "Enter opens Bash · d demonstrates · p checks checkpoint.txt · q pauses > "
		if b.For(g.Step.Exercise).Active.Review {
			g.Feedback = "Delayed review. Edit answer.txt and exit Bash to check. No change pauses the lesson."
			menu = "Enter opens Bash · q pauses > "
		}
		g.print(out, false)
		fmt.Fprint(out, menu)
		line, err := input.ReadString('\n')
		if err != nil {
			return err
		}
		action := strings.TrimSpace(line)
		switch action {
		case "":
			action, err = practiceInShell(cmd.Context(), g)
			if err != nil {
				return err
			}
		case "d", "p", "q":
		default:
			continue
		}
		if action == "q" {
			return nil
		}
		b, err = g.reload(path)
		if err != nil {
			return err
		}
		if action == "p" {
			probe, err := (learnOptions{probe: true}).activity(cmd, path, b)
			if err != nil {
				fmt.Fprintln(out, err)
			} else {
				fmt.Fprintln(out, probe.Feedback)
			}
			continue
		}
		if action == "d" {
			demo, err := (learnOptions{demo: true}).activity(cmd, path, b)
			if err != nil {
				fmt.Fprintln(out, err)
				continue
			}
			for i, s := range demo.Demo {
				fmt.Fprintf(out, "Demo %d · %s\n$ %s\nEnter to reveal output > ", i+1, s.Explanation, s.Command)
				if _, err := input.ReadString('\n'); err != nil {
					return err
				}
				fmt.Fprintln(out, s.Output)
			}
			continue
		}
		graded, err := (learnOptions{check: true, coach: coach}).activity(cmd, path, b)
		if err != nil {
			return err
		}
		switch graded.Outcome {
		case "retry":
			misses++
		case "assisted", "corrected":
			assisted++
		case "first-try", "reviewed":
			solved++
		}
		fmt.Fprintln(out, graded.Feedback)
	}
}
