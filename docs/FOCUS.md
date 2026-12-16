# Focused practice

Use `gymctl focus` to work on one field without resetting the full exercise.
The bundled shipping audit runs locally. From the repository root after
`go build ./cmd/gymctl`, try

```sh
./gymctl --tasks-dir tasks focus shipping-audit --field weight_kg
```

Open the printed workspace in another terminal. Read `artifacts/dispatch.txt`
and the header in `artifacts/manifest.txt`. Use your preferred tools to find
the shipped weight for the requested depot. Write only the number to
`answer.txt` in that workspace. Back in the first terminal, run

```sh
./gymctl --tasks-dir tasks focus shipping-audit --check
./gymctl --tasks-dir tasks focus shipping-audit --status
```

## How the next repetition is chosen

A failed full exercise check in the CLI or cockpit can suggest a field.
Only submitted, nonblank values count. Checking the same wrong value twice
counts as two failed checks. A missed check alone cannot establish the cause.

With the pack installed, use `gymctl focus shipping-audit` to resume the
open repetition or start the next one. Omit the exercise name for the current
exercise. Due reviews come first, followed by fields with the most missed
checks. Ties follow the order in the exercise. Use `--field` to choose
your own. Home also offers one focus action alongside your practice plan.

- A wrong answer keeps the same data. During ordinary practice you may see a
  question from the author. A blank file costs no attempt.
- Correcting an answer leaves the field queued for fresh data.
- A first-try pass schedules a review 24 hours later. Starting early cannot
  satisfy the review, even if you submit after the deadline.
- Run `gymctl focus --due` to list reviews. The shipping review rearranges
  columns, changes the delimiter and introduces different irrelevant rows.
  Cues stay hidden throughout the review.
- A first-try review pass clears the queue for that field. A miss sends it
  back to practice. Use `gymctl check` in the original exercise to earn credit.

Focus records first-try performance. It cannot tell whether you used outside
help. Repetitions never award points, change mastery or advance a session.
Focus is unavailable during an active exam.

## Local data and coaching

Each learner file has a separate history beside it, for example
`~/.gym/progress.yaml.focus.json`. It contains per-field counts, the last
30 events per exercise and the active repetition's workspace, seed and
content fingerprint. Progress export does not include this file. Each
workspace under `~/.gym/focus/` keeps your artifacts and answer. Use
`--discard` to close an unfinished repetition without deleting its files.
No terminal input is recorded by focus.

Use `--json` with focus commands for structured output. The opt-in
`--evidence` flag on coach and cockpit shares one field identifier, counts
and review status. Focus history supplies no answer values, workspace paths,
seeds or transcripts to the coach.

## Authoring

Focus supports local declarative variants with a prompted input field
using `expect.fromKey`. Generated choices become typed responses. Static
choice lists and file hashes are excluded. Make the prompt self-contained.
Add an optional `focusCue` alongside `prompt` to ask a diagnostic question
after a miss. Artifact and answer-key templates can branch on
`{{ if .review }}` for delayed reviews. Keep the prompt valid in both layouts.
See [shipping-audit](../tasks/data-ops/shipping-audit/task.yaml) and
[quarterly sales](../examples/variants/quarterly-sales-summary/task.yaml).
Run `gymctl author verify .` to validate both paths offline.
