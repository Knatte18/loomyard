# Where lym runs code an LLM wrote outside a tent

```yaml
date: 2026-12-10
commit: c8d19684a
by: llm-code-run-unconfined, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; proposed changes 2 and 8 are made:
  `GOTOOLCHAIN=local` and `-mod=readonly` on the gate's prebuild, source key and package expansion
  and on `impactset`'s `go list` calls, and `GOTOOLCHAIN=local` on the farm's hub-side Go calls;
  path 9's change in gitexec is acted on: every git lym starts takes lym's own hooks directory,
  runs no file system monitor, external diff or textconv,
  and overrides the ssh command, signing programs, filters, merge drivers and credential helpers the repository's config sets;
  path 15 is closed as far as VS Code allows: lym launches task worktrees with no trust flag and records no trust,
  a test pins that, and the operator declines trust for them, since VS Code cannot force restricted mode;
  paths 1, 3, 4, 5 and 6 are closed, against the earlier decision that the gate runs unconfined:
  while `shuttle.tenting` is on, gate tier commands and build steps, raw card Verify lines, Drift's capture and compare,
  the hardener's dev deploy and the rename checks run under tenter with the hub's one `_tenter/`,
  `_tenter-gate/` is gone, and a step tenter cannot start fails instead of running unconfined;
  proposed changes 10 and 11 are made: a hub worktree's tracked config file refuses executable and sourced-file keys,
  on load and on write, and `shuttle.tenting` is set only in the hub's default layer;
  for paths 9, 12, 13 and 14, a session launch under tenter is refused when its policy lets it write
  the repositories' git config, worktree config or hooks, the Claude plugin tree,
  a Claude session's account settings or credentials, Bolt's config directories, lym's install directory or the gate's prebuilt `lym` binaries;
  a write grant on a subdirectory or file beneath one of those directories,
  such as one plugin's install directory or `hooks/pre-commit`, is refused too,
  as the launch's probe walks every directory beneath and append-tests every regular file there;
  timed outside tenter on a copy of a Claude account's plugin tree of 8,841 entries,
  with every write made to fail as under a tent that denies the tree,
  that walk took 0.14 to 0.17 s, far under the check's time limit;
  lym writes no policy, and the other proposed changes are not made.
```

The operator's question: lym itself counts as safe, and a tented LLM is not enough
when code an LLM wrote later runs outside a tent.
A tented agent that runs such code from its own shell keeps it in its tent,
since tenter confines the whole process tree.
The gap is every place where lym's own unconfined programs start a process
that runs code or config an LLM may have written, in a worktree or in Bolt.

This study maps those places by reading the code at `c8d19684a`, the commit that started LLM sessions
and local gate tier commands under tenter behind `shuttle.tenting`.
Nothing was run.
File and line references are to that commit.

## Who runs outside a tent

A lym verb that an agent calls from its own shell is a child of the tented session and runs inside the tent.
The processes outside every tent are the ones no tented session started:

- the dobby, and each run's driver it starts, which runs a run's rows: verify gates, Drift, card verification, landing;
- the background pushers, creel's daemon, the board server, the slack relay and the reed watchdog,
  all re-executions of the lym binary with fixed arguments;
- reed's tmux server and the pane shells it starts, of which only the session's launch line runs under tenter;
- the operator's own shell, and anything the operator clicks, such as a reed button.

None of the daemons executes a worktree file of its own accord:
each starts the lym binary from `os.Executable()` with fixed arguments.
The paths below are the places where such a process starts something whose program, arguments or input an LLM wrote.

## What a tented agent can write

- Every file in its own worktree, tracked or not,
  including `_lym/config/<module>.yaml`, the worktree's tracked config layer,
  and `.lym/config/<module>.local.yaml`, its local layer.
  Both are read by every lym program that resolves config for that worktree, inside a tent or not.
