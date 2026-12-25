# Session review

`gymctl review` prints a read-only debrief of your active practice session, or
the most recent archived session when none is open. It separates independent
(cold) solves from assisted solves, summarizes recorded solve time, and suggests
next steps grounded in the session's evidence.

## When a check counts

The CLI, cockpit, MCP, and exam simulator grade the same answer fields,
practical checks, and multiple-choice questions. A missing required
`lab.md` or an exercise with no checks stops grading.

MCP and coach previews leave progress unchanged. During an active exam,
checking a question gives feedback and keeps its workspace open. Submit
the exam to record one attempt per visited or passed question. If grading
fails to run, the exam stays active so you can fix the problem and retry.

## After each exercise

A newly saved pass shows a debrief in `gymctl check`, `grade`, `watch`, and
the cockpit Checks tab outside exams. Use ↑/↓ to scroll the Checks tab.
A failed check or a repeat check of an already completed exercise produces
no new debrief. Start another attempt to record a new solve.

The debrief shows your score after hint costs, assistance used, and next
review in local time. When timing is available, your previous best comes
from timed passes of this exercise with the same solve mode. Exam attempts
are excluded. The topics come from the exercise's learning outcomes or tags.

For a verified practice item, the debrief compares domain readiness just
before and after the pass using the same catalog and clock. If the domain
cannot be evaluated, you see the exercise's readiness instead. Run
`gymctl practice --next` to continue or finish the session.

`gymctl check --json` includes a `debrief` object on a new pass. Its
`nextReviewAt` is an RFC 3339 timestamp. Unavailable timings and domain
percentages are omitted.

## Commands

| Command | What it does |
|---|---|
| `gymctl review` | Debrief the active practice session, or the latest archived session if none is active. |
| `gymctl review <session-id>` | Debrief a specific active or archived session by ID. |
| `gymctl review --history` | List recent practice sessions (active session first, then archived sessions newest-first). |
| `gymctl review --history --limit N` | Limit the history table to `N` sessions (default `10`). |
| `gymctl review --json` (or `-o json`) | Machine-readable JSON output for a debrief or `--history`. |

`--history` cannot be combined with `<session-id>`, and `--limit` requires
`--history`.

## Evidence rules

`gymctl review` derives every outcome from the session's **pinned learner-state
file** (`progressFile`, either YAML or SQLite `.db`) rather than whatever
`--progress-file` default is active now. In `--history`, each session is
evaluated against its own pinned file.

For each planned exercise, only non-exam attempts (`examSessionId == ""`)
recorded within that exercise's session window count:

- **Lower bound:** the exercise's `launchedAt` timestamp. Unlaunched items and
  passes from before the session do not count.
- **Upper bound:** the exercise's `advancedAt` timestamp, or the session's
  `endedAt` timestamp when the session ended early. Unrelated future attempts
  recorded afterward do not count.
- **Exam isolation:** strict and practice exam attempts are excluded and do not
  fall back to `exercises.<name>.status` when an attempt log exists.

### Independent vs assisted solves

- **Independent:** passed with `coldSolve: true`, `hintsUsed: 0`, and
  `coachTierUsed: 0` (or, for legacy v1 YAML files without an attempt log,
  `status: completed` with `hintsUsed: 0`).
- **Corrected:** passed with `hintsUsed: 0` and `coachTierUsed: 0` but
  `coldSolve: false`, which means at least one check failed earlier in the
  same attempt. It is the full-exercise counterpart of a corrected focused
  repetition: not independent, and queued for a first-try repeat. The
  history table counts it in the `AST` column.
- **Assisted:** passed with hints or coach assistance.

### Recorded duration and failure data

- **Recorded solve time** sums positive `durationSeconds` from verified passing
  attempts in the session (or parses legacy v1 `timeSpent` when no attempt log
  exists). If duration was not recorded, `review` reports `not recorded` / `—`
  instead of fabricating `0s`.
- **Session span** (`endedAt - startedAt`) is shown only for closed sessions
  with both timestamps recorded.
- **Failures** are reported only when non-exam failed attempts (`passed: false`)
  exist in the pinned attempt log inside an exercise's session window. Standard
  `gymctl check` runs currently record attempts on pass only, so `review` omits
  failure lines rather than fabricating failure counts.

## Next steps

Next steps are ordered from session evidence:

1. **Active session:** `gymctl practice --next` when the current exercise is
   verified, or `gymctl resume` when it is still open.
2. **Closed session:** unfinished exercises with recorded failures, assisted
   solves to redo cold without hints or coaching, opened-but-unfinished
   exercises, and independent solves that exceeded their estimated time.
3. **Optional catalog enrichment:** when an exercise catalog is available,
   `review` evaluates the pinned learner state with the shared `internal/learning`
   ranking engine to append the top unlocked adaptive drill.

## Missing state, no catalog, and read-only guarantee

`gymctl review` is strictly read-only: it never creates `~/.gym`, session files,
YAML progress files, SQLite databases, or telemetry events.

- **No sessions yet:** prints a short empty-state message (`{"found":false,...}`
  in JSON) and exits `0`.
- **Missing pinned learner-state file:** reports that the file does not exist
  yet without creating it, and shows zero verified passes.
- **No catalog installed:** skips catalog-backed recommendations without
  failing or prompting to download exercises.
- **Corrupt session or learner state:** returns an error on single-session
  review rather than masking corruption; `--history` marks unreadable rows so
  other sessions remain visible.
