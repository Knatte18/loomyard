# A Python hub's task run with every gate call on Septim's farm

```yaml
date: 2026-12-07
commit: unknown
by: pyt-septim-farm-trial, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

The first trial of a Python hub's gate calls on the real farm on Septim rather than on the local host.
Before it, Python on a farm was covered only by tests against a local farm,
which provision the `uv-python` toolchain and read JUnit from real pytest (`3faabea7f`).
The operator set the bar on 2026-12-07: Python counts as fully supported only after a run on the farm.

The hub is `pyt` on Neve.
Its orch filed one darn task on the hub's `tally` package, `tally-average-word-length`, and ran it with its gate calls sent to Septim.
That orch ran the task and reported on it.
The figures below come from its `lym gate report`, the hub listener's log and the hub's gate run records,
not from this repository's run records.
The commit of the `lym` binary that ran the hub is not in those sources.

## Scope against the request

The request was for gate calls at tiers 1 and 2.
`pyt` declares no tier1 and no tier2, so every call of the run was a tier0 call.
The trial shows a Python tier on the farm, but not a tier that `pyt` does not have.

## Result

The task landed on `pyt`'s `main` as `03df02b`, with no stop, halt or chase, and no `lym` fault.

| Gate call | Tier runs | Host | Pytest passed |
|---|---|---|---|
| darn-write | 1 | Septim (farm) | 76 of 76 |
| code-burler-fix | 1 | Septim (farm) | 76 of 76 |
| finalize | 1 | Septim (farm) | 76 of 76 |
| `tiers 0 targets` | 1 | Septim (farm) | 64 of 64 |

No tier run was abandoned, none ended without a verdict, and no toolchain crashed.
No call ran on Neve.

The listener sent Septim Python 3.12.16 and uv 0.13.9 at 16:52:15 Neve time (UTC+01:00),
and logged `the farm is provisioned` at 16:52:20.

## Pytest counts

The counts are those the farm read back, with no test failed or skipped in any run.
They are in the gate run records under `.lym/gate/runs/` in `pyt`'s prime worktree, which outlive the task's worktree.
`lym gate report` does not carry them.
Each run's log shows pytest's own summary line, the farm's Python 3.12.16 toolchain and the JUnit file written on the farm.

## Pairing

Pairing `pyt` with Septim surfaced one gap, before the run, filed as `farm-pair-venv-warning`.
`lym gate farm pair` succeeded while the hub's prime had no `.venv`,
and without it the listener reads no Python toolchain,
so every tier run would have stayed on the local host with no word why.
The orch built the venv with the hub's own build command, and the run then reached the farm.
