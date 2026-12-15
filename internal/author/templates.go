package author

import (
	"fmt"
	"strings"
)

// PackAPIVersion and ExerciseAPIVersion match the shipped catalog.
const (
	PackAPIVersion     = "gym.jerry.io/v1"
	ExerciseAPIVersion = "gym.jerry.io/v1"
	// AnswerKeyFile holds the private answer key at the exercise root. It is
	// never copied into the learner workspace (only artifacts/ is) and its
	// name also matches gymctl's answer-key filter.
	AnswerKeyFile = "answer-key.json"
)

// ExerciseTemplate describes a starter exercise.
type ExerciseTemplate struct {
	Name  string
	Title string
	Track string
}

// PackTemplate describes a starter pack. When Exercise is set, a ready
// exercise is placed under tasks/<Exercise.Name>/.
type PackTemplate struct {
	Name        string
	Title       string
	Description string
	Exercise    *ExerciseTemplate
}

// PackFiles returns the files of a new pack keyed by slash-separated paths
// relative to the pack root.
func PackFiles(t PackTemplate) map[string][]byte {
	title := t.Title
	if title == "" {
		title = HumanizeName(t.Name)
	}
	desc := t.Description
	if desc == "" {
		desc = "Offline practice exercises for " + title + "."
	}

	files := map[string][]byte{
		"pack.yaml": []byte(fmt.Sprintf(`# Skill pack manifest. Edit freely; see docs/AUTHORING.md in gymctl.
apiVersion: %s
kind: Pack
metadata:
  name: %s
  version: "0.1.0"
  title: %s
  description: %s
spec:
  # Exercises live in one directory per exercise, each with a task.yaml.
  tasksDir: tasks
  requires:
    # Tools learners need on PATH; "gymctl pack doctor" checks them.
    tools: []
    optional: []
`, PackAPIVersion, yamlString(t.Name), yamlString(title), yamlString(desc))),
		"README.md": []byte(fmt.Sprintf(`# %s

%s

## Try it

`+"```sh"+`
gymctl author preview tasks          # see what learners see
gymctl --tasks-dir . list            # list exercises in this pack
gymctl pack add .                    # or register the pack permanently
`+"```"+`

## Add an exercise

`+"```sh"+`
gymctl create exercise my-next-exercise --pack .
`+"```"+`
`, title, desc)),
	}

	if t.Exercise != nil {
		ex := *t.Exercise
		if ex.Track == "" {
			ex.Track = t.Name
		}
		for rel, data := range ExerciseFiles(ex) {
			files["tasks/"+ex.Name+"/"+rel] = data
		}
	}
	return files
}

// ExerciseFiles returns a ready, offline beginner exercise keyed by paths
// relative to the exercise directory. The learner reads a small auth log and
// answers two questions; grading compares answer.txt with answer-key.json.
func ExerciseFiles(t ExerciseTemplate) map[string][]byte {
	title := t.Title
	if title == "" {
		title = HumanizeName(t.Name)
	}
	track := t.Track
	if track == "" {
		track = "custom"
	}

	return map[string][]byte{
		"task.yaml":                 []byte(exerciseYAML(t.Name, title, track)),
		"README.md":                 []byte(exerciseReadme(title)),
		"hints/01-where-to-look.md": []byte(hintWhereToLook),
		"hints/02-commands.md":      []byte(hintCommands),
		"artifacts/auth.log":        []byte(authLog),
		AnswerKeyFile:               []byte(answerKeyJSON),
	}
}

