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
| `text` (or `string`) | free text | `caseInsensitive`; `contains: true` passes when the expected text appears in the answer |
| `int` | a whole number | exact |
| `number` | a number | `tolerance` (absolute) or `tolerancePercent` (of the expected value) |
| `set` | comma-separated items | order ignored |
| `choice` | the letter of one option | the chosen option must match `expect` |
| `file_sha256` | nothing; grades a file in the workspace | hash of `path` |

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

The variable name is the key in capitals, with anything that is not a letter or
digit turned into `_`: `c2_domain` becomes `ANSWER_C2_DOMAIN`. `gymctl
validate` rejects two keys that map to the same variable, choices without
`type: choice`, and options that only apply to another type.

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
