package cli

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/mcpserver"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
	"gymctl/internal/telemetry"
)

type rankedDrill struct {
	Entry          scenario.CatalogEntry
	Domain         string
	EstimatedMin   int
	Readiness      string
	Retrievability float64
	Priority       float64
	Reason         string
}

func newReadinessCmd() *cobra.Command {
	var outFmt string
	var includeScaffold bool

	cmd := &cobra.Command{
		Use:   "readiness <exam-or-track>",
		Short: "Show honest exam readiness, skill decay, domain heatmap, and highest-ROI drills",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, _, err := computeReadinessReport(args[0], includeScaffold)
			if err != nil {
				return err
			}

			format := strings.ToLower(strings.TrimSpace(outFmt))
			if isJSONOutput() {
				format = "json"
			}
			switch format {
			case "json":
				return writeJSON(cmd.OutOrStdout(), report)
			case "markdown", "md":
				renderReadinessMarkdown(cmd.OutOrStdout(), report)
				return nil
			default:
				renderReadinessTable(cmd.OutOrStdout(), report)
				return nil
			}
		},
	}

	cmd.Flags().StringVar(&outFmt, "output", "table", "Output format: table|json|markdown")
	cmd.Flags().BoolVar(&includeScaffold, "include-scaffold", false, "Include scaffolded exercises")
	return cmd
}

