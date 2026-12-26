package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gymctl/internal/checks"
	"gymctl/internal/exam"
	"gymctl/internal/focus"
	"gymctl/internal/learner"
	"gymctl/internal/practice"
	"gymctl/internal/scenario"
)

func focusFields(ex *scenario.Exercise) ([]string, map[string]scenario.AnswerField) {
	var keys []string
	fields := make(map[string]scenario.AnswerField)
	command := focusCommandGenerator(ex)
	if ex.Spec.Environment.Type != "local" || (!ex.Spec.Generator.IsDeclarative() && !command) || ex.Spec.Answers == nil {
		return keys, fields
	}
	for _, f := range ex.Spec.Answers.Fields {
		// A focus field is graded on fresh data: from the generated key, or
		// by a grader command that is given that key.
		keyed := f.Expect != nil && f.Expect.FromKey != ""
		if !f.TakesInput() || (!keyed && f.Grader == nil) || f.Prompt == "" {
			continue
		}
		// A command generator is opted in field by field: only an answer the
		// author labelled with a skill is offered for separate practice.
		if command && strings.TrimSpace(f.Skill) == "" {
			continue
		}
		if f.FieldType() == "choice" {
			switch {
			case f.Distractors != nil:
				f.Type, f.CaseInsensitive, f.Choices, f.Distractors = "text", true, nil, nil
			case !command:
				continue
			}
		}
		keys = append(keys, f.Key)
		fields[f.Key] = f
	}
	return keys, fields
}

// focusCommandGenerator reports whether the exercise builds its data with an
// external command that also writes the answer key the fields are graded from.
func focusCommandGenerator(ex *scenario.Exercise) bool {
	gen := ex.Spec.Generator
	return gen.IsCommand() && strings.TrimSpace(gen.AnswerKey) != ""
}

// Only explicit, non-exam submissions reach this hook. A blank or unreadable
// answer file supplies no evidence about which technique needs work.
func observeFocus(ex *scenario.Exercise, r checks.Report) string {
	keys, fields := focusFields(ex)
	if len(keys) == 0 {
		return ""
	}
	var missed []string
	for _, result := range r.Results {
		if _, ok := fields[result.SubmittedField]; ok && !result.Passed && !result.Ungraded {
			missed = append(missed, result.SubmittedField)
		}
	}
	if len(missed) == 0 {
		return ""
	}
	path, err := resolveProgressFile()
	if err != nil {
		return "Could not locate focus history."
	}
	// One locked cycle: the learner's own `gymctl focus --check` may be
	// saving the same history from another process right now.
	var key string
	err = focus.Update(path, func(b *focus.Book) error {
		h := b.For(ex.Metadata.Name)
		now := practiceNow()
		for _, missedKey := range missed {
			h.Miss(missedKey, now)
		}
		key = h.Next(keys, now)
		if h.Active != nil {
			key = h.Active.Field
		}
		return nil
	})
	if err != nil {
		return "Could not save focus history: " + err.Error()
	}
	return fmt.Sprintf("Practice %s separately with gymctl focus %s", key, ex.Metadata.Name)
}

// gradeFocusValue grades one value of a repetition the way a full check does.
// A field with a grader command runs it against the repetition's workspace and
// its private answer key.
func gradeFocusValue(ctx context.Context, entry *scenario.CatalogEntry, f scenario.AnswerField, value string, m *focusMaterial, gymDir, workspace string) checks.Result {
	paths := checks.Paths{TaskDir: entry.Dir, PackDir: packRootFor(entry.Dir), Workspace: workspace}
	if key := filepath.Join(focusPrivateDir(gymDir, workspace), privateKeyFilename); f.Grader != nil {
		if info, err := os.Stat(key); err == nil && info.Mode().IsRegular() {
			paths.AnswerKey = key
		}
	}
	return checks.GradeTypedAnswer(ctx, f, value, m.key, paths)
}

type focusOptions struct {
	reset                       bool
	probe                       bool
	capture                     *focusResult
	lesson                      *learner.Step
	scope                       string
	field                       string
	check, status, due, discard bool
}

func newFocusCmd() *cobra.Command {
	var o focusOptions
	cmd := &cobra.Command{
		Use:   "focus [exercise]",
		Short: "Repeat one missed answer on fresh data, then review it later",
		Args:  cobra.MaximumNArgs(1),
		RunE:  o.run,
	}

	cmd.Flags().StringVar(&o.field, "field", "", "Choose a field instead of the next missed or due field")
	cmd.Flags().BoolVar(&o.check, "check", false, "Grade the value in the repetition's answer.txt")
	cmd.Flags().BoolVar(&o.status, "status", false, "Inspect field evidence and the latest 30 events")
	cmd.Flags().BoolVar(&o.due, "due", false, "List due reviews across the learner file")
	cmd.Flags().BoolVar(&o.discard, "discard", false, "Close an unfinished repetition and keep its files")
	cmd.MarkFlagsMutuallyExclusive("field", "check", "status", "due", "discard")
	return cmd
}

