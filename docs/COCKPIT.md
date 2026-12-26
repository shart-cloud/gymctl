# Exercise cockpit

Keep the brief, answers and check results beside a working shell. The shell
starts in the exercise workspace, so paths in the brief work as written.

![The learner groups failed logins, saves two answers in the cockpit and passes both checks.](media/cockpit.webp)

## Build and launch

From the repository root, use Go 1.27+, a C compiler and `pkg-config` with
`libghostty-vt` installed. The Makefile also searches `~/.local/lib/pkgconfig`.

```bash
make build-ghostty
./build/gymctl-ghostty create pack log-basics
./build/gymctl-ghostty --tasks-dir ./log-basics cockpit log-basics-first-steps
```

Skip the creation command if you already made `log-basics` in this directory.
To install this build as `~/.local/bin/gymctl`, run `make install-ghostty`.
For exercises in a registered pack, use `gymctl cockpit <exercise-name>`.

## Follow the recording

The sample asks how many SSH sign-ins failed and which account had the most
failures. The brief shows the time budget, available points, files and learning
objectives. Use the mouse wheel over the brief or the arrow keys in normal
mode to read longer exercises.

Scroll over the terminal with the mouse wheel or use **Shift+PgUp/PgDn**
in terminal mode. **Shift+Home** jumps to the oldest available output and
**Shift+End** returns to live output.

Press **Ctrl+G** to see unlocked hints and the cost of the next hint. Opening
the drawer is free. Press **Enter** to review the cost and **y** to spend the
points. **Esc** cancels the confirmation or returns to your previous pane.

Press **F2** or type **/** in normal mode to search commands. Try typing
`coach` and pressing **Enter**. **Esc** dismisses the palette and restores
your focus. In terminal mode, **/** still goes to the shell. Set
`GYMCTL_REDUCED_MOTION=1` to skip the palette transition.

