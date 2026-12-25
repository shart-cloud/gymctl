package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"

	internalexam "gymctl/internal/exam"
	"gymctl/internal/progress"
	"gymctl/internal/scenario"
)

type objectivesOptions struct {
	output         string
	objectivesFile string
}

type objectivesFile struct {
	Name       string                 `yaml:"name"`
	Domains    []objectivesFileDomain `yaml:"domains"`
	Objectives []objectiveDefinition  `yaml:"objectives"`
}

type objectivesFileDomain struct {
	ID         string                `yaml:"id"`
	Name       string                `yaml:"name"`
	Objectives []objectiveDefinition `yaml:"objectives"`
}

type objectiveDefinition struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title"`
	Text  string `yaml:"text"`
}

type objectiveTaskStatus struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Readiness string `json:"readiness,omitempty"`
	// Track is set for crosswalk drills, which come from another track.
	Track     string `json:"track,omitempty"`
	Objective string `json:"objective,omitempty"`
	Score     int    `json:"score,omitempty"`
	TimeSpent string `json:"timeSpent,omitempty"`
	HintsUsed int    `json:"hintsUsed,omitempty"`
}

type objectiveSummary struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Domain string `json:"domain"`
	Status string `json:"status"`
	// TasksReady counts the objective's exam-ready tasks; TasksNeeded is how
	// many of them mastery takes (see objectiveMasteryThreshold).
	TasksReady  int                   `json:"tasksReady"`
	TasksNeeded int                   `json:"tasksNeeded"`
	Tasks       []objectiveTaskStatus `json:"tasks"`
}

// objectiveCrosswalk lists drills from other tracks that an exam maps onto
// one of its domains through objectiveAliases. They are practice for the
// domain as a whole; they belong to no single objective and never count
// toward an objective's status.
type objectiveCrosswalk struct {
	Domain string                `json:"domain"`
	Tasks  []objectiveTaskStatus `json:"tasks"`
}

func newObjectivesCmd() *cobra.Command {
	opts := &objectivesOptions{}
	cmd := &cobra.Command{
		Use:   "objectives <track>",
		Short: "Show objective progress for a track",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			track := strings.ToLower(strings.TrimSpace(args[0]))
			entries, err := loadCatalogEntries()
			if err != nil {
				return err
			}

			progressPath, err := resolveProgressFile()
			if err != nil {
				return err
			}
			progressFile, err := progress.Load(progressPath)
			if err != nil {
				return err
			}

			defs, examName, err := loadObjectiveDefinitions(track, opts.objectivesFile, entries)
			if err != nil {
				return err
			}

			grouped := make(map[string][]scenario.CatalogEntry)
			for _, entry := range entries {
				ex := entry.Exercise
				if ex == nil || !strings.EqualFold(ex.Metadata.Track, track) || strings.TrimSpace(ex.Metadata.GXObjective) == "" {
					continue
				}
				grouped[ex.Metadata.GXObjective] = append(grouped[ex.Metadata.GXObjective], entry)
			}

			summaries := make([]objectiveSummary, 0, len(defs))
			mastered := 0
			practiced := 0
			for _, def := range defs {
				summary := summarizeObjective(def, grouped[def.ID], progressFile)
				summaries = append(summaries, summary)
				switch summary.Status {
				case "mastered":
					mastered++
				case "practiced":
					practiced++
				}
			}

			total := len(summaries)
			notStarted := total - mastered - practiced
			crosswalk := crosswalkDrills(track, entries, progressFile)

			switch strings.ToLower(strings.TrimSpace(opts.output)) {
			case "json":
				return writeJSON(cmd.OutOrStdout(), struct {
					Track      string               `json:"track"`
					Name       string               `json:"name"`
					Mastered   int                  `json:"mastered"`
					Practiced  int                  `json:"practiced"`
					NotStarted int                  `json:"notStarted"`
					Total      int                  `json:"total"`
					Objectives []objectiveSummary   `json:"objectives"`
					Crosswalk  []objectiveCrosswalk `json:"crosswalk,omitempty"`
				}{Track: track, Name: examName, Mastered: mastered, Practiced: practiced, NotStarted: notStarted, Total: total, Objectives: summaries, Crosswalk: crosswalk})
			case "markdown":
				renderObjectivesMarkdown(cmd.OutOrStdout(), examName, mastered, practiced, notStarted, total, summaries, crosswalk)
				return nil
			default:
				renderObjectivesTable(cmd.OutOrStdout(), track, examName, mastered, practiced, notStarted, total, summaries, crosswalk)
				return nil
			}
		},
	}

	cmd.Flags().StringVar(&opts.output, "output", "table", "Output format: table|json|markdown")
	cmd.Flags().StringVar(&opts.objectivesFile, "objectives-file", "", "Path to objectives YAML file")
	return cmd
}

