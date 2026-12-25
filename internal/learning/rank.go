package learning

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

// Evaluate computes readiness metrics and a deterministic, prerequisite-aware
// ranked list of unlocked recommendations for the given input.
func Evaluate(in Input) Evaluation {
	pf := in.Progress
	if pf == nil {
		pf = &progress.File{Exercises: map[string]progress.ExerciseStatus{}}
	}
	now := in.Now.UTC()

	filtered := FilterScaffold(in.Entries, in.IncludeScaffold)
	matched := make([]scenario.CatalogEntry, 0, len(filtered))
	for _, entry := range filtered {
		if MatchesScope(entry.Exercise, in.Scope) {
			matched = append(matched, entry)
		}
	}

	type domAgg struct {
		name       string
		weight     int
		ready      int
		rusty      int
		learning   int
		unseen     int
		total      int
		coldSolved int
		scoreSum   float64
	}

	domMap := make(map[string]*domAgg)
	var domainOrder []string
	maxDomainWeight := 1

	switch {
	case in.Scope.Exam != nil:
		for _, d := range in.Scope.Exam.Domains {
			w := d.Weight
			if w <= 0 {
				w = 10
			}
			domMap[d.Name] = &domAgg{name: d.Name, weight: w}
			if w > maxDomainWeight {
				maxDomainWeight = w
			}
		}
		domainOrder = append(domainOrder, in.Scope.Exam.DomainOrder...)
	case in.Scope.Target != "":
		name := strings.ToUpper(in.Scope.Target)
		domMap[name] = &domAgg{name: name, weight: 100}
		domainOrder = []string{name}
		maxDomainWeight = 100
	}

	domainFor := func(ex *scenario.Exercise) string {
		if in.Scope.Exam != nil {
			return ClassifyDomain(ex, *in.Scope.Exam)
		}
		if in.Scope.Target != "" {
			return strings.ToUpper(in.Scope.Target)
		}
		track := strings.TrimSpace(ex.Metadata.Track)
		if track == "" {
			return "GENERAL"
		}
		return strings.ToUpper(track)
	}

	// Track per-exercise state while aggregating domain metrics across ALL matched
	// non-scaffold exercises (including locked ones so readiness metrics stay honest).
	type candidateMeta struct {
		entry          scenario.CatalogEntry
		domain         string
		estMin         int
		targetSec      int64
		status         progress.ExerciseStatus
		readiness      string
		retrievability float64
		inProgress     bool
	}

	unlockedMeta := make([]candidateMeta, 0, len(matched))
	locked := make([]LockedExercise, 0)
	lockedSet := make(map[string]bool)
	missingByName := make(map[string][]string)

	for _, entry := range matched {
		ex := entry.Exercise
		domName := domainFor(ex)
		da, ok := domMap[domName]
		if !ok {
			w := 10
			if in.Scope.Exam == nil && in.Scope.Target == "" {
				w = 100
			}
			da = &domAgg{name: domName, weight: w}
			domMap[domName] = da
			if w > maxDomainWeight {
				maxDomainWeight = w
			}
		}

		estMin := EstimatedMinutes(ex.Spec.EstimatedTime)
		targetSec := int64(estMin) * 60
		st := pf.Exercises[ex.Metadata.Name]
		state := progress.ReadinessAt(st, now, targetSec)
		ret := progress.Retrievability(st, now)

		da.total++
		if st.ColdPasses > 0 || (st.Attempts == 0 && strings.EqualFold(st.Status, "completed") && st.HintsUsed == 0) {
			da.coldSolved++
		}

		switch state {
		case progress.ReadinessExamReady:
			da.ready++
			da.scoreSum += 100
		case progress.ReadinessRusty:
			da.rusty++
			da.scoreSum += 55
		case progress.ReadinessLearning:
			da.learning++
			if progress.AwaitingRepeat(st, now, targetSec) {
				// One on-pace cold solve: most of the way, pending its repeat.
				da.scoreSum += 65
			} else {
				da.scoreSum += 30
			}
		default:
			da.unseen++
		}

		if isLocked, missing := IsLocked(ex, pf); isLocked {
			lockedSet[ex.Metadata.Name] = true
			missingByName[ex.Metadata.Name] = missing
			locked = append(locked, LockedExercise{
				Entry:                entry,
				Domain:               domName,
				MissingPrerequisites: missing,
			})
			continue
		}

		unlockedMeta = append(unlockedMeta, candidateMeta{
			entry:          entry,
			domain:         domName,
			estMin:         estMin,
			targetSec:      targetSec,
			status:         st,
			readiness:      state,
			retrievability: ret,
			inProgress:     IsInProgress(pf, ex.Metadata.Name),
		})
	}

	if len(domainOrder) == 0 {
		for k := range domMap {
			domainOrder = append(domainOrder, k)
		}
		sort.Strings(domainOrder)
	}

	domainCoverage := make(map[string]float64, len(domMap))
	domainWeight := make(map[string]int, len(domMap))
	domSummaries := make([]DomainMetrics, 0, len(domainOrder))
	weightedScore := 0.0
	weightSum := 0.0
	totReady, totRusty, totLearning, totUnseen := 0, 0, 0, 0

	for _, name := range domainOrder {
		da := domMap[name]
		if da == nil {
			continue
		}
		domPct := 0
		coldPct := 0
		if da.total > 0 {
			domPct = int(math.Round(da.scoreSum / float64(da.total)))
			coldPct = (da.coldSolved * 100) / da.total
		}
		domainCoverage[name] = float64(domPct)
		domainWeight[name] = da.weight
		weightedScore += float64(domPct) * float64(da.weight)
		weightSum += float64(da.weight)

		totReady += da.ready
		totRusty += da.rusty
		totLearning += da.learning
		totUnseen += da.unseen

		domSummaries = append(domSummaries, DomainMetrics{
			Domain:       name,
			Weight:       da.weight,
			Ready:        da.ready,
			Rusty:        da.rusty,
			Learning:     da.learning,
			Unseen:       da.unseen,
			Total:        da.total,
			ColdPassPct:  coldPct,
			ReadinessPct: domPct,
		})
	}

	overallPct := 0
	if weightSum > 0 {
		overallPct = int(math.Round(weightedScore / weightSum))
	}
	passTarget := in.Scope.PassingPct
	if passTarget <= 0 {
		passTarget = 70
	}

	verdict := "NOT READY"
	switch {
	case overallPct >= passTarget+10 && totRusty == 0:
		verdict = "EXAM READY"
	case overallPct >= passTarget:
		verdict = "BORDERLINE READY"
	case overallPct >= passTarget/2:
		verdict = "BUILDING"
	}

	// Build supporting deterministic indexes for ranking and explanations.
	telByTopic := buildTelemetryMap(in.Telemetry)
	unlockGraph := computeUnlockGraph(matched, missingByName, lockedSet)
	lastAttempts := indexLastAttempts(pf.AttemptLog)

	useDomainScoring := in.Scope.Exam != nil || in.Scope.Target != ""
	useDomainWeights := in.Scope.Exam != nil && len(in.Scope.Exam.Domains) > 1

	recs := make([]Recommendation, 0, len(unlockedMeta))
	for _, m := range unlockedMeta {
		ex := m.entry.Exercise
		name := ex.Metadata.Name
		info := unlockGraph[name]
		lastAtt, hasLastAtt := lastAttempts[name]

		domWeakness := 0.0
		domWeightBonus := 0.0
		if useDomainScoring {
			domWeakness = (100.0 - domainCoverage[m.domain]) / 100.0
			if useDomainWeights && maxDomainWeight > 0 {
				domWeightBonus = domWeakness * (float64(domainWeight[m.domain]) / float64(maxDomainWeight)) * 10.0
			}
		}

		priority := 0.0
		var reasons []string
		awaitingRepeat := !m.inProgress && progress.AwaitingRepeat(m.status, now, m.targetSec)

		switch {
		case awaitingRepeat:
			// Solved once, cold and on pace. The repeat that makes it
			// exam-ready is scheduled, so it ranks just above maintenance.
			priority = 150 + (1.0-m.retrievability)*40
			reasons = append(reasons, awaitingRepeatReason(m.status))

		case m.readiness == progress.ReadinessRusty:
			priority = 400 + (1.0-m.retrievability)*100 + domWeakness*25 + domWeightBonus
			if m.inProgress {
				priority += 15
				reasons = append(reasons, "in progress")
			}
			if useDomainScoring {
				reasons = append(reasons, fmt.Sprintf("rusty (%.0f%% retention · %s)", m.retrievability*100, m.domain))
			} else {
				reasons = append(reasons, fmt.Sprintf("rusty (%.0f%% retention · overdue for review)", m.retrievability*100))
			}
			if len(info.foundationFor) > 0 {
				priority += math.Min(20.0, float64(len(info.foundationFor))*10.0)
				reasons = append(reasons, formatFoundationReason(info.foundationFor))
			}

		case m.readiness == progress.ReadinessLearning:
			priority = 300 + domWeakness*40 + domWeightBonus
			subBoost, subReason := diagnoseLearningState(m.status, m.inProgress, hasLastAtt, lastAtt, m.estMin, m.targetSec, pf, name)
			priority += subBoost
			if useDomainScoring {
				reasons = append(reasons, fmt.Sprintf("%s (%s)", subReason, m.domain))
			} else {
				reasons = append(reasons, subReason)
			}

		case m.readiness == progress.ReadinessUnseen:
			priority = 200 + domWeakness*60 + domWeightBonus
			if in.Scope.Exam != nil {
				if domainCoverage[m.domain] < 50 {
					reasons = append(reasons, fmt.Sprintf("unseen · weak domain %s (%.0f%%)", m.domain, domainCoverage[m.domain]))
				} else {
					reasons = append(reasons, fmt.Sprintf("unseen · %s", m.domain))
				}
			} else if track := strings.TrimSpace(ex.Metadata.Track); track != "" {
				reasons = append(reasons, fmt.Sprintf("unseen · next in %s", track))
			} else {
				reasons = append(reasons, "unseen · next in curriculum")
			}

		default:
			priority = 100 + (1.0-m.retrievability)*80
			if m.inProgress {
				priority += 15
				reasons = append(reasons, "in progress")
			}
			reasons = append(reasons, fmt.Sprintf("maintenance review (%.0f%% retention)", m.retrievability*100))
		}

		// Boost uncompleted exercises that unlock locked downstream exercises in scope.
		var directUnlocks []string
		transitiveCount := 0
		if !IsCompleted(pf, name) && info.transitiveLockedCount > 0 {
			directUnlocks = append(directUnlocks, info.directImmediate...)
			transitiveCount = info.transitiveLockedCount
			immediateCount := len(info.directImmediate)
			partialCount := len(info.directPartial)
			downstreamExtra := max(0, transitiveCount-immediateCount-partialCount)

			unlockBoost := float64(immediateCount)*20.0 + float64(partialCount)*12.0 + float64(downstreamExtra)*8.0
			priority += math.Min(45.0, unlockBoost)
			reasons = append(reasons, formatUnlockReason(info.directImmediate, info.directPartial, transitiveCount))
		}

		// Telemetry boost for weak / slow topics (deterministic tie-broken).
		if len(telByTopic) > 0 {
			boost, note := evaluateTelemetry(ex, m.domain, telByTopic)
			priority += boost
			if note != "" {
				reasons = append([]string{note}, reasons...)
			}
		}

		priority = math.Round(priority*10000) / 10000

		recs = append(recs, Recommendation{
			Entry:                 m.entry,
			Domain:                m.domain,
			EstimatedMinutes:      m.estMin,
			Readiness:             m.readiness,
			AwaitingRepeat:        awaitingRepeat,
			Retrievability:        m.retrievability,
			Priority:              priority,
			InProgress:            m.inProgress,
			DirectUnlocks:         directUnlocks,
			TransitiveUnlockCount: transitiveCount,
			FoundationFor:         info.foundationFor,
			Reasons:               reasons,
			Reason:                strings.Join(reasons, " · "),
		})
	}

	sort.Slice(recs, func(i, j int) bool {
		if recs[i].Priority != recs[j].Priority {
			return recs[i].Priority > recs[j].Priority
		}
		return CompareCurriculumOrder(recs[i].Entry.Exercise, recs[j].Entry.Exercise) < 0
	})

	sort.Slice(locked, func(i, j int) bool {
		return CompareCurriculumOrder(locked[i].Entry.Exercise, locked[j].Entry.Exercise) < 0
	})

	targetID := in.Scope.Target
	targetName := in.Scope.Name
	if targetName == "" {
		if targetID != "" {
			targetName = strings.ToUpper(targetID)
		} else {
			targetName = "All Tracks"
		}
	}

	return Evaluation{
		Target:              targetID,
		Name:                targetName,
		OverallReadinessPct: overallPct,
		PassingTargetPct:    passTarget,
		Verdict:             verdict,
		Ready:               totReady,
		Rusty:               totRusty,
		Learning:            totLearning,
		Unseen:              totUnseen,
		Total:               len(matched),
		Domains:             domSummaries,
		Recommendations:     recs,
		Locked:              locked,
	}
}

