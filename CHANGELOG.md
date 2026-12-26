# Changelog

## Unreleased

### Added

- Packs can describe their skills in `skills.yaml`: id, title, description,
  tool, prerequisites, coach notes, references and a worked example.
  `gymctl author verify <pack>` checks ids, prerequisites, cycles, demo
  captures and every skill id used by a task or question.
- `gymctl learn <skill-id>` starts a focused repetition on fresh data for
  any skill an installed pack teaches, with `--check`, `--probe`, `--demo`
  and `--plan`. The MCP tools `gym_learning_plan`, `gym_activity_create`,
  `gym_activity_check`, `gym_activity_probe` and `gym_workspace_reset` do
  the same for agents and return the workspace, question and capture path.
  An agent may name the exercise or field.
- `gymctl lesson --plan [--track <track>]`, `gymctl skills`,
  `gym_learning_plan` with a track and `gym_lesson` with a track list the
  skills to teach next, ordered by catalog prerequisites, per-skill
  evidence, due reviews and weak telemetry topics.
- `gym_demo_run`, the cockpit's **F8** key and its palette run a skill's
  pack-authored demo against the demo capture (`$DEMO_CAPTURE`). Only
  commands from an installed pack's catalog can run; an agent sends a skill
  id, never a command.
- Focused practice, lessons and skill reports work for exercises that create
  their data with a command generator, such as packet captures. Label answer
  fields with `skill`; `buildsOn` may name a skill taught by another exercise
  in the pack. `gymctl learn` sends packet goals to matching pack skills.
- In the Ghostty build, `gymctl coach` opens the assignment above a live
  shell. Type `/tutor` at the prompt to chat and `/answers` to fill in, save
  and grade answers. Both also work in the cockpit.
- With no active exercise, `gymctl coach` offers a searchable picker.
- The coach knows the exercise's skills. For a pack exercise it gets the
  skills its answer fields practise, their `coachNotes` from the pack's
  `skills.yaml` (bounded, with a truncation marker), the prerequisite skills
  you have no first-try pass in, and read-only learner evidence tools. This
  applies to `gymctl coach` and the cockpit Coach tab.
- Packet exercises give the coach tcpdump and tshark tutoring guidance and
  the tool versions installed on your machine.
- The coach is given the bytes of the pinned hex preview, which now also
  appears for exercises practising `hex-decode`, `header-ip`, `header-tcp`,
  `header-ipv6` or `bpf-byte-offsets`.
- Scroll the embedded shell with the mouse wheel, **PgUp/PgDn**,
  **Shift+Home** and **Shift+End**.
- `gymctl mcp` sends connecting agents a teaching loop as MCP instructions,
  including which tools need `--teach`, `--learner` or a cockpit started with
  `--agent-hooks`. `gymctl mcp setup` prints commands with both flags.
- New MCP tools: `gym_exercises` lists and searches exercises,
  `gym_exercise_start` prepares a workspace as `gymctl start` does,
  `gym_answer_submit` saves answers without grading, and
  `gym_question_answer` grades MCQ and short-answer questions.
- `gym_question_next` and `gymctl quiz` filter by objective (`7.2` or domain
  `7`), skill and difficulty. Questions accept an optional `skill`.
- MCQ choices are shuffled on every draw and relabeled A-D. Pass a seed to
  reproduce the order.
- `gymctl quiz --json` reads one answer per line and prints a JSON report.

- Answer field types `utc_timestamp` and `hostname`. A UTC timestamp accepts
  every usual spelling of one instant (`...T02:30:14Z`, `+0000` as
  `zeek-cut -u` prints it, a space for the `T`, fractional seconds, epoch
  seconds, or a time of day when the expected value is one) and compares to
  the precision of the expected value. A host name ignores letter case and
  one trailing dot. `text` fields compare exactly as before.
- `gymctl grade --verbose`, with the same output as `gymctl check --verbose`.

### Changed

- A pass that follows a failed check in the same attempt is recorded as
  **corrected**, not as an independent first-try pass. It still completes
  the exercise with full points, but it is not a cold solve, so it does not
  count towards exam-ready or skill mastery. The debrief and `gymctl review`
  name it.
- An answer whose grader command could not run (a timeout, or an exit status
  other than 0 or 1) is reported as `could not grade`, with the grader's last
  stderr line, and is never a failed check in telemetry, readiness, weak
  topics or an exam's attempt log.
- A failed check always prints its reason and never the command behind it;
  a reason shared by several checks is printed once and the others are
  marked as blocked by the first.
- `gymctl check` names the answer file it graded and warns when an
  `ANSWER_*` variable holds a different value, which only `gymctl grade`
  reads.
- An `ANSWER_<KEY>` variable that is set but empty, and
  `gymctl answer --set key=`, clear the saved answer and say so. An empty
  variable used to keep the old answer silently.
- Wrong-format answers say what is wrong with the format (not an integer,
  not a UTC time, quoted, wrong letter case) without giving the expected
  value. The integer message no longer cites example values.
