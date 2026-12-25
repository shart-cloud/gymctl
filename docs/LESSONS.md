# Adaptive lessons and learner memory

A lesson chooses one unscored activity at a time. You can run the planner,
solve repetitions and review your evidence offline. From the repository
root after building gymctl, run

```sh
./gymctl --tasks-dir tasks lesson --plan
./gymctl --tasks-dir tasks lesson
```

In the printed workspace, read the files under `artifacts/` and write the
requested value alone to `answer.txt`. Back in your original terminal, run

```sh
./gymctl --tasks-dir tasks lesson --check
./gymctl --tasks-dir tasks learner
./gymctl --tasks-dir tasks lesson
```

The last command opens the next step or resumes the unfinished one. A wrong
answer keeps the same data. Correcting it queues another fresh repetition.
A first-try pass schedules a review 24 hours later. Use an exercise name such
as `lesson shipping-audit` to stay in one setting. If several exercises have
open repetitions, specify which one to check. Use `focus <exercise> --discard`
to close a repetition and leave its files in place.

## Start with a goal

Use `learn` to practice filtering rows or calculating weighted totals.
Preview the first activity without saving, then start a live session.

```sh
./gymctl --tasks-dir tasks learn "calculate weighted totals from CSV files" --plan
./gymctl --tasks-dir tasks learn "calculate weighted totals from CSV files" --live
```

The offline planner recognizes keywords. Try “filter pipe-delimited garden
orders” or “advanced printing costs” to vary the layout, subject and size.
Gymctl generates each dataset and answer key locally. The lesson can draw
on matching exercises in the loaded catalog to test the same skill in
another setting.

Generated activities only cover delimited text. A goal that mentions packet
tooling (`pcap`, `tcpdump`, `tshark`, `wireshark`, `bpf`, `capture` or
`packet`) is never turned into a row-filtering activity, with or without
`--coach`. Instead `learn` looks for skills labelled on answer fields of the
installed exercises and lists the matches:

```sh
gymctl learn "filter packets in a pcap with tcpdump"
```

Words in the goal are compared with the skill id and with the tags of the
exercise that teaches it. Nothing is saved, and an existing goal is kept.
If no unlocked exercise teaches a matching skill, `learn` reports that no
matching activity exists. Any other goal the planner does not recognize is
matched against installed skills the same way.

### Practise a pack skill

Give `learn` the id of a skill that an installed pack teaches and it starts
a focused repetition on freshly generated data:

```sh
gymctl lesson --plan --track gx-ia   # skills in teaching order
gymctl learn tshark-fields           # start, or resume, a repetition
gymctl learn --check                 # grade answer.txt
gymctl learn --demo                  # print the pack's worked example
gymctl learn --probe                 # test checkpoint.txt after a miss
```

`learn` picks the exercise and answer field from your evidence: an open
repetition first, then a due review, a field you missed, a field you have
not tried, and last a field you already passed. Among equals it prefers a
field whose `buildsOn` you have already passed. It prints the question, the
workspace and the capture path. Work there with the real tools, write only
the value to `answer.txt`, then run `gymctl learn --check`. The repetition
is graded and recorded exactly as [focused practice](FOCUS.md) is, so
`gymctl focus`, `gymctl lesson` and `gymctl learner` all see it. An empty
`answer.txt` is reported as nothing to grade and is not counted as a miss.
`--live` is for generated CSV activities only.

`gymctl lesson --plan` and `gymctl skills <track>` end with the skills to
teach next. The order is:

1. `resume`: a repetition is open.
2. `review`: a delayed review is due.
3. `repeat`: recent misses or a corrected answer.
4. `new`: not practised, and every prerequisite in the pack's skill catalog
   has a first-try pass. Catalog prerequisite order breaks ties.
5. `transfer`: passed in one exercise, untried in another.
6. `blocked`: a prerequisite that some exercise practises has no first-try
   pass yet.
7. `solid`: passed, nothing due.

Within a group, a skill named by a weak topic in `gymctl telemetry` (its
id, a leading part of it such as `bpf`, or its tool) comes first. A
prerequisite that no exercise offers for focused practice does not block;
the plan names it so you can quiz it instead.

- Press Enter to open Bash in the activity directory. This is a local shell
  with your normal permissions. Read the files in `artifacts/`, write just
  the requested value to `answer.txt`, then type `exit`. Gymctl checks a
  changed, nonempty answer and picks the next step.
