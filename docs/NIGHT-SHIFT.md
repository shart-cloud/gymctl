# Gymctl Night Shift — autonomous evolution roadmap

Owner: the night-shift agent (scheduled automations). Human reviewer: you, in the morning.
Branch: `feat/night-shift` (never commit directly to `main`).
PR: see the latest PR whose head branch is `feat/night-shift`.

The night shift turns SEAMSWEEP into a roguelike survival game and grows the ACP
generative-UI surface. One run = one roadmap slice. Keep every pushed commit
playable and green.

## Run protocol (do this every wake-up, in order)

1. **Orient.** `git status` must be clean and on `feat/night-shift`. Read this file
   and `git log --oneline -8`. Do not redo a checked slice.
2. **Pick exactly one slice.** Take the first unchecked `NS-*` below. Do not
   start a second slice, however tempting. If all slices are checked, skip to
   *Morning briefing*.
3. **Implement it behind tests.** Read the slice's acceptance criteria. Add or
   update `_test.go` coverage in the same commit. Keep the game playable at every
   commit; no half-migrated state.
4. **Verify.** `gofmt -w` touched Go files, `go test ./...`, `go vet ./...`.
   If you touched `internal/termemu`/cockpit, also run the ghostty build:
   `PKG_CONFIG_PATH="$HOME/.local/lib/pkgconfig:$PKG_CONFIG_PATH" go build -tags ghostty ./cmd/gymctl`.
   If the demo tapes changed, record the affected tape via
   `PATH="$PWD/demos/fixtures:$PWD/build:$PATH" ./scripts/record-demos.sh <tape>`.
5. **Document.** Tick the slice checkbox with the date and commit sha. Append one
   line to *Run log*: slice, commit, what changed, test result. Update README or
   demo tapes only where the slice says so.
6. **Commit.** Conventional-ish imperative subject, scoped to the slice. One
   commit per run (plus a docs-tick amend is fine).
7. **Push.** Shell `git push` is blocked by policy. Use the T3
   `pull_request_create` tool with base `main`; it pushes the current branch and
   opens or updates the `feat/night-shift` PR. Never force-push, never merge.
8. **Stop.** Leave the tree clean. If tests cannot be made green, revert the
   slice (`git restore`/`git checkout -- .` and drop new files), note the blocker
   in *Run log*, and do not push a red slice.

### Hard guardrails

- No proprietary course content, exam dumps, or answer keys in code, tests,
  demos, README, or telemetry. Generated packets only.
- Telemetry must never record raw user answers or raw decoded values. Record
  pass/fail, topic/tag, timing, and counts only.
- The coach UI stays spoiler-safe: it may explain, hint, and visualize, but must
  not reveal the expected field value or final answer.
- Keep the pure-Go build and the `-tags ghostty` build working.
- Do not touch `main`, do not bump unrelated dependencies, do not reformat files
  outside the slice.
- If a wake-up has no safe slice (blocked, unclear, or the tree is dirty from a
  previous run), write the reason in *Run log* and stop instead of guessing.

## Survival game direction

SEAMSWEEP is now a **roguelike packet-survival run**, not a checklist:

- A packet is a hostile frame. It has a **BREACH timer** and **decay clock**.
- Carve every header seam clean before the timer fires: **no damage**.
- Wrong seams, wrong field answers, decay garbage, and breach expiry cost **HULL**.
- HULL 0 ends the run. Clean packets raise level and speed up both clocks.
- Later slices add drafted relics, threat archetypes, and field-extraction combat.

## Roadmap

- [x] **NS-1 — Survival foundation.** (2026-12-14, this branch)
  Hull/max-hull replaces the old 3-life integrity; HULL and BREACH HUD segments;
  breach timer damages uncarved packets; wrong seams/audits/fields/decay all deal
  scaled damage; clean carve takes zero damage; run summary carries hull, damage,
  and breach counts; tests for breach, clean carve, and wrong-field damage.
- [ ] **NS-2 — Relic draft between packets.**
  After every 2 clean packets (starting after packet 2), open a seeded 1-of-3
  relic draft overlay before the next packet. Implement at least: Reinforced Hull
  (+25 max hull, heal 25), Checksum Insurance (negates the next hull hit),
  Deep Read (+40% breach time), Slow Decay (+50% decay time), Field Siphon
  (correct field heals 4), Combo Capacitor (combo floor 3). Keys 1/2/3 or
  arrows+Enter pick; `s` skips for +250 score. Relics live for the run only.
  HUD shows owned relics; pause/summary lists them; telemetry records relic IDs
  (not answers). Tests: deterministic offer set per seed, pick applies effect,
  insurance consumes one hit, timers respect modifiers, restart clears relics.
- [ ] **NS-3 — Threat archetypes.**
  Each generated packet gets one seeded threat with a badge and modifiers:
  Frag Storm (faster breach, smaller hits), VLAN Tunnel (extra decay, slower
  breach), TCP Option Mimic (field mistakes hit harder), ICMP Flood (decay
  cadence doubles, breach damage lower). Threat appears in intro-free HUD,
  pause modal, and run summary; telemetry note includes threat ID only. Tests:
  deterministic per seed, modifiers applied, summary carries threat.
- [ ] **NS-4 — Field extraction combat.**
  Correctly decoding a field is an attack: it adds +3s to the breach timer (cap
  at the packet's base timer) and grants score; a perfect field sweep cancels the
  next breach entirely. Wrong field keeps hull damage. Show a small `EXTRACT`
  cue on success. Balance so field quiz is a real risk/reward alternative to
  seismic seam locking. Tests for timer extension, cap, perfect-sweep cancel,
  and no effect after the packet is clean.
- [ ] **NS-5 — Generative UI swarm I (new component kinds).**
  Extend `internal/gymui` + `gym_ui` MCP schema + `internal/coachui` with
  `table`, `timeline`, and `sparkline` kinds (items reuse `Item`; timeline uses
  `state` dots; sparkline uses `Percent` samples via items value or a new bounded
  `series`). Validate bounds, normalize tones, render in the deck, screenshot a
  demo fixture, add unit tests for parse/validate/render, and document in
  README. Keep everything spoiler-safe.
- [ ] **NS-6 — Generative UI swarm II (ACP event richness).**
  Map more ACP/session-update signals into the coach deck: tool diffs rendered as
  compact diff cards, permission/notice banners, plan progress with counts, and
  usage/cost meters refreshed from `session/update`. Extend the Claude Code
  stream-json fixture with a diff + notice + usage sequence and cover the parser
  with tests. No raw answer values in any event.
- [ ] **NS-7 — Cross-surface survival hooks.**
  Make the survival loop visible outside the game: `gymctl hex` emits structured
  terminal effects on run start, breach, and run end using `internal/ttyfx`
  (OSC 9;4 progress + notifications; no per-keystroke spam), and the run summary
  prints a compact HULL/damage/threat line. Add a demo tape that shows a breach
  and a clean carve. Tests for the emit helper and summary line.
- [ ] **NS-8 — Morning polish & briefing.**
  Final pass: help/intro copy matches the survival loop, README section for the
  roguelike mode, `demos/` GIFs recorded for relic draft + survival run, full
  test/vet/ghostty build, then write the *Morning briefing* below with the exact
  play command and a 5-bullet changelog. Do not start new features.

## Morning briefing

_Filled by NS-8 or the first run that finds the roadmap complete._

## Run log

- 2026-12-14 — NS-1 survival foundation implemented and tested (hull, breach
  timer, scaled damage, clean-carve immunity, HUD, summary). Local
  `go test ./...` green. Pushed on `feat/night-shift`.