func loadObjectiveDefinitions(track, path string, entries []scenario.CatalogEntry) ([]objectiveSummary, string, error) {
	examsDirs := resolveActiveExamsDirs()
	examName := strings.ToUpper(track)
	var resolvedDef *internalexam.Definition
	if def, ok := internalexam.Resolve(track, examsDirs); ok {
		examName = def.Name
		resolvedDef = &def
	}

	if strings.TrimSpace(path) == "" {
		// Prefer objectives embedded directly in a pack's exam.yaml when present.
		if resolvedDef != nil {
			if defs := objectivesFromExamDef(*resolvedDef); len(defs) > 0 {
				return defs, examName, nil
			}
		}
		path = defaultObjectivesFile(track)
	}

	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			var file objectivesFile
			if err := yaml.Unmarshal(data, &file); err != nil {
				return nil, "", fmt.Errorf("parse objectives file: %w", err)
			}
			if strings.TrimSpace(file.Name) != "" {
				examName = file.Name
			}
			defs := flattenObjectiveDefinitions(file, track)
			if len(defs) > 0 {
				return defs, examName, nil
			}
		}
	}

	defs := deriveObjectiveDefinitions(track, entries)
	if len(defs) == 0 {
		return nil, "", fmt.Errorf("no objectives found for track %q", track)
	}
	return defs, examName, nil
}

func defaultObjectivesFile(track string) string {
	baseDir := primaryTasksDir()
	if baseDir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(baseDir), "exams", track, "objectives.yaml")
}

func flattenObjectiveDefinitions(file objectivesFile, track string) []objectiveSummary {
	defs := make([]objectiveSummary, 0)
	for _, objective := range file.Objectives {
		defs = append(defs, objectiveSummary{ID: objective.ID, Title: objectiveTitle(objective), Domain: domainNameForObjective(objective.ID, track)})
	}
	for _, domain := range file.Domains {
		for _, objective := range domain.Objectives {
			defs = append(defs, objectiveSummary{ID: objective.ID, Title: objectiveTitle(objective), Domain: domainNameForObjectiveWithFallback(objective.ID, domain.Name, track)})
		}
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].ID < defs[j].ID })
	return defs
}

func deriveObjectiveDefinitions(track string, entries []scenario.CatalogEntry) []objectiveSummary {
	seen := map[string]objectiveSummary{}
	for _, entry := range entries {
		ex := entry.Exercise
		if ex == nil || !strings.EqualFold(ex.Metadata.Track, track) || strings.TrimSpace(ex.Metadata.GXObjective) == "" {
			continue
		}
		if _, exists := seen[ex.Metadata.GXObjective]; exists {
			continue
		}
		seen[ex.Metadata.GXObjective] = objectiveSummary{
			ID:     ex.Metadata.GXObjective,
			Title:  ex.Metadata.Title,
			Domain: domainNameForObjective(ex.Metadata.GXObjective, track),
		}
	}
	defs := make([]objectiveSummary, 0, len(seen))
	for _, def := range seen {
		defs = append(defs, def)
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].ID < defs[j].ID })
	return defs
}

// objectiveMasteryThreshold is how many of an objective's n tasks must be
// exam-ready for the objective to be mastered: all of them up to two, and at
// least two-thirds (rounded up) beyond that: 1/1, 2/2, 2/3, 3/4, 4/5, 4/6.
// One solved task out of three is practice, not mastery.
func objectiveMasteryThreshold(n int) int {
	if n <= 0 {
		return 0
	}
	return (2*n + 2) / 3
}

func objectiveTask(ex *scenario.Exercise, status progress.ExerciseStatus, now time.Time) objectiveTaskStatus {
	return objectiveTaskStatus{
		Name:      ex.Metadata.Name,
		Status:    jsonStatus(status.Status),
		Readiness: progress.ReadinessAt(status, now, int64(estimatedMinutes(ex.Spec.EstimatedTime))*60),
		Score:     status.Score,
		TimeSpent: status.TimeSpent,
		HintsUsed: status.HintsUsed,
	}
}

