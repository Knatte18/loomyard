---
verdict: APPROVED
---

The diff makes the change the amended board entry asks for, and no finding stands.

## Focus questions

- **`DraftBeamDescription`:** no outcome loses a description.
  The exclusive create refuses a file that stands before the call or appears while the entry and the commits are read.
  A failed write or close removes the partial file, and a failed removal is joined into the returned error.
  A directory or a dangling symlink at the path is refused with the same text, whose way forward, deleting it, clears it.
  A kill between the create and the close leaves a partial draft, as the old truncating write also did.
  The next draft is then refused with "or delete it to get a fresh draft", so nothing is stuck.
  `fsx.AtomicWriteBytes` renames over a standing file, so it cannot make this refusal.
  `internal/shedadapters/capgrant.go` already uses the same create, write and remove shape.
- **The gate mark:** the report's claim holds.
  `ReadGateMark` has one production reader, `leftToLeader`, called only from `preVerify`.
  A true answer there returns with `preVerified` at its zero value.
  `preVerifiedStands`, `preVerifiedAtTaskHead` and the shortcut in `checkGate` all need a set `preVerified.taskHead`.
  The run therefore lands on a gate under the lock, its own or a batch leader's.
  The mark counts only while its leader also holds the parent lock (`leaderTakesRun`),
  so a stale one costs at most a skipped pre-verify.
- **The report and the package doc:** they agree with the two changed entries.
  The report holds no count of the unfiled faults, and the cited `finalize_join.go:100-121` still points at the mark's write and removal.
  The preamble and the index entry name neither fault, and the board entry leaves the metadata to `runs-old-faults`.
  `internal/landingshed/doc.go` says only that the draft is a starting point and starts no agent, which is still true.
- **`TestDraftBeamDescription`:** both cases check that the call is refused and the text is kept.
  By reading, the meanwhile case fails on the old code: its check ran before `Commits` wrote the file, and `os.WriteFile` then replaced it.
  The old code was not run again in this review.
  The loop names its case in each failure and adds no subtest, so the package's test count does not rise.

Part 1 needs no code, as the record's added entry says: `31ce8104e` is an ancestor of `HEAD`, and `movedMergesBeforeFixer` is 2.

## Tests

`lym gate test` with no arguments passed: tier0 ran 13851 passing tests with none failed, and the tier0 and tier1 guards passed.
It gave two cost notices, for `boardengine/boardtest` and `selfreportcli`, packages the change does not touch.

## Rejected

- NIT from `lens:code-correctness`, `internal/landingshed/beamdescribe.go:129`: after a failed write, `os.Remove` could delete a description that another process renamed into place meanwhile.
  It needs a failed write and a concurrent replacement in the same instant, and the board entry says to add no new mechanism for a rare case.
