# Bug hunt: states lym gets into and not out of

```yaml
date: 2026-12-31
commit: c65337f8f
by: hunt-no-way-forward, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; nothing has yet acted on the study. Twenty-one faults are filed as bug notes.
```

lym has twenty-one stopped states whose way forward fails, each shown by a failing test and filed as a bug note.
In ten of them something stands still: a hub, a landing, a run, an action, a chore or a goal.
In the other eleven a message leads the wrong way or nowhere, and for most of them another step leads on.
No state was found in which finished work is lost.
One, `rejected-drift-only-accepted`, invites the orch to let a drift through that it had judged to be a fault.

A state has no way forward here when no verb open to the orch leads on,
when the verb a message names is refused or changes nothing, when two verbs name each other,
or when what should lead on by itself passes the state over and tells nobody.

## How it was done

Eleven readers each took one area, listed its stopped states from the code and followed each message's way forward through the guards of the verb it names.
They wrote a temporary test for each of their strongest candidates.
The writer read the code each filed fault rests on, ran every test and removed them all.
Each filed fault failed its test for the reason claimed; the output stands in the note.

The tests put a state in place and then ran the package's real code.
Many used the package's own fakes for sessions, GitHub or tmux, and some set a landing by its status record in place of a real merge.
Each note says which.

## Faults filed

Most harmful first.

### Something stands still

| Slug | State | Why nothing leads on |
| --- | --- | --- |
| `adopt-hold-over-landed-beam` | An adopt hold covers a beam that has landed since. | `lym adopt root` and `lym adopt <beam> root` refuse and name each other, and every run of the hub stays held. |
| `accepted-fix-lost-on-merge` | A landing halted at its fix review is accepted with `lym loom circling accept`, and the parent has moved. | The resume clears the acceptance, reviews afresh and can halt the same way, each time the parent moves. |
| `diverged-parent-false-way-out` | The prime's parent branch has diverged from origin. | Every landing on it halts and names push or reconcile; both answer ok and change nothing, and pull names no step. |
| `rejected-drift-only-accepted` | A batch handed over a drift, and the parent wants the code fixed. | The batch is refused until an amendment accepts the drift, and the decision the orch is told to record is not read. |
| `cancel-run-refuse-each-other` | A cancel was cut off, and the run's work then reached the parent. | `lym batten cancel` and `lym batten run` refuse and name each other. |
| `second-driver-death-untold` | A run's driver dies, is started again and dies once more. | The notice goes out once per running episode, and the dobby does not start the driver again. |
| `parked-run-of-removed-project` | A parked run waits on a project removed from the board. | The dobby counts the wait as pending for good, and nobody is told. |
| `action-waits-on-removed-project` | A released action waits on a removed project. | It is passed over at each start and left out of the reports. |
| `chore-of-landed-project-stops` | A chore belongs to a project that has landed. | Each filing is refused, and only the log says so. |
| `abandoned-task-holds-goal` | A task under an approved goal has status `abandoned`. | It counts as work still to do, so the goal is never evaluated. |

### A message leads the wrong way

| Slug | What the message names | What leads on |
| --- | --- | --- |
| `merge-continue-names-itself` | `lym fabric merge --continue`, from that same verb, when git dropped the merge. | `lym fabric merge --abort` |
| `merged-pr-unread-head-no-way` | Nothing: a bare git error, for a pull request merged at a commit not held here. | Probably `lym loom goto Finalize`, which was not tried. |
| `forget-name-loses-own-hold` | Waiting for a machine name that was forgotten, which was this machine. | `lym adopt --take-hold`, the operator's alone. |
| `raise-refuses-import-path` | The import path that was given, when it is also a folder. | No verb; only cheaper tests. |
| `farm-refuses-mended-build` | A newer release, which is refused when its build is the same. | A deploy of a new commit |
| `foreign-session-names-raw-tmux` | A raw `tmux` command, which agents are refused. | `lym reed down`, by its doc |
| `merged-pr-names-bad-set-status` | `lym board set-status <slug> done`, which the board refuses. | The same verb with a JSON payload |
| `preflight-checkout-no-branch` | `lym fabric checkout` with no branch, over a detached HEAD. | The same verb with the pair's branch |
| `remove-names-no-merging-pair` | Commands to run in the pair that holds a merge, without naming that pair. | The same commands in that pair |
| `card-verify-names-wait-flag` | A `--wait` flag that `lym gate card-verify` does not have. | Running the command again, when the cause passes |
| `hub-pause-names-run-resume` | `lym tender resume <slug>` under a pause of the whole hub. | `lym tender resume`, which the second refusal names |

`forget-name-loses-own-hold`, `raise-refuses-import-path` and `foreign-session-names-raw-tmux` need a rare start state.

## What they have in common

- **A way forward is a fixed text, and the state it is printed in varies.**
  The hub pause, the detached HEAD, the diverged parent and the missing `--wait` flag each reuse one text for states that need different steps.
  A test that takes the command out of the message and runs it finds these.
  The existing test of the halt in `merged-pr-names-bad-set-status` compares the text alone, and so holds the wrong command in place.
