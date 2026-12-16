# Declarative seeded variants

Local exercises can generate seeded learner artifacts and a matching private
answer key offline in pure YAML, with no shell scripts or external tools
required.

Existing external command generators (`spec.generator.command`) continue to work
unchanged. Use `command` mode when you need binary artifacts (for example,
packet captures or compiled files) and `declarative` mode when your exercise
needs seeded text, CSV, JSON, config, or log files.

## Exercise YAML schema

Configure `spec.generator.variants` on any `local` exercise. Setting
`mode: declarative` is optional when `variants` is present; `command` and
`variants` are mutually exclusive.

```yaml
spec:
  environment:
    type: local
  generator:
    mode: declarative
    variants:
      choices:
        - name: target_region
          values: ["north", "south", "east", "west"]
        - name: featured_regions
          count: 2
          values: ["north", "south", "east", "west"]
        - name: unit_price
          range:
            min: 15
            max: 35
            step: 5
      artifacts:
        - path: "brief.txt"
          template: |
            Batch ID: {{ .seed }}
            Target Region: {{ .choices.target_region }}
            Featured Regions: {{ join .choices.featured_regions ", " }}
      answerKey:
        target_region: "{{ .choices.target_region }}"
        featured_regions:
          - "{{ index .choices.featured_regions 0 }}"
          - "{{ index .choices.featured_regions 1 }}"
  answers:
    file: answer.txt
    format: kv
    fields:
      - key: target_region
        type: string
        expect:
          fromKey: ".target_region"
      - key: featured_regions
        type: set
        expect:
          fromKey: ".featured_regions"
```

### Choices (`variants.choices`)

Each entry must have a unique identifier `name` matching
`^[A-Za-z_][A-Za-z0-9_]*$` and exactly one source:

- `values`: non-empty list of non-null YAML values (strings, numbers, booleans,
  arrays, or structured objects).
- `range`: inclusive stepped integer range `{min, max, step}` where
  `min <= max` and `step >= 1` (defaults to `1`).

Optional `count` (`>= 1`) samples `count` distinct items without replacement
and returns a slice. A `count` larger than the available options (or above the
safety cap of `10000`) is rejected during validation.

### Learner artifacts (`variants.artifacts`)

Each artifact writes one file under the learner workspace `artifacts/`
directory and specifies:

- `path`: relative forward-slash path (may include Go template expressions).
- Exactly one of:
  - `template`: inline Go `text/template` string.
  - `templateFile`: relative path to a template file inside the exercise task
    directory.

### Private answer key (`variants.answerKey`)

Optional nested YAML object rendered recursively into JSON and stored privately
at `~/.gym/state/<exercise>/answer-key.json` with mode `0600` — outside the
learner workspace. Existing `spec.answers` fields grade against it using
`expect.fromKey` jq expressions.

## Template context and helpers

Templates run with `missingkey=error`, so typos fail loudly instead of
rendering `<no value>`.

| Variable | Available in `artifacts` | Available in `answerKey` | Description |
|---|---|---|---|
| `.seed` | yes | yes | Active positive `int64` seed. |
| `.choices` | yes | yes | Map of resolved choice names to values. |
| `.exercise` | yes | yes | Exercise `metadata.name`. |
| `.artifacts` | no | yes | Map of rendered artifact relative paths to file contents. |

Artifact templates cannot access `.answerKey`.

Built-in pure template functions:

- Arithmetic: `add`, `sub`, `mul`, `div`, `mod`, `sum`, `min`, `max`, `round`
- Lists: `join`, `sortStrings` (plus Go template `index`, `len`, `range`)
- Strings and hashing: `upper`, `lower`, `trim`, `replace`, `sha256`

## Reproducibility

Each choice derives its own deterministic ChaCha8 PRNG stream from
`(exerciseName, seed, choiceName)` via SHA-256. For a given exercise and seed:

- Re-running generation produces byte-for-byte identical learner artifacts and
  private `answer-key.json`.
- Choice selection does not depend on Go map iteration order or the order of
  other choices.
- Whole-number YAML floats are normalized to integers so large numbers never
  render in scientific notation.

## Safety guarantees

- **Invalid choices:** empty/duplicate names, null values, inverted ranges,
  non-positive steps, and `count` exceeding available options fail validation.
- **Path confinement:** artifact paths and `templateFile` paths reject absolute
  paths, drive prefixes, backslashes, NUL bytes, trailing slashes, and `..`
  traversal. `templateFile` also resolves symlinks to keep reads inside the
  task directory, and artifact writes refuse to traverse or overwrite symlinks.
- **Output collisions:** duplicate paths (normalized case-insensitively) and
  file-vs-directory prefix collisions (such as `reports` and `reports/q1.csv`)
  are rejected both statically and after template rendering.
- **Private answer isolation:** learner artifacts cannot use reserved
  answer-key filenames (`*answer-key*`, `*answer_key*`, `*.key.json`,
  `*.key.yaml`, `*.key.yml`), rendered artifacts are staged before replacing
  workspace files, and the private answer key is written atomically with mode
  `0600` under `~/.gym/state/<exercise>/`.

## Worked example

![Reading a seeded quarterly ledger and calculating the requested region’s total before grading.](media/sales.webp)

From the repository root, reproduce the recording with the same seed.

```bash
variants="$PWD/examples/variants"
gymctl --tasks-dir "$variants" start quarterly-sales-summary --seed 4242
cd ~/.gym/workdir/quarterly-sales-summary
cat artifacts/brief.txt artifacts/sales.csv
awk -F, '/^east,/ {n += $3} END {print n}' artifacts/sales.csv
gymctl --tasks-dir "$variants" grade --form
```

For this seed, the brief asks for east. The two rows contribute 230 and 150
units, so the regional total is 380. Revenue uses **all** rows. Multiply units
by unit price on each row before adding them. With another seed, read the
brief again before choosing which region to total.

See `examples/variants/quarterly-sales-summary/task.yaml` for a standalone data
aggregation exercise using `values`, `count`, stepped `range` choices,
templated CSV and brief artifacts, nested `answerKey` expressions, and full
`spec.answers` grading (`string`, `choice`, `int`, `number` with tolerance, and `set`).

The `target_units` question uses [generated choices](AUTHORING.md#generated-choices).
It draws distractors from the other regions’ totals. When totals tie, gymctl
fills the remaining slots with nearby numbers. When the options are visible, enter the letter or the total.
With [adaptive difficulty](PRACTICE.md#adaptive-difficulty), learners who
have demonstrated data aggregation enter the total without seeing options.
Resuming keeps the same options. Starting with a different seed rebuilds them
from the new ledger.
