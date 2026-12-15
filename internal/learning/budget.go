package learning

// FitBudget preserves ranking order and skips exercises that exceed the remaining
// time. If none fit, it returns an empty plan and the shortest available duration.
func FitBudget[T any](ranked []T, budget int, minutes func(T) int) ([]T, int) {
	var plan []T
	shortest := 0
	for _, item := range ranked {
		cost := minutes(item)
		if cost > budget {
			if shortest == 0 || cost < shortest {
				shortest = cost
			}
			continue
		}
		plan = append(plan, item)
		budget -= cost
		if budget <= 0 {
			break
		}
	}
	if len(plan) > 0 {
		return plan, 0
	}
	return nil, shortest
}