func computeReadinessReport(target string, includeScaffold bool) (*mcpserver.ReadinessReport, []rankedDrill, error) {
	entries, err := loadCatalogEntries()
	if err != nil {
		return nil, nil, err
	}
	entries = filterScaffoldEntries(entries, includeScaffold)

	progressPath, err := resolveProgressFile()
	if err != nil {
		return nil, nil, err
	}
	pf, err := progress.Load(progressPath)
	if err != nil {
		return nil, nil, err
	}

	examsDirs := resolveActiveExamsDirs()
	def, hasExam := internalexam.Resolve(target, examsDirs)

	var matched []scenario.CatalogEntry
	if hasExam {
		for _, e := range entries {
			if e.Exercise != nil && matchesExamTrack(e.Exercise, def) {
				matched = append(matched, e)
			}
		}
	} else {
		for _, e := range entries {
			if e.Exercise != nil && strings.EqualFold(e.Exercise.Metadata.Track, target) {
				matched = append(matched, e)
			}
		}
		if len(matched) == 0 {
			return nil, nil, fmt.Errorf("unknown exam or track %q (exams: %s)", target, strings.Join(internalexam.AllIDs(examsDirs), ", "))
		}
		def = internalexam.Definition{
			ID:                  target,
			Name:                strings.ToUpper(target),
			PassingScorePercent: 70,
			Domains:             []internalexam.Domain{{ID: "all", Name: strings.ToUpper(target), Weight: 100}},
			DomainOrder:         []string{strings.ToUpper(target)},
			DomainWeights:       map[string]int{strings.ToUpper(target): 100},
		}
	}

	now := nowUTC()
	type domAgg struct {
		name       string
		weight     int
		ready      int
		rusty      int
		learning   int
		unseen     int
		total      int
		coldSolved int
		retSum     float64
		retCount   int
		scoreSum   float64
	}

	domMap := map[string]*domAgg{}
	for _, d := range def.Domains {
		w := d.Weight
		if w <= 0 {
			w = 10
		}
		domMap[d.Name] = &domAgg{name: d.Name, weight: w}
	}

	candidates := make([]rankedDrill, 0, len(matched))
	for _, entry := range matched {
		ex := entry.Exercise
		domName := strings.ToUpper(target)
		if hasExam {
			domName = classifyDomain(ex, def)
		}
		da, ok := domMap[domName]
		if !ok {
			da = &domAgg{name: domName, weight: 10}
			domMap[domName] = da
		}

		estMin := estimatedMinutes(ex.Spec.EstimatedTime)
		targetSec := int64(estMin) * 60
		st := pf.Exercises[ex.Metadata.Name]
		state := progress.ReadinessAt(st, now, targetSec)
		ret := progress.Retrievability(st, now)

		da.total++
		if st.ColdPasses > 0 || (st.Attempts == 0 && strings.EqualFold(st.Status, "completed") && st.HintsUsed == 0) {
			da.coldSolved++
		}
		if ret > 0 {
			da.retSum += ret
			da.retCount++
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
			da.scoreSum += 30
		default:
			da.unseen++
		}

		candidates = append(candidates, rankedDrill{
			Entry:          entry,
			Domain:         domName,
			EstimatedMin:   estMin,
			Readiness:      state,
			Retrievability: ret,
		})
	}

	// Build domain breakdown in exam domain order.
	domainOrder := def.DomainOrder
	if len(domainOrder) == 0 {
		for k := range domMap {
			domainOrder = append(domainOrder, k)
		}
		sort.Strings(domainOrder)
	}

	domainCoverage := map[string]float64{}
	var domSummaries []mcpserver.DomainReadiness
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
		weightedScore += float64(domPct) * float64(da.weight)
		weightSum += float64(da.weight)

		totReady += da.ready
		totRusty += da.rusty
		totLearning += da.learning
		totUnseen += da.unseen

		domSummaries = append(domSummaries, mcpserver.DomainReadiness{
			Domain:       name,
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
	passTarget := def.PassingScorePercent
	if passTarget <= 0 {
		passTarget = 70
	}

	// Load optional telemetry profile so weak/slow topics (including seeded exam baselines)
	// immediately boost matching drills to the top of `gymctl drill` and `gymctl readiness`.
	var telByTopic map[string]telemetry.TopicStats
	if prof, err := loadTelemetryProfile(target); err == nil && prof != nil && prof.TotalEvents > 0 {
		telByTopic = make(map[string]telemetry.TopicStats)
		addTopics := func(list []telemetry.TopicStats) {
			for _, t := range list {
				key := normalizeTopicKey(t.Topic)
				if existing, ok := telByTopic[key]; !ok || t.Score < existing.Score {
					telByTopic[key] = t
				}
			}
		}
		addTopics(prof.StrongTopics)
		addTopics(prof.DevelopingTopics)
		addTopics(prof.WeakTopics)
		for _, t := range prof.SlowTopics {
			key := normalizeTopicKey(t.Topic)
			if existing, ok := telByTopic[key]; ok {
				existing.SlowCount = max(existing.SlowCount, t.SlowCount)
				telByTopic[key] = existing
			} else {
				telByTopic[key] = t
			}
		}
	}

	// Score every candidate drill for highest training ROI.
	for i := range candidates {
		c := &candidates[i]
		domWeakness := (100.0 - domainCoverage[c.Domain]) / 100.0
		switch c.Readiness {
		case progress.ReadinessRusty:
			c.Priority = 400 + (1.0-c.Retrievability)*100 + domWeakness*25
			c.Reason = fmt.Sprintf("rusty (%.0f%% retention · %s)", c.Retrievability*100, c.Domain)
		case progress.ReadinessLearning:
			c.Priority = 300 + domWeakness*40
			c.Reason = fmt.Sprintf("needs fast cold solve (%s)", c.Domain)
		case progress.ReadinessUnseen:
			c.Priority = 200 + domWeakness*60
			c.Reason = fmt.Sprintf("unseen · %s", c.Domain)
		default:
			c.Priority = 100 + (1.0-c.Retrievability)*80
			c.Reason = fmt.Sprintf("maintenance review (%.0f%% retention)", c.Retrievability*100)
		}

		if len(telByTopic) > 0 {
			boost, note := evaluateTelemetryPriority(c.Entry.Exercise, c.Domain, telByTopic)
			c.Priority += boost
			if note != "" {
				c.Reason = note + " · " + c.Reason
			}
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority > candidates[j].Priority
		}
		return candidates[i].Entry.Exercise.Metadata.Name < candidates[j].Entry.Exercise.Metadata.Name
	})

	topN := min(5, len(candidates))
	recs := make([]mcpserver.DrillRecommendation, 0, topN)
	for i := 0; i < topN; i++ {
		c := candidates[i]
		recs = append(recs, mcpserver.DrillRecommendation{
			Exercise:         c.Entry.Exercise.Metadata.Name,
			Title:            c.Entry.Exercise.Metadata.DisplayTitle(),
			Domain:           c.Domain,
			EstimatedMinutes: c.EstimatedMin,
			Readiness:        c.Readiness,
			Reason:           c.Reason,
		})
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

	report := &mcpserver.ReadinessReport{
		Target:              def.ID,
		Name:                def.Name,
		OverallReadinessPct: overallPct,
		PassingTargetPct:    passTarget,
		Verdict:             verdict,
		Ready:               totReady,
		Rusty:               totRusty,
		Learning:            totLearning,
		Unseen:              totUnseen,
		Total:               len(matched),
		Domains:             domSummaries,
		RecommendedNext:     recs,
	}
	return report, candidates, nil
}

func renderReadinessTable(out io.Writer, r *mcpserver.ReadinessReport) {
	ColorHeader.Fprintf(out, "%s — Exam Readiness\n", r.Name)
	fmt.Fprintf(out, "Overall: %d%% (target %d%%)  |  Verdict: %s\n", r.OverallReadinessPct, r.PassingTargetPct, r.Verdict)
	ColorDim.Fprintf(out, "Skills:  %d ready · %d rusty · %d learning · %d unseen (%d total)\n\n",
		r.Ready, r.Rusty, r.Learning, r.Unseen, r.Total)

	ColorBold.Fprintf(out, "%-36s %5s %5s %5s %6s %7s\n", "Domain", "Ready", "Rusty", "Learn", "Unseen", "Score")
	fmt.Fprintln(out, strings.Repeat("─", 70))
	for _, d := range r.Domains {
		fmt.Fprintf(out, "%-36s %5d %5d %5d %6d %6d%%\n",
			truncateLabel(d.Domain, 36), d.Ready, d.Rusty, d.Learning, d.Unseen, d.ReadinessPct)
	}

	if len(r.RecommendedNext) > 0 {
		fmt.Fprintln(out)
		ColorBold.Fprintln(out, "Highest-ROI Next Drills:")
		for i, rec := range r.RecommendedNext {
			fmt.Fprintf(out, "  %d. %-32s (%2dm)  %s\n", i+1, rec.Exercise, rec.EstimatedMinutes, rec.Reason)
		}
		fmt.Fprintln(out)
		ColorDim.Fprintf(out, "Start a targeted session: gymctl drill 20m %s\n", r.Target)
	}
}

func renderReadinessMarkdown(out io.Writer, r *mcpserver.ReadinessReport) {
	fmt.Fprintf(out, "# %s — Readiness Dashboard\n\n", r.Name)
	fmt.Fprintf(out, "**Overall Readiness:** %d%% (target %d%%) — **%s**\n\n", r.OverallReadinessPct, r.PassingTargetPct, r.Verdict)
	fmt.Fprintf(out, "- **Exam-ready:** %d | **Rusty:** %d | **Learning:** %d | **Unseen:** %d | **Total:** %d\n\n",
		r.Ready, r.Rusty, r.Learning, r.Unseen, r.Total)

	fmt.Fprint(out, "## Domain Breakdown\n\n")
	fmt.Fprintln(out, "| Domain | Ready | Rusty | Learning | Unseen | Cold Pass % | Readiness |")
	fmt.Fprintln(out, "|---|---:|---:|---:|---:|---:|---:|")
	for _, d := range r.Domains {
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %d%% | %d%% |\n",
			d.Domain, d.Ready, d.Rusty, d.Learning, d.Unseen, d.ColdPassPct, d.ReadinessPct)
	}

	if len(r.RecommendedNext) > 0 {
		fmt.Fprint(out, "\n## Recommended Next Drills\n\n")
		for i, rec := range r.RecommendedNext {
			fmt.Fprintf(out, "%d. `%s` (%dm) — %s\n", i+1, rec.Exercise, rec.EstimatedMinutes, rec.Reason)
		}
	}
}

func normalizeTopicKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	return s
}

