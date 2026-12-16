// Package instruction compiles a bounded activity design into a seeded exercise.
// Neither the learner's goal nor model output is interpreted as shell or template code.
package instruction

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"gymctl/internal/scenario"
)

type Design struct {
	Skill  string `json:"skill"`
	Theme  string `json:"theme"`
	Layout string `json:"layout"`
	Rows   int    `json:"rows"`
}

const PlannerPrompt = `Design one terminal data practice activity. Return only a JSON object with exactly these keys: skill ("row-filtering" for selecting and summing quantities or "weighted-totals" for multiplying before summing), theme ("bakery", "garden" or "printing"), layout ("comma", "pipe" or "space"), rows (integer 4 to 16). For an unrelated goal return {}. Do not use tools or provide commands. The learner will practice prerequisites, then transfer the skill to another setting.`

func Decode(raw string) (Design, error) {
	var d Design
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return Design{}, fmt.Errorf("coach did not return a valid activity design")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return Design{}, fmt.Errorf("unexpected text after activity design")
	}
	return d, d.Validate()
}

func (d Design) Validate() error {
	if (d.Skill != "row-filtering" && d.Skill != "weighted-totals") || !slices.Contains([]string{"bakery", "garden", "printing"}, d.Theme) || !slices.Contains([]string{"comma", "pipe", "space"}, d.Layout) || d.Rows < 4 || d.Rows > 16 {
		return fmt.Errorf("unsupported activity design; try a goal about filtering rows or calculating weighted totals")
	}
	return nil
}

func Match(goal string) (Design, error) {
	words := strings.FieldsFunc(strings.ToLower(goal), func(r rune) bool { return !unicode.IsLetter(r) })
	has := func(options ...string) bool {
		for _, word := range options {
			if slices.Contains(words, word) {
				return true
			}
		}
		return false
	}
	d := Design{Theme: "bakery", Layout: "comma", Rows: 7}
	switch {
	case has("weight", "weights", "weighted", "revenue", "cost", "costs", "prices", "price", "receipts", "multiply", "totals", "aggregation", "aggregate", "sales"):
		d.Skill = "weighted-totals"
	case has("filter", "filters", "filtering", "grep", "matching", "rows", "count", "select", "selecting", "csv", "awk", "delimited", "tabular") || has("data") && has("terminal", "shell"):
		d.Skill = "row-filtering"
	default:
		return Design{}, fmt.Errorf("no matching activity; try 'filter CSV rows' or 'calculate weighted totals'")
	}
	if has("garden", "plants", "nursery") {
		d.Theme = "garden"
	} else if has("printing", "print", "books") {
		d.Theme = "printing"
	}
	if has("pipe", "pipes") {
		d.Layout = "pipe"
	} else if has("space", "spaces", "whitespace") {
		d.Layout = "space"
	}
	if has("easy", "simple", "beginner") {
		d.Rows = 4
	} else if has("advanced", "hard", "complex") {
		d.Rows = 14
	}
	return d, nil
}

func (d Design) Name() string { return fmt.Sprintf("guided-%s-%s-%d", d.Theme, d.Layout, d.Rows) }

// Exercise constructs quantities and a separate arithmetic expression from the
// same row definitions. Reviews change the column order and delimiter.
func (d Design) Exercise() (*scenario.Exercise, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	items := map[string][]any{"bakery": {"bread", "cake", "pie"}, "garden": {"rose", "fern", "mint"}, "printing": {"book", "poster", "card"}}[d.Theme]
	sep := map[string]string{"comma": ",", "pipe": "|", "space": " "}[d.Layout]
	alt := "|"
	if sep == alt {
		alt = ","
	}
	v := &scenario.VariantSpec{Choices: []scenario.VariantChoice{{Name: "item", Values: items}}}
	normal := []string{strings.Join([]string{"item", "state", "units", "price"}, sep)}
	review := []string{strings.Join([]string{"price", "item", "units", "state"}, alt)}
	var quantities, amounts []string
	for i := range d.Rows {
		q, p := fmt.Sprintf("q%d", i), fmt.Sprintf("p%d", i)
		v.Choices = append(v.Choices, scenario.VariantChoice{Name: q, Range: &scenario.VariantIntRange{Min: 2, Max: 42}}, scenario.VariantChoice{Name: p, Range: &scenario.VariantIntRange{Min: 3 + int64(i)*4, Max: 6 + int64(i)*4}})
		item, state := "{{ .choices.item }}", "sold"
		switch i % 4 {
		case 1:
			state = "held"
		case 2:
			item = "sample"
		default:
			quantities = append(quantities, ".choices."+q)
			amounts = append(amounts, "(mul .choices."+q+" .choices."+p+")")
		}
		units, price := "{{ .choices."+q+" }}", "{{ .choices."+p+" }}"
		normal = append(normal, strings.Join([]string{item, state, units, price}, sep))
		review = append(review, strings.Join([]string{price, item, units, state}, alt))
	}
	slices.Reverse(review[1:])
	v.Artifacts = []scenario.VariantArtifact{
		{Path: "request.txt", Template: "Find sold batches of {{ .choices.item }} only. Exclude held batches. Price is in whole dollars per unit.\n"},
		{Path: "orders.txt", Template: "{{ if .review }}" + strings.Join(review, "\n") + "{{ else }}" + strings.Join(normal, "\n") + "{{ end }}\n"},
	}
	v.AnswerKey = map[string]any{"units": "{{ sum " + strings.Join(quantities, " ") + " }}", "amount": "{{ sum " + strings.Join(amounts, " ") + " }}"}
	fields := []scenario.AnswerField{
		{Key: "units", Skill: "row-filtering", Type: "int", Prompt: "Read artifacts/request.txt and artifacts/orders.txt. How many units match the request?", FocusCue: "Which two columns decide if a batch belongs?", Expect: &scenario.AnswerExpect{FromKey: ".units"}},
		{Key: "amount", Skill: "weighted-totals", BuildsOn: "units", Type: "int", Prompt: "Read artifacts/request.txt and artifacts/orders.txt. What is the matching revenue in whole dollars?", FocusCue: "Do all matching batches have the same unit price?", Expect: &scenario.AnswerExpect{FromKey: ".amount"}},
	}
	ex := &scenario.Exercise{Metadata: scenario.ExerciseMeta{Name: d.Name(), Track: "data-ops"}, Spec: scenario.ExerciseSpec{Environment: scenario.EnvironmentSpec{Type: "local"}, Generator: &scenario.GeneratorSpec{Variants: v}, Answers: &scenario.AnswerSpec{Fields: fields}}}
	if err := scenario.ValidateAnswerSpec(ex.Spec.Answers); err != nil {
		return nil, err
	}
	return ex, scenario.ValidateVariantSpec(v)
}
