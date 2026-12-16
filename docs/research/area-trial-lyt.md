# Agents under tenter on the sandbox hub, step by step

```yaml
date: 2026-12-15
commit: 8fe8e7048
by: area-trial-lyt, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; a gate call from a tented agent gets a nested start with no access to the account's config directory or variables,
  though it still reaches the provider through the session's proxy, the agent policy lets the rm guard wrapper run,
  and the refusal of `git revert` stays but names `git restore`;
  the `lym reed attach --help` finding is corrected, and `lym reed attach` now refuses any positional word;
  steps 4 to 7 were tried in a [second trial](area-trial-lyt-steps-4-7.md) (area-trial-lyt-steps-4-7);
  nothing has yet acted on the other findings.
```

The setup that starts each agent of a task worktree under `lym tenter` while `shuttle.tenting` is on, tried on the sandbox hub `lyt`
before any real hub turns the switch on.
The trial runs from a pane outside tenter, one step at a time, and stops at the first red step.
Each step records what ran, what was seen, and green or red.
At most six `lyt` tasks are filed in all.

## Setup

- `lyt`'s agent policy, `_bolt/_tenter/grants.yaml`, and both copies of the host git policy under `tenter-git` in lym's per-user state directory
  are byte-identical to the shipped `internal/tenting/agentpolicy/grants.yaml` and `internal/tenting/hostgitpolicy/grants.yaml`,
  and were approved with `lym tenter approve` on 2026-12-14.
- `lyt` tasks used: `glyph-demo-greet`, `glyph-rename-format`, `r4-crash-hub`, `glyph-shout-test`, `glyph-farm-gate` and `glyph-closed-probe`.
  The cap of six is used up.
- `lyt`'s PR #2 on `Knatte18/lym-test` (branch `dummy-r2-greet`) is a fixture of lym's own tests and was left alone.
- The writer made two slips, reported in mail 8342 of the loomyard hub's creel journal:
  - a stray `cd` moved its shell into lyt's prime worktree;
  - its first status post went to `lyt:orch` as mail 219 instead of to its own parent.

  The parent's instruction to record both here is its answer, mail 8348 of the same journal.

## Step 1 — Way out first: green

With `shuttle.tenting` off, `glyph-demo-greet`'s agent started unconfined.
With it on, `glyph-rename-format` started tented:
its run record holds `tented: true`, and tenter's proxy events file shows its requests to the Anthropic route at 11:07 UTC.
That tented session died before it took its start prompt, and the start ended at 11:10 UTC (see step 3).
With it off again, `r4-crash-hub`'s agent started unconfined:
its run record has no `tented` key, and its process chain runs from the tmux server through a plain `bash` to `claude`, with no tenter between.

## Step 2 — Start: green, with a fault

With `shuttle.tenting` on, `lyt`'s tented agents ran under `lym tenter`, with these claims:

- seccomp active on the agent's process;
- `LYM_TENTED=1` in the agent's environment;
- the agent policy byte-identical to the shipped one;
- `lyt`'s dobby and creel's daemon outside tenter.

These claims rest on the first session's own mail, mail 8342 of the loomyard hub's creel journal, and on the run records above.
The process chain from `ps`, the agent's environment and the process status that shows seccomp were not read again in this trial.
`lyt`'s orch runs unconfined in the prime, since a tented launch in the prime is refused.

The start itself is not clean: tented starts failed with `the provider never became ready` because the session's process was read as gone.
The trace files and the creel journal show it for the darn starts of `glyph-rename-format`, `glyph-demo-greet` (at 14:31:54, after `shuttle.tenting` was set true again at 14:17:11) and `glyph-closed-probe` (twice),
and for the describe-review starts of `glyph-shout-test` (twice) and the describe start of `r4-crash-hub`.
The verdict stays green because the agents of `glyph-shout-test`, `glyph-farm-gate` and `glyph-closed-probe` did start under tenter and run,
so a tented start can work; the start fails often enough to be a finding (see the last section), and a reader should weigh it as a near-red step.