// summarizeObjective reports an objective's status from its tasks. A task
// counts toward mastery only while it is exam-ready (repeated unassisted
// solves on pace, review not overdue), and the objective is mastered when
// objectiveMasteryThreshold of its tasks are. Any started or completed task
// makes it practiced.
func summarizeObjective(def objectiveSummary, entries []scenario.CatalogEntry, progressFile *progress.File) objectiveSummary {
	now := recommendationNow()
	summary := def
	summary.Status = "not-started"
	summary.Tasks = make([]objectiveTaskStatus, 0, len(entries))
	summary.TasksNeeded = objectiveMasteryThreshold(len(entries))
	practiced := false
	for _, entry := range entries {
		status := progressFile.Exercises[entry.Exercise.Metadata.Name]
		task := objectiveTask(entry.Exercise, status, now)
		summary.Tasks = append(summary.Tasks, task)
		if task.Readiness == progress.ReadinessExamReady {
			summary.TasksReady++
		}
		if isInProgressStatus(status.Status) || strings.EqualFold(status.Status, "completed") || status.Attempts > 0 {
			practiced = true
		}
	}
	sort.Slice(summary.Tasks, func(i, j int) bool { return summary.Tasks[i].Name < summary.Tasks[j].Name })
	switch {
	case len(entries) > 0 && summary.TasksReady >= summary.TasksNeeded:
		summary.Status = "mastered"
	case practiced:
		summary.Status = "practiced"
	}
	return summary
}

// crosswalkDrills groups, by exam domain, the drills other tracks contribute
// to the exam through objectiveAliases. The result follows the exam's domain
// order and is empty for a plain track or an exam without aliases.
func crosswalkDrills(track string, entries []scenario.CatalogEntry, progressFile *progress.File) []objectiveCrosswalk {
	def, ok := internalexam.Resolve(track, resolveActiveExamsDirs())
	if !ok || len(def.ObjectiveAliases) == 0 {
		return nil
	}
	now := recommendationNow()
	byDomain := map[string][]objectiveTaskStatus{}
	for _, entry := range entries {
		ex := entry.Exercise
		if ex == nil || strings.EqualFold(ex.Metadata.Track, track) || !matchesExamTrack(ex, def) || !isCrosswalked(ex, def) {
			continue
		}
		domainID, _ := def.AliasDomainID(ex.Metadata.Track, ex.Metadata.GXObjective)
		task := objectiveTask(ex, progressFile.Exercises[ex.Metadata.Name], now)
		task.Track, task.Objective = ex.Metadata.Track, ex.Metadata.GXObjective
		domain := def.DomainNameByID(domainID)
		byDomain[domain] = append(byDomain[domain], task)
	}
	var out []objectiveCrosswalk
	for _, domain := range def.DomainOrder {
		tasks := byDomain[domain]
		if len(tasks) == 0 {
			continue
		}
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].Name < tasks[j].Name })
		out = append(out, objectiveCrosswalk{Domain: domain, Tasks: tasks})
	}
	return out
}

func crosswalkFor(crosswalk []objectiveCrosswalk, domain string) []objectiveTaskStatus {
	for _, c := range crosswalk {
		if c.Domain == domain {
			return c.Tasks
		}
	}
	return nil
}

// crosswalkItems labels each crosswalk drill with its source track, so it is
// clearly not one of the exam's own tasks.
func crosswalkItems(tasks []objectiveTaskStatus) []string {
	items := make([]string, 0, len(tasks))
	for _, task := range tasks {
		items = append(items, fmt.Sprintf("[%s] %s (%s)", task.Track, task.Name, task.Status))
	}
	return items
}

