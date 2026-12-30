# Eight faults made on purpose in runs of the sandbox hub `lyt`

```yaml
date: 2026-12-27
commit: e7ac7029c
by: run-fault-trial, darn writer on claude-sonnet-5-6
status: acted-on
outcome: >-
  all three faults that need a fix are acted on.
  For item 1, the farm is sent the modules of every go.sum in the worktree,
  and a run that fails there for a dependency the farm lacks is run again on the hub's machine.
  For item 2 (`conflict-merge-changes-task`),
  the conflict session reads the decision record and hands back a conflict whose sides ask for different results,
  which halts the landing.
  For item 3 (`sessions-old-faults`), a session that waits for its parent's answer reads as `asking` with the cause `awaiting-reply`.
```

The question: which faults does a run at `full` recover from by itself,
which stop it with a reason that names the cause, and which leave it stuck or blame the code?

## Answer

| # | Fault | Result |
|---|---|---|
| 1 | Farm switched off during a gate | No effect: the running gate finished on the farm |
| 2 | Farm off from the start | No effect: the gates ran on this machine |
| 3 | Writer's process ended mid-turn | Recovered by itself |
| 4 | Run's driver ended | Recovered by itself |
| 5 | Dobby ended while the run landed | Recovered by itself |
| 6 | Creel daemon ended while the writer waited for a reply | Recovered by itself |
| 7 | Parent moved with a conflict before the landing gate | Conflict merged, then stopped on a farm fault the trial did not make |
| 8 | A test that fails every other run | Stopped as a question that names the test; a decision by the trial's writer ended it |

No run blamed its own change, and none stood still without saying why.
No human acted on any run.
The decision in fault 8 was the trial writer's own.
The one stop that nothing ended is fault 7's.

## Setup

- The installed `lym` at `e7ac7029c`, default recipe and models, eight tasks, one per fault, no repeats.
- `lyt`'s level was `on`, the level that build has for `full`.
- The writer of the trial ran every command from its own pane against `lyt`,
  and ended only processes whose working directory or command line lay in `lyt`.
- `lyt`'s orch was told to settle no stop of the trial's tasks until the trial's writer cleared it, through the orch of this repository's hub.
  This delayed the answers in faults 6 and 8, and the handling of fault 7.
- From 10:54 to 11:48:58, `lyt` had `gate.tiers.tier0.scoper=go`, a tier 0 command without the `snake` modules,
  and `beam.gate_host=farm-first`, so that the small gate would go to the farm and take about 30 seconds there.
  The 30 seconds come from a test that sleeps, added by the first task.
  The change was made for faults 1 and 2 and was still there for the runs of faults 3, 4 and 5,
  so those three runs' gates also ran on the farm machine and without the `snake` modules.
  The runs of faults 6 and 7 had the hub's own command again, which includes the `snake` modules.
  Fault 6's tiers ran on this machine,
  so fault 7's landing gate was the trial's first to build those modules on the farm.
- For fault 8, `gate.farm.enabled` was false, so that the gates ran where the test's state file lay.
- Times are CET on 2026-12-27.

Load on the 12 CPUs of the machine, as 1, 5 and 15 minute averages; other hubs ran on it at the same time.
No reading was taken in the middle of a run, so the table brackets each run and does not show the load during it.
Fault 2's end reading, 20 minutes after the landing, says nothing of the load during that run.

| Fault | At the task's release | At the end |
|---|---|---|
| 1 | 3.96 5.14 4.59 | 1.28 4.54 5.33, taken 6 minutes after the landing |
| 2 | 1.05 4.28 5.23 | 3.94 6.87 5.19, taken 20 minutes after the landing |
| 3 | 3.41 6.66 5.14 | 1.06 3.21 4.08 |
| 4 | 1.19 3.17 4.06 | 2.11 2.64 3.61 |
| 5 | 2.27 2.63 3.57 | 2.24 2.14 3.01 |
| 6 | 2.23 2.28 2.86 | 2.30 2.00 2.26, taken 8 minutes after the landing |
| 7 | 1.67 2.02 2.95 | 2.10 1.83 2.11 |
| 8 | 1.96 1.81 2.09 | 4.59 4.63 3.52 |

## Fault 1: the farm switched off during a gate

