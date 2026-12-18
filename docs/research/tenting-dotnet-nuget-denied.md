# Why dotnet restore and build fail inside a tent on the C# sandbox hub

```yaml
date: 2026-12-18
commit: b9ef024ac
by: tenting-dotnet-nuget-denied, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the shipped agent policy took tenter v0.13.0's private `/tmp` and home, in which NuGet keeps its own config,
  and a read-only grant on `~/.nuget/packages`.
```

On the C# sandbox hub `cs`, a tented drift capture failed with `The build failed` and no compiler error,
and a tented `dotnet build LymCsharp.sln -m` ended `Build FAILED` with 0 errors after 10 minutes
([the third sandbox trial](area-trial-sandboxes-round-3.md)).
The reading then was that the shipped agent policy grants no `~/.nuget`.
This study finds two causes, one behind the other:

1. **MSBuild's worker nodes cannot bind their pipe.**
   Each worker node binds its named-pipe socket at `/tmp/MSBuild<pid>`, a path MSBuild fixes whatever `TMPDIR` says,
   and the policy grants nothing on `/tmp`.
   Every node dies at startup, and the parent waits 30 s on each before it launches another,
   until the build ends at 10 minutes with no error.
   This is the failure the trial saw; restore never started there.
2. **NuGet cannot read the user's config.**
   With the nodes running, restore fails in seconds on `Access to the path '/home/knatte/.nuget/NuGet/NuGet.Config' is denied`,
   once per project.

Granting both, and nothing else, lets restore and build pass inside the tent.

Times are UTC.

## Setup

- The solution is `cs`'s `dotnet/LymCsharp.sln` at `93bbb45`, the base the failed capture built on.
  Each build ran in a fresh `git archive` of that commit, with no `obj` or `bin`,
  as a task worktree starts, in an untracked directory of a linked worktree of this repository.
  The directories and the policy copy were removed after the last build.
- Every build ran `dotnet build LymCsharp.sln -m -v:diag` with `MSBUILDDISABLENODEREUSE=1` and `DOTNET_CLI_USE_MSBUILD_SERVER=0`,
  the variables the gate sets for its builds, on .NET SDK 10.0.116.
- The tented builds ran `lym tenter run` by hand, with `TENTER_CONFIG_DIR` naming the config directory
  and a `--set` value for each placeholder the policy declares:
  `bolt` and `hub_dir` named `cs`'s Bolt checkout and hub directory,
  the worktree, records and git placeholders named the linked worktree the builds ran in and its records worktree,
  `account_dir` an empty directory, `login_file` a file outside every grant, and `tmpdir` an empty directory.
  lym's own start check did not run, since no lym verb starts a build tented on a sandbox hub.
- The first tented build and its repeat read `cs`'s approved `_bolt/_tenter/grants.yaml`, unchanged.
  The second and its repeat read a copy of it with the trial grants added, which the operator approved with `lym tenter approve`.
- The refusal records are the build's diagnostic log, MSBuild's communication trace (`MSBUILDDEBUGCOMM=1`),
  and the proxy events file the policy names, `~/.local/state/tenter/lym-agent-events.jsonl`.

## The builds

| build | policy | start, end | result |
| --- | --- | --- | --- |
| untented | none | 06:47 | succeeded in 8.1 s, 0 warnings |
| tented 1 | `cs`'s | 06:48:08, 06:58:09 | `Build FAILED`, 0 warnings, 0 errors, `Time Elapsed 00:10:00.26` |
| tented 1, repeat with the communication trace | `cs`'s | 06:58:51, 07:08:52 | the same, `00:10:00.50` |
| tented 2 | `cs`'s and `/tmp` `[socket]` | 07:12:41, 07:12:46 | `Build FAILED`, 7 errors, all the denied `NuGet.Config` read, `00:00:04.41` |
| tented 2, repeat | `cs`'s, `/tmp` `[socket]`, `NuGet.Config` and `~/.nuget/packages` `[read]` | 07:44:59, 07:45:25 | succeeded, 6 warnings (NU1900), 0 errors, `00:00:25.17` |

### Cause 1: the worker nodes' pipe in /tmp

The untented build ran its projects' restore checks in parallel within the first second.
Tented build 1 ran every project on node 1:
the first project's restore check started at once, the second 5 minutes later, and the `MSBuild` task of the restore failed at 10 minutes.
Its task summary spent 600,116 ms in that one `MSBuild` call.

The repeat's communication trace shows why.
The parent launched each worker node and tried to connect to its pipe:

```text
Attempting connect to PID 48 with pipe /tmp/MSBuild48 with timeout 30000 ms
Failed to connect to pipe /tmp/MSBuild48. The operation has timed out.
Could not connect to node with PID 48; it has exited with exit code 134. This can indicate a crash at startup
```

It launched 110 nodes in the 10 minutes, and each wrote the same failure file:

