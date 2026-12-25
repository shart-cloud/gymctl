package questions

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestLoadSelectAndGradeQuestions(t *testing.T) {
	dir := t.TempDir()
	bank := `apiVersion: gym.jerry.io/v1
kind: QuestionBank
metadata:
  name: test-bank
  track: gx-ia
questions:
  - id: q-mcq-1
    type: mcq
    objective: "1.1"
    exercise: gx-ia-tls-decrypt-001
    prompt: "Which key log format does Wireshark read for TLS 1.3?"
    choices:
      - key: A
        text: "PEM private key"
      - key: B
        text: "NSS SSLKEYLOGFILE"
    answer: B
    explanation: "PFS ciphers require per-session traffic secrets from SSLKEYLOGFILE."
  - id: q-viva-1
    type: viva
    objective: "6.1"
    exercise: gx-ia-stimulus-response-001
    prompt: "How do you distinguish an open TCP port teardown RST from a closed-port RST/ACK?"
    rubric:
      - "Inspect tcp.flags (0x014 RST/ACK from target vs bare RST from scanner)"
      - "Check direction (target -> scanner vs scanner -> target)"
`
	if err := os.WriteFile(filepath.Join(dir, "gx-ia.yaml"), []byte(bank), 0o644); err != nil {
		t.Fatal(err)
	}

	pool, err := LoadFromDirs([]string{dir})
	if err != nil {
		t.Fatalf("LoadFromDirs: %v", err)
	}
	if len(pool) != 2 {
		t.Fatalf("expected 2 questions, got %d", len(pool))
	}

	picked := Select(pool, SelectOptions{Exercise: "gx-ia-tls-decrypt-001", Count: 1, Seed: 42})
	if len(picked) != 1 || picked[0].ID != "q-mcq-1" {
		t.Fatalf("expected exercise-anchored q-mcq-1, got %+v", picked)
	}

	if ok, _ := GradeDeterministic(picked[0], "b"); !ok {
		t.Fatalf("expected case-insensitive B to pass MCQ")
	}
	if ok, _ := GradeDeterministic(picked[0], "A"); ok {
		t.Fatalf("expected A to fail MCQ")
	}
}

func mcqFixture() Question {
	return Question{
		ID: "q-shuffle", Type: TypeMCQ, Prompt: "Pick the SYN/ACK.",
		Choices: []Choice{
			{Key: "A", Text: "0x002"}, {Key: "B", Text: "0x012"}, {Key: "C", Text: "0x014"}, {Key: "D", Text: "0x004"},
		},
		Answer: "B",
	}
}

func TestShuffleChoicesMovesAnswerKey(t *testing.T) {
	q := mcqFixture()
	positions := map[string]int{}
	for seed := int64(1); seed <= 200; seed++ {
		got := ShuffleChoices(q, seed)
		if len(got.Choices) != 4 {
			t.Fatalf("seed %d: lost choices: %+v", seed, got.Choices)
		}
		seen := map[string]bool{}
		for i, c := range got.Choices {
			if want := string(rune('A' + i)); c.Key != want {
				t.Fatalf("seed %d: choice %d labeled %s, want %s", seed, i, c.Key, want)
			}
			seen[c.Text] = true
			if c.Key == got.Answer && c.Text != "0x012" {
				t.Fatalf("seed %d: answer key %s points at %q", seed, got.Answer, c.Text)
			}
		}
		if len(seen) != 4 {
			t.Fatalf("seed %d: duplicated choices: %+v", seed, got.Choices)
		}
		if ok, _ := GradeDeterministic(got, got.Answer); !ok {
			t.Fatalf("seed %d: shuffled key does not grade as correct", seed)
		}
		if again := ShuffleChoices(q, seed); again.Answer != got.Answer || again.Choices[0] != got.Choices[0] {
			t.Fatalf("seed %d: shuffle is not reproducible", seed)
		}
		positions[got.Answer]++
	}
	if len(positions) != 4 {
		t.Fatalf("correct answer should land on every letter over 200 seeds, got %v", positions)
	}
	for letter, n := range positions {
		if n > 90 {
			t.Errorf("answer lands on %s in %d of 200 seeds", letter, n)
		}
	}
	if q.Answer != "B" || q.Choices[1].Text != "0x012" {
		t.Fatalf("ShuffleChoices modified its input: %+v", q)
	}
}

func TestShuffleChoicesKeepsPositionalAndNonMCQ(t *testing.T) {
	positional := mcqFixture()
	positional.Choices[3].Text = "All of the above"
	referenced := mcqFixture()
	referenced.Explanation = "Option C is the RST/ACK from a closed port."
	unkeyed := mcqFixture()
	unkeyed.Answer = "Z"
	short := Question{ID: "s", Type: TypeShortAnswer, Answer: "255"}

	for name, q := range map[string]Question{"all of the above": positional, "explanation names a letter": referenced, "answer names no choice": unkeyed, "short answer": short} {
		for seed := int64(1); seed <= 20; seed++ {
			got := ShuffleChoices(q, seed)
			if got.Answer != q.Answer || len(got.Choices) != len(q.Choices) {
				t.Fatalf("%s: changed: %+v", name, got)
			}
			for i := range q.Choices {
				if got.Choices[i] != q.Choices[i] {
					t.Fatalf("%s: seed %d reordered choices", name, seed)
				}
			}
		}
	}
}