- `gymctl start`, `reset` and `practice` always print the command to enter
  the workspace, also when the shell integration is active.
- `gymctl learn <skill>` prints the command to practise the first unmet
  prerequisite before the repetition.
- `gymctl clean` also removes focused-practice workspaces and closes
  unfinished repetitions.
- `gym_check` grades and records as `gymctl check` does: a pass completes
  the exercise, a failure is recorded in telemetry and focus history, and a
  check with nothing to grade returns `nothingToGrade` and records nothing.
  The result adds `recorded`, `nothingToGrade`, `score` and `note`.
- `gym_learning_plan` and `gym_activity_create` accept any taught skill, plus
  `track`, `exercise` and `field`. Theme, layout and rows are optional for
  the built-in CSV skills.
- The standalone `gymctl coach` now shares its embedded shell with the coach
  by default, as the cockpit does: each question includes a snapshot of the
  recent screen and `gym_terminal_snapshot` can read it. The footer shows
  whether the shell is shared. `gymctl coach --private-shell` keeps the
  shell's output local, which was the previous behaviour.
- Terminal snapshots sent to the coach are labelled as untrusted screen
  text, limited to the most recent 8,000 bytes and cannot close the fence
  they are quoted in.
- `gym_question_next` returns an object with `questions`, and no longer
  includes the answer, accepted alternatives, explanation or bank path of
  MCQ and short-answer questions. Send the reply to `gym_question_answer`.
- Short answers ignore case and spacing, so `ip.flags.rb==1` matches
  `ip.flags.rb == 1`. An MCQ also accepts the text of a choice.
- A mock exam now has the exam's `targetChallenges` questions inside its real
  duration: `gymctl exam gx-ia` gives 25 questions in 240 minutes. Each
  question has a pace target, its share of the clock by estimated time.
  Domains are filled by weight, from the exam's own track first. `--count`
  sets a different number. See [exam mode](docs/EXAM.md).
- An exercise is exam-ready after two unassisted on-pace passes, not one.
  After the first it waits for a scheduled repeat. An objective is mastered
  when at least two-thirds of its tasks are exam-ready.
- `gymctl objectives` lists crosswalked drills from other tracks under each
  exam domain.

### Fixed

- In a strict exam the cockpit check shows `SAVED · NOT GRADED YET` and the
  status line `Saved · graded when the exam is submitted`, with no pass or
  fail styling. It used to show `Check error: Saved; ...` and leave the
  status on `Running checks...`. Hints, the Coach tab, **F8** and the demo
  commands show `LOCKED` with how to end the exam, and **F8** no longer does
  nothing silently. `gymctl coach` reports the same refusals plainly and
  no longer grades when an exam starts while it is open.
- `gymctl focus` refuses during a strict exam with the same message as the
  other teaching commands.
- A worked example the learner opens in the cockpit (**F8**, the palette or
  `:demo`) is recorded as assistance, as `gymctl learn --demo` and
  `gym_demo_run` are. A demo an agent queued is not counted twice.
- `gymctl cockpit <name>` opens a question of the active exam as that
  question, so it is marked opened and is not scored `NOT OPENED`. During a
  strict exam it refuses exercises outside the exam.
- The cockpit begins an attempt on a fresh workspace, so a repeat pass with
  `--seed` on a finished exercise is recorded. Reopening an
  exercise that has no generated artifacts no longer moves your files to
  `previous-attempt/` each time.
- A cockpit check with nothing to grade says `NOTHING TO GRADE YET` and no
  longer plays the failed-check feedback. A check that could not run no
  longer leaves the status on `Running checks...`.
- Briefs, hints and the coach deck keep `<placeholder>` text and indented
  example lines, which Markdown rendering used to drop or fold into the
  paragraph above.
- The embedded shell receives **Ctrl+E**, **Ctrl+P/N**, **Ctrl+X**,
  **Ctrl+O**, **Ctrl+Y**, **Ctrl+F**, **Alt+B**, **Alt+.**, **Shift+Tab**,
  **Insert**, the unbound function keys and modified arrow keys, which it
  used to drop.
- The cockpit's Exam tab renders the submitted scorecard instead of its
  Markdown source.
- A strict exam no longer leaks results. `gymctl check`, `gymctl grade`, the
  cockpit check, `gym_answer_submit` and `gym_check` reply only that the work
  is saved and graded at submission; hints, quizzes, lessons, guided
  practice, `watch`, `start` and `practice` refuse with one message. Over
  MCP every tool outside a six-tool allow-list refuses, including tools
  added later. See `docs/EXAM.md`.
- `gym_record_coaching` refuses an `mcq` or `short_answer` question whether
  or not the session drew it; only rubric-judged questions can be recorded
  by an agent.
- Opening an exam question no longer deletes an older `previous-attempt/`.
  Earlier files move to `previous-attempt-<session>/`, unopened questions'
  workspaces are left alone, and `exam submit` and `exam abort` list where
  earlier work went.