- Type `d` at the menu for a worked example. Predict the output of each
  command before pressing Enter. Gymctl runs built-in `cat` and `awk`
  commands on fictional rental data in a separate Unix pseudo-terminal
  and shows the transcript. A solve after a demo counts as assisted.
  You'll get fresh data to try on your own.
- After a missed total, test the matching quantity on the same data.
  Change only `checkpoint.txt` and exit Bash, or press `p` to check an
  existing checkpoint. A miss queues more practice selecting rows.
  A match lets you concentrate on the arithmetic. Either way, finish
  the original answer before moving on.
- Type `q` or exit without changing either value to pause. Resume with
  `./gymctl --tasks-dir tasks learn --live`. A first-try pass schedules a
  review after 24 hours. Generated reviews change the delimiter and
  column order. Demos and checkpoints are unavailable during review.

For separate terminals, omit `--live` and work in the printed directory.
Use `learn --demo`, `learn --probe` or `learn --check` from the original
terminal, then `learn` to continue. These commands also support `--json`.
A missed submission returns a nonzero exit status.

### Optional coach

Add `--coach` when supplying a goal to send its text to your configured
coach, including during a preview. The coach can choose a supported skill,
a bakery, garden or printing dataset, a comma, pipe or space delimiter,
and 4 to 16 rows. Gymctl rejects invalid designs. It never interprets
the response as a shell command.

With `--live --coach` or `--check --coach`, after a regular miss the coach
receives the skill and retry count to choose a prediction prompt,
a checkpoint when available, or a demo suggestion. The prompt excludes
your files, commands and submitted answer. If that choice fails, gymctl
uses a local prompt. You decide when to run a demo.

The focus file beside your progress file stores the design, seeds,
workspace paths and practice evidence. It omits the original goal text.
Your shell history or coach provider may retain it. Practice directories
remain on disk. Guided practice shares the unscored lesson rules below.

## How the next step changes

The planner considers unlocked, non-scaffold [focus exercises](FOCUS.md)
in your loaded catalog. It prioritizes unfinished repetitions, due reviews,
missed fields, applying a skill in another exercise, recurring observations
and new baselines, in that order. Before working on a new or missed field,
it can isolate an earlier field that the author identified as a prerequisite.
For example, if the shipped weight is wrong, first check whether you can
count the right cartons. A later activity may ask for ticket receipts.

`learner --json` lists the contributing exercises for each skill, field
evidence, session counts and the next decision. Multiple fields in one
exercise count as a single setting. A first-try pass indicates that the
first submitted value was correct. Outside assistance cannot be ruled out.
Lessons share focus workspaces and never award full exercise credit,
change mastery, or advance a saved practice session. The active practice
session pins the learner file. Lessons and memory commands are unavailable
during exams.

## Remember selected sessions

```sh
./build/gymctl-ghostty --tasks-dir tasks cockpit venue-settlement --remember
./gymctl --tasks-dir tasks learner venue-settlement
./gymctl learner venue-settlement --forget
```

`--remember` enables the [observed Bash shell](COCKPIT.md) and saves counts
on normal exit. Plain `--observe` still forgets the session on exit. Each
learner file has its own SQLite database alongside it, for example
`progress.yaml.learner.db`. It holds the latest 20 nonempty summaries per
exercise. Each records the exercise, end time, submission count, nonzero
exits, nonzero filters, longest nonzero streak, returns to zero, checks,
hint unlocks and coaching requests. It contains no terminal text, answers,
chat, seeds or individual event times. Progress export excludes this database.
`--forget` clears the named exercise's summaries and preserves focus history
and scored progress.

Jerry looks at the latest five saved sessions per exercise. Two sessions
with at least two nonzero filter submissions each prompt a question about
expected matches. Two sessions with runs of three nonzero exits prompt a
prediction exercise. These are questions to test. A search with no matches
can be entirely correct. The question disappears when evidence leaves the
window or you clear the summaries.

## Teaching memory

```sh
./build/gymctl-ghostty --tasks-dir tasks cockpit shipping-audit --auto-coach --remember
./gymctl --tasks-dir tasks learner shipping-audit
```

With both flags, Jerry uses the latest ten saved sessions for **this
exercise and learner file** to choose prompts. For example, if asking
about empty matches repeatedly led to three more nonzero exits, Jerry
may ask you to predict one line of output instead.

The report separates filter submissions, other shell activity and
exercise checks. It counts how often Jerry showed each prompt, how many
outcomes were observed and how many were unresolved.

- A shell prompt gets a return to zero if one of the next three
  submissions exits zero. Three more nonzero exits count as a setback.
- A check prompt gets a higher score if more checks pass on the next
  submission with the same total. An equal or lower score is a setback.