// RecommendNext derives the single next recommendation for `gymctl next` from
// the same unified Evaluation used by `readiness` and `practice`.
func RecommendNext(in Input) NextDecision {
	return Evaluate(in).Next(in.Progress)
}

// Next reuses a ranking already computed for readiness or a dashboard.
func (eval Evaluation) Next(pf *progress.File) NextDecision {

	completed := 0
	for _, rec := range eval.Recommendations {
		if IsCompleted(pf, rec.Entry.Exercise.Metadata.Name) {
			completed++
		}
	}

	dec := NextDecision{
		Target:     eval.Target,
		TargetName: eval.Name,
		Locked:     eval.Locked,
		Total:      eval.Total,
		Completed:  completed,
	}

	if eval.Total == 0 {
		dec.Action = NextActionEmpty
		return dec
	}

	// 1. Always resume an active in-progress exercise first (highest priority if multiple).
	for i := range eval.Recommendations {
		if eval.Recommendations[i].InProgress {
			rec := eval.Recommendations[i]
			dec.Action = NextActionResume
			dec.Recommendation = &rec
			return dec
		}
	}

	// 2. Otherwise recommend the highest-priority actionable exercise (rusty, learning, or unseen).
	// One awaiting its scheduled repeat is not actionable until that repeat is due.
	for i := range eval.Recommendations {
		if eval.Recommendations[i].Actionable() {
			rec := eval.Recommendations[i]
			dec.Action = NextActionStart
			dec.Recommendation = &rec
			return dec
		}
	}

	// 3. No actionable unlocked exercises remain. If none are locked, everything is complete & fresh!
	if len(eval.Locked) == 0 {
		dec.Action = NextActionAllComplete
		if len(eval.Recommendations) > 0 {
			maint := eval.Recommendations[0]
			dec.Maintenance = &maint
		}
		return dec
	}

	// 4. Only locked exercises remain pending prerequisites.
	dec.Action = NextActionAllLocked
	return dec
}

