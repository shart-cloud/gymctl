# Arcade

The arcade holds offline hex-packet drills. You don't need an exercise catalog,
a network or a coach.

```bash
gymctl arcade                    # SEAMSWEEP (same as `gymctl hex`)
gymctl arcade fields             # Field Quiz: decode header fields by hand
gymctl arcade hex capture.pcap   # dissect a real capture
gymctl arcade list               # available activities
gymctl arcade progress           # bests, accuracy, trend and recent runs
gymctl arcade progress --activity fields --limit 5
gymctl arcade progress --json
```

`gymctl hex` still works and records the same way.

## Your first packet

```bash
gymctl hex --topic ipv6 --seed 1
```

![Locking the first boundary in SEAMSWEEP and inspecting the packet in the Field Atlas.](media/seamsweep.webp)

1. Press Space at the title screen. Read the offsets along the hex grid.
2. In this frame the two six-byte Ethernet addresses and two-byte EtherType
   occupy the first 14 bytes. Move right with `l` or the arrow key to offset
   `0x0e`, the first byte of the IPv6 header. Press `s` to lock the seam.
3. Move the falling piece with `a` or `d`, rotate with `w` and drop with `e`.
4. Press `f` for the Field Atlas. Move down with `j` to compare decoded fields
   with their bytes. Press Esc to return to the grid or try `v` for a quiz.

Watch the breach timer and hull meter. A wrong lock costs hull, so use `H`
for a hint if you lose track of the next boundary. Press `q` to leave the game.

## What is recorded

Each finished run is saved with your learner history: score, packets cleared,
level, best combo, seam and field counts, hints, hull damage and elapsed time.
Answers and decoded packet values are not stored. If you quit before doing
anything, nothing is recorded.

- With YAML history (the default), runs go to `~/.gym/arcade.yaml`.
- With SQLite history (`gymctl setup --sqlite`), runs go to the `arcade_runs`
  table of your learner database. Runs already in `arcade.yaml` are copied in
  by `setup --sqlite` and again on the next recorded run, so none are lost;
  `arcade.yaml` itself is left unchanged as a backup.

Runs also write the same topic events to `~/.gym/telemetry.yaml` that SEAMSWEEP
always has, so weak topics like `ipv6` or `fragmentation` still steer adaptive
packets and recommendations.

## What it does not affect

Arcade results never count as exercise passes and never change readiness
percentages. In SQLite they sit in their own table, which learner history never
reads. `progress --json` states this with `countsTowardExercises: false`
and `countsTowardReadiness: false`.

## Progress

- **Bests**: highest score, packets, combo and level. A legacy `~/.gym/hex_best`
  still counts and is marked `[hex_best]`.
- **Accuracy**: seams locked out of seams attempted, and fields correct out of
  fields answered. With no attempts it shows `n/a`, never 0%.
- **Trend**: your newest runs against the same number of runs just before them,
  up to 5 in each group. It shows average score and accuracy before → after.
  It appears once there are at least 2 runs.
- **Recent**: the latest runs, newest first.

Runs recorded only in older telemetry are included once. A run that is in both
your saved runs and telemetry is not counted twice.

A strict exam locks the arcade until `gymctl exam submit`.

The home dashboard offers **Arcade warm-up** with your best score and last play
date.
