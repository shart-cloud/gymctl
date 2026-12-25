# Practice sessions

`gymctl practice` (alias `drill`) plans exercises for the time you have and
starts the first one. The plan is saved as a **practice session**, so you can
stop and come back without losing your place.

## Commands

| Command | What it does |
|---|---|
| `gymctl practice [duration] [exam-or-track]` | Plan and start a new session. Refused while another session is unfinished. |
| `gymctl practice --plan ...` | Print the plan only. Writes nothing. |
| `gymctl resume` | Reopen the current exercise with the session's settings. |
| `gymctl practice --next` | Move to the next exercise. Requires a verified pass of the current one. |
| `gymctl practice --summary` | Summarize the current session, or the most recent one if none is open. Supports `-o json`. |
| `gymctl practice --end` | End an unfinished session early, archive it and summarize it. |

`--next`, `--summary`, `--end` and `--plan` cannot be combined, and the first
three take no duration or target.

If no unlocked exercise fits, `--plan` prints the shortest available duration
and a command to try. Starting practice with too little time returns an error
without saving a session or launching an exercise. An explicit duration only
changes that session.

## Placement and skill mastery

```sh
gymctl placement 45m docker-fundamentals --plan
gymctl placement 45m docker-fundamentals
gymctl check
gymctl practice --next
# If you get stuck on a later exercise
gymctl practice --skip
gymctl practice --summary
gymctl skills docker-fundamentals
gymctl practice 30m docker-fundamentals --skill dockerfile --plan
```

Placement uses your practice profile, time budget, and optional `--cockpit`
setting. It samples up to five unlocked, ready exercises. Selection favors
new domains, then new skills, then unseen exercises, with shorter exercises
preferred on ties. The time budget limits the plan, without a countdown.
Use `--plan --json` to inspect it without opening a session.

Try each exercise independently first. A pass is a real practice attempt.
Use `gymctl resume` to return. Only placement allows `practice --skip`,
which moves on without credit or an attempt. It leaves the workspace
available for later practice. Finish or end any existing practice session
or exam before starting placement.

The summary shows independent solves on pace, slower or untimed solves,
assisted passes and skips. The first exercise skipped or passed without
independent on-pace evidence supplies the suggested focus. Run
`gymctl practice --summary --json` for the saved session's results.

### Reading your evidence

`gymctl skills [exam-or-track]` and the dashboard's `s` panel use the current
catalog and attempt history. With no arguments, the command follows the
active session, then the configured target, then all tracks. Use `--json`
for per-skill counts and the next unlocked exercise. Each skill uses its
[author-defined labels](AUTHORING.md#group-exercises-by-skill).

| Level | Evidence |
|---|---|
| `unassessed` | No recorded attempts |
| `learning` | Attempts exist, with no current demonstration |
| `demonstrated` | One current exercise |
| `mastered` | At least two distinct current exercises |
| `review` | Fewer than two current exercises and some evidence is overdue |

An exercise counts as current when its latest recorded attempt passed
without hints or coaching, took a known positive time within the estimate,
and still meets the readiness rules for pace and retention. One such pass
is enough here, because a skill needs two distinct exercises; the exercise
itself is [exam-ready](EXAM.md#exercise-readiness) only after a repeat. Attempts from
submitted exams also count. Repeating an exercise can refresh evidence but
never increases the number of distinct exercises. The mastery report
doesn't unlock prerequisites or change your exam score.

### Adaptive difficulty

Some generated exercises, including Quarterly Sales Aggregation, adjust
the help available when you start a fresh attempt. Gymctl uses the least
advanced skill on the exercise, based on the full loaded catalog.

| Skill evidence | Generated questions | Available hints |
|---|---|---|
| Any skill is unassessed, learning or due for review | Multiple choice | All |
| All skills are at least demonstrated, with one or more still at that level | Type the value | All except the last |
| All skills are mastered | Type the value | None |

Resuming preserves the original help level, even after a check changes
your skill evidence. A fresh attempt with the same seed can give you the
same data with less help. If your evidence becomes overdue, a new attempt
can restore the choices and hints. Exam questions use the authored settings.

## A typical run

```sh
gymctl practice 25m gx-ia --cockpit   # plan, save session, open exercise 1
gymctl check                          # verify your work
gymctl practice --next                # advance; opens exercise 2
# ...close the terminal, come back tomorrow...
gymctl resume                         # reopens exercise 2 in the cockpit
gymctl practice --summary
```

When `--next` passes the last exercise, the session is marked `completed`,
archived and summarized.

## What a session keeps

The session pins the settings it started with, so `resume` and `--next` use
them even if your defaults change:

- **Profile.** If you pass a different `--profile` to `--next` or `--end`, the
  command fails.
- **Learner-state file.** The absolute `--progress-file` path (YAML or SQLite)
  is restored automatically. If you pass a different one, the command fails.
- **Launch mode.** The session remembers cockpit or standard launch.
  `--cockpit` / `--cockpit=false` on `resume` or `--next` overrides it for that
  launch only.

## Verified completion

The session stores only the plan and a cursor. It does not record scores or
pass/fail itself. An exercise counts as verified when your learner-state file
has a passing, non-exam attempt for it, completed at or after the session first
opened that exercise. These attempts come from `gymctl check` or a passing
cockpit check. Older files without an attempt log fall back to the exercise's
`completed` status and `completedAt` time.

Because of this rule:

- A pass from before the session does not count.
- A pass made during a strict or practice exam does not count.
- The summary reads results from the learner-state file, so they always match
  `gymctl progress` and `gymctl readiness`.

`resume` refuses to reopen an exercise that is already verified and points you
to `--next`.

## Files

| Path | Contents |
|---|---|
| `~/.gym/practice/session.yaml` | The unfinished session (at most one). |
| `~/.gym/practice/history/<id>.yaml` | Completed and ended sessions. |

Writes go to a temporary file first and are then renamed into place, so an
interrupted write never leaves a half-written session. Each file has a
`version` field. A file with a missing or newer version is rejected rather
than overwritten. If `session.yaml` cannot be read, `gymctl practice` refuses
to start a new session until you fix or remove the file.

Practice sessions are separate from exam sessions (`gymctl exam`) and never
change them.