func (o *focusOptions) run(cmd *cobra.Command, args []string) error {
	dir, err := resolveGymDir()
	if err != nil {
		return err
	}
	// A strict exam refuses in the words every other command uses. Focused
	// practice also stays closed during a practice-mode exam, as lessons do.
	if err := strictExamLockAt(dir, "focused practice is", nowUTC()); err != nil {
		return err
	}
	if _, err := exam.LoadActiveSession(dir); err == nil {
		return fmt.Errorf("finish the active exam before focused practice: `gymctl exam submit` grades it and `gymctl exam abort` cancels it")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var name string
	if o.due {
		if len(args) > 0 {
			return fmt.Errorf("--due lists all exercises in the learner file")
		}
		if session, err := practice.Load(dir); err == nil {
			if err := adoptSessionSettings(cmd, session, ""); err != nil {
				return err
			}
		} else if !errors.Is(err, practice.ErrNoSession) {
			return err
		}
	} else {
		if len(args) > 0 {
			name = args[0]
		} else if name, err = loadCurrentExercise(); err != nil {
			return fmt.Errorf("specify an exercise or start one first")
		}
		if err := usePracticeProgress(cmd, name); err != nil {
			return err
		}
	}
	path, err := resolveProgressFile()
	if err != nil {
		return err
	}
	b, err := focus.Load(path)
	if err != nil {
		return err
	}
	now := practiceNow()
	if o.due {
		return listFocusDue(cmd, b, now)
	}
	entries, err := lessonEntries(b)
	if err != nil {
		return err
	}
	entry, ok := scenario.FindByName(entries, name)
	if !ok {
		return fmt.Errorf("exercise not found: %s", name)
	}
	keys, fields := focusFields(entry.Exercise)
	if len(keys) == 0 {
		return fmt.Errorf("%s has no focus fields: it needs a local declarative variant with prompted, generated answers, or a command generator with an answerKey and prompted answer fields labelled with a skill", name)
	}
	h := b.For(name)
	result := focusResult{Exercise: name, Fields: h.Fields}
	if o.status {
		result.Available = keys
		result.Timeline = h.Timeline
		result.Next = h.Next(keys, now)
		if h.Active != nil {
			result.Next = h.Active.Field
			result.Workspace = h.Active.Workspace
		}
		return result.print(cmd)
	}
	if o.discard {
		if h.Active == nil {
			return fmt.Errorf("no active repetition")
		}
		private := focusPrivateDir(dir, h.Active.Workspace)
		result.Field = h.Active.Field
		result.Outcome = h.Discard(now)
		if err := b.Save(path); err != nil {
			return err
		}
		_ = os.RemoveAll(private)
		result.Message = "Repetition closed. Workspace files were left in place."
		if h.Fields[result.Field].Abandoned != nil {
			result.Message += " Its misses stay on record: a repetition on the same data continues from them."
		}
		return result.print(cmd)
	}
	key := o.field
	if h.Active != nil {
		if key != "" && key != h.Active.Field {
			return fmt.Errorf("finish %s or use --discard first", h.Active.Field)
		}
		key = h.Active.Field
	} else if o.check {
		return fmt.Errorf("start a repetition with gymctl focus %s first", name)
	} else if key == "" {
		key = h.Next(keys, now)
	}
	if key == "" {
		result.Message = "Nothing due. Choose a field with --field for extra practice."
		result.Available = keys
		return result.print(cmd)
	}
	f, ok := fields[key]
	if !ok {
		return fmt.Errorf("unknown focus field %q; choose from %s", key, strings.Join(keys, ", "))
	}
	return o.runFocus(cmd, entry, f, b, path, dir, now)
}

type focusResult struct {
	Lesson    *learner.Step `json:"lesson,omitempty"`
	Following *learner.Step `json:"following,omitempty"`
	Exercise  string        `json:"exercise"`
	Field     string        `json:"field,omitempty"`
	Prompt    string        `json:"prompt,omitempty"`
	Workspace string        `json:"workspace,omitempty"`
	Static    bool          `json:"static,omitempty"`
	Outcome   string        `json:"outcome,omitempty"`
	// Reason is what a field's grader command said about the value. It
	// describes the learner's answer and never holds an answer-key value.
	Reason    string                     `json:"reason,omitempty"`
	Message   string                     `json:"message,omitempty"`
	Next      string                     `json:"next,omitempty"`
	Available []string                   `json:"available,omitempty"`
	Fields    map[string]*focus.Evidence `json:"fields,omitempty"`
	Timeline  []focus.Event              `json:"timeline,omitempty"`
}

func (r focusResult) print(cmd *cobra.Command) error {
	if isJSONOutput() {
		return writeJSON(cmd.OutOrStdout(), r)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, "Focus ·", r.Exercise, r.Field)
	if r.Prompt != "" {
		fmt.Fprintln(out, r.Prompt)
	}
	if r.Workspace != "" {
		fmt.Fprintln(out, "Workspace  ", r.Workspace)
	}
	if r.Reason != "" {
		fmt.Fprintln(out, "Grader    ", r.Reason)
	}
	if r.Message != "" {
		fmt.Fprintln(out, r.Message)
	}
	if len(r.Available) > 0 {
		fmt.Fprintln(out, "Fields    ", strings.Join(r.Available, ", "))
		for _, key := range r.Available {
			if e := r.Fields[key]; e != nil {
				fmt.Fprintf(out, "%s · %s · %d missed checks · %d corrected · %d first try", key, e.Stage, e.Misses, e.Corrections, e.FirstTry)
				if e.Due != nil {
					fmt.Fprint(out, " · review ", e.Due.Format(time.RFC3339))
				}
				fmt.Fprintln(out)
			}
		}
	}
	for _, ev := range r.Timeline {
		fmt.Fprintln(out, ev.At.Format(time.RFC3339), ev.Field, ev.Outcome)
	}
	if r.Next != "" {
		fmt.Fprintln(out, "Next      ", r.Next)
	}
	return nil
}

func listFocusDue(cmd *cobra.Command, b *focus.Book, now time.Time) error {
	lines := []string{}
	for name, h := range b.Exercises {
		for key, e := range h.Fields {
			if e.Ready(now) {
				lines = append(lines, fmt.Sprintf("gymctl focus %s --field %s", name, key))
			}
		}
	}
	slices.Sort(lines)
	if isJSONOutput() {
		return writeJSON(cmd.OutOrStdout(), lines)
	}
	if len(lines) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No focus reviews due.")
	}
	for _, line := range lines {
		fmt.Fprintln(cmd.OutOrStdout(), line)
	}
	return nil
}

