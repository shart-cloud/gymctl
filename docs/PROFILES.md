# Profiles and named coaches

Profiles hold your practice defaults. Named coaches hold a coach backend and
personal instructions. Both are plain YAML files in `~/.gym`. Names use
lowercase letters, digits, `-` and `_`, and must match the file name.

## Profiles

Store profiles at `~/.gym/profiles/<name>.yaml`:

```yaml
# ~/.gym/profiles/night.yaml
description: Short weeknight sessions
practice:
  target: gx-ia      # track or exam
  minutes: 25
  cockpit: true
agent: terse         # optional: a named coach from ~/.gym/agents
```

Every field is optional. A field you leave out falls back to `config.yaml`.

```bash
gymctl profile list            # * marks the selected profile; invalid files are flagged
gymctl profile use night       # select it (saved as `profile:` in config.yaml)
gymctl profile show            # effective preferences and where each one came from
gymctl profile show quick      # preview another profile without selecting it
gymctl profile use --clear     # go back to config.yaml only
gymctl practice --profile quick  # use a profile for one run
```

## Named coaches

Store coaches at `~/.gym/agents/<name>.yaml`:

```yaml
# ~/.gym/agents/terse.yaml
description: Short, blunt nudges
backend: claude      # auto | claude | gemini | claude-acp | codex-acp | codex | custom
model: ""            # optional
customCommand: []    # required only for backend: custom
instructions: |
  Keep replies under 60 words. Prefer one question over several.
```

`backend`, `model` and `customCommand` fall back to the `agent:` block in
`config.yaml` when they're left out. `instructions` are added after the
built-in coaching rules. They can change the coach's style, but they never
lift the no-spoiler rules or exam restrictions. Instructions are limited to
4000 characters.

```bash
gymctl agent list              # * marks the selected coach
gymctl agent use terse         # select it (saved as `coach:` in config.yaml)
gymctl agent show              # effective coach, backend and instructions
gymctl agent use --clear       # go back to the config.yaml agent block
gymctl coach --as terse "..."  # use a coach for one question
gymctl coach --as terse        # or for one interactive session
gymctl cockpit --as terse      # use a coach for one cockpit session
```

## Precedence

Practice settings (target, minutes, cockpit):

1. Arguments and flags (`gymctl practice 10m cks --cockpit`)
2. The profile from `--profile`, or else the selected profile
3. `practice:` in `config.yaml`
4. Defaults: 20 minutes, the current exercise’s track (then Docker fundamentals,
   Kubernetes fundamentals, or the first available track), and the cockpit when the
   build has the embedded terminal (`make build-ghostty`), else the shell

Coach settings:

1. `--agent` and `--model` on `gymctl coach` (backend and model only)
2. `--as <coach>`
3. The profile's `agent:`
4. The selected coach (`gymctl agent use`)
5. The `agent:` block in `config.yaml`
6. Default backend `auto`

## Live edits

`gymctl coach` (plain and interactive) and the cockpit read profiles and
coaches again before each question, so you can edit them during a session.
A reply that's already running keeps the coach it started with. When an edit
changes the coach, the next question says which coach it's now using.

`--agent` and `--model` on `gymctl coach` stay in force for the whole
session; edits change only the rest (the coach's instructions, for example).
`--as` and `--profile` keep pointing at the same files, which are read again
each time.

If an edit leaves a file invalid, or names a backend that isn't on your
`PATH`, you get a warning on that question and the last coach that loaded
correctly answers it. The plain loop prints the warning; the interactive
deck and the cockpit show it on the turn, and the deck header reads
`⚠ last valid coach` until a question loads correctly again. Fix the file
and ask again: the next question says the settings are valid again. If
nothing has loaded correctly yet, `gymctl coach` stops with the error, and
`gymctl cockpit --as` or `--profile` refuses to start.

Strict exams lock the coach until `gymctl exam submit`, whatever the profile
or coach says. The lock is checked before every question, so an exam that
starts during a session takes effect on the next question.

## Practice sessions

If an unfinished practice session's current exercise is the one you're
coaching (the active exercise, `--exercise`, or the cockpit's exercise), the
coach uses that session's profile and learner file. `--profile` with a
different name is refused until you finish or end the session. Other
exercises use your usual settings.

## Evidence from your attempts

`gymctl coach --evidence` and `gymctl cockpit --evidence` give the coach a
short summary of your last 5 attempts at the exercise you're on, read again
before each question. It contains only counts, times and assistance:
attempts, passes, cold solves, how long the last attempt took and its check
count, your fastest pass, hints used, and the highest coach tier. It never
includes answers, answer keys, seeds, exam IDs, other exercises, or earlier
coach conversations. It's off unless you pass the flag.

## Existing configs

Existing `config.yaml` files work unchanged. `agent.backend`, `agent.model`,
`agent.customCommand` and `gymctl coach use <backend>` behave as before when
no profile or named coach is selected. `drill` is still an alias for
`practice`.