- Plan cards, change descriptions and other records it writes through lym verbs.
- Anything else only as far as its tenter policy grants:
  the git common directory its worktree points into, Bolt and its `.git`,
  the Claude account directory and lym's install directory.
  lym neither writes nor checks a session's tenter policy.
  An agent commits on its own branch,
  so its policy must grant write on that repository's objects, refs and worktree admin directory;
  whether it also grants `.git/config`, `.git/config.worktree` and `.git/hooks` is the policy's choice.

## Summary

| # | Path | Starts where | LLM-written input it runs | Can a tented agent change it | Closes by |
|---|---|---|---|---|---|
| 1 | Gate tier commands and build step | `gaterun.NewShellChild`, from a driver's verify or landing gate | test code, build files, Makefiles, project files in the worktree | yes, directly | tenter with the hub's `_tenter/`, as today with `_tenter-gate/` |
| 2 | Go tool calls around the gate | `gaterun/prebuild.go:95`, `gaterun/sourcekey.go:148`, `gatecli/green.go:715`, `impactset` | `go.mod`, Go sources, read by `go build` and `go list` | yes, directly | `GOTOOLCHAIN=local` and `GOFLAGS=-mod=readonly`; no tent needed |
| 3 | Plan card Verify lines | `cardverify/runner.go:175` through `verifyrun/run.go:120` | the card's `**Verify:**` text, run as `sh -c` | yes, it writes the plan | run only gate-call lines, or tenter |
| 4 | Drift capture and compare | `driftengine/steprun.go:131` | the task's code that the hub's capture command runs | yes, directly | tenter with the hub's `_tenter/` |
| 5 | Hardener's dev deploy | `hardencli/cli.go:59` | `go run ./tools/deploy -dev` from the worktree | yes, directly | build from the parent's tree, or tenter |
| 6 | Language rename checks | `languageconfig/renamecheck.go:65` | the worktree the hub's check command builds or lints | yes, directly | tenter with the hub's `_tenter/` |
| 7 | Deploy after a landing | `battencli/land.go:244` | landed code, built and installed as the next lym | only through a landing | none: review is the boundary |
| 8 | Farm runs and their hub side | `farmlisten/dependencies.go:409`, `farmlisten/provision.go:108`, farm server | the tree shipped to the farm; `go.mod`, `package-lock.json`, `global.json`, `.python-version` read on the hub | yes, directly | hub side: `GOTOOLCHAIN=local`; farm side: already isolated |
| 9 | git hooks and git config | every `gitexec` call of lym | `.git/hooks`, `core.hooksPath`, `core.fsmonitor`, filters and drivers named by `.gitattributes`, `include.path`, `core.sshCommand` | if its policy grants the git common dir's config or hooks | `-c` overrides in `gitexec`; read-only config and hooks in every policy |
| 10 | Executable keys in the worktree config layer | `reedengine/lifecycle.go:494`, `reedengine/buttonclick.go:294`, tmux `source-file` | `reed.tmux`, `reed.shell`, `reed.tmux_conf`, `reed.buttons` | yes, directly | refuse executable keys in the worktree layer |
| 11 | `shuttle.tenting` turned off by the worktree | every launch, gate call and `lym claude` start for that worktree | `tenting: false` in the worktree's layer | yes, directly | an on-only switch, or a hub-only key |
| 12 | Plugin SessionStart hooks | `claudeengine/pluginhook.go:196` | `hooks/hooks.json` of each installed plugin | if its policy grants the account's plugin tree | read-only plugin tree in every policy, or tenter |
| 13 | Commands held in Bolt config | the gate, landing, drift, desktop and language readers | `gate.tiers`, `gate.build`, `landing.deploy`, `drift.capture`, `desktop.window_command` and others | if it can write Bolt, or through `lym config --layer default` | read-only Bolt config in every policy |
| 14 | A daemon re-executing its own path | `selfexec`, `identity_unix.go:37` | whatever binary sits at lym's install path | if its policy grants the install directory | no write on the install directory in any policy |
| 15 | The IDE on a task worktree | `vscode/launch_linux.go:20` | `.vscode/tasks.json`, `settings.json` in the worktree | yes, directly | open task worktrees in VS Code's restricted mode |

