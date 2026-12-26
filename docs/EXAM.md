# Exam mode and readiness

`gymctl exam` rehearses a timed certification exam from an installed pack.
This page covers how a mock exam is assembled and graded, and the rules
behind exam-readiness and objective mastery.

## Run a mock exam

```bash
gymctl exam gx-ia --seed 42                    # print the question set and pace targets
gymctl exam start gx-ia --mode practice        # start the clock
gymctl exam status                             # clock, questions, time against pace
gymctl exam next | prev | goto <n> | flag [n]  # move between questions
gymctl exam submit                             # grade, write the scorecard, end the exam
gymctl exam abort                              # end without grading
```

`--cockpit` opens the first question in the cockpit.

## Strict mode

`--mode strict` (the default) measures what you can do alone. Until the exam
ends with `gymctl exam submit` or `gymctl exam abort`:

- **Nothing is graded or shown as right or wrong.** `gymctl answer`,
  `gymctl grade` and the cockpit's answer form save your answers.
  `gymctl check`, `gymctl grade` and the MCP tools `gym_answer_submit` and
  `gym_check` reply only `Saved; graded when the exam is submitted`, with no
  per-field result, and record nothing. The cockpit's check shows
  `SAVED · NOT GRADED YET` in the Checks tab and
  `Saved · graded when the exam is submitted` in the status line, with no
  pass or fail colour, badge or sound.
- **Teaching is locked.** Hints (`gymctl hint`, `gym_hint`), the coach,
  quizzes, lessons, guided practice (`gymctl learn`, `gymctl focus`), demos,
  the arcade, `gymctl watch`, `gymctl start` and `gymctl practice` refuse
  with one message that names the exam and how to end it. In the cockpit the
  Hints and Coach tabs, **F8** and the demo commands show that message under
  `LOCKED` instead of an error. `gymctl coach` does the same when an exam
  starts while it is open.
- **Only exam questions open.** `gymctl cockpit <name>` opens a question of
  the active exam as that question, marks it opened and shows its number.
  Any other exercise is refused until the exam ends.
- **Agents are locked out.** Over MCP only `gym_context`, `gym_exercises`,
  `gym_objectives`, `gym_readiness`, `gym_answer_submit` and `gym_check`
  answer. Every other tool refuses, including the question tools, the
  terminal tools and any tool added later: the server refuses whatever is
  not on that list.

`--mode practice` leaves checks, hints and coaching available. A pass that
follows a failed check in a practice-mode exam is submitted as corrected, not
as a first try.

## How the question set is built

An exam definition (`exams/<id>/exam.yaml`) sets `durationMinutes`,
`targetChallenges`, `passingScorePercent` and weighted `domains`. GX-IA is
25 challenges in 240 minutes with a 71% pass mark.

- **Count.** The exam has `targetChallenges` questions, or `--count` if you
  pass it. A task's `estimatedTime` doesn't limit how many are picked: the
  real exam fixes both the count and the clock, so the mock does too.
- **Domains.** With `--domain-balanced` (the default), each domain gets a
  share of the questions in proportion to its weight. GX-IA's seven domains
  get three or four each. If a domain has too few tasks, the other domains
  take up its share.
- **Native track first.** Within a domain, tasks from the exam's own track
  are used before tasks that another track contributes through
  `objectiveAliases` (for GX-IA, the `sec503` drills). Crosswalked tasks fill
  what the native track can't.
- **Seed.** `--seed` fixes the questions, their order and each question's
  generated artifacts. The same seed gives the same exam.
- **Shortfall.** If the pack has fewer eligible tasks than the target, the
  exam runs with what there is and says so, for example
  `Only 14 of the 25 target challenges are available for gx-ia`.
- **No target.** An exam that sets no `targetChallenges` is fitted to the
  duration by `estimatedTime`, as in earlier versions.

## Pace targets

Each question has a pace target: its share of the exam clock, in proportion
to its `estimatedTime`. The targets always add up to the duration. Twenty-five
tasks estimated at 20 minutes each get 9m36s apiece in 240 minutes; a
40-minute task among them gets twice the share of a 20-minute one.

The pace target appears in `gymctl exam`, `exam status`, the cockpit pace bar
and the scorecard. A question passed within its target counts as on pace.

## What earns credit

Every question starts clean when you first open it. Anything left in its
workspace from earlier practice moves to `previous-attempt-<session>/` inside
that workspace. Nothing is deleted or overwritten: an older `previous-attempt/`
stays where it is, and later practice never replaces an exam's archive.
A question you never open is never graded, and its workspace is not touched.
The exam prints where a question's earlier files went when you open it, and
`gymctl exam submit` and `gymctl exam abort` list those directories again.

At submission:

