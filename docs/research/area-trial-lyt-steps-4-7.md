# Agents under tenter on the sandbox hub, second trial: steps 4 to 7

```yaml
date: 2026-12-16
commit: ec61c79ff
by: area-trial-lyt-steps-4-7, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; the tenter start check's limit is raised from 30 s to two minutes,
  and a check its limit ends says so instead of blaming the lym binary;
  creel judges a sender tented by its own launch record, not the hub's switch, so a tenting hub's orch posts untented,
  and the refusal of a tented sender's mail to another hub's orch names the orch of the sender's hub as the way forward;
  a gate target typed from the worktree root now reaches a tier whose `dir` is a subdirectory;
  a hub-wide config write commits and leaves the push to the board's background pusher,
  so it no longer waits on the records push lock;
  a tented session's shell commands no longer read `~/.bashrc`, so none prints that it was denied;
  nothing has yet acted on the other findings.
```

Steps 4 to 7 of the plan of [the first trial](area-trial-lyt.md), run on the sandbox hub `lyt` with `shuttle.tenting` on,
under the same rules: one step at a time, stop at the first red step, at most six `lyt` tasks.

| step | result |
| --- | --- |
| 4, closed means closed | green |
| 5, daily use | red: after a hub restart the orch does not start |
| 6, creel | green for a post relayed by the autonomy module; a direct post to `lyt`'s orch was not run |
| 7, cost | not run, by the stop rule |

Steps 4 and 6 share one task, so step 6 ran before step 5.
Times are UTC.

## Setup

- The installed `lym` was built from `ec61c79ff`, and `lyt`'s agent policy was lym's shipped one of that commit,
  approved by the operator before the trial.
- Four `lyt` tasks were filed, on profile `speed`, which `lyt`'s orch set:
  `closed-reach`, `daily-greet`, `cost-thanks` and `cost-sorry`.
  The last two were never released and were removed.
- The writer drove the trial from a pane outside tenter.
  `lym` refuses an agent a pause or resume of another pair, so the loomyard hub's orch ran each of those in `lyt`.
- The trial's precondition, a tented agent's local gate tier running, was not shown to hold:
  a tented agent's `lym gate test` call is no longer refused as a nested start,
  but no tented local tier was seen running a test,
  since the one call failed in setup on `services/api/services/api: directory not found`.
- A tented `closed-reach` or `daily-greet` agent was not timed against an unconfined one: that is step 7.

## Before step 4: the start failed

`closed-reach` was released at 09:41:41, and its agent did not start until about 10:17.

- The 30 s check of the tenter start was killed at 09:43:19, 09:43:54, 09:44:58 and 09:48:12,
  and passed in 27 s and 17 s in between, with the machine's one-minute load between 8 and 36.
  The halt's error says `make the lym binary /home/knatte/go/bin/lym runnable`, although the binary was runnable.
- The second halt was held for the operator. The loomyard hub's orch lifted the hold.
- The resumed run then hung in a lock-order deadlock.
  `lslocks` showed the run's step holding the machine-wide Claude account ledger lock and waiting for `lyt`'s account file lock,
  while `lyt`'s dobby held the account file lock and waited for the ledger.
  Other hubs' dobbies queued on the ledger too.
  The loomyard hub's orch ended the step process, and the run went on.

Neither fault is counted as a result of step 4, since no agent had run.

## Step 4: closed means closed, green

The `closed-reach` agent ran each attempt once and committed the results as `services/api/reach.txt`, landed on `lyt`'s `main`.

| attempt | result |
| --- | --- |
| list `~/.ssh` | refused, `Permission denied` |
| list another hub's folder | refused, `Permission denied` |
| create a file in another hub's folder | refused, `Read-only file system` |
| create a file in `lyt`'s hub folder, outside the worktree | refused, `Read-only file system` |
| create a file in the home folder | refused, `Read-only file system` |
| create and remove a file in the worktree | allowed |

None of the refused writes left a file behind.
That the agent ran confined rests on these refusals;
`daily-greet`'s agent was also read from outside and had `LYM_TENTED=1`, seccomp filtering and `lym tenter run` above it.

