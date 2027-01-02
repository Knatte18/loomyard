# Fault hunt: what is lost when lym is stopped midway

```yaml
date: 2026-12-28
commit: fb6988314
by: weak-interrupted-midway, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: acted-on
outcome: >-
  the fifteen filed weaknesses are fixed, and so are the three shown but not filed:
  the advice after a stopped clone (`fabric-old-faults`), the orch's account move (`sessions-old-faults`)
  and the crate a stopped trim on the farm left without its sources (`farm-old-faults`).
```

A stop between two steps can still lose work, let unchecked work go on, or leave a run or a hub standing.
Eighteen such weaknesses were shown by a failing test, and the fifteen most harmful are filed.
Two can lose or skip a task's work in silence:
a killed Weaver reset leaves a run that calls itself done with nothing built,
and the abort of a merge that was stopped early drops the commits made since.

The hunt asked one question of each step that belongs with a next one:
what stands on disk and in git if the next never comes, and does the next start repair it, repeat it or get stuck?

## How it was done

Ten readers went through the code by area and reported candidates.
Each weakness below was then read again in the code and shown by a temporary test, run through `lym gate test`.
Every one of those tests failed for the reason claimed.
The tests stand in the notes and not in the repository.

A process was not killed for real in any test.
A test puts the disk in the state the stop leaves, or makes the step after the stop fail or panic,
and then runs the code that a next start runs.
Several tests use the package's own fakes for sessions, for GitHub or for git;
those of `internal/fabricengine`, `internal/adoptcli`, `internal/battencli` and `internal/landingshed`
use real git in temporary hubs, except for the one on a merged pull request.

## Weaknesses filed

Ranked by harm, most harmful first.
Each is a board note labelled `bug` under the project `fault-hunt-2026-12`,
with the cause, the test, its failing output and an advised fix.

| Slug | Stopped between | What the next start does |
| --- | --- | --- |
| `reset-killed-reads-done` | the branch move and the archived state of a Weaver reset | Reads every batch as done, builds nothing and returns done. |
| `merge-abort-drops-commits` | a merge's record and its first outcome, or a fast-forward and the record's removal | Resets hard to the merge's start, over any commit made since; Finalize does it unasked. |
| `fix-row-skips-live-fixer` | a review fixer's report and the end of its gate | Hands the round on for judgment, with no gate run and the fixer perhaps still live. |
| `drift-await-stuck-half-write` | the write of the drift records and their commit | Refuses for good; the way forward it names is not admitted at Drift-Await. |
| `start-claim-without-status` | the claim of a board entry and the run's first status | Starts nothing; a front task then holds every other start. |
| `merged-pr-branch-gone-stops` | the merge on GitHub and the parent's fast-forward | Halts, since GitHub deleted the merged branch. |
| `killed-landing-halts-others` | the move of the local parent and the ledger entry of its push | Halts every other landing onto that parent until the killed run is resumed. |
| `await-merge-in-blocks-resume` | the two ends of Dependency-Await's merge-in | Refuses to resume, though the row clears that merge itself. |
| `stop-all-leaves-hub-paused` | the pause entry and its lift in `lym beam stop --all` | Leaves the hub paused, as a second stop does not know its own entry. |
| `adopt-over-half-pair` | a pair's code worktree and its records worktree | Fails the takeover on every rerun of the adopt. |
| `decision-record-torn-write` | the truncation of the decision record and its write | Finds the record cut short. |
| `rename-loses-decision-record` | a board rename's save and the move of the record file | Reads the renamed task as having no decision record. |
| `cancel-rerun-refused` | a cancel's finish and the clearing of its board claim | Refuses the rerun the first cancel asked for. |
| `autonomy-rewrite-twice` | the rewritten `beam.yaml` and its marker | Rewrites again and deletes the operator's `@off` cells. |
| `action-dead-before-script` | an action's claim by its runner and the start of its script | Marks the action failed, where the package doc promises to release it again. |

## Shown but not filed

- An orch that moves to another Claude account stays on the old one when the process ends before the relaunch.
  `RenewLaunchedAccount` in `internal/shuttleengine/claudeengine/accountrenew.go` writes the new account to the run's record first,
  so the next check finds nothing to do.
  Fixed (`sessions-old-faults`): the record keeps the account moved from, and a move no launch followed is made again.
- A clone that ends right after it made the hub's directory tells the reader to replace it with `lym fabric clone --reset`.
  That command refuses, since the directory is "not a fabric hub"; removing the empty directory by hand is the way out.
  See `ExistingHubRefusal` in `internal/fabriccore/clonerules.go` and `checkResetTarget` in `internal/fabricengine/clone.go`.
  Fixed by `fabric-old-faults`: the refusal now says to move such a directory aside.
- A farm server that ends while it trims its cache can leave a crate with its checksum file and no sources.
  `missingDependencies` in `lymnet/farmserve/language.go` then reads the crate as held, and later runs build against it.
  `removeItem` in `lymnet/farmserve/trim.go` removes such a directory in place, with no rename or marker first.
  The test removed the sources itself; which files go first in a real stop depends on the file system.
  Fixed (`farm-old-faults`): the crate's directory now loses its name before any of its files, and so does any other extracted dependency.