## The paths

### 1. Gate tier commands and build step

`lym gate test` and `lym gate red-first` run each tier command and the build step through `gaterun.NewShellChild`
(`gaterun/child_unix.go:36`;
callers `gatecli/tierrun.go:804`, `gatecli/build.go:130`, `gatecli/redfirstcheckout.go:314`).
The commands come from the hub's `gate.yaml` in Bolt,
but what they run is the worktree: its tests, build files and project files.
A `dotnet` or `msbuild` call evaluates project files that can run arbitrary tasks;
`uv` and `npm` run build backends and lifecycle scripts; `go test` runs the test code itself.

A gate call an agent makes from its own shell is already in its tent.
The calls outside every tent are the ones a run's driver makes:
the darn writer's verify gate (`verifytree/verify.go:517`), a Code-Review fix round's, and the landing gate
(`landingshed/verifygate.go:182`), each of which starts a child `lym gate test` in the task worktree.

Since `c8d19684a`, while `shuttle.tenting` is on, those commands run under tenter
with `TENTER_CONFIG_DIR` set to `_tenter-gate/` in Bolt (`gatecli/tenting.go:46`).
They run unconfined when the switch is off, when no tenter is on PATH, when the worktree is in no hub,
when `_tenter-gate/` is missing (`gatecli/tenting.go:30-50`), and on Windows (`gaterun/child_windows.go:23`).

What closes it: running every local tier command and build step under tenter with the hub's one `_tenter/`,
which a gate run needs to read with a network policy of its own,
since the llm tier starts real sessions that need the network.
The operator's decision of 2026-12-10, that only LLMs run under tenter and the gate runs unconfined,
opens this path on purpose; this study maps it and leaves the choice there.

### 2. Go tool calls around the gate

Outside any tier command, lym runs the Go tool itself on the worktree:

- the gate's prebuild of lym, `go build -C <worktree> ./cmd/lym` (`gaterun/prebuild.go:95`),
  and its source key, `go env -json` and `go list -deps` (`gaterun/sourcekey.go:148`);
- the gate's package expansion, `go list -f {{.Dir}}` (`gatecli/green.go:715`);
- the impact and guard scans, `go list` over `./...` (`impactset/derive.go:60`, `impactset/guards.go:136`,
  `impactset/mains.go:32`).

None of these sets `GOTOOLCHAIN` or `GOFLAGS`, and the `impactset` calls leave the environment the process's.
`go build` and `go list` run no code of the module: `go generate` never runs, and cgo flags pass an allowlist.
What the worktree controls is the `go` and `toolchain` lines of `go.mod`,
which under the default `GOTOOLCHAIN=auto` download and execute another Go release,
and the module versions `go list` fetches.
Both come only from the Go module proxy and are checked against the checksum database, so they are Go's own releases.

The built lym binary is run only by tier tests, inside path 1.

What closes it: `GOTOOLCHAIN=local` and `-mod=readonly` on these calls, as the farm already sets for its runs
(`farmserve/doc.go:317`). No tent is needed.

### 3. Plan card Verify lines

`cardverify.Runner.execute` runs each line of a plan card's `**Verify:**` field as `sh -c` in the task worktree
(`cardverify/runner.go:175`, `verifyrun/run.go:120`).
Only a line that is exactly one `lym gate test --wait` call (`IsGateCall`, `cardverify/runner.go:130`)
goes through the gate;
any other line runs raw.
An LLM writes the plan, so it writes these lines.
`websterengine/recordbatch.go:583` reaches the runner from a batch record that a driver makes, outside every tent;
`lym gate card-verify` reaches it from wherever it is called.

What closes it: running only gate-call lines and refusing any other, so every line's code runs inside path 1;
or running each raw line under tenter with the hub's `_tenter/`.

