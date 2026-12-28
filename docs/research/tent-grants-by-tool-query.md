# Tent grants from a fixed system read, private writes and the caches the tools name

```yaml
date: 2026-12-18
commit: 39b04d1b9
by: tent-grants-by-tool-query, darn writer on claude-fable-5-2
status: acted-on
outcome: >-
  acted-on; lym moved to tenter v0.16.0 and took its lym-agent fixture whole, `session_bytes` 1048576 included,
  with the per-hub `${agent_cache}`, the tent blocks of the language rows, the toolchain exec grants,
  the resolved `PATH`, the npmrc probe, the `/etc` `except` list, the removed git config grants,
  `required: true` and the private places' sizes.
```

The shipped agent policy, `internal/tenting/agentpolicy/grants.yaml`, names by hand each path a tented session reaches.
Of the languages in `internal/langtable/languages.yaml`, its language entries serve Go alone.
This study asks how plausible it is to give every tented agent, whatever its hub's language,
three kinds of access instead:

1. read on the system directories, such as `/usr`, `/lib`, `/bin`, `/etc` and `/opt`, as one fixed rule;
2. write only in the worktree and in the private `/tmp` and private home that tenter builds per start;
3. read-only on each tool's package cache in the host home, at the path the tool names on the host before the start,
   with the packages that cache lacks downloaded into the private home.