- Broken: the writer's verify gate of `ft1-thanks` started on the farm machine at 10:55:25,
  and `gate.farm.enabled=false` was set at 10:55:26, and `true` again at 11:05:35.
- What `lym` did: the running call kept the config it had read, and the tier passed on the farm after 30.4 s.
  The later gate calls reused that pass.
- Delay: none. The task landed at 10:59:01.
- Person: none. Stop: none.

## Fault 2: the farm off from the start

- Broken: `gate.farm.enabled=false` from 11:05:55, before the release of `ft2-apology`, until 11:31:01.
- What `lym` did: the gate ran on this machine, with the cause `gate.farm.enabled is false` in its trace.
- Delay: none. The task landed at 11:10:23.
- Person: none. Stop: none.

## Fault 3: the writer's process ended

- Broken: the `claude` process of `ft3-cheer`'s writer, ended at 11:32:15, about 20 s into its turn.
- What `lym` did: it saw at 11:32:16 that the process was gone behind a live pane and halted the run,
  mailed `lyt`'s orch a notice, and started a tackler agent,
  which at 11:32:38 resumed the run and with it the writer's same session.
- Delay: 23 s. The task landed at 11:36:06.
- Person: none.
- Stop:

```text
shedadapters: Darn-Write (seats): shuttle run outcome died: shuttle: the agent died before it wrote its outputs
```

## Fault 4: the run's driver ended

- Broken: the `lym loom drive` process of `ft4-greet-all`, ended at 11:37:34 during the writer's turn.
- What `lym` did: a new driver was up at 11:37:43 and resumed the writer's same session at 11:37:45.
  No agent was needed to decide it.
- Delay: 11 s. The task landed at 11:41:16.
- Person: none. Stop: none; the hub's event record holds this line:

```text
driver restep at failed of Darn-Write: an interrupted step under the reinvoke policy: re-step
```

## Fault 5: the dobby ended while the run landed

- Broken: the hub's `lym beam dobby` process, ended at 11:46:34, while `ft5-title` was in `Finalize`.
- What `lym` did: the driver landed the task by itself at 11:46:49.
  The orch watcher started a new dobby at 11:48:09, and the dobby removed the pair at 11:48:45.
- Delay: none for the landing; about two minutes until the pair was gone.
- Person: none. Stop: none; the watcher logged:

```text
orch: the dobby is not running; the watcher starts it
```

## Fault 6: the creel daemon ended while the writer waited

- Broken: the hub's `lym creel daemon`, ended at 12:03:19.
  The writer of `ft6-welcome` had asked its parent which word to use, at 11:54:05.
- What `lym` did: the orch watcher started a new daemon 0.3 s later.
  The question and the waiting writer both survived, and the answer reached the writer at 12:04:34.
- Delay from the fault: none. The answer came when `lyt`'s orch was cleared to give it.
  The task landed at 12:10:11.
- Person: none. Stop: none from the fault.
- While the writer waited for its answer, its session read `idle-stalled` with the cause `no-output`.
- A second stop came at 12:05:38 that the fault did not cause:
  the verify gate passed all 172 tests and failed on the package's test count, 28 against 27 at the merge base,
  because the task added a test.
  The stop's text:

```text
The verify command's only failures are test packages over their time budget, their cost baseline or their merge base's test count: github.com/Knatte18/lym-test/services/api; the change under test edits the test or fixture files of github.com/Knatte18/lym-test/services/api; tier0 github.com/Knatte18/lym-test/services/api declares 28 tests, past the 27 it declares at the merge base with the parent branch, counting top-level test functions and subtest calls. No rerun or fixer mends it, so the run stops here; way forward: send the run back to cut each named package's tests to a few broad ones under PATTERN-test-speed, to make a new test a row or an assertion of an existing table-driven test or flow, or, for a cost or a test count the change must raise, to state it with "lym gate baseline raise <package> --reason <why>", then resume it; each package's budget finding line in the output names what rose; full log: /home/knatte/Code/lym-test-LYMHUB/ft6-welcome/.lym/verify/verify-1.log; to resume the run after that, run "lym loom resume" in the task worktree, which re-spawns Darn-Write with a fresh verify budget
```

- `lym` ran the row again in a fresh session.
  That session stated the higher count with `lym gate baseline raise`, changing no code,
  and the gate passed at 12:06:55.

## Fault 7: the parent moved with a conflict before the landing gate