func TestGradeDeterministicNormalizes(t *testing.T) {
	short := Question{Type: TypeShortAnswer, Answer: "ip.flags.rb == 1", Accept: []string{"ip.flags.rb eq 1", "0x8000"}}
	mcq := mcqFixture()
	tests := []struct {
		name   string
		q      Question
		answer string
		want   bool
	}{
		{"exact", short, "ip.flags.rb == 1", true},
		{"no spaces", short, "ip.flags.rb==1", true},
		{"case and padding", short, "  IP.Flags.RB  ==  1 ", true},
		{"accept list", short, "ip.flags.rb  EQ 1", true},
		{"accept list hex", short, "0X8000", true},
		{"different value", short, "ip.flags.rb == 0", false},
		{"blank", short, "   ", false},
		{"mcq letter", mcq, " b ", true},
		{"mcq choice text", mcq, "0X012", true},
		{"mcq wrong text", mcq, "0x014", false},
		{"mcq wrong letter", mcq, "C", false},
		{"viva is not deterministic", Question{Type: TypeViva}, "anything", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, detail := GradeDeterministic(tt.q, tt.answer); got != tt.want {
				t.Fatalf("GradeDeterministic(%q) = %v (%s), want %v", tt.answer, got, detail, tt.want)
			}
		})
	}
	if got := mcq.CorrectAnswer(); got != "B: 0x012" {
		t.Fatalf("CorrectAnswer = %q", got)
	}
}

func TestSelectFilters(t *testing.T) {
	pool := []Question{
		{ID: "a", Type: TypeMCQ, Track: "gx-ia", Objective: "7.1", Difficulty: "beginner", Skill: "bpf"},
		{ID: "b", Type: TypeShortAnswer, Track: "gx-ia", Objective: "7.2", Difficulty: "advanced", Tags: []string{"ipv6"}},
		{ID: "c", Type: TypeViva, Track: "gx-ia", Objective: "17.1", Exercise: "ex-frag"},
		{ID: "d", Type: TypeCounterfactual, Track: "gx-ia", Objective: "1.1"},
		{ID: "e", Type: TypeMCQ, Track: "sec503", Objective: "7.1"},
	}
	topics := map[string][]string{"ex-frag": {"fragmentation", "tshark"}}
	tests := []struct {
		name string
		opts SelectOptions
		want string
	}{
		{"domain prefix", SelectOptions{Track: "gx-ia", Objective: "7"}, "a,b"},
		{"exact objective", SelectOptions{Track: "gx-ia", Objective: "7.2"}, "b"},
		{"prefix is not substring", SelectOptions{Track: "gx-ia", Objective: "1"}, "d"},
		{"type viva excludes counterfactual", SelectOptions{Track: "gx-ia", Type: "viva"}, "c"},
		{"mode viva includes counterfactual", SelectOptions{Track: "gx-ia", Mode: "viva"}, "c,d"},
		{"difficulty", SelectOptions{Track: "gx-ia", Difficulty: "Advanced"}, "b"},
		{"skill field", SelectOptions{Track: "gx-ia", Skill: "BPF"}, "a"},
		{"skill from tags", SelectOptions{Track: "gx-ia", Skill: "ipv6"}, "b"},
		{"skill from linked exercise", SelectOptions{Track: "gx-ia", Skill: "fragmentation", ExerciseTopics: topics}, "c"},
		{"no match", SelectOptions{Track: "sec503", Mode: "viva"}, ""},
		{"all tracks", SelectOptions{Type: "mcq"}, "a,e"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.opts.Count, tt.opts.Seed = 10, 3
			var ids []string
			for _, q := range Select(pool, tt.opts) {
				ids = append(ids, q.ID)
			}
			sort.Strings(ids)
			if got := strings.Join(ids, ","); got != tt.want {
				t.Fatalf("Select = %q, want %q", got, tt.want)
			}
		})
	}

	avail := Describe(pool, "gx-ia")
	if strings.Join(avail.Tracks, ",") != "gx-ia,sec503" || strings.Join(avail.Objectives, ",") != "1.1,17.1,7.1,7.2" || strings.Join(avail.Skills, ",") != "bpf" {
		t.Fatalf("Describe = %+v", avail)
	}
}

func TestLoadBankSkillField(t *testing.T) {
	dir := t.TempDir()
	bank := "kind: QuestionBank\nmetadata:\n  track: gx-ia\nquestions:\n  - id: q1\n    type: short_answer\n    skill: bpf-filters\n    prompt: p\n    answer: \"tcp[13] & 2 != 0\"\n"
	if err := os.WriteFile(filepath.Join(dir, "b.yaml"), []byte(bank), 0o644); err != nil {
		t.Fatal(err)
	}
	pool, err := LoadFromDirs([]string{dir})
	if err != nil || len(pool) != 1 || pool[0].Skill != "bpf-filters" {
		t.Fatalf("skill not loaded: %+v %v", pool, err)
	}
}
