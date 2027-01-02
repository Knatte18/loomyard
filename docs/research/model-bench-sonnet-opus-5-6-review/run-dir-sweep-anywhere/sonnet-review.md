---
verdict: APPROVED
findings:
  - id: F1
    severity: LOW
    class: design
    location: internal/shuttleengine/rundir.go#loadRunState
    summary: "A start still creates run.json.lock in foreign folders under shuttle.run_dir, through newestPredecessor for every folder and through madeForRun for a folder with its own run.json, though template.yaml says other folders are left alone"
    fix: "In internal/shuttleengine/rundir.go, move the Lstat guard from madeForRun into loadRunState: when os.Lstat of <runDir>/run.json fails with an error satisfying os.IsNotExist, return RunState{}, false, nil before state.ReadJSON; any other Lstat outcome falls through to ReadJSON. Move the comment about the lock file with it. In madeForRun, replace the Lstat and loadRunState calls by an unlocked read (os.ReadFile of run.json, then json.Unmarshal into RunState, returning false on either error), so a foreign folder with its own run.json gets no lock file from the sweep; record writes go through state.WriteJSON, which replaces the file atomically. In TestSweepOrphans_AgeGuardAndLiveGuid, assert that each foreign folder still holds only the one file seeded in it. Other readers still lock a foreign folder that has its own run.json. Unverified: that no existing test or caller relies on loadRunState creating the lock file for an absent record."
    origin: lens:code-affected-set
  - id: F2
    severity: LOW
    class: consistency
    location: internal/shuttleengine/run.go:674
    summary: "The start failure paths still remove the run directory with os.RemoveAll, so a partial removal can drop the marker and leave a directory that no later sweep removes"
    fix: "In internal/shuttleengine/run.go, in launch, replace each `_ = os.RemoveAll(runDir)` (after prepareStart, recordEngineRun, holdStart, AddStrand and saveRunState fail) with `_ = removeRunDir(runDir)`."
    origin: lens:code-correctness
---

The diff does what the decision record's three outcome points ask.
The sweep keeps every directory that has neither a matching marker nor a matching run record, the test seeds foreign folders, and the `run_dir` comment says what the key accepts.
The two findings are small and neither removes a foreign folder.

`lym gate test` was green over the diff scope: tier0 and the guard tests, with no failure.

On the focus questions:

- Old run directories with no marker and no readable `run.json` are now kept for good.
  The change description says so, and the `sweepOrphans` comment agrees.
- The sweep and `finalize` both use `removeRunDir`; the start failure paths do not (F2).
- The rewritten tests still check what their names say.
  No case pins that the marker survives a partial removal: in the undeletable-directory case nothing in the stuck directory can be unlinked.
  A lost marker only leaves a directory behind, so this is not raised as a missing test.

### [LOW] Foreign folders still get a lock file at a start

**Location:** `internal/shuttleengine/rundir.go:336-339`, `internal/shuttleengine/carryover.go:160`

**Issue:** `loadRunState` goes through `state.ReadJSON`, whose read lock creates `run.json.lock` in any existing directory.
`Start` calls `newestPredecessor` before the sweep, and that loads every directory under the root when the role key is non-empty.
With `shuttle.run_dir` set to a home folder, each direct subfolder gets a stray file and a new modification time.
The guard in `madeForRun` was written to prevent this, and it covers only the sweep's own load of a folder with no `run.json`.
The loads predate the diff; the diff adds the guard and the claim that other folders are left alone.

### [LOW] Start failure paths bypass `removeRunDir`

**Location:** `internal/shuttleengine/run.go:674`, also lines 679, 697, 707 and 752

**Issue:** these paths remove a run directory that has no run record yet, so the marker is all that identifies it.
If `os.RemoveAll` unlinks the marker and then fails, the remainder reads as foreign and is kept for good, where before this change the sweep removed it.

## Rejected

- The sweep skips a pre-marker directory with an unreadable `run.json` without logging (code-correctness F3): other readers of the run root still log that record through `loadRunStateLogged`.
- A process killed during `RemoveAll` can leave an unmarked remainder (part of code-correctness F2): the window is very narrow and the result is a leftover directory only.
- `MendMovedRuns` may rewrite a foreign `run.json` under the root (code-correctness, outside its lens): it runs only after a hub move, rewrites only strings naming the hub's old place, and the diff does not touch it.
- A process killed between the mkdir and the marker write leaves an empty directory for good: nothing has been launched or stored in it.