- **A wait on something removed is worked out in one place.**
  A task that has not started is told of it. A parked run and an action are not.
- **A record binds to a commit, a name or a set of subjects that later moves.**
  The accepted fix, the forgotten name and the hold over a landed beam are all of this kind.

## Causes combined

| Combination | Result |
| --- | --- |
| A hold, then a landing under it | `adopt-hold-over-landed-beam` |
| A cancel cut off, then a landing | `cancel-run-refuse-each-other` |
| A moved parent over an accepted fix | `accepted-fix-lost-on-merge` |
| A dead driver, a new start, a second death, then a day | `second-driver-death-untold` |
| A park, then the removal of what it waits on | `parked-run-of-removed-project` |
| A pause over a halt or an awaiting row | Read, and found sound |
| A pause under an adopt hold | Read, and found sound |
| Unread mail over an ended agent | Read, and found sound |
| A newer build on disk while a driver runs | Read, and found sound |
| A cancel during a start | Read in part: a leftover pair, branch or folder has a way out |

## Tried without a fault

These were followed through the code by a reader. None was run in a test.

- **Runs:** a blocked, failed or awaiting halt; a spent bounce budget, also right after a grant; the reroute cap; a parked run moved with a goto;
  a dead driver whose lock is free; a malformed escalation or decision file.
- **Batten and teardown:** a finished cancel that kept its pair; a branch or folder left alone; a landed slug asked to run again;
  a teardown refused over unsaved work, submodules or a running push.
- **Landing:** a parent lock of a dead or reused pid; a batch member that is dead, paused or held; a batch leader that died after its move;
  a detached HEAD with its marker; a parked merge; a pull request closed by hand; a spent fixer cap.
- **Pairs:** a missing records worktree; a records branch moved on origin; a rewound task branch; a half-moved replay;
  a remote teardown that failed; a hub move cut off after its rename.
- **Board, beams and actions:** an action whose runner died, whose script is gone from the config or that ran on another machine;
  a goal over its budget; an interrupted beam landing.
- **Holds, pauses and machines:** an adopt cut off at each step while its subjects stay the same; a half-made pair; a green check whose end did not finish;
  a pause cut off; a hibernate request found after a restart.
- **Dobby:** an unreadable run record; a halt handed to an orch that is down; a start that is held; a helper agent whose session is lost;
  a dobby that ended; a replaced binary.
- **Sessions and mail:** a relaunch or start cut off; a usage limit with no account left; a strand name held by a dead strand;
  an attach after a reboot; mail, injects and questions of a removed strand.
- **Gate:** a dead detached runner; an unread result; a joined run of an earlier tree; a slot of a dead or reused pid;
  a fixer that ended without a reply or left the tree dirty; a farm that is off.
- **Farm and peers:** a failed or refused release that a newer build follows; a hold whose holder ended; a drain; a full or missing memory root;
  a peer blocked, forgotten and joined again.
- **Recipe rows:** the refusals of `lym weaver reset`; the halts of `Dependency-Await`; `lym drift defer`; circling accept and continue at a review;
  the halts of `Darn-Write`, `Dossier-File` and `Sampler-Session`.

## Suspicions not shown

None of these has a note, and none was run.

- After an adopt, the refusal over an unfinished cancel still names the machine that began it, though the cancel seems to go through on the new owner.
- `lym machine start` prints `lym adopt <beam>` also for a beam that is done, which adopt refuses.
- A beam's landing names a change of `project` for an open front task, which the board does not allow.
- A held note to the operator names `lym loom resume` also for a stop of batten itself, where `lym batten run` seems to be needed.
- A card fixer whose runner died may be blamed for edits the agent made before it called again.
- An `auto` account pick may keep choosing an account whose login has expired.
- A drift records mismatch at `Drift-Baseline` or `Dependency-Await` names `lym drift amend --restore`, which those rows do not admit.
- `lym fabric pull` over a dirty records file outside lym's own paths names only `lym fabric commit`, which leaves that file alone.

## Not tried

- **A real restart and a real day alone.** No machine was restarted.
  Both were asked while reading, unevenly between the areas, and one test moved a fake clock past a day.
- **A build replaced in the middle of a run**, beyond reading the driver's and the dobby's hand-over.
- **Runs and landing:** `lym loom goto` in general, most of the stop tackler and arbiter, the autorun approval of a fix,
  joining and pre-verifying a landing batch, and the landing's own outage record.
- **Batten:** the rows for the board claim, the seeding and the IDE; most of the pusher and its ledger.
- **Pairs:** a clone or reset stopped halfway, a stale `index.lock`, a records worktree left detached or in a rebase,
  most of the hub reconcile, and one-repository hubs in each of these states.
- **Board:** intake, triage, dossiers, Sketches, `lym beam stop --all`, and a board replayed between machines.
- **Orch and sessions:** a handoff cut off, an orch at its usage limit, the Codex engine, reed's watchdog and windows, and mail between hubs and machines.
- **Gate and farm:** the red-first check of each language, damaged toolchain caches, disk clean-up, relays, discovery and the Windows host scripts.
- **Recipe rows:** most of the review engine, the hardener's rows and raddle proposals.
