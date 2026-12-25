# Unified Adaptive Recommendations (`gymctl`)

`gymctl next`, `gymctl readiness`, and `gymctl practice` (alias `drill`) share one deterministic, pure ranking engine in `internal/learning`.

Given the same catalog, learner progress (`progress.yaml` or `.db`), optional telemetry profile, target scope, and timestamp, every command produces the same priority order and human-readable explanations.

## Shared Pipeline

All three entry points evaluate the learner through `learning.Evaluate(learning.Input)`:

1. **Scaffold filtering:** exercises with `implementationStatus: scaffold` are excluded by default and included only when `--include-scaffold` is passed.
2. **Target scope matching:** exercises are filtered to the active exam or track target (or all tracks when unset).
3. **Readiness aggregation:** per-domain and overall readiness metrics (`ready`, `rusty`, `learning`, `unseen`, `coldPassPct`, `readinessPct`, `overallReadinessPct`, `verdict`) are computed over all matched non-scaffold exercises—including locked exercises so exam readiness stays honest.
4. **Prerequisite lock gate:** any uncompleted, non-in-progress exercise with an unsatisfied entry in `spec.prerequisites` is placed in `Evaluation.Locked` (with its missing prerequisite list) and excluded from `Evaluation.Recommendations`.
5. **Adaptive ranking & explanations:** every unlocked exercise is scored from learner skill memory, prerequisite unlock value, domain weakness/weight, and optional telemetry signals, then sorted deterministically.

## Target Scope Precedence

`gymctl readiness <exam-or-track>` and `gymctl practice` resolve `<exam-or-track>` against exam definitions first (for example `cka`, `cks`, `gx-ia`, `gx-cs`, `sec503`), then exact track names.

`gymctl next` resolves its target in this order:

1. Explicit `--track <track-or-exam>`
   - Matches that exact track when catalog exercises use that track name (keeping any matching exam's domain model for scoring without pulling in other tracks).
   - Falls back to an exam definition when no literal track matches (for example `gymctl next --track cka`).
2. `--profile <name>` or the selected profile's `practice.target`
3. `practice.target` in `~/.gym/config.yaml`
4. All tracks (default when no target is configured)

In all-tracks mode, cross-track domain weakness is disabled so completing an exercise in one track does not unexpectedly jump to an unrelated track; curriculum progression continues cleanly while decayed (`rusty`) and `learning` skills still surface for review.

## Ranking Signals and Tiers

Unlocked exercises are scored into five base tiers derived from `progress.ReadinessAt` and `progress.Retrievability`:

| Tier | Readiness State | Base Score | Primary Signal |
|---|---:|---:|---|
| 1 | `rusty` | `400` | Overdue FSRS review; scaled by `1 - retrievability` (`+0..100`) and rusty-prerequisite foundation bonus (`+10` per dependent, cap `+20`) |
| 2 | `learning` | `300` | Skill gap diagnosed from learner history: in-progress (`+15`, or `+25` if last attempt failed), unresolved failure (`+15`), assisted pass with hints/coach (`+5`), or slow cold solve (`+0`) |
| 3 | `unseen` | `200` | New material; scaled by exam domain weakness (`+0..60`) and domain weight tie-bias (`+0..10`) |
| 4 | `learning`, awaiting repeat | `150` | One unassisted on-pace pass whose confirming repeat isn't due yet; scaled by `1 - retrievability` (`+0..40`). Not actionable until the review date, when it turns `rusty` |
| 5 | `exam-ready` | `100` | Maintenance review; scaled by `1 - retrievability` (`+0..80`) |

`exam-ready` needs two unassisted on-pace passes. See
[exercise readiness](EXAM.md#exercise-readiness).

### Additional Modifiers

- **Prerequisite unlock value (uncompleted exercises):**
  - `+20` per locked in-scope exercise immediately unlocked (sole missing prerequisite)
  - `+12` per locked in-scope exercise partially unblocked (one of multiple missing prerequisites)
  - `+8` per additional transitively reachable locked exercise downstream
  - Capped at `+45` so unlock value prioritizes foundations within a tier without overriding severely decayed `rusty` reviews.
  - Graph traversal tracks visited nodes, so cyclic or self-referential prerequisite declarations terminate safely.
  - Prerequisites outside the target track still lock their dependent exercise without leaking out-of-scope tracks into recommendations.
- **Telemetry signals (optional `~/.gym/telemetry.yaml`):**
  - Weak topics (`score < 55`): `+(60 - score) * 2.5`
  - Developing topics (`55 <= score < 75`): `+(75 - score) * 1.5`
  - Strong topics (`score >= 80`): `-35`
  - Slow-pace topics (`slowCount > 0`): `+45`
  - Candidate topic keys are sorted before evaluation so equal-score and equal-`slowCount` ties are deterministic.

### Deterministic Tie-Breaking

Priority is rounded to 4 decimal places (`math.Round(p*10000)/10000`). Ties break by canonical curriculum order:

```
(metadata.track, metadata.week, metadata.order, metadata.name)
```

Input catalog permutation has no effect on `Evaluation` or `NextDecision`.

## Explanations

Every `Recommendation` exposes both structured `Reasons []string` and a joined `Reason string` rendered in `gymctl next` (`why: ...` and `--json`), `gymctl readiness` (`table`, `markdown`, `json`), and `gymctl practice`:

- Decay: `rusty (38% retention · Troubleshooting)` or `rusty (38% retention · overdue for review)`
- Learning diagnostics: `in progress · last attempt failed`, `last attempt failed · needs passing solve`, `assisted solve (2 hints) · needs cold solve`, `slow cold solve (median 18m vs 10m target)`
- Prerequisites: `unlocks 03-etcd-restore`, `unlocks 03-mid (+1 downstream)`, `helps unlock target`, `prerequisite for child`
- Exam domains: `unseen · weak domain Storage (10%)`
- Telemetry: `weak rbac (30%) + slow`, `speed/polish dns (65%)`
- Maintenance: `maintenance review (88% retention)`

## `gymctl next` Decision Order

`learning.RecommendNext(input)` evaluates the same ranked list and chooses one action:

1. **`resume`** — highest-priority `in_progress` / `started` exercise (`Run: gymctl check <name>`).
2. **`start`** — top unlocked recommendation with readiness `rusty`, `learning`, or `unseen`, skipping any that is awaiting its scheduled repeat (`Run: gymctl start <name>`). Matches `readiness` and `practice` drill #1 whenever nothing is in progress.
3. **`all_complete`** — every in-scope exercise is `exam-ready` or awaiting its scheduled repeat, with none locked; prints completion confirmation plus an optional lowest-retention maintenance review command.
4. **`all_locked`** — no actionable unlocked exercises remain and one or more exercises are waiting on prerequisites; lists each locked exercise with `[needs: ...]`.
5. **`empty`** — no non-scaffold exercises match the requested target.

## Package API (`internal/learning`)

- `FilterScaffold(entries, includeScaffold)`
- `ResolveScope(target, entries, examDef, strictTrack)`
- `MatchesScope(ex, scope)` / `MatchesExamTrack(ex, def)` / `ClassifyDomain(ex, def)`
- `EstimatedMinutes(raw)` / `CompareCurriculumOrder(a, b)`
- `IsCompleted(pf, name)` / `IsInProgress(pf, name)` / `MissingPrerequisites(ex, pf)` / `IsLocked(ex, pf)`
- `NormalizeTopicKey(s)`
- `Evaluate(input) Evaluation`
- `RecommendNext(input) NextDecision`
