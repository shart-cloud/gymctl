package cli

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"gymctl/internal/exam"
	"gymctl/internal/learning"
	"gymctl/internal/scenario"
)

type setupPrompt struct {
	input *bufio.Scanner
	out   io.Writer
}

func (p *setupPrompt) ask(question string) (string, error) {
	fmt.Fprint(p.out, question)
	if !p.input.Scan() {
		if err := p.input.Err(); err != nil {
			return "", fmt.Errorf("read setup choice: %w", err)
		}
		return "", fmt.Errorf("setup cancelled")
	}
	return strings.TrimSpace(p.input.Text()), nil
}

// Only offer exams backed by exercises in the installed packs.
func setupChoices(entries []scenario.CatalogEntry, preferred string) []string {
	var targets []string
	for _, e := range entries {
		if t := e.Exercise.Metadata.Track; t != "" && !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	dirs := resolveActiveExamsDirs()
	for _, id := range exam.AllIDs(dirs) {
		def, ok := exam.Resolve(id, dirs)
		if !ok || slices.Contains(targets, id) {
			continue
		}
		for _, e := range entries {
			if learning.MatchesExamTrack(e.Exercise, def) {
				targets = append(targets, id)
				break
			}
		}
	}
	slices.Sort(targets)
	if preferred != "" {
		if i := slices.Index(targets, preferred); i > 0 {
			copy(targets[1:i+1], targets[:i])
			targets[0] = preferred
		}
	}
	return targets
}

func (p *setupPrompt) practice(entries []scenario.CatalogEntry, target string, minutes int) (string, int, error) {
	targets := setupChoices(entries, target)
	if len(targets) > 1 {
		fmt.Fprintln(p.out, "What would you like to practice?")
		for i, t := range targets {
			label := t
			switch t {
			case "docker-fundamentals":
				label = "Learn Docker (docker-fundamentals)"
			case "k8s-fundamentals":
				label = "Learn Kubernetes (k8s-fundamentals)"
			case "cka", "cks":
				label = "Prepare for " + strings.ToUpper(t) + " (" + t + ")"
			}
			fmt.Fprintf(p.out, "  %2d  %s\n", i+1, label)
		}
		for {
			answer, err := p.ask(fmt.Sprintf("Track or exam (number or name) [%s]: ", target))
			if err != nil {
				return "", 0, err
			}
			if answer == "" {
				break
			}
			if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(targets) {
				target = targets[n-1]
				break
			}
			if slices.Contains(targets, strings.ToLower(answer)) {
				answer = strings.ToLower(answer)
			}
			if slices.Contains(targets, answer) {
				target = answer
				break
			}
			fmt.Fprintln(p.out, "Choose a listed track or exam.")
		}
	}
	minimum := shortestTargetMinutes(entries, target)
	if minimum > minutes {
		fmt.Fprintf(p.out, "The shortest exercise in %s takes about %d minutes.\n", target, minimum)
		minutes = minimum
	}
	for {
		answer, err := p.ask(fmt.Sprintf("Daily minutes for %s [%d]: ", target, minutes))
		if err != nil {
			return "", 0, err
		}
		if answer == "" {
			return target, minutes, nil
		}
		if n, err := strconv.Atoi(answer); err == nil && n > 0 {
			return target, n, nil
		}
		fmt.Fprintln(p.out, "Enter a positive number of minutes.")
	}
}

func shortestTargetMinutes(entries []scenario.CatalogEntry, target string) int {
	var definition *exam.Definition
	if def, ok := exam.Resolve(target, resolveActiveExamsDirs()); ok {
		definition = &def
	}
	scope, _ := learning.ResolveScope(target, entries, definition, false)
	shortest := 0
	for _, e := range entries {
		if learning.MatchesScope(e.Exercise, scope) {
			cost := learning.EstimatedMinutes(e.Exercise.Spec.EstimatedTime)
			if shortest == 0 || cost < shortest {
				shortest = cost
			}
		}
	}
	return shortest
}