| Question | Scorecard | Recorded as an attempt |
|---|---|---|
| Opened, all checks pass | PASS | Yes, a pass |
| Opened, answers or work files present, checks fail | FAIL | Yes, a failure |
| Opened, nothing answered | FAIL, zero | No |
| Never opened | NOT OPENED, zero | No |

A question you never opened scores zero whatever is in its workspace. The
score is passed questions over all questions, against the exam's pass mark.
The scorecard is saved as `~/.gym/exams/<session>/report.md`.

## Nothing to grade yet

`gymctl check`, `gymctl watch`, the cockpit and the coach all report
**nothing to grade yet** when a check fails and you haven't produced
anything: no typed answer, no selected multiple-choice option and no file of
your own in the workspace. Staged artifacts, `QUESTION.md`,
`previous-attempt/`, dotfiles and empty files don't count as your work.

That check isn't recorded as a failed attempt, so it doesn't reach telemetry,
weak topics, focus history or readiness. `gymctl check` still exits non-zero.
Once there is an answer or a work file, a failing check is a real failed
attempt and is recorded.

Work inside a cluster or container can't be seen from outside, so Kubernetes
and Docker exercises always count as attempted, unless typed answers are
their only grading and none was given.

## Answer values

- **Integers** accept decimal or `0x` hex: `53972`, `0xd2d4` and `0XD2D4`
  are the same answer. A leading zero stays decimal.
- **Multiple choice** accepts the choice's letter, its value or its text,
  ignoring case.
- **UTC timestamps** (`utc_timestamp` fields) accept `2025-11-02T02:30:14Z`,
  `2025-11-02T02:30:14+0000`, `2025-11-02 02:30:14`, fractional seconds and
  epoch seconds as the same answer.
- **Host names** (`hostname` fields) ignore letter case and one trailing dot.
- An empty value clears a saved answer: `ANSWER_<KEY>=` with `gymctl grade`,
  or `gymctl answer --set key=`. An unset variable keeps it.
- `gymctl grade`, the answer form and `gymctl answer --set` save every valid
  answer even when another is rejected. The rejected one is named with
  everything it accepts, for example
  `scan_type: "maybe" is not one of the choices; accepted values: A (syn / SYN scan), B (connect / TCP connect scan)`.

## Exercise readiness

Each exercise is `unseen`, `learning`, `rusty` or `exam-ready`.

An exercise is **exam-ready** only when all of these hold:

1. You have passed it at least **twice without hints or coaching, on the
   first check**, each time from its own fresh attempt. A pass that follows
   a failed `gymctl check` or `gymctl grade` in the same attempt is recorded
   as **corrected**: it completes the exercise and scores its points (only
   hints cost points), but it is not a first-try pass and does not count
   here. A check with nothing to grade, or one whose grader could not run,
   is not a failed check.
2. Your median unassisted solve time is within 115% of the exercise's
   estimated time.
3. Its review isn't overdue.

One solve, however quick, leaves the exercise at `learning`. A single pass
can be luck or a remembered answer, most of all on a static exercise; the
repeat is the evidence.

After the first unassisted, on-pace pass the exercise **waits for its
repeat**:

- It counts 65 points toward its domain's readiness. `exam-ready` counts 100,
  `rusty` 55, other `learning` 30 and `unseen` 0.
- `gymctl next` and practice plans move on to other work instead of asking
  for an immediate redo. Its reason reads
  `solved once · repeat due <date> to confirm exam-ready`.
- When the review date arrives (five days after a first on-pace pass) it
  turns `rusty` and returns to the top of the recommendations. Passing it
  then makes it exam-ready.
- You can repeat it sooner with `gymctl start <name>`, which begins a fresh
  attempt. That second unassisted pass also counts.

An exam-ready exercise turns `rusty` when its review falls overdue, and
`learning` again after a failed attempt.

## Objective mastery

`gymctl objectives <exam>` shows each published objective as mastered,
practiced or not started.

- An objective is **mastered** when enough of its tasks are exam-ready: all
  of them for one or two tasks, and at least two-thirds beyond that (2 of 3,
  3 of 4, 4 of 5, 4 of 6). Each objective shows the count, for example
  `Exam-ready: 1/3 (mastered at 2)`.
- It is **practiced** once any of its tasks has been started or attempted.
- Mastery lapses when its tasks go rusty.

### Crosswalk drills

When an exam maps another track onto its domains with `objectiveAliases`,
those drills appear under the domain, marked with their source track:

```text
IDS Application and Analysis
  Crosswalk drills for this domain (other tracks, not counted toward objectives):
    [sec503] sec503-et-open-001 (not-started), [sec503] sec503-rule-test-001 (not-started)
- 3.1 Run Suricata against a capture and triage the alerts
  Tasks: none of its own yet; practise with the domain's crosswalk drills above
```

A crosswalk maps to a domain, not to one objective, so these drills never
change an objective's status. They do count toward the domain in
`gymctl readiness` and can be selected for the mock exam.
