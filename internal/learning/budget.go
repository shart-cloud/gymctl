package learning

// FitBudget preserves ranking order and skips exercises that exceed the remaining
// time. If none fit, return the top pick so callers can explain the overrun.
func FitBudget[T any](ranked []T, budget int, minutes func(T) int) []T {
	var plan []T
	for _, item := range ranked {
		cost := minutes(item)
		if cost > budget {
			continue
		}
		plan = append(plan, item)
		budget -= cost
		if budget <= 0 {
			break
		}
	}
	if len(plan) == 0 && len(ranked) > 0 {
		return []T{ranked[0]}
	}
	return plan
}
