# Fault hunt: sending gates to a farm

```yaml
date: 2027-01-02
commit: 8f1626b53
by: hunt-farm, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Two ordinary C# layouts cannot run on a farm, and a test can pass on a farm that fails on the sender's machine.
The choice of machine, the queue and the return of a lost farm were only read, and no fault worth a note was found there.

- A solution whose name holds a space stops every run that names a build configuration under `--host farm`,
  and the command lym tells the user to run does not help.
- A package that only `PackageDownload` names is left out in a new worktree, so the farm run fails its restore.
- A variable exported in the caller's shell does not reach the farm, and nothing says so.

## How it was done

The code that landed since 2026-12-28 was read first:
the routing and waiting in `internal/gatecli`, the listener, the scheduler, the run session and the stores of the server,
and the .NET restore in `lymnet/farmcaller`.
Each suspicion about .NET was then tried in a temporary test, held to the local machine.
One test called the restore code with a package feed of its own.
The other sent whole `lym gate test` calls from a throwaway hub to a farm server on the same machine.
The toolchain was .NET SDK 10.0.116.
The tests are described in the notes and are not in the repository.

No real farm, no other machine and no hub in use was touched.

## Faults filed

Both notes are labelled `bug`, under the project `new-parts-faults`.

| Fault | Weight | Note |
| --- | --- | --- |
| A solution or project file with a space in its name cannot be restored for a run with `-c` or `-p:`. | High: under `--host farm` nothing runs and the advice leads nowhere; under `auto` the tier never leaves the machine. | `farm-nuget-misread-restores` |
| With a lock file and no `obj`, a package that only `PackageDownload` names is not sent, and the farm's restore fails with `NU1301`. | Middle: under `--host farm` there is no verdict; each new worktree starts in this state. | `farm-nuget-misread-restores` |
| A dependency whose lowest version no feed holds (NuGet's warning `NU1603`) keeps the run on this machine, and removing `obj` as advised changes nothing. | Low: the tier still runs, but never on the farm. | `farm-nuget-misread-restores` |
| A variable exported in the caller's shell is left out of the farm run without a word. | Middle: one .NET test failed here and passed on the farm. | `farm-drops-exported-variable` |

The first, second and fourth were shown by whole gate calls to a farm server.
The third was shown by calling the restore code alone.

## Shown but not filed

- A `Directory.Build.props` is removed, and one further up the tree then applies with another package version.
  The old restore result still counts as current, so the old version is named.
  Only the age of files that exist is compared.
  It was shown by calling the restore code alone, and it takes a rare edit with no restore after it.

## Read in the code only, not filed

- A farm-first run that waits in a farm's queue goes to this machine at once when that farm begins an update.
  A run not yet queued would wait up to two minutes for it.
  The tier still runs.
- A build made while the farm's disk was nearly full can be kept when its run ends with no result.
  Only later runs of the same gate call could use it, so it can hardly do harm.

## Suspected and refuted

- A kept build might hold paths to the directory of an earlier run.
  Every run sees its directory at the same path, and a web project's static files were served from a kept build.
- A lock file might not name the asset package that the SDK adds to a web project.
  It names it, and the run passed.
- A restore for a build configuration might replace the restore result in the worktree with a poorer one.
  The package of the `Release` configuration was still in it afterwards.
- A benchmark tier might share a throttled farm with other runs.
  By reading, it still asks for all the slots.
- A data file cut off while it arrives might stay on the farm for good.
  By reading, the trim of the store counts and removes such files too.

## Tried without a fault

Shown by a run on a farm server:

- an ASP.NET Core project with a Razor component, scoped CSS, static files and an endpoint, from lock files alone;
- the same project in two tiers that share one build;
- a `.slnx` with no space in its name and `-c Release`, under `--host farm` and `--host auto`.

By reading alone:

- the scheduler's queue, a cancelled wait, a resize, and a lease cancelled as it is granted;
- a listener that drains, and a farm that is lost and comes back, before the lease, while queued and during a run;
- the rerun after a farm fault, on a peer and on this machine;
- the tree store, the copy back of changed files, the data directories and the trim of the caches;
- the keeper of the farm server, and the removal of what a dropped peer left.

## Not tried

- A farm on another machine, and a farm killed in the middle of a run.
- The sharing of a release with a farm: its code was not read through, and the tests in `internal/farmlive` were not run.
- Package source mapping and feed credentials in `nuget.config`.
- Older .NET SDKs, Windows, long paths, and tests that depend on the number of processors.