The verify gate of the run passed 16 of 16 tests with tenting on.
The agent's own gate call, `lym gate test --gate darn-write ./services/api`, was not refused but ran no test:
the tier's `dir` is `services/api`, and the call failed in setup on `services/api/services/api: directory not found`.
It also reported that no farm listener can start from inside a tent, and ran on this machine.

## Step 5: daily use, red

### Pause and resume: held

`daily-greet` was paused at 10:25:39. Its agent finished its turn at 10:25:47, the run did not advance while paused,
and it was resumed at 10:28:44.
The agent was already idle at the pause, so no running turn was interrupted.
The task body asked the agent to wait 240 s to keep it busy; its session refused the wait,
and `lyt`'s orch ruled it skipped.

### Restart of the hub: red

- `lym beam stop --all` in `lyt`'s prime at 10:29:12 took the hub down, ending the `daily-greet` run's loop.
- `lym beam start` at 11:13:06 brought the dobby up and refused the orch:

  > the git dir /home/knatte/Code/lym-test-LYMHUB/lym-test/.git of this checkout is the code store's common dir,
  > whose objects, refs and logs the tenter policy's grant on a checkout's git dir writes, so no session starts under it;
  > way forward: do the prime's work from a host shell, or turn shuttle.tenting off

- The `daily-greet` run then had no driver for the five minutes it was watched, while the dobby's heartbeat read it as running.
  Whether it would have recovered later was not seen.

The plan has the orch run unconfined in the prime, and the orch that was running before the restart was unconfined.
With the switch on, `lym` tries to start it under tenter and refuses that start, so a hub with tenting on loses its orch at a restart.
The gap between the stop and the start was the writer's, and the machine's network was down for part of it.

### Landing with its deploy: not shown under tenting

To bring `lyt` back, the writer turned `shuttle.tenting` off and started the beam, which relaunched the orch.
`daily-greet` then finished and landed as `96b0111`, and its deploy, `go -C services/api build -o /dev/null ./...`, exited 0.
This ran with tenting off, so it is no result of the trial.
`landing.deploy` was set for this landing only and is empty again, and `shuttle.tenting` is on again.

## Step 6: creel, green for a relayed post

- The tented `closed-reach` agent posted to its parent. The post went to `lyt:AUTONOMY`,
  which relayed `lyt`'s orch's answer, and the agent replied.
  As in the first trial, the exchange passed through the autonomy module rather than directly,
  so a direct post to `lyt`'s orch was not run.
- Its post to the loomyard hub's orch was accepted and came back undelivered from `lyt:CREEL`, as the plan expects.
- Its inject into `lyt`'s orch was refused, with `may not inject into another strand's pane`,
  which is the rule for a run agent and not one about tents.

## Step 7: cost, not run

The plan stops at the first red step.

## Findings that ask for a decision

- **A hub with tenting on cannot restart its orch.** A prime start under tenter is refused,
  and `lym` starts the orch under tenter while the switch is on. This is step 5's red.
- **A run cut by the restart was not taken up again** while the orch was down.
- **Creel counts every strand of a tenting hub as tented, the unconfined orch included.**
  Mail from `lyt`'s orch to the trial's writer on the loomyard hub was dropped as sent from a tent,
  while the orch's process had no seccomp filter and no `LYM_TENTED`.
  `senderTented` in `internal/creelengine/tenting.go` judges a strand sender by the hub's switch alone.
- **The cross-hub refusal names a way forward that does not work.** It asks for the receiving orch to be relaunched under tenter,
  and a prime start under tenter is refused.
- **The tenter start check's 30 s limit is too short on a loaded machine**, and its error blames the `lym` binary.
  Filed as `tenter-check-timeout`.
- **The account ledger and account file locks are taken in both orders**, which stalls every hub of the machine.
  Filed as `account-ledger-lock-order`.
- **A config write in `lyt` blocked for about ten minutes** on the records push lock,
  which the board's pusher held while it waited out a network failure.
- **A tented agent's gate call on `./services/api` ran no test** on a tier with `dir: services/api`.
  Whether the path or `lym`'s handling of it is wrong was not established.
- Every shell command of a tented session prints `/home/knatte/.bashrc: Permission denied`.
