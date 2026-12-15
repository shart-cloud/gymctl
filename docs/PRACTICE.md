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