```text
System.Net.Sockets.SocketException (0xFFFDFFFE): Unknown socket error
   at System.Net.Sockets.Socket.DoBind(EndPoint endPointSnapshot, SocketAddress socketAddress)
   at System.Net.Sockets.Socket.Bind(EndPoint localEP)
   at System.IO.Pipes.NamedPipeServerStream.SharedServer..ctor(String path, Int32 maxCount, Boolean isFirstPipeInstance)
   ...
   at Microsoft.Build.BackEnd.NodeEndpointOutOfProcBase.InternalConstruct(String pipeName)
   at Microsoft.Build.Execution.OutOfProcNode.Run(Boolean enableReuse, Boolean lowPriority, Exception& shutdownException)
```

`TMPDIR` pointed at a granted directory in every tented build, and the pipe path ignored it.
No build error names the crash, so the log ends with 0 errors.

The proxy events file holds no connection and no refusal for either tented build 1 run,
nor for the failed capture (18:29:48 to 18:34:48 on 2026-12-16) or the gate build (20:20:23 to 20:30:24) of the third trial.
None of them reached the network, which fits a restore that never started.

Adding the grant `/tmp` with `access: [socket]` alone, in tented build 2, let every node start:
the build reached restore within a second and ended in 4.4 s.

### Cause 2: NuGet's user config

Tented build 2 failed once per project, seven times, in `GetRestoreSettingsTask`:

```text
error : Failed to read NuGet.Config due to unauthorized access. Path: '/home/knatte/.nuget/NuGet/NuGet.Config'.
error :   Access to the path '/home/knatte/.nuget/NuGet/NuGet.Config' is denied.
error :   Permission denied
```

The repeat added read on that file and on `~/.nuget/packages`, which held every package the solution references
(`Microsoft.NET.Test.Sdk` 17.14.1, `NUnit` 4.3.2 and `NUnit3TestAdapter` 5.0.0, with their dependencies).
Restore and build then passed.
The one network reach was the vulnerability audit:
the proxy logged one connection to `api.nuget.org`, 2,566 bytes up and 29,032 down, and no refusal.
The audit could not write its cache, so each test project warned:

```text
warning NU1900: Error occurred while getting package vulnerability data: Read-only file system : '/home/knatte/.local/share/NuGet/http-cache/670c1461c29885f9aa22c281d8b7da90845b38e4$ps:_api.nuget.org_v3_index.json/vuln_index.dat-new'
```

The untented restore made the same three audit requests and found every package in `~/.nuget/packages`.

## The proposed fix

The smallest grant set that cures both causes is the one the last build ran under:

```yaml
  msbuild-node-pipes:
    kind: path
    path: /tmp
    access: [socket]
  nuget-user-config:
    kind: path
    path: ~/.nuget/NuGet/NuGet.Config
    access: [read]
  nuget-packages:
    kind: path
    path: ~/.nuget/packages
    access: [read]
```

The two NuGet grants are read-only and match the policy's handling of Go, whose host download cache it also grants read-only.
They hold while every package a hub's solution needs is already in the host's cache:
a missing package would need a write to `~/.nuget/packages`, which this study did not try.
A `NuGet.Config` that holds feed credentials would hand them to the tent; `cs`'s holds none.

The `/tmp` grant should not go into the shipped policy as it stands.
Landlock applies a directory's rights to everything beneath it, so a `socket` grant on `/tmp` reaches `/tmp/tmux-1000`,
where the user's tmux servers keep their sockets: a tented program could remove a server's socket and bind its own in its place.
A grant with `except` does not help, since the directory itself then takes no new socket, and MSBuild's pipe lies directly in `/tmp`.
Whether lym's start check refuses a policy holding this grant was not tried.
Fixes for cause 1 that need no `/tmp` grant, none of them tried here:

- tenter gives a start a private `/tmp` in its mount namespace, so pipes made there stay inside the start;
- the hub's build and tier commands pass `-m:1`, so MSBuild builds in its own process and launches no worker node.
  The C# compiler server and the test host each have pipes or sockets of their own, which would need checking the same way.

The NU1900 warnings stay without a write grant on `~/.local/share/NuGet/http-cache`.
A hub that treats warnings as errors fails on them; `cs` does not.
A write grant there, or `NuGetAudit=false` in the hub's build, removes them.

The operator decides what goes into the shipped policy.

## Not shown

- The drift capture, `dotnet run --project src/LymCsharp.Regression`, was not run tented.
  It builds through the same MSBuild and NuGet paths, so the same two causes would stop it, but that is not shown.
- `dotnet test`, which the hub's tiers run, was not run tented.
- No build ran through lym's own tented start, whose start check probes guarded paths and sockets.
- The builds ran under the copy of `cs`'s policy in a linked worktree of this repository, not in a `cs` task worktree.
