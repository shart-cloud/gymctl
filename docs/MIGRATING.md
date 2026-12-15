# Migrating to gymctl 2.0

You don't need to do anything. 2.0 reads 1.x data as it is, and every 1.x
command still works. New features are opt-in.

To try the new setup on existing data:

```bash
gymctl setup            # creates a "daily" profile from your current track
gymctl setup --sqlite   # optional: move learner history to SQLite
gymctl                  # open the dashboard
```

## What changes when you upgrade

| Before (1.x) | Now (2.0) |
|---|---|
| `gymctl` with no command prints help | In a terminal it opens the [home dashboard](HOME.md). Piped or scripted, it still prints help. |
| A missing catalog asked to "download" and then printed a `git clone` line | It explains where gymctl looks and suggests `gymctl setup --pack` |
| `practice` with no target used the first catalog track | It uses the track of your current exercise, then Docker fundamentals, Kubernetes fundamentals, or the first available track |
| `coach` read its settings once, at launch | It re-reads your profile and coach before each question. A strict exam started mid-session blocks the next question. |
| `gymctl hex` kept only a best score in `~/.gym/hex_best` | Each run is also saved: to `~/.gym/arcade.yaml`, or to your SQLite learner database if you use one. `hex_best` is still read and updated. |

## Your data

| File | 2.0 behavior |
|---|---|
| `~/.gym/progress.yaml` | Still the default learner history. Read and written as before. |
| `~/.gym/config.yaml` | Existing keys are unchanged. New optional keys: `practice`, `profile`, `coach`, `learnerState`. |
| `~/.gym/telemetry.yaml` | Unchanged. Arcade runs also add events here, as SEAMSWEEP always has. |
| `~/.gym/packs.yaml`, `current`, `workdir/` | Unchanged. |
| `~/.gym/hex_best` | Still read and updated. |
| `~/.gym/profiles/`, `~/.gym/agents/` | New, created only when you add a profile or coach. |
| `~/.gym/practice/` | New: saved practice sessions and their history. |
| `~/.gym/arcade.yaml` | New: arcade runs with YAML history. With SQLite they go to the database, and this file is kept as a backup. |
| `~/.gym/progress.db` | New, created only by `gymctl setup --sqlite`. |

Viewing commands such as `home`, `review`, `next`, `progress` and
`readiness` don't write learner files. Viewing an older SQLite file never
upgrades its schema; only commands that record progress do.

## Moving history to SQLite

`gymctl setup --sqlite` imports `progress.yaml` into `~/.gym/progress.db` and
sets `learnerState` in `config.yaml`. The YAML file is not changed, so it stays
as a backup. To go back, remove `learnerState` from `config.yaml`. To keep
anything you recorded in SQLite, first run
`gymctl progress export ~/.gym/snapshot.yaml` and use that file.
See [learner state](LEARNER-STATE.md).

## New in 2.0

- [Home dashboard](HOME.md): one next step, your readiness and time budget
- [Profiles and live-reloading coaches](PROFILES.md)
- [Saved practice sessions](PRACTICE.md), `gymctl resume`, and [session reviews](REVIEW.md)
- [Adaptive recommendations](RECOMMENDATIONS.md) shared by `next`, `practice` and `readiness`
- [Writing your own packs](AUTHORING.md) and [seeded exercise variants](VARIANTS.md)
- [Arcade progress](ARCADE.md) with bests, accuracy and trend
- `gymctl setup` for first runs