func indexLastAttempts(log []progress.AttemptRecord) map[string]progress.AttemptRecord {
	if len(log) == 0 {
		return nil
	}
	out := make(map[string]progress.AttemptRecord)
	times := make(map[string]time.Time)
	for _, rec := range log {
		name := strings.TrimSpace(rec.Exercise)
		if name == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339, rec.CompletedAt)
		prevTS, hadPrev := times[name]
		if !hadPrev || err != nil || prevTS.IsZero() || !ts.Before(prevTS) {
			out[name] = rec
			if err == nil {
				times[name] = ts
			}
		}
	}
	return out
}

// awaitingRepeatReason explains why a once-solved exercise is not exam-ready
// yet and when its confirming repeat falls due.
func awaitingRepeatReason(st progress.ExerciseStatus) string {
	if due, err := time.Parse(time.RFC3339, st.NextReviewAt); err == nil {
		return fmt.Sprintf("solved once · repeat due %s to confirm exam-ready", due.Format("2006-01-02"))
	}
	return "solved once · one more cold solve confirms exam-ready"
}

func diagnoseLearningState(
	st progress.ExerciseStatus,
	inProgress bool,
	hasLastAtt bool,
	lastAtt progress.AttemptRecord,
	estMin int,
	targetSec int64,
	pf *progress.File,
	name string,
) (float64, string) {
	if inProgress {
		if hasLastAtt && !lastAtt.Passed {
			return 25, "in progress · last attempt failed"
		}
		if st.Attempts > 0 && st.ColdPasses == 0 {
			return 15, "in progress · needs cold solve"
		}
		return 15, "in progress"
	}

	if !IsCompleted(pf, name) && st.Attempts > 0 {
		if hasLastAtt && !lastAtt.Passed {
			return 15, "last attempt failed · needs passing solve"
		}
		return 15, "needs passing solve"
	}

	paceBudget := targetSec
	if st.ColdPasses >= 2 {
		paceBudget = int64(float64(targetSec) * 1.15)
	}
	if st.ColdPasses > 0 && st.MedianColdSeconds > paceBudget {
		medMin := int(math.Round(float64(st.MedianColdSeconds) / 60.0))
		if medMin < 1 {
			medMin = 1
		}
		return 0, fmt.Sprintf("slow cold solve (median %dm vs %dm target)", medMin, estMin)
	}

	hints := st.HintsUsed
	if hasLastAtt && lastAtt.HintsUsed > hints {
		hints = lastAtt.HintsUsed
	}
	usedCoach := hasLastAtt && lastAtt.CoachTierUsed > 0
	switch {
	case hints > 0 && usedCoach:
		return 5, "assisted solve (hints + coach) · needs cold solve"
	case hints > 0:
		unit := "hint"
		if hints != 1 {
			unit = "hints"
		}
		return 5, fmt.Sprintf("assisted solve (%d %s) · needs cold solve", hints, unit)
	case usedCoach:
		return 5, "assisted solve (coach) · needs cold solve"
	default:
		return 5, "needs fast cold solve"
	}
}

