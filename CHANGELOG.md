# Changelog

## Unreleased

### Added

- Answer field types `utc_timestamp` and `hostname`. A UTC timestamp accepts
  every usual spelling of one instant (`...T02:30:14Z`, `+0000` as
  `zeek-cut -u` prints it, a space for the `T`, fractional seconds, epoch
  seconds, or a time of day when the expected value is one) and compares to
  the precision of the expected value. A host name ignores letter case and
  one trailing dot. `text` fields compare exactly as before.

### Changed

- Wrong-format answers say what is wrong with the format (not an integer,
  not a UTC time, quoted, wrong letter case) without giving the expected
  value. The integer message no longer cites example values.

### Fixed

- Grader commands, script checks, generators, setup scripts and demos run in
  their own process group. A timeout, a cancelled check or Ctrl+C ends
  everything they started, and a grader that leaves a background process
  behind no longer hangs or outlives the check.
- Progress, focus history and tutor state are updated under a lock file
  beside each file and written atomically, so the CLI, the cockpit and the
  MCP server no longer overwrite each other's updates.
- Integer answers accept `0x` hex values.
## 2.1.0 (2026-12-16)

### Added

- Start a guided terminal lesson with `gymctl learn`. Practice filtering rows
  and calculating weighted totals on generated data, check intermediate
  results and return for delayed reviews.
- Use `focus`, `lesson` and `learner` to practice a single skill, choose the
  next activity and inspect your evidence.
- In the Ghostty build, press F8 for a separate demonstration terminal.
  Opt into live coaching with `--auto-coach` and save teaching outcomes with
  `--remember`. The latest ten sessions guide prompt selection per exercise.
- Connect agents with `cockpit --agent-hooks` for editable Bash suggestions
  and live outcomes. The optional `--teach` and `--learner` MCP tools manage
  guided practice and expose learner reports.
- New shipping and venue exercises, a searchable cockpit command palette,
  and an updated home dashboard.


- Local generated exercises can opt into `spec.adaptive` to switch from
  generated choices to typed answers and offer fewer hints as skills improve.
  Quarterly Sales Aggregation uses this setting. Resuming keeps the same help.

- `gymctl grade` answers an exercise from `ANSWER_<KEY>` variables
  (`ANSWER_C2_DOMAIN=…`), saves them to `answer.txt` and runs the checks.
  `--form` opens a terminal form instead; it also opens when nothing is set.
  `gymctl answer` and the cockpit's Answers tab use the same choices.
- Multiple-choice answer fields (`type: choice` with lettered `choices`), and
  `text` as a name for `string`.
- Generated multiple choice: a `choice` field with `distractors` instead of
  `choices` builds its options from each attempt's answer key, mixing the
  right value with decoys the generator names, other addresses in the
  scenario, and near misses. Options are seeded per attempt, and a value
  typed instead of a letter still counts.
- `gym_context` lists the options of multiple-choice fields, without saying
  which is right.
- `contains: true` for text answers and `tolerancePercent` for number answers.
- `QUESTION.md` and `gymctl q` list each answer's variable and its choices.

### Changed

- The cockpit is the default launch mode in builds with the embedded terminal.
  Bare `gymctl` reopens work in progress in the cockpit (the practice item,
  the exam, or the exercise you started) and shows the home dashboard
  otherwise. New practice sessions open in the cockpit unless
  `practice.cockpit: false` is set in `config.yaml` or a profile.
- Arcade runs follow your learner history. With SQLite (`gymctl setup --sqlite`)
  they are saved in the database's new `arcade_runs` table instead of
  `~/.gym/arcade.yaml`. Existing runs are copied in by `setup` and on the next
  recorded run; `arcade.yaml` is kept as a backup. Arcade results still never
  count toward passes or readiness.
- SQLite learner databases move to schema version 3 the next time a command
  records progress. Viewing commands never upgrade the schema.

### Fixed

- A skipped viva question in `gymctl quiz` showed "VIVA NEEDS WORK" instead of
  "SKIPPED".
- `gymctl recover` reported success when a backup archive failed to finish
  writing, or when restoring a file failed partway; both now return an error.
- `gymctl cleanup` no longer counts a Docker size it could not parse.

### Development

- CI runs golangci-lint (`make lint`) over the whole module and fails on any
  issue. The existing issues were fixed; see below. `make lint-new` shows only
  issues added since `origin/main`.
- CI runs [antislop](https://github.com/skew202/antislop) (`make antislop`) and
  fails on `TODO`/`FIXME` markers and stubbed code. Rules are in `antislop.toml`.

## 2.0.0 (2026-12-15)

gymctl 2.0 makes practice personal: one dashboard, saved sessions, your own
profiles, coaches and exercises, and a learner history that remembers how you
solved things. 1.x data and commands keep working; see
[migrating to 2.0](docs/MIGRATING.md).

### Added

- `gymctl setup`: finds or adds exercises (`--pack`), creates and selects a
  daily profile, reports where history is kept and which coaches are
  installed. Safe to run again.
- Home dashboard: `gymctl` in a terminal, or `gymctl home --plain|--json`.
- Profiles (`~/.gym/profiles`) and named coaches (`~/.gym/agents`) with
  `gymctl profile` and `gymctl agent`. Coach, cockpit, quiz grading and
  cheatsheets all use the selected coach.
- Live coach reloading: `coach` and the cockpit re-read settings before each
  question and keep the last valid coach when an edit is broken.
- Opt-in `--evidence` for coach and cockpit: summaries of your recent attempts
  on the current exercise, with no answers or seeds.
- Saved practice sessions: `gymctl practice`, `resume`, `practice --next`,
  `--summary`, `--end`.
- `gymctl review`: independent versus assisted solves, solve time and next
  steps, with `--history` and `--json`.
- Shared adaptive recommendations for `next`, `practice` and `readiness`,
  with prerequisites, skill decay, weak domains and time budgets.
- Optional SQLite learner history (`gymctl setup --sqlite`,
  `learnerState` in `config.yaml`, `progress import` and `progress export`).
- Authoring: `gymctl create pack`, `gymctl create exercise`,
  `gymctl author preview`.
- Declarative seeded exercise variants in YAML, with reproducible seeds and
  private answer keys.
- `gymctl arcade`: SEAMSWEEP and Field Quiz with saved runs, personal bests,
  accuracy and a trend line. Arcade results never count toward exercise passes
  or readiness.

### Changed

- With no target, `practice` and the dashboard use your current exercise's
  track before falling back to the first catalog track.
- A missing catalog now gives a single clear message pointing to
  `gymctl setup`, replacing a placeholder download prompt.
- CI runs `go vet`, `go test` and a `CGO_ENABLED=0` build.

### Fixed

- A pass recorded in the same second a new practice exercise started no longer
  counts for the new exercise.
- Viewing learner history (home, review, coach evidence) never upgrades an
  older SQLite schema.