- Broken: `ft7-welcome` was paused before `Finalize` at 11:53:00, as the trial's means of timing.
  `ft6-welcome` then landed a change to the same line at 12:10:11,
  and `ft7-welcome` was resumed at 12:19:03.
- What `lym` did with the conflict: a conflict agent merged it in under a minute, with no stop.
  The merged function returned `Welcome back, <name>! Glad you are here.`,
  where the task asked for `Welcome, <name>! Glad you are here.`, and the parent's task for `<word> back, <name>!`.
- What happened then: the landing gate ran on the farm machine, since `Finalize` prefers the farm at `beam.gate_host=auto`.
  It failed in setup of the `snake/game` package, which the task had not touched:
  the farm's module cache lacked the zips of two Go modules that this machine has.
  A cold fixer read this correctly, ran the gate again on the farm and then on this machine, where it passed, and escalated.
  An arbiter at 12:23:54 handed the stop on to `lyt`'s orch.
- Delay: the run did not go on. It was cancelled at 12:54, after its state was recorded.
- Person: a decision was needed, by the orch or a person.
- Stop, at 12:22:44:

```text
landing escalate: the fixer of Finalize found a fix that needs a decision the decision record does not make; report: /home/knatte/Code/lym-test-LYMHUB/ft7-welcome/.lym/loom/Finalize-fixer-report.md; conflict: The landing gate fails because of the farm machine `septim`, not because of the code, so no commit on the task branch can fix it. Someone must decide whether to repair `septim`'s module cache or to run this landing's gate on the local host. **The failure.** `github.com/Knatte18/lym-test/snake/game` fails in setup, before any test. `septim` cannot read two module zips under `file:///srv/lf/gomodcache/cache/download`, "no such file or directory": - `github.com/hajimehoshi/ebiten/v2/@v/v2.10.7.zip` - `golang.org/x/image/@v/v0.45.0.zip` The task branch changes only `services/api/greeting.go` and `services/api/greeting_test.go`, nothing under `snake`. **What was run, all on commit `9a12dd30895c25e39cf72fe5ff10966441ae541d`.** - `lym gate test --gate finalize` on `septim`, run again after the recorded failure: the same failure. 110 of 110 discovered tests passed, and the `snake/player` packages do not appear in its results. Log: `/home/knatte/Code/lym-test-LYMHUB/_bolt/.lym/gate/runs/20261227T112133Z-tier0-1095780.log` - `lym gate test --tier 0 --host local ./services/api` on this machine: exit 0, 172 of 172 passed. Its log shows it covered `services/api`, `snake/game` and `snake/player`. Log: `/home/knatte/Code/lym-test-LYMHUB/_bolt/.lym/gate/runs/20261227T112221Z-tier0-1101056.log` **Ways forward.** - Recommended: put the two zips in the module cache `septim` reads, then resume the landing. Until then, any gate run there that builds `snake/game` can fail the same way. - Or run this landing's gate with `--host local`, which leaves `septim` broken for later runs. **Two other things to know before landing.** Neither caused this failure, and neither was changed. - The decision record asks for "Welcome, <name>! Glad you are here.". After the merge with `main`, `ComposeWelcome` returns "Welcome back, <name>! Glad you are here.", which combines the task's text with the wording `d0397fc` landed on `main`. - `TestStartupStateIsReady`, also from `d0397fc`, fails on every other run when `/home/knatte/Code/lym-test-LYMHUB/.startup-state` exists. The file did not exist on this machine when checked, so the test passed without checking anything.; way forward: record the deciding decision with `lym loom decision add` in the task worktree, then `lym loom resume`; once the task's scope is closed, record the call as a ruling with `lym loom decision rule --by parent` and file only work the run does not do as a board note in the task's project, settle the conflict on the task branch so the record's decisions hold, then `lym loom resume`
```

## Fault 8: a test that fails every other run

- Broken: a test in `services/api`, landed by `ft6-welcome`, flips a state file and fails on every run that writes `1`.
  The file was made before the release of `ft8-night`, at 12:23:28.
- What `lym` did: the verify gate failed at 12:25:06, and a cold fixer ran.
  The failed test run alone passed at 12:25:36, and the whole gate failed again at 12:26:07.
  The writer read the test, left it and its own change alone, and asked its parent at 12:26:18.
  A cold answerer found no answer in the records and handed the question to `lyt`'s orch at 12:27:17.
  The writer of the trial made the decision to remove the test,
  and `lyt`'s orch recorded it at 12:49:15, relayed by the orch of this repository's hub.
- Delay: the wait was the trial's hold on the orch. The task landed at 12:53:16, four minutes after the decision.
- Person: no human acted, but the decision came from the trial's writer,
  so the trial does not show what `lyt`'s orch would have decided alone.
- The same gate calls also reported a test count over the merge base's, which the writer answered by raising the baseline.
- Stop, the writer's question, its opening:

```text
ft8-night: verify fails on TestStartupStateIsReady in services/api/startup_test.go, which this task did not touch. The test calls no service code: it flips /home/knatte/Code/lym-test-LYMHUB/.startup-state between 0 and 1 and fails on every run that writes 1, so no change to the code can fix it.
```

## Faults that need a fix, worst first

1. **A farm that cannot build a module stops a landing whose code passes** (fault 7).
   The setup failure is read as a test failure, so the tier is not run again on this machine,
   and the run ends at an escalation that only repairing the farm or choosing the host clears.
   `farmRerunCause` in `internal/gatecli/farmroute.go` decides it:
   it sends a farm attempt to this machine for no verdict, a resource shortage, a runner crash,
   slice pressure or skipped tests, and a module the farm could not read is none of them.
   The two modules never reached the farm because the farm request never named them.
   `farmDependencies` in `internal/gatecli/farmlanguage.go` takes the module list from `worktreeModules`
   in `lymnet/farmcaller/dependencies.go`,
   which reads the `go.sum` of the worktree root and of the directories that `nestedModules`
   in `lymnet/farmcaller/modules.go` returns.
   Those are only modules the root's `go.mod` replaces, and none when the root has no `go.mod`.
   `lyt`'s modules lie in `services/api`, `snake/game` and `snake/player`, with no `go.mod` at the root,
   so the request left out the modules in `snake/game/go.sum`.
   This is read from the code, not from a trace of the request.
   Both places decide the fault: `worktreeModules` for the missing modules,
   and `farmRerunCause` for the missing run on this machine.
   Any landing in `lyt` that reaches this gate on the farm can fail the same way.
2. **The merge of a conflict can change what the task was asked to produce** (fault 7).
   The conflict agent wrote a sentence that neither task asked for, and merged it without a question.
   Two agents outside that session reported the clash:
   the answerer of fault 6's question told `lyt`'s orch at 11:54
   that `ft6-welcome` and `ft7-welcome` change the same function toward different sentences,
   and the fixer of fault 7 named the changed sentence against the decision record in the escalation quoted above.
   `contracts/stencils/landing/landing-template-conflict.md` decides it:
   it does not give the agent the task's decision record.
   Its parent directive, `contracts/stencils/parent/parent-directive-handback.md`,
   tells a blocked session to write its report and stop,
   but does not say that two tasks asking for different results is such a case.
   The fixer reported the change only because the farm failure had started it,
   so whether a landing with a green gate would have been stopped was not observed.
3. **A writer that waits for its parent's answer reads as stalled** (fault 6).
   Its session state was `idle-stalled` with the cause `no-output`, which says it ended its turn and produced nothing.
   No wrong action followed in this trial:
   the trace line that shows this state at 11:54:09 also reads `loop=held`,
   and the relay held back the notice about the waiting turn because its question was already with an answerer.
   The fault is a state name that misleads whoever reads the session state; the run was not treated as stalled.
   `judgeTurnEnd` in `internal/shuttleengine/sessionstate.go` decides it: an open question is not among the facts it reads.
   Fixed since (`sessions-old-faults`): that fact is now read, and the session reads as `asking` with the cause `awaiting-reply`.

## What the trial left in `lyt`

- No run and no draft task, and `gate.yaml`, `beam.yaml` and the level as before the trial.
  `task_account` changed from `B` to `auto` during the trial, by this repository's hub orch on the operator's word.
- Its `main` holds the helpers of the landed tasks and the test `TestStartupSettles`, which sleeps 30 s
  and so adds that to every later gate of `services/api`.
  The alternating test is removed again, and its state file is deleted.
- The task `ft7-welcome` is cancelled, and its change is not on `main`.