### 4. Drift capture and compare

Drift records a profile of the suite on the task's branch point and compares the task's code against it.
Its capture and compare steps run `sh -c <command>` in the task worktree (`driftengine/steprun.go:131`),
through a `lym drift capture-child` the driver spawns (`driftengine/spawn.go:143`).
The commands are `drift.capture` and `drift.compare`, which only the template and the Bolt default layer set,
but they run the task's code, as a tier command does.
No tenter wraps them.

What closes it: the same wrap as path 1, under the hub's `_tenter/`.

### 5. Hardener's dev deploy

`deployDevBin` runs `go run ./tools/deploy -dev` in the worktree (`hardencli/cli.go:59`).
`go run` builds and executes the worktree's `tools/deploy`, which an agent can change.
The live hardener gate then starts the resulting lym (`loomcli/hardenwiring.go:302`).

What closes it: building the dev binary from the parent's tree instead of the task's,
or running the build and the deploy program under tenter.

### 6. Language rename checks

`languageconfig/renamecheck.go:65` runs each `language.rename_checks` command through `verifyrun.Run` in the worktree,
reached from `loomcli/wiring.go:904` and `webstercli/wiring.go:252`.
The command comes from Bolt; what it checks is the worktree, and a check that builds runs the project files of path 1.

What closes it: tenter with the hub's `_tenter/`, as path 1.

### 7. Deploy after a landing

After a landing into a branch `landing.deploy_branches` lists, batten's Land row runs `landing.deploy` in the prime
(`battencli/land.go:244`; `landingshed/template.yaml:27`).
On the loomyard hub that builds and installs the landed code as the next lym.
`areacli/deploygit.go:204` does the same for an area deploy, behind a y/N prompt.

This is where LLM-written code becomes lym itself, which the question takes as safe.
The landing's reviews and gates are the boundary, not a tent.
What closes it: nothing, by the question's premise; a tent here would confine lym.

### 8. Farm runs and their hub side

A farm run ships the worktree's tracked and untracked files (`gitrepo/treestream.go:29`)
and runs the tier on the farm machine as the farm's unprivileged user,
in new network and PID namespaces, with masked mounts and a seccomp filter
(`farmserve/launch_linux.go:19`, `farmserve/namespace_linux.go:237`).
c8d19684a leaves farm runs out of tenter for that reason.

On the hub side, before the send, lym runs tools on the worktree's manifests, unconfined:

- `go env GOMODCACHE` and `go mod download <module>@<version>` with the modules `go.mod` and `go.sum` name
  (`farmlisten/dependencies.go:399`, `:409`);
- `go env GOVERSION GOROOT`, `dotnet --version`, which honours `global.json`, `node --version`
  and `uv python find`, which reads `.python-version`
  (`farmlisten/language.go:124`, `:166`, `:222`; `farmlisten/node.go:61`);
- an HTTP GET of each tarball URL `package-lock.json` names, checked against the lock's hash
  (`farmlisten/dependencies.go:614`).

None of these runs module code; the Go calls carry the toolchain switch of path 2,
and the npm fetch reaches any URL an agent writes into the lock file.

What closes it: `GOTOOLCHAIN=local` on the hub-side Go calls, and the farm's own isolation on the farm side.

### 9. git hooks and git config

Every git call of lym goes through `gitexec` (`gitexec/gitexec.go:347`).
Its environment is the process's, less `GIT_DIR`, `GIT_WORK_TREE` and `GIT_OPTIONAL_LOCKS` (`gitexec/gitexec.go:429`).
lym sets no `core.hooksPath`, no `core.fsmonitor`, no `--no-verify` and no `GIT_CONFIG_NOSYSTEM`;
its only `-c` overrides are the housekeeping `gc.*` keys (`fabricengine/housekeeping.go:165`)
and `core.excludesFile` (`gitrepo/treereads.go:455`).
Only `gitrepo`'s patch and diff reads pass `--no-ext-diff --no-textconv` (`gitrepo/treereads.go:288`).

