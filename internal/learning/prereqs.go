package learning

import (
	"sort"
	"strings"

	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// IsCompleted reports whether an exercise is considered completed in pf.
// Both explicit status "completed" and v2 cold-pass skill-memory entries without
// an active lifecycle status satisfy prerequisites.
func IsCompleted(pf *progress.File, name string) bool {
	if pf == nil || pf.Exercises == nil {
		return false
	}
	st, ok := pf.Exercises[name]
	if !ok {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(st.Status), "completed") {
		return true
	}
	return strings.TrimSpace(st.Status) == "" && st.ColdPasses > 0
}

// IsInProgress reports whether an exercise is actively started or in progress.
func IsInProgress(pf *progress.File, name string) bool {
	if pf == nil || pf.Exercises == nil {
		return false
	}
	st, ok := pf.Exercises[name]
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(st.Status)) {
	case "in_progress", "started":
		return true
	default:
		return false
	}
}

// MissingPrerequisites returns the ordered, deduplicated list of prerequisite
// exercise names declared by ex that are not completed in pf.
func MissingPrerequisites(ex *scenario.Exercise, pf *progress.File) []string {
	if ex == nil || len(ex.Spec.Prerequisites) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(ex.Spec.Prerequisites))
	var missing []string
	for _, raw := range ex.Spec.Prerequisites {
		prereq := strings.TrimSpace(raw)
		if prereq == "" || seen[prereq] {
			continue
		}
		seen[prereq] = true
		if !IsCompleted(pf, prereq) {
			missing = append(missing, prereq)
		}
	}
	return missing
}

// IsLocked reports whether ex is locked behind unsatisfied prerequisites.
// Exercises that are already completed or currently in progress are not treated
// as locked so learners can resume active work or review completed skills.
func IsLocked(ex *scenario.Exercise, pf *progress.File) (bool, []string) {
	if ex == nil {
		return false, nil
	}
	name := ex.Metadata.Name
	if IsCompleted(pf, name) || IsInProgress(pf, name) {
		return false, nil
	}
	missing := MissingPrerequisites(ex, pf)
	return len(missing) > 0, missing
}

type unlockInfo struct {
	directImmediate       []string // Locked dependents where this exercise is the sole missing prerequisite.
	directPartial         []string // Locked dependents where this exercise is one of multiple missing prerequisites.
	transitiveLockedCount int      // Total unique locked in-scope exercises reachable downstream.
	foundationFor         []string // All in-scope exercises that list this exercise as a prerequisite.
}

// computeUnlockGraph analyzes the declared prerequisite edges among in-scope exercises
// to determine which exercises immediately unlock or advance locked downstream exercises.
// Graph traversal uses a visited set so cyclic declarations remain safe and deterministic.
func computeUnlockGraph(entries []scenario.CatalogEntry, missingByName map[string][]string, lockedSet map[string]bool) map[string]unlockInfo {
	// dependents[prereq] = sorted list of in-scope exercise names declaring prereq.
	dependents := make(map[string][]string)
	inScope := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Exercise == nil {
			continue
		}
		inScope[entry.Exercise.Metadata.Name] = true
	}

	for _, entry := range entries {
		if entry.Exercise == nil {
			continue
		}
		name := entry.Exercise.Metadata.Name
		seen := make(map[string]bool, len(entry.Exercise.Spec.Prerequisites))
		for _, raw := range entry.Exercise.Spec.Prerequisites {
			prereq := strings.TrimSpace(raw)
			if prereq == "" || prereq == name || seen[prereq] {
				continue
			}
			seen[prereq] = true
			if inScope[prereq] {
				dependents[prereq] = append(dependents[prereq], name)
			}
		}
	}
	for k := range dependents {
		sort.Strings(dependents[k])
	}

	out := make(map[string]unlockInfo, len(entries))
	for _, entry := range entries {
		if entry.Exercise == nil {
			continue
		}
		name := entry.Exercise.Metadata.Name
		deps := dependents[name]
		if len(deps) == 0 {
			continue
		}

		info := unlockInfo{
			foundationFor: append([]string(nil), deps...),
		}

		for _, dep := range deps {
			if !lockedSet[dep] {
				continue
			}
			missing := missingByName[dep]
			if !containsString(missing, name) {
				continue
			}
			if len(missing) == 1 {
				info.directImmediate = append(info.directImmediate, dep)
			} else {
				info.directPartial = append(info.directPartial, dep)
			}
		}

		// Count unique locked downstream exercises reachable from name while name is uncompleted.
		if len(info.directImmediate) > 0 || len(info.directPartial) > 0 {
			visited := map[string]bool{name: true}
			queue := make([]string, 0, len(info.directImmediate)+len(info.directPartial))
			for _, dep := range info.directImmediate {
				if !visited[dep] {
					visited[dep] = true
					queue = append(queue, dep)
				}
			}
			for _, dep := range info.directPartial {
				if !visited[dep] {
					visited[dep] = true
					queue = append(queue, dep)
				}
			}
			lockedReachable := 0
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				if lockedSet[cur] {
					lockedReachable++
				}
				for _, next := range dependents[cur] {
					if !visited[next] {
						visited[next] = true
						queue = append(queue, next)
					}
				}
			}
			info.transitiveLockedCount = lockedReachable
		}

		out[name] = info
	}

	return out
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
