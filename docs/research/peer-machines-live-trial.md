# Peer machines on real machines: Neve sends a gate tier run to Septim under WSL2

```yaml
date: 2026-12-19
commit: 0bcba8d75
by: peer-machines-live-trial, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the own-user start probe's failure on a native Linux machine, on a WSL-only interop check
  and a swap check whose way forward is WSL-only, is filed as farm-probe-wsl-only-on-wsl;
  nothing has yet acted on the silent hub-less re-approve or the missing version verb,
  and a revoke's own refusal is still unproved live.
```

The first run of the peer-machines code on two real machines at home, on one LAN.
Neve, a Kubuntu laptop, is the sending hub; Septim, a Windows 11 desktop with lym under WSL2, is the serving machine.
The fake-based tests prove the code paths; this trial checks the OS pieces they stand in for.
The operator ran every `lym peer` step that approves or starts anything from a host shell on each machine,
since an agent session may not change which work a machine takes or hands out;
the gate calls ran from an agent session on Neve.
OSL46, the planned second sender, was not tried: the trial's cap was one pair of machines.

## Result

One tier 1 gate call from Neve ran on Septim and passed, once Septim's approval of Neve named the hub.
The peer link came up over SSH with mail, so the link's `authorized_keys` lines admitted the link.
sshd's drop-in held on Septim, the farm-user machine; Neve, in own-user mode on port 22, has none.
After a revoke on Septim the next call was refused, but its refusal named a release deploy to Septim, not the revoke.
Three faults or gaps showed on the way:

1. **A re-approve that names no hub warns of nothing.**
   Septim's first `lym peer approve neve` named no hub and printed a plain approval;
   step 2 gives why it reads as a re-approve.
   The gate call that followed was refused, and only that refusal said Septim takes no work for the hub.
2. **The own-user start probe fails a native Linux machine and names WSL settings as the way forward.**
   On Neve, Kubuntu with no WSL, the own-user farm server failed its start probe on two checks:
   `/proc/swaps` lists `/swapfile`, and `/etc/wsl.conf` lacks `[interop] enabled=false`.
   The interop check is WSL-only.
   The swap check guards a run's in-memory files on any machine,
   but its way forward is WSL-only too, naming `.wslconfig`.
   Filed as `farm-probe-wsl-only-on-wsl`.
3. **No `lym version` verb.**
   `lym version` and `lym --version` both answer an unknown command or flag,
   so the WSL2 check used `uname -r` and `lym machine` in its place.

## Steps

### 1. `lym peer start` on each machine

| Machine | Mode | SSH port | Outcome |
| --- | --- | --- | --- |
| Neve | own-user | 22 | peer service started; `lym-peer-service.service` and `lym-farm-server.service` written and enabled; the farm server failed its start probe (fault 2) |
| Septim (WSL2) | farm-user | 2222 | `nothing else to do` once the operator took the root steps it named |

Before the operator's run, `lym peer join septim` on Neve named the peer service as not started here,
no meeting with Septim yet, and Septim's approval of Neve as the operator's step there.
Septim serves in farm-user mode, so its run never reached the own-user runner,
and neither the subordinate ids through `newuidmap` and `newgidmap` nor the own-user tmpfs and home mask were exercised on it.
Neve's own-user runner stopped at its start probe, so neither was exercised there either.
The forced commands and `permitlisten` restrictions of the `authorized_keys` lines were not exercised,
since no call tried a command or a forward outside them.

What else this step covers:

- Septim's root steps: the operator took those `lym peer start` named; their names were not captured.
- Neve's root steps: whether its `lym peer start` named any was not captured.
- Repeated starts: Septim's `lym peer start` answered `nothing else to do` after the root steps;
  whether Neve's was run again until it named none was not captured.
- Septim's own-user start probe: not run, since Septim serves in farm-user mode, so none of its named checks is recorded.
- `uname -r`, `lym machine` and `lym machine start` on Septim: their output was not captured.

### 2. Approval both ways

| Call | Machine | Printed |
| --- | --- | --- |
| `lym peer approve septim` | Neve | `approved: septim`, `default_slots 1`, `peers 1`, `pool_slots 1`, `threads 12` |
| `lym peer approve neve` | Septim | `approved: neve`, `default_slots 2`, `peers 1`, `pool_slots 1`, `threads 16` |
| `lym peer approve neve --hubs https://github.com/Knatte18/loomyard.git --slots 8` | Septim | `approved: neve`, `default_slots 2`, `peers 1`, `pool_slots 8`, `threads 16` |

The third call followed the refusal in step 3.
Its 8 slots match the farm link Septim served before the peer link.
The refusal's own way forward named `--slots 1`.

Neither of the first two outputs holds `pairing_code`, which the approve of a pending offer adds to its result.
The reading that fits is that both changed an already-approved peer.
With no token and no pending offer, such an approve asks for no yes,
takes no hub without `--hubs` and sets the cap to 1 without `--slots`, as `docs/guides/gate-farm.md` documents.
On Neve, `lym peer list` showed `septim` as `approved here` before the operator's run.
Whether Septim's record already held `neve` then was not captured.

What `lym peer join neve` on Septim said each side lacks was not captured.
Septim's offer token named no host, as a WSL distribution's token does by design:
it names a login user and port, and discovery fills in the host.
The `lym peer offer` call that printed it and the rest of what it named were not captured.

After the approvals, `lym peer list` on Septim listed `neve`.
Only the name was captured, not the entry's slots, hubs, link or mail state.
On Neve it listed `septim` as `approved here`, linked, with mail, 1 slot, `ssh://lymfarm@<Septim's tailnet address>:2222`,
and no hubs, since Neve approved Septim to send no hub's runs here.

### 3. One tier 1 run on Septim

The call, from Neve: `lym gate test --host farm --tier tier1 --no-carry ./internal/agentname`.

Its first attempt, at 10:14:37Z, ran no test and answered in 2 s:

> the farm on septim takes no run of this hub since 2026-12-19T10:13:49Z: septim accepts no work for hub https://github.com/Knatte18/loomyard.git from peer neve; way forward: the operator runs `lym peer approve neve --hubs https://github.com/Knatte18/loomyard.git --slots 1` on septim from a shell outside any lym session

After the third approve of step 2, the same call at 10:16:03Z ran on Septim:

| Host | Wait | Tests | Passed | Failed | Skipped | Wall | Exit | Whole call |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `farm:septim` | 1.3 s | 47 | 47 | 0 | 0 | 1.5 s | 0 | 4 s |

This repeat crossed the trial's cap of one gate call per step and no repeats.
It was made because the first call was refused before it ran any test.

### 4. Revoke

The operator ran `lym peer revoke neve` on Septim, which printed `revoked: neve` and a note:
the peer's ports stay parked until the machine's next boot after the drop-in's root step, and a forward the peer holds ends within a minute.
About a minute later, at 10:24:44Z, the same gate call from Neve was refused in 1 s, but for another cause:

> the farm on septim takes no run of this hub: the farm machine takes this machine's release 1797675784850381269 by a deploy over SSH, which restarts its server; way forward: wait for it to connect again

Neve's `lym peer list` then showed `septim` approved here but neither linked nor with mail.
The call ran no test and its refusal names a way forward, but not the revoke as its cause:
whether a revoked peer's next `--host farm` call names the missing approval is still unproved on real machines.
The operator approved Neve again afterwards, since Septim's farm serves the hub's gate runs.