lym's unconfined git runs every hook kind:
commits in the task worktree, the records worktrees and Bolt (pre-commit, commit-msg, post-commit),
merges in the code checkout (post-merge), `worktree add` and checkouts (post-checkout),
pushes and the `pull --rebase` after a rejected push (pre-push, post-rewrite; `gitrepo/push.go:106`),
and `gc --auto` with `gc.autoDetach=false` (pre-auto-gc).
lym installs its own post-checkout hook into the hooks directory `core.hooksPath` resolves to,
and chains a hook it finds there as `post-checkout.user` (`fabricengine/hook.go:47`, `:113`).
It skips the install when the file holds its sentinel,
so a hook that keeps the sentinel line runs whatever else it holds.

Config that runs a program, and that lym's git honors from `.git/config`, `config.worktree`
or a file `include.path` names:
`core.fsmonitor` on status, add and commit; `core.hooksPath`;
`core.sshCommand` and `credential.helper` on fetch and push;
`gpg.program` with `commit.gpgsign`; `filter.<x>.clean`, `smudge` and `process`, and `merge.<x>.driver`,
each reached through a tracked `.gitattributes` that an agent writes in its worktree;
`diff.<x>.textconv` on a diff without `--no-ext-diff`, such as `websterengine/gitwrap.go:391`'s `diff --quiet`.

What a tented agent can change depends on its policy for the git common directory.
The planned Bolt policy makes Bolt's `.git/hooks` and `.git/config` read-only; no plan covers the code repository's.

What closes it: in `gitexec`, `-c core.hooksPath=<a lym-owned directory outside every grant>` holding lym's own hook,
`-c core.fsmonitor=false`, and no ext-diff or textconv on every diff;
and in every session's policy, the code repository's and the records store's `.git/config`,
`config.worktree` and hooks read-only, as Bolt's will be.

### 10. Executable keys in the worktree config layer

A per-worktree module stacks the template, Bolt's default file, the worktree's tracked `_lym/config/<module>.yaml`,
the machine file and the worktree's local file.
The local layer refuses every key that is not `CategoryNone`, but the worktree layer gets no category check:
`configengine/layers.go:585` only checks a template selector there.
An agent writes that file directly, or through `lym config <module> --layer worktree --set`, which consults no guard
(`configcli/doc.go:41`).
The worktree file is tracked, so it lands with the task and reaches every worktree forked after.

The per-worktree executable keys an unconfined process honors from it:

- `reed.tmux`, the program reed starts as the hub's tmux server (`reedengine/lifecycle.go:494`),
  and `reed.shell`, each pane's shell;
- `reed.tmux_conf`, a file tmux sources (`reedengine/tmuxconf.go:85`), whose `run-shell` lines run outside every tent;
- `reed.buttons`, whose `run` text a click on a status-bar button runs as a shell script
  (`reedengine/buttonclick.go:294`).

`batten`'s commands and `drift`'s steps already read only the template and the default layer, and warn on any other.
`claude.binary` and `codex.binary` are per-worktree too, but the launch line that runs them is inside the tent.

What closes it: the worktree layer refuses `CategoryExecutable` and `CategorySourcedFile` keys as the local layer does,
or every reader of such a key reads only the template and the default layer, as batten does.

### 11. `shuttle.tenting` turned off by the worktree

`shuttle.tenting` is a `CategoryNone` key of a per-worktree module, merged like any other
(`shuttleengine/config.go:117`, `:137`).
A `tenting: false` in the worktree's tracked or local layer turns tenter off for every later session launch,
gate call and `lym claude` start in that worktree, and the tracked file lands with the task.
The parent's ruling on c8d19684a kept the key open both ways on purpose.
It runs no code itself, but it turns paths 1 and 4 to 6 unconfined and lets the next session start outside a tent.

What closes it: the arbiter's option on c8d19684a, an on-only switch whose layers are OR-ed,
or a key that only the hub's default layer sets.

