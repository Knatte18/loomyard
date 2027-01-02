---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    origin: lens:code-affected-set
    location: internal/shuttleengine/rundir.go#findRunByStrand
    summary: "A folder with neither marker nor run.json is now kept for good, yet findRunByStrand still counts it as a run directory that could not be read, so a guid with no record never yields ErrNoRunRecord under that root."
    fix: "In the loop of findRunByStrand in internal/shuttleengine/rundir.go, keep counting a directory whose loadRunState returns an error. When found is false with no error, count it only if madeForRun(runDir) is true, and otherwise skip it uncounted. madeForRun is in the same package. A run directory with a marker and no run.json then still counts, and so does an undecodable run.json, marked or not, which run_test.go pins in the case `an unreadable run record beside a live strand is never driven pane-only`. Extend the doc comments of findRunByStrand and ErrNoRunRecord to say that a directory nothing shows to be made for a run is skipped without counting as unreadable. Unverified: that no other test expects an unmarked directory without a run.json to be counted; the gate run after the fix shows it."
  - id: F2
    severity: MEDIUM
    class: consistency
    origin: lens:code-affected-set
    location: docs/research/tent-files-lym-acts-on.md:8
    summary: "The diff fixes the shuttle.run_dir fault this study reports, but the study's preamble and its index entry still say that nothing has acted on the study."
    fix: "In docs/research/tent-files-lym-acts-on.md, keep `status: open` and rewrite the preamble's `outcome` to open with `open;` and say that the orphan sweep no longer removes folders no run made (run-dir-sweep-anywhere), and that the study's other proposed changes are left. Change the Outcome of the tent-files-lym-acts-on entry in docs/research/README.md the same way; it may be shorter and must open with `open;`. Leave the body of the report as it is. Unverified: whether another landing has carried out one of the other proposals, since only the outcome text was read."
  - id: F3
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/shuttleengine/run.go:752
    summary: "The failed-start cleanups in launch still call os.RemoveAll, so a removal that fails after the marker is unlinked leaves a remainder that reads as foreign and that no sweep ever clears."
    fix: "In Runner.launch in internal/shuttleengine/run.go, replace `_ = os.RemoveAll(runDir)` with `_ = removeRunDir(runDir)` at all five sites, now lines 674, 679, 697, 707 and 752. removeRunDir is in the same package and marks what is left of a partial removal. Check whether run.go still uses the os import afterwards. Leave the os.RemoveAll in createRunDir, which runs when writing the marker has itself just failed."
  - id: F4
    severity: NIT
    class: consistency
    origin: lens:code-correctness
    location: internal/shuttleengine/rundir.go:335
    summary: "The comment in madeForRun says a foreign directory with no record must not get a lock file, but the other scans of the same root call loadRunState on every directory and create one there."
    fix: "Reword the comment above the os.Lstat check in madeForRun to claim only what the check does, such as: `Loading a record creates its lock file, so a directory with no record is judged without loading one.` Change no code."
---

# Code review, round 1

The diff makes the change the board entry asks for.
The sweep removes a directory only when its marker, or its own run record with a strand guid, names the directory itself.
The foreign folders in `TestSweepOrphans_AgeGuardAndLiveGuid` survive a sweep, and the comment on `run_dir` says which values the key accepts.
Taking the entry's first alternative, and so still allowing an absolute root, is within the entry.

`lym gate test` was run once with no package, tier or gate, and it passed:
tier0 had 23437 passed, 0 failed and 395 skipped, and the guard runs of tier0 (97) and tier1 (2) all passed.
No other tier1 test ran, and no higher tier.
The effects named in F1 and F3 are read from the code and were not provoked.

### [MEDIUM] Kept folders make every lookup of a recordless strand read as damaged

**Location:** `internal/shuttleengine/rundir.go`, `findRunByStrand`
**Issue:** The loop counts every directory with no `run.json` as unreadable, and any count above zero turns the miss into a plain error in place of `ErrNoRunRecord`.
Before this change the sweep cleared such a directory once it was old, so the state ended by itself.
Now a foreign folder, or an unmarked run directory from before the change with no `run.json`, stays for good.
`Send` and `interruptEngine` then refuse a live strand that has no run record, `strandSessionID` returns an error in place of the strand's own session, and `RecordInterruptedStop` fails in place of returning nil.
The message also tells the operator that a foreign folder may be the damaged record of a live run.

### [MEDIUM] The study that reported the fault still says nothing acted on it

**Location:** `docs/research/tent-files-lym-acts-on.md:8`, and its entry in `docs/research/README.md`
**Issue:** `docs/research/README.md` says that a landing that carries out a part of a study "updates the preamble and the index entry to say what is left".
The study describes this fault and lists a change for it, and the board entry names the study as its context.
Both outcomes still read "open; nothing has yet acted on the study."

### [LOW] Failed-start cleanups can leave a remainder no sweep clears

**Location:** `internal/shuttleengine/run.go:752`, also 674, 679, 697 and 707
**Issue:** `removeRunDir` exists because a partial removal can take the marker with it, and `finalize` and the sweep use it.
The five cleanups in `launch` do not.
None of these paths has a `run.json` to fall back on, so what a failed removal leaves there reads as foreign and is kept for good.
Before the change the sweep removed it once it was old.

### [NIT] The lock-file comment claims more than the check gives

**Location:** `internal/shuttleengine/rundir.go:335`
**Issue:** `findRunByStrand`, `collectAttachCandidates` and other scans call `loadRunState` on every directory under the root.
The comment in `collectAttachCandidates` says that this creates a lock file in the directory.
A foreign folder can so get a `run.json.lock` whatever `madeForRun` does.
Those scans predate the diff, and the board entry asks only that nothing be removed, so the comment alone is at fault.

## Focus answers

- **Can a foreign folder be removed?** No path was found.
  A folder needs a marker holding its own name, or a `run.json` whose `runId` is its own name and whose `strandGuid` is set.
- **Ways to lose or never get the marker.**
  A crash between creating the directory and writing the marker leaves an empty directory that is kept.
  A removal that fails partway is marked again, and when that fails too the remainder is kept.
  Each errs towards keeping; F3 covers the sites that skip the re-mark.
- **Directories from before the change with no marker and no readable `run.json`.** They are kept for good.
  The comments on `sweepOrphans` and in `doc.go` say so in general terms, and the commit message's rule agrees.
  F1 is the side effect for those with no `run.json`.
- **Other writes under a foreign root.** Lock files, as F4 says.
  `RetireInterruptedRuns` rewrites only a record that reads as a resumable run.
- **The rewritten tests.** They still check what their names say.
  The removed set is compared sorted, which drops only an order that no caller relies on.
  Records made by `seedRun` have no marker, so recognition by `run.json` alone is covered.
  The marker surviving a partial removal is asserted by no test.
  That is no finding, since a break there only leaves a directory in place and loses no data.

## Rejected

- Unmarked run directories from before the change that hold a damaged `run.json` are never swept: the entry forbids removing folders lym did not make and does not ask that every old run directory be cleared.
