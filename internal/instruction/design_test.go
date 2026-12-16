package instruction

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"gymctl/internal/checks"
	"gymctl/internal/variants"
)

func TestDesignBoundaries(t *testing.T) {
	for _, bad := range []string{
		`{}`, `{"skill":"weighted-totals","layout":"pipe","theme":"printing","rows":99}`,
		`{"skill":"row-filtering","layout":"pipe","theme":"printing","rows":6,"script":"echo"}`,
		`{"skill":"row-filtering","layout":"pipe","theme":"printing","rows":6} {}`,
		`{"skill":"row-filtering","layout":"pipe","theme":"{{ .seed }}","rows":6}`,
	} {
		if _, err := Decode(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := Match("learn the piano"); err == nil {
		t.Fatal("matched unrelated goal")
	}
	d, err := Match("advanced weighted totals in a pipe-delimited garden ledger")
	if err != nil || d.Theme != "garden" || d.Rows != 14 || d.Layout != "pipe" || d.Skill != "weighted-totals" {
		t.Fatal(d, err)
	}
}

// Solve from public rows independently of the generator's key expressions.
func TestPublicRowsAgreeWithGrading(t *testing.T) {
	for _, layout := range []string{"comma", "space", "pipe"} {
		for _, rows := range []int{4, 7, 16} {
			for _, review := range []bool{false, true} {
				d := Design{Skill: "weighted-totals", Layout: layout, Rows: rows, Theme: "garden"}
				ex, err := d.Exercise()
				if err != nil {
					t.Fatal(err)
				}
				v, err := variants.Generate(ex.Spec.Generator.Variants, variants.Options{ExerciseName: d.Name(), Seed: 43, Review: review})
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(strings.TrimSpace(string(v.Artifacts[1].Content)), "\n")
				if len(lines) != rows+1 {
					t.Fatal(lines)
				}
				target := strings.Fields(string(v.Artifacts[0].Content))[4]
				units, total := 0, 0
				for _, line := range lines[1:] {
					parts := strings.FieldsFunc(line, func(r rune) bool { return r == '|' || r == ',' || r == ' ' })
					if review {
						parts = []string{parts[1], parts[3], parts[2], parts[0]}
					}
					if parts[0] != target || parts[1] != "sold" {
						continue
					}
					n, _ := strconv.Atoi(parts[2])
					price, _ := strconv.Atoi(parts[3])
					units += n
					total += n * price
				}
				for i, n := range []int{units, total} {
					f := ex.Spec.Answers.Fields[i]
					if !checks.CheckTypedAnswer(f, fmt.Sprint(n), v.AnswerKey) || checks.CheckTypedAnswer(f, "0", v.AnswerKey) {
						t.Fatalf("%s %d review %t field %s", layout, rows, review, f.Key)
					}
				}
			}
		}
	}
}
