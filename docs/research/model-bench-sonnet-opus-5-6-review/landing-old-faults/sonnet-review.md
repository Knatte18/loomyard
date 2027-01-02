---
verdict: APPROVED
findings:
  - id: F1
    severity: LOW
    class: design
    location: internal/landingshed/beamdescribe.go:105
    summary: "With a description already standing, a failed read of the board entry or the commits is now reported instead of the \"already stands\" refusal, so its way forward cannot make the draft succeed."
    fix: "In DraftBeamDescription (internal/landingshed/beamdescribe.go), keep the O_EXCL create and put an early check back in front of deps.Entry(). Build the \"a description already stands at %s; way forward: ...\" error in one local closure. Return it under fail(\"check for an existing description\", ...) when os.Stat(deps.DescriptionPath) succeeds, and return any Stat error that is not fs.ErrNotExist under the same step, as the code before this change did. Use the same closure in the fs.ErrExist branch of the create."
    origin: lens:code-correctness
---

### [LOW] A standing description is refused only after the board and commit reads

**Location:** `internal/landingshed/beamdescribe.go:105-119`

**Issue:** The diff removes the `os.Stat` check at the top of `DraftBeamDescription`, so the only existence check is the exclusive create after `deps.Entry()` and `deps.Commits()`.
When `summary.md` stands and the board no longer holds the entry, the caller gets "restore the entry with \"lym board upsert\", then run \"lym beam describe <slug> --draft\" again" (`internal/beamcli/deps.go:582`).
Following it ends in the "already stands" refusal.
A failed commit read likewise gets "fix the cause it names" from `describeFailure` for a draft that cannot be made.
No data is lost, since the standing description is left as it is.

## Checks that raised nothing

- `lym gate test` over the diff scope passed: tier0 and its guard steps, with no failure.
  It ran no test of a higher tier beyond the guard steps.
- The gate mark line in `docs/research/bug-hunt-runs.md` holds.
  `leftToLeader` is the only caller of `ReadGateMark`, and a true answer only makes `preVerify` return before it gates.
  That leaves `preVerified` zero, so `checkGate` gates under the lock, or a holder's batch gate judges the run.
  Keeping the mark is what the parent's added entry allows.
- The report's metadata names neither of the two faults, and the entry leaves the rest of it to another task.
- The second case of `TestDraftBeamDescription` fails on the old code, which wrote over a description that appeared during `Commits`.
  The table has no `t.Run`; subtests would raise the package's counted tests, so this is not raised.
- A process killed during the write leaves a partial draft that refuses the next one, as the old `os.WriteFile` did,
  and the refusal says to delete it.
