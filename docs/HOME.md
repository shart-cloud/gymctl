# Home dashboard

Bare `gymctl` opens this dashboard, except when the cockpit is your launch
mode (the default in builds with the embedded terminal) and work is in
progress. Then it reopens that work in the cockpit: the unfinished practice
item, the exam in progress, or the exercise you started and have not completed
or stopped. `gymctl home` always shows the dashboard.

`gymctl home` answers one question: what should I do today? It shows your
practice profile, any saved practice session, readiness for your target and
your time budget, then picks **one** next action and explains why.

```text
gymctl home · profile cks · cks

Next: Resume cks-010-seccomp-profiles
  Practice 2/3 is waiting: rusty · weak domain System Hardening (20%).
  Run: gymctl resume

Session:   CKS Exam Mode 2/3 cks-010-seccomp-profiles (open)
Pinned:    /home/you/.gym/cks.db
Readiness: 41% of 70% target · NOT READY · 5 ready, 3 rusty, 2 learning, 6 unseen
Budget:    about 14m left of 30m planned · 1/3 passed

Also:
  gymctl practice --summary    Session summary
  gymctl progress              Progress
  gymctl readiness cks         Readiness for cks
```

## Ways to open it

| Command | Result |
|---|---|
| `gymctl` (interactive terminal) | Keyboard dashboard |
| `gymctl` (pipe, script, `TERM=dumb`, `--json`) | Help text, as before |
| `gymctl home` | Dashboard in a terminal, plain text elsewhere |
| `gymctl home --plain` | Plain text, no color, always |
| `gymctl home --json` | The full snapshot as JSON |
| `gymctl home --profile <name>` | Preview another profile without selecting it |

Interactive means both stdin and stdout are terminals.

## How the next action is chosen

The first rule that matches wins:

1. **No exercise catalog.** Home offers `gymctl setup`, which explains how to add a pack.
2. **Saved practice session.** The session is pinned: its profile, target and
   learner-state file are used, whatever `--profile` or `--progress-file` say
   (a conflicting `--profile` becomes a note).
   - The current exercise passed → **advance** (`gymctl practice --next`).
   - Otherwise → **resume** (`gymctl resume`).
3. **Something unlocked to practice** → **practice** for your budget
   (`gymctl practice <minutes>m <target>`). "Up first" names the exercise
   the practice plan opens first. If the top recommendation does not fit the
   window, a "Top pick" line says so. If an exercise is already in progress
   outside a session, `gymctl check <exercise>` is offered too.
4. **Everything complete or locked** → **review progress** (`gymctl progress`),
   with the reason.

Readiness and recommendations come from the same engine as `gymctl next`,
`gymctl readiness` and `gymctl practice`. The budget is the profile's or
config's `practice.minutes`, 20 by default. The plan uses the same greedy fit as
`gymctl practice`.

## Keys

| Key | Action |
|---|---|
| `↑` `↓` / `k` `j` / `tab` | Move between actions (wraps) |
| `g` / `G` | First / last action |
| `enter` / `space` | Leave home and run the highlighted command |
| `1`–`9` | Leave home and run that action |
| `?` | Key help (any key closes it) |
| `q` / `esc` / `ctrl+c` | Leave without running anything |

Home exits before handing off. The chosen command then runs in the same
terminal exactly as if you had typed it, and the command line is printed first.

## Display

- Below 56 columns the layout stacks labels above values and drops the card
  border and the inline command column. Lines never exceed the window width.
- `NO_COLOR` set to any value removes all color. Selection then uses reverse
  video and emphasis uses bold.

## Guarantees

- **Read-only.** Home and its previews never write learner state, sessions,
  config or profiles, and never start an exercise. Only the command you pick
  writes anything.
- **No prompts.** Unlike other commands, home never offers to download the
  catalog. Missing or broken state becomes a note on the dashboard, not an
  error.

## JSON

`gymctl home --json` prints a single object:

| Field | Meaning |
|---|---|
| `primary` | `{id, label, why, args, command}`; `args` is empty for advice-only actions |
| `actions` | Secondary actions, same shape |
| `profile` | Effective profile, target, minutes and their sources |
| `session` | Saved session cursor and pinned `progressFile`, when present |
| `recommendation` | `gymctl next` decision, without a saved session |
| `readiness` | Overall and per-skill counts for the target |
| `budget` | Minutes, source, and what fits |
| `catalogReady`, `notes` | Whether exercises loaded, and any problems |

Stable action IDs: `resume`, `advance`, `practice`, `check`, `summary`,
`progress`, `readiness`, `setup`.

## Known limits

- Profiles that only change the coach do not affect home.
- Home and Review open SQLite learner state in read-only mode without applying
  pending migrations. Select Review to debrief a current or previous session.
