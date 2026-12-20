# Cold restore upload per language

What a hub's first dependency restore sends to untrusted hosts when its agent cache is empty,
against the `session_bytes` budget of the agent policy lym ships, 1 048 576 bytes.
The figures are one run each, on 2026-12-19.

## Method

`lym machine restore-bytes --language <row> <checkout>` ran each language row's `tent.restore` command
in a fresh clone of the hub's code repository.
The restore ran in a tent of its own: Landlock let it write only the clone and the measurement's own directories,
and fenced every TCP connect to an in-process tenter proxy in log mode under the shipped policy's budgets.
The proxy's events were summed per host.
Sent bytes are the bytes tunnelled over TCP through the proxy; UDP, DNS lookups included, was neither fenced nor counted.
No hub's tenter config was read or changed.

Two homes were measured:

- **Real home**: the home of the machine's user.
  The agent cache is empty, but the row's settings and the policy's environment still reach caches under the home:
  `NUGET_FALLBACK_PACKAGES=~/.nuget/packages` and `GOPROXY=file://~/go/pkg/mod/cache/download,…`.
  It differs from an agent's start, which sees a private home holding only what the policy grants beneath it,
  those two caches among them, read-only.
  The real home also exposes user config files such as `~/.npmrc` and `~/.nuget/NuGet/NuGet.Config`.
- **Empty home**: `HOME` pointed at an empty directory, so no user cache exists.
  This bounds a first restore on a machine that never restored the project's packages.
  dotnet's one-time NuGet migration ran unconfined in that home first, since it takes a named mutex under the host's `/tmp`;
  it fetches no package.

Machine `neve`: Linux 7.3.0-1007-oem, npm 10.9.9, .NET SDK 10.0.116, go1.26.8.
`neve` is the machine the `lyt`, `cs` and `sbone` hubs live on, and every run was made on it.
None of the three sets `beam.gate_host`, so each resolves the template's `auto` (`lym config --resolved beam`),
which names no one gate host: a gate run goes to this machine or to a connected farm.
`lym-sandbox-onerepo` declares no module, so lym's own `go.mod` was measured as a second Go project.

## Results

| Hub | Repository (commit) | Language | Restore | Home | Sent bytes | Tunnels | Received bytes | Budget event |
|---|---|---|---|---|---|---|---|---|
| `lyt` | `lym-typescript` (`511727b`) | TypeScript | `npm ci --ignore-scripts` | real | 60 913 | 15 to registry.npmjs.org | 14 312 610 | none |
| `lyt` | `lym-typescript` (`511727b`) | TypeScript | `npm ci --ignore-scripts` | empty | 60 913 | 15 to registry.npmjs.org | 14 313 773 | none |
| `cs` | `lym-csharp` (`a751c9b`) | C# | `dotnet restore -m:1` in `dotnet/` | real | 4 989 | 2 to api.nuget.org | 66 816 | none |
| `cs` | `lym-csharp` (`a751c9b`) | C# | `dotnet restore -m:1` in `dotnet/` | empty | 20 511 | 5 to api.nuget.org | 30 367 368 | none |
| `sbone` | `lym-sandbox-onerepo` (`4712a75`) | Go | `go mod download` | real | 0 | none | 0 | none |
| `sbone` | `lym-sandbox-onerepo` (`4712a75`) | Go | `go mod download` | empty | 0 | none | 0 | none |
| — | `loomyard` (`de6db40df`) | Go | `go mod download` | real | 0 | none | 0 | none |
| — | `loomyard` (`de6db40df`) | Go | `go mod download` | empty | 163 239 | 12 to proxy.golang.org, 1 to storage.googleapis.com | 73 606 519 | none |

The npm cache lies in the agent cache alone, so both TypeScript runs fetch every package.
The dotnet restore runs in one MSBuild node, since MSBuild places its worker nodes' sockets in `/tmp`,
which the measurement's tent may not write.
The C# figures thus come from a one-node restore, which an agent's tented restore does not run.
[`tenter-network.md`](../tenter-network.md) records tented multi-node .NET restores
opening up to 16 tunnels to `api.nuget.org` at once, about 1.9 KB each, so an estimated 31 KB.
No cold multi-node restore was measured, so its figure may exceed that estimate;
the C# proposal covers it up to 32 768 bytes.

## Proposed `session_bytes`

Every restore measured sends under a sixth of the shipped budget, and none passed a budget.
The budget also bounds a session's other uploads to untrusted hosts, which this report does not measure,
so each proposal takes four times the language's largest restore, rounded up to a power of two.

| Language | Largest restore | Rests on | Proposed `session_bytes` |
|---|---|---|---|
| TypeScript | 60 913 | measured | 262 144 |
| C# | about 31 000 | the multi-node estimate above; the largest measured, one-node, is 20 511 | 131 072 |
| Go | 163 239 | measured | 1 048 576 |

The shipped 1 048 576 covers every language measured, so no hub needs a change for its first restore.
A hub that tightens its own copy of the policy to the proposal keeps four times its language's cold restore in reserve.

## Reproducing

From a host shell, on a fresh clone of the project:

```sh
lym machine restore-bytes --language typescript <clone of lym-typescript>
lym machine restore-bytes --language dotnet <clone of lym-csharp>/dotnet
lym machine restore-bytes --language go <clone of lym-sandbox-onerepo>
lym machine restore-bytes --language go <clone of loomyard>
```

Prefix a call with `HOME=<empty directory>` for the empty home.
For dotnet, first run NuGet's one-time migration unconfined in that directory:

```sh
HOME=<empty directory> dotnet nuget locals all --list
```
