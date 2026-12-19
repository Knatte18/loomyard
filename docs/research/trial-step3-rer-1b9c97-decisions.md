# Step 3 of the tenter trial, rerun on cs, sbone and lyt

```yaml
date: 2026-12-18
commit: 42084e2a7
by: trial-step3-rer-1b9c97-decisions, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; no tented start was refused; sbone and lyt committed and landed tented;
  cs is red, since the tent denies the loopback bind vstest needs, and its tenting is off again;
  the tent now allows local TCP (e9d520791, tent-local-tcp-blocks-vstest), and a rerun is green on cs (trial-step3-rer-c9a015-decisions);
  the session_bytes overruns are traced to tented .NET restores, and docs/tenter-network.md records their measured basis (`tent-session-bytes-overrun`).
```

A second rerun of step 3 of [the third sandbox trial](area-trial-sandboxes-round-3.md),
after [the first rerun](trial-step3-rerun-cs-sbone.md) was refused by a write probe that is now fixed.
No tented start was refused on any hub.
`cs` (C#) is **red**: no .NET test runs inside its tent.
`sbone` (a one-repository hub) and `lyt` (Go) are **green** for what each hub has configured.

Times are UTC.

| hub | task | result | error text |
| --- | --- | --- | --- |
| `cs` | `cs-quantity-isnegative` | red: drift capture, commit and build passed; every `dotnet test` failed to start its test host | `System.Net.Sockets.SocketException (13): Permission denied` |
| `sbone` | `sb-add-welcome` | green: tented start and commit, landed as `4712a75` | none |
| `lyt` | `lyt-add-praise` | green: tented start, tier0 33 of 33 and commit, landed as `e0e494b` | none |

## Setup

- The installed `lym` was built from `42084e2a7` with a clean tree.
- `shuttle.tenting` was set to `true` on all three hubs at 21:08 with `lym config shuttle --layer default`,
  run in each hub's prime through `lym sandbox`.
- One darn task per hub was released at 21:08, one run each, with no repeats.
  The `cs` and `sbone` tasks were the first rerun's, and the `lyt` task was new.
- The hubs' orchs were already live and were not restarted.

## cs

The tented drift capture ran from 21:09:01 to 21:09:08 and passed, and the tented writer committed `e27ee87`.
`dotnet build` succeeded inside the tent.
The test host then failed to start in each of the six verify runs, from 21:10:15 to 21:12:14, so tier0 ran no test:

```text
System.Net.Sockets.SocketException (13): Permission denied
   at System.Net.Sockets.Socket.DoBind(EndPoint endPointSnapshot, SocketAddress socketAddress)
   at System.Net.Sockets.Socket.Bind(EndPoint localEP)
   at System.Net.Sockets.TcpListener.Start(Int32 backlog)
   at Microsoft.VisualStudio.TestPlatform.CommunicationUtilities.SocketServer.Start(String endPoint)
```

vstest binds a loopback socket to talk to its test host, and the shipped agent policy sets `network.local_tcp: deny`.
The hub's orch held the run at 21:12:40.
The run was cancelled with `lym batten cancel` at 21:14:48, keeping its pair, and `shuttle.tenting` was set to `false` at 21:15:25.
The change did not land.

The hub's orch also reported six overruns of the policy's `session_bytes: 16384` proxy budget, about 16.7k each,
between 21:09 and 21:10.
The run kept going through them.
This report did not find them in the logs it read.

## sbone

The writer started tented, committed, and the run reached done, landing `4712a75` on the parent branch.
The hub declares no test tier, so the verify gate ran no test, and it has drift off.
`shuttle.tenting` is on.

## lyt

The writer started tented and committed, and the run reached done, landing `e0e494b` on the parent branch.
The verify gate passed its tenter start check and ran tier0 at 21:09:45, with 33 of 33 tests passing.
Its later gate calls carried that pass over the unchanged tree.
The hub has drift off.
`shuttle.tenting` is on.

## Load

`lym` records no load with a call.
These are the host's one, five and fifteen minute load averages on 12 CPUs,
read by hand around the calls and, at 21:10:00, from `sar`.

| time | call | load |
| --- | --- | --- |
| 21:08:28 | `tenting=true` on the three hubs | 6.31, 8.53, 12.29 |
| 21:08:36 | task filed on `lyt` | 5.64, 8.31, 12.18 |
| 21:08:40 | the three releases | 5.27, 8.19, 12.12 |
| 21:09:01 to 21:09:45 | tented starts, `cs` drift capture, `lyt` tier0 | not read; 5.27, 8.19, 12.12 at 21:08:40 and 5.42, 7.58, 11.58 at 21:10:00 |
| 21:10:00 | `sar` sample | 5.42, 7.58, 11.58 |
| 21:10:14 | just before `cs`'s first verify run | 6.09, 7.64, 11.56 |
| 21:10:15 to 21:13:07 | `cs` verify runs, `sbone` and `lyt` commits and landings | not read; 6.09, 7.64, 11.56 at 21:10:14 and 2.28, 6.44, 10.32 at 21:14:26 |
| 21:14:26 | after `sbone` and `lyt` were done | 2.28, 6.44, 10.32 |
| 21:14:48 | cancel of the `cs` run | 2.11, 6.14, 10.14 |
| 21:15:25 | `tenting=false` on `cs` | 4.39, 6.15, 9.97 |

## Findings that ask for a decision

- **No .NET test runs inside a tent.**
  The shipped policy denies local TCP, which vstest needs.
  Filed as `tent-local-tcp-blocks-vstest`.
- **A tented session overruns the `session_bytes` budget.**
  Filed as `tent-session-bytes-overrun`.
- **Step 3 is still owed on `cs`, whose tenting is off.**
  Whether to rerun it once a tent lets the test host bind is a decision.
- **`sbone` and `lyt` are left with tenting on.**
  Whether they stay so is a decision.

## Not run or not shown

- A tented test run or drift capture on `sbone`, which has neither configured.
- A tented drift capture on `lyt`, which has drift off.
- A tented test run that an agent called itself, on any hub.
- The repeat run on every hub.
- The load during the tented starts, the `cs` drift capture, `lyt`'s tier0, `cs`'s verify runs and the commits and landings:
  no reading was taken during them, and `sar`'s next sample after 21:10:00 is at 21:20:00.