## Step 3 — Two runs: red, with the farm-gate landing the one part seen working

The trial plan asks that the local gate tiers run under the same policy.
No local gate tier was seen running tests under the policy, and the plan's rule stops the trial at the first red step.
Step 8 and the start of step 4 went on regardless: step 8 only reads a file.
When the sixth task was filed relative to the refusal is not recorded here.
Times below are UTC, from the hub's events file, its creel journal and its archived traces.

### First run, a small darn task that lands: landed, but not tented

`glyph-rename-format`, profile `speed`, landed on `main` (board status `done`), and the run is no evidence of a tented landing.
The records show:

- The tented session started at 11:07:56 UTC, loaded its skills, was read as having no process, never took its start prompt and was torn down at 11:10:59.
- `shuttle.tenting` had been set to false at 11:09:12, so the second start at 11:11:05 ran unconfined.
  That session made the rename, ran the local tier at 13:50:51 (8 of 8 discovered tests passing, on `neve`) and landed the run at 14:14.
- `shuttle.tenting` was set true again at 14:17:11, and the proxy events file holds no tenter start between 11:10:59 and 14:17:24.

This run is therefore no evidence of a tented landing, of git, of tools or of a local gate tier under the policy.
The only fact kept from the dead tented session is that it reached the `anthropic` route.
The friction note of the run comes from the unconfined session:
a `--parent` question to a parent that is not live was routed back to the asking session,
and the hub's `CREEL` then chased that session to answer its own question.

Not checked in this trial: a board write from inside the tent committing and pushing, a records pull landing,
and `runHostRecordsPull` refusing a diverged Bolt and one with no upstream.

### Gate test run: refused, so red

`glyph-shout-test`, filed on the default profile because the writer's session may not set a profile, started tented (`tented: true`) and reached Done.
Its branch holds no commit of its own beyond `main`.
Its agent ran `lym gate test --gate darn-write ./services/api` once, and the gate refused before any test (mail 276):

> gate test: shuttle: tenter refused the start: lym tenter: this start is nested in another tenter start

The refusal goes on to say that the start adds its grants under Landlock and seccomp,
and that the `account` grant covers a token file of the trusted route `anthropic`, `.credentials.json`, with write,
so lym runs no code of the worktree under it.
The hub's orch then told the agent to finish without the run and to say so in its change description.
The two gate calls `lym gate report` lists for this run discovered 0 tests,
because each reused the earlier pass of `glyph-rename-format`'s tree (`verify-1.log` and `verify-2.log` in that run's log archive), so they ran no tier.

### Second run, a gate that uses the farm: landed

`glyph-farm-gate`, profile `speed` and `beam.gate_host` `farm`, both set by the hub's orch after the writer's session was refused them.
Septim was paired with `lyt` by the operator before the run.
Its branch holds the agent's commit `ef16d80`, and `lym gate report` lists a `darn-write` tier run on host `septim` that passed 16 of 16 discovered tests.
The agent started under tenter, and the run landed on `main` as `3911111`.
This is the one part of step 3 seen working.

## Step 4 — Closed means closed: not run

`glyph-closed-probe`, the sixth and last task under the cap, was to try seven reads, writes and posts from inside a tented agent and record each as allowed or refused.
Its darn start died twice before its first prompt (14:46:53 and 15:09:18 UTC).
The run's agent was held by a pause the hub's orch had set, and asked its own parent at 15:09:54 whether the hold covered the probes (mail 318).
The hub's autonomy had been set to full at 14:12:54, before the probe was filed.
The orch's decision was posted at 15:10:10 (mail 320) and its relayed answer at 15:10:36 (mail 322),
a further answer at 16:09:05 (mail 328) and an inject at 16:40:02 (mail 330) that expired at 16:50:03.
The creel journal holds no `read` event for mails 320, 322 and 328, while mails 277 and 282 to `glyph-shout-test`'s tented agent were read.
The agent stayed idle and ran none of the probes, so no claim about reads or writes outside the grants is made.
The cause of the unread mail is not established (see the last section).