// wrapList joins items with ", " into lines no wider than width.
func wrapList(items []string, width int) []string {
	var lines []string
	line := ""
	for i, item := range items {
		if i < len(items)-1 {
			item += ","
		}
		if line != "" && len(line)+1+len(item) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += item
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func renderObjectivesTable(out io.Writer, track, examName string, mastered, practiced, notStarted, total int, summaries []objectiveSummary, crosswalk []objectiveCrosswalk) {
	fmt.Fprintf(out, "%s - %s\n", strings.ToUpper(track), examName)
	fmt.Fprintf(out, "%d mastered / %d practiced / %d not started / %d total\n\n", mastered, practiced, notStarted, total)
	currentDomain := ""
	for _, summary := range summaries {
		if summary.Domain != currentDomain {
			currentDomain = summary.Domain
			fmt.Fprintf(out, "%s\n", currentDomain)
			if tasks := crosswalkFor(crosswalk, currentDomain); len(tasks) > 0 {
				fmt.Fprintln(out, "  Crosswalk drills for this domain (other tracks, not counted toward objectives):")
				for _, line := range wrapList(crosswalkItems(tasks), 96) {
					fmt.Fprintf(out, "    %s\n", line)
				}
			}
		}
		fmt.Fprintf(out, "%s %s %s\n", objectiveStatusIcon(summary.Status), summary.ID, summary.Title)
		if len(summary.Tasks) == 0 {
			if len(crosswalkFor(crosswalk, summary.Domain)) > 0 {
				fmt.Fprintln(out, "  Tasks: none of its own yet; practise with the domain's crosswalk drills above")
			} else {
				fmt.Fprintln(out, "  Tasks: none yet")
			}
			continue
		}
		parts := make([]string, 0, len(summary.Tasks))
		for _, task := range summary.Tasks {
			parts = append(parts, fmt.Sprintf("%s (%s)", task.Name, task.Status))
		}
		fmt.Fprintf(out, "  Tasks: %s\n", strings.Join(parts, ", "))
		fmt.Fprintf(out, "  Exam-ready: %d/%d (mastered at %d)\n", summary.TasksReady, len(summary.Tasks), summary.TasksNeeded)
	}
}

func renderObjectivesMarkdown(out io.Writer, examName string, mastered, practiced, notStarted, total int, summaries []objectiveSummary, crosswalk []objectiveCrosswalk) {
	fmt.Fprintf(out, "# %s\n\n", examName)
	fmt.Fprintf(out, "%d mastered / %d practiced / %d not started / %d total\n\n", mastered, practiced, notStarted, total)
	currentDomain := ""
	for _, summary := range summaries {
		if summary.Domain != currentDomain {
			if currentDomain != "" {
				fmt.Fprintln(out)
			}
			currentDomain = summary.Domain
			fmt.Fprintf(out, "## %s\n\n", currentDomain)
			if tasks := crosswalkFor(crosswalk, currentDomain); len(tasks) > 0 {
				fmt.Fprintf(out, "_Crosswalk drills (other tracks, not counted toward objectives):_ %s\n\n", strings.Join(crosswalkItems(tasks), ", "))
			}
		}
		fmt.Fprintf(out, "- %s %s %s", objectiveStatusIcon(summary.Status), summary.ID, summary.Title)
		if len(summary.Tasks) > 0 {
			fmt.Fprintf(out, " (%d/%d exam-ready, mastered at %d)", summary.TasksReady, len(summary.Tasks), summary.TasksNeeded)
		}
		fmt.Fprintln(out)
	}
}

func objectiveStatusIcon(status string) string {
	switch status {
	case "mastered":
		return "✓"
	case "practiced":
		return "◌"
	default:
		return "-"
	}
}

func objectiveTitle(objective objectiveDefinition) string {
	if strings.TrimSpace(objective.Title) != "" {
		return objective.Title
	}
	return objective.Text
}

func domainNameForObjective(objectiveID, track string) string {
	parts := strings.Split(strings.TrimSpace(objectiveID), ".")
	if len(parts) == 0 {
		return "Objectives"
	}
	if def, ok := internalexam.Resolve(track, resolveActiveExamsDirs()); ok {
		return def.DomainNameByID(parts[0])
	}
	return "Objectives"
}

func objectivesFromExamDef(def internalexam.Definition) []objectiveSummary {
	var defs []objectiveSummary
	for _, domain := range def.Domains {
		for _, obj := range domain.Objectives {
			title := strings.TrimSpace(obj.Title)
			if title == "" {
				title = obj.Text
			}
			defs = append(defs, objectiveSummary{
				ID:     obj.ID,
				Title:  title,
				Domain: domain.Name,
			})
		}
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].ID < defs[j].ID })
	return defs
}

func domainNameForObjectiveWithFallback(objectiveID, fallback, track string) string {
	name := domainNameForObjective(objectiveID, track)
	if name == "Objectives" && strings.TrimSpace(fallback) != "" {
		return fallback
	}
	return name
}
