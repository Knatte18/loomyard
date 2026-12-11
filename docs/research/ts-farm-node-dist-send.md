# Sending a Node distribution to a farm that lacks it

```yaml
date: 2026-12-11
commit: 41f7fa28f
by: ts-farm-node-too-followup-f07ee1, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

A gate call whose Node version the farm lacked sent that distribution to the farm,
and the TypeScript sandbox hub's vitest tier passed there, 9 of 9, on the first run.
No change to lym was needed.

## Setup

The caller is Neve and the farm machine is Septim.
The hub is the TypeScript sandbox of [ts-farm-node-toolchain](ts-farm-node-toolchain.md), paired as that study left it,
with its code repository at `511727b`.

The Node distribution was `node-v22.23.5-linux-x64.tar.xz` from nodejs.org,
checked against the release's `SHASUMS256.txt` and unpacked in a scratch directory.
Its `bin` came first on `PATH` for the one gate call, run from the hub's prime:

```sh
PATH="<unpacked>/bin:$PATH" lym gate test --host farm --tier 0 --all --no-carry
```

No farm listener was running in the hub before the call, so the call started one, which inherited that `PATH`.

## The send

The farm's hello listed one `typescript` toolchain, `v22.24.0`, and so lacked `v22.23.5`.
The listener's trace log, with the trace field left out and `<unpacked>` for the distribution's directory:

```text
15:36:36.438 farmlisten: spawn toolchain program program=<unpacked>/bin/node args=--version
15:36:36.449 farmlisten: toolchain program ended program=<unpacked>/bin/node err=<nil>
15:37:05.337 farmlisten: a farm connected machine=septim remote=100.106.191.82:50862
15:37:05.346 farmlisten: sending a farm this machine's toolchain distribution machine=septim language=typescript version=v22.23.5 root=<unpacked>
15:37:07.027 farmlisten: the farm is provisioned machine=septim
```

The farm was provisioned 1.7 s after the send began.

## The tier result

```text
gate test: tier0 all host farm:septim wait 30.6s discovered 9 passed 9 failed 0 skipped 0 wall 2.0s exit 0
```

The wait was for the farm to dial the new listener.
The run's output does not print a Node version.
That it ran on `v22.23.5` follows from the listener's rule that each run it relays asks for the toolchain it provisions,
read in `internal/farmlisten/doc.go`.

## What the setup depends on

A listener reads the toolchain from its own `PATH` as it starts, and again at most once a minute;
a read that differs from the version it provisions drains it.
Had the hub's listener still been running with `v22.24.0` provisioned,
a call with another Node first on `PATH` would have sent nothing:
`internal/farmlisten/doc.go` says such a run stays on the caller's machine.
That case was read and not run.

## Left behind

The farm's toolchain store now holds `v22.23.5` beside `v22.24.0`.
The unpacked distribution on the caller was removed.
Once the distribution was removed, the listener's state record names its drain cause:
the anchor worktree now resolved its toolchain to `v22.24.0`, not the `v22.23.5` it provisioned.
It lost the farm at 15:37:39 and ended.