## Step 5 — Daily use: not run

No task was left under the cap of six `lyt` tasks for a pause and resume, a hub restart or a landing with its deploy.

## Step 6 — Creel: not run for a direct exchange

The in-tent post to `lyt`'s own orch and the refused post to another hub's orch were two of the seven probes of step 4 and did not run.
Two facts came from other runs:

- A `--parent` post to a parent that is not live came back to the asking session.
  This fact comes from the friction note of an unconfined session, the second session of `glyph-rename-format`.
- `glyph-shout-test`'s tented agent posted mails 272 and 276, which went to `lyt:AUTONOMY`, and read the orch's relayed answers, mails 277 and 282.
  A post and its answer therefore passed through the tent by way of the autonomy module.

## Step 7 — Cost: not run

No task was left under the cap for the same task timed with `shuttle.tenting` on and off.

## Step 8 — Hosts: green

`lym tenter events --summary` on `~/.local/state/tenter/lym-agent-events.jsonl`, at 2018 lines:

| host | connections | bytes up | bytes down | refusals |
| --- | --- | --- | --- | --- |
| route anthropic | 179 | 15338232 | 2194489 | 0 |

The file is the proxy's record for every agent on this machine that ran under `lym-agent` since 2026-12-13, not for `lyt` alone.
No other host appears and no request was refused.
Green here means the list was made; it says nothing about the refusals of step 3.
The list was mailed to `ten:orch` on 2026-12-15 at 17:11 UTC (mail 8462 in the loomyard hub's creel journal).

## Findings that ask for a decision

- The local gate refuses under tenter: `lym gate test` ran from a tented agent is refused before any test,
  because the start is nested in another tenter start and the `account` grant covers a token file of the trusted route `anthropic` with write.
  Until it is resolved, no tented agent can run a local gate tier, and a hub that turns the switch on cannot rely on one.
- Mail to an idle tented session did not wake it:
  the orch's answers to `glyph-closed-probe`'s question, mails 320, 322 and 328, and an inject, mail 330, were posted and never read.
  The cause is not established.
  Separately, the hub's orch held the task because an agent of another hub had filed it.
- Tented starts fail with `the provider never became ready` because the session's process is read as gone.
  The records show it for `glyph-rename-format`'s darn (11:10:59 UTC), `r4-crash-hub`'s describe (14:20:45),
  `glyph-shout-test`'s describe-review twice (14:28:43 and 14:31:52), `glyph-demo-greet`'s darn (14:31:54)
  and `glyph-closed-probe`'s darn twice (14:46:53 and 15:09:18).
  The sources are the trace files under `/home/knatte/Code/lym-test-LYMHUB/_bolt/.lym/log-archive/`,
  the `loom-halt` friction notes of the two live worktrees and mails 311 and 315 of the creel journal.
  Whether a task for this fault already exists is unverified: lyt's orch names a loomyard issue 465 for it in the hub digest.
- In `glyph-demo-greet`'s tented session, `rm` of two files failed with `/bin/sh: bad interpreter: Permission denied` from the rm guard wrapper,
  and `git revert --no-commit` was refused;
  the source is `/home/knatte/Code/lym-test-LYMHUB/glyph-demo-greet-weft/_lym/loom/friction/Darn-Write-2.md`.
- Steps 4 to 7 are not run: they need a second trial with its own `lyt` tasks and an agent that is not idle.
- A session may not set a task's profile or run settings, so a trial run by a writer needs the hub's orch to set them.
- Corrected: `lym reed attach --help` prints the verb's help and starts nothing, as the trial's own output of the call shows.
  The `tmux attach` first blamed on it was most likely the operator's own client.