- A demonstration counts once when you press Enter in it after an
  incomplete check. The next comparable check supplies its outcome.
  A queued background demo alone does not count. Starting a demo leaves
  a pending prompt unresolved.
- Muted, interrupted and unfinished prompts can remain unresolved.
  They never count as setbacks.

A prompt needs outcomes in at least two sessions to guide future choices.
Jerry favors approaches with at least twice as many positive outcomes as
setbacks, and tries alternatives when setbacks outnumber positive outcomes
by at least two to one. A relevant demo can be offered after stalled checks.
These are short-term associations. A zero exit alone proves neither that
you learned the technique nor that Jerry caused the change.

The database stores only fixed categories and counts for each intervention.
Reading an older database leaves it unchanged. The next save upgrades it.
Use `gymctl learner shipping-audit --forget` to clear both session and
teaching counts for that exercise. Omitting `--remember` keeps automatic
selection independent of saved outcomes.

## Agent access

`coach --evidence` and `cockpit --evidence` can include the current exercise's
recurring pattern and teaching outcomes in a coaching request. The existing cockpit coach can
also receive a live screen snapshot separately from this summary.

Start the stdio server with `gymctl mcp --learner` to add read-only
tools. Each accepts an optional `exercise` argument except `gym_skill_assess`,
which requires a `skill` name. The default server
leaves these tools disabled.
`gymctl mcp setup` prints registration commands with `--teach` and
`--learner` already set. The always-available tools are listed under
[AI tutors over MCP](../README.md#ai-tutors-over-mcp).

| Tool | Result |
|---|---|
| `gym_learner` | Field evidence, skill relationships, reflections and next step |
| `gym_history` | Saved session counts, newest first |
| `gym_skills` | Skill prerequisites and distinct exercise evidence |
| `gym_lesson` | Next step and rationale |
| `gym_skill_assess` | Evidence for one skill, including transfer and delayed reviews |
| `gym_intervention` | Teaching strategy for the next step |
| `gym_session_review` | Latest remembered counts, teaching outcomes, recurring pattern and next step |
| `gym_teaching_memory` | Prompt and demonstration outcomes by exercise |

### Managing guided practice

Use `gymctl mcp --teach` to let a connected agent plan what to teach and
manage unscored focused practice on any skill the installed packs teach. Add `--learner` separately to expose the reports above.
For the built-in cockpit coach, `cockpit --teach` enables both sets of
tools and [live agent hooks](COCKPIT.md#agent-hooks) together.

`gym_learning_plan` answers "what should this learner practise next". With
only a `track` it returns the same ordered skill plan as
`gymctl lesson --plan --track`: `next` is the skill to teach now, and each
skill carries its status, reason, prerequisites, unmet prerequisites, weak
topics, where to practise it, and the catalog's title, coach notes,
references and whether it has a demo. `gym_lesson` returns the plan too when
given a `track`. With a `skill`, `gym_learning_plan` previews that skill's
next repetition without saving anything.

```json
{"track":"gx-ia"}
{"skill":"tshark-fields"}
{"skill":"tshark-fields","exercise":"gx-ia-fields-pipeline-001","field":"top_dns_query"}
```

`gym_activity_create` takes the same arguments and starts or resumes the
repetition. For a pack skill it runs the exercise's generator for fresh
data and returns the `workspace`, the `questions` being practised, the
`captures` and other `files`, the skill's coach notes and, when it has a
worked example, how many steps it has. The demo's commands are not sent to the
agent: `gym_demo_run` shows them to the learner and records the repetition as
assisted, as `gymctl learn --demo` does.
The agent may name an `exercise` or `field`; otherwise the choice follows
the learner's evidence as `gymctl learn <skill>` does. With no `skill` it
starts the first skill of the plan. The response lists
`unmetPrerequisites` when the agent starts a skill early.

The two built-in CSV skills still take a design:

```json
{"skill":"weighted-totals","theme":"garden","layout":"comma","rows":7}
```

There the planner can start with a prerequisite or return a due review, and
`gymctl learn --live` continues in a separate terminal under the same
learner profile and exercise catalog. The cockpit keeps its original
exercise.

When working directly in the returned directory, ask the agent to check
a submission once. The following tools require the exact current
`workspace` from the activity response.

| Tool | Effect |
|---|---|
| `gym_activity_check` | Grade `answer.txt`, record per-skill evidence and return the next skill to teach. An empty answer returns `nothing-to-grade` and records nothing |
| `gym_activity_probe` | Check `checkpoint.txt` after a miss on a field that builds on another field of the same exercise |
| `gym_workspace_reset` | Recreate the activity in a new directory with a blank answer. A pack skill's generator runs again |

Reset leaves the old directory intact. Review status, retries and prior
assistance stay with the activity. Old paths no longer work for checks.
The tools never return answer keys or accept shell scripts. Guided
practice is unavailable during exams.

`gym_check` on a whole exercise goes through the same grading as
`gymctl check`: a pass completes the exercise, a failure is recorded in
telemetry and queues the missed fields for focused practice, and a check
with no answers or work files returns `nothingToGrade` and records nothing.

### Worked examples from a pack

A skill with a `demo` in the pack's catalog can be demonstrated. In a
cockpit started with `--agent-hooks`, the agent calls `gym_demo_run` with
the skill id, and the learner presses **F8**. Each step shows the author's
`say` text and the command, waits for Enter, then runs it against the demo
capture. The capture is copied to a private directory that `tcpdump` and
`tshark` can read and exported as `$DEMO_CAPTURE` and `$CAPTURE_FILE`; a
practice shell follows the last step. Only a skill id crosses from the
agent to the cockpit, and the cockpit accepts it only when gymctl or an
installed pack's catalog defines a demo for it. The commands always come
from that catalog. `gymctl learn --demo` prints the same steps and their
output without a cockpit, and marks the open repetition as assisted.

## Authoring

On a prompted, generated answer field, set `skill` to a shared technique
identifier. Using the same skill in two exercises allows transfer
practice. See the [shipping audit](../tasks/data-ops/shipping-audit/task.yaml)
and [venue settlement](../tasks/data-ops/venue-settlement/task.yaml).
Exercises that build their data with a generator command take part too,
field by field, once a field has a `skill`. See
[focused practice](FOCUS.md#authoring).

`buildsOn` orders the steps. It names either

- the key of an earlier field in the same exercise, or
- a skill id taught by any exercise in the pack, written in kebab case.

```yaml
fields:
  - key: ip_ttl
    skill: header-ip
    buildsOn: tshark-fields   # a skill taught by another exercise
    prompt: "IPv4 TTL (decimal)"
    type: int
    expect: {fromKey: ".ip_ttl"}
  - key: tcp_mss
    skill: header-tcp
    buildsOn: ip_ttl          # an earlier field of this exercise
    prompt: "TCP MSS option value (decimal)"
    type: int
    expect: {fromKey: ".tcp_mss"}
```

A field key takes precedence over a skill of the same name. Before a step
whose prerequisite skill has no first-try pass in any exercise, the planner
returns a `foundation` step in the first exercise that teaches that skill.
A pass anywhere satisfies it. A due review or an open repetition still
comes first. `gymctl lesson <exercise>` only sees that exercise, so a
prerequisite taught elsewhere is not enforced there.

`gymctl author verify <pack>` reports a `buildsOn` skill that no field in
the pack teaches. Verifying a single `task.yaml` skips that check.

`gymctl skills` lists these answer-field skills under its mastery table,
and `gymctl learner` and the `--learner` MCP tools report them per field.

### Skill catalog

A pack may describe its skills in `skills.yaml` at the pack root. Answer
fields, `spec.skills` and question banks refer to the ids. The catalog
supplies the prerequisite graph for the skill plan, and what a tutor sees
when it teaches a skill.

```yaml
skills:
  - id: bpf-tcpflags
    title: "TCP flag filters"
    description: "Select packets by TCP flags with tcp[tcpflags] and masks."
    tool: tcpdump
    prerequisites: [bpf-primitives, header-tcp]
    coachNotes: "Ask for the mask before the value."
    reference: ["man pcap-filter"]
    demo:
      capture: demos/flags.pcap        # relative to the pack root
      steps:
        - say: "SYN set, whatever else is set."
          command: "tcpdump -nn -r \"$DEMO_CAPTURE\" 'tcp[tcpflags] & tcp-syn != 0' | wc -l"
```

Only `id` is required. Ids are lower-case letters, digits and dashes.
Unknown keys are ignored. Demo commands run in Bash with the learner's
`PATH`, in a directory that holds a copy of the capture under `artifacts/`.

`gymctl author verify <pack>` checks the catalog: ids are well formed and
unique, every prerequisite exists, prerequisites form no cycle, every demo
has steps with commands and a capture that exists inside the pack, and
every `skill`, `spec.skills` entry, skill-valued `buildsOn` and question
`skill` in the pack is defined. A pack without `skills.yaml` is not
checked, and its skills are planned from `buildsOn` alone.