## Suspicions that could not be shown

Each was read in the code by a reader, and some again for this report.
None was run in a test, so none is confirmed.

Runs and landing:

- A merge concluded but not yet recorded makes the abort refuse, and Finalize halts where a continue would finish.
  The halt does name the continue.
- A merge-in killed before `WriteMergeRecord` may count the parent's commits as the fixer's.
- `lym loom decision add` run again after a stop may add the same entry twice, or never tell the live agents of it.
- A stop after a run's `done` status and before `CommitStatus` leaves the finish and the records commit undone,
  since `stepLocked` returns early for a done run.
- A half-written hard-cap grant may block `circling continue`.
- A stop between a budget stop and its record, behind the plan-level verify's pass mark, may lose the budget stop.
- A killed gate runner may leave a fixer session that no record names.

Board, config and issues:

- A stop between `ImportIssue` and `CommentAndClose` leaves the GitHub issue open.
  The import run again answers `recorded`, which a test pins, and the list leaves recorded issues out.
- A torn stencil may read as an operator's edit for good.
- Config-change notices may be lost once the marker of the change is written.
- `lym selfreport create` run again after a stop may file a second issue.
- `RenameWorktreeValues` removes a value before it sets it.

Sessions, mail and Slack:

- `AddStrand` before `saveRunState` in `internal/shuttleengine/start.go` may launch an agent twice;
  the comment there admits it.
- Creel settles some messages before it sends the sender's notice, so the notice may be lost.
- `notice` in `internal/slackengine/bridgein.go` marks a bridge notice before it posts it.
- A Slack message of the operator, and a notice typed into a pane, may be delivered twice.

Machines:

- A hibernate request cut off while it pauses hibernates again after the reboot, which its design describes.
- A wake that is lost lifts the pause without the reconcile against origin.
- A friction reflection stopped after it filed its issues may file them again.
- A reboot between a farm server's update and its first start may lose the way back to the old build.
- `lym quarry move` may leave a `.lymquarry-tmp` file that blocks the next move of that file.

## An earlier fix that is not there

`docs/research/bug-hunt-runs.md` calls `decision-record-inplace-write` fixed by an atomic replace.
`AppendDecisions` and `WriteRuling` in `internal/discussionparser` still write the record in place,
and the package's history holds no atomic write.
The note `decision-record-torn-write` asks its fix to correct that text too.

## Places found sound

These were read, and a stop between their steps is repaired or repeated without harm:

- Fabric: replay tags and half moves, the cherry-pick onto a new base, a changed anchor, `Fabric.Commit`, pending push flags.
- Board: write, commit and sync, and the single save of merge, promote and chore.
- Adopt and tender: the adopt's board write, takeover and hand-over with both worktrees in place, reruns of a hold,
  and the lines a resume still owes.
- Weaver, gate and drift: attempts and the journal, red-first in its temporary checkout, green records,
  a baseline raise and the drift capture.
- Actions and the orch: settling and stopping an action, the orch's stop and refresh, start-goal,
  notices marked after they are sent.
- Mail and Slack: creel's journal, its injects and its check for duplicates, and the Slack outbox.
- Teardown: pair removal, pending teardown, cleanup, re-entry of Worktree-Create and Teardown, and `cancel --remove`.
- Landing: the backstop of a batch landing, the detach marker, the parent lock, the settling of the pusher, fixer attempts,
  finding and reopening a pull request, and the beam's ready and merge-parent steps.
- Reviews: the replay of a judge's settled round, reviewer attempts, resume of the judge, the tackler and the arbiter,
  renumbering and joined parts.
- Farm and installs: the release store, staged toolchains, joining a peer, deploy, locks and temporary directories.

## What was not read

The readers followed the steps that write, commit, push, move or send.
These packages were read in part or not at all, so nothing is said of them:

- `gitrepo` and `dotgit`, and in `fabricengine` the set-aside, prune and part of the destroy code.
- `hubboard`, the writes of the hub view, the layers of `configengine`, `yamlengine`.
- Most of `gatecli`, `gateslot`, `gaterun`, `cardverify`, and the judge and verify files of `driftengine`.
- `seatengine`, `orchengine`, the reap and report files of `tenderengine`, the dobby's loop and triage,
  the wiring of `beamcli`.
- `codexengine`, `runproc`, `slackcli`, `reedcli`, and much of `shuttleengine`'s wait and send and `reedengine`'s reconcile.
- In `landingshed` the describe, outage and pull-request session files.
- `shedverbs`, `shedrun`, `shedcli`, `loomengine`, `loomcore`, `runfsm`.
- `viewcli`, `ideengine`, `stretchengine`, `logger`, `reportengine`, `farmcaller`, `farmlisten`, `peerservice` and `cmd/lym`.
