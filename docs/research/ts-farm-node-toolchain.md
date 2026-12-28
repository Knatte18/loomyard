# A TypeScript hub's vitest tier on the farm

```yaml
date: 2026-12-11
commit: 42127bb98
by: ts-farm-node-toolchain, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the send of a Node distribution, which the study did not exercise, was then run and seen
  (`ts-farm-node-too-followup-f07ee1`).
```

The TypeScript sandbox hub of [typescript-hub-trial](typescript-hub-trial.md) was paired with the farm,
and its vitest tier passed there, 9 of 9.
No change to lym was needed.
The farm already held the Node distribution, so the trial did not see it being sent.

## Setup

The caller is Neve and the farm machine is Septim, which already served other hubs of the caller.
The hub's code repository was at `511727b`.
Its gate had one vitest `tier0`, the guide's build step, and `gate.farm.enabled` with `gate.farm.toolchains: [typescript]`.

`node` on the calling shell's `PATH` resolved through fnm's links to
`~/.local/share/fnm/node-versions/v22.24.0/installation/bin/node`, in an official Node distribution.
In the earlier trial it was the apt package's `/usr/bin/node`.

## What was run

Each command ran from the hub's prime.

| Command | Result |
|---|---|
| `lym gate farm pair --ssh ssh://lymfarm@<farm>:2222 --listen <caller>` | Paired, and no toolchain was reported unreadable. The farm already trusted the key and held the hub's packages, so it needed no setup step. |
| `lym gate test --host farm --tier 0 --all` | Ran nothing: it reused an earlier local pass of the same tree. |
| `lym gate test --host farm --tier 0 --all --no-carry` | Ran on `farm:septim`: 9 discovered, 9 passed, wall 4.2 s. |

The third row is the one tier run sent to the farm.
Its build step installed 52 packages from the lock in the farm run's tree and type checked,
then vitest ran the three test files and wrote its JUnit file, from which the caller counted the tests.

## The node-dist toolchain

The listener's state record listed `typescript` `v22.24.0` as provisioned and as held by the farm.
Its log has the farm provisioned 28 ms after it connected, with no line for a toolchain sent.
So the farm held that version before this hub connected.

A farm runs a named version only from its own toolchain store, which a caller's stream fills.
So the distribution the run used had been sent earlier.
Another hub on the caller names `typescript` among its farm toolchains and had `v22.24.0` provisioned,
but no log that was searched records which listener sent it, or when.

## The earlier local placement

The earlier trial's tier runs stayed local with the cause `gate.farm.listen is empty`:
the hub was not paired.
Pairing is the step [gate-farm.md](../guides/gate-farm.md) names, and `lym gate farm pair` wrote that key.

## Not exercised

- The send of a Node distribution to a farm that lacks it.
- A narrowed scope, a failing test, or a gate call from a task worktree on the farm.
- The refusal of a system node, which is read from `internal/farmlisten/node.go` only.
- Browser tests, which are outside what lym supports.

The hub stays paired: its `gate.farm.listen` and `gate.farm.ssh` are set, and the pairing started its farm listener.