func evaluateTelemetryPriority(ex *scenario.Exercise, domain string, tel map[string]telemetry.TopicStats) (float64, string) {
	if ex == nil || len(tel) == 0 {
		return 0, ""
	}

	keys := map[string]bool{}
	add := func(raw string) {
		if k := normalizeTopicKey(raw); k != "" {
			keys[k] = true
		}
	}
	for _, tag := range ex.Spec.Tags {
		add(tag)
	}
	if ex.Metadata.GXObjective != "" {
		add(ex.Metadata.GXObjective)
		if ex.Metadata.Track != "" {
			add(ex.Metadata.Track + ":" + ex.Metadata.GXObjective)
		}
	}
	add(domain)

	// Also allow clean slug matches on exercise name tokens (e.g. ipv6, silk, wireshark, ip-header).
	nameLower := strings.ToLower(ex.Metadata.Name + " " + ex.Metadata.Title)
	for topicKey := range tel {
		if len(topicKey) >= 4 && strings.Contains(nameLower, topicKey) {
			keys[topicKey] = true
		}
	}

	var worst *telemetry.TopicStats
	var slowMatch *telemetry.TopicStats
	strongHits := 0
	matchedAny := false

	for k := range keys {
		st, ok := tel[k]
		if !ok {
			continue
		}
		matchedAny = true
		stCopy := st
		if worst == nil || stCopy.Score < worst.Score {
			worst = &stCopy
		}
		if stCopy.SlowCount > 0 && (slowMatch == nil || stCopy.SlowCount > slowMatch.SlowCount) {
			slowMatch = &stCopy
		}
		if stCopy.Strength == "strong" {
			strongHits++
		}
	}
	if !matchedAny || worst == nil {
		return 0, ""
	}

	boost := 0.0
	note := ""
	switch {
	case worst.Score < 55:
		boost += (60.0 - float64(worst.Score)) * 2.5
		note = fmt.Sprintf("weak %s (%d%%)", worst.Topic, worst.Score)
	case worst.Score < 75:
		boost += (75.0 - float64(worst.Score)) * 1.5
		note = fmt.Sprintf("speed/polish %s (%d%%)", worst.Topic, worst.Score)
	case strongHits > 0 && worst.Score >= 80:
		boost -= 35.0
	}

	if slowMatch != nil {
		boost += 45.0
		if note == "" {
			note = fmt.Sprintf("slow pace %s", slowMatch.Topic)
		} else {
			note += " + slow"
		}
	}
	return boost, note
}
