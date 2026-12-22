# Overview: Loomyard

Loomyard is a multi-agent orchestration system for software development.
It takes a task from a written request to a reviewed change merged into the project.
Its core is **`lym`**, one Go binary that decides what happens next, keeps the state, runs git and checks each agent's output files.
Agents do the work that needs judgment, such as writing a plan or reviewing a diff.
The [README](../README.md) introduces the workflow and its main commands.

`lym` is a tree of CLI modules.
They include **board**, the task list;
**loom**, which drives one task's run through the steps of its recipe;
**fabric**, the git-coordination module over the code and its records;
and **reed**, the tmux overlay that hosts the agent sessions.
A command runs in its own process, writes its result to stdout and exits.
Work that outlives a command runs in background processes,
such as **dobby**, which starts and drives runs, and the **creel** daemon, which delivers messages between sessions.
State lives on disk, and file locks coordinate the `lym` processes of a machine.

Loomyard grew out of [Millhouse](https://github.com/Knatte18/millhouse),
a set of Claude Code skills and Python tools for running parallel sessions.
See [Principles](#principles).

[loomyard-overview.svg](loomyard-overview.svg) is a conceptual figure of how a board task becomes a landed commit.
It runs from the dobby that starts the run to the landing, and it carries a glossary of the weaving terms.

Module path: `github.com/Knatte18/loomyard`

## Naming: `lym` (binary) · `loom` (orchestrator module) · `ly` (skills)

Three distinct names for three layers, non-overlapping so that no name means two things:

- **`lym`** — the binary/CLI, **L**oom**Y**ard e**X**ecutable.
  It is one binary with a namespaced subcommand tree (`lym board`, `lym fabric`, `lym loom`, …).
  It is the analog of millhouse's `millpy` backend.
- **`loom`** — the orchestrator *module* (`lym loom start`, `lym loom status`):
  the domain that drives the phased run, a module like `board` or `fabric`.
  See the `internal/loomengine` and `internal/loomcli` package documentation.
- **`ly`** — the skill / orchestration plugin (the analog of `mill`);
  skills are `/ly-*`.

**Never name skills `lym-*` or `loom-*`.**
Skills are `ly-*`, distinct from both the binary (`lym`) and every module (`loom`, `burler`, …), so no name is shared between a skill and a script or module.
Internal Go feature packages follow the `<module>cli` / `<module>engine` split, e.g. `internal/boardcli` + `internal/boardengine`.
The package-naming rule is in [PATTERN-cli-cobra](../pattern/PATTERN-cli-cobra.md).

## Principles

1. **Toolkit-first.**
   Orchestrators are built on small, composable primitives (board, fabric, reed),
   as the [Execution stack](#execution-stack-orchestration-layers) layers them.
2. **Self-contained modules, deep internal tests.**
   All of a module's domain logic and its test suite live in its own package.
   What modules share is a thin layer of infrastructure plumbing — see [shared-libs/README.md](shared-libs/README.md).
3. **One-shot commands, state on disk.**
   A command does its work, writes its result and exits.
   A background process exists for work that outlives a command, such as watching, waiting or delivering.
   What must survive any process is kept in files, under file locks.
4. **cwd-authoritative; cwd ≠ git-repo-path.**
   Config and state resolve from the current working directory, which need *not* equal the git-repo root.
5. **Full control, incremental milestones.**
   Land one milestone at a time;
   refactors are behaviour-preserving with the existing test suite as guardrail.
6. **Correctness by tool-design, not by recall.**
   A `lym` command makes the *correct* path the path of least resistance.
   It makes drift *detectable* (`status` / a future `doctor`) instead of relying on an agent or operator remembering a rule.
   No on-disk operation is un-bypassable when a shell is available.
   The achievable bar is "right path is easiest + mistakes are detectable," **not** "wrong path impossible."
   Hard blocks (hooks, permission rules) are brittle and out of scope.
   Example: `lym fabric` owns the overlay's git so raw `git -C` is never *needed* (it would be more work),
   and `lym fabric status` flags drift — but it is a friction asymmetry, not a wall.
7. **Go where it can be; LLM only for judgment.**
   Everything deterministic — verbs, control-flow, parsing, distillation, geometry, git — is Go.
   An LLM handles only the judgment a program can't:
   review verdicts, triage, batch implementation, an orchestrator's recovery decisions.
   The seam is consistent everywhere: **fat Go verbs** (`lym <module> <verb>`) are the callable surface;
   an LLM session *drives* them and consumes **Go-distilled digests, never raw prose**;
   any **skill is a thin human wrapper** over those verbs, never where logic lives.

## Cwd Resolution Invariant

**All cwd resolution goes through `internal/lymcwd`, and nothing else.**
`lymcwd` owns cwd resolution alone, never a records path, a junction path, or any per-module subdirectory;
the module that constructs each of those owns it.

`internal/lymcwd` exposes this contract:

- `Getwd()` — the only permitted call to `os.Getwd` outside `cmd/lym/main.go`.
- `Resolve(cwd)` → `*Location` — resolves the current cwd into a legal worktree's coordinates, applying the strict cwd gate.
- `ResolveWorktree(root)` — the ungated variant.
  It serves callers that hold a worktree root rather than an acting cwd; see `docs/shared-libs/lymcwd.md`.
- `ResolveWithin(cwd)` — accepts a cwd anywhere under the anchored directory or in the records sibling.
  It serves a verb that only reads, or rewrites only files its caller names, which a session runs from wherever its harness moved the cwd.
- `ResolveInside(cwd)` — accepts a cwd anywhere in the worktree, above a subdirectory anchor too, or in the records sibling.
  It serves a verb that only reads lym's records and takes no path from its caller.
- `NamedWorktree(hubPath, name)` → `*Location` — the coordinates of another worktree of the hub, at that worktree's own anchor.
- `NamedWorktreeForWrite(hubPath, name)` — the same for a caller that places files under the anchor;
  it refuses a worktree on disk with no marker on a subdirectory-anchored hub.
- `ResolveForCleanup(root)` — `ResolveWorktree` for a caller that reports or removes a pair;
  it also takes a pair whose records sibling is missing.

`Location` carries `RepoName`, `HubPath`, `WorktreeName` and `AnchorRel`, plus the derived accessors `WorktreePath()` and `AnchorPath()`.
Every other geometry token is a per-module constructor, joined onto `Location`'s coordinates by the module that owns it.
The tokens are records paths, junctions, `_lym/<module>` and the hub-reserved name set.
See [PATTERN-cwd-resolution](../pattern/PATTERN-cwd-resolution.md) for the full per-token ownership map.

`lymcwd.Resolve` proves that cwd is the root of a git worktree and nothing more.
It succeeds in any ordinary git repository run from its root;
in that case the `HubPath` and `RepoName` it returns are fiction.
Proving a worktree is lym-initialized and Fabric-wired is a different layer's job.
See [PATTERN-cwd-resolution](../pattern/PATTERN-cwd-resolution.md) for the tier map.

**Raw `os.Getwd` and `git rev-parse --show-toplevel` are banned** outside `internal/lymcwd` and `cmd/lym/main.go`.
`internal/lymcwd/enforcement_test.go` enforces the ban at `go test` / CI time.
It walks the entire source tree.
It fails the build if either literal token is found in any non-test `.go` file outside the allowlist.
`TestEnforcement_GeometryLiterals` in the same file enforces the per-token ownership map itself:
no policed geometry token may be constructed as a string literal outside its registered owner directory.
`TestEnforcement_FabricVocabulary` enforces the separate Fabric Vocabulary Invariant, which bars the two side names outside the owner set it names.
They may not appear in identifiers, string literals, or comments in production `.go` files.
They may not appear in the embedded agent prompt templates either.
The fabric-sense phrase form of `host` is banned everywhere this test reaches, including inside the owner set.
Examples are `host repo` and `hostBranch`; the bare word is not banned.
The test sits in this file as a walk-helper convenience, not because the vocabulary rule is `lymcwd`'s to own; see [PATTERN-fabric-boundary](../pattern/PATTERN-fabric-boundary.md).

See [PATTERN.md](../PATTERN.md) for details.

## Documentation lifecycle

Two doc classes, opposite lifecycles:

- **Module designs** for **planned, not-yet-built** modules live in their board entry's body.
  The task building the module writes the design into the package's `doc.go`,
  and it leaves its own entry's body and scope unchanged.
  The landing marks the entry done and the board prune removes it; the implementation and tests then become the source of truth.
  A module's purpose and key design rationale live in its Go package header comment, next to the code it documents.
- **Durable Go-to-Go contract docs** (`contracts/specs/`) pin cross-module schemas a real consumer honors.
  They are **kept**, not deleted on landing.
  `loom-plan-spec.md` has by-need companions, such as `loom-plan-checks-spec.md` (the validation-check catalogue).
  LLM-facing producer format contracts live in the producer's own stencil under `contracts/stencils/`.
  Examples are what `Discussion-Write` and `Plan-Write` must write.

The other durable documentation is this `overview.md`:
principles, naming, the module and shared-lib map, the records contract, and this lifecycle convention.

## Records overlay model

lym organizes overlay artifacts (configuration, task state, raddle docs, and the board) into a **records repo**.
The records repo is a companion git repository, separate from the project's own repo, which stays pristine.
The two-sided design is documented in `internal/fabricengine`'s package doc.

### Topology

```
<hub>/                              (top-level Hub, NOT a git repo)
  ├── <prime>/                      (code worktree, main branch; git repo root)
  ├── <prime>-<records>/            (records Prime worktree; git repo root)
  ├── <slug>/                       (additional code worktree; git repo root)
  ├── <slug>-<records>/             (records worktree for <slug>; git repo root)
  ├── _bolt/                       (the Bolt checkout, records main-branch worktree; holds board.json)
  │     └── .lym/                   (hub-wide machine-local scratch; a real dir, never a junction)
  └── <RepoName>.code-workspace     (the hub's VS Code workspace; lym-owned)
```

`_bolt` is hub geometry, and `_portals` and `_launchers` are names no verb writes, so none of them can be claimed as a worktree slug.
The check is `fabriclayout.IsReservedHubName`.
`.lym` is slug-reserved too, but via `fabriclayout.StructuralNeverCommittedDirs` rather than as hub geometry.
It has no hub-level presence of its own.

### Git ownership

The **code repo** is the project's source of truth, maintained by developers.
All lym-specific artifacts live in the **records repo**, a separate git repository that lym controls.
This separation keeps code commits focused on project code and delegates lym infrastructure to the records.

### Artifacts location

| Artifact | Location | Repo | Purpose |
|----------|----------|------|---------|
| `_lym/config/` | Records worktree | Records | Live YAML configuration files for all modules (board, fabric); reconciled via `lym config reconcile`; a module resolves key by key through a layer stack, see [internal/configengine](../internal/configengine/doc.go) |
| `.env` | Records worktree | Records | Git-ignored per-machine environment variable overrides (KEY=value format) |
| `_lym/raddle/` | Records worktree | Records | A raddle run's directory: its proposal, cold proposal, approval record, state, staged store files and part records, reached through the `_lym` junction like every other `_lym` subtree |
| `_lym/usage/` | Records worktree | Records | A run's usage records: one file per agent session, the run's `run.json` and its `landed.json`, reached through the `_lym` junction like every other `_lym` subtree |
| `_lym/kept/` | Records worktree | Records | A run's kept records: the asks copies, the landing fixer reports, the landing record and the index row |
| `_bolt/` | Hub | Board | The Bolt checkout, a second records worktree, checked out on the code repo's own unsuffixed default branch (the records main branch in the common case) — never a separate clone, never a per-task records branch |
| Source | Code worktree | Code | Project source code |

### Durable vs ephemeral state (`_lym/` vs `.lym/`)

Two state roots with opposite lifecycles:

- **`_lym/`** — **durable, synced, portable.**
  Lives in the records repo (git-synced), so it survives a machine and transfers to another.
  Config, raddle, the board, and loom's orchestration **status** go here.
  Status is the current producer, run state, and per-producer-call history.
  Loom resume works across machines *because* its status is fabric-synced.
- **`.lym/`** — **ephemeral, local, machine-bound.**
  Untracked in both the code and the records repo, and changing constantly while a run is live.
  Each repo lists it in its own `.git/info/exclude`, never in a committed `.gitignore`.
  The live tmux runtime state goes here, because a pane ID or the tmux socket is meaningless on another machine.
  That is `reed`'s `.lym/reed.json`, described in the `internal/reedengine` package documentation.
  It holds the socket and session names and the strand table.
  The strand table lists each managed process with its session, parent, ephemeral pane id, and display spec.
  It is rebuilt by reconciling against live tmux on startup, never synced.
  A pane id is meaningless even on the same machine once the tmux server has restarted.
  Ids are server-global and restart at `%0`.
  So `reed.json` records the *pane generation*, the identity of the session incarnation its pane ids were bound against.
  It discards every binding minted against a different generation.

The test: **would this state mean anything on a different machine?**
Orchestration progress yes → `_lym/`.
A pane handle no → `.lym/`.

### Junction model

Each code worktree has a sibling records worktree.
Code worktrees use **junctions** (Windows) or symlinks to route writes into the sibling records worktree.
Worktrees are wired at `lym fabric clone` and `lym fabric add` time, with no separate setup step.
Each of them materializes junctions, `_lym`, and config in one call.

The wired junction set is not hardcoded, and it is not purely the repo-wide `fabric.pathspec` list.
It is `fabriclayout.StructuralCommittedDirs` ∪ `fabriclayout.StructuralNeverCommittedDirs` ∪ the hub-reserved-filtered config names, deduplicated.
The two structural sets, `_lym` and `.lym`, are injected in code and never read from `fabric.yaml`.
The third piece comes from the **repo-wide** `fabric.pathspec` list, recorded once at `<BoltDir>/_lym/config/fabric.yaml`.
It is read from the records main branch in the Bolt checkout, via `fabriclayout.BoltDir`.
It is filtered against `fabriclayout.HubReservedNames()`.
Those are the hub-structural tokens `_bolt` (the Bolt checkout), `_portals` and `_launchers`, which can never be a per-worktree junction.
`board.yaml` is hub-wide too: it is read and written at `<BoltDir>/_lym/config/board.yaml`, never in a worktree's `_lym/config/`.
A hub-wide module skips the worktree file in its layer stack, which [internal/configengine](../internal/configengine/doc.go) describes.
Because the pathspec is repo-wide, `lym fabric reconcile` converges **every** worktree to the same recorded set.
It adds a junction missing on disk, removes one absent from the wired set, and leaves one already correct alone.
No worktree carries its own drift-prone copy.
`lymcwd` itself stays config-blind;
it only resolves the cwd coordinates that `fabricengine` builds the junction records onto.
The junctions this repo ships with are placed at the repo's lym-anchor, `<code>/<anchor>/…`.
That is `<code>/` itself at the default `.` anchor:
- `<anchor>/_lym` → `<hub>/<slug>-<records>/<anchor>/_lym` (config junction, structural)
- `<anchor>/.lym` → `<hub>/<slug>-<records>/<anchor>/.lym` (machine-local scratch junction, structural)

Wiring also links agents' scratch directory, `<anchor>/.scratch` → `<hub>/<slug>-<records>/<anchor>/.lym/scratch`.
The link is excluded as `/<anchor>/.scratch` and is no junction of the wired set.
At a subpath anchor nothing is wired or excluded at the repository root.
`lym fabric reconcile` removes a root `.scratch` link and its `/.scratch` exclude line.

[PATTERN-cwd-resolution](../pattern/PATTERN-cwd-resolution.md) holds the rule that no hub-level container is ever junctioned into a worktree.
The Bolt checkout (`<hub>/_bolt`) is one such container.

The optional `fabric.pathspec` default is empty.
A records-backed module is wired by appending its directory name to `fabric.pathspec`'s template default, with no `fabric`/`lymcwd` code change;
that mechanism applies to *optional* directories only.
A structural directory is never sourced from `fabric.pathspec`.

A raddle run's directory is anchor-level by design.
It lives at `_lym/raddle/`, reached through the `_lym` junction, with no `_raddle` junction of its own.

Every junction is listed in the code worktree's own `.git/info/exclude`, never in a committed `.gitignore`.
A tracked entry in the user's repo would advertise that LYM is in use.
The entry is the junction's own anchored path (`/backend/_lym`, or `/_lym` at a root anchor), never a bare name.
A slash-free gitignore pattern matches at any depth.
On a subpath-anchored monorepo it would silently untrack same-named directories lym never wired.
`.lym` additionally seeds `.lym/` into the **records** repo's own `.git/info/exclude` at wiring time.
Records-side scratch then never shows as untracked dirt.
It seeds the kept directory's `.tmp-*` temp names there too, as `**/_lym/kept/**/.tmp-*`,
so a status commit never stages an atomic write's temp file.
Reads and writes through a junction are transparent to the CLI.
Code that writes to `_lym/config/loom.yaml` writes into the records repo without awareness of the indirection.

A real `.lym` directory already in a worktree is adopted rather than refused.
The first `lym fabric reconcile` moves its content into the records-side target and replaces it with the junction.
Several lym subsystems write `.lym` unconditionally, so such a directory is common.
`_lym` keeps the hard refusal (fabric never moves or deletes what might be the user's hand-authored content);
`.lym` is the one exception because its content is always lym's own machine-local scratch.

### Branch model

Records branches mirror code-repo branching.
A new records worktree's branch forks from the records branch named after the code worktree's branch at spawn time.
This guarantees subtasks (spawned from non-main branches) inherit the correct fork point:
branch isolation is **not** orphan-based but **merge-base-preserving** (each on its parent's timeline).
`_lym` is isolated by pathspec rather than by orphan topology:
junctions route it into the records, and the code repo's `.git/info/exclude` hides it.

### Records suffix convention

The records worktree for any code worktree is deterministic:
- Code: `<hub>/<slug>/` → Records: `<hub>/<slug>-<records>/`
- Code: `<prime>/` → Records: `<prime>-<records>/` (prime is the name of the main worktree)

The suffix is fixed and non-configurable, and `internal/fabricengine`'s package doc names it.
Records paths are computed on demand from geometry and do not require a registry.

### Status

- **Go implementation** (paths geometry, paired spawn, `lym fabric` command): implemented.
  `fabric` (paths geometry, paired `lym fabric add` spawn, and `lym fabric status|commit|push|pull|sync|diff|merge-in|merge|merge-stage`)
  is the sole git-coordination module.
  `status` is the unified both-sides uncommitted-change view.
  It also reports `merge_in_progress`, whether this pair has a fabric merge parked.
  Paired `lym fabric add` requires a records repo, which `lym fabric clone` builds; there is no separate hub-creator tool.
- **`lym config` command**: implemented.
  Bare `lym config` lists modules and verbs.
  `lym config menu` is the interactive picker, `lym config <module>` edits, and `lym config reconcile` reconciles.
  `lym config preset <language>` writes the hub config a new hub of a language starts from.

```
github.com/Knatte18/loomyard/
├── cmd/lym/
│   ├── main.go                   entrypoint: routes the <module> argument to a module
│   └── farm.go                   hands lym's facts to the farm server's modes, which run ahead of the root, and serves `lym farm watch`, the terminal view of what that machine runs for its peers
├── lymnet/                       the network module, `lymnet`, a Go module of its own that the root module requires: what machines that work together need, with the farm as its first consumer, standing apart from the CLI's own packages
│   ├── farmcaller/               the calling machine's half of provisioning a gate farm: its toolchains, the dependencies and lock files of a worktree, and the channel that sends a farm what a hub's runs need
│   ├── farmlisten/               the caller's farm listener: the farm it holds for each peer, an own-user runner's relayed session included, the bootstrap request it answers, the unix socket it relays gate calls' runs over with that socket's lease client, its state record and its lock
│   ├── farmserve/                the farm side: the command line modes, such as `lym farm serve` on the farm machine and `lym farm run` for one attempt of a tier there, served with the facts the program hands in, the serve mode's lock and handoff socket, stored pairings, connection to each paired caller, slot queue, runs and in-memory root, the runner mode that runs one attempt, the status record of the runs for peers with its reader, and own-user mode, which serves peers as the operator's user with each peer's runs under a subordinate id and holds an outbound SSH session to each hub of each sender its record approves
│   ├── farmcore/                 the hub side's gate farm decisions as functions from plain facts, with no I/O, tested as table rows at tier0: a tier run's placement bar, the listener's and farm server's starts, the listen verb's refusals, the listener's drain and what a farm attempt's end makes of its run
│   ├── farmjob/                  the job interface, the one seam through which a farm runs a tier's commands: a job goes in as a tree, its commands and its toolchain, and a result comes out
│   ├── farmlang/                 the facts a gate farm keeps of a language, as plain data, the names of the toolchain and dependency kinds behind them and how each dependency kind's cache lays out its files
│   ├── farmwire/                 the protocol between the farm server and its caller: the handshake, the authenticated frames, the frozen messages, the lease, run and queue messages and the stored pairing
│   ├── lymrelease/               a signed release: its manifest and signature, the release key and pin, the plugin tar, mirror and tree hash, the serial, the release directory's reader and writer, the verified-release check and the install
│   ├── netdirs/                  the names of the release, peer and farm directories, files, ports and accounts
│   ├── netlog/                   the module's debug, info and warning lines and their output, carried into functions lym hands in
│   ├── peerengine/               the machine-wide peer record, the offer token, the pending offers and the pairing code, this machine's key for each peer, the loopback ports pinned per accepted hub and the policy file a serving process reads
│   ├── peerservice/              the peer service's network side: discovery on the tailnet, the offer exchange, the link between approved peers and the release and creel mail it carries
│   ├── spawn/                    the module's process starts, logged through a function lym hands in
│   ├── sshdest/                  the parser of an SSH destination into its user, host and port
│   └── tailnet/                  the reader of `tailscale status --json` and the pure decisions over its status: which peers discovery dials and answers
├── internal/adoptcli/            the adopt CLI command (`lym adopt`, the takeover of beam projects or root, and the runs under them, from another machine)
├── internal/agentconfig/         the hub-wide `agents.yaml` config: the skills each role lym starts loads, and the effort of its Claude sessions and their subagents by role and model, a leaf
├── internal/agentname/           the sole former, parser and validator of agent names (`<shortname>:<slug>:<role>`), a stdlib-only leaf
├── internal/autonomyengine/      the autonomy module each dobby runs at `full`, acting through `lym` verbs as children: the triage agent's start over the triage lines its dobby hands it, the timed intake, the board tidy's note removals and the draft offers
├── internal/beamcli/             the beam CLI command (`lym beam`, the making and starting of beams from board project entries, and the wiring of their dobby, the prime's carrying the hibernate request, bringing back the Slack relay and restarting creel's daemon while tenting is on or at shim)
├── internal/dobbyengine/         dobby, the daemon of a self-driven beam worktree: it starts released tasks, its own and those of each root-driven beam it drives, drives their batten runs in passes, asks those beams' landings and spawns the board-tidy agent and a beam's describer agent, and one dobby of the machine at a time reflects over the friction notes several runs handed on; the prime's also concludes the intake agent and trims the hub scoper's build cache and squashes the board branch's history daily behind `fabric.bolt_squash`, expires the records store's archive tags on origin daily behind `fabric.origin_archive_tag_retention_days`, and tells the orch when the hub's tenter policy changes and which of its keys lag the agent policy lym ships, renews the hub's account logins near their token's expiry while tenting is on and tells the orch of an account whose login runs out within two days, alerts the orch and Slack on tenter's budget events, and every dobby sends its own orch triage lines for the covered notes under its beam, or at full hands each line, and its intake and tidy lines, to the autonomy module
├── internal/boardcli/            the board CLI command, whose `intake close` refuses inside a tent
├── internal/specverb/            the read-only verb that prints one deployed spec, the one text of a job several roles share, such as `lym board entry-types` and `lym beam triage-rules`
├── internal/hubboard/            a hub's board config: the `board` module's config with the layout and foreign-hub seams set, shared by the board and view CLIs
├── internal/boardengine/         the board domain kernel
├── internal/hubevents/           the hub's event record in Bolt: one JSON line per event, appended under the board's write lock and committed alone with digest.md, the rendered last day of important events, pruned by age, replayed by line id, and read by span; it owns the importance mark, and the web log beside the record, one line per web search or page fetch an agent asked for
├── internal/hubissues/           the GitHub issues of the hub's own repository that `lym board intake` lists, reads, comments on and closes, with each issue's trust verdict from its authors
├── internal/intakeagent/         the intake agent, which takes the hub repository's open issues onto the board in its own window, and its record of the strand and the issues it works
├── internal/triageagent/         the triage agent, which bundles a triage line's notes into tasks in its own window, its start, and the triage record its dobby concludes it from
├── internal/pullrequest/         the run's pull-request record and its GitHub calls, for PR-Review, Finalize and pair teardown
├── internal/reviewcli/           the review CLI command (`lym review <branch|pull request number>`, which files and releases a review task)
├── internal/reviewtask/          the review task: a sampler task over a branch origin already holds, and the read of whether its branch or pull request still stands
├── internal/cleanupcli/          the cleanup CLI command (`lym cleanup`, the routine cleanups of the hub prime's leftover state, a dry run by default)
├── internal/buildcache/          the trim of the hub scoper's shared build cache, such as the go command's GOCACHE, of entries unused for a day, run by `lym cleanup --apply` and by the prime's dobby daily and after a landing
├── internal/fabriccli/           the fabric CLI command (git coordination of code and records)
├── internal/fabricengine/        the fabric domain kernel
├── internal/gatecli/             the gate CLI command (`lym gate test`, the tier runner: the hub's test tiers over a scope, slotted, bounded, counted and logged; `lym gate status`, the holders of the hub's gate slots, the worktree's waits and the farm; `lym gate farm`, the hub's gate farm; `lym gate report`, the machine's run records totalled per slug, gate key and host, beside each slug's gate fixer episodes and each test package's cost baseline; `lym gate red-first`, the tests the worktree's diff adds or changes, run once on the merge base's code; `lym gate baseline raise`, the stated rise of test packages' cost or test count; `lym gate timed-host-rule`, the rule on the host of timed gate calls)
├── internal/gaterun/             the machinery of one tier attempt that `lym gate test` and the farm server share: the tied child shell, the CPU watchdog, the memory guard, the process cap, the memory cap lines, the prebuilt `lym` and the stray-file check
├── internal/farmlive/            tests alone: the farm tests that need a built `lym`, those that install or push a release and those of what a run does around its commands
├── internal/gatecore/            `lym gate test`'s decisions outside the farm as functions from plain facts, with no I/O, tested as table rows at tier0: a call's scope shares and diff bases, the tests a gate key holds, whether a tier starts its tests or reuses a green pass, the shared build, and how a detached call's front and runner answer and exit
├── internal/helpcli/             the help CLI command (`lym help [<command>...]`, `lym help index`)
├── internal/shortcutcli/         the top-level operator shortcuts (`lym a`, `lym s`, `lym p`, `lym r`) from one embedded file
├── internal/idecli/              the ide CLI command
├── internal/ideengine/           the ide domain kernel
├── internal/ideconfig/           the hub-wide `ide.yaml` config: the files a VS Code window lym opens shows on start, per place, and whether a markdown file opens rendered
├── internal/pairteardown/        the one sequence that ends a pair: quiet wait or the skip's run-lock wait, refusal probe, owned-process end, loop and reed session end, then fabric removal
├── internal/reedcli/             the reed CLI command; inside a tent its `list`, `status` and `remove` answer through the strand broker and its other verbs refuse, naming the host shell
├── internal/reedengine/          the reed domain kernel (overlay + strand bookkeeping); a tented verb never reaches it, since a tent that can reach reed's socket or the user's tmux sockets is refused
├── internal/reedengine/render/   pure display-vocabulary leaf (Anchor, Display, ValidateDisplay)
├── internal/relayengine/         the run relay each dobby runs at every level: run posts and dobby lines to the orch, the answerer, holds and user notes
├── internal/reportcli/           the report CLI command (`lym report convergence`, the convergence report, `lym report timing`, the timing report, `lym report cost`, the cost report, `lym report raddle`, the predicted-against-actual cost of each filed Sketch, `lym report replies`, the read-only count of creel's expected replies, `lym report landed`, which lists archived runs and extracts one run's kept records, `lym report fixers`, the tally of archived runs' gate fixer episodes, and `lym report digest`, a span of the hub's event record summarized by entry with the wakes and batched events per class, `--important` for the events that matter, prime only)
├── internal/reportengine/        the report domain kernel (finished runs, wakes, stops, repairs, review rounds and landings and the orch's settle times per stop class for convergence, per-run time, waits, attempts and stop settlers for timing, per-cell dollars, hours and cost fits from the runs' usage records for cost, each filed Sketch's predicted cost against its parts' actual cost from the raddle store for raddle, read from git objects, and the per-role count of creel's expected replies, read from the creel log, and each archived run's per-row tally of its gate fixers' outcomes and time, read from the kept gate fixer records, and the hub digest, a span of the hub's event record grouped by entry beside the board, with its wakes and batched lines per class)
├── internal/restorebytes/        the measurement of what a language's dependency restore sends to untrusted hosts: the restore runs from a stage that confines itself through tenter's Landlock restriction, every TCP connect fenced to an in-process tenter proxy in log mode under the shipped agent policy's budgets, and the proxy's events are summed per host
├── internal/retrocli/            the retro CLI command (`lym retro`, filing and releasing the darn task that audits landed runs from their transcripts, prime only)
├── internal/retroengine/         the retro domain kernel (the last retro's stamp, the landed runs a retro covers under its cap, and the retro task's body and board fields)
├── internal/orchcli/             the orch CLI command
├── internal/orchengine/          the orch domain kernel (config, stencil renders, persisted state, cycle state machine)
├── internal/orchroute/           the orch lookups below `orchcli`: the orch paths, the liveness of a worktree's orch, its strand name and the walk to the orch a notice goes to (`Destination`, `Asker`)
├── internal/ghissuescli/         the ghissues CLI command
├── internal/ghissuesengine/      the ghissues domain kernel
├── internal/selfreportcli/       the selfreport CLI command, which refuses inside a tent
├── internal/selfreportengine/    the selfreport domain kernel, filing LoomYard bugs to LoomYard's own repository only
├── internal/shuttleengines/      the engine registry: the named engines a shuttle config builds into a set, and the only production importer of a concrete engine, and the reed-access seam, which gives a verb in-process reed outside a tent and the strand broker's client inside one
├── internal/operatoragent/       the spec and opening prompt of the agent session a status-bar agent button starts through `lym shuttle agent`
├── internal/shuttleparity/       the per-seat comparison of the engines' launch manifests: the seat catalog, the manifest report behind `lym shuttle manifest`, and the parity tests over every seat and launch-spec producer
├── internal/hardenshed/          the Hardener campaign's engine: live gate, sandbox hubs, sandbox reaper and round rows
├── internal/shedengine/          generic outer phase-FSM: walks one flat producer list, honoring resume, crash-recovery, and pause at producer granularity
├── internal/shedtransient/       the one translation from lower-level failure classifications into the shed engine's transient mark
├── internal/seatengine/          the seat runner: starts, joins, probes, resumes and stops a chair and its advisors over shuttle, each seat in its own strand
├── internal/shedadapters/        the Shed engine adapters (Webster, Weaver, the Burler review and fix row producers, MultiLLMProducer, and the Bouncer) over shuttle/websterengine/burlerengine/seatengine
├── internal/loomcli/             loom's cobra module: the session bootstrap, arming `internal/shedverbs`' generic status and pause verb bodies, and mounting `internal/sheddriver` for `lym loom drive`, with `lym loom broker-run` the other hidden verb, the host runner of a brokered strand start or relaunch
├── internal/loomcore/            the `lym loom` verbs' decisions as functions from plain facts, with no git, process or file I/O, tested as table rows at tier0
├── internal/webstercore/         the `lym webster` verbs' and the webster engine's decisions as functions from plain facts, with no git, process or file I/O, tested as table rows at tier0
├── internal/loomshed/            loom's own row-name constants and producer constructors over `shedengine`
├── internal/loomrecipe/          assembles the `*shedengine.Shed` of the tapestry, arras, darn, pawl, sampler, motif and raddle recipes from their embedded files, and expands tapestry's `Motif` block from motif, the recipe that makes a sketch, the decision record, and tapestry's `Arras` block from arras, the rows after Discussion
├── internal/shedrecipe/          the engine registry — the name to `ShedProducer`-constructor mapping a recipe loader resolves each row's `Engine` against
├── internal/shedbuild/           the recipe file format's loader and builder — decodes a recipe document and assembles the producer-definition list the shed engine already consumes
├── internal/shedverbs/           the generic run/step/status/pause/goto cobra verb bodies shared by every module that arms a `*shedengine.Shed` onto a CLI subtree
├── internal/sheddriver/          the shed layer's Go driver: its settle loop, rule table and hand-back, the tackler agent call, and the `shed` config module, told its paths and seams by the arming module
├── internal/shedcli/             the `lym shed` subtree: a named-recipe arming table for the tapestry, arras, motif, raddle, darn, pawl, sampler, hardener and batten recipes plus the three CLI seams that register it under the lym root
├── internal/runpusher/           the background pusher of one push target: its start conditions, spawn, push loop, parent step and exit protocol
├── internal/pushledger/          the machine-local ledger of owed pushes and unpushed landings, one entry per push target
├── internal/statuscommit/        the shared per-transition status commit core (skip while mid-merge, commit hard-errors, start the worktree's pusher) that `loomcli` and `battencli` wrap
├── internal/statuspane/          the pane mechanics the runs overview and the gate checklist share: a redraw-in-place pane loop and a lock-free status-file reader
├── internal/landingshed/         landing's general ShedProducers, the PR-Review row and Finalize, which halts inside a tent before a push or pull-request write, shared by reference across producer lists
├── internal/landingqueue/        the landing queue of one parent branch: its entries, their outcomes, the move mark and the gate mark
├── internal/landingwait/         a run's landing wait record: each batch wait and parent lock wait stretch its Finalize spent on other runs, by kind
├── internal/pawlengine/          the pawl recipe's own producers, Beam-Up, Beam-Await and Beam-Down, the land request Beam-Await consumes and the beam's ready record, told their geometry and seams by their caller
├── internal/failuretrace/        traces a failed Finalize verify log to the plan cards, batch commit ranges and untraced locations the landing failure record carries
├── internal/darnengine/          the darn recipe's hub-wide `darn.yaml` config and the verify command every darn verify reads
├── internal/desktophook/         the hub-wide `desktop.yaml` config with its window placement keys, the machine's window command, run after `lym reed window` and `lym ide` open a window and cancellable by its caller, and the machine's added status-bar buttons
├── internal/kwinplace/           the KWin and kscreen boundary, the plan that opens a terminal window straight on its KDE Plasma desktop, the flow that puts it into a free tile of the tiling the operator set there, the retile that puts a hub's windows back in their places, and the timed read that homes a window moved by hand where it stands
├── internal/desktoplauncher/     the desktop launchers that run `lym machine start`, one per hub and one for every hub, and one per registered Claude account that runs `lym claude login <n>`: a `.desktop` file on Linux, a `.cmd` file on the Windows desktop, through `wsl.exe` under WSL, and the sole namer of where they live
├── internal/samplerengine/       the sampler recipe's hub-wide `sampler.yaml` config
├── internal/heddleengine/        heddle's instruction layers, the one lym ships in its binary and the repository's `heddle.json`, each entry's condition on the files the repository tracks, lym's rules for where an instruction lives, their rendering into a worktree's CLAUDE and AGENTS files, its `.claude/settings.local.json`, its `board-policy` skill, its `PATTERN.local.md` and a session's system prompt, the Bolt checkout's files of what each kind of target receives, `ORCH.md` of what an orch session reads at its launch among them, indexed by `HEDDLE.md`, and the hub-wide `heddle.yaml` that turns the hub's overrides of shipped entries on
├── internal/driftengine/         regression around a task: the hub-wide `drift.yaml` config, the drift paths and records, the capture and compare runs and the Drift rows' producers
├── internal/driftcli/            the `lym drift` commands (`check`, `amend`, `capture`, `defer`, `status` and the hidden `capture-child`) and their worktree wiring over `internal/driftengine`
├── internal/envconfig/           the hub-wide `env.yaml` config: the environment variables lym exports to gate tiers and the shared build, Drift capture and compare, and agent sessions, with a machine layer that wins name by name
├── internal/languageconfig/      the hub-wide `language.yaml` config: the skills every code role loads after its own, the verify tiers the plan, review and implementer prompts render, the hub's structure-aware rename tools the implementer prompts render, and the commands that prove those tools run before a batch with a symbol rename begins
├── internal/langtable/           lym's shipped language table: one row per language with its files and gate facts and the adapter kinds behind them, the closed set of kinds per concern, and the sole parser of the embedded table file
├── internal/lenses/              the `lenses.yaml` config: the lens and fan library burler, tapestry and darn read, holding only the names a repo tuned while the template, with the language layer a hub picks laid over it, supplies the rest, and the fan key grammar tapestry and darn share
├── internal/mergeresolve/        the merge-in and LLM conflict-resolution engine that the producers of `internal/landingshed` call
├── internal/frictionengine/      the friction reflection agent's launch spec and prompt over the notes several runs handed on, the scan of the hub friction directory's `runs/<slug>/` layout, and the statuses a loom run reports; a dobby starts and settles the agent, and no loom row, halt or stop runs one
├── internal/hubgeom/             the hub-mode told-geometry teller that converts a resolved `lymcwd.Location` into each engine's geometry struct
├── internal/standalonegeom/      the told-mode geometry teller that builds each engine's geometry struct from told absolute path strings
├── internal/cliwire/             the shared standalone/hub wiring resolver for the standalone-capable CLIs, the layer that runs after `preflight.ResolveMode` has chosen a mode
├── internal/hubreconcile/        the hub config walk run once after a binary change, by the first start verb or verb outside `lym config` that loads the loom, arras or motif config: build stamp, hub lock, reconcile and commit of every worktree's config
├── internal/preflightshed/       the general `Preflight` `ShedProducer` over `internal/preflight`'s tier-1/tier-2 checks, shared by reference across producer lists
├── internal/preflight/           orchestrator-agnostic tier-1/tier-2 precondition checks (geometry, worktree-pair cleanliness, Fabric readiness/sync) + the shared Report result type
├── internal/lymcwd/              cwd resolution entry gate (the sole owner of cwd resolution, nothing else)
├── internal/dotgit/              the one `.git` parser (git dir, common dir, repository test, walk-up to a worktree root) and the in-process config listing, a stdlib-only leaf
├── internal/durfmt/              the duration formats the status panes and the timing report share, minute-resolution for growing times and second-resolution for closed spans, a stdlib-only leaf
├── internal/consoletitle/        the one join of a console window's title, `<T#> [<hub shortname>:<P#>] <name>` or `ORCH [...]` with a missing part left out, shared by VS Code and terminal windows, a stdlib-only leaf
├── internal/machinename/         this machine's name, read from the machine file in the per-user config directory before the hostname rule (the hostname cut at the first dot and lowercased), the sole reader of the hostname and of that file, a leaf over the standard library and `internal/standalonestate`
├── internal/machinecli/          the `lym machine name` command, its seams and the owner sweep, `lym machine start`, which brings back what this machine owns in every live hub, keeps the desktop launchers and starts the peer service and the own-user farm server, `lym machine setup`, `lym machine release key`, `lym machine release trust` and `lym machine restore-bytes`, which measures what a language's first restore sends from a checkout
├── internal/peercli/             the `lym peer` command: `start`, `offer`, `approve`, `slots`, which changes an approved peer's slot cap alone, `join`, which is groundwork that approves nothing, `revoke`, `keep-off`, `list`, `serve on|off` and the forced command `link`, which lists the hubs an own-user runner may link to and relays its session to a hub's listener, thin calls into `lymnet/peerengine`
├── internal/versioncli/          the `lym version` command: the running lym's build and the serial of the release this machine holds
├── internal/netstate/            lym's resolver of the per-user state directory it hands to the release and peer packages, and the running-deploy lock there
├── internal/machinesetup/        the report of what this machine lacks for lym and its live hubs: lym's own programs, each hub's language rows' programs, the claude program, the GitHub token, the Claude accounts and tenter's kernel checks, each with its fix
├── internal/sleepjournal/        the machine's suspends and hibernates read from systemd-sleep's journal entries, spawning no process, a stdlib-only leaf
├── internal/lymdirs/             the two directory-name tokens (`_lym` durable, `.lym` ephemeral), a leaf that imports only the network module's names
├── internal/buildinfo/           the ldflags-stamped build channel, a zero-import leaf
├── internal/buildvcs/            the running binary's VCS identity, a stdlib-only leaf
├── internal/standalonestate/     target-path-to-hash8-and-state-directory derivation, also resolving the per-user config directory, a stdlib-only leaf
├── internal/segmentcolor/        the loom segments, lym's color palette and its tmux colors, a stdlib-only leaf
├── internal/selfexec/            the self-re-exec helper a long-lived pane process calls on a changed binary, and `LymBinary`, the one lookup of the running lym binary for a pinned or spawned command, which refuses a test binary; a leaf over the standard library and `internal/logger`
├── internal/gopanic/             starts a goroutine whose panic goes to the catcher its context carries, so a panic in a pass a dobby runs in process ends that pass alone, or, for a group of goroutines, to the one that waits for them; a stdlib-only leaf
├── internal/runproc/             the owner record of a run's detached and long-lived processes, one file per process under the run's slug or the hub scope, and the one sequence that ends them, a leaf over the standard library, `internal/proc`, `internal/state` and `internal/logger`
├── internal/fswatch/             the one file-change event source over fsnotify, a leaf
├── internal/configengine/        shared config resolution
├── internal/gitexec/             shared git operations
├── internal/gitshim/             the git that a tented session, or one started with the shim, finds first on PATH: it passes each call to the real git, forwards a write of the session's repository to the strand broker after running the commit hooks, or refuses it
├── internal/gitshimcli/          the hidden `lym gitshim` verb, which the session's git script runs
├── internal/toolfloor/           the git and tmux version floor and its version-line parser, a stdlib-only leaf
├── internal/gocmdenv/            the `GOTOOLCHAIN=local` and `-mod=readonly` pins of a go command run on a worktree's module, a stdlib-only leaf
├── internal/gitrepo/             typed Repo over one local git checkout: go-git for local reads, gitexec for remote-auth/mutation
├── internal/githubclient/        GitHub token resolution, caching, and authenticated *github.Client construction, the token's own login, the credential directory outside every tent and the proxy route a tented call takes — no other per-operation wrappers
├── internal/lock/                shared file locking, refusing a lock file in a tracked tree
├── internal/lock/oslock/         the plain OS file locks `internal/lock` builds on, for a lock file that never sits in a checkout
├── internal/lymtemp/             lym's per-user temp root in the system temp directory, one locked run directory per process and the sweep of dead owners' run directories, a session directory for a process that outlives its starter, swept once the owner path it names is gone, a leaf over the standard library and `internal/lock/oslock`
├── internal/gateslot/            the hub-wide pool of gate slots: file-lock slots, holder records, the inherited-slot environment and wait records, the test packages' cost baselines and the run record's test count findings
├── internal/cardverify/          the runner of a plan card's `**Verify:**` lines, shared by webster's record-batch re-run and `lym gate card-verify`: a gate call runs unslotted, any other line takes one slot under a timeout
├── internal/parentlock/          the per-branch parent lock: one record valid while its owner process lives, a ticket queue and compare-and-release
├── internal/tendercli/           the `lym tender` commands (`pause`, `resume`, `revive`, `status` and `reap`) and the network gate every lym process in a hub runs under
├── internal/tenderengine/        the pause, resume, revive and status sequences over seams: the entry, the grace, the Esc, the resume line and the revive line
├── internal/hibernatecli/        the `lym hibernate` commands (`request`, `cancel`, `status`), their hub wiring, the prime dobby's carrier, the `systemctl` spawn, and the hub pause and confirmation `lym beam stop --all` runs
├── internal/hibernateengine/     the hibernate request file, the submit, cancel and status sequences, and the carrier the prime's dobby runs the request with, over seams
├── internal/hibernateconfig/     the hub-wide `hibernate.yaml` config: whether the wake from a `lym hibernate request` lifts the hub pause that request added
├── internal/viewconfig/          the hub-wide `view.yaml` config: the hub view's layouts
├── internal/hubview/             the hub view's loopback server, its trust checks, layouts, panels and board writes
├── internal/viewcli/             the `lym view` CLI command (`open`, `serve`) and the hubs it hands the hub view
├── internal/reportconfig/        the hub-wide `report.yaml` config: the run count a cell of `lym report cost` needs before it shows figures, and the days the hub's event record keeps a line
├── internal/hubregistry/         the machine record of hubs in the hub directory under the per-user state directory, which maps a hub's shortname to its path, creel socket and repository, over `internal/state` and the Bolt shortname record
├── internal/sandboxhub/          whether a run session of one hub may write another hub's hub-wide config, create tasks and set a task's profile on its board, pause, resume and revive its runs (a piecer excepted for runs) or defer a run's drift baseline, the deferral also admitted to the owning hub's orch, from the owning hub's `creel.sandbox_hubs`, bar a write of the other hub's `creel` config, over `internal/hubregistry` and the Bolt shortname record; the closed table of verbs `lym sandbox` runs on such a hub, the judge that admits a typed request of a row, its config write rules and its tenting gate, the host runner of a row's lym child and the in-process reader of a sandbox task's records
├── internal/sandboxcli/          the `lym sandbox` command, which reads its command line into a request of `internal/sandboxhub`'s table and runs the admitted row, or inside a tent sends the request to its hub's strand broker
├── internal/tenting/             finding the lym binary that runs tenter as its `lym tenter` verb, resolving an agent's config directory and placeholder values, checking a start, creating the hub's agent cache, writing the git shim directory, and rendering the shell line or argument list that runs a program under `lym tenter run`
├── internal/creelconfig/         the hub-wide `creel.yaml` config: the shortnames of the hubs whose orch this hub obeys, the daily Slack byte budget of the hub's tented senders, and the shortnames of the hubs of the machine this hub owns as sandboxes
├── internal/creelcli/            the `lym creel` commands (`post`, `inject`, `interrupt`, `forward`, `read`, `inbox`, `log`, `hold`, `release`, `hubs` and the hidden `daemon`, `hook-read` and `hook-wait`), their hub wiring, the delivery adapter over reed and shuttle, the seam the daemon's broker verbs go to, the dial through which a tented verb reaches reed only through the daemon's strand broker, the Go client with its reply probe, and the peer service's machine mail over the hubs' daemons
├── internal/creelengine/         the per-hub message daemon: the journal-folded pool of mail and queued injects, sender identity, reminders for a strand without hook delivery, the per-strand mail flags, the tool-boundary and Stop claim, the idle waiter and bell, injects, holds, the removed-holder sweep, the refusal of a tented sender's mail to an untented strand, the tented Slack byte budget and the socket protocol, whose broker verbs `broker-start`, `broker-list`, `broker-end`, `broker-relaunch`, `broker-git` and `broker-sandbox` go to a broker seam with the connecting peer, the client's retry of those verbs under a keep-warm cap while no daemon answers, and the resolve of a tented post's parent, over a delivery seam
├── internal/strandbroker/        the strand broker's rules as functions from plain facts with no I/O, and a handler shell that gathers the facts and carries out the effects: the placement of a tented caller by its pane and identity record, the scope of the six requests (start, list, end, relaunch, git, sandbox), the typed start spec with the fields it refuses, the typed git request with the rules on what a stage, commit, reset, records commit or pull, or board commit or pull may reach, the typed sandbox request judged by `internal/sandboxhub` on the placed caller and run on the host, and the run directory's request, prompt and result files
├── internal/slackcli/            the `lym slack` commands (`login`, `setup`, `start`, `stop`, `away`, `back`, `status` and the hidden `relay`, `hook`, `bar` and `toggle`), their pane check and hub wiring
├── internal/slackengine/         the per-hub Slack relay: the Web API client, the Socket Mode connection, the machine's credential and presence files and the hub's setup, forwarding, channel-map and relay-state files, the push-woken inbound read of each orch's channel with its presence commands, the outbound read of mail for SLACK, and the relay's run loop and double-fork start
├── internal/output/              shared JSON output
├── internal/modelspec/           model-spec parser + models.yaml registry leaf
├── internal/runprofile/          the hub's named run profiles in profiles.yaml: template, layered-load spec, loader and lookup
├── internal/pattern/             PATTERN directive leaf (anchor PATTERN.md and the rendered PATTERN.local.md inlined per role) + format checker
├── internal/friction/            the Tier 2 friction-note directive leaf, consumed by webster, burler, and loom
├── internal/shell/               provider-invariant pane-shell mechanics leaf (pwsh + posix)
├── internal/shellguard/          the one neutral table of the guards lym installs against shell commands, rendered by each engine
├── internal/commentlint/        the comment line lint: fixed-column wraps and over-long lines in the `//` comment blocks a diff creates, over a told worktree and base
├── internal/patternlint/        the PATTERN headroom lint: growth of the overview past its headroom line, over a told worktree and base
├── internal/notebooklint/       the Jupyter notebook lint and strip: a notebook a change touches that holds outputs, and the clearing of its outputs and execution counts, over a told worktree and base
├── internal/tierlint/           the test tier lint: a test file whose functions do not each name one tier through `tiergate.Require` (`tiercheck.Require` in the network module), over one file's source or the test files a told worktree changes against a told base
├── internal/impactset/          the impacted-set command a gate key's `diff` scope runs: the packages a diff reaches over the import graph, plus the `//lym:guard` tests, or a fallback reason to run the full verify
├── internal/testcost/           the cost line a test binary prints once its tests have run, and its sole parser: counts of the costly operations its tests made and its CPU time
├── internal/testcover/          the per-test coverage engine of `cmd/testtiming -redundancy`: runs each test of a package alone under a coverage binary and judges contained and removable tests
├── internal/testreach/          the tests a diff adds or changes, and each package's count of tests and subtests, found from the file contents of both sides; runs no git
├── internal/dotnetimpact/       the `dotnet` scoper's derivation: the test projects and test classes a C# diff or a card's targets reach, by type-name closure over the source, or a fallback reason to run the tier whole
├── internal/importimpact/       the import closure every import-reading scope kind shares: a diff's or seeds' test files by the hub's row and a language's import reader, the drops of tool output and the whole fallbacks
├── internal/pythonimpact/       the `python` scoper's import reader over `internal/importimpact`: the modules a Python file imports, read with its own lexer, and the pytest test functions a diff changes
├── internal/typescriptimpact/   the `typescript` scoper's import reader over `internal/importimpact`: the specifiers a TypeScript file imports, read with its own lexer, resolved as TypeScript's bundler resolution does through the tier's tsconfig paths, and the tree settings that run a derivation whole
├── internal/rustimpact/         the `rust` scoper's derivation: the Cargo workspace members a Rust diff or a card's files touch and the members depending on them, read from `cargo metadata`, or a fallback reason to run the tier whole
├── internal/runplan/            the run-plan state and batch machinery an implementer embeds and calls: plan fingerprint and file hashes, recorded partition, batch records, the batch report contract, dispatch re-resolution and plan-conflict record, post-batch checks, suspect-path checks, digest, card gates, report await and verify-failure record, told its paths and each refusal's way forward by the implementer
├── internal/weaverengine/       Weaver, the cold-start implementer with model escalation
├── internal/weavercli/          Weaver's cobra module, mounted on the root: `lym weaver reset`
├── internal/verifytree/         the one plan-verify function: clean-tree check, verified-tree record and running marker, used by landing, both webster gates and `lym webster verify`
├── internal/verifyrun/          in-process shell-command runner behind `internal/verifytree` and webster's card-verify rerun
├── internal/unusedimports/      the import remover kinds' code and the step that removes the unused imports of the files a branch changed, just before the formatting: checks the removal with one run of `gate.build`, commits it or puts it back; `gate.unused_imports.remove: true` turns it on
└── internal/sourceformat/       the formatter kinds' code and the format step a run's code-writing rows run once their gates have passed: formats the files a branch changed, commits the rewrite and records the formatted trees a green pass carries to; `gate.format: false` turns the step off
```

`cmd/lym` is `package main`;
everything else is in `internal/`.
`main` is the only thing that imports a module.

## Module dispatch

`cmd/lym/main.go` assembles all modules into a single cobra root via `newRoot()`.
Each module contributes a `Command() *cobra.Command` that is passed to `root.AddCommand(...)`,
so every module and subcommand is discoverable via `lym --help` without any central dispatch table.
The `help` module is the one exception:
`newRoot()` mounts it with `root.SetHelpCommand(helpcli.Command())` followed by `root.InitDefaultHelpCmd()`,
replacing cobra's built-in help command.
Adding a module takes three steps:
import the package, add `<module>.Command()` to `root.AddCommand(...)` in `newRoot()`, and append the module name to `root.Long`.
Every invocable command also carries an `audience` annotation (`operator`, `role` or `internal`).
`lym help index` renders the operator commands as a one-line-per-command index of the running binary.
The `ly:cli` skill carries that index, and the orch's role file points at it.
Which commands count as invocable, and so carry one, is the audience bullet of [PATTERN-cli-cobra](../pattern/PATTERN-cli-cobra.md).
A tree walk in `cmd/lym/clitree_test.go` pins the form of `Use`, `Short` and `Long` beside the audience.

`main` and the tests share `run(args, stdout, stderr)`.
It builds a fresh root, runs it through `clihelp.RunRoot` and returns the exit code;
a test passes one buffer as both writers, so it neither spawns a binary nor traps `os.Exit`.
A test drives one module without the cobra root through `clihelp.Execute(<module>.Command(), out, args)`,
or through `clihelp.ExecuteIn(<module>.Command(), cwd, out, args)` at an explicit working directory.
`ExecuteIn` seeds `cwd` into the execution context.
The module's handlers read it back via `lymcwd.CwdFrom(cmd.Context())` instead of the process working directory.
`clihelp.ExecuteIn`, `clihelp.RunRootCtx` and `clihelp.WrapRunCtx` carry a context into a command's execution.
They seed an explicit cwd or propagate an existing context instead of relying on the process working directory.
A handler reads the cwd back via `lymcwd.CwdFrom(cmd.Context())`.
`cmd/lym/main.go` uses `RunRoot`.

All commands print JSON: `{"ok":true, ...}` on success, `{"ok":false,"error":"..."}` on failure (exit code 1).
On a terminal, an `operator` command prints each envelope line as a short summary, rendered by `output.Summary`.
The summary gives the outcome, the fields, and each error, warning and way forward on one line each.
Long lists collapse to a count.
The global `--envelope` flag keeps the JSON on a terminal,
and output that is no terminal, such as an agent's or a script's, always gets it.
`clihelp.UseReadableOutput` makes the choice in the root's pre-run.

## Modules

User-facing modules each get one `lym <module>` namespace:

- **board** — the task-tracker board, which is also the roadmap (`internal/boardcli` + `internal/boardengine`).
  One `board.json` store holds every entry, and each entry is a task or a note with labels; only a task runs.
  `board.types` and `board.labels` are maps from label to description;
  `lym board labels` prints both in file order.
  `board.default_recipe` names the recipe a task with no recipe field runs, `darn` in the template.
  `board.bundled_fixes_project` names the project bundled fixes go to, none in the template;
  the autonomy module offers the orch each draft task in it on its own.
  A Sketch, or any discussed note whose decision record is stored, becomes a task only as a raddle run's entry.
  A plain `lym board promote` of it makes that entry.
  `lym board raddle <slug>` prints the approved proposal from the raddle store on the Bolt.
  The store keeps a filed Sketch's proposal until prune leaves neither the Sketch nor any entry it filed on the board,
  and then removes the store; `lym report raddle` still reads it from the board branch's history.
  Once `fabric.bolt_squash` has folded the days, the history read misses some removed stores.
  It misses a store added and removed within one folded group, or removed before the baseline.
  It also misses an earlier group's store whose slug a later group removes and files again,
  and the new store then takes the missed store's filing time.
  Any other store takes the commit time of the group that added it as its filing time.
  A store added in the baseline has no filing time, so it counts every tag before the next store of the part was filed.
  `lym board intake` lists the open issues of the hub's own GitHub repository not yet on the board.
  It imports one as a note or folds it into an entry, and it closes noise with a stated reason.
  The hub's repository is the one its recorded binding names, else its origin remote,
  so only the loomyard hub's intake reads LoomYard's issues.
  Intake never goes through selfreport.
  Inside a tent `lym board intake close` refuses, and `import` writes the board and leaves the issue's comment and close to a host shell.
  `lym board intake start` starts the intake agent, which triages every open issue in its own window.
  `lym board triage start` starts the triage agent over one triage line's notes, as the Autonomy section says.
  The board bounds that agent's strand to its listing's four outcomes.
  Intake trusts the account of the hub's token and each login `board.intake_trusted_logins` lists, none in the template.
  Only the operator sets that key: `lym config` refuses it from every agent session, the orch's included.
  An issue any other account wrote to stays open on GitHub and off the board:
  the agent sees only its number, and the `[dobby intake]` line names it as waiting for the operator's vetting.
  Once the operator has vetted it, the operator or the orch imports it as an ordinary note,
  with `"vetted_comments"` set to the number of comments the operator read.
  The import is refused when the issue now holds another number, so a comment added after the vetting is read first.
  While the prime's `beam.autonomy` is full, the prime's dobby lists the open issues every `beam.intake_interval_min`
  and starts the agent when one was written wholly by trusted accounts; at every level it concludes the agent.
  Where a line to the orch names issues as waiting for vetting, it gives their count and first numbers once there are more than a few;
  a flood's listing prints only the first of them.
  A listing with more untrusted open issues than one intake takes, those already named included, is a flood:
  it starts no agent, trusted issues included, and the orch hears of the flood once.
  A note whose `recur` names a period, `daily`, `weekly` or `monthly`, is a recurring note.
  At every level the prime's dobby has the board file one released task from it for each UTC period,
  a week being an ISO week, and the task's slug is the note's with the period's key appended, such as `upkeep-2026w51`.
  A parked or done note files none, a period the dobby was down for gets none, and the triage leaves a recurring note out.
  Only the operator or an orch sets `recur`, reopens a done recurring note or changes what one files.
  Any session clears `recur`.
  The README renders tasks in sections by Running, Ready (waiting on nothing open) and dependency layer.
  The entries of one dependency layer can run in parallel.
  It then renders one section per note type label, Operator steps and then Sketches first,
  and leaves out every section with no entry.
  No done entry stands in the README or a project's file; `lym board list`, `get` and `find` still show it until a prune.
  Each section is one numbered table that links each slug to its design doc.
  A discussed entry's row also carries a `Sketch` link to the decision record `decision-<slug>.md`.
  Every project, the root included as `P0` with its file `project-root.md`, renders through one project section.
  A section nests the projects under it, each with its own slug, age, owner and entries.
  The README therefore shows every open project's entries split the same way, with the root's section last.
  A beam project's heading ends in `BEAM`, then `root-driven` or `self-driven`;
  `lym board list --text` shows the same word in a column of its own, and `lym board get` prints it as `driven`.
  The README's Settings section shows, as read on the machine it names, the settings an operator acts on:
  the root's and each open beam's autonomy, pull-request setting, window mode and max runs,
  beside each the hub's max runs across the prime and every beam on that machine,
  and under them a hub settings table.
  The root's Autonomy cell links `AUTONOMY.md`, the page that shows the root's resolved autonomy table.
  It has a row each for the gate slots, the farm, the intake and the default recipe and profiles,
  and a re-login row naming, per account of the hub on the rendering machine, the time left until it needs a new login.
  The farm row reads `off` while `gate.farm.enabled` is false, else the root's `beam.gate_host`.
  Either value shows the place that set it.
  The table holds no farm address and no account usage,
  since the README may be pushed to a public remote; account usage shows in a beam's window and `lym beam status`.
  The re-login row alone names the rendering machine's accounts.
  A hub names its accounts by letter, and each machine maps the letters to its own account numbers.
  `beam.account` is a letter or `auto`, and `beam.task_account` sets it for a project's tasks.
  Under `auto`, each fresh session picks its account at launch by a forecast of the accounts' usage windows.
  Accounts that admit the session come first.
  The five-hour window's forecast refuses a session close to its limit, and a seven-day window refuses one only at its limit.
  An account the hub's orchs run on keeps the seven-day room the orch sessions on it are forecast to need until the reset:
  a task session takes it past that only when no other account admits the session.
  The kept room shrinks as the reset nears, and `claude.pacing.orch_reserve` is the least percentage the account is kept past.
  The forecast counts the burn over the next hour by default, so a fresh five-hour window is spent from its start.
  Of the admitting accounts, the pick weighs the five-hour room against the weekly headroom per hour to the weekly reset.
  Each scores about 1 at its even reference, so the account with more of its week left takes more sessions.
  A five-hour window an account's plan lacks never binds, and counts as full room.
  The forecast is tuned by `claude.pacing.five_hour_target`, `claude.pacing.orch_reserve`, `claude.pacing.rate_span`,
  `claude.pacing.minimum_active_time`, `claude.pacing.fallback_cap`, `claude.pacing.fallback_from`, `claude.pacing.horizon`
  and `claude.pacing.weights`.
  A worktree's creation only checks that its account setting resolves, and picks nothing.
  Dobby starts a task's run only while its account admits a session, and reserves the room for the run's first launch.
  A task held for room shows the account and its forecast in its dobby line.
  A resume stays on the account its run directory records.
  Under `auto`, a session that meets a usage limit switches to the first other unblocked, logged-in account of the forecast order,
  and waits for the reset when there is none.
  A released task's Queue cell holds its start number and nothing else,
  and is empty while a dependency, an adopt hold or an open front task holds it.
  A project file shows its project and the projects under it.
  An entry may carry a priority, `high` or `low`, absent meaning normal.
  The priority orders the entry first or last within its section.
  A task may name a run profile in its `profile` field,
  and `lym board profiles` prints the hub's profiles with their settings and each recipe's default profile.
  `lym board entry-types` prints the rule set for what each entry type becomes, with which recipe and profile,
  and for when one task waits on another over the paths both change.
  The board refuses a `bug` or `enhancement` task on recipe `motif` with no `motif_reason`.
  Agents use the board through the `ly:board` skill.
  A session keeping it for the operator follows the `board-policy` skill:
  every role that works on the board's entries, the orch among them, and the board agent the prime's `board` status-bar button opens for a short talk about one or a few entries.
  Heddle renders that skill into every worktree from lym's own policy and the rules the hub adds with `lym heddle set`.
  lym's policy is an index: each kind of step's rules stand in a spec that `lym board policy <topic>` prints,
  so a stencil and the orch read the text the skill points at, and `lym board intake rules` prints intake's.
  ✅ Implemented.
- **view** — every hub of the machine on one page in the browser (`internal/viewcli` + `internal/hubview`).
  `lym view open`, run from a hub's worktree, starts the machine's server when none runs and opens that hub's page;
  `lym view serve` is that server.
  Its page has four layouts: Now, Runs, Board and Cost.
  `lym board open` opens the Board layout of that page.
  See [the hub view](hub-view.md).
  ✅ Implemented.
- **config** — bare `lym config` lists modules and verbs.
  `lym config menu` picks a module to edit interactively, and `lym config <module>` edits that module's config.
  `lym config preset <language>`, run from the prime, writes the language row's preset into the hub's default layer.
  The preset is the hub config a new hub of the language starts from, such as its scoper, build step, tier and lens set.
  `lym config reconcile` reconciles all module config files against their live templates.
  It is a dry run by default, and `--apply` writes atomically.
  Seed-only modules, such as `models`, are the exception:
  their file is materialized once when absent and never rewritten, since the operator owns it.
  `lym config reconcile --layer default` seeds absent board files sparse.
  It prunes but never fills a present board file that is not seed-only.
  For a seed-only board file such as `profiles.yaml`, it carries a template change in and keeps the operator's values.
  The change is made against the template base `<module>.template-base` beside the file.
  With `--apply`, run from the prime, it commits the changes in the Bolt checkout.
  `lym config <module> --set key=value` (repeatable) writes one or more config values directly with no editor invocation.
  It gives scripts and agents a non-interactive path.
  A key under a module's declared open map adds or rewrites one entry.
  For example, `lym config board --set labels.quarry="glyphs and the quarry index"`.
  A key that takes one value or a per-round list is written as a list when its value starts with `[`.
  `loom.review.reviewer_model` and `arras.plan.reviewer_model` are such keys.
  For example, `lym config arras --set 'plan.reviewer_model=["opus[medium]", "sonnet[high]"]'`.
  A bracketed value that is not a list of scalars is refused.
  `lym config <module> --unset key` (repeatable) removes a key, or one entry of a map, from the layer's file the same way.
  For example, `lym config gate --unset gates.harden-live-copies` removes a retired gate key.
  Every `--set` and `--unset` write is loaded through the module's own loader.
  A value the loader refuses, such as a list given to the single-model `arras.plan.model`, is refused with the key named.
  The file is left as it was.
  A module resolves key by key through its layers.
  The embedded template comes first, then the repo default at `<BoltDir>/_lym/config/<module>.yaml`.
  The worktree's sparse file follows, and the untracked local override at `<anchor>/.lym/config/<module>.local.yaml` is last.
  The prime has no worktree file: the repo default is its tracked config, P0's, so `lym config <module>` in the prime writes that file.
  See [internal/configengine](../internal/configengine/doc.go).
  A module's machine keys also take a machine override.
  Examples are `gate.slots`, `gate.tier_parallel`, `gate.farm.listen`, `codex.sandbox_mode` and `fabric.branch_prefix`.
  The override lives at `<BoltDir>/.lym/config/<module>.machine.yaml` and is never tracked.
  It is written from the prime beside the local override.
  `lym config --layer default|worktree|machine|local` picks the layer a verb addresses,
  and `lym config <module> --resolved` prints the merged result with each unit annotated by its layer.
  A board task's `run_settings` reach the pair's local layer at batten's Seed-Child.
  `configreg`'s `LocalKeys` and `LocalDenied` bound them.
  A task's `profile` names a run profile in the hub-wide, seed-only `profiles.yaml`.
  Seed-Child writes the profile's block for the task's recipe under the task's `run_settings`.
  A task naming no profile takes its recipe's default profile, or `light` when its Discussion was approved and `light` holds a block for the recipe.
  The starting profiles are the ladder `speed`, `light`, `solid` and `wide`, plus the darn-only `docs` for documentation changes, `research` for studies, whose writer commits a report under `docs/research`, and `driver` for trials, walks and test drives against a real hub, whose Sonnet writer commits a report of what it ran and recorded there.
  No starting profile or default covers `pawl`, a beam's run, whose rows hold no review perch a block could tune.
  `lym config profiles --set <name>='<json object>'` adds or replaces one whole profile,
  and a dotted key such as `docs.darn.loom.code.max_bounces=0` sets one value inside it.
  See [internal/runprofile](../internal/runprofile/doc.go). ✅ Implemented.
- **fabric** — the sole git-coordination module over the code and its records (`internal/fabriccli` + `internal/fabricengine`).
  It unifies two `internal/gitrepo.Repo` instances in one command tree.
  It covers clone (the hub creator), dual-worktree add/remove, reconcile, status, prune and cleanup.
  Coordinated checkout switches code and records together and re-points junctions.
  Records content-sync is commit, push, pull, sync and diff;
  in the prime, push, commit and sync push the records side only.
  `push` reports an unpushed code branch as `code_push_skipped`.
  The merge and conflict lifecycle is `merge-in`, `merge`, `merge-stage`, `merge --continue` and `merge --abort`.
  It mirrors git's own exit codes and surfaces conflicts as unified, worktree-relative paths.
  `merge-stage` marks resolved paths so `--continue`'s index gate can pass.
  It is the only route for a conflict under a wired junction name, which git refuses to stage through.
  CLI surface is `lym fabric clone|add|list|remove|checkout|pairs|reconcile|prune|cleanup|unwire|shortname|status|commit|push|pull|sync|diff|merge-in|merge|merge-stage`.
  `clone` takes the records URL first with the code URL optional.
  When omitted, the code URL is derived from the code binding recorded on the records main branch.
  `clone` also takes `--shortname` to record the repo's shortname as `.lym-shortname` on the records main branch,
  and `shortname [<shortname>]` prints the recorded shortname or records one on a hub that has none.
  `status` is the unified both-sides uncommitted-change view (`Fabric.Status`);
  `diff` reports the side-labelled changes since a given code SHA (`Fabric.Diff`).
  `pull` is unified across code and records:
  it fast-forwards the records first, then fetches and inspects the code.
  It detects a rebased or force-pushed code remote via ancestry and re-anchors the records' correspondence to it when that is safe.
  `remove` also deletes the pair's local task branch once both worktrees are gone.
  It deletes the branch only when its work is pushed or landed on the recorded parent;
  otherwise it keeps the branch and gives a reason in the result.
  The envelope reports the outcome as `code_branch_deleted` and `code_branch_kept_reason`.
  `--force` never overrides that check.
  A pair a checkout left on another branch also loses the slug's own code and records branches,
  which the envelope reports as `own_branch`, `own_branch_kept_reason` and `own_sibling_branch_kept_reason`.
  ✅ Implemented.
- **ide** — one-shot VS Code launcher with interactive menu.
  `lym ide spawn <prime>` opens the hub workspace `<hub>/<RepoName>.code-workspace` (the prime, `Bolt` and every pair, those under beams included).
  A pair whose board entry belongs to a project is named `<P#>: <slug>` there, from the board at regeneration.
  Its `settings` carry the prime's `.vscode/settings.json`.
  `lym ide spawn <beam>` opens the beam's workspace `<hub>/<RepoName>-<beam>.code-workspace` the same way.
  It holds the beam, its parent, `Bolt` and the beam's pairs.
  The files are lym-owned and regenerated on each prime or beam spawn, overwriting any edit made in them;
  a task slug opens its bare folder.
  `lym ide spawn` and `lym ide open` also open files beside the folder or workspace.
  The hub-wide `ide.open_files` lists them for the worktree's place: the prime, a beam or a task.
  Paths are relative to the worktree's anchored directory, and `{beam}` stands for the beam's slug.
  An entry naming no file is skipped.
  The template opens nothing for any place.
  `ide.render_markdown` is on by default.
  With it on, a seed points the `*.md` entry of `workbench.editorAssociations` at the markdown preview,
  so a markdown file opens rendered.
  The entry lives in the worktree's `settings.json`, and a setting the operator holds in its array form is left as it is.
  The generated `tasks.json` holds an on-demand `reed attach` task and a `board open` task.
  The `lym` path in them is stamped absolute at generation time.
  The tasks are reached through "Tasks: Run Task" or the seeded key bindings:
  `ctrl+alt+a` runs `reed attach` and `alt+shift+9` runs `board open`;
  no task runs on folder open, so opening a worktree in VS Code starts no session and no `claude`.
  lym launches `code` with no flag and records no workspace trust,
  so a task window opens in VS Code's restricted mode, which runs no workspace task and applies no restricted workspace setting.
  An agent can rewrite a task worktree's `.vscode/` files, so the operator declines VS Code's trust prompt there.
  Trusting the hub's or a beam's workspace marks every folder it lists trusted, its task worktrees included.
  `lym ide spawn` and batten's Seed-IDE row write this config through one shared path.
  `lym ide spawn` regenerates `tasks.json` on every spawn, overwriting an untracked one.
  In an existing `settings.json` it sets only the window title and colour keys lym owns.
  The title bar takes the project's colour:
  green for the prime and a task under it, and a beam's recorded `beam_color` for the beam and a task under it.
  The activity bar takes the worktree's own colour, which a task picks avoiding its siblings';
  `window.title` is the console title, read from the board when the config is written:
  `<T#> [<hub shortname>:<P#>] <slug>` for a task, and the orch's `ORCH [<hub shortname>:<P#>] <slug>` for a beam.
  The prime's is the orch's `ORCH [<hub shortname>:P0] root`, naming the root project rather than the worktree.
  The shortname is lower case, and `<P#>` is the handle of the beam above the task, else of its project, else the root project's `P0`;
  a part that does not exist is left out.
  A terminal window `lym reed window` opens takes the same title.
  A beam's own `<RepoName>-<beam>.code-workspace` carries the beam's settings, as the hub's carries the prime's.
  Each has the workspace look:
  `window.title` names the hub shortname, then the repository or beam followed by `workspace`,
  and the activity bar takes the workspace's blue-grey, which no worktree takes.
  Each also carries one `beam start` task:
  `lym beam start root` for the hub's file and `lym beam start <beam>` for a beam's, which `alt+shift+0` runs.
  `lym ide seed` writes the same config and, for the prime, the hub workspace file, and launches nothing;
  with no slug it seeds the worktree it runs in, the prime included.
  It keeps `.vscode/` out of git through the repository's shared `info/exclude` at the anchor subpath, not `.gitignore`.
  It leaves a tracked `tasks.json` alone with a warning.
  `lym ide spawn` and `lym ide seed` also seed a `// lym:begin` … `// lym:end` block in the user's `keybindings.json`.
  The block forwards the Alt keys of reed's tmux bindings through VS Code's integrated terminal.
  It also binds `ctrl+alt+a` to run the `reed attach` task, `alt+shift+9` to run `board open` and `alt+shift+0` to run `beam start`.
  Both verbs report the outcome in their JSON result.
  A user-level binding applies in every VS Code window, so the keys reach reed in any hub.
  It writes only between its own markers,
  and a file it cannot merge safely is skipped with a reason and never fails the verb.
  Batten does not open it: VS Code opens only when the operator runs `lym ide`. ✅ Implemented.
- **selfreport** — files bugs and enhancements against `Knatte18/loomyard` via go-github through `internal/githubclient`.
  `lym selfreport create <title>` files one, run by the operator or by an agent;
  its one automatic caller is a dobby's friction reflection agent over the notes runs handed on,
  and no Go code files an issue itself.
  It files LoomYard bugs only, from whatever hub lym runs in;
  an issue about another repository is filed to that repository's own issues.
  Inside a tent it refuses before it reads anything, and the report goes as a board note.
  Credentials resolve from `GH_TOKEN`/`GITHUB_TOKEN` first.
  The `gh` CLI (`gh auth token`) is a bounded, non-blocking fallback token source, not a hard prerequisite.
  Target repo is hardcoded;
  supports `--body` text, `--body-file` (either takes `-` for stdin), `--attach` and `--label`;
  `--attach` appends a file's contents under its base name, so evidence from a run directory outlives its worktree;
  `--body` text that is one line naming an existing file is refused with `--body-file` as the way forward;
  defaults to `bug`.
  Callable from any sandbox agent context with no config. ✅ Implemented.
- **reed** — **the window to the world**:
  tmux overlay + **strand** bookkeeping + render.
  Its packages are `internal/reedcli`, `internal/reedengine` and `internal/reedengine/render`.
  It hosts every managed process as a strand in a window of its own or its group's.
  It persists to `.lym/reed.json` (`lym reed up|add|remove|status|list|attach|switch|resume|watchdog|down`);
  `lym reed add` places a strand `--anchor own-window` by default. Every strand carries a hierarchical full name (see the `internal/agentname` package documentation).
  The name is mirrored into its pane title and Claude session name, and exported to its process as `LYM_STRAND_NAME` and `LYM_PARENT`;
  the watchdog repairs drift.
  `list` is the hub-wide name directory. `reed attach` and `reed watchdog` are this module's registered interactive-handoff exceptions ([PATTERN-cli-cobra](../pattern/PATTERN-cli-cobra.md)):
  `attach` hands the operator's stdio to a `tmux attach-session` child in place, pre-flighting through checking tmux's floor version,
  booting the session if cold and checking server/session liveness,
  and `watchdog` is the detached per-hub name-repair and reap daemon that blocks for its process lifetime.
  The watchdog also computes the status bar's sync and farm fields, the hub's tenting state and each session's Slack and autonomy state in its own process,
  and sets each in tmux user options when it changes or a fresh session may lack it;
  the bar draws only those options, so a redraw starts no process.
  In both cases every fallible step runs pre-flight, on the envelope, and only the terminal-handover/daemon tail itself is exempt from emitting JSON.
  `add` and `attach` boot this worktree's session when none is up, instead of refusing.
  The boot has `up`'s own semantics: a bare substrate, with no persisted strand relaunched.
  Every other reed verb still refuses on a cold worktree.
  A tented verb reaches reed only through creel's daemon and its strand broker, never through reed's socket or a tmux socket,
  and a tent that can reach the user's tmux sockets or reed's socket is refused at its start.
  Inside a tent `lym reed list`, `status` and `remove` answer from the broker's listing and end a strand through it,
  while `attach`, `window`, `follow` and the server verbs refuse, naming the host shell.
  ✅ Implemented.
  See the `internal/reedengine` package documentation.
- **shuttle** — run **one** LLM agent as an interactive tmux strand over the file contract (`internal/shuttleengine` + `internal/shuttleengine/claudeengine` + `internal/shuttleengine/codexengine` + `internal/shuttleengine/bashlookup` + `internal/shuttleengines` + `internal/shuttlecli` + `internal/shuttleparity`; `lym shuttle run|open|agent|join|manifest|state|await|await-forks`).
  Every verb that reaches reed takes its access through the `internal/shuttleengines` seam, which is in-process reed outside a tent and the strand broker's client inside one.
  A caller whose reed work no broker request covers, and that does not check the tent mark itself,
  builds the in-process engine through `shuttleengines.InProcessReed`, which refuses inside a tent, naming the host shell.
  Inside a tent a run's start and attach join a host runner's run by its output files, and the run's verdict is the result the host runner records;
  a call past its keep-warm cap exits naming the run, and `lym shuttle join <id>` joins that run by its id, running or finished.
  A gated start refuses inside a tent, naming the host shell.
  `lym shuttle agent --name <name>` starts the agent session a status-bar agent button opens: an unawaited interactive run session whose opening prompt names its hub, its worktree and the board entry it serves or the prime, with the agents.yaml skills of the agent role and the hub's language skills;
  its window closes when the session exits, it is refused under a pause, and it carries no operator instructions over from an earlier session;
  it and `lym shuttle open --role` join a typed name's words with dashes and lower them, and refuse a name still outside the role grammar, naming the rule.
  `lym shuttle manifest <seat>` prints the launch manifest each engine writes for one seat of the seat catalog and exits non-zero when the Codex manifest lacks a compared item of Claude's;
  it starts no session, runs no plugin hook or sandbox probe, and keeps no manifest copy.
  `lym shuttle open` starts a named session with no turn in its own window, which closes when the session exits,
  and each repeatable `--skill` is loaded in its one first turn;
  in a hub an opened Claude session carries creel's hook delivery and the creel trust sentence as a run session does,
  so mail reaches it through its hooks,
  and an opened Codex session runs under the lym Codex home with no shell guard and no creel hooks;
  `--model` takes a model spec naming the engine, model and effort;
  `--list-models` prints the model registry's aliases with their engine, model and default effort,
  and the output names the engine, model and effort the session got.
  Every session shuttle launches, run or opened, starts in its engine's bypass mode unless the caller passes `prompt`, which an interactive session accepts.
  While tenting is on, every such session but the orch's starts inside `lym tenter run` on Linux.
  The orch starts outside tenter whatever the switch says, since no session starts under tenter in the prime,
  and its run record keeps it outside through every resume, restart and revival.
  Tenting has four states: `on`, `shuttle.tenting` on (it is off by default) and a kernel that enforces tenter;
  `shim`, the switch at `shim` on such a kernel, where sessions start outside tenter with the git shim first on PATH;
  `off`, the switch off;
  and `n/a`, a kernel without the Landlock ABI tenter needs, older than Linux 7.1, or a host tenter does not run on.
  lym asks the kernel once per process, and in state `n/a` every session and code run starts untented whatever the switch says,
  with no check start, guard, refusal or warning.
  Reed's status bar shows the state after the autonomy buttons:
  an `on`, a `shim` and an `off` button, the current one lit, or a plain `n/a`;
  a click on a button runs the hidden `lym shuttle tenting-set`, which writes `shuttle.tenting` in the hub's default layer, and does nothing in state `n/a`.
  The hub view's tenting switch writes the same layer and shows `n/a` the same way.
  tenter is part of the lym binary: `main` runs tenter's own command for a first argument `tenter`, before lym's root is built,
  so none of lym's hooks, flags or exit steps run in the processes that start the session.
  The worktree its pane runs in is tenter's start root.
  In a hub every session reads the one policy in `_tenter/` in the Bolt checkout,
  which the operator edits, commits and approves with `lym tenter approve` from outside tenter, and no lym program writes;
  lym ships the policy for a task session as `internal/tenting/agentpolicy/grants.yaml`,
  which a test holds to tenter's lym-agent test data at the tenter version `go.mod` requires;
  this machine's paths fill the placeholders that policy declares:
  the worktree, its records worktree and the Bolt checkout, their git directories,
  the hub directory that holds those checkouts, granted `[read]` alone,
  the lym binary's directory,
  `git_shim_dir`, the lym binary's shim directory, granted `[read, exec]`,
  and lym's temp root with creel's socket root under it.
  The policy's private `/tmp` and private home give the session a temporary directory and a home of its own,
  each empty at the start and holding only what the grants name beneath it.
  Through the hub directory's grant a session reads the prime's and every other worktree's files.
  lym creates each of those temp directories, and the Bolt directories a policy names read-only, before the start.
  Before a start it also makes the shim directory, holding one script `git` that runs that lym binary's `gitshim` verb,
  and a tent writes nothing there.
  That directory goes first on a tented session's PATH, so the `git` the session finds is the shim,
  and it is off the PATH of every code run lym starts.
  The rest of a launch's or code run's PATH is lym's own, with every link resolved and missing entries dropped;
  a revival keeps the pane shell's.
  A start at `shim` makes the directory too and puts it first on that session's PATH.
  A tented start also sets `SHLVL`, so no non-interactive bash inside on a socket reads `~/.bashrc`, which the shipped policy does not grant.
  lym fills `${agent_cache}` with one directory per hub under `~/.cache/lym-agent/`, apart from the host's caches,
  and creates it before each start.
  A tented start also sets the tent block of the hub's language row, placing that language's build and package caches beneath that directory;
  a setting that names a host path is set only where the path exists.
  A nested start's tools write their temporary files beneath the `TMPDIR` tenter names and their caches beneath the agent cache.
  A policy without that placeholder, or a cache directory that is a link, is refused until the operator acts.
  The shipped policy sets `required: true`, an `except` list on `/etc` and a size on each private place.
  The shipped policy keeps the editor and direnv files at the worktree's root that run on open, as `internal/autorunfiles` lists them, read-only,
  and one missing at the start cannot appear; a test holds the policy to that list.
  It grants lym's per-user state entry by entry, leaving out the credential directory,
  and a test holds that no grant written under `~/` reaches that directory.
  The launch is refused when the session could write lym's per-user state directory, which holds lym's git hooks and launch scripts.
  A check start of tenter comes before each launch:
  a start tenter refuses, such as one on a policy a pull changed and no one approved yet, fails the launch with `lym tenter approve` as its way forward,
  except in the prime, where no session starts tented and the way forward is a host shell or the switch off,
  and one tenter lets go on without some layers warns, tells the run's parent where the launching program sends it notices,
  and names the layers on the strand's status bar button.
  A start refused for a missing layer, under a policy that sets `required: true` or one whose approval had the layer,
  names the layer and `shuttle.tenting` off as the way forward, and both refusals halt the run for the operator.
  A launch or revival in a hub is also refused while the hub's host git policy, which the host runs a tented session's commits under,
  is missing or not approved, and the refusal names its directory and how the operator installs and approves it.
  An approved policy whose approval had a layer the machine lacks now is refused under a text of its own, naming the layer and its repair.
  So is a launch or revival at `shim`, whose forwarded writes run under that policy.
  A worktree root that holds no git checkout has no host git, so a start from it is not refused for that policy.
  The prime's dobby also tells the orch when the policy's content changes.
  With the switch on and no lym binary to run tenter, the session starts without tenter and the launch logs a warning;
  with it off, every session starts as before.
  Only the hub's default layer sets it: a worktree's tracked or local file that sets it is refused when loaded or written.
  A change of the switch reaches running sessions:
  a waiting run resumes a session that runs inside tenter where a launch now would not, or the other way, once it is idle.
  A restart into tenter that tenter refuses leaves the session running as it is.
  The same switch starts the operator's own session from `lym claude run` under `lym tenter run`, on the account's confined config directory.
  `lym claude run` then refuses to start from inside a tent.
  `lym claude login` always starts outside tenter, since the login it stores belongs in the account's own directory.
  It also runs, under the same `_tenter/` policy, the code lym's own programs start in a worktree, since an LLM wrote it:
  gate tier commands and build steps, a plan card's Verify line that is not one gate call, Drift's capture and compare,
  the hardener's dev deploy and the language rename checks, each after a check start of tenter.
  A step an agent starts from inside its tent runs in a nested start, with a temp directory tenter makes for it under the session's private `/tmp`
  and an empty directory in place of the account's config directory.
  The worktree's code so reads and writes nothing of that config directory and gets none of the account's variables.
  It still reaches the provider through the outer start's proxy, whose trusted route spends the account.
  With the switch on and no lym binary to run tenter, or a start tenter refuses,
  such a step fails with its way forward and never runs outside tenter;
  a farm run is never wrapped, since the farm isolates it.
  A tent reaches the network through tenter's proxy alone, and [tenter-network.md](tenter-network.md) holds the starting `network` section of the policy.
  Its trusted routes hold the credentials, and none allows a GitHub write.
  lym's tokens live in `lym-credentials` under its per-user state directory, which no tent may read, and a start whose tent can read it is refused.
  A tented process sends its GitHub API calls to the policy's route and holds no token.
  A tented strand's mail to an untented strand is refused by creel, bar mail to an orch of its own hub, and its Slack posts spend creel's daily byte budget.
  `lym shuttle run --advisor <model>` gives that one run Claude Code's advisor tool with the named model, an alias such as `opus` or a full model id;
  no lym config key sets an advisor, and the codex engine refuses one.
  A launch spec's context cap bounds the session's context in tokens:
  the claude engine writes it as Claude Code's `autoCompactWindow` setting and refuses a cap below 100k, the smallest window Claude Code enforces,
  and the codex engine passes a compaction limit below the cap as `model_auto_compact_token_limit` on the launch line.
  `lym shuttle await <path>... [--cap]` is the read-only capped wait on one or more files, the keep-cache-warm wait any agent can run, needing no hub or git repository;
  its cap defaults to the caller role's keep-warm cap from `claude.yaml`.
  `lym shuttle await-forks [--cap]` is the same capped wait over the forks the calling agent session spawned, read from its transcript through the engine:
  a reviewer, fixer or writer that waits inside it takes every fork's result in one turn instead of waking once per fork.
  `lym shuttle state` is read-only:
  it lists the session state of each running run (busy, idle-done, idle-stalled, idle-fresh, asking, dead or unknown, with its cause, since and history), read from the run's files, in shadow mode where no stop or notice depends on it.
  `Stop`-hook completion is read off an events file and classified into the outcomes `done`/`died`/`timeout` and `api-error`.
  A spec with `APIErrorRetries` re-sends a turn the provider's API ended on an error that many times, then ends the run `api-error`;
  a spec without it re-sends such a turn once after the stall has stood for a fixed bound,
  then ends the run `api-error` when the re-send does not clear it;
  it hands a usage-limit stall to the account switch instead, as it does a held turn end's limit,
  so the session is relaunched under another account or waits for the limit's reset and gets the turn once more;
  a turn end the engine reads as a model the provider does not know, Claude's `model_not_found`, ends the run `api-error` at once;
  a start whose skill-load hold read its cap of API errors ends `api-error` too, after the hold's back-offs.
  Any other turn end without every output file never ends a run:
  `Wait` holds it and keeps polling the same agent until the outputs exist, the pane dies or the deadline passes, whatever the agent's reason (a question, a status report, a live `AskUserQuestion` call).
  A turn end that would end a run, or start its gate's evaluation, is held too while creel's `awaits-reply` reports the run's strand awaiting the reply to a question it asked, so the reply starts a turn in a live session; every runner that notifies a parent asks it.
  An autonomous run notifies its parent once per held turn end as creel mail to the orch,
  and once per permission or input dialog its pane shows past 60 s,
  and once per edit loop, one file edited back to content an earlier edit of it undid `shuttle.edit_loop_edits` times within `shuttle.edit_loop_window_s`,
  where an edit back to content the file held earlier, such as a restored break, undoes the edits since and never counts,
  and an interactive run is answered in its pane;
  a line typed into a run's pane goes through `lym creel post`, `lym creel inject` or `lym creel interrupt`, never a shuttle verb.
  A run whose spec sets a deadline notice, which has a lead time, also notifies its parent when the run deadline is that lead away,
  and types one line into its session asking it to commit and write down its state;
  a deadline that then moves out by more than the lead is warned about again.
  Background work is read off the Stop payload's `background_tasks` first, with the transcript as the fallback when the payload carries no list;
  a turn end with outstanding work is waiting, not held, unless its only outstanding work is non-awaited shells, which a gated run holds at once with an output file missing, a gated run with every output file present counts done once they pass the shell wait bound after telling the agent to read them,
  and an ungated run holds once they pass the shell wait bound.
  `Attach` waits on a held run instead of respawning beside it.
  `died` is narrow:
  it means a strand reed still tracks has a pane that is not alive, the provider never came up inside the startup window, or the provider's process is proven gone behind a live pane shell (by the process registry, or a process-ending `SessionEnd` line past the wait's first liveness tick), with `done` instead when every output file exists.
  Reed's strand table losing the strand entirely — a `reed down`/`remove`, a deleted or rebuilt `reed.json`, a worktree renamed under an in-flight run — is reported as a mechanism failure carrying the run's identity, never as `died`, because reed's bookkeeping going away says nothing about the agent, whose process is often still working in its pane;
  the exception is a handle whose own `Stop` removed the strand, which ends `died` and is recorded as stopped unless the files show the run done.
  The one guardrail on the in-process `Agent` tool, installed in every run mode with no switch, denies a call that sets `isolation: "worktree"`,
  so a subagent works in its session's worktree and Claude Code makes no git worktree under the worktree's `.claude/worktrees/`;
  every other subagent or fork runs, shows in the session's own pane, and lym reads its transcript under the session's `subagents` directory.
  The dobby's orphan scan skips a worktree under a `.claude/worktrees/` directory, so one made by hand is never torn down as a lym pair.
  A `PreToolUse` guardrail denies `AskUserQuestion` when the run is autonomous (`Interactive: false`, the default);
  a `PreToolUse(Bash)` guardrail denies `python`, `python3` and `python3.<minor>` in command position in every run mode, a version check included (on by default, switchable off via `shuttle.deny_python`, which the hook reads on each matching call through the hidden `lym shuttle hook-python-allowed`, so a change reaches running sessions; the notice sentence follows the value at launch; switching it off does not lift the refusal a run session of a hub whose `gate.scoper` names a row, other than `python`, that lists source extensions gets from the `foreign-script` guardrail),
  and a second `PreToolUse(Bash)` guardrail, installed in every run mode with no switch, denies a raw module-wide `go test`, `go build` or `go vet`, a raw `go test` over the `tmux` or `llm` tier, and any command naming the gate-slot or strand-name environment variable, steering the session to `lym gate test`, and to a package-scoped compile check the hub's `gate.refuse_raw` does not refuse,
  and a third `PreToolUse(Bash)` guardrail, installed in every run mode with no switch, denies an `rm` on a computed path (a command substitution or a variable expansion among the rm command's own arguments) so no permission dialog stalls the run,
  and a fourth `PreToolUse(Bash)` guardrail, installed in every run mode with no switch, denies `sed -i`, `perl -i`, `ruby -i`, a redirect, heredoc or `tee` into a source file, and a python, perl, ruby, node or php script given inline or by heredoc whose text holds a file write call, steering the session to read a file with Read and change it with Edit or Write,
  and a fifth `PreToolUse(Bash)` guardrail, installed in every run mode with no switch, denies a headless `claude` launch with `-p` or `--print`, whose work shows in no pane, steering the session to a subagent through the `Agent` tool;
  the python deny's steer carries the same edit rule.
  The engine announces each deny it installs to the session's system prompt,
  and every Claude session it launches with a run directory also gets the creel trust sentence,
  through one `append-system-prompt.txt` file named by `--append-system-prompt-file` on launch and resume,
  so a session knows the tool is unavailable before it tries one and follows `[creel]` mail from its hooks.
  Every settings document the Claude engine writes, a run's and an opened session's alike, holds only what differs per session or role.
  What every session of a worktree shares comes from the worktree's heddle-rendered `.claude/settings.local.json`:
  Claude Code's `attribution` with empty commit and pull-request texts, so no session lym launches credits itself and a landing's credit block stays the one credit,
  prompt suggestions off, which the idle read needs, and claude.ai connectors, Claude Code's bundled skills and its `Workflow` tool off.
  While the `claude.session_scope` block is on, the documents scope what each session loads, over the user's and the repository's settings:
  an installed plugin is on only when the session preloads one of its skills, so the orch and the board session get the `ly` plugin in every hub and a writer does not, the `claude.session_scope.skills_off` list is off, the `board-policy` project skill is off in a session that does not preload it, a plugin that is on lists all of its skills, since no setting hides one skill of it,
  and every session but the orch's gets no auto-memory and no git status block, and is denied each agent type of `claude.session_scope.agents_off`, so its Agent tool lists none of them.
  Every agent keeps the same tool set: the Agent tool stays in every session, though its listing drops the denied agent types.
  The skills a session loads come from the hub's `agents.skills`, by the config role its spec names, followed by `language.skills` for a code role;
  a launch whose model-spec names no effort takes `--effort` from the `agents.efforts` table by role and model.
  The appended prompt tells the session the explicit `effort` each Agent tool call takes and the skills a subagent's brief names;
  it also has each fresh subagent's brief forbid `cd`, and the settings set `CLAUDE_CODE_SUBAGENT_EFFORT`, so a subagent whose call names no effort still runs at the role's.
  The worktree's `.claude/settings.local.json` carries the efforts table's default as `effortLevel` and as that variable,
  so a session started by hand in the worktree runs at it.
  The engine sets the main conversation's prompt-cache TTL per role on launch, resume and open from `claude.prompt_cache_ttl` and `claude.prompt_cache_ttl_roles` (template: 5 minutes for `driver`, 1 hour for `webster` and `orch`, 5 minutes for every other role).
  `claude.keep_warm_cap` (template 250s) and `claude.keep_warm_cap_roles` set the per-role keep-warm cap beside them.
  The subagent, fork and helper requests take the same prompt-cache TTL as the role's main conversation, so a fork reads its parent's cache.
  Since Claude Code backgrounds a subagent's foreground Bash call after 180 seconds unless its cache is one hour,
  a role under one hour is told in its appended prompt to keep gate calls out of its subagents and forks;
  an opened session in a hub with no board carries no appended prompt and is not told.
  While the `claude.batching_nudge` block is on, a `PostToolUse` hook after each `Read`, `Grep`, `Glob`, `Bash`, `Edit` or `Write` call runs the hidden `lym shuttle hook-batching`, which adds one line naming the breach and quoting the rule to a session above the block's context threshold whose recent messages make a chain of single lookups (a Bash call with a read-only lookup command such as `grep`, `find` or a git read counting as one), a sliced read of a short or already-read file, or a chain of edit-only messages;
  a subagent's or fork's call is judged against that agent's own transcript, context and nudge count;
  it never denies a call, and the block's switches and thresholds are config.
  While `shuttle.edit_loop_edits` is above 0, an autonomous run's file edits, `Edit` and `Write` on claude and `apply_patch` on codex, run the hidden `lym shuttle hook-edit`, which records each edited file and a hash of its content for the edit-loop notice.
  Every Claude run, and every opened session in a hub, carries a background `PreToolUse` hook on `WebSearch` and `WebFetch` that runs the hidden `lym shuttle hook-web`, which logs the query or URL with the strand, its task and the session id in the hub's web log beside the event record; it never holds up or denies the call, and Codex sessions carry no such hook.
  The provider is swappable behind an **engine** seam;
  the engine is picked from the registry by the `shuttle.engine` key, or per run by a model-spec naming it.
  The registered engines are `claude` and `codex`.
  `codex` drives the Codex CLI's TUI under one shared lym Codex home (`codex.home`, linked to the operator's own login and sessions, its folder trust rendered by lym), with `-a never -s` and the mode `codex.sandbox_mode` settles (`auto`, the template's, probes Codex's sandbox at each launch and runs `workspace-write` when it starts, `danger-full-access` with a warning when it refuses to start, as on a machine whose bubblewrap cannot create a user namespace, and refuses the launch when the probe itself cannot run; an explicit `workspace-write` refuses the launch there, naming the cause; a machine key the hub's machine override may pin) and, under `workspace-write`, as writable roots, the records checkout it is told through its config dirs (none outside a hub), the checkout's git dir and the common git dir it links to, so a session in a linked worktree can commit, the folders of `codex.writable_roots` that exist (template: the host's Go build cache), and, for a launch confined in a tent, the hub's agent cache lym adds once it exists;
  it loads skills as SKILL.md files the model reads by absolute path under `codex.skill_roots`, and installs the shell guard rows of the `shellguard` table as `PreToolUse` hooks matching `Bash` with Codex's own steer and notice texts (`apply_patch` in place of Read, Edit and Write), the python row in every launch, asking the hidden `lym shuttle hook-python-allowed` on a match, with its notice following `shuttle.deny_python` at launch, the publish row following its switch, the refuse-raw row a non-empty `gate.refuse_raw` list and the `lym-dir-outside-anchor` row an anchor that is a subdirectory of the worktree root, while the `foreign-script` row is installed and announced in every launch that is not interactive when the hub's gate config names a language row that lists source extensions;
  an autonomous Codex launch also denies `request_user_input` and `request_user_input_async` through a `*`-matcher `PreToolUse` entry,
  and while the `codex.batching_nudge` block is on, a `*`-matcher `PostToolUse` hook runs `lym shuttle hook-batching codex`,
  which judges the thread's exec cells by Claude's rules, keys its counts by the payload's `transcript_path` and hands the line over as additional context, never a block;
  while `shuttle.edit_loop_edits` is above 0 an autonomous Codex launch also carries an `apply_patch`-matcher `PostToolUse` hook running `lym shuttle hook-edit codex`, which records each file a patch touches;
  a Codex run in a hub carries creel's hook delivery, the mail handed over as a hook block after a tool call and at a turn end, an idle session woken by its async waiter hook through `codex queue`, and the creel trust sentence in its developer instructions, while an opened Codex session stays a pane-mail strand;
  the launch line carries the standing items as `developer_instructions`: the deny notice with the creel trust sentence, the subagent passage, the heddle passages, the user's Claude instruction files, the instruction-file pointers, the skill listing and the plugin contexts, in that order, and a launch whose setting reaches the 128 KiB argument cap is refused naming the largest item;
  the subagent passage always has each fresh subagent's brief forbid `cd`;
  it and `agents.default_subagent_reasoning_effort` carry the effort `agents.efforts` gives the role when `codex.efforts` lists it, and `agents.max_concurrent_threads_per_session` carries `codex.max_subagent_threads`;
  the user's Claude setup comes through the claude engine's user-setup source: the global `CLAUDE.md` and each `CLAUDE.md` above the repository root with its `@` imports expanded, the skills the session scope turns on, and the context of each plugin `SessionStart` command hook of a plugin it turns on, each hook bounded by its own timeout, or by `codex.plugin_hook_timeout` when it sets none;
  `project_doc_max_bytes` is raised to the size of the files Codex reads from the checkout root down to its anchor, never below Codex's own default, and `CLAUDE.md` is a fallback instruction file;
  heddle's `codex-file` render writes `AGENTS.override.md` opening with `AGENTS.md` and never carrying `CLAUDE.md`, and the pointers name each `CLAUDE.md` Codex does not read itself, bar the one beside that render;
  it has no fork audit, and the model registry's `sol`, `astra` and `luna` aliases name it.
  `lym shuttle run --model` takes the model spec `lym shuttle open` takes,
  so an alias picks its engine from the model registry and the bracket the effort;
  the model and effort are engine-validated, not policed by `Spec.validate`.
  `lym shuttle run --skill`, repeatable as on `lym shuttle open`, sets `Spec.Skills`,
  so a run started by hand preloads skills, and under the session scope turns their plugins on.
  `Spec.Version` is a programmatic engine-validated version pin (claudeengine composes the pinned model id; no CLI flag — consumers drive it via the model-spec notation's `v=` param).
  A prompt deferred behind the skill-load turn is typed again at a held turn end, or when `Attach` takes over the run, while no turn start carries it,
  so an agent that sat idle without its task gets it.
  Starting a run returns only once its provider is past its startup gates,
  and a provider that never comes up is torn down (run dir and last pane capture kept) and reported as an error from `Start`, or as `died`/`timeout` from `Run`.
  ✅ Implemented.
  See the `internal/shuttleengine` package documentation.
- **orch** — the hub orchestrator hosted as an interactive Claude session in a reed strand of the prime worktree or of a beam, cycled before its context fills (`internal/orchcli` + `internal/orchengine`; `lym orch stop|status|refresh|distill|withdraw|rules`, in the prime and in any beam).
  `lym beam start` first ensures the worktree's `runs` strand, which runs `lym batten overview` as the beam's window, named `beam: prime` or `beam: <slug>` opened with the beam's board handle as in `P1: beam: <slug>`,
  and `stop` leaves it;
  ensuring it adds the runs strand beside a `loom-status` strand a pawl run's `lym loom start` put in an overview window first,
  as the session's first overview window,
  and a failure to add, replace or record it is a warning on the bring-up report naming `lym beam start`, never a stop;
  the orchestrator has a window of its own,
  and the session's windows run the beam window, agents, shell.
  A detached watcher has the session write a note, then clears it and resumes it from that note (`refresh`) or compacts it in place (`distill`), never clearing or compacting without one.
  ✅ Implemented.
  See the `internal/orchengine` package documentation, and Autonomy below for the levels the orch works under.
- **webster** — the implementer module:
  one long-lived Master session that reads the plan and the repo's rules once, never the code, then forks one implementer per execution batch in-session (Claude Code's Agent tool), each fork reading its cards' code itself, instead of spawning a fresh reed/tmux strand per batch;
  bracket verbs (`begin-batch`/`record-batch`) drive each in-session fork (Master ends its turn while a backgrounded fork works and records the batch on the fork's completion notification, shuttle reading that turn end as waiting rather than done),
  and a model escalation (recovery after a stuck/report-less fork) spawns a cold strand.
  Consumes the flat card-list plan (pinned in the plan-format blocks `contracts/stencils/loom/loom-block-plan-*.md`, which `contracts/stencils/loom/loom-template-plan.md`, the Plan producer's own stencil, includes) via its own sole parser, `internal/planparser`.
  It groups cards into execution batches via `internal/batcher`, a separate registry module webster consumes (the `batcher.profiles` entry `webster.batch_profile` names, by default the `wide` profile, the dependency-graph batchifier with each batch priced at its position in the session a fork inherits), then runs those batches in the order the batchifier returns them, refusing a backward dependency derived from the cards' own `Targets`/`Uses` refs.
  It records the partition in `state.json` at first init.
  The run-plan part of `state.json` and the batch machinery around it (report contract, plan fingerprint and conflict refusal, post-batch checks, suspect-path checks, digest, card gates, report await and verify-failure record) live in `internal/runplan`, which webster's `State` embeds and which names webster's way forward in each refusal only through what webster passes it.
  It also carries the plan's `## verify:` command as a must-pass gate on Merriam's strand:
  a failure is rerun once (a pass on the rerun records the identities as flaky;
  a run that exceeds the verify timeout is not rerun, since a hang is not flakiness, and fails the gate at once with the timeout, the log path and the log tail as findings),
  and a failure that survives goes back to Merriam, who fixes it through one fixer fork, or on the gate's last attempt and after a fixer that committed nothing through the cold fixer `lym webster fix-verify` spawns at the recovery role, up to `webster.verify_gate_attempts` attempts (`internal/websterengine` + `internal/webstercli`).
  ✅ Implemented.
  `lym webster verify` runs the same plan-level verify on demand through `internal/verifytree`;
  like the other read-only verbs it boots no reed session.
  `run` refuses a `--plan-dir` override that moves the plan off the mode's own default, in both modes:
  Master's in-pane verb invocations are typed flagless from its stencil,
  so they resolve the default and would refuse against a plan they cannot see.
  Every other verb keeps honouring the override.
  In standalone mode (`lym webster run --target-dir <repo>`, a plain git checkout with no hub), `run` boots its own private reed session in-process (`lym reed up` is hub-only and cannot reach standalone's derived geometry).
  It requires the plan at the derived state directory's own `_lym/plan`.
  It renders every prompt's plan-directory references as the absolute state-directory paths the panes can read.
  The target is normalized to its repository root before anything derives from it,
  so running from a subdirectory drives the same state directory, reed session and plan as running from the root;
  the derivation hashes one spelling of the repository, never the directory the operator happened to stand in.
  A `begin-batch` refusal with `plan_conflict` goes first to the cold plan fixer `lym webster fix-plan` spawns at the master role, which matches the cards the conflict names to the tree and rebaselines them,
  and only a conflict whose fix would change what a card does ends the run stuck.
  `recover-batch`, `fix-verify` and `fix-plan` boot the same private reed session `run` does, because each spawns a cold strand of its own;
  the read-only verbs still boot nothing.
  Loom's `Weave` row runs webster when the `arras.implementer` key, settable per task through `run_settings`, names `webster`, and runs weaver when it names `weaver`, its default;
  the row's `Implementer` engine reads the key,
  and webster partitions the plan itself at the row's start.
  The board status and the batten overview show the run's active implementer beside the row, as `Weave · Weaver` or `Weave · Webster`;
  the shown implementer is display only, and every decision reads the row alone.
  Under that row the batten overview lists the implementer's batches, the same way for both:
  how many are done and left with the tokens they used,
  then each batch with its card count, its cards and whether it is done, running or waits,
  with how long it took or has run and its tokens.
  Under each batch come the agents that worked on it, each with its state, time and tokens:
  Weaver's attempts, and webster's forks and recoveries, with webster's master session on a line of its own.
  Times come from the implementer's state file.
  Tokens, fresh beside cache reads, come from the session transcripts, read every 30 seconds.
  See [webster-spec.md](../contracts/specs/webster-spec.md) and [implementer-spec.md](../contracts/specs/implementer-spec.md), the contract every implementer of that row keeps.
- **planparser** — the sole parser of the on-disk flat card-list plan format (`_lym/plan/`, see [loom-plan-spec.md](../contracts/specs/loom-plan-spec.md));
  no other package reads that tree directly,
  and it also declares where that tree *is*:
  the worktree-relative form (`PlanDirName`/`PlanDirRel`) and the absolute told-anchor form (`PlanDir`/`PlanOverview`), with the caller supplying the anchor path (`internal/planparser`).
  ✅ Implemented.
- **planglyph** — the sole owner of every `quarry.Repo` call (`Open`, `Resolve`, `EncloseAt`, `DeltaGit`) and of the package-level `quarry.Name`, plus the resolve-backed validation pass layered on top of `planparser`'s pure checks:
  planglyph's plan gates call `planparser.ValidateFormat`/`Validate` and append only resolve findings, composing rather than reimplementing (`internal/planglyph`).
  Every quarry repository it opens runs its git through `gitexec`.
  ✅ Implemented.
- **planindex** — the cgo-free seam over `planglyph`:
  the plan gates' finding types, `ErrQuarryUnavailable` and the `Index` and `Delta` interfaces a package receives instead of importing the package that links tree-sitter (`internal/planindex`).
  ✅ Implemented.
- **help** — cobra's help command, replaced:
  `lym help [<command>...]` prints a command's help and refuses a word that names no subcommand,
  and `lym help index [--audience <audience>]` prints a generated one-line-per-command index of the running binary, filtered by the `audience` annotation every invocable command carries (`internal/helpcli`; the renderer is `clihelp.RenderIndex`).
  ✅ Implemented.
  See the `internal/helpcli` package documentation.
- **shortcuts** — `lym a` (`lym reed attach`), `lym s` (`lym adopt --here --no-orch`, then `lym beam start`, then `lym reed attach`), `lym p` (`lym tender pause`) and `lym r` (`lym tender resume`) are top-level operator shortcuts declared in `internal/shortcutcli/shortcuts.yaml`, embedded in the binary and added only by a commit to that file;
  global verbosity flags reach every expanded command and other words the last;
  they are not modules.
  See the `internal/shortcutcli` package documentation.
- **cleanup** — the routine cleanups of the hub prime's leftover state, as one verb (`internal/cleanupcli`; `lym cleanup [--apply]`, from the prime and from any beam).
  Without `--apply` it is a dry run that lists, per segment, what `--apply` would remove.
  The segments run in order and each calls its owner's own cleanup in-process:
  `lym batten cleanup`, `lym board prune`, the orch's handoff cleanup, the `.scratch/` children at the prime's anchor older than 14 days that no open board entry cites, logger's trace retention sweep with the gate run log's sweep, the trim of the hub scoper's build cache, and the temp root's sweep of dead owners' run directories and of session directories whose owner path is gone.
  A failing segment never stops the later ones.
  ✅ Implemented. See the `internal/cleanupcli` package documentation.
- **adopt** — the takeover of beam projects, or of root, and of the runs under them from another machine of the operator, as one verb (`internal/adoptcli`; `lym adopt <beam>...`, `lym adopt root` and `lym adopt --all`, from the prime and from any beam).
  The call runs every step in its own process over tracked state and prints each step as it ends; nothing is detached and no record is written, so a re-run goes on from the tracked state.
  `lym adopt --here` adopts the subject of the worktree it runs in, `root` in the prime and the beam in a beam: it pulls Bolt and ends `owned_here` when no other machine owns the subject; `lym s` runs it with `--no-orch` before `lym beam start`.
  `lym adopt --archives <subject>...` lists the `archive-owner/` tags the old owner pushed whose commit the slug's branch on origin lacks, and the adopt's end envelope names that call.
  The steps run in order: one pushed Bolt commit writes the hold, this machine as the owner of the beams and of the prime, and this machine's registry entry.
  Each adopted beam's pair is added from origin, and each run the other machine left is taken over from origin with a pushed takeover entry, judged by its record on origin and by the hold's prior owners.
  The catch-up over the hub follows, then the landing deploy when the call adopts the prime, the landing config deploys into the prime's branch and the prime's head is ahead of the running lym's build, then the workspace.
  Before each of those steps the call pulls Bolt and reads the hold again: a hold another machine took, or one that cleared, ends the adopt and starts nothing.
  The hub's `adopt` gate then runs in the foreground in each subject's worktree, reports each tier to the subject's orch, shows its tier in flight, time, tiers done and result on the prime's reed status bar, and shows in `lym beam status`,
  so a break this machine brings to the landed code shows at adopt time.
  A green check clears the hold, and a failing one files a fix task and keeps the hold, with its try counts, as an adopt-fix hold, so the call exits non-zero.
  The beam steps then start each dobby and its orch, on green and on red, and `--no-orch` leaves the orch down; a call from an orch session passes it by default.
  The end envelope then names `lym beam start <subject>` for each subject whose orch is down.
  `--take-hold` moves another machine's hold over the same subjects here and is denied to agents.
  It calls each owning module's function in-process and has no engine package of its own.
  ✅ Implemented. See the `internal/adoptcli` package documentation.
- **beam** — the making, landing, starting and stopping of a beam, a long-lived pair that groups board work, and dobby, the daemon every self-driven beam and the prime run (`internal/beamcli` + `internal/dobbyengine`; `lym beam create <slug>`, which makes a root-driven beam, whose tasks and landing the dobby and orch of the nearest self-driven worktree above it drive, the prime's at the top, while `lym adopt <slug>` makes it self-driven with its own, `lym beam root-drive <slug>`, which makes a self-driven beam root-driven again, `lym beam ready <slug>`, which flags the beam ready to merge so the dobby that drives it writes the land request once nothing works under it, under `beam.pull_request: review` only after the operator approves or merges the beam's pull request, which the verb opens or updates, and is final: no verb takes the flag back, `lym beam land <slug>`, which writes the land request the beam's pawl run consumes at Beam-Await, so the beam merges into its parent at once and any wait for the operator's review ends, and refuses a beam not flagged ready, `lym beam merge-parent <slug>`, which files a darn task in the beam, its Code-Review perch on only when the merge conflicts, whose run merges the beam's parent branch into the beam, `lym beam start [slug] [--all]`, `lym beam stop [slug] [--all]`, whose `--all` takes the whole hub down on this machine from a detached process, `lym beam status`, from the prime and from any beam, `lym beam autonomy`, which prints the worktree's `beam.autonomy` level beside the settlement table's action rows, from the prime and from any beam, `lym beam chase-wait <slug> <stall-key> --until <time>`, by which the orch answers a `[dobby chase]` with a wait that keeps that stall quiet until the time, and the hidden `lym beam dobby` and `lym beam autonomy-set`, which a click on an autonomy button on reed's status bar runs).
  Create runs from the beam's parent worktree, claims the root when none is recorded, records this machine as a board project's owner with the beam flag and the pawl recipe, and starts the beam's pawl run as a detached first pass, whose Worktree-Create makes the pair, forked from the parent beam of a nested beam, whose Record-Write writes the project record from the project entry's body under `_lym/project/<slug>/`, and whose Beam-Up marks it.
  Its envelope names how the beam gets an orch of its own: for a root-driven beam `lym adopt <slug>` and then `lym beam start <slug>`, and for a self-driven beam that is up with its orch down `lym beam start <slug>` alone.
  Before it starts that run, create removes a done batten run under the same slug whose pair is gone and whose child ran motif, reporting `motif_run_cleared`;
  any other done run is refused, naming `lym batten cleanup --apply`, until the parent's dobby removes it.
  The dobby does so once its landing is counted, its notice decided, no `[run watch]` line of it is owed and its `beam.run_watch` has been read.
  The project record binds every member:
  a member's Discussion-Write lead and darn writer read each enclosing beam's record from that beam's worktree.
  Once the record exists and until the run reaches Finalize, the board takes an edit of the project's body only from the operator or an orch, as a correction of its wording that never reaches the record,
  and `lym loom decision add <beam-slug>` or `lym loom decision replace <beam-slug>`, run by the orch that drives the beam, are the only ways its scope changes, its notice reaching every live member run under the beam.
  The pawl recipe is a loom recipe whose rows are Preflight, Record-Write, Beam-Up, Beam-Await, Finalize and Beam-Down, with Beam-Await as its build row and no review round of its own.
  At Beam-Await the beam's orch works the landing with the operator through `lym beam describe`, which records the change description the orch writes, the end result and every member pull request, never the record's added entries, and updates a recorded pull request, `lym beam pr open`, `update`, `status` and `close`, and `lym beam ready`, which is final;
  Finalize then merges the beam into its parent, through the pull request the beam's landing record names when one is recorded, and keeps that pull request's text.
  While a pull request is recorded, a describer agent rewrites the description after each member landing.
  The beam's dobby spawns it and records its draft as `lym beam describe` records the orch's text.
  A beam's Beam-Await row posts one `[beam drained]` line to its orch once the beam holds commits beyond its parent and no member, child pair or ready record stands.
  Land starts a short batten run over the `beam` recipe, after a refusal that stops it while members or forked pairs remain under the beam.
  Start brings up a beam's dobby and orch, the one the acting worktree is or the one a slug names, or with `--all` the prime and every self-driven beam this machine owns, each part only when it is not live.
  Stop takes a beam's orch and dobby down.
  Root-drive takes a self-driven beam's orch and dobby down, then clears its owner and sets its root-driven mark, on the machine that owns the beam; the dobby and orch of the nearest self-driven worktree above it then drive its tasks, its runs in flight and its landing.
  Status prints, once, the dobby section a beam's window draws, for the prime and for each local beam:
  alive or not, the runs it drives with their state, stage, time in stage and last pass, under a run at the implementer row its batches, and each released task it has not started with what the task waits on, and the beam's orch: strand live, watcher live and the recorded session, then the same accounts block the window draws, then one adopt check item per subject, shown only when the hub holds a record of it: the subject, its state, the tier in flight, the tiers done and the paths of its log and output.
  Dobby starts the beam's released tasks from an empty status, drives their batten runs in short passes, sends its beam's orch, or while that orch is not started or is stopped the nearest live orch above, its own notices, the `[dobby notice]` lines of a running child (a dead driver, an API-error stall, a usage limit, idle agents) and the `[run watch]` lines of every run it drives, one per stop or, under `beam.run_watch: rows`, one per change, a landing excepted and a stop told only once the run's arbiter no longer holds it and a stop of batten's own only once its live batten driver lets go of the run, unless a pause or a cancel covers it, and a `[dobby notice]` for a gate slot a driven run holds past its bound, spawns the board-tidy agent every few landings, and, while a beam's pull request is recorded, spawns a describer agent after each member landing to rewrite the beam's change description.
  The prime's dobby also concludes the intake agent with a `[dobby intake]` line.
  Where the settlement table's intake row gives the autonomy module the step, the module's timer starts the agent, and mails the orch once each issue waiting for the operator's vetting that a listing finds with no agent started, and once a flood of such issues, which starts no agent until it is gone.
  The prime's dobby also trims the build cache of the hub's scoper daily, and after a landing into any beam on the machine once six hours have passed since the last trim.
  The prime's dobby also squashes the board branch's history once a day, behind the default-off `fabric.bolt_squash`, where this machine does not read the root as owned elsewhere and no hub pause stands, and records each changed outcome as a hub event.
  The prime's dobby also expires the records store's archive tags on origin once a day past the default-off `fabric.origin_archive_tag_retention_days`, under the same owner and pause gates, and records each changed outcome as a hub event.
  While tenting is on, the prime's dobby also reads the Bolt checkout's `_tenter/` policy at most once a minute,
  and it tells the orch the `lym tenter approve` line once for each change of its content it sees.
  While tenting is on, the prime's dobby also renews the hub's account logins from outside every tent:
  at most once a minute, the one whose access token expires first within fifteen minutes.
  An account whose renewal keeps failing is left alone for a delay that doubles from a minute up to an hour.
  While tenting is on, the prime's dobby also sends each budget event of tenter's proxy to the orch and, with the orch's slack button on, to Slack:
  one line for each session or daily budget event,
  and for the budgets that name a host at most one line a UTC day for each kind, which the next day's line counts up.
  Whatever the switch, it tells the orch once per account whose login runs out within two days,
  with a `[login]` line naming `lym claude login` for it.
  Every dobby sends its own orch `[dobby triage]` lines on its beam's cadence, listing the covered notes under its beam, one line per level:
  at `full` the line asks for tasks, and below it the orch proposes the tasks.
  Where the `release-draft` row also gives the orch the release, the line asks it to release each task in the same step;
  a line of two or more notes asks so only where the row also gives it
  at the level of the project `board.bundled_fixes_project` names.
  Each note then names what its task waits on:
  the open tasks that run or stand released, do not wait on it and overlap it by paths,
  or share a module label with it where either has none,
  and the task made from each older note of the line that overlaps it the same way.
  Otherwise each task stays a draft and reaches the orch as the autonomy module's draft offer.
  At `full` the triage also covers enhancement notes, and leaves out a note whose `triage_skip` holds a reason,
  a `feature` note, which the `feature-note` row keeps for the operator, and a note titled `Decision for <slug>:`.
  While the autonomy module runs, the line goes to it in place of the orch, as the Autonomy section says.
  A line never walks up to an ancestor orch: it fails while the dobby's own orch is not live, and the notes stay fresh for a later tick.
  Every dobby on a machine shares the hub friction directory, where each run's `Land` hands on its friction notes, one directory per run slug.
  Once at least `loom.friction.reflect_every` runs have handed on notes, the first dobby to take the directory's lock without waiting
  copies them into an attempt directory under its own worktree's `.lym/beam/` and starts one friction reflection agent over the copies,
  on its worktree's `loom.friction.model` for at most `loom.friction.timeout_min` plus its waits at a usage limit.
  The agent files each distinct lym problem once, through `lym selfreport create` or, inside a tent, as a board note.
  A covered-notes record beside the runs directory names the starting worktree, the notes it covers and the agent, so at most one reflection runs per hub and machine.
  The starter's dobby alone settles it: on the agent's report it deletes the covered notes, and on a passed deadline it keeps them and backs off,
  waiting `loom.friction.timeout_min`, doubled per further failure up to a day, before the next attempt.
  Any dobby clears a record whose starting worktree is gone or whose deadline passed a day ago, keeping every note.
  The step posts nothing to the orch.
  It logs to its `dobby.log` the changes it sees, such as a task start, a run changing state and a failing pass episode, plus a heartbeat line every ten minutes.
  A front task, filed through `internal/fronttask`, is the one open task of its worktree that dobby starts first, past `beam.max_runs`, while no other task of that worktree starts.
  A front task that would start ahead of its dependencies still waits while the plan-ahead runs number `beam.max_runs`.
  A project whose board entry carries `lane: fast` is a fast-lane project: while it has no run going, its ready tasks take the first free slot ahead of the rest of the release queue, never past `beam.max_runs`.
  A fast-lane project left with no released task that can start, even while a run of it goes, gets one dry notice to the orch, naming the member runs going and the released tasks waiting with what they wait on, and the orch proposes its next task to the operator.
  Its `on_land` action runs once it lands or its entry is removed by hand with `lym board remove`, from a closed action table and on the subject's owner machine only.
  The verbs call each owning module's function in-process, and `internal/dobbyengine` holds the daemon.
  ✅ Implemented. See the `internal/beamcli` package documentation.
- **report** — the convergence, timing, cost, raddle, replies, fixers and digest reports (`internal/reportcli` + `internal/reportengine` + `internal/reportconfig`; `lym report convergence [--since <date>] [--fresh-days <n>] [--format json|markdown]`, `lym report timing [--since <date>] [--by day|week] [--format json|markdown]`, `lym report cost [--since <date>] [--format json|markdown]`, `lym report raddle [--format json|markdown]`, `lym report replies`, `lym report landed [--slug <slug>] [--tag <tag>] [--extract <dir>]`, `lym report fixers [--since <date>] [--format json|markdown]` and `lym report digest [--since <time|duration>] [--important] [--format json|markdown]`, prime only).
  The convergence report says, per finished run and per ISO week, what woke the orch, what stopped and repaired runs, how many review rounds each segment took and how landings fared,
  and per stop class how many stops the orch settled, how many took longer than `beam.halt_chase_min` and the median settle time.
  The timing report says where run time went, per run, per phase and per day or week, with machine sleep, waits and the time a run stood paused apart, and who settled each stop.
  The cost report says, per recipe, profile and stored-record flag, what landed runs cost in dollars and hours, read from the usage records each run keeps, with a fixed cost and a cost per 100 changed lines fitted over the runs that landed code;
  a cell under `report.cost_min_runs` reads "too few runs".
  It also splits the same runs' spend by session role, by model and by role and model together.
  Each model with sessions of unknown cost gives a warning.
  Each fork or subagent a session's usage record lists counts there under its own role, the session's role with `-fork` or `-subagent`.
  A session with no role gives them the roles `fork` and `subagent`.
  The digest summarizes a span of the hub's event record, grouped by entry.
  The raddle report says, per Sketch a raddle run filed, the cost its approved proposal predicted against the summed cost of its filed parts' runs, the parts not yet landed and whether its approver changed the proposal, read from the raddle store on the board branch and, for a store a prune removed, from the branch's history.
  Once `fabric.bolt_squash` has folded the days, the history read misses some removed stores.
  It misses a store added and removed within one folded group, or removed before the baseline.
  It also misses an earlier group's store whose slug a later group removes and files again,
  and the new store then takes the missed store's filing time.
  Any other store takes the commit time of the group that added it as its filing time.
  A store added in the baseline has no filing time, so it counts every tag before the next store of the part was filed.
  The replies report counts, per receiver role over the creel journal's seven days, the replies creel was asked for, the replies it got, the chases it sent and the messages left unanswered.
  Convergence and timing cover tapestry, arras, darn and hardener runs, each tagged with its recipe, and read records lym already writes.
  ✅ Implemented. See the `internal/reportengine` package documentation.
- **retro** — one command that audits recent runs and proposes fixes (`internal/retrocli` + `internal/retroengine`; `lym retro [<slug>...] [--since <date>] [--until <date>] [--max-runs <n>]`, prime only).
  It files one darn task on the `research` profile from the `retro-template-task` stencil, with its writer set to Opus through `run_settings`, and releases it.
  With no slug it covers the runs landed since the last retro, the newest stamp among the report directories under `docs/research/retro` and the retro tasks on the board, up to a cap of runs;
  past the cap it keeps the oldest, and the next retro starts after them.
  The task's writer runs `tools/retro/retro.sh`, `tools/tokencount` and `tools/forkaudit` over the runs' records and transcripts,
  reads at most a fixed number of moments the figures point at,
  and writes a report under `docs/research/retro/<slug>/` of proposals, most severe first, each routed to a check, a rubric line or a deletion.
  The run files nothing on the board: the operator picks which proposals become notes.
  The retro files no lym issue from the notes agents chose to write: a dobby's friction reflection agent files those, once several runs handed theirs on.
  ✅ Implemented. See the `internal/retrocli` package documentation.
- **tender** — the one ordered pause that makes the hub safe to suspend within seconds (`internal/tendercli` + `internal/tenderengine`; `lym tender pause [<slug>] [--grace <seconds>] [--hold <reason>]`, `lym tender resume [<slug>]`, `lym tender revive [<slug>]`, `lym tender status` and `lym tender reap`, from any worktree of the hub; `lym p` and `lym r` are shortcuts for the first two verbs).
  `lym tender pause` records an entry, waits a short grace for busy agent sessions and network operations to finish, interrupts every covered session still in a running turn with Esc and holds every path that would start agent or network work;
  a pair with no reed session is reported under `skipped` and the pause goes on;
  the orchestrator is interrupted by its own watcher at the grace end.
  `lym tender resume` lifts the entry and gives each interrupted session one line to carry on.
  `lym tender revive [<slug>]` gives one fixed carry-on line to each session stalled on an API error, and the orch a checked creel inject, reported with its id;
  each send runs under the pause record's write lock, one at a time,
  so it types only while the session still reads stalled, sends no key and kills nothing.
  A session it leaves stopped, as behind a draft or on an unanswered question, is listed under `stopped` with the reason and the way out, and the orch above its run is told by creel mail.
  `lym tender status` lists the live entries, the network operations in flight and the parent locks held, every live session in the hub with its state, cause and whether an entry covers it, each pair with no reed session under `skipped`, the lym processes running a replaced binary, the processes registered to runs with their orphans, and each pair's owner machine with the run-held entries owned by another machine;
  it changes nothing, and any caller may run it.
  `lym tender reap` ends the orphans of one fresh reading of that processes part, which are the processes of a slug with no pair and no running batten and the unregistered lym processes in a deleted hub directory, never a hub-owner process or one working inside a registered worktree;
  the prime's orch and an external caller may run it,
  and a survivor makes it exit non-zero naming the pid and role.
  An agent may pause, resume or revive only its own pair; the orchestrator and an external caller may do each for the hub or any pair.
  A piecer may pause, hold, resume or revive only the run it was started for, which the check reads from the state record of the dobby that started it.
  A beam's orch may pause, resume or revive its beam and every pair under it, but not the whole hub or another pair, and it may not reap.
  A run session of another hub whose `creel.sandbox_hubs` lists this hub may pause, resume or revive any pair or the whole hub, unless it is a piecer.
  Every lym process in a hub runs its network git and GitHub calls under a gate that waits while a pause covers it,
  and every reader that reacts to an unexpected stop or to idle time consults the record (`internal/pauserecord`).
  ✅ Implemented. See the `internal/tenderengine` and `internal/tendercli` package documentation.
- **hibernate** — a queued hibernate of the machine that lym's own Go code carries out once every session in the hub is safely paused, so no LLM session runs it (`internal/hibernatecli` + `internal/hibernateengine` + `internal/hibernateconfig`; `lym hibernate request [--after <slug>] [--after-all] [--resume-on-wake]`, `lym hibernate cancel` and `lym hibernate status`, from any worktree of the hub; Linux only).
  `request` records the hub's one request and returns;
  the trigger is at once, the end of one batten run's Land row, or no batten run in flight.
  The prime's dobby carries the request, and no beam's dobby does:
  it takes the request up from disk, again after a restart, waits for its trigger, pauses the hub through tender's engine, confirms every session paused, hibernates the machine, detects the wake and reconciles the hub with origin, then posts creel mail to the orch when it is done or failed.
  The wake lifts the request's own pause entry by identity only when the request resumes on wake, chosen by `--resume-on-wake` or else the hub-wide `hibernate.resume_on_wake`, off by default;
  otherwise the hub stays paused until `lym tender resume` or `lym hibernate cancel` lifts it,
  and a new request is refused meanwhile.
  `cancel` ends the request and lifts the entry, and is refused while the machine is going into hibernation;
  `status` changes nothing and any caller may run it.
  Only the orch or an external caller may request or cancel; an agent asks its parent session.
  Bounds: the sequence waits a fixed window for the pause to confirm and for the wake, and fails the request, leaving its reason in the file, when either runs out.
  ✅ Implemented. See the `internal/hibernateengine` and `internal/hibernatecli` package documentation.
- **machine** — this machine's name (`internal/machinecli` + `internal/machinename`; `lym machine name [<name>]`: show, or set and sweep owners on every live hub and the hub of the working directory, from any directory).
  The show gives the name, whether it comes from the machine file or the hostname rule, the file's path and the former names the file records.
  The set writes the machine file and rewrites the owners recorded under the former names, on each swept hub, to the new name.
  `lym machine start [<shortname>]` brings back what this machine owns in every live hub, or the one named, from any directory:
  it starts the owned prime and beams through `lym beam start` in each hub's prime, skipping and naming what another machine owns or no owner claims,
  then opens the hub's workspace file and a terminal per started worktree, and prints a standing adopt hold.
  Under placement each terminal window opens on the desktop planned for it before its launch,
  and the placement child runs `desktop.window_command` for those of the terminal windows it did not move;
  otherwise they run none.
  The desktop launchers that run it, one per hub and one for every hub, are written by `internal/desktoplauncher`:
  a dobby start adds a hub's launcher for a worktree this machine owns, and the verb or a catch-up removes it once this machine owns nothing there.
  The verb also keeps one launcher per Claude account the machine-wide registry holds, adding a missing one and removing an unregistered one.
  `lym machine setup [--language <row>]...` reports what this machine lacks for lym and its live hubs, one line per item with the hubs that need it and its fix,
  shows the commands that install what has a route, and runs them only at a terminal after the operator answers y or yes.
  After an install it checks every item again,
  and it exits non-zero while an item of its last check is missing, below its floor or refused (`internal/machinesetup`).
  For a hub with `shuttle.tenting` on or shim, a kernel without the Landlock ABI tenter needs reads its kernel items `n/a`, not refused,
  since tenting is `n/a` there and sessions start untented.
  `lym machine release key` creates this machine's release key when it has none and prints its public key,
  and `lym machine release trust <machine> <public-key>` pins another machine's key, which `--clear` removes;
  both refuse inside a tent (`lymnet/lymrelease`).
  ✅ Implemented. See the `internal/machinecli` package documentation.
- **creel** — the per-hub message daemon, the one way to reach an agent:
  mail to a Claude strand shuttle launched with creel's hooks arrives in full through those hooks, while every other strand, a hand-added one or a session launched without those hooks included, gets a typed notice or reminder and pulls its mail with `lym creel read`, and lines are injected into a pane, each opening with its sender unless it is a slash command with no argument whose name holds only ASCII letters, digits, `-`, `_` and `:` (`internal/creelcli` + `internal/creelengine` + `internal/creelconfig`; `lym creel post`, `inject`, `interrupt`, `forward`, `read`, `inbox`, `log`, `hold`, `release` and `hubs`, from any worktree of the hub, and the hidden `lym creel daemon`, `lym creel hook-read` and `lym creel hook-wait`).
  A hook strand gets each post in full, quoted with its sender, at its next tool call in the `PostToolUse` hook's additional context and at its turn end in the `Stop` hook's additional context, which continues the turn and records no turn end, at most 6 a turn;
  the hooks test the strand's flag file, which creel keeps while the strand holds unread mail,
  and only the main thread takes mail,
  so a subagent's hook claims nothing.
  An idle hook strand is woken by an `asyncRewake` waiter the daemon rings once per claimable set, which wakes it with the mail itself, or by a typed fixed bell line where no waiter reaches,
  and the woken turn's hooks hand it the mail.
  Every line a claim hands out fits one hook field,
  so `lym creel post` refuses a longer one with the way forward of writing the text to a file and posting its path,
  and `lym creel post --interrupt` stops the receiver's running turn and then posts.
  The daemon also carries mail from a strand to a strand of another hub on the machine:
  the sending daemon queues the post, the receiving daemon confirms it with the sending one before any agent sees it,
  and the orch of a hub `creel.trusted_hubs` lists is obeyed.
  A hub's run sessions may write the hub-wide config of, create tasks on and set a task's profile on the board of, and pause, resume and revive the runs of,
  each hub of the machine its `creel.sandbox_hubs` lists,
  as `internal/sandboxhub` decides, while every other hub refuses them those writes.
  The listed hub still refuses them a write of its `creel` config, whose hub lists would let them reach their own hub.
  A run drives such a hub with `lym sandbox <shortname> <verb path>`, through one row of a closed verb table.
  A tented run sends it through this daemon's strand broker, which places the caller by its pane and runs the row on the host.
  Every Claude session shuttle launches gets the sentence that tells it to follow `[creel]` mail and how to reply through one `append-system-prompt.txt` file;
  it names the session's own hub and the stamps of mail from another hub.
  The first verb of a hub starts its daemon, which folds its pool from an append-only journal, names a sender from the connecting process's ancestry, and delivers through shuttle only into a pane that reads idle.
  A process inside a tent starts none, so a verb that finds no daemon there is refused with the way forward.
  The daemon refuses a post, reply, inject or forward from a tented strand to an untented one, in a hub,
  and a post or reply across hubs and across machines,
  and a tented strand's Slack posts spend `creel.tented_slack_daily_bytes` a day.
  In a hub, a post, reply or forward to an orch of the sender's own hub passes.
  A post that expects a reply (`post --expect-reply`, or `--wait-reply`) is chased when its holder read it and did not answer:
  two content-free `CREEL` chases a quarter of an hour of the holder's running time apart, then a journaled `unanswered` outcome that answers a waiting `--wait-reply` and, for a sender that will read it, a notice.
  Notices and the orch's typed lines go through creel: batten, loom, burler, webster and hibernate post their notices as mail to the orch strand, signed as their own program.
  The daemon's socket also carries the broker verbs `broker-start`, `broker-list`, `broker-end`, `broker-relaunch`, `broker-git` and `broker-sandbox`:
  it hands each, with the connecting peer's pid and program claim, to a broker seam over opaque request and answer bytes,
  and resolves no sender for them.
  A tented verb reaches reed only through this daemon's strand broker, so `lym creel post --parent` inside a tent sends the post marked for the parent and the daemon resolves the receiver;
  a tented verb that finds no daemon answering, or one that answers a broker verb as unknown, retries under its keep-warm cap and then fails naming the dobby and the host shell's creel start.
  A tent that can reach the user's tmux sockets or reed's socket is refused.
  ✅ Implemented. See the `internal/creelengine` and `internal/creelcli` package documentation.
- **slack** — the per-hub relay between the operator's Slack channels and the hub's orchs (`internal/slackcli` + `internal/slackengine`; `lym slack login`, `setup`, `start`, `stop`, `away`, `back` and `status`, and the hidden `lym slack relay`, `hook`, `bar` and `toggle`).
  `login` stores the app's bot token and app-level token in a machine credential file in one run and `setup` records the hub's one operator, each after Slack confirms it;
  only the operator's terminal may run them,
  and an orch's pane may run `start`, `stop`, `away` and `back`.
  The app's scopes and events are the manifest in `docs/slack-app.md`.
  Each orch with a status bar, the prime's and each beam's, has its own `slack` button there, kept in the hub's forwarding file;
  the first press gives the orch a channel of its own, `<machine>-<shortname>-<project handle>-<project slug>` such as `neve-ly-p0-root`,
  which the relay makes, adopts when the bot made it, and joins,
  and a second press switches the orch's forwarding off and leaves the channel in place.
  The relay runs only while some orch of the hub has its button on, so the machine's connection follows the buttons.
  One relay of the machine holds the Socket Mode connection, and each event it receives wakes the relay of the hub whose channel it belongs to.
  The relay forwards the operator's messages in an orch's channel to that orch as creel mail from `<shortname>:SLACK` that carries their text alone, answers the relay commands `lym away`, `lym back`, `lym status`, `lym approve` and `lym revoke` in the channel, and posts the mail the orchs and programs leave for `SLACK` to their own channel, at least once, and a message Slack accepted is not posted again within one relay process.
  Each post goes under its sender's name in the cross-machine address form `<machine>::<sender>`.
  A channel is archived only when its orch retires, under a dated name, and `lym slack stop` archives nothing.
  It starts through a double fork, so no pane's tree holds it, and its files sit in the hub's `.lym/slack/` directory.
  The presence is the machine's, beside its credential file, so away holds for every hub and orch on the machine.
  The operator's message in Slack sets the presence to `slack`, and a line the operator types in an orch's pane sets it back to `terminal`, through the orch's prompt hook (`lym slack hook`), which tells those lines from the ones lym types.
  While the presence is `slack`, the turn-end hook of an orch whose button is on posts each turn's final reply to its channel.
  A reply creel refuses because the day's Slack budget of the hub's tented senders is spent is dropped, and the hook logs a warning on the day's first such refusal.
  reed's status bar shows the session orch's button and the presence as the `slack` and `away` toggles; a click on `slack` flips that orch's button, and on `away` switches the presence; a click that fails shows why on the bar, and in the trace log when the click runs in a lym worktree.
  Beside them, in a prime's or a beam's session, the bar shows one button per `beam.autonomy` level, `halts` and `full`, after the label `auto`, with the current level lit, and a click on a button sets that level through `lym config beam`.
  While the presence is `slack`, each worktree's dobby leaves `SLACK` one line for a run waiting at PR-Review or Sampler-Session, every `slack.remind_after_min` minutes of the wait.
  It reminds the same way of each knock-off open on its runs, its own and those another sender posted to `SLACK`, such as a `held` line, until the event that settles it.
  A thread reply under a knock-off or a reminder line reaches the orch with that line quoted first, and the relay reads the thread of an open knock-off past a day.
  ✅ Implemented. See the `internal/slackengine` and `internal/slackcli` package documentation.
- **gate** — the tier runner:
  `lym gate test` runs the numbered tiers the hub declares in `gate.tiers` over explicit targets or `--all`, each tier taking the hub-wide gate slots it asks for, bounded by its `gate.tiers.<tier>.timeout_min`, counted by its counter, of a counter kind `internal/langtable` declares, and logged with a summary line and a run record under the board;
  while tenting is on, each tier command and build step that runs on this machine runs inside tenter, reading the one policy every session reads, `_tenter/` in the Bolt checkout,
  so the llm tier's sessions get the network that policy grants;
  with no tenter to run, or a check start tenter refuses, the call refuses with the way forward and runs no tier, and a farm run is never wrapped;
  a `--card` scope under the `go` scoper takes the cards' packages and every package whose build or tests reach one of them,
  and it also vets those packages under each other tier tag that adds a file to one of them,
  so a tag-set compile break fails at the card;
  a failing tier stops no later tier, vet or guard run;
  the gate key's lint steps run after the tiers;
  a failure report lists every failure with its package, test and first lines, the files the change touches and each failed run's log;
  a closing line names every failed run,
  and the call exits with the first failing run's code.
  A call from an agent strand without `--wait` runs in a detached runner it starts or joins, answers `done: false` and exits 75, which is no failure, when the caller's keep-warm cap passes before the run ended,
  and the same command again prints the run's result once it ended;
  that call joins a run still going even after an edit to the tree, saying its result is for the tree the run started over, and `--restart` starts over;
  once a run has ended, a call over a changed tree starts a fresh one;
  `--wait`, and a call with no strand, run in-process and block until the slots free and the tiers end (`internal/gatecli`; `lym gate test [-C <dir>] [--gate <key>] [--tier N]... [--all] [--guards] [--wait] [<targets>...] [-- <args>]`;
  `--gate <key>` runs the tiers and scope `gate.yaml`'s gate key names,
  and with `--guards` the verb also runs every `//lym:guard` test of the module under the command of the tier its file belongs to;
  beside explicit targets, `--guards` also compiles the packages the branch's change reaches and runs their recording replays).
  `lym gate card-verify <card id>` runs a plan card's `**Verify:**` line through the shared `internal/cardverify` runner and exits with the line's code.
  `lym gate timed-host-rule` prints the hub's rule on the `--host` value of the gate calls whose times a run compares.
  `gate.farm.enabled`, false in the hub's template, lets the hub send tier runs to a farm,
  and `gate.farm.listen` is the machine's farm listener address, which `lym gate farm pair` writes.
  `gate.farm.ssh` is the farm machine's SSH destination as the unprivileged farm user `lymfarm`, never root, which `lym gate farm pair --ssh` writes.
  `gate.farm.peers` lists the peer machine names the hub's runs may go to, in preference order, and takes a machine override;
  `gate.farm.ssh` counts as the first of them, and a machine skips its own name.
  `gate.farm.transport`, `direct` in the template, has the farm dial the listener; a machine that takes no inbound connection sets `ssh` on its machine layer,
  and the listener then keeps an SSH session whose reverse forward carries the farm's dial of the port the farm machine pins for the hub, on its loopback, to it.
  A tier run on the farm takes the tier's `gate.farm.tier_parallel.<farm machine>` count, or else the farm machine's thread count, as its parallel and as the `GOMAXPROCS` its env sets.
  The farm's server offers the sum of the slots its machine approves its peers with, read again at every lease and resized live;
  `gate.farm.slots` is retired, and every reconcile drops it.
  `lym gate farm throttle on [--for <duration>] [<farm-machine>]` holds a farm machine at one slot and a parallel of 2 for every hub on this machine
  until the duration, 4h by default, runs out or `lym gate farm throttle off` ends it; `lym gate farm throttle status` lists each paired farm machine's throttle.
  The throttle is machine state in the farm machine's directory, never a config edit, and a gate call placed under it says so in its placement record and summary line.
  The operator's one-time setup of a farm machine is in [gate-farm.md](gate-farm.md).
  `lym gate farm pair` creates the hub's farm token, writes `gate.farm.listen`, starts the listener,
  names `lym peer start` in the farm machine's distribution where its root steps lag, and starts the farm over SSH.
  The farm machine's own `lym` writes both root steps: `lym peer start` writes and prints the Windows script and the peer setup script.
  The Windows script creates the farm user and its RAM root and registers the logon task.
  The peer setup script installs the base packages and writes the login, the keys command and sshd's settings.
  The farm server runs as the farm user and refuses to start as root.
  `lym gate farm start`, which a gate call runs in the background while no farm is connected, logs in to the farm machine over SSH as the hub's chosen peer,
  sends the word `start` with the hub's pairing, and the farm machine's entry starts the farm's server.
  A gate call inside a tent runs none, and logs a warning when one was due.
  A start that finds a farm server running hands that server its pairing.
  A chosen peer that serves as its own user has no login to start it: `lym gate farm pair` then readies the listener alone,
  and that peer connects by itself once `lym machine start` runs on it.
  The farm swaps its server only to a release verified against its pinned key and newer than the one it runs, probed before it runs;
  a start fetches no build.
  [gate-farm.md](gate-farm.md) states the swap rule in full.
  `lym gate farm listen` serves the hub's farm on the `gate.farm.listen` address, holding one connection per peer it serves,
  which is the chosen peer's, or one farm of any machine with no peer chosen, each of a farm that proves it holds the hub's token,
  and relaying gate calls' runs to it over a unix socket in the hub,
  and `lym gate status` shows each held slot's host and whether that farm is up.
  `lym gate farm replace-listener` brings the listener onto the installed `lym`:
  it ends a live listener of another binary or farm config that records no active run and starts another,
  and leaves one with an active run to drain.
  It also replaces a listener that records a farm lacking only a release of this machine's own `lym`,
  so the farm connects again and is offered that release.
  Such a listener with an active run it leaves as it is, and that farm is offered the release at its next connection.
  A production deploy (`go run ./tools/deploy`) on a machine that holds a release key also runs the hub's `release`
  gate key, `lym gate test --wait --gate release`, with the `lym` it installed.
  Only when that call passes does it write a signed release and run `replace-listener` in each hub whose farm is on;
  when it fails, `lym` stays installed and no release is written.
  When the checkout's HEAD moved while the deploy built and tested `lym`,
  a passing call writes no release either, runs no `replace-listener`, and the deploy succeeds.
  A linked machine that trusts that key has its listener install the release its farm offers.
  Each peer link carries releases both ways, so a deploy reaches a machine through any peer that holds its release.
  The listener provisions the farm it holds for the hub's language, Go, .NET or Python as `gate.scoper` names it:
  it sends its own toolchain distribution when the farm lacks its version, a Go distribution, a .NET SDK or a uv-managed CPython,
  and names the OS packages of `gate.farm.packages` with the libraries the toolchains load, such as the .NET runtime's:
  an approval carries them into the peer setup script that `lym peer start` prints on the farm machine; a farm that lacks one serves without it.
  `gate.farm.toolchains` names languages besides the hub's own, such as `[dotnet]` for a Go hub whose tests run `dotnet`;
  the farm then also gets this machine's toolchain of each, with its libraries,
  and a run gets each on PATH and the dependencies the worktree's lock files name in it,
  but a python entry sends its CPython alone, with no wheels.
  A run sends the Go modules or NuGet packages the farm lacks from this machine's own cache, so the farm reaches no feed.
  A Python hub's farm gets the uv-managed CPython of the anchor worktree's `.venv` with this machine's `uv`.
  A Python run gets the wheels the worktree's `uv.lock` reaches, which this machine fetches from the lock's URLs.
  `docs/python-hub.md` sets such a hub up.
  An attempt whose worktree toolchain the farm neither holds nor is provisioned with runs here before it sends.
  The listener drains once the anchor worktree's toolchain changes.
  `lym gate red-first --gate <key> [--base <rev>]` runs the tests the worktree's diff adds or changes, which `internal/testreach` names, once under the key's tiers,
  with a Go overlay that puts the base's production files and the non-Go files they embed back, and exits 0 when one of them fails there;
  under the `dotnet` scoper it runs the changed C# test methods, which `internal/dotnetimpact` names, by fully qualified name in a checkout of the base
  where the changed files of their test projects keep their working-tree text, and a test that does not build there counts as failing;
  under the `python` scoper it runs the changed pytest test functions by node id in a checkout of the base,
  with the worktree's `.venv` linked in, judged from each tier run's JUnit file;
  a run in which every one passes, a diff with no test, and a run the check cannot judge (a hub whose language row names the red-first kind none, C# tests no filter or tier can reach, a C# test file whose project cannot be told, a C# run that discovered no test, a Python key with no tier that holds `{targets}` and sets results `junit`, or a Python run in which a changed test ran in no tier) each exit with their own code from `internal/gateslot`.
  A run inside a slot an enclosing gate run holds takes no second one,
  and a git worktree outside every hub runs unslotted under its own `gate.yaml`.
  A Go test binary that keeps a core busy past `gate.busy_quit_sec` gets one SIGQUIT,
  so its goroutine stacks reach the log long before the tier's own timeout.
  A memory guard kills a Go test binary whose process tree holds more than `gate.memory_quit_mb`,
  or the largest one once the memory limit lym sits under runs short, and names its package;
  a tier's `memory_mb` runs its whole command under a kernel memory cap.
  Each `gate.scoper` value names a row of lym's language table in `internal/langtable`, which every choice that differs by the hub's language reads;
  `docs/languages.md` says what a row holds and how a language is added.
  The `dotnet` scoper narrows a C# hub's computed, `--base` and `--card` scopes to the test projects and classes that name a changed type, rendered into the tier's `{filter}` placeholder (`internal/dotnetimpact`),
  the `python` scoper narrows a computed, `--base` or `--card` scope to the pytest test files the diff's imports reach, a `--card` scope starting from the cards' Python files and modules (`internal/pythonimpact` over `internal/importimpact`),
  the `typescript` scoper narrows them to the vitest test files the diff's imports reach, a `--card` scope starting from the files the cards name (`internal/typescriptimpact` over `internal/importimpact`),
  the `rust` scoper narrows them to the Cargo workspace crates the change touches and the crates depending on them, read from `cargo metadata` (`internal/rustimpact`),
  and a hub's `build` step runs once per call inside the slots of the first tier that sets `shared_build`, with its own summary line and run record,
  and once per call on the farm, as the first command of the call's first such tier run sent there, whose built tree the farm keeps for the call's later runs.
  A build on this machine that crashes runs once more.
  `gate.inert_paths` makes a diff of files no test reads run no tier,
  and a tier with `carry: false` runs whole under every scope form but explicit targets and never carries.
  `gate.risk` ranks a task's change by the paths it touches:
  a high-risk change widens the scope-`own` keys to the packages that depend on it,
  a low-risk change narrows the scope-`diff` keys to the changed packages alone,
  with each package whose tests name a variable a `//go:embed` directive fills from a changed file,
  on the `finalize` key a low-risk change runs every tier over its diff, as `gate.tiers.<tier>.diff_only` does,
  a high-risk change runs a `gate.tiers.<tier>.diff_only` tier whole and keeps Finalize from narrowing its gate call,
  and each level may name the run profile whose Code-Review settings, every `loom.code` key of its block, the run takes.
  [dotnet-hub.md](dotnet-hub.md) sets a .NET hub up.
  ✅ Implemented.
  See the `internal/gatecli` package documentation.
- **quarry** — the planner's only source of glyph spellings:
  read-only repository queries over the current worktree's own glyph alphabet, plus one verb that writes (`internal/quarrycli`; `lym quarry toc|glyphs|resolve|expand|move`).
  Each query delegates to a `planglyph` wrapper and emits quarry's own rendering verbatim, with no repository-path flag on any of them.
  Beside these queries, the internal `lym quarry probe` checks that the binary parses a source file it carries and prints the build's commit;
  an install runs it on a new `lym`.
  `toc` answers a table-of-contents query for a path;
  `glyphs` answers the same query under quarry's frozen depth-all/symbols-on preset, projected into a flat, depth-first index — the spelling the planner copies verbatim, and with `--text` quarry's own one-line-per-symbol view, which a line filter can cut whole symbols from;
  `resolve` checks that one or more copied spellings, given positionally in one call, name something real, answering each glyph separately:
  it prints every answer and exits non-zero when any glyph is negative;
  `expand` reports a type glyph's own head plus every member whose owner chain begins with it.
  `lym quarry move` is no query:
  it moves a declaration, named by glyph, or a `path:start-end` line span to another file or within one, byte for byte,
  so an agent whose shell edits are refused never retypes a block to move it;
  the pure line splicing lives in `internal/linemove`.
  `delta` and `name` are absent:
  both are pipeline-internal,
  and `name` in an agent's hands is a glyph-spelling machine, the one thing the copied-verbatim rule exists to prevent.
  `quarrycli` is a named CLI/Cobra Invariant package-naming deviation:
  it imports `internal/planglyph` and `internal/linemove`, not a `quarryengine`.
  ✅ Implemented.
- **discussionparser** (`internal/discussionparser`) — the sole reader of `_lym/discussion/`'s on-disk format;
  it reads the decision record's required sections, the support log's existence and the relevant list's format.
  It takes told absolute paths and declares no location of its own, unlike `planparser`:
  `loomengine`'s accessors take a `*lymcwd.Location`, which this stdlib-only leaf may not import.
  `loomshed.ValidateDiscussion` consumes it, and through it `loomshed.NewDiscussionGate`:
  the own gates of the Discussion-Write and Discussion-Burler-Fix rows.
  The Darn-Write row's post-session guard and `lym loom validate-discussion` read it too.
  ✅ Implemented.
- **summaryparser** (`internal/summaryparser`) — parses the final-summary artifact and declares its filename.
  It is the sole parser of that format and the sole declarer of that filename.
  The format is defined in [loom-final-summary-spec.md](../contracts/specs/loom-final-summary-spec.md).
  It takes told paths and declares no directory of its own.
  It is stdlib-only, so no consumer depends on a producer.
  `internal/landingshed`'s `Finalize` and `internal/websterengine` consume it;
  so do the `description` gate on loom's `Describe` row and the `lym loom validate-description` verb.
  ✅ Implemented.
- **batcher** — the batchifier registry that groups a plan's flat card list into an implementer's execution batches.
  The named `batcher.profiles` define the groupings, and each implementer picks one in its own config:
  `webster.batch_profile` defaults to `wide` and `weaver.batch_profile` to `dag`.
  Both use the dependency-graph batchifier, which groups cards that share code, out of plan order where no dependency forbids it, within a budget:
  `wide` prices each batch at its position in the session a webster fork inherits, and `dag` per cold session;
  an empty value resolves to identity, one card per batch.
  It is its own standalone configreg module, separate from webster's (`internal/batcher`).
  ✅ Implemented.
- **stencil** — the operator surface over the hub's producer-prompt stencils:
  `lym stencil list|validate|diff|sync|promote`, in `internal/stencilcli` and `internal/stencilstore`.
  `list` reports every registered stencil's board-copy path and edit state.
  `validate` reports marker mismatches between a board copy and its shipped default.
  `diff` shows upstream changes not yet taken or, with `--all` or `--exit-code`, board edits not yet ported back.
  `sync` force-refreshes every stencil against the shipped registry, even from a `-dev` or unstamped build.
  It commits under its own `lym: sync <subtree> (...)` subject.
  `promote` copies a board-copy edit back into the worktree's `contracts/stencils/` source tree.
  The port-back drift warning classifies a differing board copy as hand-edited, source-ahead, both, neither or behind.
  A hand-edited copy takes `promote`, and a source-ahead copy takes a production deploy.
  A copy that is both takes a manual reconcile, and a copy that is neither takes `lym stencil sync`.
  A behind copy, from a worktree whose HEAD lacks the binary's build commit, takes a sync of the worktree with main.
  `list` and `sync` also cover the deployed `contracts/specs` registry; `validate`, `diff` and `promote` do not:
  a spec declares no markers for `validate` to compare,
  and `diff` and `promote` both need the worktree source directory a deployed spec does not have.
  The root pre-run seeds both subtrees only when a write is due.
  A board copy moves forward only, by the build ancestry or commit time recorded in its banner (the writer keys).
  It moves only from a clean, stamped production binary;
  an unstamped or dev build seeds an absent file and warns instead of refreshing.
  A due write pulls Bolt first and writes nothing when Bolt cannot be brought up to date.
  Each seed commit is labelled `lym: seed <subtree> (<revision> <channel> <executable>)`.
  The label names the binary that made it.
  A seed commit that conflicts at push is dropped and regenerated.
  ✅ Implemented.
- **loom** — phased orchestrator: drives its flat, ordered producer list, each row gated by a `Bouncer` review segment.
  The list is `contracts/recipes/tapestry-recipe.yaml`, assembled by `internal/loomrecipe`:
  its `Motif` block runs `motif-recipe.yaml`'s Discussion rows and its `Arras` block runs `arras-recipe.yaml`'s rows after them.
  Arras's `Ahead-Check` row, after `Record-Seed`, decides before any plan is written whether the run plans ahead of its unlanded dependencies.
  It snapshots each dependency's decision record and plan into `_lym/loom/ahead/<slug>/`, has one session judge them,
  and records the verdict in `_lym/loom/plan-ahead.json` and the board entry's `ahead_of`.
  On a `wait` verdict, `Ahead-Await` parks the run before it plans; a run that planned ahead parks at `Dependency-Await`,
  after `Plan-Bouncer`'s approval.
  Once no dependency is pending, either row merges the parent's upstream tip, with no gate and no fixer,
  and the drift capture's branch point becomes the merged tip.
  `Dependency-Await` then takes the drift baseline capture again on the merged tree and runs the plan gate over it.
  Its ahead-align fixer proposes decision entries that re-align the plan onto what landed.
  Go records them as plan amendments while they change at most `arras.plan_ahead.realign_cap` cards,
  and the run reroutes to the Plan-Review ring to carry them.
  The packages are `internal/loomcli` + `internal/loomengine` + `internal/loomshed`.
  Two more packages serve it: `internal/loomrecipe` and `internal/shedverbs`.
  The verbs are `lym loom start|resume|run|step|status|pause|commit-records|validate-discussion|validate-plan|validate-parts|join-parts|insert-card|remove-card|restore-renumber|validate-description|description-rules|call-rules|output-paths|lint-comments|lint-pattern|lint-tiers|fmt|circling accept|continue|decision add|decision replace|decision rule|decision store|parent-review answer|parent-review await|peers|peers show|raddle-propose|raddle-approve`.
  `lym loom raddle-propose` checks the raddle agent's proposal against the format checks.
  `lym loom raddle-approve` records the approval of a proposal that passed:
  the operator's, or under `beam.autonomy` halts or full the run's parent's, which the raddle agent asks for with a creel post that expects a reply.
  That post is the parent's one item about the waiting proposal: `raddle-propose` posts its waiting notice only outside parent mode.
  `internal/shedverbs` owns the generic `run`/`step`/`status`/`pause` verb bodies that `loomcli` arms;
  `internal/loomcli` hosts only `start` and the arming glue.
  `insert-card`, `remove-card` and `restore-renumber` are the plan-editing verbs.
  They add or drop one card and renumber the cards after it through `internal/planparser`.
  A journal makes an interrupted call restorable.
  They refuse a position at or before the last card the active implementer has begun.
  They leave card references in done cards, and in the overview outside its Card Index once a batch has begun, as they are.
  They hold the active implementer's state-mutation lease while they run.
  A second embedded recipe, `contracts/recipes/darn-recipe.yaml`, drives a darn run.
  `Record-Write` writes the decision record and support log from the board entry, with no agent.
  `Drift-Baseline` records the regression scope from config with no agent and starts the baseline capture.
  `Drift-Await` holds the run until the capture passed or the parent deferred it.
  `Drift-Expect` seals the changes the task is expected to make.
  One gated `Darn-Write` writer reads the record as its scope, edits, tests and commits;
  its `drift` gate entry checks the code's changes against that expectation.
  For an entry labelled `bug`, its `red-first` gate entry runs `lym gate red-first` and holds the handoff until a test the diff adds or changes fails on the merge base,
  unless the parent or the run relay's answerer recorded an added decision titled `No test seam`, or the parent one titled `No bug fixed` for a change that only adds tests pinning existing behaviour;
  a diff from the merge base that changes only prose, every path a `.md` file, passes with no decision;
  a diff with no test holds the handoff without spending an attempt until a new commit or that record;
  the check judges the tests by the red-first kind of the hub's language row,
  and a hub whose row names the kind `none` passes the gate, since the check cannot judge the tests there;
  the fix's commit carries a `Root-Cause:` trailer that the `Code-Review` perch checks.
  `Drift-Verify` checks the writer's code by containment and has a judge rule on the expected changes.
  The judge also rules on each loosened check, an assertion, tolerance or limit widened or removed in a test existing at the review base, as caused or uncaused.
  A removed assertion that another test still holds, no looser, is no loosened check.
  An uncaused one makes the row Stuck until a `Loosened-Check` trailer commit, a revert or a commit adding the dropped checks to a test, then `lym loom resume`.
  A change to a file of the review range has the judge rule on the uncaused file again.
  The `Code-Review` perch (`Code-Bouncer`, `Code-Burler-Review` and `Code-Burler-Fix`) reviews the committed diff.
  It carries its open findings into the record.
  `Drift-Recheck` then checks again, by containment and the judge, the code the perch's fixes committed.
  `Describe` rewrites the change description from the final diff.
  PR-Review and Finalize follow, with no discussion, plan or webster rows.
  `Darn-Write` halts Stuck before any session when the record, or the support log beside it, is missing.
  It names the way forward: `lym loom goto --to Record-Write` then `lym loom resume`.
  When the working copy lost the record, the way forward is a restore of the committed record.
  A writer that finds the entry overtaken writes a stop report as its description and creates the stop marker.
  The marker halts the run after the session, with the report as the reason.
  The parent records its answer with `lym loom decision add`, and the run resumes.
  Once the task's scope is closed, the parent files the answer as a board note saying so instead.
  The perch is loom's own, with the same rows and rubric.
  It uses the `loom.code.*` keys for models, fans, budget, hard cap and auto-accept.
  Only its answer key differs.
  In darn the answer key is the decision record alone:
  its `## Goal` holds the task's board entry, as amended by the record's `Added after Discussion` entries,
  and the record's other sections are the writer's own claim, checked against the amended entry.
  A `loom.code.max_bounces` of `0` makes `Code-Bouncer` settle approved at once and `Describe`'s entry gate skip the row.
  The writer's own description then stands.
  A perch key found in `darn.yaml` moves to its `loom.yaml` key at reconcile and in a task's `run_settings`.
  A further embedded recipe, `contracts/recipes/sampler-recipe.yaml`, drives a sampler run.
  Its `Record-Write` row is as in darn.
  Darn's Drift rows sit around the build row as they sit around darn's writer, off by default:
  each carries the entry gate `drift.enabled` and `drift.scope == full`,
  so a task switches them on with `{"drift": {"scope": "full"}}` in its `run_settings`, and otherwise each is recorded skipped.
  With them on, the `lym drift` verbs serve the run's worktree, and a Drift Stuck routes the code fix to `Sampler-Session`.
  Then one `Sampler-Session` row keeps a single interactive agent session in the run's worktree.
  The agent works with the operator and commits as it goes.
  The operator ends the build with `lym loom sampler-done`.
  The row's session is kept like PR-Review's, and the row wakes on the file event of its record.
  `lym loom sampler-done` writes the done flag that ends the row, at the row's current entry stamp.
  The operator or the agent runs it on a committed worktree.
  The verb refuses, by the recipe's rows, on a recipe with no `SamplerSession` row.
  The `Code-Review` perch follows, left out unless `sampler.code_review` holds:
  its rows carry that entry gate, so with it off each is recorded skipped and the run goes on to `Describe`.
  `Describe` runs whether the perch did or not, because the agent writes no description.
  Then PR-Review and Finalize, with no discussion, plan or webster rows.
  The build row runs no verify gate, and Finalize's gate checks any code the run lands.
  `Describe`, PR-Review and Finalize carry the entry gate `sampler.land`.
  A sampler task whose `origin_branch` names a branch origin already holds is a review, which `lym review` files.
  Its pair is made over that branch at origin's tip, none of it is ever pushed, and lym answers `sampler.land` off in it.
  The perch, when on, reviews the diff from the merge base with origin's default branch, against the task's body.
  The dobby starts a review ahead of the release queue and gives it no run slot.
  Its pair stands while origin holds the branch or its `review_pull_request` is open, and is then removed locally;
  a session still open by then is ended by its row.
  `loomcli` reads the run's seed once at arming and builds, routes and wires the recipe the seed names.
  A run with no seed gets `tapestry`.
  `lym loom start` never rewrites a recorded recipe.
  The `lym loom` verbs serve loom runs only:
  a recipe declaring `contract: loom` is served, among them tapestry, arras, motif, raddle, darn, pawl and sampler.
  A run of any other recipe is refused, naming the `lym shed` verbs;
  a seed naming no recipe this lym knows is refused, naming the re-seed.
  A verb that applies to some loom recipes refuses on the others by the recipe's rows, never its name:
  `validate-plan`, `insert-card`, `remove-card` and `restore-renumber` refuse on a recipe with no Plan-Write row;
  such a recipe has no plan.
  `validate-parts` refuses on a recipe with no Parts-Write row, which writes no parts file.
  `join-parts` refuses on a recipe with no Parts-Plan-Write row, which has no parts to join.
  `lym shed`'s arming of the same runs never carries these refusals.
  A darn run takes its verify command and attempt budget from the hub-wide `darn.yaml` (`internal/darnengine`).
  The verify gates of the writer and of `Code-Burler-Fix` both use them.
  The writer's gate halts the run for the parent once the budget is spent.
  The darn gates run the diff's impacted set or their row key over the touched trees' targets.
  `darn.tree_scope` scopes a non-production diff at every verify site, Finalize included.
  `lym loom resume` re-spawns `Darn-Write`.
  `lym loom goto --to Darn-Write` re-enters it and keeps the spent review budget and any settled review verdict.
  `start` is the session bootstrap, performing these steps in order:
  it resolves the recorded parent branch and seeds and commits the status file with the records when it is absent.
  It ensures the worktree's tmux session is up, and it keeps or adds the status strand.
  The status strand runs the hidden `lym loom checklist` verb in an overview window named for the run's recipe.
  The window is opened with the worktree's console title, the recipe standing where the slug does, as in `T4 [ly:P3] tapestry`, on either driver.
  In a beam's session the window sits right after the `runs` strand's.
  It then spawns the per-hub watchdog daemon, best-effort.
  It reads this run's seed and, unless a driver is already alive, spawns the driver the recorded choice selects:
  the detached Go driver, `internal/sheddriver` mounted by `lym loom drive`, whose driver lock the handshake waits for;
  or a Claude strand running the loom driver in this worktree's own reed session.
  That strand has a window of its own after the overview and before the shell.
  It prints the success envelope and never attaches a tmux client (`lym reed attach` shows the session);
  the operator's terminal is Selvage, not a strand.
  `step` brings the tmux session up and never adds or removes the status strand.
  `start` and `resume` are the sites that read a recorded seed's driver value.
  The `internal/loomcli` package documentation covers this.
  `start` resumes a parked loom driver by typing one line into its pane.
  It returns once the line's delivery is verified.
  It refuses after a bounded wait when the pane is not ready, since the driver may have resumed on its own.
  A live driver over a run halted at a hand-back with no park marker yet is still writing its stop report,
  a driver holding the run lock over such a run is finishing its post-run work,
  and a Go driver holding its driver lock is still settling the stop,
  so `start` and `resume` wait for the park or the lock's release, up to the caller's keep-warm cap, and then act;
  past the cap, or at once with `--no-wait`, they refuse with the retryable kind `driver_not_parked`.
  A Go driver waiting out a network failure is answered at once, naming the wait.
  Batten starts its child with `--no-wait`, and its Inner-Run retries the refusal,
  at most once per `notice_probe_s`, without recording the approval as acted on.
  `start` refuses with the retryable kind `driver_starting` when its spawned Go driver is still starting.
  Such a driver is alive but holds no driver lock when the handshake's wait ends.
  Batten's Inner-Run then yields, and adopts that driver on a later pass once it holds the lock.
  `start` refuses with the non-retryable kind `merge_in_progress` over a pair with an unfinished merge.
  The refusal applies when `start` would spawn or resume a driver.
  It lists the conflicted paths under `conflicts` and names the remedy.
  A parked fabric `merge-in` of the run's own parent branch does not stop a run at Finalize.
  That row aborts and redoes the merge.
  `lym loom resume` makes the same exception.
  `start` and `resume` refuse a run a live pause covers with the retryable kind `paused`,
  which batten records as a stop the pause caused.
  `lym loom resume` wakes a halted run's live, parked driver through the same branch.
  A run awaiting at a review segment's Bouncer row with a pending circling decision takes that branch too:
  its driver's step re-calls the Bouncer, which acts on the decision.
  `lym loom resume` never spawns an LLM driver.
  `start` and `resume` refuse a run parked at a dependency wait row with the retryable kind `parked`,
  unless the dobby's `--resume-parked` pass starts it.
  Batten's Inner-Run yields on that refusal, and the dobby resumes the run once its dependencies land.
  It spawns a Go driver for a halted go-seeded run that has none.
  Before it spawns or wakes a driver it brings reed up and restores the run's status strand, as `start` does.
  It reads the driver strand from reed's sessionless directory.
  It refuses every other state with its way forward.
  [refusal-spec.md](../contracts/specs/refusal-spec.md) defines a way forward.
  `run` is the no-tmux escape hatch that runs the phase machine in the foreground, for debugging and CI.
  `step` bootstraps idempotently, as `start` does.
  It drives one producer through `shedengine.Shed`'s own `Step` and emits a JSON envelope.
  It spawns no detached driver, which makes it the single-producer primitive an external supervisor drives.
  `step --until-stop` runs one child step after another in a loop.
  It returns the one envelope of the first stop, with a `loop` object beside the stop step's envelope.
  A step at a row that waits on the operator reads as active to the loop's watchdog and as a live wait to dobby.
  Those rows are Beam-Await, PR-Review and Sampler-Session.
  `status` reports the current phase as a single JSON envelope and, with `--watch`, tails it.
  It prints a line only when the composed activity changes, rather than once per poll;
  a wait's growing elapsed time alone is no change.
  On a terminal `status` renders a human view instead, and `--json` forces the envelope there;
  `--watch --json` is refused.
  `status` also carries a waiting note while a run waits on a verify or a shuttle wait.
  The note names the producer, what it waits on and for how long.
  The envelope carries `run_id`, `progress` and `last_step`.
  `progress` is the main-line position and bounce count over the recipe's producer graph.
  `last_step` is the record `lym shed step` keeps under `.lym`.
  It also carries the build identity (`vcs_revision`, `vcs_modified`) of the `lym` that ran that step.
  `binary_changed` is true when the running `lym` is a different known build.
  `idle_gaps`, an `idle` line each in the human view, names every stretch of the history of five minutes or more in which no step ran.
  Each history entry a producer call writes records the call's start in `started_at` beside its `at`.
  A routed `stuck` reads as `bounced to <row>` in `activity.last`.
  The run directory is named by the worktree slug (`_lym/shed/<slug>/`).
  `self` is an alias that resolves to it.
  `pause` records a `--before` or `--after` condition and refuses bare.
  The refusal names `lym tender pause` for stopping the agents.
  `validate-discussion` runs the same checks Discussion-Write's and Discussion-Burler-Fix's own gates run, standalone.
  It exits 0 on a clean gate and 1 otherwise, with findings in the failure envelope,
  so a writer agent can self-check before handing off.
  It also checks every loom record's history.
  The checks find dropped `Added after Discussion` entries and appended PATTERN bullets.
  It commits nothing.
  A run whose record row is Discussion-Write also gets the citation check.
  It gets the relevant list check too when the list exists;
  a Record-Write run never reads the relevant list.
  `decision add` takes `[<slug>] --by parent|operator --title <t> --decision <d> --rationale <r> [--amends-plan]`.
  It appends one design call made after the Discussion to the decision record.
  The call goes under an `Added after Discussion` heading.
  It re-runs the discussion check, restoring the record on a finding, and commits the record.
  It and `decision replace` refuse every caller once the task's scope is closed, from the recipe's first Code-Review row,
  or once that segment has run, until its Finalize row; a later call on how the run goes on becomes a ruling recorded with `decision rule`,
  and work outside the run becomes a board note in the task's project.
  `decision rule` sends each live agent one notice quoting the ruling.
  At the Describe row, where no agent can change the work any more, it takes only a call with `--no-change`, and sends no notice.
  `decision add` still takes a `bug` entry's record titled `No test seam` or `No bug fixed` that changes nothing else.
  At a Code-Review decision escalation, `lym loom circling continue --in-scope <finding-id>` rules a finding the record already asks for in scope,
  and the next round's fixer takes it.
  `--pattern-entry <id> --pattern-action adds|changes|removes|withdraws` writes the entry's bullet too.
  The bullet goes under `## PATTERN changes`; for `withdraws`, the call strikes it in the same commit.
  `--from <file>` in place of the per-entry flags records a JSON array of such calls in one write and one commit.
  Each live agent gets one notice naming the new headings.
  Webster's Merriam, which reads no record, gets every entry's text inline, and so do Weaver's strands.
  The verb also works on a Record-Write run once Record-Write has committed the record, under these checks:
  the record equals its committed copy;
  it holds every `Added after Discussion` entry its history held;
  and the committed record holds the appended entry afterwards.
  `decision replace` takes `[<slug>] --by parent|operator|arbiter --from <file> --title <t> --base-sha256 <hex>`.
  It writes the file as the record, changing or withdrawing earlier calls and folding added entries, and commits it with a `Lym-Record-Replaced` trailer.
  The dropped-entry check reads the record's history back to the newest replace only.
  It is refused unless the record at HEAD hashes to the base,
  and refuses a file that changes a carry-over block, drops or changes a ruling block, or inserts or rewrites an added entry.
  Before the Discussion approval, and between the plan's approval and the last Weave row, it is refused and `add` records the call.
  `add`, `replace`, `store`, `rule`, the arbiter's ruling writer and the review carry-over writer hold one per-run decision lock.
  `add` and `replace` refresh the board copy of every stored record, a raddle run's included, and `store` makes that copy by hand;
  all three are refused on a raddle run whose filing is done.
  A Sketch's stored record is folded with `lym board upsert --record-file`.
  Each refusal names its way forward by the run's current row.
  `--amends-plan` marks a decision that amends the approved plan.
  The call also appends the title of each entry to the plan amendment record, committed with the entries.
  It is refused on a recipe with no Plan-Write row and for a plan that is not approved.
  It is refused while Discussion-Write is running.
  It refuses a named session that is not an orch on the run's beam chain:
  the orchs above the run's pair, or for a beam's project record the beam's own orch and those above it.
  The operator's own unnamed shell always passes.
  It resumes nothing.
  After the commit it sends one creel line to each live shuttle run of the worktree.
  The line names the record and the heading of each entry.
  The tackler, the arbiter and the caller get no line.
  It reports the strands told under `notified` and any failed notice under `notice_errors`, without failing.
  A Weaver strand gets every entry's text inline too, and the verb records each such notice in Weaver's state.
  A Webster Master session or a Weaver strand of a run that is not running gets no notice and is named under `notice_held_back`.
  `validate-plan` runs the same checks a non-twill Plan-Write run's and Plan-Burler-Fix's own gates run, standalone.
  The exit-code and findings-envelope contract is the same as `validate-discussion`'s.
  It works over the current worktree's plan instead of its discussion.
  `validate-plan --rework` runs the format-only checks over a whole new plan.
  It adds a check that the plan's `first_card` equals the card number the caller was told.
  `validate-plan --lens-review` runs the check a twill-spawned Plan-Write run's own gate runs:
  the flag-less checks plus a check that the plan directory's `lens-review.md` holds a recorded lens review.
  `validate-plan --overlay` runs the flag-less checks over the plan with proposed file contents laid over it in memory.
  The contents are for its existing plan files and come from stdin as one JSON object.
  A fix is thus checked before any file is edited, and no plan file is written.
  `validate-plan --part <name>` runs the check a part writer's own gate runs over the named part's plan.
  The part's external exports are in scope.
  It refuses on a recipe with no Parts-Plan-Write row.
  `validate-parts` runs the check the parts gate runs over the parts file, standalone.
  It has the same exit-code and findings-envelope contract.
  `join-parts` is the chair's one call that joins the parts' plans into the plan directory;
  it runs only from the chair of a running Parts-Plan-Write row,
  so a halted or later run, a part writer, a Plan-Burler-Fix fixer and Webster cannot reach it,
  and it overwrites only the plan directory.
  `validate-description` runs the same checks the `Describe` row's `description` gate runs, standalone.
  It checks `_lym/landing/summary.md`, with the same exit-code and findings-envelope contract,
  from any directory of the worktree or its records sibling.
  `lint-comments [--base <commit>]` runs `internal/commentlint` over the worktree:
  it reports the fixed-column-wrapped breaks and the over-long lines in `//` comment blocks that the working tree creates,
  uncommitted edits and untracked files included.
  It reads the source files of a hub whose language row takes Go's gate extras, and none on any other hub.
  It compares the working tree with HEAD, or with `--base` when given.
  `lint-pattern [--base <commit>]` runs `internal/patternlint` over the worktree:
  it compares the working tree's `PATTERN.md` with HEAD's, or with that of `--base` when given.
  It fails when the overview grew past its headroom line, naming the bytes to cut.
  An overview that stays above the line or shrinks passes,
  and so does the size a merge of the parent since `--base` left, up to the hard cap.
  `lint-tiers [--base <commit>]` runs `internal/tierlint` over the worktree:
  it reports each `_test.go` file the working tree changes that breaks the test tier rule, untracked files included.
  It compares the working tree with HEAD, or with `--base` when given.
  The lints only read git and files.
  `strip-notebooks [--base <commit>]` runs `internal/notebooklint` over the worktree:
  it clears the outputs and execution counts of each `.ipynb` file the working tree changes against HEAD, or against `--base`,
  untracked files included, and never rewrites a notebook the change leaves alone.
  The row verify gate refuses a notebook the branch changed that still holds them.
  The same functions run as the lint steps that a `gate.yaml` gate key lists, such as the template's `card` key.
  They run inside that key's `lym gate test` call.
  `lint-comments` runs from the anchored directory, any directory below it, or anywhere in the records sibling,
  and from each it acts on the same worktree's code checkout.
  `output-paths` prints the output files of the caller's run as absolute paths, by name, from the run's shuttle record.
  An agent asks it right before it writes an output file, from any directory of the worktree,
  so no handoff or note of an agent carries an output path.
  A caller that is no agent of the worktree gets the runs of the row in progress,
  unless it is a strand and a record there does not read.
  `lym loom description-rules` prints the hub's copy of the final-summary spec,
  the format and content rules of a change description, from any worktree of the hub, and arms no run.
  `lym loom call-rules` prints the hub's copy of the run-calls spec the same way:
  the causes of a review escalation, who settles a run-level call, how a call is recorded and what a closed scope takes.
  A review segment's escalation to the run's parent halts the run `awaiting`, the planned hand-off state:
  it behaves like `blocked` for resume.
  It spends no bounce budget, triggers no friction reflection and raises no anomaly.
  A `blocked` or `failed` halt writes a Go halt note and starts no reflection;
  no row of the run runs one either,
  and a dobby reflects over the note once the run's `Land` hands it on.
  The note quotes a producer's own report, such as an agent's stop report, with its line breaks kept,
  in a fence longer than any fence inside it.
  A review segment settles a spent bounce budget by the soft-cap rule.
  The rule reads the judge's per-finding `mechanical` or `design-wrong` fix tags.
  It escalates to the run's parent, also `awaiting`, for a circling design-wrong finding, a stalemate or at the hard cap.
  A stalemate is a review target that the configured number of judged rounds in a row left unchanged.
  A round whose fixer defers a carried MEDIUM or BLOCKING finding it deferred in the round before is a stalemate too,
  escalated below the soft cap with a detail naming each such finding and the fixer's reason.
  It escalates likewise when the rule cannot read its inputs.
  The Bouncer writes a brief and a one-line parent notice into its run directory.
  It returns the notice as `parent_notice`;
  the loom driver relays it to the parent, whose one-shot fork reads the brief and decides.
  The fork settles with `lym loom circling accept|continue [<slug>]`, which records the decision and resumes nothing.
  A late `accept` on a round already accepted, whose run has left it, answers ok with `settled` and records nothing.
  The fork then resumes the run with `lym loom resume`.
  `accept` also settles a run halted at Finalize after its fix reviews ran out of rounds.
  A `continue` past the soft cap runs one more round without spending budget;
  no round at or past the hard cap is continued.
  The arbiter may grant a segment one extra round past its hard cap with `lym loom circling continue --extra-round`,
  once per segment per run.
  For every reader of the cap, the grant raises it to one past the later of the cap and the granted round,
  so the round after the granted one runs even where the granted round was already past the cap.
  A grant carried into a later generation, whose round numbers start afresh, raises the cap by one.
  The grant also admits `--in-scope` at an escalation of any cause.
  Batten does not resume a batten-driven run on such a decision.
  The run is resumed the same way, with `lym loom resume` in the task worktree.
  `Plan-Bouncer` skips its judge only for an exempt generation:
  one whose live cards are all `Prosa` on non-source files.
  The `Weave` row commits the plan directory alongside its run record.
  `commit-records` commits the run's records through fabric and starts the pair's pusher, which pushes them and the task branch.
  The records are the status file, the review round record, friction notes and drive reports.
  The loom driver's end-of-session command runs it after the driver writes its stop report.
  A loom-launched driver runs it at a hand-back, before it parks until `lym loom start` resumes it.
  A tree with nothing to commit succeeds without a commit.
  Friction notes live under `_lym/loom/friction/`.
  Drive reports live under `_lym/shed/<slug>/drive-reports/`.
  Both are committed with the run.
  Every `lym loom start` or `step` commits whatever the friction directory holds along with the seed.
  A task's first one clears the directory first.
  Notes inherited from the fabric it branched from thus never dirty its Preflight.
  Besides the agents' notes, the friction directory holds the Go-written halt notes, which name their anomaly kind.
  It holds the crash-resume notes written at a `run` or `step` entry too.
  `lym webster` refusal notes and the driver's repair records are there as well.
  `lym loom start` writes a handoff voucher before it spawns a driver,
  so a deliberate resume never reads as a crash.
  A tapestry run's tail is:
  `Weave → Drift-Verify → Code-Review → Drift-Recheck → Describe → PR-Review → Finalize`.
  `Code-Review` is the Code-Perch of `Code-Bouncer`, `Code-Burler-Review` and `Code-Burler-Fix`.
  A darn run's tail is:
  `Darn-Write → Drift-Verify → Code-Review → Drift-Recheck → Describe → PR-Review → Finalize`.
  `Drift-Recheck` runs the `DriftVerify` engine again on code committed after `Drift-Verify`'s last check,
  and its Stuck goes through the stop chain to the parent, with no route back to `Drift-Verify`.
  It rules on each loosened check as `Drift-Verify` does, and an uncaused one makes it Stuck the same way.
  The regression rows are `Drift-Baseline`, `Drift-Await`, `Drift-Expect`, `Drift-Verify` and `Drift-Recheck`.
  Each carries the entry gate `drift.enabled` of the hub-wide `drift.yaml`;
  a sampler run's rows also need `drift.scope` set to `full`.
  A hub that fails either gate records each of them skipped and spawns or runs nothing for them.
  `Drift-Baseline` comes before `Parts-Write` in loom and before `Drift-Await` in darn.
  `Drift-Await` comes before `Drift-Expect`.
  `Drift-Expect` comes before `Weave` in loom, before `Darn-Write` in darn and before `Sampler-Session` in sampler.
  `Drift-Baseline` records the scope that `drift.scope` sets, with no agent.
  It reads the setting from config, including a value in a task's `run_settings`.
  Each Drift producer also reads `drift.enabled` at every pass.
  Switching it off, in the hub or in one task's local layer, lets a resume pass a Drift row the run already entered.
  `Weave` runs a guard pass on the `darn-guards` gate key before `Code-Review`.
  `PR-Review` lands the task through a GitHub pull request when the resolver says so.
  The resolver decides from the landing run's `beam.pull_request`,
  which the per-task lookup reads up the board's project chain from the run's entry,
  and from GitHub's rules for the parent branch.
  The row pushes the task branch and opens or finds the pull request.
  A re-entry whose record holds another gated head than the task head leaves that push to the wait, behind its gate.
  A re-entry on a review not ended reads the pull request before it pushes.
  It sets the pull request's title and body from the change description, records it and waits on it.
  When the resolver does not say so, the row passes.
  The wait takes no parent lock.
  `beam.pull_request: review` waits for the operator; `trail` passes, and `Finalize` opens the pull request and merges it at once.
  Inside a tent a `Finalize` that would push the task branch or write a pull request halts the run `blocked`,
  and `lym loom step --until-stop` from a host shell in the task worktree carries it on.
  Under `review` the row keeps one interactive PR-Review session in the task's window, whatever the run's autonomy,
  on `landing.pr_reviewer`'s model and under the publish shell guard.
  The operator works the pull request with its agent, which answers comments and commits fixes.
  The row stops the session at every verdict and around each read that may end the review, and resumes it after;
  a session that ends while the review is open halts the row, and the resume resumes it.
  The wait gates and pushes a commit made in the task worktree through the `pr-review` gate key, never onto a merged pull request.
  It mails a failure to the session once per head;
  a failure it cannot mail, and one in an ended review, halts the row.
  A failure outside the change, such as a file another process held open, is retried with `lym loom pr-continue`.
  That verb also ends the review once a head passes the gate, so it needs the operator's word.
  It reads the pull request at most once a minute and before each gate.
  It ends Done when the pull request is merged or approved at the gated head.
  It also ends Done when `lym loom pr-continue` ends the review on the operator's word.
  The operator runs the verb, or the session or an orch runs it when the operator says so; it refuses any other lym agent session.
  That ending leaves the pull request for `Finalize` to merge on GitHub.
  A commit pushed to the pull request's branch on GitHub by hand, which the task worktree lacks, halts the row.
  A re-entry on a review not ended, with the pull request open, halts on it before any push.
  Any other ending is Stuck.
  A pause that covers the run holds it.
  The driver strand's mark reads `PR #<n>`.
  `Finalize` merges the parent's tip into the task in place with no parent lock held.
  It runs its owner checks before that merge, and again under the lock.
  It resolves a conflict with the conflict session.
  After each merge of the parent it halts a change that adds or changes a file an editor or direnv runs on open, as `internal/autorunfiles` lists them,
  until the operator approves those files as they stand with `lym loom autorun-approve` from a host shell.
  When the anchor is a subdirectory of the worktree root, it also halts a change that adds a path under the `_lym` or `.lym` directory at that root,
  and the way forward is to remove the path from the task branch and then run `lym loom resume`.
  While another live run holds the parent lock, it then gates its lock-free merge with no lock held,
  unless that run's batch gates it or its gate is young enough to take it.
  A failure runs the merge fixer, and a fixer change sends it back to the lock-free merge.
  Unless that gate passed, it then waits up to `landing.batch_wait_min`, with no lock held, for other runs on its parent.
  Those are the runs past their recipe's last review row and at `Finalize` or estimated to reach it within that time.
  It then waits in the parent lock's queue, and the lock's holder gates and lands up to `landing.batch_max` queued runs together.
  A run that joins the queue early in the holder's gate stops that gate,
  and the holder gates again with the run in its batch.
  That holds for the holder's first gate after each take of its batch, within `landing.batch_restart_min` of its start.
  It holds too for each rerun of a batch gate that failed with no failed run.
  Under the lock, a run whose task head and parent head are those that gate passed leads a batch
  only while another run waits, and otherwise runs no gate and lands alone.
  Any other run merges the parent again under the lock, then runs the `finalize` gate key and the merge fixer in finalize mode.
  It lands on the parent with the credit block and releases the lock on every exit.
  It frees the lock while its fixer or fix review works.
  It then runs both passes again and retakes the lock at the front of the queue.
  It merges the parent anew and verifies under the lock before it lands; a tree already verified skips the verify.
  Finalize never reroutes.
  A fixer change over the caps goes to its fix review, which reads only the fixer's commits.
  A rejection hands the findings back to the fixer to fix in place, for up to `landing.finalize_fix_review_rounds` reviews.
  An approval lands the change.
  The last review that does not approve halts for the operator.
  The operator's `lym loom circling accept` lands the change with the open findings in the change description.
  A halt at `Finalize` is handed back to the orch through every driver.
  Its causes are a spent or failed fixer and fix reviews out of rounds.
  The status marks the halt `hand_back`.
  On a loom run, tapestry, arras, darn, pawl or sampler, a fixer's escalate halts with `EscalateStopPrefix` instead.
  It is not marked `hand_back`, and it goes to the arbiter first, reaching the orch only as the arbiter's hand-on.
  `Weave` reroutes to `Plan-Burler-Review` after begin-batch leaves a new plan conflict.
  The plan fixer `lym webster fix-plan` could not clear that conflict.
  `Describe` writes the change description at `_lym/landing/summary.md`, the single source for the landing commit.
  Its `description` gate, `validate-description` and `lym beam describe` refuse each line that matches a `landing.describe_forbidden_terms` pattern.
  The template's patterns name LoomYard's own vocabulary, which a repository's reader never sees;
  a hub whose repository owns those names, as LoomYard's own hub does, sets the key to `[]`.
  A reviewer assistant on `landing.describe_review`'s model checks the description against the diff and the scope.
  Once the description passes that gate, the reviewer is released to read it,
  and the writer's turn end waits for the reviewer's report, at most `landing.describe_review_timeout_min` without a break.
  While a reviewer runs, the writer's run and the reviewer's are each limited to
  `landing.describe_timeout_min` plus `landing.describe_review_timeout_min`.
  The writer gets the findings once and fixes the description; an empty `landing.describe_review` runs no reviewer.
  The landing commit's message and the pull request's body both end in a plain-line credit block.
  Go appends the block while `landing.credit` is on.
  The block is `landing.credit_heading`, then a ` - ` line for `landing.credit_loomyard`.
  Another ` - ` line follows for the `landing.credit_engines` text of each engine that ran a session in the task.
  An empty text adds no line.
  `Finalize` tolerates an already-landed parent and marks the board task `done` after the parent merge.
  Every run transition before that writes the board task's status as `<state> · <producer>`.
  An example is `awaiting · Code-Bouncer`.
  At the implementer row it also shows the run's active implementer, as `running · Weave · Weaver`.
  The run's start write is one of them and names its first row.
  The board README shows where each run stands from these writes; a failed board write only warns.
  Batten writes the same form for its own rows before `Run-Shed`, from its `Worktree-Create` claim on.
  A run with no `Finalize` row ends by closing its entry.
  A motif run makes the entry a Sketch, a note of the built-in type `sketch` that never runs and waits for triage.
  A raddle run ends the entry done in its own Raddle-File, never as a Sketch.
  `Finalize` runs the plan's verify command after a parent merge-in that changed the task tree.
  A failure halts Stuck, with the command's output in the loom verify-output log.
  A pending-verify marker keeps the gate armed across a resume until a verify passes.
  The `landing.fixer` model-spec and `landing.fixer_timeout_min` govern the merge fixer.
  They also govern the fix review session `Finalize` runs over an over-cap fixer change.
  `landing.finalize_fix_attempts` and `landing.finalize_fix_max_lines` are landing keys too.
  `landing.finalize_fix_review_rounds` is a landing key as well.
  `landing.deploy_branches` lists the base branches whose landing runs `landing.deploy`.
  `landing.describe` (the `Describe` row's model), `landing.describe_timeout_min` and the `landing.credit*` keys
  are there too.
  An existing hub takes their template defaults until `lym config reconcile --apply` writes them.
  That run also prunes the retired `landing.co_authored_by`, `landing.trailer_text`
  and `landing.engine_trailers` keys.
  An in-flight run parked past `Webster-Bouncer` is restarted rather than migrated.
  `lym loom status --watch` is this module's registered interactive-handoff exception.
  [PATTERN-cli-cobra](../pattern/PATTERN-cli-cobra.md) defines the exception.
  It self-displays the polled status line, then blocks forever as its own keepalive tail.
  Every fallible step runs pre-flight, on the envelope, and only that tail is exempt from emitting JSON.
  ✅ Implemented.
  loom's config module is `loom.yaml`, which holds what every loom recipe shares.
  It holds the `loom.review.judge` role model-spec
  and the shared `loom.review.reviewer_model` and `loom.review.fixer_model`.
  `loom.review.reviewer_model` and `loom.review.fixer_model` each take one model-spec or a per-round list.
  `loom.review.seed` names the Bouncer seed pass model.
  `motif.discussion.judge`/`loom.code.judge` and `motif.discussion.seed`/`loom.code.seed`
  override the judge and seed per review segment.
  An empty one takes its fallback.
  `loom.code.reviewer_model`/`loom.code.fixer_model` and `motif.discussion.reviewer_model`/`motif.discussion.fixer_model`
  override them per review segment, Code and Discussion.
  `motif.yaml` is the motif recipe's module and holds the Discussion keys, including the `motif.discussion.model` role model-spec.
  `motif.discussion.reviewer_fan`/`loom.code.reviewer_fan` cluster-review Discussion-Review or Code-Review.
  Each names a `lenses.yaml` fan, or lists one per round.
  `motif.discussion.fixer_fan`/`loom.code.fixer_fan` do the same for the fixer, an empty entry running the single fixer.
  `loom.code.reviewer_fan` is open to the local layer, and the other three are closed to it.
  The assistant reviewer sits beside the Discussion-Review or Code-Review chair.
  `motif.discussion.assist_reviewer_model`/`loom.code.assist_reviewer_model` name its model,
  as one model-spec or a per-round list.
  An empty entry runs no assistant that round.
  `motif.discussion.assist_reviewer_fan`/`loom.code.assist_reviewer_fan` name the `lenses.yaml` fan the assistant runs.
  `loom.review.assist_reviewer_timeout_min` is the assistant's run bound,
  capped to end before the chair's own timeout.
  `motif.discussion.timeout_min`/`loom.review.timeout_min` are timeouts,
  and `motif.discussion.interactive` selects the Discussion mode.
  `motif.discussion.advisors` lists the Discussion-Write advisors, one `{name, model}` entry each.
  An empty list runs the lead alone, deciding each question itself.
  `loom.raddle.model` is the raddle agent's model-spec.
  `loom.raddle.auto_approve` files a raddle proposal once its gate passes, with no operator approval.
  The key decides at every `beam.autonomy` level; at `false` the run's parent approves the proposal.
  `motif.discussion.review_ask_parent` has each Discussion-Review round ask the parent orch to review the decision record.
  `motif.discussion.review_parent_timeout_min` sets the minutes from that ask to its deadline,
  capped so the reviewer keeps room to consolidate before `loom.review.timeout_min`; both are open to `run_settings`.
  The parent answers with `lym loom parent-review answer`, and the reviewer waits with `lym loom parent-review await`.
  A round asks when the record is new to the parent or rewritten since its last ask, or to confirm the fixes of its findings.
  The reviewer keeps every parent finding as `origin: parent`, and a gate entry holds the review to each report id.
  `loom.code.review_ask_parent` has every Code-Review round ask the parent orch to review the task's code change,
  once the round's fixer report exists and before its Bouncer judges the round.
  The ask names the round's own review and fixer report, so the parent sees each ruling,
  and the Bouncer's judge waits for the answer and keeps every finding the parent returns.
  A CONVERGED verdict is refused while the parent's report holds findings.
  `loom.code.review_parent_timeout_min` sets the minutes to that ask's deadline,
  capped to end before the judge's own timeout, `shuttle.run_timeout_min`; both are open to `run_settings`.
  `loom.notify_parent_on` lists recipe rows whose start lym mails the parent orch as a `[row reached]` line,
  once each time the run reaches the row and again on a re-call after an escalation's answer or a resumed halt,
  so the parent can brief the row's agent; it is open to `run_settings`.
  `motif.discussion.lenses` names the `lenses.yaml` fan whose lenses the Discussion-Write lead forks itself for.
  Empty turns the forks off, and the key is closed to the local layer.
  `loom.subagent_model` names the model of the fresh subagents
  that Plan, Discussion-Write and darn writers hand lookups to.
  `loom.review.circling_checkpoint` and `loom.review.max_bounces` are review budget keys too.
  `loom.review.stalemate_rounds` is the number of unchanged review rounds in a row that escalate a stalemate;
  0 turns off that unchanged-rounds check only:
  a carried finding the fixer defers again still escalates as a stalemate.
  `loom.review.amend_max_bounces` is the amendment allowance
  a review segment re-entered over a changed subject runs under.
  The per-perch `motif.discussion.max_bounces`/`loom.code.max_bounces` take `loom.review.max_bounces` when null.
  A value of 0 runs no review round.
  `loom.review.hard_max_bounces` and the per-perch `motif.discussion.hard_max_bounces`/`loom.code.hard_max_bounces`
  are the hard caps.
  A per-perch 0 takes `loom.review.hard_max_bounces`, and a hard cap below its perch's budget is refused at load.
  `motif.discussion.auto_accept`/`loom.code.auto_accept` make a perch accept a harvested round at a spent budget.
  The perch then skips the soft-cap rule.
  A round with an open BLOCKING finding escalates instead of being accepted, unless its Bouncer row sets `blocking_escalates: false`,
  and the arbiter settles it by its budget rules or hands it on to the run's parent.
  A verifier pass first checks each such finding the fixer reported fixed against the fix commits, and closes the ones it confirms.
  `arras.yaml` is the arras recipe's module, per-worktree, and holds the plan perch's own keys.
  Those are the `arras.plan.model` model-spec, `arras.plan.timeout_min`, `arras.implementer`
  and `arras.plan.lenses`.
  They also include `arras.plan.reviewer_model`/`arras.plan.fixer_model`
  and `arras.plan.reviewer_fan`/`arras.plan.fixer_fan`.
  `arras.plan.assist_reviewer_model`/`arras.plan.assist_reviewer_fan`
  and `arras.plan.judge`/`arras.plan.seed` are plan keys too.
  So are `arras.plan.max_bounces`, `arras.plan.hard_max_bounces` and `arras.plan.auto_accept`.
  An unset model list, judge or seed, a null budget and a hard cap of 0 take `loom.yaml`'s value.
  Both modules exist and reconcile via `lym config reconcile --apply`.
  The bare verb is a dry run that only reports added and removed keys and writes nothing.
  Reconcile drops the retired `merge_*` perch keys and `rework`.
  It also drops `alignment_pr_approve`, `alignment`, `alignment_timeout_min` and `skip_alignment`.
  `parent_review_wait_min` is dropped too.
  The driver, tackler and arbiter keys live in `shed.yaml` alone.
  A loom recipe that needs other values sets them in its profile block's `shed` object.
  That object lands in the pair's local `shed.yaml` layer like any run setting.
  The reviewer and fixer model keys and `loom.review.timeout_min` are the review segments' own models and timeout.
  They live here rather than in the recipe because the recipe is embedded in the binary,
  and a recipe-literal model would be untunable without a rebuild.
  The Discussion producer is a seat table run on `MultiLLMProducer`.
  `internal/loomengine`'s `DiscussionTable` builds it in Go.
  `DiscussionTable` lives in `discussiontable.go`.
  Its prompt is `contracts/stencils/loom/loom-template-discussion.md`.
  The prompt ships as an embedded default in the top-level `contracts/stencils` package.
  It is read at call time from the hub's stencils directory.
  The producer runs in one of two modes, selected by `motif.discussion.interactive`.
  Interactive mode, set by the key, lets an operator interview the agent from its pane.
  Autonomous mode, the default, has the agent self-judge every answer.
  Both prompt renderings ship in the same stencil, selected by the `{{.mode_rules}}` marker.
  Two independent axes shape the table, both set in `motif.yaml`.
  The first is the advisors.
  With `motif.discussion.advisors` empty, the default, the lead works alone:
  it interviews and writes the same two files, deciding each question itself.
  With one `{name, model}` entry per advisor, the lead is a chair.
  The advisors study the task, the board, the code and PATTERN in parallel.
  Each advisor is a seat named by its entry, and it answers the chair over the session message channel.
  It writes a notes file `advisor-<name>.md` beside the discussion files.
  The second is the lens forks.
  With `motif.discussion.lenses` naming a `lenses.yaml` fan, the lead settles its design and writes and self-checks the record.
  It then forks itself once per lens of that fan, takes the forks' findings in and finalises.
  The forks review the record their inherited context holds, without reading it again.
  Only the lead forks, never an advisor.
  Both axes together are valid: advisors with the lead's lens forks.
  The lead's session may spawn fork subagents when `motif.discussion.lenses` is set.
  The lead opens with `contracts/stencils/loom/loom-template-discussion-chair.md`.
  That stencil includes the discussion stencil whole and adds the advisors section.
  The section also covers a lead with no advisors, so a table without advisors runs the lead alone.
  Each advisor opens with `contracts/stencils/loom/loom-template-discussion-advisor.md`.
  The row keeps its name, gates and routing whatever the two keys hold.
  The Planner producer is built the same way.
  Its prompt is `contracts/stencils/loom/loom-template-plan.md`.
  `internal/loomengine`'s `prompt.go` and `plan.go` compose it.
  With `arras.plan.lenses` naming a `lenses.yaml` fan, the plan writer explores.
  It has one fork (fork0) write and self-check the plan.
  The writer then reads the plan in full and self-checks it.
  It forks itself once per lens of that fan and judges each finding as a critical fixer.
  It records each disposition in `lens-review.md`.
  Every lens fan's writer saves each fork's final message verbatim in a lens report, `<record stem>.lens-<lens>.md`.
  The report sits beside the file its lens review is recorded in.
  `contracts/specs/twill-lens-report-spec.md` pins its format, so an audit reads every report from the run records.
  The plan writer runs `validate-plan --lens-review` as its last self-check.
  Its gate refuses Done until `lens-review.md` holds the lens review.
  The row keeps its name, `gates` key and routing;
  a fork-authorized run's plan gate also requires the lens review.
  With `arras.plan.lenses` empty, the plan writer writes the plan alone with no forks.
  The key is open to the local layer, so a run profile or a task's `run_settings` can name another fan or turn the forks off.
  Plan has no advisor key.
  With `arras.plan.split` true, the plan is written in two steps by the `Parts-Write` and `Parts-Plan-Write` rows.
  They sit between `Drift-Baseline` and `Plan-Write`.
  Each carries the entry gate `arras.plan.split`, and `Plan-Write` carries `arras.plan.split != true`.
  With the flag off, both new rows are recorded skipped and `Plan-Write` runs as before;
  with it on, `Parts-Plan-Write`'s Done enters `Plan-Write`, whose gate skips it to `Plan-Bouncer`.
  `Parts-Write` splits the task into parts with contracts in `_lym/parts/parts.md`, guarded by the `parts` gate.
  `Parts-Plan-Write` runs one writer seat per part, each guarded by the `plan-part` gate of its `part_gates` key.
  It also runs a chair that joins their cards into the plan through `lym loom join-parts`, guarded by the `plan` gate.
  Neither row carries `on_stuck`.
  Each reads the flag when the run enters it, so the flag is meant to be set before a run starts.
  See the `internal/loomengine` and `internal/loomcli` package documentation.
- **shed** — the generic outer phase-FSM under `loom` and its `hardener` recipe (`internal/shedengine`).
  It is a Go engine that walks one flat, ordered producer list with no predefined slots.
  It honors resume, crash-recovery and pause uniformly at producer granularity.
  The shipped engine adapters live in one package, `internal/shedadapters`.
  The package also holds their shared context and archive helpers.
  They are the `Webster` adapter, the Burler review row and fix row producers and `MultiLLMProducer` over `seatengine`.
  The Bouncer, the generic review-gate producer, is not a wrapper over an engine.
  The engine itself has no `lym shed` verb.
  A product's own CLI constructs a `Shed` with its own producer list and calls `Run`.
  A bare verb would be a command with no list to walk; the `lym shed` subtree below arms named recipes.
  The skeleton (the loop, the status file, the `ShedProducer` interface) is ✅ **implemented**.
  So are the engine adapters.
  `internal/testkit/shedcheckkit` is the structural checker over an assembled producer list.
  A `go test` invariant enforces it over loom's own list; no production code calls it.
  Its package documentation lists the finding kinds it reports.
  The Shed recipe group's engine registry is ✅ **implemented** as `internal/shedrecipe`.
  Its `registry` map literal declares every engine name a recipe row may use.
  The recipe file format and the loader/builder are `internal/shedbuild`.
  Loom's own recipe is `contracts/recipes/tapestry-recipe.yaml`.
  `internal/loomrecipe` assembles it into the `*shedengine.Shed` that `internal/loomcli` runs.
  The generic verb set is ✅ **implemented** as `internal/shedverbs`.
  It holds the `run`/`step`/`status`/`pause` cobra bodies every arming module builds its own subtree from.
  It owns no path of its own and derives nothing.
  The named-recipe `lym shed` subtree is ✅ **implemented** as `internal/shedcli`.
  It arms `tapestry`, `darn` or `batten` by run-id rather than by an explicit recipe name.
  Each verb, `lym shed run|step|status|pause [<run-id>]`, defaults to run-id `self`.
  It reads the addressed run's own `seed.json` and looks its `recipe` field up in the table.
  `lym shed seed <run-id> --recipe <name> [--driver <name>] [--param k=v]` writes that first seed.
  The driver defaults to `llm` for a recipe that has a bootstrap verb, and to `go` for one that does not.
  Tapestry and darn have a bootstrap verb, and their unseeded `start` records `llm` too; batten has none.
  The seed verb refuses fabric's own checkouts, the Board checkout and a pair's other side, where no run is ever driven.
  It also refuses a recipe's seed wherever that recipe's own verbs would refuse to drive it:
  a batten seed anywhere but the hub's prime worktree.
  The generic `step` envelope printed on stdout names the durable `trace_file` the invocation wrote.
  It also names the `envelope_path` of the full envelope.
  The full envelope holds the run's `friction_dir` and `scratch_dir`.
  It also holds the `friction` key when non-empty, which every loom step reports as `skipped`,
  since no run reflects its friction notes itself: a dobby reflects over the notes several runs handed on.
  `status` names `trace_dir`, and fabric writes every recorded mutation to that trace.
  The driver stencil is `contracts/stencils/shed/shed-template-driver.md`.
  It launches a session that drives any seeded run recipe-blind.
  The session drives through one background job, `lym shed step <run-id> --until-stop`.
  The job's envelope at a stop is the only thing the session reads.
  At an `error` or `interrupted` stop the driver spawns exactly one fork of itself.
  The fork reads the traces and the repair guide.
  The guide is `contracts/stencils/shed/shed-template-driver-guide.md`, deployed beside the stencils.
  It writes the stop report and repair records, and it returns one action for the driver to run.
  An orchestrator session forks one driver loop per run.
  A message asking for a stop at a point becomes `lym shed pause <run-id> --before|--after <producer>`.
  At a stop it cannot settle, the driver runs `lym loom arbiter`.
  That verb spawns a cold arbiter agent and returns a verdict the driver applies or hands on.
  While the task worktree exists, the arbiter may make one fix of its own, committed on the task branch.
  A resume after its commits names a goto, so the run's own rows check the fix.
  A tackler's own hand-back reaches the arbiter before the run's parent.
  The arbiter takes the tackler's recommended option, or its own, where the call stays within the entry's goal and record.
  It then records the call with `lym loom decision add --by arbiter` and resumes the run.
  Otherwise it hands the stop on, and the parent's question ends with the tackler's.
  The driver re-launches the loop once after a deployed `lym`.
  A loom-launched driver parks at a hand-back until `lym loom start` resumes it.
  `internal/shedrun` is the sole builder of the run-directory paths under the `shed` segment.
  The segment is `_lym/shed/<run-id>/` durable and `.lym/shed/<run-id>/` ephemeral.
  It also declares the run-id vocabulary, including the default literal `self`, and the `seed.json` contract:
  the closed `recipe`/`driver` vocabularies and the sole `ReadSeed`/`WriteSeed`/`List` reader-writer.
  See [PATTERN-shed-driver](../pattern/PATTERN-shed-driver.md).
  See the package documentation of each `internal/shed*` package and of `internal/loomrecipe`,
  and [the recipe format](../contracts/specs/shed-recipe-spec.md).
- **burler** — one review+fix round (`internal/burlerengine` and `internal/burlercli`).
  It runs two fresh sessions, a reviewer and then a fixer, with no self-grading, over the shuttle file contract.
  Each is the unnamed lead of its own one-seat table on the seats engine, in strands `burler-review` and `burler-fix`.
  Each review perch's fan key turns the lens fan on for it, and its fix fan key turns on the twill fixer.
  Both are per round and off by default.
  The keys are `motif.discussion.reviewer_fan` and `loom.code.reviewer_fan`.
  The third is `arras.plan.reviewer_fan`.
  Their partners are `motif.discussion.fixer_fan`, `loom.code.fixer_fan` and `arras.plan.fixer_fan`, and the last pair serves a darn run's Code-Review too.
  The `motif.discussion.assist_reviewer_fan`, `loom.code.assist_reviewer_fan` and `arras.plan.assist_reviewer_fan` keys name the fan that perch's assistant reviewer runs.
  The forks of a code perch reach the diff through read-only git.
  The `lenses.fans.review-code` and `lenses.fans.fix-code` fans carry lenses for a committed diff.
  The reviewer writes the review, Go accepts it and records its digest, and only then does a fixer start.
  The fixer validates and fixes the findings.
  It disputes a finding only with evidence that its premise is false or that every fix makes the target worse.
  It fixes a real finding with its own change when the proposed one is wrong.
  A round is profile-driven: `{overlay, source}` fix-scope, tool-use and `language-skills`.
  A code round's seats load the hub's `language.yaml` skills after their own.
  Each review segment's `<module>.<segment>.reviewer_model` and `<module>.<segment>.fixer_model` keys
  pick each seat's model per round.
  They fall back to `loom.review.reviewer_model` and `loom.review.fixer_model`.
  Cluster review fans the reviewer out into N fork-subagent reviewers by naming a fan (`cluster-fan`) from `lenses.yaml`.
  It is never on by default.
  The verdict parse of the frontmatter is strict.
  `lym burler run` is the debug CLI.
  `lym burler validate-review <review-file>` is the read-only review-gate self-check. ✅ Implemented.
  See the `internal/burlerengine` package documentation.
- **hardener** — the `hardener` loom recipe, an autonomous behaviour-review campaign.
  It *runs* a live-substrate module on the substrate `hardener.substrate` names, throwaway lym sandbox hubs by default, round after round,
  through the Bouncer, the `burler` review row and a fix row gated by a Go-run live gate, and lands the fixes through Finalize.
  The Bouncer's seed pass reads the modules and writes the campaign's charter, so a task needs only the modules and an optional focus.
  On the `lym-hub` substrate, `lym harden sandbox new` builds the sandbox hubs, two-repository or, with `--single-repo`, one-repository.
  See the `internal/hardenshed` package documentation, which also holds the campaign's method.
- **batten** — drives one task worktree's whole lifecycle as a single Shed run from the hub's prime worktree.
  The lifecycle is to create the worktree, seed the child's own inner run from the Board task's own `recipe`,
  run it to a terminal state, land it into the prime, and tear down.
  The `recipe` is one of `tapestry`, `arras`, `motif`, `raddle`, `darn` and `sampler`.
  An empty `recipe` means `board.default_recipe`.
  `tapestry` runs the `Motif` block and then the `Arras` block.
  `arras` is for a child whose entry holds a stored decision record, such as a part raddle files: it runs tapestry's rows after Discussion.
  `motif` is for a Discussion-only child that lands no code.
  `raddle` is for a child that files a Sketch's split on the board, each part under `arras` or `darn`.
  `darn` is for a darn child, and `sampler` for a sampler child.
  Once the child's run is done, the `Close-Window` row runs `batten.close_window_command`, by default `lym reed detach` on the task worktree,
  so the task window closes while `Land` still runs.
  A run at `Close-Window` or a later row opens no window again while `batten.close_window` is on.
  No `Close-IDE` row exists, since VS Code's command line offers no way to close a window.
  A run's place under `beam.max_runs` frees when its board entry ends, so the next start does not wait for a window to close.
  `Land` first copies the child's friction notes into the hub friction directory under the Bolt checkout's `.lym`,
  when the task's `loom.friction.model` is set; a failed copy only warns.
  A dobby reflects over the notes there once enough runs have handed theirs on, as the dobby section says.
  The code is `internal/battenshed`, `internal/battenrecipe` and `internal/battencli`.
  Its verbs are `lym batten run|step|status|pause|goto|cancel <run-id>` and `lym batten cleanup [--apply]`.
  `lym batten lock list|release` lists and releases the hub's parent locks.
  `lym batten cancel <slug> [--remove]` ends a run for good from the prime, whatever its state.
  It leaves the task's claim `draft` and keeps batten's record with the cancel's finish, state `cancelled`.
  `--remove` also removes its pair and task branches and deletes the record.
  On a beam it also clears the project's beam flag, ending the beam's life and leaving a plain project with its members.
  The hidden `lym batten overview` is the pane process of the `runs` strand of the prime and of each beam.
  `lym beam start` ensures it, in the beam's window named `beam: prime` or `<handle>: beam: <slug>`.
  A pawl run's `lym loom start` first puts a `loom-status` strand in an overview window, the session's first.
  Ensuring the `runs` strand adds it beside that strand.
  A failure to add, replace or record it is a warning on the bring-up report, never a stop.
  It draws the dobby of its own worktree first, alive or not, as the lines `lym beam status` prints.
  It draws each run it drives once, with its state, stage, time in stage and last pass.
  Under a run whose child stands at the implementer row it draws how many batches are done and left,
  with the tokens they used, then each batch with its state, time, card count, tokens and cards,
  and under it each agent that worked on it with its state, time and tokens.
  It draws each released task it has not started with what the task waits on.
  The stage cell carries the stage's entry number, such as `8. Land`.
  A child stage under Run-Shed carries one like `6.5 Plan-Write`.
  A run a live pause covers shows `paused <minutes>` in its state cell.
  Below the dobby come the hub's Claude accounts registered on the machine, each by its letters and number with its windows' use, reset, reading age and forecast, an absent window, a stale reading and a block named; below them the orch lines of the worktree's own orch and of every beam below it.
  The prime's window shows every orch.
  It reads files, taking the dobby's and each driver's lock for an instant to learn whether it is held.
  `lym batten cleanup` is a dry run unless given `--apply`.
  It removes each done run's records run directory with a records commit and a spawned push.
  It also empties that run's scratch beside its lock files, and any orphan scratch older than a day.
  A done motif run is also cleared by `lym beam create` and by the start of a raddle run under its slug.
  The parent worktree's dobby removes any done run itself, with its task branch.
  It does so once its landing is counted, its notice decided, no `[run watch]` line of it is owed and its `beam.run_watch` has been read.
  A run is one pass after another.
  The dobby that drives the run runs each pass inside its own process, one goroutine per pass.
  A pass carries a network gate of its own on its context, set before its start's owner check.
  Under that gate a pause holds the pass's board pulls and writes, its records push, catch-up and verdict fetches.
  It also holds the Land row's pull, a review's default-branch fetch and the bench pairs' archive pushes at teardown.
  It holds the origin reconcile of a run whose pair is gone too.
  It marks them in flight under its run's slug.
  The dobby's own loop carries none and stays ungated.
  `lym batten run <slug>` runs one pass by hand, in a process of its own, and exits.
  A hand pass makes sure that dobby is live once it is over.
  `lym beam land <slug>` starts no pass:
  it writes a land request into the beam worktree's `.lym/beam/` directory from anywhere in the hub.
  The beam's pawl run consumes the request at Beam-Await.
  `Worktree-Create` forks a task's pair from its beam, whichever worktree started the run.
  The beam is the nearest open beam up the task's board project chain.
  A task outside any beam forks from the prime.
  A beam member's start checks no tracked dirt of the prime, since its pair forks from the beam's last commit.
  A beam whose pair is absent here or whose own landing holds it stops the create.
  The stop is a precondition naming the way forward.
  A beam project runs the same way, its pair forked unmarked at the anchor its seed records.
  A member's beam is read again once its pair is made.
  If that beam's run holds its entry, the row removes the member's pair and refuses.
  The refusal names the member's cancel and the board move off the beam.
  `lym batten run` drives its own run through the same driver body in-process, over the loop `step --until-stop` runs.
  An unexpected stop meets the driver's rule table.
  A stop no rule settles meets a cold tackler agent in the prime's reed session, before it is handed to the orch.
  `batten.tackler`, `batten.tackler_timeout_min` and `batten.tackler_max_spawns` set the tackler.
  They override `shed.yaml`'s keys of the same names.
  A stop the tackler escalates meets the arbiter next, wired in batten's driver after the tackler.
  `batten.arbiter`, `batten.arbiter_timeout_min` and `batten.arbiter_max_spawns` set the arbiter.
  They override `shed.yaml`'s keys of the same names.
  The arbiter's goto is held to the halted row.
  The process holds the run's driver lock for its life, so a second `lym batten run` for the slug is refused.
  The `Command` rows `Open-Window`, `Seed-IDE` and `Open-IDE` sit between `Seed-Child` and `Run-Shed`.
  Each runs one shell command through `internal/shedadapters`' `Command` producer.
  Each runs only when its entry gate's `batten.yaml` setting is on, and a task's `run_settings` may set that setting.
  `Open-Window` (`batten.open_window`, on by default, command `batten.open_window_command`) opens one desktop terminal window.
  The window opens on the task worktree through `lym reed window`.
  A root-driven beam's own run opens none, at the row or at a resume, whatever `batten.open_window` holds;
  `lym reed window` and `lym reed attach` still open one there.
  The window is titled with the task's console title, `<T#> [<hub shortname>:<P#>] <slug>`, through the command's `{title}` placeholder.
  A part the hub or board does not give is left out.
  `Seed-IDE` (`batten.seed_ide`, on, command `batten.seed_ide_command`) runs `lym ide seed`.
  `lym ide seed` writes the task worktree's VS Code title, colours and `.vscode/` config and the user's key bindings.
  `lym ide spawn` writes the same.
  `Open-IDE` (`batten.open_ide`, off, command `batten.open_ide_command`) runs `lym ide open`, which opens VS Code on it.
  After the window opens, `lym reed window`, `lym ide spawn` and `lym ide open` each wait `desktop.window_wait_ms`.
  They then run the machine's `desktop.window_command`.
  Under placement, the placement child runs `desktop.window_command` with no wait.
  It does so only for a window it did not move, and never when it is ended by SIGTERM.
  Placement opens the window straight on its target desktop and puts it into a free tile of the tiling the operator set there in KWin.
  It never builds, splits or changes a tiling and never creates a desktop:
  a full desktop passes the window on to the next, and with every desktop from there on full the window goes untiled onto the last one.
  A closed window's tile stays free for the next window.
  An example is a script that snaps the new window into the desktop's tiling.
  Both are machine keys, set per machine with `lym config desktop --layer machine --set <key>=<value>` from the prime.
  With the command empty, the default, nothing runs.
  A command key is read from the template and the board default layer only.
  `lym config batten --layer default --set <key>=<value>` from the prime changes one.
  A different value in the task worktree's own layers is ignored with a warning.
  A failed command only warns, and the row passes on.
  The Board task's `recipe` must be one that the task worktree's `lym loom start` bootstraps, such as `tapestry`, `arras` or `darn`, or empty.
  `Run-Shed` starts `lym loom start` inside the task worktree,
  so `Seed-Child` refuses any other registered recipe before writing a seed.
  That avoids committing a seed the child's own bootstrap would refuse.
  `Seed-Child` halts `blocked` with a named `stuck_reason`, not a hard failure, for each refusal `WriteSeed` can make.
  A refusal is an unknown recipe, a recipe the task worktree cannot bootstrap, or a disagreeing pre-existing child seed.
  A disagreeing seed surfaces as `shedrun.ErrDisagreeingSeed` or `battenshed.ErrDisagreeingChildSeed`.
  All get the same business-judgment treatment, since none is a path-resolution or write failure.
  `Worktree-Create` is idempotent against its own post-condition.
  The post-condition is the whole pair fabric's `Add` builds, not merely the task worktree directory.
  A process killed inside `Add`'s multi-step sequence never runs `Add`'s in-process rollback,
  so a bare directory check would pass after the sequence's first step alone.
  The row instead checks that the pair is fully materialised before reporting done:
  the task worktree's sibling exists, its junctions are wired,
  and its origin record names the parent branch `Seed-Child` passes to the child's bootstrap.
  A worktree present but not yet complete halts `blocked`, naming a manual cleanup from prime.
  It does not silently skip the create.
  The cleanup is `lym fabric remove --force <slug>`, which removes whatever part of the pair `Add` reached.
  It deletes the local task branch itself when its work is pushed or landed.
  A create refused on a leftover branch halts `blocked` with batten's own remedy.
  A torn-down pair keeps its task branch on the remote, and locally too unless `remove` proved its work pushed or landed.
  The remedy is to delete the branch locally and on the remote, and any orphaned sibling branch, then resume.
  It is never fabric's `lym fabric checkout`, which from prime switches prime's own pair onto the task's branches.
  A child that is `awaiting`, a review segment's escalation, is watched, not failed.
  Settle the escalation with `lym loom circling accept` or `continue`.
  Then run `lym loom resume` in the task worktree.
  `accept` also settles a run halted at Finalize after its fix reviews ran out of rounds.
  A done child's driver is waited for, up to `driver_exit_grace_s`, before teardown.
  `Land` runs between `Run-Shed` and `Worktree-Teardown`, once the child run is done, under a hub-level land lock.
  A child that landed no code only has the done entries pruned off the board, with no pull, deploy or notice.
  Such a child is one whose status history holds no finished `Finalize`, such as a motif run.
  Otherwise `Land` pulls the prime when the child's parent branch is the prime's branch.
  It waits up to 10 min for the prime's tracked files to be clean.
  Before a deploy it asks the prime's landing pusher to push at once,
  and waits up to 10 min for origin's parent branch to hold the landed tip.
  A tip still missing then halts `Land`.
  A deploy that fails while origin still lacks the tip runs once more after the push.
  It runs the hub-wide `landing.deploy` command in the prime when that parent branch is in `landing.deploy_branches`.
  It prunes the done entries off the board.
  It notices the orch only when the pull's records side stopped, the one notice of a successful landing.
  A failed `Land` step halts batten `blocked` at `Land` with the pair intact and one failure notice per episode.
  A `lym batten pause` seen while `Land` waits does the same with no notice.
  The way back is `lym batten goto <slug> --to Land`, and then `lym batten run <slug>`.
  Batten does not notice the orch of a done child.
  The `Worktree-Teardown` row notifies only on a failure, and the `Land` row also notifies every landing.
  The `Open-Window`, `Seed-IDE` and `Open-IDE` rows own the terminal window and VS Code; `Run-Shed` opens neither.
  VS Code opens only when `batten.open_ide` is on or the operator runs `lym ide`.
  A run resumed past `Open-Window` runs that command again when no client is attached to the pair's reed session.
  The re-run needs `batten.open_window` on, and a resume with a client attached opens none.
  A run at `Close-Window` or a later row opens none while `batten.close_window` is on.
  That window closes when the run's session ends or its worktree is removed.
  It closes at once when the attach exits 0, which includes an operator detach and an ended pair session.
  After any other exit it closes as soon as the worktree is gone within thirty seconds;
  otherwise it stays open as a shell.
  A child that halts (`blocked`, `failed`, `paused`) makes `Run-Shed` wait, budget-exempt and without a time limit.
  Batten never resumes a halted child.
  The operator resumes the child from inside the task worktree with `lym loom resume`, and the watch carries on.
  The watch warns once per halt episode.
  Batten logs the reason and writes it to the row's stuck-reason file.
  The reason names `lym loom start` too when no driver can be woken.
  `lym batten status` does not show the reason while the child is halted.
  `lym batten pause <slug>` stops the wait within one check.
  If a halted or awaiting child's reed state holds a dead driver strand, batten revives the pair's strands.
  It revives them through reed resume, once per halt episode per batten process.
  That brings the parked driver back with its own session and leaves the run halted and the park marker in place,
  so a later `lym loom resume` wakes that driver.
  A retiring strand is left to `lym loom start`.
  `Run-Shed` spawns the child's bootstrap while the task worktree has no status file.
  It spawns it again while that status is `running` and its spawn was not confirmed by this batten process.
  The confirmation marker holds the pid of the process that wrote it, so a restarted batten spawns the bootstrap again.
  A bootstrap that failed or was killed after seeding is thus retried on resume.
  It is not watched as running for the whole budget.
  A running child with a live or retiring driver strand in its reed state, or a held run lock, is adopted instead.
  Batten records the confirmation for itself and spawns nothing.
  The bootstrap itself launches no driver beside a live driver strand, a held run lock or a held driver lock.
  A live Go driver that holds neither lock yet may get a second driver process started beside it,
  and the one that loses the driver lock exits.
  `Worktree-Teardown` is idempotent against its own post-condition.
  Re-entered after its removal already succeeded, it finds the pair gone and reports done.
  That happens when a process is killed before the transition persists.
  The post-condition is the pair's, not the task worktree's alone:
  fabric removes the task worktree before its sibling,
  so a removal interrupted between the two halves leaves the sibling and both branches behind.
  Re-entered there, the row halts `blocked`, naming the leftover and `lym fabric prune --apply` as the remedy.
  It never reports done over the debris.
  Teardown first tags the tip of the pair's other-side branch `archive/<slug>/<tip>` and deletes that branch locally.
  A detached child then pushes the tag to its remote.
  The run's committed records thus stay reachable after the branch is gone.
  That child also deletes the branch on the remote.
  With `fabric.origin_archive_tag_retention_days` on, origin deletes a records store's archive tag once it is past that retention,
  and a machine's records store drops its copy at a later compaction.
  The task branch stays on the remote, and locally unless `remove` proved its work pushed or landed.
  A re-entered row whose worktrees are already gone finishes that deletion.
  It does not report done over a surviving copy.
  A surviving copy would make a later create of the slug refuse its push.
  A failed remote deletion halts the row `blocked`.
  `lym batten run <slug>` retries it on any machine that owns the run once the remote is reachable.
  That works because a resume at this row whose task worktree is gone runs no origin reconcile.
  It judges the owner on the local board alone.
  A failed archive push halts the row the same way before anything is removed, and its reason names the resume.
  Teardown is one row that sequences session shutdown before worktree removal, and it never forces.
  Anything an agent left uncommitted or untracked in the child blocks the row after the session is already down.
  A build artefact or a note is an example.
  Fabric's own refusal is the `stuck_reason`.
  The operator cleans the child and re-steps, never with `--force`.
  An uncommitted change in the pair's sibling, where the run records live, instead names batten's own recovery.
  The recovery is `lym loom commit-records` in the task worktree, then resuming the batten run.
  Should the resumed teardown refuse again, the leftover is not a run record.
  The reason then names committing or removing it by hand.
  Uncommitted content in the task worktree itself keeps fabric's refusal, and neither case is ever forced with `--force`.
  A fresh pair's records branch starts without its parent's `_lym/shed/` run records.
  Fabric's `add` drops them in the pair's first records commit,
  so a child never sees prime's batten records or any other run's.
  `Worktree-Create` and `Worktree-Teardown` wait for a prime lock another run holds, polling every 2 s for up to 10 min.
  They halt `blocked` only once that wait runs out.
  `Worktree-Create` holds it only while fabric's `add` reads the fork point and writes the hub's worktree registry.
  It never holds it over the board claim, the config reconcile or the pair's push,
  and it holds it over origin's probes only for the time they still need once the pre-flight reads are done,
  so runs started together create their pairs side by side.
  `step` drives exactly one producer forward from the run's persisted current producer, seeding a fresh run first when none is persisted yet.
  `lym loom step` is the single-producer primitive of the same shape over a run that is already seeded.
  `run` and `step` carry `--driver` and `--child-driver`.
  `--driver` is batten's own and `go`-only: batten has no bootstrap verb, so `llm` is refused by name.
  `--child-driver` is the driver the task worktree's own inner run uses, `llm` or `go`; unset, it is `shed.driver_kind`, `go` by default.
  `--driver` is recorded into the run's write-once seed at first seeding, and `--child-driver` only when typed.
  An explicitly typed flag that disagrees with an already-seeded run is refused rather than silently dropped.
  `Run-Shed` checks its child once per call, and a call that ends nothing yields instead of waiting.
  Its memory between calls rides in a per-run record, and the scheduling dobby runs the next pass.
  A pass returns a verdict only for a state change, an arm event, a pause or a failed status stat, each a budget-exempt `Stuck` that is its own history entry.
  Anything costing a process or a multiplexer round trip runs at most once per `notice_probe_s` (30 s).
  A running child is checked without a time limit; `lym batten pause`, honoured at the next pass, cancellation and the scheduling dobby's run notices bound it.
  The history writes of those returns rewrite the run's durable `status.json` without committing it.
  The status commit skips a transition it has already committed, so the write stays uncommitted.
  So prime's own pair carries an uncommitted change at `_lym/shed/<slug>/status.json` while a watch goes between them.
  The scheduling dobby keeps the episode keys of the run notices it sent in `_lym/shed/<slug>/notice-episode`.
  The next status commit carries that file, which avoids one identical commit per bounce.
  Its operator-visible consequence is that `lym fabric checkout` refuses hub-wide while a batten run is watching.
  Checkout requires a clean pair.
  `status` bounds the history it reports to the most recent entries.
  It reports the true `history_length` and a `history_truncated` flag alongside.
  The history grows only on a state change, a pause or a failed status stat.
  `status` also surfaces the blocked run's own producer-supplied `stuck_reason`.
  It is kept for the `Run-Shed` block through the budget arm, whose persisted `error` stays the fixed budget literal;
  the other rows carry no `on_stuck`, so their own reason is the persisted `error`.
  It also surfaces the teardown row's `abandonedSession`, recorded by the producer rather than only returned,
  so a `step`-driven lifecycle reports it as well as a `run`-driven one.
  ✅ Implemented. See the `internal/battenshed` and `internal/battenrecipe` package documentation.

The cross-OS spawn primitive **proc** and the generic outer phase-FSM **shed** are internal (non-CLI) layers.
Proc is the base of the stack; shed is the generic engine `loom` configures rather than a stack layer of its own.
See the [Execution stack](#execution-stack-orchestration-layers) section below for how proc / reed / shuttle fit together.

The user-facing modules sit on a thin layer of shared infrastructure, defined in [shared-libs/README.md](shared-libs/README.md).
`internal/pattern` is the leaf that inlines the `PATTERN.md` overview into the prompts of the agents that design, plan, edit or judge.
It reads the overview at the worktree's anchor, and at the worktree root for a repository that has not moved it there yet.
A repository that keeps its rules out of git holds them as heddle entries aimed at `pattern-file` instead,
which render into a git-excluded `PATTERN.local.md` at the anchor.
With both there, both are inlined, and the committed text wins for an entry both hold.
`lym heddle import-pattern` copies a committed PATTERN into heddle.
The roles are listed in its own doc, and it also ships a format checker for `PATTERN.md`.
`internal/friction` is the leaf that returns the role-appropriate friction-note directive.
The directive is injected into the agent prompts when Tier 2 is enabled.
`internal/friction` composes the note path with its own non-clobbering `NotePath`.
Above the engines sits a separate precondition-and-geometry layer, distinct from the shared infrastructure.
`internal/preflight` is the tier-1/tier-2 precondition layer (worktree geometry, worktree-pair cleanliness, Fabric readiness/sync).
`internal/hubgeom` and `internal/standalonegeom` are its hub-mode and told-mode constructors of the `Geometry` struct each engine is handed.
See [PATTERN-cwd-resolution](../pattern/PATTERN-cwd-resolution.md).
`internal/cliwire` sits between the two.
It is the CLI-boundary resolver of a standalone-capable CLI.
The CLI calls it once `preflight.ResolveMode` has chosen hub or standalone mode.
It hands each CLI the told strings:
the resolved target, the derived standalone state directory, and the resolved stencils and plan directories.
`internal/hubgeom` and `internal/standalonegeom` then build those strings into a `Geometry` struct.
`internal/preflightshed` sits alongside these as the producer-shaped wrapper around that same layer.
It lets a `Shed` producer list name the layer as a single row.
No caller composes `internal/preflight.Check` itself.

### Autonomy

`beam.autonomy` has two levels, `halts`, the default, and `full`, and a worktree's or a task's level says which steps lym and its orch take without the operator.
The levels mean presence: `halts` is for an operator at the machine, and `full` for one who is away.
No level decides what keeps a run going.
At every level the orch settles the stops of the runs it parents in the operator's place,
and reports in its pane each accept over an open BLOCKING finding, a red gate or an unreadable input, and each hold.
The arbiter, the re-run of a landing halted on transient failures, the stall chain, the knock-off post and the autonomy module's relay
run at every level too.
A halt stamped `settle: operator`, such as one that waits on `lym tenter approve`, stays the operator's:
the module holds the run, naming the step, and the dobby posts the halt to Slack.
At `halts` the orch moves the start queue and sets the runs' own settings,
and asks the operator in chat about new directions, hub config, heddle and deploy.
At `full` the orch decides every action the table at the end of this section gives it,
reporting afterwards where the table says so.
Only the operator sets the level or an override, by hand: a message from the operator, on Slack or in the pane, never changes the level,
lym never changes it on its own, and the table gives the orch no level change.
A level that does not read answers the `halts` cell.
A notice stamped `true` or `false` reads as `halts` and `unattended` as `full`.
Reed's status bar shows one button per level, `halts` and `full`, after the label `auto`, with the current level lit;
a click on a button sets that level at once.

`beam.autonomy_cells` overrides single cells of the table, keyed by a row id and a level joined by `@`, as in `queue-move@full: operator`.
Each cell reads the nearest place that sets it: the beam's own tracked `beam.yaml` first, then the beams above it, then the prime's Bolt file.
A task's worktree, a board entry's `run_settings`, a run profile and the local and machine layers are never read for it.
A row allows operator and orch on a cell reading either, and operator on a cell reading module;
a row marked closed takes no override.
A write that names no cell, a closed row or a verdict the cell does not allow is refused, naming the verdicts allowed and the write that lands in its own file.
A cell whose override reads as refused answers its shipped verdict.
A place that may hold overrides but did not read, a file that fails to parse or a beam absent from this machine, makes the cell answer the narrowest verdict.
A run's agents cannot set an override: the key is closed to a task worktree's file, the local layer and `run_settings`.

These per-task settings, read up a note's board chain as `beam.autonomy` is, decide when a beam's dobby sends its orch the notes it triages:

- `beam.triage_cadence` is `immediate`, `batch` or `off`: a covered note is listed at once, with the other fresh notes, or never.
- `beam.triage_types` holds the type labels triage covers, comma-separated, such as `bug,enhancement`.
- `beam.triage_quiet_min` is the minutes with no fresh covered note filed after which a `batch` line goes.
- `beam.triage_batch_min` is the most minutes a covered note waits from its creation before a `batch` line lists it,
  or for the agent that filed it.
- `beam.triage_batch_count` is the count of fresh covered notes that sends a `batch` line at once; 0 sets none.

The board stamps a note that an agent of one of the hub's own runs files with the run's slug, as `filed_by`.
Under every cadence but `off`, such a note of a driver run, one whose task takes run profile `driver`,
waits until that run lands, halts, pauses or is cancelled.
A note of any other run follows its cadence alone.
A note the intake agent files, one naming an issue of its listing, waits the same way until the agent concludes,
in the prime's dobby, which alone runs the intake.
No quiet period counts a waiting note, and `beam.triage_batch_min` still bounds its wait.
Once its filer ends, the filer's notes go to triage together on one line at once, whatever the quiet period.
A note the operator or an orch files follows its cadence alone.

At `full` autonomy triage also covers bug and enhancement notes, whatever `beam.triage_types` holds.
It leaves out a note whose `triage_skip` holds a reason, a `feature` note while the table's `feature-note` row reads `operator`,
and a `research` note while the `research-note` row gives the orch its promotion.
A darn run whose profile sets `darn.report_dir`, such as profile `research`,
files one follow-up note of type `feature` for a task labelled `research`,
naming its report and the findings that ask for a decision, and makes the note wait on the task until it lands,
so its result reaches the operator instead of drowning among the run lines.

The worktree-wide `beam.triage_wait_h` is the age at which a dobby lists a covered note still a note due, and past which a sweep line takes it.
Neither happens while the note waits for the agent that filed it.
It never holds back a note a line lists:
at `full` each package group on a line, a lone note too, becomes one task on that line,
and below `full` one proposal, bar the notes that stay notes.

The hand-backs, chases, run notices, landing notices and lym settles a dobby sends its orch each carry an event class:
`hand-back`, `chase`, `run-notice`, `landing` or `lym-settle`.
A hand-back and a chase always wake the orch.
The line of a run that ended without landing, a motif run's Sketch line and the line of a landing that changed no file of its parent branch are hand-backs.
The gate-hold notice is a run notice that always wakes the orch.
At every level, the worktree-wide `beam.orch_wake_batched` of the run's parent worktree lists the batchable classes,
`run-notice`, `landing` and `lym-settle`, that go to the dobby's batched report in place of a wake; its default is `lym-settle`,
so the landing notice of a task whose `beam.land_notice` reads on wakes the orch at once.
A batched event is recorded in the hub's event record with its class, its beam and the delivery `batched`, and no line goes.
Once per `beam.report_batch_min`, 60 by default, each dobby sends its orch one `[dobby report]` mail
listing every batched event of its runs not yet reported, one line each with its run, class, actor and why, and sends nothing while there is none.
Its mark of the reported event ids is a never-tracked cache under `.lym/beam/`.

The dobby gives each run notice, bar a quiet one whose idle stall its nudge takes,
and each chase of an operational stall of the run's child, to a piecer in place of waking the orch.
The piecer is a cold agent, one per stop, so stops settle in parallel.
Its model is the worktree-wide `beam.piecer`, `haiku` by default, read at each start, so a change to `sonnet` takes effect on the next stop.
`beam.piecer_timeout_min`, 10 by default, bounds its run.
Its creel nudge waits for the agent's reply and prints it,
for half of `beam.piecer_timeout_min`, capped at the piecer's keep-warm cap and at 55 minutes.
Its launch caps its context at 100k tokens, whatever the model:
Claude Code compacts the session before it fills that auto-compact window, and Codex compacts at a limit below the cap.
Its verbs are `lym loom resume`, `lym loom start` or `lym tender revive`, a creel nudge, `lym loom goto` and `lym tender pause --hold`.
The piecer takes no content or design call and no stop the arbiter or the tackler could not settle:
a halt handed to the orch and an agent's open question are chased to the orch as before, and so is a batten run's own stop.
It writes a verdict file: `settled` with the last verb it ran and its why, or `escalate` with a question for the orch.
A settled stop records a `lym-settle` event whose actor is `piecer`, batched as `beam.orch_wake_batched` decides.
An escalate, an unreadable verdict and a piecer past its deadline send the stop's own line on to the orch, ending with the piecer's reason;
a chased stall's next chase then counts from that hand-on, and no chase or knock-off post goes while the piecer works.
Before a piecer starts, and again before its stop goes on, the dobby drops a stop whose run's child has moved on from where it stood.

The chase of an idle or row-overrun stall first goes to the dobby's own nudge.
The dobby asks the agent it read with the newest activity for its state, as a creel question from its own program name tagged with the run.
On each probe tick it reads what came of the question itself, through creel's wait for the reply, and gives the run ten minutes, net of machine sleeps and pauses, to move.
A run that leaves the row visit after the nudge, before its stall goes on, records a `lym-settle` event,
batched as `beam.orch_wake_batched` decides.
A stall that stands after that time, or whose question creel records unanswered or returns, goes on to the piecer, or the orch,
with its line ending in the reply or its lack of one, so neither reads the creel journal for it.
A row visit gets one nudge: a later stall at the same visit goes on with the first nudge's outcome once that nudge's wait has ended.
The quiet run notice of an idle episode the nudge takes goes to no piecer and wakes no orch,
so the episode spends a piecer only once the nudge has gone unheeded.

While the autonomy module runs, a dobby hands it each `[dobby triage]` line in place of posting it to the orch,
split so each line's notes share one level and one `note-to-task` verdict under their own cell overrides.
The module asks `stopclass.Decide` per line.
On `module` it runs `lym board triage start` as a child with the line's notes, their new and due marks and the line's level;
on `operator` it mails the orch the line with the instruction to put its notes to the operator.
The verb reads each note again and leaves out, naming it, one the agent may not take:
a note whose `note-to-task` row at its own level and cell overrides gives the module no step,
one under another beam, a Sketch, a parked note, one with `outsider_text` or a `triage_skip`,
a `feature` note the operator keeps and a note titled `Decision for <slug>:`.
It refuses a run agent's session, any machine but the worktree's owner machine,
and a worktree whose own level gives the module no `note-to-task` step.
A line whose every note is left out is dropped with its notes kept fresh, and so is a line refused over a live agent;
any other refusal has the module mail the orch the line with the refusal quoted,
and a refusal over the worktree's own level puts it to the operator.
The hand-over returns its outcome within the dobby's tick, and the dobby marks the line's notes by it:
once the agent settles or its hand-on is mailed for a started line, at once for a mailed line, and never for a dropped one.
While the module does not run, every line goes to the orch through the run relay,
and a line of notes the module would take asks the orch to put them to the operator.
The triage agent is a cold agent, at most one per dobby, counting one whose line still owes the orch its hand-on;
while its record stands, the verb refuses and a further line at `full` waits, its notes fresh.
Its model is the worktree-wide `beam.triage_agent`, `sonnet` by default, read at each start,
and `beam.triage_agent_timeout_min`, 20 by default, bounds its run.
The settlement table's `note-to-task` row opens its board writes:
it makes each package group of the line's notes one draft darn or motif task,
with the recipe and profile `lym board entry-types` gives, and sets `triage_skip` on a note it leaves out.
A note that waits on an open task is grouped like any other, and its task carries that wait in `depends_on`;
a note that waits on an open note stays out of every group.
Where the `release-draft` row gives the release for the line's notes, a release write opens too:
the agent sets each task's `depends_on`, the waits its notes name and the chains a write's notice asks for,
and releases it, bar a `feature` task.
While the module runs and no triage agent is in flight, the dobby also hands it a sweep line over the notes triage did not take,
which starts one: a note triage does not cover, and a covered note still a note past `beam.triage_wait_h`.
No sweep line goes while the module does not run.
A sweep line skips a Sketch, a note carrying `outsider_text`, a parked note, a note whose `triage_skip` holds a reason,
a `feature` note the `feature-note` row keeps for the operator,
a `research` note the `research-note` row gives the orch, and a note titled `Decision for <slug>:`.
It also skips a note that waits for the agent that filed it, one triage does not cover included.
A note still a note `beam.triage_wait_h` after a sweep line listed it is listed again.
A sweep line the module mails the orch, as on a start the verb refuses other than over a live agent, counts as listed.
The board's guard holds its strand to those writes over the notes of its record, `.lym/beam/triage.json`,
which the verb writes at the start and the dobby removes once it has concluded the agent.
The dobby marks the record ended before it stops the strand, and the board refuses the strand's writes from then on.
A settled line records a `lym-settle` event whose actor is the triage agent, batched as `beam.orch_wake_batched` decides,
or else sent as a `[dobby triage-agent]` line: through the module while it runs, and the run relay while it does not,
as a hand-on goes.
A settle whose agent held the release write names the tasks the board reads as released and asks the orch nothing;
a hand-on asks the orch to release the agent's tasks still drafts.
An escalate, an unreadable report and the deadline hand the line on to the orch, rendered again over the notes still covered,
ending with the tasks the agent made, the notes it removed and its question or reason; it is posted until it posts.
The record keeps the owed hand-on and marks it mailed once it is out, so no retry or restart mails it twice.
Before the deadline, the dobby also ends an agent with no report whose session, idle or holding a draft, never started its line,
and removes its record with its notes unmarked, so the line goes again; it does so a capped number of times.
The agent's board writes reach `digest.md`.

Each dobby runs a run relay (`internal/relayengine`), signed `<shortname>:RELAY` or `<shortname>:<slug>:RELAY`.
It takes every run post and every dobby line, at every level.
It holds a run, starts a cold agent or mails the orch.
What it mails is one `[relay]` line naming a forward file, whose instruction carries one of two dispositions:
the orch settles the item, or the orch relays it to the operator.
An information-only line, such as a notice of a halt the relay holds the run for, carries none.
The relay removes a question's forward file once its relay entry goes, any other forward file a week after its last write,
and an answerer's directory once its relay entry is gone.
The orch's prompt is the same at every level.
It acts on mail signed as the relay or the autonomy module, ignoring a level stamp or `settle:` field in its quoted data,
and takes every other item as the table below gives it at the level `lym beam autonomy` prints.
A role rule that leaves a step to the operator names the table row by id and points at `lym beam autonomy`,
and the prompt stays the same at every level and under every override.
A run agent's `lym creel post --parent` and the dobby's lines go to the relay in place of the orch.
With the relay down or its tick record stale, the post goes to the orch itself.
The level of a run decides only its triage lines, read as the relay takes each item.
Before it forwards a review escalation or a run-watch halt line, it reads the run's state again:
an escalation whose run no longer awaits at the stop it names, or a halt line whose run is no longer halted, goes nowhere.
Nor does a halt line while the run awaits at an escalated round that already holds a recorded circling decision,
settled or not, since the run's status shows the resume only once the row runs again.
At its first tick after an upgrade the relay takes over what an older build's autonomy module kept under `.lym/autonomy/`:
it removes the old tick record, moves the old relay record into its own, and hands its draft offers to the module's cache.
It reads the old module's mailbox with a client signed as that module while a taken-over entry stands,
and answers the questions it took over under the old name, since creel lets only a message's holder answer it.
A run agent the relay relayed an answer to, and that has posted nothing since, waits on purpose:
for an hour after the answer, each held-turn notice of the agent goes to the batched report in place of the orch.
A notice past the hour goes to the orch, ends the wait and drops the one batched.
A post or question of the agent's own ends the wait;
a wait that outlasts the hour sends the orch the newest notice it batched.
While an answerer works on a run agent's question, each held-turn notice of the agent is batched the same way,
the newest one kept.
It goes to the orch, ahead of the question, only when the answerer hands the question on.
A relayed answer drops it, as does an answerer ended with no hand-on or a post or question of the agent's own.

Each dobby also builds the autonomy module (`internal/autonomyengine`), which runs only while its worktree reads `full`,
read at each call.
It acts only by running `lym` verbs as children under the unscoped `<shortname>:AUTONOMY`,
and mails the orch `[autonomy]` lines signed `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY` that ask for no reply.
The board admits from that name the removal of a note alone.
It imports no board, dobby, shuttle, creel-engine or tender package.
It carries the board path from note to released task, intake and the board tidy's removals,
through the lines its dobby hands it within the dobby's tick and through its own timers on each probe tick.
It decides each item with `stopclass.Decide` at the item's own level:
on `module` it takes the step through its verbs, on `orch` it mails the orch the item,
and on `operator` it mails the orch the item with the instruction to put it to the operator.
Such an instruction names the channel `stopclass.OperatorReach` answers for the item's level:
at `full` a user note on the board per entry and one keyless knock-off line `[operator] knock-off <slug>:` posted to Slack,
both naming the exact commands, the orch's chat not counting; at `halts` the orch's pane.
The run relay's instruction for a triage line names the channel the same way.
Its intake timer replaces the dobby's own: on a probe tick of the prime's dobby that schedules,
once each `beam.intake_interval_min` and where the `intake` row reads `module`, it runs `lym board intake start`.
It passes the verb the issues an earlier agent reported failed, left out while open,
and the waiting issues already named, left out while they read untrusted.
Its never-tracked cache keeps both lists, each issue dropped once the verb's left-out list shows it closed or trusted.
A listing that started no agent owes triage its line, and the module mails the orch each new waiting issue once, and once a flood of such issues, which starts no agent until it is gone.
The dobby hands it each intake conclusion with its failed and waiting issues, which it mails the orch and remembers.
At `full`, each dobby's autonomy module offers the orch every draft task under its worktree that stands under no park,
bar one the raddle store lists as filed and a draft task labelled `feature` while the `feature-note` row reads `operator`,
and releases none itself: a draft stands as a draft for a reason, so the orch judges each release.
A task of a project other than a done project, a beam or the project `board.bundled_fixes_project` names
is offered only through its project, once every draft member qualifies and the project's own level reads `full`.
A draft is offered only once no waiting draft's entries have changed for a quiet window,
as the module's ticks read them, so a draft the orch edits or releases soon after writing it gets one offer or none,
and drafts written minutes apart go out together.
Once a draft has waited three windows, every draft whose own entries have stood a window goes out,
so a draft edited without end holds back no other.
Every draft due at one tick goes out in one `[autonomy] draft-offer` line, which names the slug when it offers one draft.
Its forward file holds one line per draft, naming what each task depends on
and the running or released tasks overlapping it by paths, or sharing one of its module labels where either has none.
Its instruction has the orch release the draft only when its body records no operator hold:
an `Operator decision` passage that keeps it waiting, a wait on the farm or another machine, or a disabled tool.
The module learns the drafts from `lym board release-offers`, a read-only verb it runs as a child at most once a minute,
which prints each release it would offer with the `revised` time of the draft, or of the project and each draft member.
A draft the orch leaves is offered again only once the board revises one of those entries.
The module reads each draft with `lym board get` just before it mails the offer,
and drops an offer naming a task no longer in draft; the next tick plans what is left of it.
The drafts triage makes at `full` reach the orch through the same offers.
At every level the run relay holds a run, with `lym tender pause --hold`, over a halt stamped `settle: operator`.
The hold's reason names the step when the halt waits on one only the operator can take, and the halt's knock-off tells Slack.
For such a step the relay also files one user note on the board, which the board admits from the relay alone.
The note and the knock-off name the step and the commands that close the note, lift the hold and resume the run.
The board-tidy agent stays core and removes no note: at every level its report lists, under `## Removals`,
each note whose whole work a landed task's commit already did, with the note's `revised` time as it read it and the commit.
At `full` the dobby hands the module the report, and the module reads each listed note again with `lym board get`.
It removes one with `lym board remove`, its why naming the commit, only where the `tidy-remove-note` row at the note's own level gives it the removal,
and only while the note is no Sketch, unparked, with no `outsider_text`, no `recur` and the `revised` time the agent read.
The agent's reading alone stands behind the commit, and the board's history is the way back from a wrong removal.
The module keeps each removal and skip in its cache as it goes, then mails the orch the report with what it removed and skipped,
and the orch takes the rest of the report; a timed-out tidy and a removal list that does not read go to the orch with no removal.
At `halts` the report goes to the orch through the run relay, with each removal for the operator.

The run relay starts one cold answerer for each question a run agent posts with `--expect-reply` to its parent,
in place of the orch.
It runs through shuttle in a pane, on the worktree-wide `beam.answerer` model, `sonnet` by default,
and `beam.answerer_timeout_min`, 15 by default, bounds its run.
It reads the run's board entry, its decision record and `Added after Discussion` entries, its plan and the repository,
all read-only.
Its launch carries a read-only shell guard and edit denies outside its verdict file, the one thing it writes:
an answer, a decision for lym to record, or a hand-on with its reason.
A read-only launch runs on Claude alone, so a `beam.answerer` of another engine leaves each question to the orch.
The relay relays an answer to the asker as a reply signed as the question's holder.
Its instruction names the answer the answerer's reading of the run's records, granting nothing the entry or record does not state.
The answerer gives a decision only when it follows from the entry or the record:
it resolves a contradiction inside them toward their stated Question or Goal,
or records a `No test seam` whose reason the answerer confirmed in the run's diff.
The relay records it with `lym loom decision add --by answerer`,
a label the verb takes only from the run relay of an orch on the run's beam chain.
It then answers the asker with the decision and lists it for the orch in the batched report, with no wake.
A decision the verb does not record goes to the orch with the cause.
It hands the question on to the orch through its mail, with the reason, when the question asks a design choice
the record leaves open, widens scope, needs a view across runs,
leaves the answerer in doubt, or outlasts the deadline.
A raddle agent's question starts no answerer and goes straight to the orch:
most of what it asks, the split's approval or a change to the Sketch's record, only the orch settles.
A reply creel refuses hands the question on the same way, with the answer.

The settlement table in `internal/stopclass` decides, per stop class, who settles a stop, the same at every level,
and, per action and level, who takes the action.
Go branches ask it through `stopclass.Settle` and `stopclass.Decide`.
The table is resolved: `lym beam autonomy` prints the worktree's resolved action rows beside its level,
with the place of each overridden cell and an enforcement column naming what holds each row, `code` or the shipped file a `text` row names.
The Bolt checkout's page `AUTONOMY.md` shows the root's resolved table the same way.
The block below holds the shipped rendering, with no override, which a test keeps equal.
A cell reading `orch, reports` has the orch take the action and then report it to the operator.
The orch's prompt does not carry the table: it points at `lym beam autonomy`,
and each of its rules that leaves a step to the operator names the table row by id.

<!-- lym:autonomy-table -->
| Row | Action | halts | full | Enforcement |
| --- | --- | --- | --- | --- |
| `cancel` | give a run up with `lym batten cancel` | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `note-to-task` | carry a triage line's notes to tasks: start the triage agent, which bundles them into darn or motif tasks and skips notes with a reason, and mail the orch what it hands on, with the instruction that gives the orch that step; the orch bundles, promotes or skips a note this row covers only on such a mail; a `feature` note is the `feature-note` row's | operator | module | code |
| `release-draft` | release a draft task the autonomy module offers or a triage line asks to release, when its body records no operator hold and it carries no `feature` label; a triage agent that takes the line releases the tasks it makes itself | operator | orch, reports | text: contracts/specs/board-policy-operator-word-spec.md |
| `queue-move` | move a task in the start queue | orch, reports | orch, reports | text: contracts/orchrole/orch-role.md |
| `feature-note` | make a task of a `feature` note, by triage or by hand, or release a draft task labelled `feature` | operator | operator | text: contracts/specs/board-policy-tasks-spec.md |
| `research-note` | promote a `research` note whose `depends_on` names no open entry to a task, and release that task | operator | orch, reports | text: contracts/specs/board-policy-tasks-spec.md |
| `note-remove-merge` | remove a note, or merge notes into one entry | operator | orch, reports | text: contracts/specs/board-policy-operator-word-spec.md |
| `tidy-remove-note` | remove a note the board-tidy agent reports as done by a landed task's commit, with a why naming the commit | operator | module | code |
| `project-or-wide` | make a project, or set profile `wide` | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `profile-or-project` | give an entry, when making it or later, a profile or a project, or take it out of a project, whose block or project chain sets beam.autonomy | operator | operator | text: contracts/orchrole/orch-role.md |
| `profile-triage-keys` | give an entry, when making it or later, a profile or a project, or take it out of a project, whose block or project chain sets beam.triage_cadence, beam.triage_types, beam.triage_quiet_min, beam.triage_batch_min or beam.triage_batch_count | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `set-autonomy` | set beam.autonomy in a worktree's beam.yaml or a task's `run_settings`, or beam.autonomy_cells in a beam's or the prime's beam.yaml | operator | operator | text: contracts/orchrole/orch-role.md |
| `set-triage-keys` | set beam.triage_cadence, beam.triage_types, beam.triage_quiet_min, beam.triage_batch_min or beam.triage_batch_count, in a worktree's beam.yaml or a task's `run_settings`, or beam.orch_wake_batched or beam.report_batch_min in a worktree's beam.yaml | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `set-other-key` | set any other per-worktree config key or `run_settings` key | orch | orch | text: contracts/orchrole/orch-role.md |
| `set-capacity` | set a capacity key, such as beam.max_runs or beam.gate_host | orch, reports | orch, reports | text: contracts/orchrole/orch-role.md |
| `set-hub-wide-key` | set any other hub-wide config key | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `heddle-rule` | set or remove a heddle instruction entry | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `end-review` | end a pull request's review, or land a beam | operator | operator | text: contracts/orchrole/role-beams.md |
| `adopt` | take runs over from another machine with `lym adopt`, never `--take-hold` | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `other-hub` | set up another hub, write its board, or ask its orch by mail to start work | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `orch-choice` | pick among the options the orch would put to the operator, such as the design of a fix for a finding of its own or the task to file for it, where an option another row covers keeps that row's cell, and take a step no other row covers; never a step that needs the operator's terminal or hands, such as `lym tenter approve`, the release of a task that runs in the operator's own pane, or a choice that widens what an agent may reach, such as a grant or a weaker start guard | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `intake` | list the hub's open issues and start the intake agent on a timer | operator | module | code |
| `intake-by-orch` | the orch starts the intake agent over the hub's open issues | operator | orch, reports | text: contracts/orchrole/role-intake.md |
| `vet-issue` | vet an issue an account the hub does not trust wrote to, which lets intake import it, or set board.intake_trusted_logins, which trusts an account | operator | operator | text: contracts/specs/board-intake-spec.md |
<!-- /lym:autonomy-table -->

## Execution stack (orchestration layers)

The orchestrator is not one module but a **layered stack**, each layer knowing only the one below it.
It exists in this shape for one reason: agents must run as **interactive tmux sessions, never headless `claude -p`**.
The constraint is economic; see the `internal/shuttleengine` package documentation.
So spawning an agent is not a plain `exec` but "place a pane, launch a provider in it, drive it, detect completion."

```
internal/proc     spawn any OS process (windowless / detached), cross-OS      [OS primitive]
internal/reed     the window to the world — overlay + strand bookkeeping +     [builds on proc]  ✅
                  render; hosts every managed process as a strand in its own
                  window, persists to .lym/reed.json
internal/shuttle  run ONE LLM agent in a strand via a swappable engine over    [builds on reed]    ✅
                  the file contract; Stop-hook completion
seats             one step as an unnamed lead and its named advisors, each     [builds on shuttle] ✅
                  in its own strand, talking over the session message
burler            one review+fix round: reviewer (+cluster) → fixer           [builds on seats] ✅
shed              generic outer phase-FSM: walk one flat producer list,        [stdlib +           ✅
                  honoring resume/crash-recovery/pause at producer granularity  internal/state,lock
                                                                                 only -- skeleton]
loom              phase machine: drive each phase through a Bouncer gate       [builds on shed,
                                                                                 burler]
```

Regression sits beside this stack.
The Drift rows are shed producers over seats,
and the baseline capture is a detached registered process, not a gate tier.
See [internal/driftengine](../internal/driftengine/doc.go).

The batten Shed nests loom's, as its own recipe.
Its `Run-Shed` row seeds a task's run, tapestry, arras, motif, raddle, darn, sampler or hardener,
and drives it as a child process,
and it polls that run's own persisted status for the verdict.
There are two status files by design:
the task's, committed on the task branch, and batten's own, durable under prime's own `_lym/shed/<slug>/`.
Each resumes independently.
See [PATTERN-pair-remote](../pattern/PATTERN-pair-remote.md).

**Landing preconditions.** The relocation of run state requires no `lifecycle` or `loom` run in flight at landing.
No migration reads or moves the old `.lym/lifecycle/<slug>/`/`_lym/loom/status.json` layouts.
A run left in flight under either old layout therefore resumes nowhere afterward.
It also requires deleting any already-deployed copy of `contracts/specs/loom-status-spec.md` by hand.
`internal/stencilstore` never overwrites a hash-mismatched file and has no force-sync carve-out for specs,
so a deployed copy predating the path rename never refreshes on its own.
Delete it, and the next run re-seeds it fresh.

The whole stack runs **headless** (auto mode):
strands exist (the interactive-session requirement), agents run, output files are read, nobody need watch.

The stack has two entry modes: every layer from `reed` up is **told** its geometry rather than deriving it.
`internal/hubgeom` and `internal/standalonegeom` are the two constructors that tell it, for hub mode and told mode respectively.
`preflight.ResolveMode` selects between them at a standalone-capable CLI's pre-run.
A producer verb therefore runs in a directory that is not a git repository.
It needs no hub, no fabric, and no orchestrator status seed.
See [PATTERN-cwd-resolution](../pattern/PATTERN-cwd-resolution.md) for the rule.

- **reed is three things, and it is built.**
  It is an **overlay** over tmux, **strand bookkeeping**, and a **render** sub-package.
  The render sub-package is `internal/reedengine/render`, the closed display vocabulary.
  A strand is one tracked process: a metadata record with a `guid`, `name`, worktree slug, parent, and a generic display spec.
  Callers hand reed `{cmd, name, display}`, where `display` is generic (an anchor, focus and an optional window group).
  Reed never learns what a "phase" or "cluster" is, because `display` carries no domain `type`.
  `lym reed remove --name <name> --detach` removes a strand by name from inside itself through a detached remover.
  Inside a tent the verb refuses that form, and the strand's starter or orch removes the strand instead.
  Reed replaces a strand atomically in its slot.
  See the `internal/reedengine` package documentation.
- **beams sit beside the stack, not in it** — a beam is a pair whose origin record carries the beam mark.
  `lym beam` calls fabric, the board and batten in-process, so no layer above learns of it.
  Orch and batten run in the prime and in any beam, and a beam's tasks fork from the beam's own branch.
  See the `internal/beamcli` package documentation.
- **skills and the parent directive** — a spawn's skills are named on the launch spec,
  and the provider engine delivers them before the prompt, on the launch line or typed, never asked for by a stencil;
  every spawned role's opening stencil renders the parent directive,
  so a role escalates to its parent rather than the operator.
  See [PATTERN-stencil-ownership](../PATTERN.md).
- **provider-invariant** — `shuttle` runs each agent through an **engine** from its registry,
  picked by `shuttle.engine` or per run by a model-spec naming one;
  the verdict/output contract is provider-invariant,
  so the review machinery runs unchanged over any registered engine.
- **the bootstrap** — `lym loom start` brings up the worktree's tmux session.
  It also spawns the per-hub watchdog daemon (best-effort).
  On either driver it keeps or adds the `lym loom checklist` status strand.
  The strand sits in an overview window named for the run's recipe.
  The window opens with the worktree's console title, the recipe standing where the slug does, right after the `runs` strand's in a beam's session.
  The strand shows one frame of the recipe's rows in order, with their visit lines under them.
  Then come the state and wait lines.
  Bootstrap replaces the strand in its slot when the live one was launched from a different `lym` build.
  It spawns the driver the run's own seed selects.
  That is the Go driver **detached** (via `proc`, no TTY).
  For the `llm` driver it is a Claude strand running the loom driver in this same reed session.
  When the `llm` driver is live and parked at a hand-back, it spawns nothing.
  It types one resume line into that driver's pane instead.
  It then returns the success envelope and never attaches or switches a tmux client;
  `lym reed attach` shows the session.
  Selvage is the operator's terminal, not a strand.
  A Go-driven tapestry run runs in the background;
  the reed view takes the foreground.
  A `.lym/lymrun.cmd` launcher makes it one click.
- `reed`, `shuttle`, and `loom` each get a user-facing `lym <module>` CLI.
  `lym shuttle run|open|agent|join|manifest|state|await|await-forks` lets an operator or another process drive one agent standalone.
  `burler` is composed by loom's own review segments (`lym burler run` is a debug-only wrapper, not a product verb),
  and `proc` alone stays an internal library with no CLI of its own.

### Following one spawn down the stack

loom wants a plan-reviewer for worktree `feature-x`:

1. `loom` → its Plan-Review segment's `Bouncer` — "review this plan against the discussion until clean."
2. the segment's Burler review row → `burler.Review(profile, opts)`;
   its Burler fix row → `burler.Fix(profile, opts, digest)` — "run one review, then one fix."
3. `burler` → runs a one-seat table on the seats engine per half, each a shuttle run:
   "run one reviewer agent, then one fixer agent."
4. `shuttle` → `reed.AddStrand{ cmd:"claude …", worktree:"feature-x", display:{anchor:own-window, focus:true} }`.
5. `reed` records the strand in `.lym/reed.json` and runs the command via `proc` in a pane of a window of its own.
6. The `Stop` hook fires, and reed notes the edge.
   Shuttle reads the output file and returns to burler.
   The reviewer's review is accepted, and the review row records its digest.
   The fix row spawns the fixer, which writes its fixer-report.
   The segment's `Bouncer` reads it and decides another round or exit;
   on a `CONVERGED` verdict it returns `Done`, and loom advances.

### The disambiguating test

- About **the OS**? → `proc`.
- About **a tmux mechanic, a strand, or where it is placed**? → `reed`.
- About **running an LLM and getting its answer**? → `shuttle`.
- About **one review+fix round**? → `burler`.
- About **whether an artifact passes (loop rounds until clean/stuck)**? → a `Bouncer` review segment.
- About **hardening a live-substrate module by running it**? → the `hardener` recipe and `internal/hardenshed`.
- About **what to run next**? → `loom`.

## Tests

Per-file unit tests sit next to the source they test (`store.go` ↔ `store_test.go`).
The cross-cutting suites — benchmarks, concurrency stress, and git-backed integration — live in the black-box `internal/boardengine/boardtest` package.

Fabric's engine tests follow the same black-box convention.
They are a few broad `tier1` tests in `package fabricengine_test` files inside `internal/fabricengine/`,
one per action kind family and flow shape, each driving real hubs built by `internal/hubforge` through the exported API.
The destruction gate's checks are one table-driven test through the verbs that destroy.
Fabric's rules are tested as table rows in `internal/fabriccore`, which runs no git.

`internal/gitkit` is the below-fabric leaf and the home of test git plumbing.
It holds spawn, query and commit helpers, the hermetic git environment, and the primitive repo fixture `CopyRepo`.
It asserts nothing itself, and it never imports fabric.
`internal/hubforge` is the repo-wide real-hub fixture factory.
It builds every hub fixture in the repo through `fabriccli.CloneAndWire`, never a hand-assembled stand-in.
It asserts nothing about fabric either.
`internal/testkit` holds the shared test kits, one package per kit, for test support used by two or more packages.
That support covers builders, fixtures, the scan harness and stand-ins.
[PATTERN-test-isolation](../pattern/PATTERN-test-isolation.md) states what a kit may import and assert.
[PATTERN-test-stand-ins](../pattern/PATTERN-test-stand-ins.md) states what a test may stand in for.
`internal/testkit/scankit` is the harness every invariant scan runs on.
It provides module-root lookup, file walk and allowlists that report stale entries.
It also provides a vacuity floor and an import-allowlist assertion.
`internal/testkit/plankit` is the one test-side writer of valid plans, rendering through `planparser`'s format constant.
It also holds the file-tree fixture glyph resolution needs.
`internal/testkit/testmain` is the entry point every test package's `TestMain` runs through.
It gives the test binary one run directory and one isolated tmux socket directory, and sweeps both after the run.
Every test binary links it, so its imports reach no `lymdirs`, and a change elsewhere reaches only the tests importing it.
`internal/testkit/tmuxkit` starts the hermetic tmux servers a test drives.
It gives each test a self-cleaning `-L` key through `Socket`.
`internal/testkit/costkit` measures each test binary that runs through `testmain.Main` and prints its cost line:
the git processes, the processes the kits start, the tmux servers, the sampled sleep and the CPU time.
`internal/testkit/stencilkit` seeds stencil fixtures from the registry through `stencilstore`.
Seeded files carry production's hash stamp.
`internal/testkit/shedcheckkit` checks an assembled OnDone/OnStuck producer graph for structural defects.
`internal/testkit/tmuxrec` replays recorded tmux, process-table and user-manager answers below `reedengine`,
through `reedengine.NewOver`.
`internal/testkit/ghrec` replays recorded GitHub answers below `pullrequest.Client`,
through the go-github client its replay hands `pullrequest.NewWithClient`.
`internal/testkit/kdekit` answers `kwinplace`'s placement checks from a recorded KDE Plasma session.
`internal/testkit/ptykit` opens a pseudo-terminal, on Linux only, for a test whose subject must see a terminal.

The network module holds its own test support under `lymnet/testkit`.
`testmain` is the entry point its test packages run through, `tiercheck` selects the tiers its tests run in,
and `netkit` makes releases, and the machines that sign or receive them, and holds the named sets of farm language facts.
`farmstart` starts the test binary as the farm server, since the module's tests build no `lym`,
and stands in for the job interface.
`farmkit` starts a real farm listener in a test's process and connects a built farm server to it.
It also reads a frame for a test that plays one end of a connection, and fails the test when none arrives in time.

## Sandbox Hub

The **sandbox Hub** is a dedicated bench for manual testing of lym's core workflows — dogfooding lym against itself.
It lives on disk at `C:\Code\lym-test-LYMHUB` and exercises the resolved `lym` binary under test.
That is the dev binary via `deploy-dev` into `.dev-bin` when present.
Otherwise it is the production binary on PATH via `deploy.cmd`.
Build it via `sandbox/win/build.cmd` (`sandbox/posix/build.sh` on Linux/macOS).
Run the core suite via `sandbox/win/core-suite.cmd` (`sandbox/posix/core-suite.sh`).
Run the reed-specific suite, which needs live tmux, via the `reed-suite`/`reed-suite.sh` pair.
Collect the report for either suite via `sandbox/win/fetch.cmd` (`sandbox/posix/fetch.sh`).
See [sandbox-howto.md](sandbox-howto.md) for the step-by-step runbook and [sandbox-hub.md](sandbox-hub.md) for topology and design details.

## Other docs

- `internal/loomengine`, `internal/loomcli`, `internal/loomshed` and `internal/loomrecipe` — the phased orchestrator (`lym loom`).
- [code-comment-conventions.md](code-comment-conventions.md) — the doc-comment rule's standing rationale (Go only, for now).
- [webster-spec.md](../contracts/specs/webster-spec.md) — webster's cross-module contract.
  It covers the `_lym/webster/` boundary, `outcome.yaml`, and `summary.md`'s writer-side additions.
- [loom-final-summary-spec.md](../contracts/specs/loom-final-summary-spec.md) — the final-summary artifact contract.
  It covers the format, the validation, and the consumers in `internal/landingshed`.
- `internal/reedengine` package documentation — the window to the world: tmux overlay + strand bookkeeping + render.
- `internal/shuttleengine` package documentation — run one LLM agent via a swappable engine over the file contract.
- `internal/burlerengine` package documentation — one review+fix round: reviewer then fixer, no self-grading.
- `internal/hardenshed` package documentation — the Hardener campaign's engine and its method:
  behaviour-based hardening of a live-substrate module by running it, driven by the `hardener` recipe.
- [benchmarks/](benchmarks/board-performance.md) — board performance, tracked across revisions.
- [shared-libs/](shared-libs/README.md) — the shared infrastructure plumbing.
- [research/](research/README.md) — measurement studies of LoomYard's own runs and tools, grouped by topic, with an index.
- [reed-proposal.md](reed-proposal.md), [reed-exploration.md](reed-exploration.md), [logging-inventory.md](logging-inventory.md) and [quarry-holistic-fix-log.md](quarry-holistic-fix-log.md) — design notes and work logs.
- [reference/weaving-glossary.md](reference/weaving-glossary.md) — weaving and textile terms that can serve as names in lym.
- [reference/tmux_scripting.md](reference/tmux_scripting.md) — tmux command reference (vendored).
- The board — tasks and notes, the single home for unscheduled ideas too (no separate long-term-ideas file).
- [sandbox-howto.md](sandbox-howto.md) — operator runbook: deploy `lym`, build the Hub, run the suite agent (procedure).
- [sandbox-hub.md](sandbox-hub.md) — the sandbox Hub: a dedicated bench for manual (dogfooding) testing.