Type `/tutor` on an empty shell line and press **Enter**, or press **Ctrl+T**.
The tutor waits for your question. The recording uses a scripted
offline reply. In a live session, gymctl uses your [configured coach](PROFILES.md).
Use the arrow keys to review earlier lines and **End** to follow the reply again.
Strict exams lock hints, coaching and worked examples. Each of those panels
then shows `LOCKED` and how to end the exam, and a check shows
`SAVED · NOT GRADED YET`: your answers are stored and graded when the exam is
submitted. See [exam mode](EXAM.md#strict-mode).

Press **Esc** to return to the assignment and type in the same shell. Group the failed entries by the account in column six.

```bash
awk '/Failed/ {print $6}' artifacts/auth.log | sort | uniq -c
```

Add the counts for the first answer. Use the account with the largest count
for the second. Press **Ctrl+A**, type the total, press **Tab**, then type
the account name. Press **Enter** to save and **Ctrl+K** to grade. The Checks
tab shows each result, your score and the next review date.

To stay at the shell prompt, save one field with `/answers key=value`.

A check with no answers and no work files reports `NOTHING TO GRADE YET` and
is not counted as a failed attempt.

Opening the cockpit on a fresh workspace (`--seed`, a fresh practice
attempt, or the first time) begins an attempt, as `gymctl start` does, so a repeat pass on a
finished exercise is recorded. Reopening it later keeps your files where
they are.

The shell receives the keys a shell and its editors expect, including
**Ctrl+E**, **Ctrl+P/N**, **Ctrl+X**, **Ctrl+O**, **Alt+B**, **Alt+.**,
**Shift+Tab**, the function keys the cockpit does not use and **Ctrl** with
the arrow keys. The cockpit keeps **F2**, **F6** to **F9**, **Ctrl+A**,
**Ctrl+B**, **Ctrl+G**, **Ctrl+K**, **Ctrl+T**, **Ctrl+Q** and
**Ctrl+Space**.
Use the key shown in the form. The value may contain spaces. Type
`/answers check` to grade the saved answers.

The form picks up answers you wrote from the shell each time it opens. It
keeps edits you have not saved yet, and it only writes the file after you
change a field.

| Key | Action |
|---|---|
| F2 | Search commands |
| Ctrl+B | Toggle the brief |
| Ctrl+A | Open Answers |
| Ctrl+G | Preview hints and their costs |
| Ctrl+T | Ask the coach |
| Ctrl+K | Run checks |
| Ctrl+Space | Switch between terminal and normal mode |
| `z` in normal mode | Toggle a full-width terminal |
| `i` in normal mode | Resume typing in the terminal |
| Ctrl+Q | Leave the cockpit |

With this build, bare `gymctl` reopens unfinished work. Use `gymctl home` to
visit the [dashboard](HOME.md) or `gymctl practice --cockpit=false` for a
shell session. The [offline quick start](../README.md#try-an-exercise-offline)
uses the standard build and the same log.

## Observe a practice session

With the Ghostty build and Bash available, try this from the repository root.

```sh
./build/gymctl-ghostty --tasks-dir tasks cockpit shipping-audit --observe
```

The `[observe]` prompt identifies a clean interactive Bash shell. It skips
your startup files and disables Bash history on disk. Your usual shell,
aliases and prompt configuration remain unchanged outside the cockpit.
Without observation flags, cockpit uses its usual shell. Observation is unavailable
during exams.

Press **F2** and choose **Practice timeline**, or enter `:timeline` in
normal mode. The panel shows the newest events first. Press **i** to return
to the terminal. After three consecutive nonzero exits the footer offers
the timeline. Use **F2** to mute or restore nudges, or toggle them with
`:quiet`. The timeline keeps updating while nudges are muted.

Each submission that runs a command and returns to the prompt contributes
one event. The group describes the first simple command Bash reports.
For example, a pipeline starting with `head` counts as inspection, even
if a later stage transforms the data. The outcome is the shell's final
status for the submission. A nonzero status can mean a search found no
matches. A zero status cannot verify your solution. **Ctrl+K** still runs
the exercise checks and includes a reflection question in the results.
Leaving the cockpit prints a short summary.

### What stays local

The timeline keeps session counts and the latest 16 events in memory.
It records elapsed time, broad command groups, zero or nonzero status,
cockpit check counts, hint unlocks and coach requests. It stores no command
text, arguments, keystrokes or terminal output. Closing the cockpit clears
the timeline. It has no effect on scores, practice scheduling or mastery.

Use `--remember` instead of `--observe` to save a count summary on normal
exit. See [learner memory](LESSONS.md) for retention and deletion controls.
The timeline itself stays in memory in both modes.

Add `--evidence` to include the timeline when you ask the cockpit coach
a question. Observation never contacts a coach on its own. The existing
coach request can still include a **live terminal snapshot** with visible
commands and output even without `--evidence`. The existing local snapshot
bridge is also separate from the timeline.

The standalone `gymctl coach` deck uses the same snapshot bridge for its own
embedded shell. Its questions include the recent screen and
`gym_terminal_snapshot` reads it, labelled as untrusted screen text. The
footer shows `◉ shell shared with coach`. `gymctl coach --private-shell`
turns this off: nothing from the shell leaves the deck and the footer shows
`○ shell private`. The coach deck and a cockpit each listen on a socket of
their own, so they can start and exit in any order without disturbing each
other. While both run, readers get the cockpit's terminal and the deck's
footer shows `○ shell private · coach reads the running cockpit`; when the
cockpit exits, the deck's shell is shared again. A second coach deck for the
same gym directory keeps its shell local and says so in its footer. The
footer, the help panel and the coach's instructions always describe the
state in effect, including a bridge that could not start. The coach deck's
bridge has no agent hooks: the coach can read the screen but cannot queue
suggestions or run demos there.

## Jerry’s terminal

```sh
./build/gymctl-ghostty --tasks-dir tasks cockpit shipping-audit --teach
```

Press **F2** and choose **Demo · Filter rows** or **Demo · Weighted totals**.
You can also use `:demo row-filtering` or `:demo weighted-totals` in normal
mode. Local demos work without a provider or flags outside exams.

When the exercise practises a skill whose pack catalog has a `demo`, that
worked example is listed first, under the skill's title, and **F8** opens
it by default. `:demo <skill-id>` opens any installed pack demo. Its steps
run the pack author's commands against the pack's demo capture, which is
exported as `$DEMO_CAPTURE` and `$CAPTURE_FILE`. See
[worked examples from a pack](LESSONS.md#worked-examples-from-a-pack).

Jerry opens a second terminal in the left pane. Read the command and
predict its output. Press **Enter** to run it and verify its output on a
fictional rental ledger. After the last step, try the technique yourself
at the `[practice]` Bash prompt.

- **F8** switches between the two terminals. With no demo open, it starts
  the example Jerry is offering, or the first one in the palette.
- **Shift+PgUp** and **Shift+PgDn** scroll the focused demo.
- **F9** while focused closes the demo and deletes its temporary files.
  Quitting the cockpit also removes them.

Opening a worked example yourself counts as assistance, exactly as
`gymctl learn --demo` and `gym_demo_run` do: the demo tab and the status
line say so, open focused repetitions for that skill are marked
demonstrated, and a pass on the exercise in progress is recorded as
assisted. It counts when the demo opens, not while **F8** is merely
offered, and switching back to a demo that is already open does not count
again.

A built-in demo uses a separate directory and a minimal environment. A
pack demo runs with your own `HOME` and `PATH` so it can find `tshark` and
`tcpdump`, in a private directory that holds a copy of the capture. Its practice
shell runs with your local permissions. Keep anything you want to save
outside the temporary directory. Your exercise snapshot and command
timeline exclude demo terminal input and output.

With `--agent-hooks`, a connected agent can call `gym_demo_run` with
`hooks.session` as `session` and a supported `skill`. Jerry starts the
example in the background. Press **F8** when ready. A second request
cannot replace an open demo. The agent chooses a built-in example or a
skill whose demo an installed pack defines, and cannot send arbitrary
commands to this shell: only the skill id is sent, and the commands are
read from gymctl or the pack's `skills.yaml`.

Use `--teach` for the full [teaching toolkit](LESSONS.md#managing-guided-practice).
It also enables learner reports, guided activity changes and agent hooks
for the configured MCP-capable coach. Automatic coaching remains optional.

## Continuous coaching

```sh
./build/gymctl-ghostty --tasks-dir tasks cockpit shipping-audit --auto-coach
```

Jerry watches the observed Bash session and cockpit checks. After three
consecutive nonzero exits, or two consecutive checks with the same total
and no increase in passes, a short question appears in the footer. You
keep typing in the same pane. A filter can return nonzero for an expected
empty match, so treat the question as a prompt to investigate.

Use **F2** to mute or resume prompts with `quiet`. The timeline and exit
summary show what followed each prompt. A return to zero within three
commands or more passing checks on the next check are separate signals.
Neither proves a prompt helped. Unresolved prompts can remain in the total.
Add `--remember` to save outcomes and adapt future prompts for this
exercise. Otherwise the counts stay in this session. Automatic prompts do not spend hints,
run checks or change your score. Exams disable observation.

`--auto-coach` runs locally. With `--auto-coach=agent`, the configured
coach can choose a built-in question or stay quiet. The request contains
the trigger, command group, streak, check counts and previous prompt type.
Gymctl omits the terminal snapshot, files and learner input from this
request. Manual coach questions still use the usual snapshot behavior.
The selector has a 15-second timeout and falls back to local prompts on
errors. Selection happens at most once per minute and uses at most six
provider requests per cockpit session before continuing locally.

With `--remember`, a clear pattern from [teaching memory](LESSONS.md#teaching-memory)
takes priority over a provider call. Look for “From saved practice” in the
timeline. A suggested demonstration still waits for you to press **F8**.
Add `--agent-hooks` separately for editable MCP suggestions.

## Agent hooks

Start a practice cockpit with an editable command queue and live completion events.

```sh
./build/gymctl-ghostty --tasks-dir tasks cockpit shipping-audit --agent-hooks
```

Connect an agent to `gymctl mcp` under the same local user account. The
cockpit coach can also use these tools when its provider supports MCP.
The server's MCP instructions tell the agent that these tools need a
cockpit started with `--agent-hooks`; without one they return an error.
The agent can open the exercise itself with `gym_exercise_start` and save
your answers with `gym_answer_submit`. See
[AI tutors over MCP](../README.md#ai-tutors-over-mcp) for every tool.

1. Call `gym_terminal_snapshot` to see visible input, output and the
   current exercise. Copy `hooks.session` for subsequent calls.
2. Call `gym_terminal_suggest` with that `session` and a `command` such as
   `ls artifacts`. One suggestion can be pending at a time. Commands must
   fit on one line of up to 512 printable ASCII characters.
3. At an empty Bash prompt in terminal mode, press **F6** to load the
   suggestion. Inspect and edit the line before pressing **Enter**.
   **F7** dismisses a pending suggestion. **Ctrl+U** clears a loaded line
   when the cursor is at the end. F6 leaves a draft in place.
4. Call `gym_terminal_wait` with the same `session` and `after` set to the
   latest sequence number seen, starting at zero. It waits up to 15 seconds
   and returns up to 16 recent command groups and exit codes. An empty list
   means no new completion. Read another snapshot to see the output.
   The learner may have run a different command or edited the suggestion.

Hooks enable observed Bash and are unavailable during exams. Each launch
creates a new session ID. The local socket accepts requests from clients
running as your user. Each cockpit and coach deck listens on its own socket,
`term-<surface>-<pid>-<n>.sock` in the gym directory (mode 0600), and removes
only that socket when it exits. When that path is too long for a Unix socket
address (about 100 bytes, for example under a deeply nested home), the
sockets are created instead as `term-<hash>-<surface>-<pid>-<n>.sock` in a
private 0700 directory: `gymctl/` under `$XDG_RUNTIME_DIR`, or
`gymctl-<uid>/` under the temp directory. `gymctl coach` and `gymctl mcp`
list that directory and use the first socket that answers, a cockpit's
before a coach deck's. A socket left by a crashed process is skipped and is
removed the next time a cockpit or coach deck starts. A pending command lives in a private temporary file
until loaded, dismissed or the cockpit closes normally. Suggestions run
with your shell permissions if you choose to execute them. Review the full
line in Bash, especially when the footer shortens a long suggestion.

Snapshots can include any visible text, even an unfinished command or a
secret printed by a program. The hooks do not record raw keystrokes or
read hidden input. Agent hooks alone do not contact a provider automatically. These tools
are for the embedded cockpit, separate from the `learn --live` shell.