func exerciseYAML(name, title, track string) string {
	return fmt.Sprintf(`# Exercise spec. Learner-facing text lives in metadata.title,
# spec.brief, spec.description, answer prompts, and the hint files.
# Grading data (answer-key.json) is private and never copied to learners.
apiVersion: %s
kind: Exercise
metadata:
  name: %s
  title: %s
  track: %s
spec:
  difficulty: beginner
  estimatedTime: 10m
  points: 100
  # scaffold -> draft -> ready. "ready" exercises must pass "gymctl validate".
  implementationStatus: ready
  learningOutcomes:
    - Read a plain-text authentication log
    - Count and group log lines with standard shell tools
  tags: [logs, beginner, offline]
  brief:
    summary: Someone is knocking on the SSH door
  description: |
    The overnight SSH log for a small server is in artifacts/auth.log.
    Before anyone changes the firewall, work out what actually happened.

    1. How many login attempts failed?
    2. Which account had the most failed attempts?

    Write your answers to answer.txt in the workspace, or run "gymctl answer".
  # "local" exercises run entirely offline: gymctl copies artifacts/ into
  # ~/.gym/workdir/<name> and grades answer.txt there.
  environment:
    type: local
  answers:
    file: answer.txt
    format: kv
    answerKey: %s
    fields:
      - key: failed_logins
        prompt: Number of failed login attempts
        type: int
        expect:
          fromKey: .failed_logins
      - key: top_user
        prompt: Account with the most failed attempts
        type: string
        caseInsensitive: true
        expect:
          fromKey: .top_user
  hints:
    - cost: 10
      file: hints/01-where-to-look.md
    - cost: 20
      file: hints/02-commands.md
  successMessage: Nice work. You can read an auth log under pressure.
`, ExerciseAPIVersion, yamlString(name), yamlString(title), yamlString(track), AnswerKeyFile)
}

func exerciseReadme(title string) string {
	return strings.TrimLeft(fmt.Sprintf(`
# %s (author notes)

Learners never see this file. Use it for intent, sources and grading notes.

## Files

| File | Purpose | Learner sees it? |
|---|---|---|
| task.yaml | Exercise spec: brief, description, answer fields, hints | Brief, description, prompts |
| artifacts/ | Evidence copied into the learner workspace | Yes |
| hints/*.md | Hints, revealed one at a time for points | When requested |
| answer-key.json | Expected answers, read only by the grader | No |

## Change the exercise

1. Replace artifacts/auth.log with your own evidence.
2. Update the questions in spec.description and spec.answers.fields.
3. Put the correct values in answer-key.json (keys match fromKey).
4. Check it: gymctl validate task.yaml && gymctl author preview .

## Expected solution

grep -c "Failed password" artifacts/auth.log
grep "Failed password" artifacts/auth.log | awk '{print $6}' | sort | uniq -c | sort -rn
`, title), "\n")
}

const hintWhereToLook = `# Where to look

Every failed attempt in artifacts/auth.log contains the words
"Failed password". Successful logins say "Accepted password" instead.
`

const hintCommands = `# Commands that help

Count matching lines:

    grep -c "Failed password" artifacts/auth.log

Group failures by account (the word after "for"):

    grep "Failed password" artifacts/auth.log | awk '{print $6}' | sort | uniq -c
`

const authLog = `2026-01-05T08:00:01Z sshd[1101]: Accepted password for alice from 10.0.0.5 port 50122
2026-01-05T08:02:17Z sshd[1102]: Failed password for admin from 203.0.113.9 port 41822
2026-01-05T08:02:19Z sshd[1103]: Failed password for admin from 203.0.113.9 port 41830
2026-01-05T08:02:22Z sshd[1104]: Failed password for root from 203.0.113.9 port 41844
2026-01-05T08:05:40Z sshd[1105]: Accepted password for bob from 10.0.0.7 port 52010
2026-01-05T08:07:03Z sshd[1106]: Failed password for admin from 198.51.100.4 port 60211
2026-01-05T08:09:55Z sshd[1107]: Accepted password for alice from 10.0.0.5 port 50190
2026-01-05T08:12:31Z sshd[1108]: Failed password for backup from 198.51.100.4 port 60250
`

const answerKeyJSON = `{
  "failed_logins": 5,
  "top_user": "admin"
}
`
