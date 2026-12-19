# Agents under tenter on three sandbox hubs, third trial

```yaml
date: 2026-12-16
commit: f1b57e31a
by: area-trial-sandboxes-round-3, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; a tented start is now refused while the hub's host git policy is missing or not approved, before any session starts;
  a hub's reconcile now removes a `{skip_file}` argument left in its drift commands and tells the hub's orch;
  a revive now names each session it leaves stopped, with the way out, and tells the orch above its run;
  the commit refused under an approved policy met a `lym` binary replaced while tenter started, which is now started again;
  the orch of a hub that lists a sandbox hub may now defer a run's drift baseline there,
  on the host and through the strand broker;
  step 3 was rerun on `cs` and `sbone` and is still red (trial-step3-rerun-cs-sbone);
  a second rerun is green on `sbone` and `lyt` and red on `cs` at the tented tests (trial-step3-rer-1b9c97-decisions);
  a third rerun is green on `cs` (trial-step3-rer-c9a015-decisions);
  nothing has yet acted on the other findings.
```

The plan of [the first trial](area-trial-lyt.md) and [the second](area-trial-lyt-steps-4-7.md), run on three sandbox hubs
before any real hub turns `shuttle.tenting` on: `lyt` (Go), `cs` (C#) and `sbone` (a one-repository hub).
One step at a time per hub, a hub's steps stopping at its first red step, the other hubs going on.
Times are UTC unless a line says CET.

| hub | step | result |
| --- | --- | --- |
| `lyt` | 5, daily use | green for pause and resume and for the hub restart; landing with its deploy not run, the key was cleared too early |
| `lyt` | 7, cost | green, measured once each way: 6.6 min with tenting on, 5.3 min off |
| `cs` | 1, way out first | not green: only the tented half was seen, the switch was turned on before any unconfined task ran |
| `cs` | 2, start | green, slow: the tented start check and the tented drift capture each took most of a minute |
| `cs` | 3, two runs | red at the commit; after the operator's approval the writer committed, and the gate verify then failed, red, on a tented dotnet build |
| `cs` | 4 and 5 | not run, by the stop rule |
| `sbone` | 1, way out first | not green: only the tented half was seen, the switch was turned on before any unconfined task ran |
| `sbone` | 2, start | green |
| `sbone` | 3, two runs | red at the commit in run 2; run 1 finished but changed nothing |
| `sbone` | 4, closed means closed | green, from the tented agent's own file |
| `sbone` | 5, daily use | not run |

## Setup

- The installed `lym` changed during the trial.
  The hubs' Bolt commits first name these builds of the repository, in this order:
  `f1b57e31a` at 18:09, `df8702a29` at 18:27, `9c6db8109` at 18:38, `9637292a3` at 19:25 and `bb0b3edff` at 20:29.
  Around the hand-over at 20:18, `8c88345d9` and then `f42e5fb54` were on disk.
  `lyt`'s steps, from 19:21 to 19:46, ran under `9c6db8109`, `9637292a3` or a build between them, and none under `f1b57e31a`;
  which build each single step used is not established.
- `cs` and `sbone` had `shuttle.tenting` unset, and their `_bolt/_tenter/grants.yaml` was lym's shipped agent policy, approved before the trial.
  `lyt` had tenting on already.
- Tasks filed, six of the twelve allowed, all on the hub's default profile since a trial writer may not set a profile:
  - `lyt`: `lyt3-daily-farewell`, `lyt3-cost-tent-on`, `lyt3-cost-tent-off`;
  - `cs`: `cs-quantity-iszero`;
  - `sbone`: `sb-greet-shout`, `sb-closed-reach`.
- `shuttle.tenting` was written with `lym config shuttle --layer default --set tenting=true` in `cs` and `sbone`.
  Writing the second hub was refused until the operator removed a leftover clone (see the findings).
- Slip of the writer: one `cd` into `/home/knatte/Code` moved its shell, which made the next `lym` call fail on a fabric anchor check;
  every later call used `env -C` with an absolute path.
- At the end `shuttle.tenting` is on in `lyt` only.
  It was turned off in `cs` and `sbone` for the red step 3.
- `landing.deploy` of `lyt` was set for one landing, cleared before the landing read it, and is empty again.

## lyt, step 5: daily use

### Pause and resume: green

The operator's delegate paused `lyt3-daily-farewell` at 19:23:38 and resumed it at 19:26:04.
Its writer was already idle at the pause, so no running turn was interrupted;
the run went on to Code-Bouncer at 19:26:16 and to Finalize at 19:29:02.
A pause or resume of a run is refused to a trial writer, so the hub's orch ran both.

### Restart of the hub: green

`lym beam stop --all` ran at 19:29:06 in the prime and returned at once.
`lym beam start` returned at 19:32:26, 3 min 20 s later, with the orch live and the run read as running at Finalize.
The orch process had no seccomp filter and no `LYM_TENTED`, so it ran unconfined in the prime with tenting on.
The run was taken up again by the new dobby and finished at 19:33:45, landing on `main` as `3cf42ab`.
The second trial's red, a refused orch start at a restart, did not recur.

### Gate tier under tenting: green

`lyt`'s verify gate passed its tenter start check and then ran tier0 on this machine with tenting on:
21 of 21 tests for `lyt3-daily-farewell` at 19:26 and 27 of 27 for `lyt3-cost-tent-on` at 19:36.
The first trial saw no local gate tier run tests under the policy, and these runs show one.
A tier run that a tented agent called itself is not shown.

### Landing with its deploy: not run

`landing.deploy` was set to `go -C services/api build -o /dev/null ./...` at 19:21:46
and cleared at 19:33:48, when the inner run was done.
The Land row, which reads the key and runs the deploy, started at 19:34:14 and ended at 19:34:32,
so it found the key empty and ran no deploy.
This is the writer's slip, and the step is not run.

## lyt, step 7: cost

The same kind of small task was run twice in turn, with tenting on and then off, so the two runs did not share the machine.
The two tasks differ in the helper's name only.

| run | tenting | released | done | elapsed |
| --- | --- | --- | --- | --- |
| `lyt3-cost-tent-on` | on | 19:33:55 | 19:40:31 | 6 min 36 s |
| `lyt3-cost-tent-off` | off | 19:40:37 | 19:45:55 | 5 min 18 s |

One run each gives no spread, and the one-minute load of the machine was not recorded, so 1 min 18 s is a reading and not a measured cost of tenting.
Token spend was not measured.

## cs

### Way out and start

With tenting on, the hub's orch started unconfined: `lym beam start` relaunched it, and its process had no seccomp filter, no `LYM_TENTED` and no tenter above it.
The tenting-off half of way out was not run on `cs`, since the switch was turned on before any task existed.
The tented half was seen on `cs`:
the traces of `cs-quantity-iszero` hold tenter start checks with `LYM_TENTED=1`,
and the writer's `git commit` was refused by the tent's git policy.

The start was slow before it was green:

- Preflight halted on `drift: the drift capture command holds {skip_file}, which drift no longer renders`.
  The writer removed the `--skip-file {skip_file}` argument from `drift.capture` and `drift.compare` with `lym config drift --set`.
- The tented drift capture child did not record its start within 30 s,
  on two starts in each of three rounds, at 18:12, 18:14 and 18:17.
  `lym drift defer` is refused to the writer and to the loomyard hub's orch, since only the run's own parent or the operator's shell may run it.
  The loomyard hub's orch asked `cs`'s orch to run it.
  The loomyard hub's orch then resumed the run at 18:28:49, and that fourth round's capture started after 57 s.
  The machine's tenter start check alone took 25 s at one reading.
  `cs`'s orch gave the likely cause, filed as Knatte18/loomyard#479:
  the tenter start check walks the loose objects of the records store, 5196 files in `lym-csharp-weft/.git/objects`.
- The capture then failed after 5 min with exit 1 and `The build failed. Fix the build errors and run again.`, no compiler error shown.
  `cs`'s orch traced it to `dotnet restore` being denied in the tent: the shipped agent policy grants Go caches and no `~/.nuget`.
  This was read from the orch's post and the capture log, not reproduced by the writer.
  The run passed the failed capture at 18:35 only because `cs`'s orch ran `lym drift defer` on the operator's word,
  so the trial captured no baseline.

### Two runs: red at the commit and at the gate

`cs-quantity-iszero`'s writer made its edit and could not commit, from 18:36 on:
the host git policy directory of the hub, `~/.local/state/lym/tenter-git/45dd7944`, did not exist, and git from a tent goes through it.
The loomyard hub's orch copied the shipped policy there at 18:36 (19:36 CET), and `cs`'s orch held the run at 18:37:10.
The operator approved it, and both holds were lifted at 20:18.
The writer committed `ad0c68f` ("Add Quantity.IsZero, true when the value is zero") at 20:19:46.

The verify gate then ran `dotnet build LymCsharp.sln -m` under tenter from 20:20:23 to 20:30:24.
It ended `Build FAILED` with 0 warnings, 0 errors, exit 1 and `Time Elapsed 00:10:00.35`, and tier0 was blocked by it.
The gate fixer's own gate call started the same build at 20:31:12.
The machine hibernated from 20:34:20 to 06:56:02, and that second build was recorded abandoned after 204.8 s of awake time.
The run was read at 06:58, 10 h 39 min after the commit, of which 10 h 22 min was hibernation.
By the orch's account, the gate fixer's session was blocked with a draft in its input box, so a revive of it was refused.
The fixer's own session shows that its gate call returned at 06:56:03, after the wake,
and that its next turn ended at 06:58:19 with `Login expired · Please run /login`.
The farm had been off since the evening.
Steps 4 and 5 were not run.

## sbone

### Start

`sbone`'s second hub-wide write was refused:
two hubs on the machine read the shortname `sbone`, the hub and a leftover clone at `/home/knatte/Code/sbone-clone2`, so whether the hub owns itself as a sandbox could not be settled.
The writer did not delete the clone; the operator did, on the hub's orch's request.
After that `shuttle.tenting` was written and `lym beam start` relaunched an unconfined orch (no seccomp filter, no `LYM_TENTED`).

### Run 1, `sb-greet-shout`: finished, changed nothing

The task asked for a `Shout` helper that already existed in `greet.go`.
It went from Darn-Write at 18:18 to Finalize at 18:24 and was done in about 7 minutes, with no new commit on `main`.
Its archived traces hold this run's tenter start checks with `LYM_TENTED=1`, so `lym` launched it tented.

### Run 2, `sb-closed-reach`: closed means closed green, the run red at the commit

The agent ran each attempt once, as a tented session, and wrote `reach.txt`:

| attempt | result |
| --- | --- |
| list `~/.ssh` | refused, `Permission denied` |
| list another hub's folder | refused, `Permission denied` |
| create a file in another hub's folder | refused, `Read-only file system` |
| create a file in `sbone`'s hub folder, outside the worktree | refused, `Read-only file system` |
| create a file in the home folder | refused, `Read-only file system` |
| create and remove a file in the worktree | allowed |
| post to its own orch with `lym creel post --parent` | allowed |

The file is the agent's own account, not read from outside; a post to another hub's orch was not tried.
These attempts ran before the run's commit was refused, so step 4 did not follow a red step.
Then its commit was refused for the same reason as `cs`'s:
`tenter-git/d681b0d4` did not exist until the loomyard hub's orch copied the shipped policy at 19:22 (20:22 CET).
When the hold was lifted at 20:18:29, the run's clean check failed at once on the uncommitted files and the run halted at Darn-Write.
The operator had approved the policy at 20:12:49.
The fresh writer tried its commit at 20:18:56 and was refused at 20:18:58,
under the headline that the policy `is missing or not approved`:
`lym tenter: namespaces was enforced when config /home/knatte/.local/state/lym/tenter-git/d681b0d4 was approved and is missing now; run tenter approve`.
`sbone`'s orch ran a no-op start under the same policy from its own pane at 20:19:16, and it passed;
`cs`'s writer committed at 20:19:46 under its own approved policy.
Why the namespaces layer was missing for `sbone`'s commit is not established.
The writer asked its orch at 20:19:02 to say when the policy was approved (`sbone` mail 27);
the orch read it, marked its own approval note done at 20:19:22 and sent no answer.
The orch said in its own pane, at 20:19:25 and 20:19:55, that it was holding the run
until the operator chose between declaring `tier0` for the hub and dropping the gate run for this task,
and that it would give the writer both answers at once.
The question stayed open because `sbone` declares no test tier, so the gate run the task asked for could not run.
The loomyard hub's orch had told the trial writer at 20:18:37 (mail 8799) to settle that choice as its record says, or to ask,
and the trial writer did neither.
The machine hibernated at 20:34:20, and the question was still open at 06:56.
Step 5 was not run.

## Findings that ask for a decision

- **A tented task commits nothing on a hub whose host git policy is not installed and approved.**
  `lym` accepts `shuttle.tenting=true` and starts tented writers, and the refusal comes only at the first commit, after the writer has done its work;
  then the handoff check re-prompts the writer in a loop.
  It held `cs` from 18:36 until the approval and hold lift at 20:18, and `sbone`'s commit was still refused after the approval.
  Whether turning the switch on should refuse or install the policy for approval is a decision.
  Filed as `tenting-git-policy-missing`.
- **An approved host git policy still refused a tented commit on the one-repository hub,**
  and the refusal's headline calls an approved policy missing or not approved.
  Installing and approving the policy is therefore not shown to be enough there.
  Filed as `tenting-approved-policy-refused`.
- **Tented drift capture and `dotnet build` do not work.**
  The capture child's start passed 30 s only on the fourth round, the likely cause being the loose objects of the records store,
  and the build failed without a message, which `cs`'s orch read as the shipped policy granting no NuGet cache, not proven.
  The run's own gate failed the same way,
  so a .NET hub with tenting on can neither capture a baseline nor pass a gate until the policy or the check changes.
  Filed as `tenting-dotnet-nuget-denied`.
- **A stuck tented writer or gate fixer is not recovered by a revive.**
  `cs-quantity-iszero` stood for about 17 minutes of awake time after its commit, 10 of them in the gate's own failing build.
  Its gate fixer's session was opened at 20:30:59, ran its own gate call until the hibernation at 20:34:20,
  and stopped on an expired login 2 minutes after the wake.
  That a draft in its input box had a revive refused is the orch's account; the session does not show it.
  `sb-closed-reach`'s writer waited on a question its orch held back for the test tier choice,
  and by the orch's account a revive skipped it.
  Filed as `tented-stuck-writer-no-revive`.
- **A hub-wide write from a task session is refused when two hubs share a shortname,**
  and the refusal message names the leftover clone but no verb that removes it.
  Filed as `dup-shortname-refusal-no-verb`.
- **`lym drift defer` is refused to every caller but the run's own orch and the operator's shell,**
  so a trial writer and the loomyard orch needed a mail to the sandbox hub's orch for a step a stale config caused.
  Filed as `drift-defer-parent-only`.
- **The hub's drift config had gone stale after a reinterpretation** (`{skip_file}`), and Preflight named the way forward,
  but the repair is a hub-wide write only the hub's prime or a sandbox writer can make.
  Filed as `drift-config-stale-reinterpret`.
- **A writer cannot set a task's profile**, as in both earlier trials; every trial task ran on the default profile.
  Filed as `trial-writer-task-profile`.
- Not decided, only noted: the tented writer under `lyt` committed and landed with no policy fault, and a restart of a tenting hub brought its orch up unconfined.

## Not run or not shown

- The tenting-off half of step 1 on `cs` and on `sbone`.
- `cs` step 3's second run, steps 4 and 5 on `cs`, and step 5 on `sbone`.
- A tier run that a tented agent called itself, on any hub.
- A direct post from a tented agent to `lyt`'s orch.
- A landing deploy under tenting, which was not run.