### 12. Plugin SessionStart hooks

Before a session on an engine other than Claude,
lym runs the SessionStart command hooks of each installed Claude plugin as `sh -c` in the session's working directory,
to hand that session the context the plugins add
(`claudeengine/pluginhook.go:160`, `:196`).
The hooks come from each plugin's `hooks/hooks.json` under the account's install paths
(`claudeengine/usersetup.go:199`).
A tented Claude session can change them if its policy grants write on the account's plugin tree.

What closes it: that tree read-only in every session's policy,
or running the hooks under tenter with the session's own confinement.

### 13. Commands held in Bolt config

Every hub-wide command key lives in Bolt:
`gate.tiers` and `gate.build`, `landing.deploy` and `landing.publish_verify`, `drift.capture` and `drift.compare`,
`language.rename_checks` and `desktop.window_command` (`desktophook/window.go:101`).
`lym config --layer default` refuses a session whose strand name carries a slug (`configcli/hubwide.go:66`),
a guard its doc says stops a mistaken write, not a determined agent (`configcli/doc.go:42`).
A tented agent reaches these files directly only if its policy grants Bolt,
and through Bolt's git only if it can commit there.

What closes it: Bolt's `_lym/config/` and `.lym/config/` read-only in every session's policy,
as `_tenter/` will be.

### 14. A daemon re-executing its own path

The dobby, the slack relay, the pusher and the status pane re-execute whatever file sits at their own path
once they see it change (`selfexec/identity_unix.go:37`).
A deploy replaces that file on purpose, path 7.
A tented agent replaces it only if its policy grants lym's install directory.

What closes it: no write on the install directory in any session's policy.

### 15. The IDE on a task worktree

lym writes `.vscode/` files into a worktree and starts `code` on it
(`ideengine/spawn.go:230`; `vscode/launch_linux.go:20`).
VS Code, outside every tent, runs a workspace task marked `runOn: folderOpen` and applies workspace settings
such as terminal profiles once the folder is trusted.
An agent can rewrite those files.

What closes it: opening task worktrees in VS Code's restricted mode, or never marking them trusted.

## Proposed changes

One per path, for the operator to turn into tasks.

1. Decide whether a driver's gate tier commands and build step run under tenter with the hub's one `_tenter/`,
   against the decision of 2026-12-10 that the gate runs unconfined; with tenter, the llm tier needs a network grant.
2. Set `GOTOOLCHAIN=local` and `-mod=readonly` on the gate's prebuild, source key and package expansion,
   and on `impactset`'s `go list` calls.
3. Make card verification refuse any Verify line that is not a single gate call,
   or run raw lines under tenter with the hub's `_tenter/`.
4. Run Drift's capture and compare under the same confinement as the gate tiers, whatever path 1 decides.
5. Build the hardener's dev lym from the parent's tree, or run `go run ./tools/deploy -dev` under tenter.
6. Run the language rename checks under the same confinement as the gate tiers.
7. No change: the landing deploy is where reviewed code becomes lym.
8. Set `GOTOOLCHAIN=local` on the farm's hub-side Go calls; leave the farm side to its own isolation.
9. Harden `gitexec`: a lym-owned `core.hooksPath` holding only lym's hook, `core.fsmonitor=false`,
   no ext-diff or textconv on every diff;
   and make every repository's `.git/config`, `config.worktree` and hooks read-only in every session's policy.
10. Refuse executable and sourced-file keys in the worktree config layer, or read `reed.tmux`, `reed.shell`,
    `reed.tmux_conf` and `reed.buttons` from the template and the default layer alone.
11. Make `shuttle.tenting` on-only across layers, or settable only in the hub's default layer.
12. Make the Claude account's plugin tree read-only in every session's policy, or run plugin hooks under tenter.
13. Make Bolt's config directories read-only in every session's policy.
14. Grant no session write on lym's install directory.
15. Open task worktrees in VS Code's restricted mode.
