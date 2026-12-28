# A .NET hub's tier2 on Septim's farm restores offline and passes

```yaml
date: 2026-12-04
commit: 68436b76c
by: farm-csharp-offline-proof, darn writer on claude-opus-5-5
status: declined
outcome: >-
  declined; nothing proposed to build: it proves that `83c515604`, already landed, works,
  and found no further package to send.
  [csharp-farm-trial](csharp-farm-trial.md) (`fce7dd22f`) later restored packages that runs added, offline on the farm.
```

The proof that a .NET hub's test projects restore offline on the farm,
once the hub sends the lowest version each NuGet dependency range admits (`83c515604`).
The `lym` binary that ran both calls was built from `68436b76c`, which carries that change.
The hub is `lym-csharp` on Neve, at its commit `93bbb45`:
four projects and three NUnit test projects on .NET 10, with no `packages.lock.json`.
Its tier2 runs `dotnet test 'LymCsharp.sln' --filter 'Category!=Slow'`.
Both calls were `lym gate test --wait --all --no-carry --tier 2 --host farm` from the hub's `dotnet` directory.
The figures come from the gate's run records under the hub's `_bolt/.lym/gate/runs`.

## Result

The farm run restored every project offline and passed every test, as the local run did.

| Run record | Host | Discovered | Passed | Failed | Wall | Transfer |
|---|---|---|---|---|---|---|
| `20261204T111417Z-tier2-582117` | Neve (local) | 138 | 138 | 0 | 11.8 s | — |
| `20261204T111503Z-tier2-647026` | Septim (farm) | 138 | 138 | 0 | 14.0 s | 2.4 s |

The first call ran on Neve, because no farm was connected to the hub's listener at the time;
its record names that cause, and it stands as the local reference.
The second call, made once Septim was connected, ran on the farm.

## The package the change adds

An earlier farm call on Septim, `20261204T083801Z-tier2-2011306`, made before `83c515604` was committed,
failed the test projects' restore with `NU1301`
(`Unable to load the service index for source https://api.nuget.org/v3/index.json`).
A record's `sent_dependencies` lists the packages its call sent because the farm's cache lacked them.
The later farm call sent every package the earlier one did, and one more: `Microsoft.TestPlatform.ObjectModel@17.12.0`.
The restore now succeeds with that package sent, which fits the diagnosis that it was the missing one;
no run restored without it under the new binary to confirm that.

`Microsoft.Testing.Extensions.VSTestBridge` 1.5.3, which `NUnit3TestAdapter` 5.0.0 brings in,
depends on `Microsoft.TestPlatform.ObjectModel` at `17.12.0`.
`Microsoft.NET.Test.Sdk` 17.14.1 raises the resolved version to 17.14.1,
so each test project's `project.assets.json` lists only `Microsoft.TestPlatform.ObjectModel/17.14.1` among its libraries.
The later record's `sent_dependencies` holds both `Microsoft.TestPlatform.ObjectModel@17.12.0` and `@17.14.1`,
and the three test projects restored on the farm in 5.6 s each with no `NU1301`.
The restore's only NuGet diagnostics were `NU1900` warnings:
the vulnerability audit could not load `https://api.nuget.org/v3/index.json`,
which shows the run could not reach nuget.org, so the restore drew on the sent packages.

The later call sent fourteen packages in all, and none was missing:
no package the hub leaves out was found, so no change to the hub follows from this run.

## Other observations

- On the farm, each test assembly printed
  `VSTEST_ARTIFACTS_DIRECTORY environment variable was not found, falling back to a user-private temporary directory`.
  The local run printed no such line.
  It changed no result.
- The farm's wall time includes a restore of the projects and a build,
  while the local run found every project up to date for restore,
  so the two wall times do not compare as test speed.
