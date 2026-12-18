# Step 3 of the tenter trial, rerun on cs and sbone

```yaml
date: 2026-12-18
commit: ef2ddaa2b
by: trial-step3-rerun-cs-sbone, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the write probe now counts no write that lands in tenter's private home (tent-probe-private-home),
  and step 3 was rerun on both hubs and lyt (trial-step3-rer-1b9c97-decisions).
```

A rerun of step 3 of [the third sandbox trial](area-trial-sandboxes-round-3.md)
on `cs` (C#) and `sbone` (a one-repository hub), after the shipped agent policy moved to tenter v0.13.0.
Step 3 is **red on both hubs**: with the approved, shipped policy, `lym` refuses every tented start.
No agent ran, so the tented drift capture, the tented `dotnet test` and a tented commit on `sbone` are still not shown.
`shuttle.tenting` is off again on both, and both trial runs are cancelled.

Times are UTC.

| hub | task | result |
| --- | --- | --- |
| `cs` | `cs-quantity-isnegative` | red: the drift capture was refused at Drift-Await; no commit |
| `sbone` | `sb-add-welcome` | red: the writer's start was refused at Darn-Write; no commit |

## Setup

- The installed `lym` was built from `ef2ddaa2b`, with tenter v0.13.0.
- Each hub's `_bolt/_tenter/grants.yaml` was byte-identical to the shipped `internal/tenting/agentpolicy/grants.yaml`,
  committed there at 19:49,
  and each host git policy under the per-user state directory's `tenter-git` was byte-identical to the shipped one.
- `shuttle.tenting` was set to `true` with `lym config shuttle --layer default` on each hub at 19:51,
  and one darn task per hub was filed and released at 19:52.
  The hubs' orchs were already live, untented, and were not restarted.

## A first halt: the policy was not approved

Both runs halted by 19:53, refused because `_bolt/_tenter` was not approved.
The approval records for that directory on `cs` and `sbone` still dated from 2026-12-16.
The operator had been given `lym tenter approve` to run from each hub's prime, with no `TENTER_CONFIG_DIR`.
Run again with `TENTER_CONFIG_DIR=<hub>/_bolt/_tenter`, at 19:55, the records matched the policy.
This was a missing precondition and is not counted as the trial run.

## The trial run: a false write refusal

At 19:56 `lym drift capture` and `lym loom resume` restarted `cs`, and `lym loom resume` restarted `sbone`.
Both were refused with the same message:

```text
the tenter policy lets a start write /home/knatte/.local/state/lym/git-shim, which only the host writes for a
session inside tenter, so no session starts under it; the approved policy is older than the shipped agent
policy, which grants no such write; way forward: …
```

The message goes on with a way forward.
It tells the operator to copy the shipped policy file to the hub's grants file and approve it again.

The message is wrong on both counts: the approved policy is the shipped one, and no start can write the host's directory.

The policy grants `read` and `exec` on `git-shim/<hash>`, inside tenter's private home.
The home is an empty tmpfs per start with `write` access,
so the parent `git-shim` exists in the tent as a directory of that tmpfs.
The write probe (`internal/tenting/writeprobe.go`) prints a directory's identity
only for a new entry at a missing path or a link.
For a directory that exists it prints `-`, and `writableOf` then counts the write without comparing identities.

One start run by hand with `lym tenter run`, under `cs`'s approved policy and the same placeholder values,
showed both sides:

| directory under `~/.local/state/lym` | host device and inode | in the tent | a new file in the tent |
| --- | --- | --- | --- |
| `.` | `66306:45502707` | `65:9` | made, and absent on the host |
| `git-shim` | `66306:46421043` | `65:11` | made, and absent on the host |

The state directory itself is also among the paths the probe guards.
A fix for the shim root alone would therefore be expected to meet the same refusal on it; that was not run.

`lyt` had `shuttle.tenting` on with the same policy file, so the same refusal was expected there.
No start on `lyt` was run, and its switch was turned off at 19:57.

No repeat run was made, since it would meet the same check.

## Findings that ask for a decision

- **Every tented start is refused on tenter v0.13.0.**
  The write probe takes a directory of tenter's private home for the host's.
  Filed as `tent-probe-private-home`.
- **Step 3 is still owed on `cs` and `sbone`, and `lyt` has tenting off.**
  Whether to rerun it, and turn `lyt` on again, once the probe is fixed is a decision.

## Not run or not shown

- A tented agent session, drift capture, `dotnet build`, `dotnet test`, commit or landing, on either hub.
- The repeat run on either hub.
- Any start on `lyt`.