func formatUnlockReason(immediate, partial []string, total int) string {
	if len(immediate) == 1 {
		if total > 1 {
			return fmt.Sprintf("unlocks %s (+%d downstream)", immediate[0], total-1)
		}
		return fmt.Sprintf("unlocks %s", immediate[0])
	}
	if len(immediate) > 1 {
		shown := immediate
		suffix := ""
		if len(shown) > 2 {
			shown = shown[:2]
			suffix = ", ..."
		}
		return fmt.Sprintf("unlocks %d exercises (%s%s)", total, strings.Join(shown, ", "), suffix)
	}
	if len(partial) == 1 {
		if total > 1 {
			return fmt.Sprintf("helps unlock %s (+%d downstream)", partial[0], total-1)
		}
		return fmt.Sprintf("helps unlock %s", partial[0])
	}
	if len(partial) > 1 {
		shown := partial
		suffix := ""
		if len(shown) > 2 {
			shown = shown[:2]
			suffix = ", ..."
		}
		return fmt.Sprintf("helps unlock %d exercises (%s%s)", total, strings.Join(shown, ", "), suffix)
	}
	return ""
}

func formatFoundationReason(dependents []string) string {
	if len(dependents) == 1 {
		return fmt.Sprintf("prerequisite for %s", dependents[0])
	}
	return fmt.Sprintf("prerequisite for %s (+%d more)", dependents[0], len(dependents)-1)
}