- A worked example started with `gym_demo_run` counts as assistance, and
  `gym_learning_plan` and `gym_activity_create` report a demo's step count
  instead of its commands.
- A missed `gym_activity_check` is recorded in telemetry as a failed check.
- MCP tool calls that touch learner state run one at a time.
- `gymctl watch` shows a check blocked by an earlier one as blocked, and an
  answer whose grader could not run as "could not grade".
- The coach deck and the cockpit no longer share one terminal socket. Each
  listens on its own and removes only its own on exit, so a coach deck
  started before a cockpit and closed after it no longer cuts the cockpit's
  terminal off from `gym_terminal_snapshot`, `gym_terminal_suggest` and the
  other terminal tools. Sockets left by a crashed process are cleaned up.
  The coach's instructions and the deck's footer describe the sharing that
  is really in effect.
- Grader commands, script checks, generators, setup scripts and demos run in
  their own process group. A timeout, a cancelled check or Ctrl+C ends
  everything they started, and a grader that leaves a background process
  behind no longer hangs or outlives the check.
- `gymctl focus --discard` after a wrong answer is recorded as a miss, and a
  new repetition on the same data continues from the discarded one instead
  of counting as a first try.
- Progress, focus history and tutor state are updated under a lock file
  beside each file and written atomically, so the CLI, the cockpit and the
  MCP server no longer overwrite each other's updates.
- Saving the answer form in the cockpit or the coach deck writes only the
  fields edited in the form, onto the answers on disk at that moment.
  Answers saved meanwhile from the shell or by the tutor are kept.
- `gymctl exam submit` is safe to run while other gymctl processes are
  working. It claims the session, grades without holding any state file
  locked, then records the results onto the progress and session files as
  they are at that moment. A second `exam submit`, an `exam abort`, opening
  a question, and a check or a saved answer for one of the exam's questions
  are refused while it runs, with a message naming the submitting process.
  Two submissions at once used to grade and record the exam twice, and
  progress saved by another process during grading was lost.
- A submission that is killed part-way can be run again: nothing is recorded
  until grading has finished, results already saved to progress are reused
  instead of recorded twice, and a session is never marked submitted before
  its results are saved.
- A copy of an exam session held by the cockpit can no longer bring back an
  exam that another process submitted or aborted. `exam status`, `exam flag`
  and question navigation change the session as it is on disk.
- Every writer of an exercise's answers file (`gymctl answer`, `gymctl
  grade`, the cockpit and coach-deck forms, `/answers key=value` and
  `gym_answer_submit`) saves only the fields it changed, under a lock, and
  replaces the file atomically. Writers at the same moment no longer drop
  each other's fields and an interrupted save cannot truncate the file. A
  workspace is not archived for a new attempt or an exam while an answer is
  being saved.
- Telemetry events and the failed-check count of an attempt are recorded
  under a lock, so events from the CLI, the cockpit and the MCP server
  recorded at the same moment are all kept. The current-exercise pointer,
  attempt state, environment state and focus manifests are written
  atomically.
- A lock that stays held past its timeout names what it guards and its lock
  file, and says that another gymctl process is using it. A lock file left
  behind by a killed process does not block the next command.
- The cockpit's check panel names a reason shared by dependent checks once
  ("blocked by the same problem as ...") and shows an answer whose grader
  could not run as a harness problem, like `gymctl check` does.
- Screen text and labels are never cut in the middle of a multi-byte
  character.
- The terminal bridge socket no longer fails under a long gym directory
  path; it moves to a short private per-user directory.
- Quiz results recorded by an agent now reach readiness and weak-topic
  reports, with the question's real type instead of always `viva`.
- `gym_question_next` explains an empty draw with a reason and the tracks,
  objectives and types that do have questions, instead of returning `null`.
- `gymctl quiz` no longer records a failure for a question left unanswered
  when input ends, and counts only answered questions in its summary.
- `gym_ui` reports `rendered: false` when no coach deck or cockpit is attached.
- Starting an exam moves earlier answers in every selected question's
  workspace to `previous-attempt/`. A question never opened during the exam
  scores zero.
- A check with no answers or work files reports "nothing to grade yet" and is
  not recorded as a failed attempt.
- Integer answers accept `0x` hex values.
- `gymctl grade` and `gymctl answer --set` save the valid answers when one is
  rejected, and the error lists every accepted value.
- `gymctl start` prints the brief once when its output is piped.
- The answer form no longer replaces answers written from the shell with
  older values. It re-reads the file when it opens and saves only real edits.
- `/tutor` and `/answers` typed inside `vim`, `less` and other full-screen
  programs reach that program.
- Pasted text arrives as one paste, bracketed when the shell asks for it.
- On Linux, capture exercises work where AppArmor stops `tcpdump` from reading
  hidden home directories. Workspaces move to `~/gymctl-workspaces`.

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