func (o *focusOptions) runFocus(cmd *cobra.Command, entry *scenario.CatalogEntry, f scenario.AnswerField, b *focus.Book, path, dir string, now time.Time) error {
	ex := entry.Exercise
	name := ex.Metadata.Name
	h := b.For(name)
	review := h.Fields[f.Key].Ready(now)
	seed := generateRandomSeed()
	if h.Active != nil {
		seed = h.Active.Seed
		review = h.Active.Review
	}
	m, err := o.material(cmd.Context(), entry, h.Active, dir, seed, review)
	if err != nil {
		return err
	}
	defer m.cleanup()
	if err := checks.VerifyAnswerField(f, m.key, false); err != nil {
		return fmt.Errorf("verify focus field: %w", err)
	}
	// Changing curriculum metadata cannot invalidate a repetition in progress.
	gradingField := f
	gradingField.Skill, gradingField.BuildsOn = "", ""
	data, err := json.Marshal(append([]any{gradingField}, m.digest...))
	if err != nil {
		return err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	if h.Active != nil && !m.fresh && h.Active.Digest != digest {
		return fmt.Errorf("exercise changed; use --discard and start a new repetition")
	}
	if h.Active == nil || o.reset {
		root, err := focusRoot(dir, m.capture)
		if err != nil {
			return err
		}
		workspace, err := os.MkdirTemp(root, "rep-")
		if err != nil {
			return err
		}
		if err := m.write(workspace); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(workspace, "answer.txt"), nil, 0o644); err != nil {
			return err
		}
		if h.Active != nil {
			_ = os.RemoveAll(focusPrivateDir(dir, h.Active.Workspace))
			h.Retarget(workspace, digest, m.static)
		} else {
			h.Begin(focus.Rep{Guided: o.capture != nil, Field: f.Key, Seed: seed, Workspace: workspace, Digest: digest, Static: m.static}, now)
		}
		if err := b.Save(path); err != nil {
			return err
		}
	}
	rep := h.Active
	result := focusResult{Exercise: name, Field: f.Key, Prompt: focusPrompt(f), Workspace: rep.Workspace, Static: rep.Static}
	result.Lesson = o.lesson
	if o.probe {
		_, eligible := focusFields(ex)
		base, ok := eligible[f.BuildsOn]
		if !ok || rep.Review || rep.Retries == 0 {
			return fmt.Errorf("an intermediate check is available after a miss on a combined task outside review")
		}
		if err := checks.VerifyAnswerField(base, m.key, false); err != nil {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(rep.Workspace, "checkpoint.txt"))
		if err != nil {
			return fmt.Errorf("write the intermediate value in checkpoint.txt: %w", err)
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			return fmt.Errorf("checkpoint.txt needs a value")
		}
		probed := gradeFocusValue(cmd.Context(), entry, base, strings.TrimSpace(string(raw)), m, dir, rep.Workspace)
		if probed.Ungraded {
			return fmt.Errorf("%s; the intermediate check was not counted", probed.Message)
		}
		pass := probed.Passed
		result.Outcome = h.Probe(base.Key, pass, now)
		result.Message = "The intermediate value differs. A fresh prerequisite repetition is queued. " + base.FocusCue
		if pass {
			result.Message = "The intermediate value matches. Check how each matching row contributes to the total."
		}
		*o.capture = result
		return b.Save(path)
	}
	if !o.check {
		result.Message = fmt.Sprintf("Inspect artifacts/. Write only the value to answer.txt, then run gymctl focus %s --check", name)
		if o.lesson != nil {
			command := "gymctl lesson"
			if o.scope != "" {
				command += " " + o.scope
			}
			result.Message = "Inspect artifacts/. Write only the value to answer.txt, then run " + command + " --check"
		}
		if rep.Review {
			result.Message = "Delayed review · Try it without help.\n" + result.Message
		}
		if rep.Static {
			result.Message = focusStaticNotice(m.note) + "\n" + result.Message
		}
		if o.capture != nil {
			*o.capture = result
			return nil
		}
		return result.print(cmd)
	}
	raw, err := os.ReadFile(filepath.Join(rep.Workspace, "answer.txt"))
	if err != nil {
		return err
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return fmt.Errorf("write a value to %s first", filepath.Join(rep.Workspace, "answer.txt"))
	}
	graded := gradeFocusValue(cmd.Context(), entry, f, value, m, dir, rep.Workspace)
	if graded.Ungraded {
		// A grader that could not run says nothing about the learner.
		return fmt.Errorf("%s; the repetition was not counted", graded.Message)
	}
	pass := graded.Passed
	if f.Grader != nil || (!pass && graded.Shape) {
		// A grader's reason, or what is wrong with how the value is written.
		result.Reason = graded.Message
	}
	result.Outcome = h.Grade(pass, now)
	if err := b.Save(path); err != nil {
		return err
	}
	if pass {
		_ = os.RemoveAll(focusPrivateDir(dir, rep.Workspace))
	}
	result.Fields = h.Fields
	switch result.Outcome {
	case "retry":
		result.Message = "Try again on the same data."
		if !rep.Review && f.FocusCue != "" {
			result.Message += " " + f.FocusCue
		}
	case "assisted":
		result.Message = "Solved with a demonstration. Try fresh data without help."
	case "corrected":
		result.Message = "Corrected. Try a fresh repetition before scheduling review."
		if o.capture == nil {
			result.Message = "Corrected. Try fresh data with gymctl focus " + name + " --field " + f.Key
		}
	case "repeated-data":
		result.Message = "Correct, but you already passed this exact static data, so it is not counted as a new first try or a delayed review. Fresh data needs the exercise's generator to run."
	case "reviewed":
		result.Message = "Delayed review passed on the first try."
		if o.capture == nil {
			result.Message += " Return to the full exercise."
		}
	case "first-try":
		result.Message = "Correct on the first try."
		if due := h.Fields[f.Key].Due; due != nil {
			result.Message += " Review after " + due.Format(time.RFC3339)
			if o.capture == nil {
				result.Message += " with gymctl focus " + name
			}
		}
	}
	if o.capture != nil {
		*o.capture = result
		return nil
	}
	if o.lesson != nil {
		report, err := learnerReport(cmd.Context(), path, o.scope)
		if err != nil {
			return fmt.Errorf("repetition saved, replan lesson: %w", err)
		}
		result.Following = report.Next
		if pass {
			result.Message = "Repetition passed. Run gymctl lesson for the next available step."
			if result.Outcome == "assisted" {
				result.Message = "Solved with a demonstration. Try fresh data without help."
			}
			if result.Outcome == "corrected" {
				result.Message = "Corrected. Try a fresh repetition before scheduling review."
			}
			if result.Outcome == "reviewed" {
				result.Message = "Delayed review passed on the first try."
			}
			if result.Outcome == "repeated-data" {
				result.Message = "Correct, but you already passed this exact static data, so it is not counted. Fresh data needs the exercise's generator to run."
			}
			if due := h.Fields[f.Key].Due; due != nil {
				result.Message += " Review after " + due.Format(time.RFC3339)
			}
		}
	}
	if err := result.print(cmd); err != nil {
		return err
	}
	if o.lesson != nil && pass && !isJSONOutput() {
		printStep(cmd.OutOrStdout(), result.Following)
	}
	if !pass {
		return fmt.Errorf("focus check failed")
	}
	return nil
}
