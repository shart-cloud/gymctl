# Authoring packs and exercises

`gymctl create` scaffolds a skill pack or a single exercise. `gymctl author
preview` shows what a learner will see. Neither needs an installed exercise
catalog, and neither touches your learner state.

## Commands

| Command | What it does |
|---|---|
| `gymctl create pack <name>` | Create `./<name>/` with `pack.yaml`, a README and a ready starter exercise. |
| `gymctl create pack <name> --dir <parent>` | Create the pack at `<parent>/<name>/` instead. |
| `gymctl create pack <name> --exercise <ex>` | Name the starter exercise (default `<name>-first-steps`). |
| `gymctl create pack <name> --empty` | Create the pack with no exercise. |
| `gymctl create exercise <name> --pack <pack-root>` | Create `<pack-root>/<tasksDir>/<name>/`. `tasksDir` comes from `pack.yaml` (default `tasks`). |
| `gymctl create exercise <name> --dir <parent>` | Create `<parent>/<name>/`, outside any pack. |
| `gymctl author preview <path>` | Show the learner view of an exercise or a pack. |
| `gymctl author preview <path> --hints` | Also show hint text. |
| `gymctl author verify <path>` | Check an exercise or pack offline and report failures. |

`create exercise` needs exactly one of `--pack` or `--dir`. Other flags:
`--title`, `--track` (default: the pack's name, or `custom` with `--dir`), and
for packs `--title` and `--description`. Add `-o json` to any of these for
machine-readable output.

Names are lowercase slugs: letters, digits and single hyphens, at most 63
characters (`log-basics`, `sec503-01`). The exercise name is its ID in
`gymctl list`, `start` and the learner-state file, so it must be unique across
every pack you use together. `create exercise --pack` refuses a name that the
pack already uses.

## Safety

- The new pack or exercise directory must not exist yet, or must be empty.
  Existing files are never overwritten.
- Every file is written inside that directory. Only missing parent
  directories of it are created (for example the pack's `tasks/`).
- If a write fails part way, the files and directories that `create` made are
  removed again.
- A `pack.yaml` whose `tasksDir` points outside the pack is rejected.

## What you get

```
log-basics/
├── pack.yaml                     # pack manifest
├── README.md
└── tasks/
    └── log-basics-first-steps/
        ├── task.yaml             # exercise spec (YAML)
        ├── README.md             # author notes; learners never see it
        ├── hints/
        │   ├── 01-where-to-look.md
        │   └── 02-commands.md
        ├── artifacts/
        │   └── auth.log          # copied into the learner workspace
        └── answer-key.json       # private; read only by the grader
```

The starter exercise is a `ready`, beginner, fully offline exercise
(`environment.type: local`). The learner reads an SSH log and writes two
answers to `answer.txt`. Grading compares them with `answer-key.json` via
`expect.fromKey`. It needs no Docker, Kubernetes or network.

## Edit it

The cockpit and interactive CLI render exercise descriptions with Charm’s
Glamour. Use a blank line before lists, backticks around paths and commands,
and fenced code blocks for examples. Keep lines of code short enough for a
split terminal. Hints support the same formatting. Redirected CLI output and
the generated `QUESTION.md` keep their text format.

- **Learner text** lives in `task.yaml` (`metadata.title`, `spec.brief`,
  `spec.description`, `spec.learningOutcomes`, answer `prompt`s) and in the
  Markdown hint files.
- **Evidence** goes in `artifacts/`. Everything there is copied into the
  learner's workspace, except files whose names contain `answer-key` /
  `answer_key` or end in `.key.json`, `.key.yaml` or `.key.yml`.
- **Expected answers** go in `answer-key.json`, outside `artifacts/`. Each
  field's `expect.fromKey` is a jq path into it (`.failed_logins`). Avoid
  `expect.value` in `task.yaml`: anyone who can read the task can read it.
  Preview warns when you use it.
- **Status**: `implementationStatus` is `scaffold`, `draft` or `ready`. A
  `ready` exercise must pass `gymctl validate`.

The full field list is in `internal/scenario/schemas/exercise.schema.json`.

## Answer fields

Each entry in `spec.answers.fields` is one question. The learner answers it in
`answer.txt` (`key=value`), with an `ANSWER_<KEY>` variable and `gymctl grade`,
or in the `gymctl grade --form` window.

| `type` | Learner types | Grading options |
| --- | --- | --- |
| `text` (or `string`) | free text | `caseInsensitive`; `contains: true` passes when the expected text appears in the answer; or a `grader` command instead of `expect` (see below) |
| `int` | a whole number | exact |
| `number` | a number | `tolerance` (absolute) or `tolerancePercent` (of the expected value) |
| `set` | comma-separated items | order ignored |
| `choice` | the letter of one option | the chosen option must match `expect` |
| `utc_timestamp` | a UTC time in any usual spelling | the same instant, to the precision of the expected value |
| `hostname` | a host name | letter case and one trailing dot ignored |
| `file_sha256` | nothing; grades a file in the workspace | hash of `path` |

`text` compares the answer exactly as written. Use the two tolerant types
when several spellings are the same answer, so a correct value is not failed
for its format:

- `utc_timestamp` accepts `2025-11-02T02:30:14Z`,
  `2025-11-02T02:30:14+0000` (what `zeek-cut -u` prints),
  `2025-11-02T02:30:14+00:00`, `2025-11-02 02:30:14` (no zone is read as UTC),
  any of them with fractional seconds, and epoch seconds
  (`1762050614.532`). A value with another offset is converted to UTC, so
  `2025-11-01T21:30:14-05:00` is the same answer. The comparison stops at the
  precision of the expected value: with `...:14Z` expected, `...:14.987Z`
  passes; with `...:14.532Z` expected, the answer needs those milliseconds.
  When the expected value is a time of day only (`02:30:14`), the answer may
  be a time of day or a full date and time; when it has a date, a time of
  day alone is rejected with a note to add the date. The expected value, from
  `expect.value` or `expect.fromKey`, may use any accepted spelling.
- `hostname` compares names after lower-casing both and dropping one
  trailing dot, so `Update.Example.NET.` matches `update.example.net`. An
  answer with a scheme, a port, a path, a space or quotes is rejected as not
  a host name, without being graded.

Both are checked when the answer is saved (`gymctl grade`, the form,
`gymctl answer --set`): a value that cannot be read is refused with the
accepted forms, as a malformed integer is. They work with `expect.value` and
`expect.fromKey`, in focused practice and in `gymctl author verify`, which
also rejects an expected value that is not a time or a host name. `contains`,
`choices`, `tolerance` and `grader` do not apply to them.

When an answer is wrong only in how it is written, the reason says so and
never gives the expected value: `not an integer`, `not one of the choices`,
`not a UTC time`, or for a `text` field `leave out the quotation marks`,
`upper and lower case matter for this field`, `leave out the trailing dot`
and, when the expected text is a date and time, `the time is right but it is
compared as text`. Prefer `utc_timestamp` to a `text` field for times.

A `choice` field lists at least two `choices`, each with a `key` (the letter)
and `text`. Add `value` when the answer key stores something other than the
text, such as `"yes"`. Quote `yes`, `no`, `on` and `off` in YAML, or they load
as booleans.

```yaml
answers:
  file: answer.txt
  answerKey: answer-key.json
  fields:
    - key: c2_domain
      prompt: "Domain the beacon calls"
      type: text
      caseInsensitive: true
      expect:
        fromKey: ".c2_domain"
    - key: scan_type
      prompt: "Which scan is this?"
      type: choice
      choices:
        - { key: A, text: "TCP connect scan", value: connect }
        - { key: B, text: "SYN scan", value: syn }
        - { key: C, text: "FIN scan", value: fin }
      expect:
        fromKey: ".scan_type"
```

The answer form and the cockpit answers panel list every input a choice
accepts: the letter, the text and, when it differs, the `value` (`A  TCP
connect scan  (or connect)`).

### Grade an answer with a command

Some answers are right because of what they do, not how they are spelled: a
capture filter, a display filter, a detection rule. Give such a field a
`grader` instead of `expect`, and gymctl runs your command on the learner's
value wherever a field is graded: `gymctl check`, `gymctl grade` and its form,
the cockpit, exam scoring, the MCP `gym_check` tool, and single-field practice
with `gymctl focus`. Put `skill`, `focusCue` and `buildsOn` on this field, not
on a count beside it, so focused practice grades the method itself.

```yaml
    - key: syn_filter
      skill: bpf-tcpflags
      focusCue: "Are you comparing the whole flags byte or testing one bit?"
      prompt: "BPF filter: SYN and no other flag bit"
      type: text
      grader:
        command: ["python3", "${PACK_DIR}/scenario-gen/grade.py", "filter", "syn_only"]
        timeout: 30s        # optional; default 30s, at most 5m
```

`command` is an argument list. It is run directly, without a shell, from the
task directory. `${PACK_DIR}`, `${TASK_DIR}`, `${GYM_WORKDIR}` and
`${GYM_ARTIFACTS}` are replaced in each argument; nothing else is, and the
learner's value never appears on the command line. The command reads
everything else from its environment:

| Variable | Holds |
| --- | --- |
| `GYM_ANSWER_VALUE` | the learner's answer for this field, trimmed, exactly as typed |
| `GYM_ANSWER_FIELD` | the field's `key` |
| `GYM_ANSWER_KEY` | path of this attempt's private answer key (unset when the exercise has none) |
| `GYM_WORKDIR` | the learner's workspace; in focused practice, the repetition's workspace |
| `GYM_ARTIFACTS` | `$GYM_WORKDIR/artifacts`, the files the learner was given |
| `PACK_DIR`, `TASK_DIR` | the pack root and the exercise directory |

`GYM_WORKDIR` and `GYM_ANSWER_KEY` mean the same as they do for script checks.
They point at the right files whether the generator ran or the exercise fell
back to its static artifacts, so use them and never a path of your own.

The contract for the command:

- **Exit status decides.** `0` passes. `1` means the answer is wrong. Any
  other status, a timeout, or a command that cannot start means the answer
  could not be graded: the field is not passed, and it is not recorded as a
  miss either (focused practice refuses to count the repetition).
- **The first line of standard output is the reason the learner reads**, on
  the field's own line, in `gymctl focus` and in `gym_check`. Say what is wrong
  with the answer they gave ("selects 12 packets, which is not the right set",
  "that is display-filter syntax; write a BPF filter"). **Never print a value
  from the answer key**: not the expected filter, not an address, not which
  option is right. A leading `<key>:` is dropped. Later lines are ignored.
- Standard error and the command line are shown only with
  `gymctl check --verbose`. Keep answer-key values out of standard error too.
- Treat `GYM_ANSWER_VALUE` as hostile text. Pass it to a tool as one argument
  (`subprocess.run(["tcpdump", "-r", cap, value])`), never through a shell,
  `eval` or string formatting into a command. Reject a value that starts with
  `-` if the tool would read it as an option.
- gymctl does not run the command for a blank answer, a value over 8 KB or
  one that contains a NUL byte.
- The same command grades a full exercise and a focused repetition, where the
  answer file holds only the value. Read the answer from `GYM_ANSWER_VALUE`,
  not from `answer.txt`.

A field has `expect` or `grader`, never both. `grader` needs `type: text` and
does not combine with `contains` or `caseInsensitive`. `gymctl author verify`
checks the shape, the timeout, that the program is on `PATH` or exists, and
that every `${PACK_DIR}` or `${TASK_DIR}` file the command names exists. It
does not run the command, so the exercise is reported as needing a runtime
test: start it, then confirm that a correct answer passes, an equivalent one
passes, and a wrong answer that happens to give the right count fails.

Keep a script check for work the learner leaves in the workspace (a carved
capture, a rule file). When a script check fails, the first line it prints is
shown as the reason; the `bash -c` command line appears only with `--verbose`.

### Generated choices

For an exercise with a generator, the right option changes with every seed,
so the options cannot be written in the task. Give the field `distractors`
instead of `choices`, and gymctl builds the options from the attempt's answer
key when the exercise starts:

```yaml
    - key: beacon_c2_ip
      prompt: "External C2 IP receiving periodic beacons"
      type: choice
      distractors:
        fromKey: ".decoys.beacon_c2_ip"   # optional: wrong values the generator wrote
        count: 3                          # wrong options to show, 3 by default
      expect:
        fromKey: ".beacon_c2_ip"
```

The options are the expected value and `count` wrong values, lettered from A.
Wrong values come from `distractors.fromKey` first (a list or a single value),
then, for addresses, other addresses of the same family in the answer key (the
other hosts in the scenario), then near misses: an address in the same /24 or
/64, or a count off by one, two, ten or a factor of two. A text answer only
gets the wrong values `fromKey` names. The order is seeded by the attempt, so
the form, the cockpit, `QUESTION.md` and grading show the same letters.
Learners can pick a letter or type the value itself.

Before the exercise starts, and when no wrong values are found, the field
takes a typed answer graded like `text` without case.

The variable name is the key in capitals, with anything that is not a letter or
digit turned into `_`: `c2_domain` becomes `ANSWER_C2_DOMAIN`. `gymctl
validate` rejects two keys that map to the same variable, choices or
distractors without `type: choice`, a field with both, and options that only
apply to another type.

### Adaptive difficulty

Set `spec.adaptive: true` on a local exercise with a generator to enable
[mastery-based practice](PRACTICE.md#adaptive-difficulty). Only fields with
`distractors` switch to case-insensitive typed answers. Fixed choices stay
visible. Write prompts that work with or without letters, and put the most
explicit hint last. Unset or false preserves the authored settings.

Use the same skill label on at least two distinct ready exercises so a
learner can reach mastery. Multiple seeds of one exercise count only once.

## Group exercises by skill

Use `spec.skills` to name the skills an exercise actually tests. For example,
two different tasks that both assess grouping rows could each declare
`skills: [row-grouping]`. Choose stable names and put the main skill first.
Placement suggests that first skill for follow-up. Two distinct exercises
are needed to demonstrate mastery. A skill covered by one task can reach
`demonstrated`.

Older packs use `spec.tags`, then the exercise track if there are no tags.
Labels are trimmed, lowercased, and counted once per exercise. Changes to
labels apply to existing evidence when the learner next runs `gymctl skills`.

## Check it

```sh
gymctl validate log-basics/tasks/log-basics-first-steps/task.yaml
gymctl author preview log-basics                                 # pack summary
gymctl author preview log-basics/tasks/log-basics-first-steps   # learner view
```

`author preview` accepts a `task.yaml`, an exercise directory, a pack root or
any directory of exercises. It **only reads files**. It never runs generators,
setup steps, checks or scripts. It never prints check definitions, expected
values, answer keys or the success message. Hints are listed with their cost;
`--hints` shows their text, and a hint file outside the exercise directory is
not read. A footer lists what is hidden (check count, answer key, generator,
setup steps) and any validation issues.

## Verify a pack before publishing

```sh
gymctl author verify log-basics
gymctl author verify log-basics/tasks/log-basics-first-steps --json
make verify-exercises   # bundled pack and examples, also run in CI
```

Pass a pack root, `pack.yaml`, a directory of exercises, or a single
`task.yaml`. The verifier reports all failing exercises and exits nonzero
if any fail. Empty directories fail too. Every definition must load and
have a unique name. Drafts and scaffolds skip the remaining checks.

For ready exercises, verification checks setup paths, hints, practical
check configuration, and quiz questions against their answer hashes.
It uses Bash's parse-only mode for script checks. A field `grader` is
checked for shape and for the files it names, and is never run. Static answer keys and
declarative variants go through the field grader with blank and reference
answers. Choices are tested by key. Declarative variants use seeds 1, 2,
and 3 so a failed seed can be reproduced.

Verification leaves learner progress and workspaces alone. A passing
offline check still needs a live exercise run when `needsRuntime` is true.
This includes command generators, setup commands, practical checks, and
files that learners must create. Test those in the intended environment
before publishing.

## Practice it

```sh
gymctl --tasks-dir ./log-basics start log-basics-first-steps
cd ~/.gym/workdir/log-basics-first-steps
grep -c "Failed password" artifacts/auth.log
export ANSWER_FAILED_LOGINS=5 ANSWER_TOP_USER=...
gymctl grade             # or gymctl grade --form, or write answer.txt yourself
```

To make the pack available to every command without `--tasks-dir`, register
it with `gymctl pack add ./log-basics`.
