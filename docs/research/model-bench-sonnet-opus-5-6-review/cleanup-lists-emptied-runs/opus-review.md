---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: consistency
    origin: "lens:code-affected-set"
    location: docs/research/bug-hunt-2027-01/grows-without-end.md:8
    summary: "The diff fixes one of the seven faults this study filed, but the study's preamble and its index entry in docs/research/README.md still say that nothing has acted on the study."
    fix: "In docs/research/bug-hunt-2027-01/grows-without-end.md, replace the text of the preamble's `outcome` (line 9, now \"open; nothing has yet acted on the study.\") with \"open; `cleanup-lists-emptied-runs` is fixed; the other six filed faults are not yet acted on.\" In docs/research/README.md, replace line 112, the outcome line below the grows-without-end entry, with \"  Outcome: open; `cleanup-lists-emptied-runs` is fixed; the other six filed faults are not yet acted on.\" Keep `status: open`, and leave the rest of the report, its fault table and figures included, as it is. If a parent merge has already changed either outcome, add this slug to the fixed ones and lower the count of the others instead."
---

The change does what the board entry asks.
`emptyScratch` reports whether the scratch held a file to remove, and `cleanupSlug` lists a slug under `emptied` only then, for done and cancelled runs and for orphans.
The lock files stay, as the entry says they must.
One finding stands, on a document the fix makes stale.

`lym gate test` ran once over the diff's scope and passed: 3984 `tier0` tests passed with 103 skipped and none failed, and the guard tests of `tier0` (190) and `tier1` (2) passed.
The call ran no other `tier1` test, so `pairflow_integration_test.go`, which asserts the dry run's `emptied` list, was checked by reading only.
Its scratch holds the ordinary file `last-commit`, so its expectation still holds.

### [MEDIUM] The study that filed this fault still says nothing has acted on it

**Location:** `docs/research/bug-hunt-2027-01/grows-without-end.md:8`, with its index entry at `docs/research/README.md:112`

**Issue:** The study's table of filed faults names `cleanup-lists-emptied-runs` at line 33, and this diff fixes that fault.
`docs/research/README.md`, under "When a study is finished", says: "A landing that carries out a part updates the preamble and the index entry to say what is left, and leaves the rest of the report as it was."
The diff changes neither, so both would land saying "open; nothing has yet acted on the study."
The index entries of the Python and TypeScript hunts show the form such an update takes.
The other six filed faults are not done on the board, so the study stays `open`.

## Focus answers

- **The candidate path of `cleanupSlug`: not a defect.**
  - A scan error on a dry run puts the slug in `Removed` and `Skipped`. With `--apply` the removal meets the same error and reports the same two, through the `scratchEmptyError` branch.
  - A failed records removal gives one skip and nothing else. A commit error returns before any entry is added and stops the pass.
  - An emptying error gives `Removed` and `Skipped`, never `Emptied`.
  - A file that can be read but not removed is listed by the dry run and skipped by `--apply`. A pass that only reads cannot see that, and the old code behaved the same.
- **`emptyScratch` with `apply` true and false: not a defect.**
  - An absent directory gives `false` and no error in both modes.
  - A scratch with only empty subdirectories gives `false` in both; `--apply` removes those directories without listing the slug, which fits the entry's rule about files.
  - After a partial failure `holdsFiles` may be either value, and every caller checks the error first.
  - The doc comment agrees with all of this.
- **Descriptions of the list outside the diff: not a defect.** The help of both commands, the package docs and the batten segment of `lym cleanup` never say that every scratch reached is listed.
- **The locks-only fixtures: they would fail without the change.** The old code appended the slug on both paths and in both modes. The test compares the `--apply` list with a literal, and the dry run's list with that of `--apply`.

## Rejected

- With `--apply`, a scan that fails before a removal that then succeeds would report the scratch as skipped although it was emptied (considered by code-correctness, not raised): it needs a read error that clears between two consecutive walks under the slug's locks, and no input was found that causes it.
