# gymctl

**Jerry’s Gym** brings hands-on exercises to your terminal. Fix a Kubernetes
Service with no endpoints, debug a Docker build, or work through a local data set.
`gymctl` prepares each exercise, checks your work, and uses your results to
plan what to practice next.

![The cockpit shows an SSH log exercise beside a terminal. The learner previews hint costs, asks the coach for guidance and passes both checks.](docs/media/cockpit.webp)

The recording uses a scripted coach reply. Press **F2** to search commands,
`Ctrl+G` to preview hint costs,
`Ctrl+T` to ask your coach, and `Ctrl+K` to check your work.

[Install gymctl](#installation) · [Try the cockpit](docs/COCKPIT.md) ·
[Play SEAMSWEEP](#seamsweep-gymctl-hex) · [Build a pack](docs/AUTHORING.md)

---

## Installation

### Option 1: Download binary (recommended)

```bash
# Linux (amd64)
curl -L https://github.com/shart-cloud/gymctl/releases/latest/download/gymctl-linux-amd64 -o gymctl
chmod +x gymctl
sudo mv gymctl /usr/local/bin/

# macOS (Apple Silicon)
curl -L https://github.com/shart-cloud/gymctl/releases/latest/download/gymctl-darwin-arm64 -o gymctl
chmod +x gymctl
sudo mv gymctl /usr/local/bin/
```

Binaries available for: `linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`, `windows-amd64`.

### Option 2: Run in Docker

```bash
docker run -it --rm \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v gymctl-data:/home/gymuser/.gym \
  ghcr.io/shart-cloud/gymctl:latest
```

### Option 3: Build from source

```bash
git clone https://github.com/shart-cloud/gymctl.git
cd gymctl
go build -o gymctl ./cmd/gymctl
```

Requires Go 1.27+. The standard build runs shell exercises and the arcade.
For the split-pane terminal shown above, follow the [cockpit build instructions](docs/COCKPIT.md#build-and-launch).

---

## Prerequisites

- **Local exercises and arcade:** No container runtime required. Run `gymctl hex` to play without installing a pack.
- **Docker track:** Docker Engine running locally
- **Kubernetes track:** Docker + [kind](https://kind.sigs.k8s.io/) (gymctl creates the cluster automatically)
- `kubectl` in your PATH for Kubernetes exercises

---

## Quick Start

### Try an exercise offline

From a writable directory, create a small training pack and open its first
exercise. The sample log contains both successful and failed sign-ins.

```bash
gymctl create pack log-basics
gymctl --tasks-dir ./log-basics start log-basics-first-steps
cat ~/.gym/workdir/log-basics-first-steps/artifacts/auth.log
gymctl --tasks-dir ./log-basics grade --form
```

Count the failed attempts and find the account that appears most often among
them. Enter both answers in the form. Run `gymctl --tasks-dir ./log-basics q` to
reread the question, or [solve it in the cockpit](docs/COCKPIT.md#follow-the-recording).

### Learn a terminal skill with Jerry

```sh
gymctl learn "calculate weighted totals from CSV files" --live
```

Press Enter to practice in Bash, or type `d` to work through an example.
Jerry checks your answer when you exit Bash and chooses the next activity.
Resume with `gymctl learn --live`. The first two skills are filtering rows
and calculating weighted totals. Both work offline.
See [guided practice](docs/LESSONS.md#start-with-a-goal) for checkpoints,
optional coach assistance and delayed reviews.

With an exercise pack installed, `learn` also takes a pack skill:

```sh
gymctl lesson --plan --track gx-ia   # which skill to practise next, and why
gymctl learn tshark-fields           # a fresh capture and one question
gymctl learn --check
```

The plan follows the pack's skill catalog (`skills.yaml`): prerequisites,
your evidence per skill, due reviews and weak topics. See
[practise a pack skill](docs/LESSONS.md#practise-a-pack-skill).

### Try an adaptive lesson

Run `gymctl lesson --plan` to preview the next step, then `gymctl lesson` to
start. Work in the printed directory and run `gymctl lesson --check` to see
how the next activity changes. The bundled exercises use shipping manifests
and box office receipts to practice the same skills in two settings.

Use `gymctl learner` to inspect your evidence. To save session counts across
cockpit launches, opt in with `gymctl cockpit shipping-audit --remember`.
See [adaptive lessons and learner memory](docs/LESSONS.md).

### Practice one technique

Run `gymctl focus shipping-audit --field weight_kg` with the bundled pack.
Use the printed workspace to calculate the shipped weight, put the number
alone in its `answer.txt`, then run `gymctl focus shipping-audit --check`.
A first-try pass schedules a [delayed review](docs/FOCUS.md) with a different
manifest layout. No container runtime or AI subscription is required.
Pack drills that generate a capture per attempt work the same way once
their answer fields carry a `skill`, and `gymctl learn "read header fields
with tshark"` points at the matching focus command.

### Set up daily practice

Run `gymctl setup` in a terminal. If no exercises are installed, it offers
to download Jerry's Gym from GitHub using Git. Choose a daily practice track
or a certification exam, then set your time budget. Press Enter to accept
the suggested settings. Running setup again keeps your selected profile.

```bash
gymctl setup                                   # guided setup
gymctl setup --official                        # install or update Jerry's Gym
gymctl setup --official --target cka --minutes 30  # new exam profile on a fresh install
gymctl setup --pack ./my-training              # use a local pack
```

For scripts, pass `--json` or redirect stdin to skip prompts. Downloads require
`--official` or an explicit Git URL in this mode. To keep an existing daily
profile and switch to exam prep, run
`gymctl setup --profile exam --target cks --minutes 30`.

Run `gymctl home` to open the [daily dashboard](docs/HOME.md). Press `p`
for the practice plan, `s` for skill mastery, or `d` for domain readiness
and changes over the last week. Esc returns to the dashboard.
Use `j`/`k` or the arrow keys to select an action, Enter to start, and `q` to quit.
For a text preview run `gymctl home --plain`; scripts can use `gymctl home --json`.

![Home shows practice readiness and a weekly activity chart, then searches for skill mastery.](docs/media/home.webp)

With room for two columns, **←** and **→** cycle through previews while
**↑** and **↓** select an action. Press **F2** or **/** to search. The recording
uses a sample week of practice history.

Unsure where to start? Preview a [placement assessment](docs/PRACTICE.md#placement-and-skill-mastery)
with `gymctl placement 45m --plan`. Drop `--plan` to start. Run `gymctl skills`
to see what you have demonstrated and which exercise to try next.

### Run a Kubernetes exercise

```bash
# See all available exercises
gymctl list

# Filter by track
gymctl list --track k8s-fundamentals

# Start an exercise
gymctl start jerry-broken-service

# Check your solution
gymctl check

# Get a hint (costs points)
gymctl hint

# Show your overall progress
gymctl status

# Generate a 120-minute CKA-style random exam run
gymctl exam cka --backend vagrant --duration-minutes 120

# Reproduce same randomized set (seeded)
gymctl exam cka --backend vagrant --duration-minutes 120 --seed 42

# Rehearse a pack exam: 25 questions in 240 minutes for GX-IA
gymctl exam start gx-ia --mode practice
```

[Exam mode and readiness](docs/EXAM.md) explains how a mock exam is built
and graded, and what makes an exercise exam-ready.

---

## Personal practice

Set defaults in `~/.gym/config.yaml` alongside your existing agent settings.
Use a track from `gymctl list` or an installed exam as the target.

```yaml
practice:
  target: k8s-fundamentals
  minutes: 25
  cockpit: false   # leave unset to use the cockpit when the build has it
agent:
  backend: auto
```

The cockpit is the launch mode in builds with the embedded terminal
(`make build-ghostty`): new `gymctl practice` sessions open their exercises in
it, and bare `gymctl` reopens work in progress (a practice
session, an exam, or an exercise you started) straight in the cockpit. With
nothing in progress, bare `gymctl` shows the home dashboard. Set
`cockpit: false` to go back to the shell, or pass `--cockpit=false` for one run.

```bash
gymctl practice --plan              # Preview the recommendations
gymctl practice                     # Start the first recommended exercise
gymctl resume                       # Return to an unfinished session
gymctl practice --next              # Advance after a passing check
gymctl practice --summary           # Review this session or the last one
gymctl review                       # See independent and assisted solves
gymctl review --history --limit 5   # List the five most recent sessions
gymctl practice --end               # Archive an unfinished session
gymctl practice 10m --cockpit=false # Override defaults for this run
gymctl progress                     # See your results
```

After a new pass, the [exercise debrief](docs/REVIEW.md#after-each-exercise)
shows how you solved it, what you practiced, and when to review it.
Independent and assisted solves have separate personal bests.

See [saved practice sessions](docs/PRACTICE.md) and [session reviews](docs/REVIEW.md) for the full workflow.
Without preferences, practice uses 20 minutes and the track of your current
exercise. Otherwise it prefers Docker fundamentals, then Kubernetes fundamentals,
then the first available track.
`gymctl next` points to the saved session unless you request a specific track
or profile. [Recommendations](docs/RECOMMENDATIONS.md) account for prerequisites
and skill history. If nothing fits the estimated time budget, practice shows
the shortest available duration and a retry command without starting a session. `drill` and
`status` remain aliases for `practice` and `progress`.

Use [profiles and named coaches](docs/PROFILES.md) to switch practice settings
and teaching styles. The cockpit reloads them before each question. A reply in
progress keeps its settings. If an edit is invalid, the cockpit warns you and
uses the last valid coach when available. Quiz grading and cheatsheets share
the selected backend and model but use their own task-specific prompts.

### Optional SQLite learner history

Exercises stay in YAML. To keep your learner history in SQLite instead, run
`gymctl setup --sqlite`. It imports `~/.gym/progress.yaml`, keeps that file as
a backup, and every command uses the database from then on. See
[learner state](docs/LEARNER-STATE.md).

Upgrading from 1.x? See [migrating to 2.0](docs/MIGRATING.md).

## Commands

| Command | Description |
|---|---|
| `gymctl list` | List all exercises. Filter with `--track`, `--difficulty` |
| `gymctl start <name>` | Set up the exercise environment and display the brief |
| `gymctl check [name]` | Validate your solution against all checks |
| `gymctl hint [name]` | Reveal the next hint (deducts points) |
| `gymctl practice` | Plan practice and start the first exercise (`drill`) |
| `gymctl progress` | Show overall progress and scores (`status`) |
| `gymctl stop [name]` | Tear down the exercise environment |
| `gymctl reset [name]` | Reset to the initial broken state |
| `gymctl watch [name]` | Auto-run checks on file save (Docker) or on interval (Kubernetes) |
| `gymctl info [name]` | Show exercise details: description, checks, references |
| `gymctl next` | Show your next recommended exercise |
| `gymctl home` | Open the [daily dashboard](docs/HOME.md) |
| `gymctl cockpit <name>` | Open the brief and terminal side by side in a [Ghostty build](docs/COCKPIT.md) |
| `gymctl grade --form` | Fill in and grade a local exercise’s typed answers |
| `gymctl shell` | Open the interactive exercise browser TUI |
| `gymctl diagnose` | Check Docker/Kubernetes/network prerequisites |
| `gymctl recover [name]` | Recover from corrupted state |
| `gymctl exam cka` | Generate a timed random CKA-style Kubernetes exam playlist (supports `--cka-only` and `--domain-balanced`) |
| `gymctl exam start <exam>` | Run a timed [mock exam](docs/EXAM.md) with the exam's challenge count, per-question pace targets and a scorecard |
| `gymctl question [name]` (`q`) | Re-show the current exercise's question, elapsed time, workspace and `$PCAP` |
| `gymctl env [name]` | Print `export` lines for the exercise (`eval "$(gymctl env)"`) |
| `gymctl shell-init` | Print the shell integration; add `eval "$(gymctl shell-init)"` to `~/.bashrc` / `~/.zshrc` |
| `gymctl quiz [track-or-exercise]` | Ask stochastic MCQ, short-answer and viva questions. Filter with `--mode`, `--objective`, `--skill`, `--difficulty`; `--json` reads one answer per line and prints a report |
| `gymctl mcp` | Run the spoiler-proof [MCP server for AI tutors](#ai-tutors-over-mcp) (`gymctl mcp setup` prints registration commands) |
| `gymctl arcade` | Offline hex-packet drills and arcade progress (see [arcade](docs/ARCADE.md)) |
| `gymctl hex [pcap]` | SEAMSWEEP — arcade hex-packet TUI: lock protocol seams, steer falling layer tetrominoes, inspect every field with the Field Atlas, quiz yourself, and feed learning telemetry |

### SEAMSWEEP (`gymctl hex`)

Run `gymctl hex` to play offline. Find where one protocol header ends and
the next begins. Each correct boundary unlocks a falling piece. Fit the pieces
into the stack while you work through the packet.

![SEAMSWEEP moves across an IPv6 frame, locks the Ethernet boundary, drops a piece and opens the Field Atlas.](docs/media/seamsweep.webp)

[Play the first packet step by step](docs/ARCADE.md#your-first-packet).

- **Hunt** with arrows/`hjkl`; `Space`/`s` locks a seam (wrong seam = checksum
  failure: −1 integrity, garbage row, combo reset). `⚑N` row clues show how many
  seams remain in each 16-byte row; `H` gives a layer hint, `r` runs a radar scan.
- **Layer Stack** — every locked seam drops a protocol-shaped tetromino. Steer
  with `a`/`d` (move), `w` (rotate), `z` (soft drop), `e` (hard drop); clear full
  rows for combo points and don't let the well top out.
- **Field Atlas** (`f`) lists every decoded field in the packet — offset, length,
  raw hex, decoded value, `tshark` filter, and explanation. `y` yanks the filter
  (OSC 52), `Y` copies the raw hex. **Field Quiz** (`v`) asks you to decode fields
  by hand with byte-range highlighting.
- **Telemetry tie-in** — seam grades, field answers, hints/radar, and run summaries
  are recorded to `~/.gym/telemetry.yaml`. Weak topics (`ipv6`, `tcp-options`,
  `fragmentation`, `vlan`, …) become adaptive focus packets, feeding the same
  profile used by `gymctl telemetry`, `gymctl readiness`, and `gymctl cheatsheet`.
  Runs are saved with your learner history (`~/.gym/arcade.yaml`, or your
  SQLite database after `gymctl setup --sqlite`); `gymctl arcade progress` shows
  bests, accuracy and your trend. Arcade results never count toward exercise
  passes or readiness. See [arcade](docs/ARCADE.md).

```bash
gymctl hex                                  # adaptive arcade run
gymctl hex --topic ipv6 --no-intro --seed 1 # deterministic drill
gymctl hex --pcap "$CAPTURE_FILE"           # dissect a real capture
gymctl telemetry gx-ia                      # see weak topics after the run
```

### Practice beside Jerry

```sh
make build-ghostty
./build/gymctl-ghostty --tasks-dir tasks cockpit shipping-audit --teach
```

Press **F8** to open [Jerry’s terminal](docs/COCKPIT.md#jerrys-terminal).
Predict each command’s output, press Enter to run it, then take over the
practice shell. **F2** lists the worked examples. Local demos also work
without `--teach`. That flag lets your coach use agent hooks, read learner
evidence and manage [guided activities](docs/LESSONS.md#managing-guided-practice).

Add `--auto-coach --remember` to adapt prompts from earlier sessions on
the same exercise. Inspect [teaching memory](docs/LESSONS.md#teaching-memory)
with `gymctl learner shipping-audit` or clear it with `--forget`.

### AI tutors over MCP

`gymctl mcp` is a local stdio [MCP](https://modelcontextprotocol.io) server
that lets an AI agent tutor you without ever seeing an answer key. Print the
registration command for your agent with `gymctl mcp setup`:

```sh
claude mcp add gymctl -- gymctl mcp --teach --learner
```

On connect, the server sends the agent its teaching loop as MCP instructions:
find a weak topic, start an exercise, read the terminal, hint before telling,
check, quiz, record, and schedule a review.

| Tool | What the agent can do |
|---|---|
| `gym_readiness`, `gym_telemetry`, `gym_objectives` | See exam readiness, weak topics and objective coverage |
| `gym_exercises` | List or search exercises by track, tag, objective, skill or text, with completion state |
| `gym_exercise_start` | Prepare the workspace as `gymctl start` does (`fresh: true` begins a new attempt) and make it current |
| `gym_context` | Read the brief, workspace files, answer fields and progress |
| `gym_hint` | Read unlocked hints, or unlock the next one |
| `gym_answer_submit` | Save your answers, validated like `/answers key=value`. It does not grade |
| `gym_check` | Run the checks. Reports which fields failed, never the expected values |
| `gym_question_next` | Draw questions by track, objective (`7.2` or domain `7`), skill, type, difficulty or exercise |
| `gym_question_answer` | Grade your answer to an MCQ or short-answer question, then return the explanation |
| `gym_record_coaching` | Record the coaching tier reached, or the agent's verdict on a viva question |
| `gym_ui` | Draw a component in the coach deck. Reports `rendered: false` outside `gymctl coach` and the cockpit |
| `gym_terminal_snapshot` | Read your terminal in a running [cockpit](docs/COCKPIT.md), or the embedded shell of `gymctl coach` unless it was started with `--private-shell` |

MCQ and short-answer questions reach the agent without their answer,
accepted alternatives or explanation. gymctl grades the reply and records it,
so agent-run quizzes move readiness and weak-topic reports the same way
`gymctl quiz` does. MCQ choices are shuffled on every draw; a `seed`
reproduces the order. Short answers ignore case and spacing, so
`ip.flags.rb==1` matches `ip.flags.rb == 1`. For viva and counterfactual
questions the agent grades against the rubric and records its verdict.

Three groups of tools are opt-in:

| Needs | Tools |
|---|---|
| `gymctl mcp --teach` | `gym_learning_plan` (what to teach next for a track), `gym_activity_create`, `gym_activity_check`, `gym_activity_probe`, `gym_workspace_reset` (focused repetitions on any pack skill; [guided practice](docs/LESSONS.md#managing-guided-practice)) |
| `gymctl mcp --learner` | `gym_learner`, `gym_skills`, `gym_skill_assess`, `gym_history`, `gym_session_review`, `gym_teaching_memory`, `gym_intervention`, `gym_lesson` ([learner evidence](docs/LESSONS.md#agent-access)) |
| A cockpit started with `--agent-hooks` | `gym_terminal_suggest`, `gym_terminal_wait`, `gym_demo_run` ([agent hooks](docs/COCKPIT.md#agent-hooks)) |

With `--teach`, an agent can drive a whole session on a pack's skills: ask
`gym_learning_plan` for the track's next skill, start a repetition on fresh
data with `gym_activity_create`, grade it with `gym_activity_check`, and show
the pack author's worked example with `gym_demo_run`. The agent names a
skill; exercises, grading and demo commands stay with gymctl and the pack.
`gym_check` grades and records exactly as `gymctl check` does, and reports
`nothingToGrade` instead of a failure when nothing was answered.

Question banks live in a pack's `questions/*.yaml`. Each question may set
`objective`, `exercise`, `difficulty`, `tags` and `skill`. A skill filter
also matches the tags and skills of the question's linked exercise.

### Coach deck: ACP generative UI

Interactive `gymctl coach` (and the cockpit Coach tab / `:coach`) now renders the
ACP session stream as a live Bubble Tea deck: animated plan checklists, collapsible
thoughts, tool-call cards, streaming markdown, context/cost meters, and generative
UI components. The coach can call the `gym_ui` MCP tool to draw cards, callouts,
checklists, key/value grids, code cards, meters, and protocol ladders directly in
the deck (without spoilers). An agent connected to `gymctl mcp` on its own has
no deck, so `gym_ui` tells it `rendered: false` and it answers in text. `gymctl coach --plain` keeps the line-oriented REPL;
`gymctl coach --tui` forces the deck on non-interactive shells. Claude Code CLI
stream-json tool calls/thoughts are mapped into the same event stream alongside
Gemini/Claude/Codex ACP `session/update` events.

`gymctl shell` and the coach TUI are laid out with
[bloom](https://github.com/lrstanley/bloom) (alpha): responsive row/column
layouts, modal layers with dimmed backdrops, animated border effects, hover and
click handlers, and ambient motion. The TUI also uses Bubble Tea v2 terminal
standards: OSC 9;4 progress and OSC 7501 program status.

With `make install-ghostty`, interactive `gymctl coach` opens the assignment
above a live shell. It prepares a missing local workspace, which may generate
a new capture. **Shift+PgUp/PgDn** pages through the assignment and **Ctrl+B**
hides or restores it. **PgUp/PgDn** scroll the shell. Use the mouse wheel
over the assignment or the terminal to scroll each independently. With the
terminal focused, **Shift+Home** jumps to the oldest available output and
**Shift+End** returns to the live prompt.

In either `gymctl coach` or `gymctl cockpit`, type `/tutor` on an empty shell
line and press **Enter** to open chat. Ask a question when ready. **Esc**
returns to the same shell. The chat shortcut is **F4** in the standalone coach
and **Ctrl+T** in the cockpit. **Ctrl+Q** quits.

Both share the shell with the coach. Each question includes a snapshot of
the recent screen (your last commands and their output), and the coach's
`gym_terminal_snapshot` tool can read a fresh one, so it can start from the
command you just ran and its error. The standalone coach's footer shows
`◉ shell shared with coach`. Start it with `gymctl coach --private-shell` to
keep the shell's output local; the footer then shows `○ shell private` and
no snapshot is sent. If a cockpit is already running, it keeps the snapshot
bridge and the coach deck's own shell stays local.

For an exercise from a pack, the coach also gets the skills its answer fields
practise, the pack's tutor notes for them (`coachNotes` in `skills.yaml`), the
prerequisite skills you have no first-try pass in yet, and read-only learner
evidence tools. Packet exercises add tcpdump and tshark tutoring guidance and
the versions installed on your machine. See
[what the coach knows](docs/PROFILES.md#what-the-coach-knows-about-an-exercise).

Inside a full-screen program such as `vim` or `less`, `/tutor` and `/answers`
go to that program, so searches keep working. Pasted text reaches the shell as
one paste. When the shell supports bracketed paste, pasted lines wait for
**Enter** instead of running one by one.

### Answering from the embedded shell

Type `/answers` or press **Ctrl+A** in the coach or cockpit to see the field
names, prompts and saved values. **Tab** and **Shift+Tab** move between fields.
**Enter** saves and advances, **Ctrl+S** saves in place, **Ctrl+K** saves and
grades, and **Esc** returns without saving further edits.

For one field at a time, enter `/answers key=value` on an empty prompt.
Spaces and additional equals signs are literal. Use `/answers check` to grade
saved answers. These commands also work in tutor chat. Outside the app, use
`gymctl grade <exercise-name> --form`.

The form re-reads the answer file each time it opens, so answers written from
the shell show up in it. Edits you have typed but not saved are kept, and a
form you did not change never rewrites the file.

### TTY verdict animations & VT hooks

`gymctl check` and `gymctl quiz` animate their verdicts in place when stdout is a
real TTY: a sweeping border + progress bar for checks, and a pulsing
correct/incorrect badge with the next-step hint for answers. The final frame stays
on screen, so pipes, logs, and CI still get plain text. Disable with
`GYMCTL_NO_FX=1` (or `GYMCTL_FX=off`); keep the animation but skip desktop
notifications with `GYMCTL_NOTIFY=0`.

The same verdicts drive the embedded terminal. gymctl emits structured terminal
effects — OSC 9;4 progress (`set`/`error`/`indeterminate`), OSC 777
notifications, and `BEL` — and the cockpit's libghostty-vt pane turns them into
`termemu.Event`s (`progress`, `notification`, `bell`, `command_end`). The
cockpit then flashes the terminal border green/red, raises a pulsing toast with
the result, and updates its status line. That means running `gymctl check` or
`gymctl quiz` inside the cockpit PTY — or pressing `:check` — gives immediate
visual feedback without leaving the terminal. The event hook is a plain Go
callback (`termemu.Options.OnEvent`), so other front-ends can consume the same
signals.

### Drill workspaces (local exercises)

`gymctl start` on a `local` exercise (analysis drills such as the SEC503 track)
builds a workspace at `~/.gym/workdir/<exercise>`:

- `artifacts/`: the task's artifacts, copied in fresh on every start.
  Answer keys (`*answer-key*`, `*.key.json`, `*.key.yaml`) are never copied.
- `QUESTION.md`: the question, the answer format, and the list of files.
- Your output files (`answer.txt`, rules, extracted files, notes). Resuming a
  stopped drill keeps them. A fresh attempt (`start` after completing, or
  `reset`) moves them into `previous-attempt/`, so stale answers can't pass.

On Linux systems where the installed AppArmor profile blocks `tcpdump` from
reading hidden home directories, opening a capture exercise moves the workspace
tree to `~/gymctl-workspaces/workdir`. The parent directory is private (0700).
A link at `~/.gym/workdir` keeps existing paths working. Progress and private
answer keys stay in `~/.gym`. Include the workspace tree in backups separately.

Exercises with typed answers list them in `QUESTION.md` and `gymctl q`. Answer
each one with a variable and grade:

```sh
export ANSWER_C2_DOMAIN=update.example.net
export ANSWER_SCAN_TYPE=B        # multiple choice takes the letter
gymctl grade
```

`gymctl grade` records the variables in `answer.txt` and runs the checks. You
can set one variable at a time; it lists what is still unanswered. Run
`gymctl grade --form` (or `gymctl grade` with nothing set, in a terminal) to
answer in a form instead. `start` and `stop` clear leftover `ANSWER_*`
variables when the shell integration is loaded.

A variable that is not set keeps the saved answer. A variable that is set
but empty (`export ANSWER_C2_DOMAIN=`) clears the saved answer, and `grade`
says which one it cleared; `gymctl answer --set c2_domain=` does the same.

`gymctl check` grades the saved `answer.txt` and does not read `ANSWER_*`
variables. It prints the file it graded, and warns when a variable holds
something other than the saved answer, so run `gymctl grade` after changing
a variable. Both commands print the reason for every failed check; a check
that failed for the same reason as an earlier one is shown as blocked by it.
`gymctl grade --verbose` and `gymctl check --verbose` add the command behind
each check and everything it printed. An answer whose grader could not run
is marked `could not grade` with the grader's last error line. It is a
problem with the exercise, not a wrong answer, and is never recorded as a
failed attempt.

`gymctl start` ends with the workspace path and the command to enter it with
the exercise's variables loaded: `cd <workspace> && eval "$(gymctl env)"`.

Checks still run from the task directory, so they can read answer keys there.
They find your files through `$GYM_WORKDIR`, which gymctl sets for check
scripts. Use `"${GYM_WORKDIR:-$HOME}/answer.txt"` in `task.yaml`. `file`
checks expand `$VARS` and `~` in `path:`.

With the shell integration loaded, `start` and `reset` `cd` you into the
workspace and export `$GYM_EXERCISE`, `$GYM_WORKDIR`, and `$PCAP` (set when the
task has exactly one capture). `stop` unsets them. In a new terminal, run
`eval "$(gymctl env)"` to get them back. `check`, `hint` and `q` work from inside
the workspace, because gymctl remembers which tasks directory the current
exercise came from.

---

## Tracks and Exercises

Exercises are grouped into tracks. Progress through a track sequentially, or jump around.

### Docker Fundamentals (`docker-fundamentals`)

Six exercises covering Docker best practices: image size, layer caching, security, healthchecks, and networking.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-root-container` | Jerry's Root Container | intermediate |
| 2 | `jerry-fat-image` | Jerry's Fat Image | intermediate |
| 3 | `jerry-broken-layers` | Jerry's Broken Layer Cache | beginner |
| 4 | `jerry-no-healthcheck` | Jerry's Missing Healthcheck | beginner |
| 5 | `jerry-lost-connection` | Jerry's Lost Connection | intermediate |
| 6 | `jerry-broken-syntax` | Jerry's Broken Dockerfile | beginner |

---

### Kubernetes Fundamentals (`k8s-fundamentals`)

Core Kubernetes concepts: resource limits, Services, ConfigMaps, probes, namespaces, rollouts.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-forgot-resources` | Jerry's Resource Hog | intermediate |
| 2 | `jerry-broken-service` | Jerry's Service Can't Find Pods | beginner |
| 3 | `jerry-missing-configmap` | Jerry's Missing ConfigMap | intermediate |
| 4 | `jerry-probe-failures` | Jerry's Failing Health Checks | intermediate |
| 5 | `jerry-wrong-namespace` | Jerry's Cross-Namespace Confusion | intermediate |
| 6 | `jerry-rollout-stuck` | Jerry's Rollout Is Stuck | intermediate |

---

### Kubernetes Networking (`k8s-networking`)

NodePorts, Ingress, NetworkPolicy, and Gateway API.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-nodeport-mystery` | Jerry's NodePort Mystery | intermediate |
| 2 | `jerry-broken-ingress-host` | Jerry's Broken Ingress Host | beginner |
| 3 | `jerry-networkpolicy-dns` | Jerry Blocked DNS With NetworkPolicy | advanced |
| 4 | `jerry-gateway-route-detached` | Jerry's Gateway Route Detached | advanced |

---

### Kubernetes Troubleshooting (`k8s-troubleshooting`)

Debugging broken clusters, nodes, pods, and workloads.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-pod-unschedulable-taint` | Jerry Tainted Every Node | intermediate |
| 2 | `jerry-coredns-loop` | Jerry Misconfigured CoreDNS | advanced |
| 3 | `jerry-node-notready-kubelet` | Jerry's Node Went NotReady | advanced |
| 4 | `jerry-container-log-mystery` | Jerry's Multi-Container Log Mystery | intermediate |
| 5 | `jerry-resource-hog-hunt` | Jerry's Resource Hog Hunt | advanced |
| 6 | `jerry-hpa-not-scaling` | Jerry's HPA Shows Unknown Metrics | intermediate |
| 7 | `jerry-crd-operator-broken` | Jerry's Application Never Syncs | intermediate |
| 8 | `jerry-node-drain-pdb-blocked` | Jerry's Node Drain Blocked by PDB | advanced |
| 9 | `jerry-wrong-cni-config` | Jerry's Wrong CNI Config | advanced |

---

### Kubernetes Administration (`k8s-admin`)

RBAC, etcd, static pods, PSA, scheduling, kubeconfig.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-rbac-denied` | Jerry's RBAC Access Denied | intermediate |
| 2 | `jerry-etcd-snapshot-missing` | Jerry Forgot The etcd Snapshot | advanced |
| 3 | `jerry-kubeconfig-context-confusion` | Jerry's Kubeconfig Context Confusion | beginner |
| 4 | `jerry-static-pod-misconfigured` | Jerry Broke a Control-Plane Static Pod | advanced |
| 5 | `jerry-psa-violation` | Jerry's Pod Security Admission Violation | intermediate |
| 6 | `jerry-pod-wont-spread` | Jerry's Pods Won't Spread | intermediate |
| 7 | `jerry-affinity-mismatch` | Jerry's Affinity Mismatch | intermediate |

---

### Kubernetes Storage (`k8s-storage`)

PVCs, StorageClasses, StatefulSets, PV lifecycle, and volume types.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-pvc-pending-storageclass` | Jerry's PVC Stuck Pending | intermediate |
| 2 | `jerry-reclaim-policy-surprise` | Jerry's Reclaim Policy Surprise | advanced |
| 3 | `jerry-volume-mount-wrong-path` | Jerry's Volume Mount Goes Nowhere | intermediate |
| 4 | `jerry-access-mode-conflict` | Jerry's PVC Stuck on Access Mode | intermediate |
| 5 | `jerry-statefulset-pvc-orphan` | Jerry's StatefulSet Orphaned Its PVCs | advanced |
| 6 | `jerry-pv-released-not-available` | Jerry's Released PV Won't Rebind | advanced |
| 7 | `jerry-ephemeral-volume-confusion` | Jerry's emptyDir Isn't Persistent | intermediate |
| 8 | `jerry-storageclass-default-conflict` | Jerry's Cluster Has Two Default StorageClasses | intermediate |
| 9 | `jerry-pvc-resize-stuck` | Jerry's PVC Resize Is Rejected | intermediate |
| 10 | `jerry-subpath-mount-breaks-symlink` | Jerry's Config Update Isn't Reaching the Container | advanced |
| 11 | `jerry-projected-volume-misconfigured` | Jerry's Projected Volume Won't Mount | advanced |
| 12 | `jerry-node-local-pv-affinity-broken` | Jerry's Local PV Is Stuck on a Cordoned Node | advanced |

---

### Kubernetes Observability (`k8s-observability`)

Prometheus, metrics exporters, and scrape config.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-exporter-missing-metrics` | Jerry's Exporter Missing Metrics | intermediate |
| 2 | `jerry-prometheus-target-down` | Jerry's Prometheus Target Down | advanced |

---

### Kubernetes Ops (`k8s-ops`)

GitOps drift and configuration management.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-kustomize-drift` | Jerry's Kustomize Drift | intermediate |

---

### GitOps (`k8s-gitops`)

ArgoCD and GitOps workflows.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-argo-out-of-sync` | Jerry's Argo App Out Of Sync | advanced |

---

### DevSecOps (`devsecops`)

CI/CD pipelines and automation.

| # | Exercise | Title | Difficulty |
|---|---|---|---|
| 1 | `jerry-ci-pipeline-fix` | Jerry's CI Pipeline Is Broken | intermediate |

---

## Scoring and Hints

Each exercise starts at **100 points**. You lose points every time you use a hint.

```bash
gymctl hint                # reveal next hint, deducts points
gymctl hint --reveal-all   # show all remaining hints at once
```

Hints are tiered — early hints are subtle nudges, later ones are more direct. Use `gymctl check` as many times as you want; checks don't cost points.

Your score for a completed exercise = 100 − sum of hint costs used.

---

## Workflow Example

```bash
# Start the exercise — gymctl sets up the broken environment
gymctl start jerry-broken-service

# Poke around, try to fix the problem
kubectl get svc
kubectl describe svc jerry-app

# Check your work
gymctl check

# Stuck? Get a hint
gymctl hint

# Auto-check on every change
gymctl watch

# Done — view your score
gymctl status
```

---

## Create your own offline pack

```bash
gymctl create pack log-basics
gymctl author preview log-basics/tasks/log-basics-first-steps
gymctl author verify log-basics
gymctl --tasks-dir ./log-basics practice 10m log-basics
```

Edit the generated YAML, Markdown hints and sample data, or add an exercise
with `gymctl create exercise second-pass --pack ./log-basics`.
See the [authoring guide](docs/AUTHORING.md) for validation and grading.

### Try a seeded exercise

In the [quarterly sales exercise](docs/VARIANTS.md#worked-example), the seed
determines the ledger and the questions. The recording shows how to find the
target region in the brief, sum its two quarters and submit all five answers.

![A terminal displays the sales brief and CSV, totals the east region with awk and opens the grading form.](docs/media/sales.webp)

Run these commands from the repository root.

```bash
gymctl author preview examples/variants/quarterly-sales-summary
variants="$PWD/examples/variants"
gymctl --tasks-dir "$variants" start quarterly-sales-summary --seed 4242
cd ~/.gym/workdir/quarterly-sales-summary
cat artifacts/brief.txt artifacts/sales.csv
gymctl --tasks-dir "$variants" grade --form
```

Reuse the seed to reproduce the same dataset or change it to practice a new one.

## Exercise Structure

Each exercise directory contains:

```
task.yaml          # Exercise definition, checks, hints metadata
setup/             # Kubernetes manifests applied to create the broken state
hints/
  hint-1.md        # Progressive hints
  hint-2.md
  hint-3.md
check/             # Optional check scripts (some exercises)
```

Exercise progress is saved to `~/.gym/progress.yaml`.

---

## Workstation Container

For a full isolated environment with all tooling pre-installed (kubectl, helm, kind, k9s, jq, zsh):

```bash
docker build -f Dockerfile.workstation -t gymctl-workstation .
docker run -it --rm \
  -v /var/run/docker.sock:/var/run/docker.sock \
  gymctl-workstation
```

Includes: kubectl, helm, kind, kubectx/kubens, docker CLI, jq, yq, vim, zsh with aliases (`k`, `kgp`, `kgs`, `kgd`).

---

## Demo Recordings

Run `./scripts/record-readme.sh` from the repository root to rebuild the four
animated WebPs in [docs/media](docs/media). The [VHS tapes](demos/readme) use
a temporary learner home, a generated starter pack and the bundled sales example.
Intermediate GIFs go to `demos/out/`. To update just one clip, pass its tape
path, for example `./scripts/record-readme.sh demos/readme/sales.tape`.

Recording requires the [cockpit build dependencies](docs/COCKPIT.md#build-and-launch),
Bash, Python 3 for the offline demo fixtures, [VHS and its dependencies](https://github.com/charmbracelet/vhs#installation)
(including ttyd, Chromium and FFmpeg), and `gif2webp` from the WebP tools.