**Verdict: plausible with named changes.**
Go already runs in this shape, and C# fits it through NuGet's fallback folders, by settings alone.
uv and npm have no mode that reads a read-only cache and writes elsewhere.
For Python and TypeScript, kind 3 therefore means a dependency directory lym builds, as a farm run gets,
or a download per start.
The three kinds also leave out what every start needs beside them:
the toolchains installed in the home, lym's own writes outside the worktree, and a place a nested start can write.
[What breaks](#what-breaks-and-the-change-each-break-needs) names each change,
and [the open questions](#open-questions-for-a-discussion) what a design has to settle.

## How the study was made

- The code read is lym at `39b04d1b9` and tenter at two versions:
  v0.11.0, which `go.mod` requires, from the module cache,
  and v0.12.0, commit `87867c1` of the tenter repository, the first version with private places.
- The queries ran on Neve alone and changed nothing: the cache commands, `--version` calls,
  listings of the paths those name, existence checks of config paths in the home,
  and a listing of `/etc` by name and mode.
  No file's content was read among the home's config files or in `/etc`.
- No tent, trial, run, gate call or farm call was started, and no config, grant or code was changed.
  So every statement below on how a tool treats a read-only cache comes from the tool's documentation
  or its installed code, and none was tried in a tent.
- Each time is the wall time of one call, five calls in a row, while other runs used the machine.

The tools on Neve: Go 1.26.8, .NET SDK 10.0.116, uv 0.13.9, Node v22.24.0 with npm 10.9.9 from fnm,
and the system's Python 3.14.4, which has no pip.
Neve has no pnpm, yarn, cargo or rustup.

## What ships today

The shipped policy's grants fall into these groups:

| Group | Grants | Access |
| --- | --- | --- |
| system programs | `usr`, `bin`, `lib`, `lib64` | `exec` |
| system config and processes | `etc`, `proc` | `read` |
| devices | `dev-null`, `urandom`, `tty`, `ptmx`, `pts` | `read`, `write`, `ioctl` as each needs |
| the session's work | `worktree`, `tmpdir` | `read`, `write`, `exec` |
| lym's own writes | `records`, `bolt`, `account`, `lym-temp`, `git-dir`, `records-git-dir` | `read`, `write` |
| lym's own reads | `hub-dir`, `git-common-dir`, `bolt-git-common-dir`, `lym-config`, the `lym-state-*` entries | `read` |
| programs in the home | `claude-install`, `local-bin`, `lym-bin`, `tenter-bin`, `git-shim-dir`, `claude-rm-guard`, `claude-plugins` | `exec` |
| the user's config | `claude-settings`, `claude-instructions`, `gitconfig`, `git-user-config` | `read` |
| sockets | `creel`, `farm` | `connect` |
| a language's caches | `agent-go-build-cache`, `agent-go-module-cache`; `go-module-downloads` | `read`, `write`, `exec`; `read` |

Only the last row is written per language, and it holds Go alone,
with `GOCACHE`, `GOMODCACHE` and `GOPROXY` under `env.set`.
`env.keep` passes on `MSBUILDDISABLENODEREUSE` and `DOTNET_CLI_USE_MSBUILD_SERVER`,
and no grant serves .NET, Python or TypeScript:
a tented `dotnet build` fails on Neve ([tenting-dotnet-nuget-denied](tenting-dotnet-nuget-denied.md)).
Of the hubs on Neve, the Python and the TypeScript sandbox hub hold no `_tenter/grants.yaml`,
so neither has run tented.

tenter v0.12.0 adds the `private` section, which gives a start a private `/tmp`, a private home, or both.
Its own copy of the agent policy, `cli/testdata/lym-agent/grants.yaml`, changed with it:

- it sets `private.tmp` with `read`, `write`, `exec` and `connect`,
  and `private.home` with `read`, `write` and `exec`;
- it drops the `tmpdir` placeholder and grant, and `TMPDIR` from `env.keep`;
- it adds `nuget-packages`, a `read` grant on `~/.nuget/packages`.

lym does not have this yet.
`go.mod` requires v0.11.0, which refuses a grants file with a `private` section,
and `internal/tenting/agentpolicy_test.go` holds lym's policy to tenter's copy at the required version.
Requiring v0.12.0 therefore means taking that copy's changes with it.

tenter's templates under `templates/` grant the same system rows.
They serve tenter run by hand, and the design leaves them as they are.

## Kind 1: the system directories

The shipped policy already holds this rule:
`exec` on `/usr`, `/bin`, `/lib` and `/lib64`, and `read` on `/etc`.
Two details differ from the question's wording:

- The access on the program directories has to be `exec`, which is read and execute;
  under `read` no program starts.
- `/opt` is not granted today. On Neve it holds `/opt/google` alone.

The rule reaches the toolchain of two of the four languages on Neve:

| Tool | Where it resolves on Neve | Reached by the system rule |
| --- | --- | --- |
| `go` | `/usr/lib/go-1.26/bin/go` | yes |
| `dotnet` | `/usr/lib/dotnet/dotnet` | yes |
| `python3` | `/usr/bin/python3.14` | yes, but a Python hub's `.venv` runs uv's CPython |
| `uv` | `~/.local/bin/uv` | no; the `local-bin` grant reaches it |
| uv's CPython | `~/.local/share/uv/python`, as `uv python dir` names it | no, and no grant reaches it |
| `node`, `npm` | `~/.local/share/fnm/node-versions/v22.24.0/installation` | no, and no grant reaches it |

`node` is found through a `PATH` entry under `/run/user/1000/fnm_multishells/`, one directory per shell.
tenter passes the caller's `PATH` on, no grant reaches `/run`, and the policy drops `XDG_RUNTIME_DIR`,
so inside a tent `node` is not found at all.
`~/.dotnet/tools`, `~/go/bin` and `/snap/bin` are on `PATH` too, outside every grant.
The language table says the same of every machine:
its machine blocks install uv to `.local/bin` and rustup to `.cargo/bin`,
and ask for a Node distribution that is not under `/usr`.

So the design needs a fourth kind:
`exec` on the toolchain directory each tool names, and a `PATH` lym builds from them.
The table's `farm.toolchain` kinds (`go-env`, `dotnet-sdk`, `uv-python`, `node-dist`, `rustup`)
already name what a language's toolchain is, for the farm that is sent it.

## Kind 2: writes

Read as written, kind 2 removes every write grant but `worktree`.
The row of lym's own writes above is not a language's:
a session without it writes no run record, no transcript, no run directory and no git index.
Kind 2 can only mean that, of the paths a language's tools write,
the worktree and the private places are the only ones.

What tenter v0.12.0's `docs/grants-file.md` says of a private place decides the rest:

- Each place is a new, empty tmpfs per start.
  It says: "Nothing is kept between starts: a cache that must persist is a grant beneath the place,
  which the start binds from the host."
- tenter sets no size on the tmpfs, so each place holds up to half the machine's RAM and the two together all of it.
- A start without the `namespaces` layer, and a nested start, makes no place and adds no rule for one.

Under kind 2 the agent Go caches, `~/.cache/lym-agent/go-build` and `~/.cache/lym-agent/go-mod`, lose their grants.
`GOCACHE` and `GOMODCACHE` then lie in the private home:
every start compiles from an empty build cache and unpacks its modules again, into RAM.
The same holds for whatever else a tool keeps between runs.
What that costs was not measured, since no tent was started.
These are the sizes on Neve of what would move from disk into a start's RAM,
each for the whole machine and not for one hub:

| Path | Size |
| --- | --- |
| `~/go/pkg/mod`, with the download cache | 1.6 GB |
| `~/.cache/lym-agent/go-build` | 60 MB |
| `~/.cache/go-build`, the host's own, which no tent reads | 139 GB |
| `~/.nuget/packages` | 112 MB |
| `~/.cache/uv` | 602 MB |
| `~/.npm` | 248 MB |

## Kind 3: the cache each tool names

| | Go | C# | Python | TypeScript |
| --- | --- | --- | --- | --- |
| Command | `go env GOMODCACHE` | `dotnet nuget locals global-packages --list` | `uv cache dir` | `npm config get cache` |
| Answer on Neve | `~/go/pkg/mod` | `global-packages: ~/.nuget/packages/` | `~/.cache/uv` | `~/.npm` |
| Wall time, five calls | 8 to 11 ms | 263 to 365 ms | 12 to 20 ms | 143 to 172 ms |
| What steers the answer | `GOMODCACHE`, `GOPATH`, the `GOENV` file | `NUGET_PACKAGES`, then `globalPackagesFolder` of the `NuGet.Config` files | `UV_CACHE_DIR`, then uv's config files | `npm_config_cache`, then the npmrc files |
| Reads a read-only cache and writes elsewhere | yes, as shipped | yes, by settings, not tried | no | no |

`pip cache dir` fails on Neve, since no pip is installed; the Python row of the language table runs uv.
The read grant for Go is on `cache/download` beneath the answer, as today.

### Fast and stable enough

Each command is fast enough.
A start is a session launch, a revival, or a code run such as one gate tier command,
and each already makes a check start of tenter, whose limit is two minutes.
The slowest query, .NET's, adds a third of a second, and only the hub's own language needs asking.

Each answer is stable: it follows the environment and the tool's config files,
and on Neve all four are the tool's default.
Three things make the answer unsafe to take as it comes:

- **A session can write the config that steers it.**
  npm reads a project `.npmrc`, uv a `uv.toml` or `pyproject.toml` in the project,
  and NuGet every `NuGet.Config` from the working directory upward.
  Asked from the worktree, the tool may name any directory the session chose, and lym would grant a read on it.
  lym has to ask from a directory no session writes, under an environment it sets itself, and check the answer.
  That NuGet's `locals` reads the working directory's config is from NuGet's config rules and was not tried.
- **A tool the machine lacks answers nothing.**
  `pip cache dir` exits 127 on Neve.
  A policy shared by every language still needs a value for that tool's placeholder, such as an empty directory.
- **The tool inside the tent must agree.**
  Inside, the worktree's config applies again, so lym sets the cache variable it granted.

### Go

Go has the shape today.
The shipped policy sets `GOPROXY` to a `file://` URL of the host's `cache/download`, then `proxy.golang.org`,
and `GOMODCACHE` to a directory of the session's own.
The [modules reference](https://go.dev/ref/mod) says the download cache follows the proxy protocol
and may be named by a `file://` URL.
tenter's policy test builds through that proxy, and a zip tampered with there fails on its checksum.

- Go has one `GOMODCACHE`.
  It cannot read the host's unpacked modules and add a missing one elsewhere,
  so every module is unpacked again from its zip into the session's cache.
- The build cache is one directory too, and the go command requires one.
  `GOCACHEPROG`, usable without an experiment since [Go 1.24](https://go.dev/doc/go1.24),
  names a program that serves the build cache.
  Such a program could read the host's cache and write a private one, which was not tried.

### C#

NuGet has the shape through fallback folders.
`NUGET_FALLBACK_PACKAGES` names them, as NuGet's
[environment variables page](https://learn.microsoft.com/en-us/nuget/reference/cli-reference/cli-ref-environment-variables)
lists, and the `NuGet.Configuration.dll` of the SDK on Neve holds the name.
A package found in a fallback folder is used in place, with no copy, and one found in none is downloaded
([nuget.config reference](https://learn.microsoft.com/en-us/nuget/reference/nuget-config-file)).
That a download lands in the global packages folder is inferred from the lookup order;
the pages do not say it outright.

So lym would set `NUGET_FALLBACK_PACKAGES` to the host's cache
and `NUGET_PACKAGES` to a directory in the private home.
tenter v0.12.0's policy copy does less:
it binds the host's cache read-only at `~/.nuget/packages`, the default global folder,
and its comment says a restore that adds a package there fails.
The private `/tmp` holds MSBuild's worker pipes and NuGet's scratch directory,
and the private home NuGet's http-cache, plugin cache and the SDK's first-run files.
No .NET restore has run in a tent with any of this.

### Python

uv has one cache, `UV_CACHE_DIR`.
Its documentation names no read-only cache and no second cache under a writable one.
pip turns its cache off, with a warning, when the directory is not writable
([its command base](https://raw.githubusercontent.com/pypa/pip/main/src/pip/_internal/cli/base_command.py)).
What uv reads read-only is a directory of wheels, through `UV_FIND_LINKS`,
which is how a farm run installs offline (`lymnet/farmserve/python.go`).
That directory is one lym fills from `uv.lock`, not uv's cache.

The cost of having no host cache is bounded for Python.
A hub's packages live in the worktree's `.venv`, which persists,
so uv downloads only when the gate's build makes or changes it.
With the cache on another filesystem than the worktree, uv copies in place of linking
([cache docs](https://github.com/astral-sh/uv/blob/main/docs/concepts/cache.md)).

### TypeScript

npm has one cache, and its documentation names no read-only or fallback cache.
The code of npm 10.9.9 on Neve shows what a read-only cache would meet:

- the read of a cached tarball holds no write;
- a revalidated entry is written back to the cache's index,
  which `prefer-offline` avoids by skipping staleness checks;
- a failed write of the log directory or of the update notifier's time file is caught;
- a package the cache lacks is written into that same cache, which a read-only one refuses.

So a read-only npm cache can serve only an install that misses nothing, and that was not tried.
A farm run instead gets an npm cache of its own, linked by digest to tarballs the farm holds (the `npm-lock` kind).
That is a writable cache over read-only content, built by lym.

Today's TypeScript row exports `npm_config_cache=~/.npm/agent-sessions` to sessions.
No grant of the shipped policy reaches that directory, and it does not exist on Neve.

### Rust

The language table also holds Rust, which the question does not name and Neve does not have installed.
cargo has no command that names its cache; `CARGO_HOME` moves it.
Whether cargo runs on a read-only `CARGO_HOME` when nothing is missing was not confirmed from its documentation.

## The files in the host home a tool still reads

"On Neve" says whether the path exists there. No content was read.

| Tool | Path | On Neve | What it can hold | Proposal |
| --- | --- | --- | --- | --- |
| git | `~/.gitconfig`, `~/.config/git` | both, granted `read` today | tokens in a `url.*.insteadOf` URL or `http.extraHeader`, a credential helper's store, an SMTP password, the identity | nothing; a copy of the global ignore file alone, if sessions trip on its absence |
| git | `~/.git-credentials`, `~/.netrc` | neither | credentials | nothing |
| Go | `~/.config/go/env`, the `GOENV` file | absent | a `GOPROXY` URL with a password, `GOAUTH`, `GOPRIVATE`, `GONOSUMDB`, `GOFLAGS` | a cleaned copy as variables: lym reads `go env` on the host and sets `GOPRIVATE`, `GONOSUMDB`, `GONOPROXY`, `GOFLAGS` and `GOTOOLCHAIN`, never `GOPROXY` or `GOAUTH` |
| Go | `~/.config/go/telemetry` | present | counters and the telemetry mode | nothing |
| Go | `~/.cache/go-build`, the host's build cache | present | the compiled code of everything built on the machine | nothing |
| .NET | `~/.nuget/NuGet/NuGet.Config` | present, mode 600 | feed passwords, in clear text on Linux, API keys, a proxy password, client certificates | nothing; NuGet writes a default one in the private home, and a hub names its feeds in its own `nuget.config` |
| .NET | `~/.dotnet` | present: first-use marks per SDK, `corefx`, `sdk-advertising` | no secret by name; `~/.dotnet/tools` holds programs | nothing; set the farm row's first-run variables, so a start skips that work |
| .NET | `~/.local/share/NuGet` | present, 30 MB | cached feed answers, a private feed's among them | nothing |
| .NET | `~/.templateengine` | present | a template cache | nothing |
| .NET | `~/.microsoft/usersecrets`, `~/.aspnet` | not checked | an application's secrets, developer certificates and keys | nothing |
| Python | `~/.config/uv` | present | index URLs, which may carry a user and password | nothing; a hub names its index in `pyproject.toml` |
| Python | `~/.config/pip/pip.conf`, `~/.pip/pip.conf`, `/etc/pip.conf` | none | an index URL with credentials | nothing |
| Python | `~/.pypirc` | absent | upload tokens | nothing |
| Python | `~/.netrc` | absent | index credentials, which uv and pip both read | nothing |
| Python | `~/.local/share/uv/python` | present | the interpreters a `.venv` links to | `exec`, as a toolchain |
| TypeScript | `~/.npmrc` | absent | registry tokens and passwords | nothing, and never a copy |
| TypeScript | the global npmrc beneath the Node install | not checked | the same | check it before the toolchain grant reads it |
| TypeScript | `~/.npm/_logs`, `~/.npm/_npx` | present | command logs, and the packages npx ran | nothing; the cache grant names `_cacache` alone |
| TypeScript | `~/.local/share/fnm` | present, 210 MB | the Node installs | `exec` on the hub's version, as a toolchain |

The git rows are open today: the shipped policy grants `read` on `~/.gitconfig` and `~/.config/git`.
A tented session's commits run on the host with the real config (`PATTERN-tent-git-writes`),
so the git a session runs itself needs the user's config for reading and staging alone.

A feed or registry that needs a credential has no cleaned copy that works.
It needs a trusted route of tenter's proxy that adds the credential outside the tent, as the `github` route does.

## Which shipped grants the design removes and keeps

| Grants | Under the design |
| --- | --- |
| `usr`, `bin`, `lib`, `lib64`, `etc` | kept, as kind 1 |
| `proc`, the devices | kept; outside the three kinds |
| `worktree` | kept, as kind 2 |
| `tmpdir`, with `TMPDIR` | removed for the private `/tmp`, as tenter v0.12.0's copy has it; see nested starts below |
| `agent-go-build-cache`, `agent-go-module-cache` | removed by kind 2, at the cost of a cold cache per start, or kept as a named exception |
| `go-module-downloads` | kept, as kind 3, its path from `go env GOMODCACHE` in place of a literal |
| `nuget-packages`, in tenter v0.12.0's copy | kept, as kind 3, its path from `dotnet nuget locals` |
| `gitconfig`, `git-user-config` | removed |
| `records`, `bolt`, `account`, `lym-temp`, `git-dir`, `records-git-dir` | kept; lym's own writes, outside the three kinds |
| `hub-dir`, the git common dirs, `lym-config`, `lym-state-*`, `claude-settings`, `claude-instructions` | kept; lym's and Claude Code's reads |
| `claude-install`, `local-bin`, `lym-bin`, `tenter-bin`, `git-shim-dir`, `claude-rm-guard`, `claude-plugins` | kept; programs in the home, which the fourth kind joins |
| `creel`, `farm` | kept |
| every `read_only` entry | kept |
| `GOCACHE`, `GOMODCACHE`, `GOPROXY` under `env.set` | moved to variables lym sets at the start, since `env.set` takes no placeholder |

What the design adds is larger than what it removes:
the `private` section, a toolchain grant per language, a cache grant per language,
and the variables that point each tool at them.

A grant whose path the start chooses is a placeholder, filled with `--set`.
tenter refuses a value that does not exist, so lym creates or stands in for each.
The approved file shows the operator `${...}` where it shows a path today:
which directory a tent reads is then lym's decision at each start, checked by nothing the operator approved.

## The fixed read on /etc

The read is not new: the shipped policy and tenter's templates grant `/etc` today.
Of the files under `/etc` that the user can list on Neve, it reads 1,282 and is refused 36.

Unix modes already keep the system's own secrets from the user, and so from a tent:
`shadow`, `gshadow`, `sudoers` and the files of `sudoers.d`, the ssh host keys, `ssl/private`,
the `netplan` files with the network keys, `ppp`'s secrets, `cups/printers.conf`, `credstore`,
`chrony/chrony.keys` and the `ufw` rules.

What a tent does read, and need not:

- **Where an administrator may have put a secret**:
  `environment`, `environment.d`, `profile.d` and `default`, whose variables every login and service gets;
  `fstab`, which can name a share with its password;
  `apt/sources.list.d`, whose URLs can carry a user and password;
  `systemd/system`, whose units can set a token in `Environment=`;
  `openvpn` and `samba`.
  Whether Neve's hold one is not shown, since no content was read.
- **What identifies the machine and its network**: `machine-id`, `hostname`, `hosts`, `resolv.conf`,
  `passwd` and `group`, `ssh/ssh_config`, and the names in `NetworkManager/system-connections`.
- **What the user's groups open**: a tent runs with the user's groups,
  so it reads `ppp/peers/provider` and `chatscripts/provider`, which are not world-readable.

The policy's proxy lets a tent send a bounded number of bytes to any host on port 443,
and a token or a machine id fits any such bound.

Two narrower rules would do:

- **A grant with `except`.**
  `etc` lists the names to leave out, such as `environment`, `environment.d`, `profile.d`, `default`, `fstab`,
  `apt`, `systemd`, `openvpn`, `samba`, `NetworkManager`, `cups`, `ppp`, `chatscripts`, `machine-id` and `sudoers.d`.
  tenter then gives every other child its own rule, and a child made later none.
  It is cheap, and it goes stale as packages add entries.
- **A list of what a tent needs**, each a grant:
  the loader's cache and config, `nsswitch.conf`, `passwd`, `group`, `hosts`, `localtime`,
  the TLS roots under `ssl/certs`, `ca-certificates` and `pki`, `alternatives`, `os-release`, `gitconfig`, `dotnet`,
  and each tool's own entry.
  It is the stronger rule, and it needs a walk of a tented session's opens to be complete,
  which this study's bounds exclude.
  [area-outside-needs-survey](area-outside-needs-survey.md) made such a walk for the closed area.

`passwd` has to stay in either: tools resolve the user's home and name through it.

## What breaks, and the change each break needs

1. **lym's tenter has no private places.**
   v0.11.0 refuses the `private` section.
   Change: require v0.12.0 and take its policy copy.
2. **A nested start has no place to write.**
   A gate call a tented agent makes resolves its confinement inside the tent, and tenter starts it nested
   ([area-trial-lyt](area-trial-lyt.md)).
   A nested start makes no place and adds no place rule, and a grant on a place's own path is refused.
   tenter v0.12.0's policy copy says so of itself:
   "A start of this policy without the namespaces layer, or nested, has no writable temporary directory,
   so go test, go run and Claude Code's own temporary files fail there."
   Today such a start takes the session's own `${tmpdir}`, which that copy drops.
   Of MSBuild's pipe at the root of `/tmp`, `docs/nested-starts.md` says
   "a program that needs one runs in the outer start".
   A nested `dotnet` cannot write `~/.nuget` or `~/.dotnet` either.
   Change, one of:
   keep `${tmpdir}` and `TMPDIR` beside the private `/tmp` and point each tool's home-side writes there;
   have the host start a tented agent's gate call as a start of its own;
   or have tenter give a nested start a rule on the outer place.
3. **A machine without the `namespaces` layer has no places.**
   The start prints a line and goes on, with each place's paths reaching only what the grants reach,
   so every tool's write to the home fails.
   Change: `required: true`, or the fallback of item 2.
4. **Go builds start cold, in RAM.**
   Without the agent cache grants, each start compiles everything
   and unpacks every module into a tmpfs with no size limit.
   Change, one of:
   keep the caches as a named exception to kind 2, per hub or per worktree,
   which bounds what one session plants for the next;
   serve the host's build cache through `GOCACHEPROG`;
   or accept the cold start once it is measured.
5. **The Python and TypeScript toolchains are absent.**
   uv's CPython and fnm's Node lie in the home, which the private home empties,
   and `node` is on `PATH` through `/run`.
   Change: the fourth kind, `exec` on each toolchain directory, and a `PATH` lym sets.
6. **uv and npm cannot use a read-only cache.**
   Change: for these, kind 3 is a wheel directory and an npm cache that lym builds from the lock,
   as for a farm run, or no host cache and a download per start.
7. **Downloads spend the proxy's budgets.**
   Only sent bytes count, so a download costs its requests.
   The shipped policy sets `session_bytes: 16384` per start.
   The block in `docs/tenter-network.md` sets 262,144 bytes a host, 1,048,576 a start
   and 16,777,216 a day for the hub.
   A private home keeps nothing, so each start repeats its downloads against the day's budget.
   How many bytes a restore of one hub sends was not measured.
   Change: measure it under `mode: log`, then set the budgets, or keep a cache between starts.
8. **Little fills the host's cache any more.**
   With tenting on, sessions and gate runs are tented and write no host cache.
   It then holds only what host-side builds put there:
   lym's own Go calls on the host for a Go hub, and the operator's builds for the rest.
   Misses grow as lock files move.
   Change: a host step that fetches from the lock without running the project's code.
   The farm's dependency kinds fetch that way (`docs/languages/README.md`);
   a `dotnet restore` or an sdist build on the host would run code a session wrote.
9. **A cache read shows every project's packages.**
   The grant covers the machine's whole cache:
   another project's private modules, wheels or packages are readable in every tent of every hub.
   The shipped `go-module-downloads` grant already does this.
   Change: grant the narrowest directory, `cache/download` and `_cacache` and not their parents,
   and decide whether that is enough.
10. **The user's tool config is gone.**
    A hub that reaches a private feed through `~/.nuget/NuGet/NuGet.Config`, `~/.npmrc` or `~/.config/uv`
    restores nothing new.
    A formatter that reads a user-level config formats differently in a tent than on the host.
    Change: the hub names its sources in its own repository, and a credential goes through a trusted route.
11. **What a tool kept between runs is lost at each start**:
    npx's cache, the SDK's first-run marks, NuGet's http-cache.
    Change: none for these; a tool whose state must persist needs a grant, which is a per-tool entry again.

## Open questions for a Discussion

1. **Ask the tool, or grant its default path?**
   On Neve every answer is the default.
   tenter gives a grant on a missing path no rule,
   so literal default paths serve every hub with no query, placeholder or stand-in,
   and miss only a machine that moved a cache.
   The query buys that machine at the price of the next question.
2. **Who checks a path the start chooses?**
   A placeholder's value is granted unseen by the operator.
   lym's check start probes writes, and reads of lym's and gh's credentials only.
   What must an answer satisfy:
   beneath the home, not the home, not above or inside a guarded directory, not a link?
3. **Is kind 2 strict?**
   Strict means cold Go builds and every cache in RAM.
   If the agent caches stay, kind 2 is the worktree, the private places and the session caches lym names,
   and the list is back.
4. **What is kind 3 for uv and npm?**
   A directory lym builds from the lock gives an offline, read-only source
   and shows a tent only its own hub's packages.
   It is also the farm's design, in the `lymnet` module, which imports no lym package.
   Does a tent become a local farm run for its dependencies, for Go and C# too?
5. **Where does a nested start write?**
   Item 2 of the breaks names the ways.
6. **How is a toolchain named and granted?**
   One query per tool, the directory checked as in question 2, and `PATH` built from it.
   A Go toolchain that `GOTOOLCHAIN=auto` downloads lies in the module cache, not in a toolchain directory.
7. **Which rule for `/etc`?**
   The `except` list now, the needs list after a walk, or the whole read as today.
8. **What bounds a place's memory?**
   tenter sets no size,
   and whether a place's pages count against the memory cap of the run that fills them was not checked.
9. **Does a credentialed feed get a trusted route**, per hub, by hand?
   That is a hand-written entry per language, which the design set out to remove.
10. **Is a start without `namespaces` refused?**
    The design has no meaning there.

## Not shown

- No tool ran in a tent.
  Go's file proxy is proven by tenter's own test;
  NuGet's fallback folders, uv on a read-only cache and npm on a read-only cache
  are read from documentation and code.
- No time or memory of a cold start was measured, and no bytes of a restore.
- The times were taken on a machine other runs were using, and no load was recorded beside them.
- Septim was not queried, so nothing says its tools answer as Neve's do.
- pip, cargo and rustup are not installed on Neve, so none was asked.
- No file's content was read in `/etc` or among the home's config files,
  so the tables say what a file can hold, not what Neve's holds.
