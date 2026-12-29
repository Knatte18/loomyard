# Overview: Loomyard

Loomyard is a multi-agent orchestration system for projects kept in git, software or text.
It takes a task from a written request to a reviewed change merged into the project.
Its core is **`lym`**, one Go binary that decides what happens next,
keeps the state, runs git and checks each agent's output files.
Agents do the work that needs judgment, such as writing a plan or reviewing a diff.
The [README](../../README.md) introduces it in figures,
and [How a task runs](../guides/how-a-task-runs.md) tells the steps and the recipes.

`lym` is a tree of CLI modules.
They include **board**, the task list;
**loom**, which drives one task's run through the steps of its recipe;
**fabric**, the git-coordination module over the code and its records;
and **reed**, the tmux overlay that hosts the agent sessions.
Work that outlives a command runs in background processes,
such as **dobby**, which starts and drives runs, and the **creel** daemon, which delivers messages between sessions.

Loomyard grew out of [Millhouse](https://github.com/Knatte18/millhouse),
a set of Claude Code skills and Python tools for running parallel sessions.
See [Principles](#principles).

[README.md](README.md) beside this file shows the architecture in figures.

Module path: `github.com/Knatte18/loomyard`

## Naming: `lym` (binary) · `loom` (orchestrator module) · `ly` (skills)

- **`lym`** — the binary/CLI, **L**oom**Y**ard e**X**ecutable.
- **`loom`** — the orchestrator *module* (`lym loom start`, `lym loom status`):
  the domain that drives the phased run.
  See the `internal/loomengine` and `internal/loomcli` package documentation.
- **`ly`** — the skill / orchestration plugin;
  skills are `/ly-*`.

**Never name skills `lym-*` or `loom-*`.**
Skills are `ly-*`, distinct from both the binary (`lym`) and every module (`loom`, `burler`, …),
so no name is shared between a skill and a script or module.
Internal Go feature packages follow the `<module>cli` / `<module>engine` split,
e.g. `internal/boardcli` + `internal/boardengine`.
The package-naming rule is in the `internal/clihelp` package documentation.

## Principles

1. **Toolkit-first.**
   Orchestrators are built on small, composable primitives (board, fabric, reed),
   as the [Execution stack](#execution-stack-orchestration-layers) layers them.
2. **Self-contained modules, deep internal tests.**
   All of a module's domain logic and its test suite live in its own package.
   What modules share is a thin layer of infrastructure packages;
   the [package map](#status) has a line for many of them.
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
   A `lym` command makes the *correct* path the path of least resistance,
   and makes drift *detectable* (`status` / a future `doctor`)
   instead of relying on an agent or operator remembering a rule.
   No on-disk operation is un-bypassable when a shell is available.
   The achievable bar is "right path is easiest + mistakes are detectable," **not** "wrong path impossible."
   Hard blocks (hooks, permission rules) are brittle and out of scope.
   Example: `lym fabric` owns the overlay's git so raw `git -C` is never *needed*,
   and `lym fabric status` flags drift.
7. **Go where it can be; LLM only for judgment.**
   Everything deterministic — verbs, control-flow, parsing, distillation, geometry, git — is Go.
   An LLM handles only the judgment a program can't:
   review verdicts, triage, batch implementation, an orchestrator's recovery decisions.
   **Fat Go verbs** (`lym <module> <verb>`) are the callable surface;
   an LLM session *drives* them and consumes **Go-distilled digests, never raw prose**;
   any **skill is a thin human wrapper** over those verbs, never where logic lives.

## Cwd Resolution Invariant

**All cwd resolution goes through `internal/lymcwd`, and nothing else.**

`internal/lymcwd` exposes this contract:

- `Getwd()` — a thin wrapper over `os.Getwd`, for code the ban below covers.
- `Resolve(cwd)` → `*Location` — resolves the current cwd into a legal worktree's coordinates,
  applying the strict cwd gate.
- `ResolveWorktree(root)` — the ungated variant.
  It serves callers that hold a worktree root rather than an acting cwd.
- `ResolveWithin(cwd)` — accepts a cwd anywhere under the anchored directory or in the records sibling.
  It serves a verb that only reads, or rewrites only files its caller names,
  which a session runs from wherever its harness moved the cwd.
- `ResolveInside(cwd)` — accepts a cwd anywhere in the worktree, above a subdirectory anchor too,
  or in the records sibling.
  It serves a verb that only reads lym's records and takes no path from its caller.
- `IsRecordsSibling(hubPath, name)` — reports whether that worktree of the hub is another one's records sibling.
- `NamedWorktree(hubPath, name)` → `*Location` — the coordinates of another worktree of the hub,
  at that worktree's own anchor.
- `NamedWorktreeForWrite(hubPath, name)` — the same for a caller that places files under the anchor;
  it refuses a worktree on disk with no marker on a subdirectory-anchored hub.
- `ResolveForCleanup(root)` — `ResolveWorktree` for a caller that reports or removes a pair;
  it also takes a pair whose records sibling is missing.

`Location` carries `RepoName`, `HubPath`, `WorktreeName` and `AnchorRel`,
plus the derived accessors `WorktreePath()` and `AnchorPath()`.
`lymcwd` never owns any other geometry token:
the module that owns a token builds it as a constructor on `Location`'s coordinates.
The tokens are records paths, junctions, `_lym/<module>`, any other per-module subdirectory
and the hub-reserved name set.
`internal/lymcwd/enforcement_test.go` holds the per-token ownership map.

`lymcwd.Resolve` proves that cwd is the anchored directory of a git worktree,
its root when no subdirectory anchor is recorded, and nothing more.
It succeeds in any ordinary git repository run from its root;
in that case the `HubPath` and `RepoName` it returns are fiction.
Proving a worktree is lym-initialized and Fabric-wired is a different layer's job.
See [PATTERN-cwd-resolution](../../pattern/PATTERN-cwd-resolution.md) for the tier map.

**Raw `os.Getwd` and `git rev-parse --show-toplevel` are banned** outside the paths in `enforcementAllowlist`,
chiefly `internal/lymcwd` and `cmd/lym/main.go`.
`internal/lymcwd/enforcement_test.go` fails `go test` / CI
on either literal token in any non-test `.go` file outside those paths.
`TestEnforcement_GeometryLiterals` in the same file enforces the per-token ownership map itself:
no policed geometry token may be constructed as a string literal outside its registered owner directory.
`TestEnforcement_FabricVocabulary` enforces the separate Fabric Vocabulary Invariant,
which bars the two side names outside the owner set it names.
They may not appear in identifiers, string literals, or comments in production `.go` files,
or in the embedded agent prompt templates.
The fabric-sense phrase form of `host` is banned everywhere this test reaches, including inside the owner set.
Examples are `host repo` and `hostBranch`;
the bare word is not banned.
See [PATTERN-fabric-boundary](../../pattern/PATTERN-fabric-boundary.md).

See [PATTERN.md](../../PATTERN.md) for details.

## Documentation lifecycle

- **Module designs** for **planned, not-yet-built** modules live in their board entry's body.
  The task building the module writes the design into the package's `doc.go`,
  and it leaves its own entry's body and scope unchanged.
  The landing marks the entry done and the board prune removes it;
  the implementation and tests then become the source of truth.
  A module's purpose and key design rationale live in its Go package header comment, next to the code it documents.
- **Durable Go-to-Go contract docs** (`contracts/specs/`) pin cross-module schemas a real consumer honors.
  They are **kept** on landing.
  `loom-plan-spec.md` has by-need companions, such as `loom-plan-checks-spec.md` (the validation-check catalogue).
  LLM-facing producer format contracts live in the producer's own stencil under `contracts/stencils/`.
  Examples are what `Discussion-Write` and `Plan-Write` must write.

This `overview.md` is durable too, and holds
principles, naming, the modules, the package map, the records contract, and this lifecycle convention.

The root of `docs/` holds only the threat model, `security.md`.
Every other document goes in a folder:
`architecture/` for how LoomYard is built,
`guides/` for setting up and using lym, `languages/` for what lym does per language and the setup of each language's hub,
`reference/` for conventions and material to look up, `design/` for sketches and specs of an interface,
`benchmarks/` for measurements, and `research/` for studies.

`docs/architecture/` holds what describes the whole or a part that several modules share:
its entrance `README.md`, this overview, `glossary.md` for the weaving names lym uses,
and `figures/` for every figure the documents show, bar an interface sketch, which lies with its spec in `design/`.
A change that makes a figure wrong corrects the figure and its alt text in the same commit.

## Records overlay model

lym keeps its overlay artifacts (configuration, task state, raddle docs, and the board) in a **records repo**,
a companion git repository.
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

`_bolt` is hub geometry, and `_portals` and `_launchers` are names no verb writes,
so none of them can be claimed as a worktree slug.
The check is `fabriclayout.IsReservedHubName`.
`.lym` is slug-reserved too, but via `fabriclayout.StructuralNeverCommittedDirs` rather than as hub geometry.

### Git ownership

The **code repo** is the project's source of truth, maintained by developers, and stays pristine.
All lym-specific artifacts live in the **records repo**,
a separate git repository that lym controls.
This separation keeps code commits focused on project code and delegates lym infrastructure to the records.

### Artifacts location

| Artifact | Location | Repo | Purpose |
|----------|----------|------|---------|
| `_lym/config/` | Records worktree | Records | Live YAML configuration files for all modules (board, fabric); reconciled via `lym config reconcile`; a module resolves key by key through a layer stack, see [internal/configengine](../../internal/configengine/doc.go) |
| `.env` | Records worktree | Records | Git-ignored per-machine environment variable overrides (KEY=value format) |
| `_lym/raddle/` | Records worktree | Records | A raddle run's directory: its proposal, cold proposal, approval record, state, staged store files and part records, reached through the `_lym` junction like every other `_lym` subtree |
| `_lym/usage/` | Records worktree | Records | A run's usage records: one file per agent session, the run's `run.json` and its `landed.json`, reached through the `_lym` junction like every other `_lym` subtree |
| `_lym/kept/` | Records worktree | Records | A run's kept records: the asks copies, the landing fixer reports, the landing record and the index row |
| `_bolt/` | Hub | Board | The Bolt checkout, a second records worktree, checked out on the code repo's own unsuffixed default branch (the records main branch in the common case) — never a separate clone, never a per-task records branch |
| Source | Code worktree | Code | Project source code |

### Durable vs ephemeral state (`_lym/` vs `.lym/`)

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

The test: **would this state mean anything on a different machine?**
Orchestration progress yes → `_lym/`.
A pane handle no → `.lym/`.

### Junction model

**Junctions** (Windows) or symlinks in each code worktree route writes into its sibling records worktree.
`lym fabric clone` and `lym fabric add` wire them, with `_lym` and config, in one call.

The wired junction set is `fabriclayout.StructuralCommittedDirs` ∪ `fabriclayout.StructuralNeverCommittedDirs`
∪ the hub-reserved-filtered config names, deduplicated.
The two structural sets, `_lym` and `.lym`, are injected in code and never read from `fabric.yaml`.
The config names come from the **repo-wide** `fabric.pathspec` list,
recorded once at `<BoltDir>/_lym/config/fabric.yaml`
and read from the records main branch in the Bolt checkout, via `fabriclayout.BoltDir`.
`fabriclayout.HubReservedNames()` filters out `_bolt`, `_portals` and `_launchers`,
which can never be a per-worktree junction.
`board.yaml` is hub-wide too:
it is read and written at `<BoltDir>/_lym/config/board.yaml`, never in a worktree's `_lym/config/`.
[internal/configengine](../../internal/configengine/doc.go) describes a hub-wide module's layer stack.
`lym fabric reconcile` converges **every** worktree to the recorded set:
it adds a junction missing on disk and removes one absent from the wired set.
`lymcwd` itself stays config-blind.
The junctions this repo ships with are placed at the repo's lym-anchor, `<code>/<anchor>/…`.
That is `<code>/` itself at the default `.` anchor:
- `<anchor>/_lym` → `<hub>/<slug>-<records>/<anchor>/_lym` (config junction, structural)
- `<anchor>/.lym` → `<hub>/<slug>-<records>/<anchor>/.lym` (machine-local scratch junction, structural)

Wiring also links agents' scratch directory, `<anchor>/.scratch` → `<hub>/<slug>-<records>/<anchor>/.lym/scratch`.
The link is excluded as `/<anchor>/.scratch` and is no junction of the wired set.
At a subpath anchor nothing is wired or excluded at the repository root.
`lym fabric reconcile` removes a root `.scratch` link and its `/.scratch` exclude line.

No hub-level container, such as the Bolt checkout (`<hub>/_bolt`), is ever junctioned into a worktree;
[PATTERN-cwd-resolution](../../pattern/PATTERN-cwd-resolution.md) holds the rule.

The optional `fabric.pathspec` default is empty.
A records-backed module is wired by appending its directory name to `fabric.pathspec`'s template default,
with no `fabric`/`lymcwd` code change;
that mechanism applies to *optional* directories only.

A raddle run's directory, `_lym/raddle/`, is anchor-level by design, with no `_raddle` junction of its own.

Every junction is listed in the code worktree's own `.git/info/exclude`, never in a committed `.gitignore`.
A tracked entry in the user's repo would advertise that LYM is in use.
The entry is the junction's own anchored path (`/backend/_lym`, or `/_lym` at a root anchor), never a bare name.
A slash-free gitignore pattern matches at any depth,
so on a subpath-anchored monorepo a bare name would silently untrack same-named directories lym never wired.
Wiring also adds `**/_lym/kept/**/.tmp-*` to the **records** repo's `.git/info/exclude`,
so a status commit never stages an atomic write's temp file.

The first `lym fabric reconcile` adopts a real `.lym` directory already in a worktree:
it moves the content into the records-side target and replaces the directory with the junction.
A real `_lym` directory is refused,
because fabric never moves or deletes what might be the user's hand-authored content.
`.lym` is the one exception, because its content is always lym's own machine-local scratch.

### Branch model

Records branches mirror code-repo branching:
a new records worktree's branch forks from the records branch named after the code worktree's branch at spawn time.
A subtask spawned from a non-main branch therefore inherits its parent's fork point,
and branch isolation is **merge-base-preserving**.

### Records suffix convention

Records paths are computed from geometry, with no registry:
- Code: `<hub>/<slug>/` → Records: `<hub>/<slug>-<records>/`
- Code: `<prime>/` → Records: `<prime>-<records>/` (prime is the name of the main worktree)

The suffix is fixed and non-configurable,
and `internal/fabricengine`'s package doc names it.

### Status

- **Go implementation** (paths geometry, paired spawn, `lym fabric` command): implemented.
  `fabric` (paths geometry, paired `lym fabric add` spawn,
  and `lym fabric status|commit|push|git-push|pull|sync|diff|merge-in|merge|merge-stage`)
  is the sole git-coordination module.
  `status` is the unified both-sides uncommitted-change view.
  It also reports `merge_in_progress`, whether this pair has a fabric merge parked.
  Paired `lym fabric add` requires a records repo, which `lym fabric clone` builds.
- **`lym config` command**: implemented.
  Bare `lym config` lists modules and verbs.
  `lym config <module>` edits, and `lym config reconcile` reconciles.
  `lym config preset <language>` writes the hub config a new hub of a language starts from,
  or adds the language to a hub that has others.

```
github.com/Knatte18/loomyard/
├── cmd/lym/
│   ├── main.go                   entrypoint: routes the <module> argument to a module
│   └── farm.go                   hands lym's facts to the farm server's modes, which run ahead of the root, and serves `lym farm watch`, the terminal view of whether that machine's farm runs, which peers are connected and what it runs for them, how many of a WSL machine's threads it may use, with the keys that change that in the farm window, or the setup step it lacks while the farm does not run
├── lymnet/                       the network module, `lymnet`, a Go module of its own that the root module requires: what machines that work together need, with the farm as its first consumer, standing apart from the CLI's own packages
│   ├── cpuload/                  how busy the CPUs are that the process may use, by which a budget re-run's times are judged on either machine
│   ├── farmcaller/               the calling machine's half of provisioning a gate farm: its toolchains, the dependencies and lock files of a worktree, and the channel that sends a farm what a hub's runs need
│   ├── farmlisten/               the caller's farm listener: the farm it holds for each peer, the unix socket the machine's peer service hands it farm connections on, the unix socket it relays gate calls' runs over with that socket's lease client, its state record and its lock
│   ├── farmserve/                the farm side: the command line modes, such as `lym farm serve` on the farm machine and `lym farm run` for one attempt of a tier there, served with the facts the program hands in, the serve mode's lock, the unix socket the machine's peer service hands it farm connections on, slot queue, runs and in-memory root, the runner mode that runs one attempt, the status record of the runs for peers with its reader, and own-user mode, which serves peers as the operator's user with each peer's runs under a subordinate id
│   ├── farmcore/                 the hub side's gate farm decisions as functions from plain facts, with no I/O, tested as table rows at tier0: the live peers of a hub, a server's admission of a peer's lease, and the way a tier run goes among this machine and the connected peers
│   ├── farmjob/                  the job interface, the one seam through which a farm runs a tier's commands: a job goes in as a tree, its commands and its toolchain, and a result comes out
│   ├── farmlang/                 the facts a gate farm keeps of a language, as plain data, the names of the toolchain and dependency kinds behind them and how each dependency kind's cache lays out its files
│   ├── farmwire/                 the protocol between the farm server and its caller: the handshake, the authenticated frames, the frozen messages, the lease, run and queue messages and the pairing
│   ├── filewatch/                the file watcher over fsnotify, which `internal/fswatch` names for lym's own packages
│   ├── jsonkeep/                 keeps the JSON keys a Go type does not declare: the merge a record rewrite runs, and the functions of a type that holds such keys itself
│   ├── lymrelease/               a signed release: its manifest and signature, the release key and pin, the plugin tar, mirror and tree hash, the serial, the release directory's reader and writer, the verified-release check and the install
│   ├── netdirs/                  the names of the release, peer and farm directories, files, ports and accounts
│   ├── netlog/                   the module's debug, info and warning lines and their output, carried into functions lym hands in
│   ├── peerengine/               the machine-wide peer record and what a connection teaches it, what a machine says of itself on a link, this machine's key for each peer, the loopback ports pinned per accepted hub and the policy file a serving process reads
│   ├── peerservice/              the peer service's network side: discovery on the tailnet, the announcements by which joined machines find each other on a local network, the exchange two joined machines learn each other through, the link between peers, over the tailnet, the operator's SSH login or a third machine that relays, the release and creel mail it carries, and the encrypted farm connection it keeps per hub between two linked machines
│   ├── spawn/                    the module's process starts, logged through a function lym hands in
│   ├── sshdest/                  the parser of an SSH destination into its user, host and port
│   └── tailnet/                  the reader of `tailscale status --json` and the pure decisions over its status: which peers discovery dials and answers
├── internal/actionconfig/        the hub-wide `action.yaml` config: the scripts an action on the board may run, each with its command, its timeout, whether only the operator may release an action that names it and whether it replaces lym, a leaf
├── internal/actionengine/        the run of a board action's script: the detached runner with its locks, level prime and run record, the keeper that starts the next action, settles the running one from that record and gathers the reports, and the stop of a running one
├── internal/actioncli/           the `lym action` group with the verb `stop` and the hidden runner verb `run`, and the hub wiring of `internal/actionengine` that the prime's dobby and the runner share
├── internal/adoptcli/            the adopt CLI command (`lym adopt`, the takeover of beam projects or root, and the runs under them, from another machine)
├── internal/agentconfig/         the hub-wide `agents.yaml` config: the skills each role lym starts loads, and the effort of its Claude sessions and their subagents by role and model, a leaf
├── internal/agentname/           the sole former, parser and validator of agent names (`<shortname>:<slug>:<role>`), a stdlib-only leaf
├── internal/agentprompt/         the launch prompt of a spawned agent, composed from its opening stencil with the edit directive of its engine and the parent directive its caller chose
├── internal/audittask/           what the verbs that file an audit share: the prime-only rule, the audit task's body from its stencil, its board fields, and the filing and release
├── internal/autonomyengine/      the autonomy module each dobby runs with auto on, acting through `lym` verbs as children: the triage agent's start over the triage lines its dobby hands it, the timed intake, the board tidy's note removals and the draft offers
├── internal/beamcli/             the beam CLI command (`lym beam`, the making and starting of beams from board project entries, and the wiring of their dobby, the prime's carrying the hibernate request and bringing back the Slack relay)
├── internal/dobbyengine/         dobby, the daemon of a self-driven beam worktree: it starts released tasks, its own and those of each root-driven beam it drives, drives their batten runs in passes, asks those beams' landings and spawns the board-tidy agent and a beam's describer agent, and one dobby of the machine at a time reflects over the friction notes several runs handed on; the prime's also concludes the intake agent and trims the build caches of the hub's languages and squashes the board branch's history daily behind `fabric.bolt_squash`, expires the records store's archive tags on origin daily behind `fabric.origin_archive_tag_retention_days`, and tells the orch of an account whose login runs out within two days, and every dobby sends its own orch triage lines for the covered notes under its beam, or with auto on hands each line, and its intake and tidy lines, to the autonomy module
├── internal/boardcli/            the board CLI command
├── internal/specverb/            the read-only verb that prints one deployed spec, the one text of a job several roles share, such as `lym board entry-types` and `lym beam triage-rules`
├── internal/hubboard/            the opening of a hub's board: `hubboard.OpenSession` for anything a person or an agent asks for, with every check of the calling session, `hubboard.OpenFiling` for what a run itself files, and the `board` module's config with the layout and foreign-hub seams set
├── internal/boardengine/         the board domain kernel
├── internal/hubevents/           the hub's event record in Bolt: one JSON line per event, appended under the board's write lock and committed alone with digest.md, the rendered last day of important events, pruned by age, replayed by line id, and read by span; it owns the importance mark, and the web log beside the record, one line per web search or page fetch an agent asked for
├── internal/hubissues/           the GitHub issues of the hub's own repository that `lym board intake` lists, reads, comments on and closes, with each issue's trust verdict from its authors and when each of its texts was last edited
├── internal/intakeagent/         the intake agent, which takes the hub repository's open issues onto the board in its own window, its record of the strand and the issues it works, and the record of the issues waiting for vetting
├── internal/triageagent/         the triage agent, which bundles a triage line's notes into tasks in its own window, its start, and the triage record its dobby concludes it from
├── internal/pullrequest/         the run's pull-request record and its GitHub calls, for PR-Review, Finalize and pair teardown
├── internal/reviewcli/           the review CLI command (`lym review <branch|pull request number>`, which files and releases a review task)
├── internal/reviewtask/          the review task: a sampler task over a branch origin already holds, and the read of whether its branch or pull request still stands
├── internal/cleanupcli/          the cleanup CLI command (`lym cleanup`, the routine cleanups of the hub prime's leftover state, a dry run by default)
├── internal/buildcache/          the trim of the shared build caches of the hub's languages, such as the go command's GOCACHE, of entries unused for a day, run by `lym cleanup --apply` and by the prime's dobby daily and after a landing
├── internal/fabriccli/           the fabric CLI command (git coordination of code and records)
├── internal/fabricengine/        the fabric domain kernel
├── internal/gatecli/             the gate CLI command (`lym gate test`, the tier runner: the hub's test tiers over a scope, slotted, bounded, counted and logged; `lym gate status`, the holders of the hub's gate slots, the worktree's waits and the farm; `lym gate farm`, the hub's gate farm; `lym gate report`, the machine's run records totalled per slug, gate key and host, beside each slug's gate fixer episodes and each test package's cost baseline; `lym gate red-first`, the tests the worktree's diff adds or changes, run once on the merge base's code; `lym gate baseline raise`, the stated rise of test packages' cost or test count; `lym gate timed-host-rule`, the rule on the host of timed gate calls)
├── internal/gaterun/             the machinery of one tier attempt that `lym gate test` and the farm server share: the tied child shell, the CPU watchdog, the memory guard, the process cap, the quiet watch, the memory cap lines, the prebuilt `lym` and the stray-file check
├── internal/farmlive/            tests alone: the farm tests that need a built `lym`, those that install or push a release and those of what a run does around its commands
├── internal/gatecore/            `lym gate test`'s decisions outside the farm as functions from plain facts, with no I/O, tested as table rows at tier0: a call's scope shares and diff bases, the tests a gate key holds, whether a tier starts its tests or reuses a green pass, the shared build, and how a detached call's front and runner answer and exit
├── internal/helpcli/             the help CLI command (`lym help [<command>...]`, `lym help index`)
├── internal/shortcutcli/         the top-level operator shortcuts (`lym a`, `lym s`, `lym p`, `lym r`) from one embedded file
├── internal/idecli/              the ide CLI command
├── internal/ideengine/           the ide domain kernel
├── internal/ideconfig/           the hub-wide `ide.yaml` config: the files a VS Code window lym opens shows on start, per place, and whether a markdown file opens rendered
├── internal/pairteardown/        the one sequence that ends a pair: quiet wait or the skip's run-lock wait, refusal probe, owned-process end, loop and reed session end, then fabric removal
├── internal/reedcli/             the reed CLI command
├── internal/reedengine/          the reed domain kernel (overlay + strand bookkeeping)
├── internal/reedengine/render/   pure display-vocabulary leaf (Anchor, Display, ValidateDisplay)
├── internal/relayengine/         the run relay each dobby runs at every level: run posts and dobby lines to the orch, the answerer, holds and user notes
├── internal/forwardfile/         the forward files the relay and the autonomy module mail an orch about an item, an instruction from stencils over the item's text quoted as data, and the pruning of those past their retention
├── internal/reportcli/           the report CLI command (`lym report convergence`, the convergence report, `lym report timing`, the timing report, `lym report cost`, the cost report, `lym report raddle`, the predicted-against-actual cost of each filed Sketch, `lym report replies`, the read-only count of creel's expected replies, `lym report landed`, which lists archived runs and extracts one run's kept records, `lym report fixers`, the tally of archived runs' gate fixer episodes, and `lym report digest`, a span of the hub's event record summarized by entry with the wakes and batched events per class, `--important` for the events that matter, prime only, and `lym report stretch`, what the hub did in a stretch of time, from any worktree of the hub)
├── internal/reportengine/        the report domain kernel (finished runs, wakes, stops, repairs, review rounds and landings and the orch's settle times per stop class for convergence, per-run time, waits, attempts and stop settlers for timing, per-cell dollars, hours and cost fits from the runs' usage records for cost, each filed Sketch's predicted cost against its parts' actual cost from the raddle store for raddle, read from git objects, and the per-role count of creel's expected replies, read from the creel log, and each archived run's per-row tally of its gate fixers' outcomes and time, read from the kept gate fixer records, and the hub digest, a span of the hub's event record grouped by entry beside the board, with its wakes and batched lines per class)
├── internal/stretchengine/       the figures of `lym report stretch`, computed from records its caller read: the stops by class, hold and settler, the orch's turns by starter, the gate per machine, the runs in flight, the held starts, the fixes the installed build lacks and the calls the orch recorded, hour by hour, and the hours that stand out from those around them
├── internal/hindsightcli/        the hindsight CLI command (`lym hindsight`, filing and releasing the darn task that audits what the hub did in a stretch of time, prime only)
├── internal/hindsightengine/     the hindsight task: its slug, its report directory and its body from the stencil
├── internal/retrocli/            the retro CLI command (`lym retro`, filing and releasing the darn task that audits landed runs from their transcripts, prime only)
├── internal/retroengine/         the retro domain kernel (the last retro's stamp, the landed runs a retro covers under its cap, and the retro task's body and board fields)
├── internal/rewritecli/          the rewrite CLI subtree (`lym rewrite new|divide|check`, the tools of a repository-wide rewrite of comments and doc files, and `lym rewrite reflow|swap`, two mechanical edits of the files a caller names)
├── internal/rewriteengine/       the rewrite domain kernel (the rounds, a round's plan of blocks and areas, the comment readers per language, the check of a finished block, the measurements of finished blocks with the rate taken from them, and the reflow of Markdown and the swap of a word)
├── internal/orchcli/             the orch CLI command
├── internal/orchengine/          the orch domain kernel (config, stencil renders, persisted state, cycle state machine)
├── internal/orchroute/           the orch lookups below `orchcli`: the orch paths, the liveness of a worktree's orch, its strand name and the walk to the orch a notice goes to (`Destination`, `Asker`)
├── internal/selfreportcli/       the selfreport CLI command
├── internal/selfreportconfig/    the hub-wide `selfreport.yaml` config: whether agents file LoomYard issues, propose them on the board or do neither
├── internal/selfreportengine/    the selfreport domain kernel, filing LoomYard bugs to LoomYard's own repository only
├── internal/shuttleengines/      the engine registry: the named engines a shuttle config builds into a set, and the only production importer of a concrete engine
├── internal/operatoragent/       the spec and opening prompt of the agent session a status-bar agent button starts through `lym shuttle agent`
├── internal/operatorcommand/     the `%lym` sign, the closed set of commands the operator gives lym in a conversation, and their parser
├── internal/shuttleparity/       the per-seat comparison of the engines' launch manifests: the seat catalog, the manifest report behind `lym shuttle manifest`, and the parity tests over every seat and launch-spec producer
├── internal/hardenshed/          the Hardener campaign's engine: live gate, sandbox hubs, sandbox reaper and round rows
├── internal/shedengine/          generic outer phase-FSM: walks one flat producer list, honoring resume, crash-recovery, and pause at producer granularity
├── internal/shedtransient/       the one translation from lower-level failure classifications into the shed engine's transient mark
├── internal/seatengine/          the seat runner: starts, joins, probes, resumes and stops a chair and its advisors over shuttle, each seat in its own strand
├── internal/shedadapters/        the Shed engine adapters (Weaver, the Burler review and fix row producers, MultiLLMProducer, and the Bouncer) over shuttle/weaverengine/burlerengine/seatengine
├── internal/loomcli/             loom's cobra module: the session bootstrap, arming `internal/shedverbs`' generic status and pause verb bodies, and mounting `internal/sheddriver` for `lym loom drive`
├── internal/loomcore/            the `lym loom` verbs' decisions as functions from plain facts, with no git, process or file I/O, tested as table rows at tier0
├── internal/loomshed/            loom's own row-name constants and producer constructors over `shedengine`
├── internal/loomrecipe/          assembles the `*shedengine.Shed` of the tapestry, arras, darn, pawl, sampler, motif and raddle recipes from their embedded files, and expands tapestry's `Motif` block from motif, the recipe that makes a sketch, the decision record, and tapestry's `Arras` block from arras, the rows after Discussion
├── internal/shedrecipe/          the engine registry — the name to `ShedProducer`-constructor mapping a recipe loader resolves each row's `Engine` against
├── internal/shedbuild/           the recipe file format's loader and builder — decodes a recipe document and assembles the producer-definition list the shed engine already consumes
├── internal/shedverbs/           the generic step/status/pause/goto cobra verb bodies shared by every module that arms a `*shedengine.Shed` onto a CLI subtree
├── internal/sheddriver/          the shed layer's Go driver: its settle loop, rule table and hand-back, the tackler agent call, and the `shed` config module, told its paths and seams by the arming module
├── internal/shedcli/             the `lym shed` subtree, whose one verb `seed` writes a run's first seed
├── internal/runpusher/           the background pusher of one push target: its start conditions, spawn or in-process host, push loop, parent step and exit protocol
├── internal/pusherspawn/         the one start of a detached pusher process, shared by `internal/runpusher`, `internal/fabricengine` and `internal/boardengine`: detached, registered under the hub's owner, its standard error in the target's stderr file
├── internal/pushledger/          the machine-local ledger of owed pushes and unpushed landings, one entry per push target
├── internal/statuscommit/        the shared per-transition status commit core (skip while mid-merge, commit hard-errors, start the worktree's pusher) that `loomcli` and `battencli` wrap
├── internal/statuspane/          the pane mechanics the runs overview and the gate checklist share: a redraw-in-place pane loop and a lock-free cache of a polled state file, which the runs overview also reads the orchs' states through
├── internal/landingshed/         landing's general ShedProducers, the PR-Review row and Finalize, shared by reference across producer lists
├── internal/rowsession/          the one interactive agent session of a run's row: found live, resumed or started, saved through the caller's own record, and stopped, for the Sampler-Session and PR-Review rows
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
├── internal/driftcli/            the `lym drift` commands (`check`, `amend`, `capture`, `defer`, `status` and the hidden `capture-child`) and the worktree wiring over `internal/driftengine` that they share with a run's Drift rows
├── internal/envconfig/           the hub-wide `env.yaml` config: the environment variables lym exports to gate tiers and the shared build, Drift capture and compare, and agent sessions, with a machine layer that wins name by name
├── internal/languageconfig/      the hub-wide `language.yaml` config: the skills every code role loads after its own (a run narrows them to its task's languages), the hub's structure-aware rename tools the implementer prompts render, and the commands that prove those tools run before a batch with a symbol rename begins
├── internal/langtable/           lym's shipped language table: one row per language with its files and gate facts and the adapter kinds behind them, the closed set of kinds per concern, and the sole parser of the embedded table file
├── internal/lenses/              the `lenses.yaml` config: the lens and fan library burler, tapestry and darn read, holding only the names a repo tuned while the template, with the language layers a hub picks laid over it, supplies the rest, and the fan key grammar tapestry and darn share
├── internal/mergeresolve/        the merge-in and LLM conflict-resolution engine that the producers of `internal/landingshed` call
├── internal/frictionengine/      the friction reflection agent's launch spec and prompt over the notes several runs handed on, and the scan of the hub friction directory's `runs/<slug>/` layout; a dobby starts and settles the agent, and no loom row, halt or stop runs one
├── internal/hubgeom/             the hub-mode told-geometry teller that converts a resolved `lymcwd.Location` into each engine's geometry struct, and builds a worktree's reed engine and the shuttle runner over it
├── internal/standalonegeom/      the told-mode geometry teller that builds each engine's geometry struct from told absolute path strings
├── internal/cliwire/             the shared standalone/hub wiring resolver for the standalone-capable CLIs, the layer that runs after `preflight.ResolveMode` has chosen a mode
├── internal/hubreconcile/        the hub config walk run once after a binary change, by the first start verb, verb outside `lym config` that loads the loom, arras or motif config, or `lym config` `--set` or `--unset` of an autonomy cell that needs it: build stamp, hub lock, reconcile and commit of every worktree's config
├── internal/preflightshed/       the general `Preflight` `ShedProducer` over `internal/preflight`'s tier-1/tier-2 checks, shared by reference across producer lists
├── internal/preflight/           orchestrator-agnostic tier-1/tier-2 precondition checks (geometry, worktree-pair cleanliness, Fabric readiness/sync) + the shared Report result type
├── internal/lymcwd/              cwd resolution entry gate (the sole owner of cwd resolution, nothing else)
├── internal/dotgit/              the one `.git` parser (git dir, common dir, repository test, walk-up to a worktree root) and the in-process config listing, a stdlib-only leaf
├── internal/codefence/           the scanner that finds the fenced code blocks of a markdown text, shared by the parsers of records, plans, board bodies and instruction files, a stdlib-only leaf
├── internal/markdownquote/       the quoting of any text in markdown as a fenced block or a code span that the text cannot close, a stdlib-only leaf
├── internal/durfmt/              the duration formats the status panes and the timing report share, minute-resolution for growing times and second-resolution for closed spans, a stdlib-only leaf
├── internal/pacedwait/           the waits of a loop between two looks: a pause for a timer or a change that keeps two wakes a least time apart, the wait that doubles while nothing moves, and a sleep that ends with its context, a stdlib-only leaf
├── internal/consoletitle/        the one join of a console window's title, `<T#> [<hub shortname>:<P#>] <name>` or `ORCH [...]` with a missing part left out, shared by VS Code and terminal windows, a stdlib-only leaf
├── internal/machinename/         this machine's name, read from the machine file in the per-user config directory before the hostname rule (the hostname cut at the first dot and lowercased), the sole reader of the hostname and of that file, a leaf over the standard library and `internal/standalonestate`
├── internal/machinecli/          the `lym machine name` command, its seams and the owner sweep, `lym machine start`, which brings back what this machine owns in every live hub, keeps the desktop launchers and starts the peer service and the own-user farm server, `lym machine setup`, `lym machine release key` and `lym machine release trust`
├── internal/peercli/             the `lym peer` command: `start`, `slots`, which changes the machine's pool of run slots alone, `ram-root`, which shows or sets the size of the farm server's RAM root, `disk-root`, which shows, sets or empties what it keeps on disk, `gaming`, which sets how many threads a WSL farm may use and the programs that lower that and its slots while they run, `join`, which opts the machine in and records its role, relaying between two peers included, and links it with a machine named by SSH destination or found on the local network, `leave`, `block`, `forget`, `keep-off`, `list`, the far end `admit` of a join over SSH and the forced command `link`, which relays a peer's SSH session to the peer service, thin calls into `lymnet/peerengine`
├── internal/versioncli/          the `lym version` command: the running lym's build and the serial of the release this machine holds
├── internal/netstate/            lym's resolver of the per-user state directory it hands to the release and peer packages, and the lock a signing deploy holds there while it installs and signs
├── internal/machinesetup/        the report of what this machine lacks for lym and its live hubs: lym's own programs, each hub's language rows' programs, the claude program, the GitHub token and the Claude accounts, each with its fix
├── internal/sleepjournal/        the machine's suspends and hibernates read from systemd-sleep's journal entries, spawning no process, a stdlib-only leaf
├── internal/lymdirs/             the two directory-name tokens (`_lym` durable, `.lym` ephemeral), a leaf that imports only the network module's names
├── internal/buildinfo/           the ldflags-stamped build channel and the worktree a dev build was made in, a zero-import leaf
├── internal/buildvcs/            the running binary's VCS identity, a stdlib-only leaf
├── internal/standalonestate/     target-path-to-hash8-and-state-directory derivation, also resolving the per-user config directory, a stdlib-only leaf
├── internal/segmentcolor/        the loom segments, lym's color palette and its tmux colors, a stdlib-only leaf
├── internal/selfexec/            the self-re-exec helper a long-lived pane process calls on a changed binary, and `LymBinary`, the one lookup of the running lym binary for a pinned or spawned command, which refuses a test binary; `EnvWithLymFirst` puts that binary's directory first on a shell command's PATH; a leaf over the standard library and `internal/logger`
├── internal/gopanic/             starts a goroutine whose panic goes to the catcher its context carries, so a panic in a pass a dobby runs in process halts that run and does not crash the dobby, or, for a group of goroutines, to the one that waits for them; a stdlib-only leaf
├── internal/runproc/             the owner record of a run's detached and long-lived processes, one file per process under the run's slug or the hub scope, and the one sequence that ends them, a leaf over the standard library, `internal/proc`, `internal/state` and `internal/logger`
├── internal/fswatch/             the names lym's packages use for the file watcher of `lymnet/filewatch`, a leaf
├── internal/configengine/        shared config resolution
├── internal/yamlengine/          the edits, merges and checks of a YAML config document against its template, and the expansion of its environment markers, with no file I/O
├── internal/envsource/           the environment config values expand from: a directory's `.env` file with the OS environment laid over it, a stdlib-only leaf
├── internal/stencil/             the fill of a markdown template's markers, which fails on a marker left unfilled
├── internal/logger/              the log lines on stderr and in the durable trace files, with the trace ID a process shares with its children
├── internal/loggerconfig/        the `logger.yaml` config: how long and how many trace files are kept
├── internal/fsx/                 atomic file writes and the guard on relative paths
├── internal/state/               locked reads and writes of typed JSON records, which keep the keys a type does not declare
├── internal/proc/                process starts with no window or detached from their parent, and memory caps, on Linux and Windows, and the reads and signals of processes, most of them on Linux only
├── internal/gitexec/             shared git operations
├── internal/toolfloor/           the git and tmux version floor and its version-line parser, a stdlib-only leaf
├── internal/gocmdenv/            the `GOTOOLCHAIN=local` and `-mod=readonly` pins of a go command run on a worktree's module, a stdlib-only leaf
├── internal/gitmark/             a mark of what a git worktree holds at one moment, and the named differences between two marks
├── internal/gitrepo/             typed Repo over one local git checkout: go-git for local reads, gitexec for remote-auth/mutation
├── internal/githubclient/        GitHub token resolution, caching, and authenticated *github.Client construction, the token's own login and the credential directory — no other per-operation wrappers
├── internal/lock/                shared file locking, refusing a lock file in a tracked tree
├── internal/lock/oslock/         the plain OS file locks `internal/lock` builds on, for a lock file that never sits in a checkout
├── internal/lymtemp/             lym's per-user temp root in the system temp directory, one locked run directory per process and the sweep of dead owners' run directories and of session directories whose owner path is gone, a leaf over the standard library and `internal/lock/oslock`
├── internal/gateslot/            the hub-wide pool of gate slots: file-lock slots, holder records, the inherited-slot environment and wait records, the test packages' cost baselines and the run record's test count findings
├── internal/cardverify/          the runner of a plan card's `**Verify:**` lines, behind `lym gate card-verify`: a gate call runs unslotted, any other line takes one slot under a timeout
├── internal/parentlock/          the per-branch parent lock: one record valid while its owner process lives, a ticket queue and compare-and-release
├── internal/tendercli/           the `lym tender` commands (`pause`, `resume`, `revive`, `status`, `held` and `reap`) and the network gate every lym process in a hub runs under
├── internal/tenderengine/        the pause, resume, revive and status sequences over seams: the entry, the grace, the Esc, the resume line and the revive line
├── internal/hibernatecli/        the `lym hibernate` commands (`request`, `cancel`, `status`), their hub wiring, the prime dobby's carrier, the `systemctl` spawn, and the hub pause and confirmation `lym beam stop --all` runs
├── internal/hibernateengine/     the hibernate request file, the submit, cancel and status sequences, and the carrier the prime's dobby runs the request with, over seams
├── internal/hibernateconfig/     the hub-wide `hibernate.yaml` config: whether the wake from a `lym hibernate request` lifts that request's own hub pause
├── internal/viewconfig/          the hub-wide `view.yaml` config: the hub view's layouts
├── internal/hubview/             the hub view's loopback server, its trust checks, layouts, panels and board writes
├── internal/viewcli/             the `lym view` CLI command (`open`, `serve`) and the hubs it hands the hub view
├── internal/reportconfig/        the hub-wide `report.yaml` config: the run count a cell of `lym report cost` needs before it shows figures, and the days the hub's event record keeps a line
├── internal/hubregistry/         the machine record of hubs in the hub directory under the per-user state directory, which maps a hub's shortname to its path, creel socket and repository, over `internal/state` and the Bolt shortname record
├── internal/sandboxhub/          whether a run session of one hub may write another hub's hub-wide config, create tasks, set a task's profile, release a draft task, change a run status and reopen a done task or project on its board, pause, resume and revive its runs (a piecer excepted for runs) or defer a run's drift baseline, the deferral also admitted to the owning hub's orch, from the owning hub's `creel.sandbox_hubs`, bar a write of the other hub's `creel` config, over `internal/hubregistry` and the Bolt shortname record; which hubs a dev build may bring up and write the hub-wide files of; the closed table of verbs `lym sandbox` runs on such a hub, the judge that admits a typed request of a row and its config write rules, the host runner of a row's lym child and the in-process reader of a sandbox task's records
├── internal/sandboxcli/          the `lym sandbox` command, which reads its command line into a request of `internal/sandboxhub`'s table and runs the admitted row
├── internal/creelconfig/         the hub-wide `creel.yaml` config: the shortnames of the hubs whose orch this hub obeys, and the shortnames of the hubs of the machine this hub owns as sandboxes
├── internal/creelcli/            the `lym creel` commands (`post`, `inject`, `interrupt`, `read`, `inbox`, `log`, `hubs` and the hidden `daemon`, `hook-read` and `hook-wait`), their hub wiring, the delivery adapter over reed and shuttle, the Go client with its reply probe, and the peer service's machine mail over the hubs' daemons
├── internal/creelengine/         the per-hub message daemon: the journal-folded pool of mail and queued injects, sender identity, reminders for a strand without hook delivery, the per-strand mail flags, the tool-boundary and Stop claim, the idle waiter and bell, injects, holds, the removed-holder sweep and the socket protocol, over a delivery seam
├── internal/slackcli/            the `lym slack` commands (`login`, `setup`, `start`, `stop`, `away`, `back`, `inherit`, `status` and the hidden `relay`, `hook` and `toggle`), their pane check and hub wiring
├── internal/slackdeploy/         the hub's deploy as the Slack relay reads and releases it: what a deploy would install, the operator's release of it on the board and how the released action ended
├── internal/slackengine/         the per-hub Slack relay: the Web API client, the Socket Mode connection, the machine's credential file and the hub's setup, forwarding, away, channel-map and relay-state files, the push-woken inbound read of each orch's channel with its relay commands, the outbound read of mail for SLACK, and the relay's run loop and double-fork start
├── internal/output/              shared JSON output
├── internal/modelspec/           model-spec parser + models.yaml registry leaf
├── internal/runprofile/          the hub's named run profiles in profiles.yaml: template, layered-load spec, loader and lookup
├── internal/pattern/             PATTERN directive leaf (anchor PATTERN.md and the rendered PATTERN.local.md inlined per role) + format checker
├── internal/friction/            the Tier 2 friction-note directive leaf, consumed by weaver, burler, and loom
├── internal/shell/               provider-invariant pane-shell mechanics leaf (pwsh + posix)
├── internal/shellguard/          the one neutral table of the guards lym installs against shell commands, rendered by each engine
├── internal/commentlint/        the comment line lint: fixed-column wraps and over-long lines in the `//` comment blocks a diff creates, over a told worktree and base
├── internal/helplint/           the help text lint: command help texts, read from a told worktree's source, over the byte cap the repository declares with `//lym:help-cap`
├── internal/patternlint/        the PATTERN headroom lint: growth of the overview past its headroom line, over a told worktree and base
├── internal/notebooklint/       the Jupyter notebook lint and strip: a notebook a change touches that holds outputs, and the clearing of its outputs and execution counts, over a told worktree and base
├── internal/tierlint/           the test tier lint: a test file whose functions do not each name one tier through `tiergate.Require` (`tiercheck.Require` in the network module), over one file's source or the test files a told worktree changes against a told base
├── internal/impactset/          the impacted-set command a gate key's `diff` scope runs: the packages a diff reaches over the import graph, plus the `//lym:guard` tests and the `//lym:seam` tests over edited packages, or a fallback reason to run the full verify
├── internal/testcost/           the cost line a test binary prints once its tests have run, and its sole parser: counts of the costly operations its tests made and its CPU time
├── internal/testcover/          the per-test coverage engine of `cmd/testtiming -redundancy`: runs each test of a package alone under a coverage binary and judges contained and removable tests
├── internal/testreach/          the tests a diff adds or changes, and each package's count of tests and subtests, found from the file contents of both sides; runs no git
├── internal/dotnetimpact/       the `dotnet` scoper's derivation: the test projects and test classes a C# diff or a card's targets reach, by type-name closure over the source, or a fallback reason to run the tier whole
├── internal/importimpact/       the import closure every import-reading scope kind shares: a diff's or seeds' test files by a language's row and import reader, the drops of tool output and the whole fallbacks
├── internal/pythonimpact/       the `python` scoper's import reader over `internal/importimpact`: the modules a Python file imports, read with its own lexer, and the pytest test functions a diff changes
├── internal/typescriptimpact/   the `typescript` scoper's import reader over `internal/importimpact`: the specifiers a TypeScript file imports, read with its own lexer, resolved as TypeScript's bundler resolution does through the tier's tsconfig paths, and the tree settings that run a derivation whole
├── internal/jsonc/              JSON with comments and trailing commas, as VS Code settings and tsconfig files are written, turned into plain JSON
├── internal/rustimpact/         the `rust` scoper's derivation: the Cargo workspace members a Rust diff or a card's files touch and the members depending on them, read from `cargo metadata`, or a fallback reason to run the tier whole
├── internal/runplan/            the run-plan state and batch machinery an implementer embeds and calls: plan fingerprint and file hashes, recorded partition, batch records, the batch report contract, dispatch re-resolution and plan-conflict record, post-batch checks, digest, card gates and verify-failure record, told its paths and each refusal's way forward by the implementer
├── internal/weaverengine/       Weaver, the cold-start implementer with model escalation
├── internal/weavercli/          Weaver's cobra module, mounted on the root: `lym weaver reset`
├── internal/verifytree/         the one plan-verify function: clean-tree check, verified-tree record and running marker, used by landing, Weaver's gates and the row verify gates
├── internal/verifyrun/          in-process shell-command runner behind `internal/verifytree` and `internal/cardverify`
├── internal/unusedimports/      the import remover kinds' code and the step that removes the unused imports of the files a branch changed, just before the formatting: checks the removal with one run of each distinct build step of those files' languages, commits it or puts it back; `gate.unused_imports.remove: true` turns it on
└── internal/sourceformat/       the formatter kinds' code and the format step a run's code-writing rows run once their gates have passed: formats the files a branch changed, commits the rewrite and records the formatted trees a green pass carries to; `gate.format: false` turns off the step, the formatting of the files a card gate's cold fixer left, and the formatting of a rewritten block's source files by `lym rewrite check`
```

`cmd/lym` is `package main`;
everything else is in `internal/`.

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
The `ly:cli` skill carries that index.
Which commands count as invocable, and so carry one,
is in the `internal/clihelp` package documentation.
A tree walk in `cmd/lym/clitree_test.go` pins the form of `Use`, `Short` and `Long` beside the audience.

`main` and the tests share `run(args, stdout, stderr)`.
It builds a fresh root, runs it through `clihelp.RunRoot` and returns the exit code;
a test passes one buffer as both writers, so it neither spawns a binary nor traps `os.Exit`.
A test drives one module without the cobra root through `clihelp.Execute(<module>.Command(), out, args)`,
or through `clihelp.ExecuteIn(<module>.Command(), cwd, out, args)` at an explicit working directory.
`clihelp.ExecuteIn`, `clihelp.RunRootCtx` and `clihelp.WrapRunCtx` carry an explicit cwd or an existing context
into a command's execution,
and a handler reads the cwd back via `lymcwd.CwdFrom(cmd.Context())` instead of the process working directory.

All commands print JSON: `{"ok":true, ...}` on success, `{"ok":false,"error":"..."}` on failure (exit code 1).
On a terminal, an `operator` command prints each envelope line as a short summary, rendered by `output.Summary`.
The global `--envelope` flag keeps the JSON on a terminal,
and output that is no terminal, such as an agent's or a script's, always gets it.
By the same rule an `operator` command prints each logged warning on a terminal as one short line:
what is wrong, in which hubs, and the one command that fixes it.
`-v` and `--envelope` print the whole log line there,
and the trace file of a run inside a lym worktree holds it.

## Modules

User-facing modules each get one `lym <module>` namespace:

- **board** — the task-tracker board, which is also the roadmap (`internal/boardcli` + `internal/boardengine`).
  One `board.json` store holds every entry, and each entry is a task, a note, a project or an action; only a task has a run.
  `board.types` and `board.labels` are maps from label to description;
  `lym board labels` prints both in file order.
  `board.default_recipe` names the recipe a task with no recipe field runs, `darn` in the template.
  `board.bundled_fixes_project` names the project bundled fixes go to, none in the template;
  the autonomy module offers the orch each draft task in it on its own.
  A Sketch, or any discussed note whose decision record is stored, becomes a task only as a raddle run's entry,
  which a plain `lym board promote` of it makes.
  `lym board raddle <slug>` prints the approved proposal from the raddle store on the Bolt.
  Prune removes the store once neither the Sketch nor any entry it filed is on the board.
  `lym report raddle` still reads it from the board branch's history,
  but once `fabric.bolt_squash` has folded the days, that read can miss a removed store or give a wrong filing time.
  An entry's `dossiers` names the dossiers it came from, and a task or project that names an open one closes it.
  `lym board dossier <slug>` prints the report, stored on the Bolt as `dossier/<slug>.md` until prune finds no entry naming it.
  `lym board intake` lists the open issues of the hub's own GitHub repository not yet on the board.
  It imports one as a note or folds it into an entry, and it closes noise with a stated reason.
  The hub's repository is the one its recorded binding names, else its origin remote.
  Intake never goes through selfreport.
  `lym board intake start` starts the intake agent, which triages every open issue in its own window.
  `lym board triage start` starts the triage agent over one triage line's notes, as the Autonomy section says.
  The board bounds that agent's strand to its listing's four outcomes.
  Intake trusts the account of the hub's token and each login `board.intake_trusted_logins` lists, none in the template.
  A run's PR-Review session also acts on the pull request comments of those accounts.
  Only the operator sets that key: `lym config` refuses it from every agent session, the orch's included.
  An issue any other account wrote to stays open on GitHub and off the board:
  the agent sees only its number, and the `[dobby intake]` line names it as waiting for the operator's vetting.
  Once the operator has vetted it, the operator or the orch imports it as an ordinary note,
  with `"vetted_comments"` set to the number of comments the operator read.
  The import is refused when the issue now holds another number, so a comment added after the vetting is read first.
  It is refused too when a text of the issue was edited since the issue was first named as waiting,
  After such a refusal the operator's own import counts edits from it,
  and an agent's does so only when it passes the refusal's time as `"reread_since"`.
  While the prime's `beam.autonomy` is on, the prime's dobby lists the open issues every `beam.intake_interval_min`
  and starts the agent when one was written wholly by trusted accounts; at every level it concludes the agent.
  A listing with more untrusted open issues than one intake takes, those already named included, is a flood:
  it starts no agent, trusted issues included, and the orch hears of the flood once.
  A note whose `recur` names a period, `daily`, `weekly` or `monthly`, is a chore:
  the board gives it the built-in type `chore`, handle letter C, and its tasks carry the type label it had.
  At every level the prime's dobby has the board file one released task from it for each UTC period,
  a week being an ISO week, and the task's slug is the note's with the period's key appended, such as `upkeep-2026w51`.
  The task's `chore` field names the chore.
  A parked or done chore files none, a period the dobby was down for gets none, and the triage leaves a chore out.
  A chore's `recur_at` sets the day and time it files at instead:
  `06:00` for a daily one, `Monday 06:00` for a weekly one and `15 06:00` for a monthly one, the last day of a shorter month.
  Both the time and the period are then local to the machine whose dobby files,
  and the last time that passed while that dobby was down is made up once, at its first check.
  A change of `recur` or `recur_at` files nothing for a period that already has its task.
  The listing, the README and the hub view show each chore's period, last filing and next filing.
  Only the operator or an orch sets `recur` or `recur_at`, reopens a done chore or changes what one files.
  Any session clears `recur`.
  An older lym does not know the type: it refuses a change to a chore and files none of its tasks,
  so update lym on every machine of the hub together.
  The write that releases a task labelled `research` files its follow-up note, a `user` note that waits on the task,
  unless an open `user` note already waits on it; the task's `followup` field names the note.
  An evaluation of a goal, a study under profile `groundwork`, a task that reviews a branch
  and a task whose `followup_off` is true get none.
  The task's run writes the note's body, which stamps `followup_written`,
  and cannot close the note or take its `user` label.
  A task given up or removed takes a note nobody has written with it.
  An action names one script of `action.scripts` in its `script` field and waits on other entries through `depends_on`.
  It stands outside every project, in the Actions section of the README and the board page
  and among the root's own entries in the hub view.
  Only the operator and an orch write one, and it is released as a task is.
  The prime's dobby starts a released action once what it waits on is done, one at a time and in release order,
  on the machine that owns the prime.
  A pause of the hub, an adopt hold and an open front task of the prime each hold that start; no run cap does.
  While the script runs, every landing into the prime's branch, every batten `Land` row, a hibernate and a hub pause wait,
  so a script that needs hours, such as a long measurement, is better run as a task in a worktree of its own.
  A detached runner pulls the prime, waits until origin holds its tip and runs the script there with `timeout_min` as its limit.
  It records the outcome, with the script's log beside it, under `.lym/action/` in the Bolt checkout.
  The action settles as `done`, with the commit it ran at, when the script exits 0 and leaves HEAD alone,
  and otherwise as `failed` with the step and the reason.
  A pause, an adopt hold or a front task that comes before the script starts leaves the action released,
  and so does a runner that dies before then, as in a reboot.
  The third run in a row whose runner dies so settles the action as `failed` instead, naming the file with the runner's output;
  a release by hand starts that count again.
  A failed action holds what depends on it until someone releases it again, since nothing runs a script twice by itself.
  `lym action stop <slug>` ends a running action's script on the machine it runs on,
  and the action settles as `failed`, naming the caller;
  only the operator and an orch may run it.
  Set `replaces_lym: true` on a script that installs lym: its action is `done` only once the prime's dobby runs the installed binary,
  or 30 minutes after the script succeeded, and at once where the dobby cannot re-exec; the report then asks for a restart.
  The dobby tells the orch once of each action that is done or failed and of each draft whose waits are all met.
  A failed action comes with the end of the script's output, its log and the entries still waiting.
  For a script with `operator_release`, a failure and such a draft also get a user note on the board for the operator, without any output, which lym closes once the action moves on.
  Set `operator_release: true` on every script whose tracked code agents change
  and that is not trusted with the operator's rights, since the script runs with them.
  Only the operator then releases an action that names it, in the hub view or in a shell outside any lym session,
  or with `%lym deploy` in Slack for the script that also sets `replaces_lym` ([Deploying from Slack](../guides/slack-app.md#deploying-from-slack)),
  and a later change of its script, waits or held tasks by another session makes it a draft again.
  A lym call the script makes passes as the operator's, so without that setting such code could release another action or write this config.
  A script must call no lym verb that waits for the land lock or for the parent lock of the prime's branch:
  its own runner holds both, so the call waits until `timeout_min` ends the script.
  An action whose script has `holds_landings: true` may name tasks in its `holds` field,
  and none of them lands before the action is done.
  The hold stands from that write until the action is done or removed, or the task is taken off the list;
  a draft, parked or failed action holds too.
  A merge of a held open task moves the hold to the entry the merge keeps,
  and is refused when that entry is no open task or is a front task, unless the merge removes the action too.
  A held run works as usual up to `Finalize` and waits there with no lock held, outside the landing queue and every batch.
  It keeps its worktree, its driver and its session, and its board status shows the action's handle.
  It takes no run place, so the tasks the action waits on can start.
  A board that does not read holds the landing until it does.
  A hold written after `Finalize` last reads the holds, right before it lands, does not stop the landing,
  and no hold stops a pull request the operator merges on GitHub.
  A held task whose parent is a beam on another machine is held once that machine has pulled the board.
  An older lym does not see the holds, and a run's driver started before the update can land a held run.
  Before you make the first action with `holds`, update lym on every machine of the hub
  and let every driver started before that end, or restart it.
  LoomYard's own deploy is an example of such a script, in the hub's `action.yaml`:

  ```yaml
  scripts:
    deploy:
      command: ./update-plugins.sh
      timeout_min: 120
      operator_release: true
      holds_landings: true
      replaces_lym: true
  ```

  An action that names `deploy`, waits on the tasks to ship and holds the tasks that need the new version
  installs lym between the two.
  Its `timeout_min` must cover the release gate that the script runs.
  Keep the prime free of untracked files that git does not ignore, since the script refuses a dirty tree and the action then fails.
  For a command after every landing, use `landing.deploy` instead; an action runs a script at one chosen moment.
  The README renders tasks in sections by Running, Ready (waiting on nothing open) and dependency layer;
  the entries of one layer can run in parallel.
  It then renders one section per note type label, Operator steps, Sketches and then Dossiers first and Chores last,
  and leaves out every section with no entry.
  No done entry stands in the README or a project's file; `lym board list`, `get` and `find` still show it until a prune.
  Each section is one numbered table that links each slug to its design doc.
  A discussed entry's row also carries a `Sketch` link to the decision record `decision-<slug>.md`,
  and the row of an entry that came from a dossier a link to the dossier's stored report.
  Every open project, the root included as `P0` with its file `project-root.md`,
  has a section that splits its entries the same way and nests the projects under it,
  each with its own slug, age, owner and entries.
  The root's section comes last.
  A beam project's heading ends in `BEAM`, then `root-driven` or `self-driven`;
  `lym board list --text` shows the same word in a column of its own, and `lym board get` prints it as `driven`.
  The README's Settings section shows the settings an operator acts on, as read on the machine it names:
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
  `claude.pacing.orch_reserve` is the least percentage the account is kept past.
  Of the admitting accounts, the pick weighs the five-hour room against the weekly headroom per hour to the weekly reset,
  so the account with more of its week left takes more sessions.
  A five-hour window an account's plan lacks never binds, and counts as full room.
  The forecast is tuned by `claude.pacing.five_hour_target`, `claude.pacing.orch_reserve`, `claude.pacing.rate_span`,
  `claude.pacing.minimum_active_time`, `claude.pacing.fallback_cap`, `claude.pacing.fallback_from`, `claude.pacing.horizon`
  and `claude.pacing.weights`.
  A worktree's creation only checks that its account setting resolves, and picks nothing.
  Dobby starts a task's run only while its account admits a session, and reserves the room for the run's first launch.
  A task held for room shows the account and its forecast in its dobby line.
  A resume stays on the account its run directory records.
  When a task's account changes, its first one included, a detached `lym board rerender` shows it on the rendered board.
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
  A project may state a goal with checks in its body and carry a `budget` of hours, runs and evaluations,
  and of the evaluations in a row without progress that stop the work,
  in the form `lym board policy goal` prints; `lym board goal <slug>` shows them with what is used.
  Its `end_pull_request` says whether the project's beam lands through a pull request the operator approves.
  The operator approves the goal with `lym board approve-goal`, or in the pane of the project's goal interview,
  and from then on alone changes any of these.
  With the approval they choose the level the project is worked at, manual, auto or full auto, the default,
  which the board keeps in `goal_level`.
  The README, the project's file, `lym board list --text` and the hub view mark such a project with `GOAL:`
  and where the goal stands: not approved yet, working towards it, reached, or stopped and by what.
  All but the list also show the goal itself and how many of its checks have passed,
  and the project's file and the hub view each check's latest answer and what is used of the budget.
  The board counts each run started under an approved goal, and refuses a start once a limit is reached.
  It refuses one too while an open `user` note of the project states a step the goal waits for,
  and the project is on hold until the operator has closed that note.
  The hours of the budget leave out the time in which nothing could work, which the board keeps in `goal_idle`,
  and they stop counting when the project is done.
  `lym board accept-check` records a should accepted as good enough, with the independent agent that agreed.
  An evaluation, a task lym files under an approved goal, answers each check with `lym board answer-goal`,
  and the board settles from the answers whether the goal is reached or the work has stalled.
  A note's `goal_need` says whether the goal is reached without it;
  one that can wait becomes no task before then but on the operator's word or in the polish round.
  That round starts once per approval, when an evaluation first meets every check:
  the board marks the open bugs and enhancements that can wait as needed, and keeps the round in `goal_polish`.
  Agents use the board through the `ly:board` skill.
  A session keeping it for the operator follows the `board-policy` skill:
  every role that works on the board's entries, the orch among them,
  and the board agent the prime's `board` status-bar button opens for a short talk about one or a few entries.
  Heddle renders that skill into every worktree from lym's own policy and the rules the hub adds with `lym heddle set`.
  The skill is an index: `lym board policy <topic>` prints the rules for each kind of step,
  and `lym board intake rules` prints intake's.
- **view** — every hub of the machine on one page in the browser (`internal/viewcli` + `internal/hubview`).
  `lym view open`, run from a hub's worktree, starts the machine's server when none runs and opens that hub's page;
  `lym view serve` is that server.
  Its page has the layouts Now, Runs, Board, Hubs and Settings, the last to set the hub's config.
  `lym board open` opens the Board layout of that page.
  See [the hub view](../guides/hub-view.md).
- **config** — bare `lym config` lists modules and verbs.
  `lym config <module>` edits that module's config.
  `lym config preset <language>`, run from the prime, writes the language row's preset into the hub's default layer.
  The preset is the hub config a new hub of the language starts from, such as its language with a build step, its tier and its lens set.
  In a hub that has another language, it lists the language beside it with a tier of its own,
  and leaves the other's tests and builds.
  `lym config reconcile` reconciles all module config files against their live templates.
  It is a dry run by default, and `--apply` writes atomically.
  Seed-only modules, such as `models`, are the exception:
  their file is materialized once when absent and never rewritten, since the operator owns it.
  `lym config reconcile --layer default` seeds absent board files sparse.
  It prunes but never fills a present board file that is not seed-only.
  For a seed-only board file such as `profiles.yaml`, it carries a template change in and keeps the operator's values.
  The change is made against the template base `<module>.template-base` beside the file.
  With `--apply`, run from the prime, it commits the changes in the Bolt checkout.
  `lym config <module> --set key=value` (repeatable) writes config values with no editor, for scripts and agents.
  A key under a module's declared open map adds or rewrites one entry.
  For example, `lym config board --set labels.quarry="glyphs and the quarry index"`.
  A key that takes one value or a per-round list is written as a list when its value starts with `[`.
  `loom.review.reviewer_model` and `arras.plan.reviewer_model` are such keys.
  For example, `lym config arras --set 'plan.reviewer_model=["opus[medium]", "sonnet[high]"]'`.
  A bracketed value is a list of scalars or of mappings,
  and a mapping there nests a list or mapping only under a key where the template's own list does,
  such as `tiles` in `view.layouts`.
  `lym config <module> --unset key` (repeatable) removes a key, or one entry of a map, from the layer's file the same way.
  For example, `lym config gate --unset gates.harden-live-copies` removes a retired gate key.
  A `--set` or `--unset` value the module's own loader refuses, such as a list given to the single-model `arras.plan.model`,
  is refused with the key named, and the file is left as it was.
  A task session's `--set` or `--unset` of `beam.autonomy` or `beam.autonomy_cells` is refused in every layer of its hub.
  A module resolves key by key through its layers.
  The embedded template comes first, then the repo default at `<BoltDir>/_lym/config/<module>.yaml`.
  The worktree's sparse file follows, and the untracked local override at `<anchor>/.lym/config/<module>.local.yaml` is last.
  The prime has no worktree file: the repo default is its tracked config, P0's,
  so `lym config <module>` in the prime writes that file.
  See [internal/configengine](../../internal/configengine/doc.go).
  A module's machine keys also take a machine override.
  Examples are `gate.slots`, `gate.tier_parallel`, `gate.farm.tier_parallel`, `codex.sandbox_mode` and `fabric.branch_prefix`.
  The override lives at `<BoltDir>/.lym/config/<module>.machine.yaml` and is never tracked.
  It is written from the prime beside the local override.
  `lym config --layer default|worktree|machine|local` picks the layer a verb addresses,
  and `lym config <module> --resolved` prints the merged result with each unit annotated by its layer.
  A board task's `run_settings` reach the pair's local layer at batten's Seed-Child.
  The `Categories` of each module's `ConfigSpec` bound them.
  A task's `profile` names a run profile in the hub-wide, seed-only `profiles.yaml`.
  Seed-Child writes the profile's block for the task's recipe under the task's `run_settings`.
  A task naming no profile takes its recipe's default profile,
  or `light` when its Discussion was approved and `light` holds a block for the recipe.
  The starting profiles are the ladder `speed`, `light`, `solid` and `wide`, plus darn-only ones:
  `docs` for documentation changes,
  `research` for studies, whose writer commits a report under `docs/research`,
  `groundwork` for a study of whether something can and should be built, whose report becomes its board entry, a dossier,
  `driver` for trials, walks and test drives against a real hub,
  whose Sonnet writer commits a report of what it ran and recorded there,
  and `evaluation` for the tasks lym files to evaluate an approved goal.
  No starting profile or default covers `pawl`, a beam's run.
  `lym config profiles --set <name>='<json object>'` adds or replaces one whole profile,
  and a dotted key such as `docs.darn.loom.code.max_bounces=0` sets one value inside it.
  See [internal/runprofile](../../internal/runprofile/doc.go).
- **fabric** — the sole git-coordination module over the code and its records (`internal/fabriccli` + `internal/fabricengine`).
  It covers clone (the hub creator), dual-worktree add/remove, reconcile, status, prune and cleanup.
  Coordinated checkout switches code and records together and re-points junctions.
  Records content-sync is commit, push, pull, sync and diff;
  in the prime, push, commit and sync push the records side only.
  `push` reports an unpushed code branch as `code_push_skipped`.
  `git-push` runs git push with the arguments after `--`, behind the check for secrets every push of lym's passes.
  The merge and conflict lifecycle is `merge-in`, `merge`, `merge-stage`, `merge --continue` and `merge --abort`.
  It mirrors git's own exit codes and surfaces conflicts as unified, worktree-relative paths.
  `merge-stage` marks resolved paths so `--continue`'s index gate can pass.
  It is the only route for a conflict under a wired junction name, which git refuses to stage through.
  CLI surface is `lym fabric clone|add|list|remove|checkout|pairs|reconcile|prune|cleanup|unwire|shortname|anchor|status|commit|push|git-push|pull|sync|diff|merge-in|merge|merge-stage`.
  `clone` takes the records URL first with the code URL optional.
  When omitted, the code URL is derived from the code binding recorded on the records main branch.
  `clone` also takes `--shortname` to record the repo's shortname as `.lym-shortname` on the records main branch,
  and `shortname [<shortname>]` prints the recorded shortname or records one on a hub that has none.
  `status` shows the uncommitted changes of both sides (`Fabric.Status`);
  `diff` reports the side-labelled changes since a given code SHA (`Fabric.Diff`).
  `pull` fast-forwards the records first, then fetches and inspects the code.
  A code branch that is only ahead of origin, as during another run's landing, is left as it is,
  unless origin rewound it.
  When the code remote was rebased or force-pushed, it re-anchors the records' correspondence to it where that is safe.
  `remove` also deletes the pair's local task branch once both worktrees are gone.
  It deletes the branch only when its work is pushed or landed on the recorded parent;
  otherwise it keeps the branch and gives a reason in the result.
  The envelope reports the outcome as `code_branch_deleted` and `code_branch_kept_reason`.
  `--force` never overrides that check.
  Without `--force`, `remove` refuses a pair whose removal would lose uncommitted changes,
  commits only a detached HEAD holds, or unpushed work in a submodule,
  and it keeps a task worktree git itself refuses to remove.
  A pair a checkout left on another branch also loses the slug's own code and records branches,
  which the envelope reports as `own_branch`, `own_branch_kept_reason` and `own_sibling_branch_kept_reason`.
- **ide** — one-shot VS Code launcher.
  `lym ide spawn <prime>` opens the hub workspace `<hub>/<RepoName>.code-workspace`
  (the prime, `Bolt` and every pair, those under beams included).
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
  The generated `tasks.json` holds an on-demand `reed attach` task and a `board open` task,
  reached through "Tasks: Run Task" or the seeded key bindings.
  No task runs on folder open, so opening a worktree in VS Code starts no session and no `claude`.
  lym launches `code` with no flag and records no workspace trust,
  so a task window opens in VS Code's restricted mode, which runs no workspace task and applies no restricted workspace setting.
  An agent can rewrite a task worktree's `.vscode/` files, so the operator declines VS Code's trust prompt there.
  Trusting the hub's or a beam's workspace marks every folder it lists trusted, its task worktrees included.
  `lym ide spawn` and batten's Seed-IDE row write this config.
  `lym ide spawn` regenerates `tasks.json` on every spawn, overwriting an untracked one.
  In an existing `settings.json` it sets only the window title and colour keys lym owns.
  The title bar takes the project's colour:
  green for the prime and a task under it, and a beam's recorded `beam_color` for the beam and a task under it.
  The activity bar takes the worktree's own colour, which a task picks avoiding its siblings'.
  `window.title` is the console title, read from the board when the config is written:
  `<T#> [<hub shortname>:<P#>] <slug>` for a task, and the orch's `ORCH [<hub shortname>:<P#>] <slug>` for a beam.
  The prime's is the orch's `ORCH [<hub shortname>:P0] root`, naming the root project rather than the worktree.
  The shortname is lower case,
  and `<P#>` is the handle of the beam above the task, else of its project, else the root project's `P0`;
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
  It also binds `ctrl+alt+a` to run the `reed attach` task, `alt+shift+9` to run `board open`
  and `alt+shift+0` to run `beam start`.
  Both verbs report the outcome in their JSON result.
  A user-level binding applies in every VS Code window, so the keys reach reed in any hub.
  They write only between their own markers,
  and a file they cannot merge safely is skipped with a reason and never fails the verb.
  VS Code opens only when the operator runs `lym ide`, never from batten.
- **selfreport** — files bugs and enhancements against `Knatte18/loomyard` via go-github through `internal/githubclient`.
  `lym selfreport create <title>` files one.
  The operator's own shell may always run it, and an agent's session only as the hub's `selfreport.agent_issues` allows:
  under `off`, the default, it is refused;
  under `ask` it is refused too, and `lym selfreport propose` puts the report on the hub's board as a `user` note
  with the command that files it;
  under `send` the agent files the issue itself.
  `lym selfreport content-rule` prints the rule on what a report may hold.
  Both verbs search the report and refuse an agent's that holds a known form of secret, a home path, the login name,
  or the name of the hub's repository, its owner or a board entry;
  for the operator only a secret is refused, and the rest are warnings.
  Its one automatic caller is a dobby's friction reflection agent over the notes runs handed on,
  and no Go code files an issue itself.
  It files LoomYard bugs only, from whatever hub lym runs in;
  an issue about another repository is filed to that repository's own issues.
  Credentials resolve from `GH_TOKEN`/`GITHUB_TOKEN` first, then from the `gh` CLI (`gh auth token`), which is optional.
  Both verbs take `--body` text or `--body-file` (either takes `-` for stdin), `--attach` and `--label`, which defaults to `bug`.
  `--attach` appends a file's contents under its base name, so evidence from a run directory outlives its worktree.
  `--body` text that is one line naming an existing file is refused; use `--body-file`.
  An agent's hub is the one its name carries, whatever directory the call runs in.
- **reed** — **the window to the world**:
  tmux overlay + **strand** bookkeeping + render.
  Its packages are `internal/reedcli`, `internal/reedengine` and `internal/reedengine/render`.
  It hosts every managed process as a strand in a window of its own or its group's.
  It persists to `.lym/reed.json` (`lym reed up|add|remove|status|list|attach|switch|resume|watchdog|down`);
  `lym reed add` places a strand `--anchor own-window` by default.
  Every strand carries a hierarchical full name (see the `internal/agentname` package documentation).
  The name is mirrored into its pane title and Claude session name,
  and exported to its process as `LYM_STRAND_NAME` and `LYM_PARENT`.
  `list` is the hub-wide name directory.
  `reed attach` and `reed watchdog` are this module's registered interactive-handoff exceptions
  (see the `internal/clihelp` package documentation):
  `attach` hands the operator's stdio to a `tmux attach-session` child,
  and `watchdog` is the detached per-hub daemon that repairs name drift and reaps.
  Every fallible step of either runs pre-flight, on the envelope,
  and only the terminal-handover or daemon tail is exempt from emitting JSON.
  The watchdog also keeps the status bar's sync and farm fields and each session's Slack and autonomy state.
  `add` and `attach` boot this worktree's session when none is up, as `up` does, with no persisted strand relaunched.
  Every other reed verb refuses on a cold worktree.
  See the `internal/reedengine` package documentation.
- **shuttle** — run **one** LLM agent as an interactive tmux strand over the file contract
  (`internal/shuttleengine` + `internal/shuttleengine/claudeengine` + `internal/shuttleengine/codexengine` +
  `internal/shuttleengine/bashlookup` + `internal/shuttleengine/batchingnudge` +
  `internal/shuttleengines` + `internal/shuttlecli` + `internal/shuttleparity`;
  `lym shuttle run|open|agent|manifest|state|await|await-forks`).
  `lym shuttle agent --name <name>` starts the agent session a status-bar agent button opens,
  an unawaited interactive run session.
  Its opening prompt names its hub, its worktree and the board entry it serves or the prime,
  with the agents.yaml skills of the agent role and the hub's language skills.
  Its window closes when the session exits, it is refused under a pause,
  and it carries no operator instructions over from an earlier session.
  It and `lym shuttle open --role` join a typed name's words with dashes and lower them,
  and refuse a name still outside the role grammar, naming the rule.
  `lym shuttle manifest <seat>` prints the launch manifest each engine writes for one seat of the seat catalog
  and exits non-zero when the Codex manifest lacks a compared item of Claude's;
  it starts no session, runs no plugin hook or sandbox probe, and keeps no manifest copy.
  `lym shuttle open` starts a named session with no turn in its own window, which closes when the session exits,
  and each repeatable `--skill` is loaded in its one first turn.
  In a hub an opened Claude session carries creel's hook delivery and the creel trust sentence,
  so mail reaches it through its hooks,
  and an opened Codex session runs under the lym Codex home with no shell guard and no creel hooks.
  `--model` takes a model spec naming the engine, model and effort;
  `--list-models` prints the model registry's aliases with their engine, model and default effort,
  and the output names the engine, model and effort the session got.
  Every session shuttle launches, run or opened, starts in its engine's bypass mode unless the caller passes `prompt`,
  which an interactive session accepts.
  lym's tokens live in `lym-credentials` under its per-user state directory.
  `lym shuttle run --advisor <model>` gives that one run Claude Code's advisor tool with the named model,
  an alias such as `opus` or a full model id;
  no lym config key sets an advisor, and the codex engine refuses one.
  A launch spec's context cap bounds the session's context in tokens:
  the claude engine writes it as Claude Code's `autoCompactWindow` setting
  and refuses a cap below 100k, the smallest window Claude Code enforces,
  and the codex engine passes a compaction limit below the cap as `model_auto_compact_token_limit` on the launch line.
  `lym shuttle await <path>... [--cap]` is the read-only capped wait on one or more files,
  which any agent can run to keep its cache warm, with no hub or git repository;
  its cap defaults to the caller role's keep-warm cap from `claude.yaml`.
  `lym shuttle await-forks [--cap]` is the same wait over the forks the calling agent session spawned:
  a reviewer, fixer or writer that waits inside it takes every fork's result in one turn.
  For a run whose spec names a `ForkTargetDir`, the fork audit names what changed in that worktree's git state
  between the forks' start and the end of this wait;
  the Claude engine records the start through the hidden `lym shuttle hook-fork-target`.
  That engine also refuses such a fork its edit tools, and a shell write outside a `.scratch` directory.
  `lym shuttle state` is read-only:
  it lists the session state of each running run
  (busy, idle-done, idle-stalled, idle-fresh, asking, dead or unknown, with its cause, since and history),
  in shadow mode where no stop or notice depends on it.
  A run ends with the outcome `done`, `died`, `timeout` or `api-error`.
  A spec with `APIErrorRetries` re-sends a turn the provider's API ended on an error that many times,
  then ends the run `api-error`;
  a spec without it re-sends such a turn once after the stall has stood for a fixed bound,
  then ends the run `api-error` when the re-send does not clear it.
  A usage-limit stall, like a held turn end's limit, goes to the account switch instead:
  the session is relaunched under another account or waits for the limit's reset, and gets the turn once more.
  A turn end the engine reads as a model the provider does not know, Claude's `model_not_found`,
  ends the run `api-error` at once,
  and so does a start whose skill-load hold read its cap of API errors, after the hold's back-offs.
  Any other turn end without every output file never ends a run, whatever the agent's reason:
  `Wait` holds it and keeps polling the same agent until the outputs exist, the pane dies or the deadline passes.
  A turn end that would end a run, or start its gate's evaluation, is held too
  while creel's `awaits-reply` reports the run's strand awaiting the reply to a question it asked,
  so the reply starts a turn in a live session.
  An autonomous run notifies its parent, as creel mail to the orch,
  once per held turn end, once per permission or input dialog its pane still shows 150 s after its newest ask,
  and once per edit loop.
  Claude Code denies some unanswered dialogs by itself after two minutes, so such a dialog is never notified.
  An edit loop is one file edited back to content an earlier edit of it undid
  `shuttle.edit_loop_edits` times within `shuttle.edit_loop_window_s`;
  an edit back to content the file held earlier, such as a restored break, undoes the edits since and never counts.
  An interactive run is answered in its pane.
  A line typed into a run's pane goes through `lym creel post`, `lym creel inject` or `lym creel interrupt`,
  never a shuttle verb.
  A run whose spec sets a deadline notice also notifies its parent when the run deadline is the notice's lead time away,
  and asks its session to commit and write down its state;
  a deadline that then moves out by more than the lead is warned about again.
  A turn end with outstanding work is waiting, not held, unless its only outstanding work is background shells.
  A gated run holds those at once with an output file missing;
  with every output file present it counts done once they pass the shell wait bound,
  after telling the agent to read them.
  An ungated run holds them once they pass the shell wait bound.
  `Attach` waits on a held run instead of respawning beside it.
  `died` is narrow:
  it means a strand reed still tracks has a pane that is not alive,
  the provider never came up inside the startup window,
  or the provider's process is proven gone behind a live pane shell,
  where the run is `done` instead when every output file exists.
  A strand gone from reed's table, as after `reed down`/`remove`, a deleted or rebuilt `reed.json` or a renamed worktree,
  is reported as a mechanism failure carrying the run's identity, never as `died`,
  because the agent's process is often still working in its pane.
  The exception is a handle whose own `Stop` removed the strand,
  which ends `died` and is recorded as stopped unless the files show the run done.

  The engine's guardrails hold in every run mode with no switch, except where stated:

  - On the in-process `Agent` tool, the one guardrail denies a call that sets `isolation: "worktree"`,
    so Claude Code makes no git worktree under the worktree's `.claude/worktrees/`.
    Every other subagent or fork runs and shows in the session's own pane.
    The dobby's orphan scan skips a worktree under a `.claude/worktrees/` directory,
    so one made by hand is never torn down as a lym pair.
  - `AskUserQuestion` is denied when the run is autonomous (`Interactive: false`, the default).
  - `python`, `python3` and `python3.<minor>` in command position are denied, a version check included.
    `shuttle.deny_python` (on by default) switches this off, also for running sessions,
    since the hook reads it on each matching call through the hidden `lym shuttle hook-python-allowed`.
    Switching it off does not lift the refusal from the `foreign-script` guardrail in a run session of a hub
    whose language rows all list source extensions and none is `python`.
  - A raw module-wide `go test`, `go build` or `go vet`, a raw `go test` over the `tmux` or `llm` tier,
    and any command naming the gate-slot or strand-name environment variable are denied.
    The session is steered to `lym gate test`, and to a package-scoped compile check `gate.refuse_raw` does not refuse.
  - An `rm` on a computed path (a command substitution or a variable expansion among its own arguments) is denied,
    so no permission dialog stalls the run.
  - `sed -i`, `perl -i`, `ruby -i`, a redirect, heredoc or `tee` into a source file,
    and an inline or heredoc python, perl, ruby, node or php script that holds a file write call are denied.
    The steer, which the python deny also carries, is to read a file with Read and change it with Edit or Write.
  - A headless `claude` launch with `-p` or `--print`, whose work shows in no pane, is denied;
    the session is steered to a subagent through the `Agent` tool.

  The engine announces each deny it installs to the session's system prompt,
  and every Claude session it launches with a run directory also gets the creel trust sentence,
  so it follows `[creel]` mail from its hooks.
  Both arrive through one `append-system-prompt.txt` file, named by `--append-system-prompt-file` on launch and resume.
  What every session of a worktree shares comes from the worktree's heddle-rendered `.claude/settings.local.json`:
  Claude Code's `attribution` with empty commit and pull-request texts,
  so a landing's credit block stays the one credit,
  prompt suggestions off, which the idle read needs,
  and claude.ai connectors, Claude Code's bundled skills and its `Workflow` tool off.
  Every settings document the Claude engine writes, a run's and an opened session's alike,
  holds only what differs per session or role.
  While the `claude.session_scope` block is on, it scopes what the session loads, over the user's and the repository's settings:

  - An installed plugin is on only when the session preloads one of its skills,
    so the orch and the board session get the `ly` plugin in every hub and a writer does not.
    A plugin that is on lists all of its skills.
  - The `claude.session_scope.skills_off` list is off,
    and so is the `board-policy` project skill in a session that does not preload it.
  - Every session but the orch's gets no auto-memory and no git status block,
    and is denied each agent type of `claude.session_scope.agents_off`, so its Agent tool lists none of them.

  Every agent keeps the same tool set, the Agent tool included.
  The skills a session loads come from the hub's `agents.skills`, by the config role its spec names,
  followed by `language.skills` for a code role,
  which in a run are narrowed to [the languages the task touches](../languages/README.md#the-session-group);
  a launch whose model-spec names no effort takes `--effort` from the `agents.efforts` table by role and model.
  The appended prompt tells the session the explicit `effort` each Agent tool call takes,
  the skills a subagent's brief names, and that each fresh subagent's brief forbids `cd`.
  The settings set `CLAUDE_CODE_SUBAGENT_EFFORT`, so a subagent whose call names no effort still runs at the role's.
  The worktree's `.claude/settings.local.json` carries the efforts table's default as `effortLevel` and as that variable,
  so a session started by hand in the worktree runs at it.
  The engine sets the prompt-cache TTL per role on launch, resume and open
  from `claude.prompt_cache_ttl` and `claude.prompt_cache_ttl_roles`
  (template: 1 hour for `orch`, 5 minutes for every other role).
  `claude.keep_warm_cap` (template 250s) and `claude.keep_warm_cap_roles` set the per-role keep-warm cap beside them.
  Subagent, fork and helper requests take the role's TTL too, so a fork reads its parent's cache.
  Claude Code backgrounds a subagent's foreground Bash call after 180 seconds unless its cache is one hour,
  so a role under one hour is told in its appended prompt to keep gate calls out of its subagents and forks;
  an opened session in a hub with no board carries no appended prompt and is not told.
  While the `claude.batching_nudge` block is on, the hidden `lym shuttle hook-batching` runs
  after each `Read`, `Grep`, `Glob`, `Bash`, `Edit` or `Write` call.
  Above the block's context threshold it adds one line naming the breach and quoting the rule
  on a chain of single lookups, a sliced read of a short or already-read file, or a chain of edit-only messages.
  A subagent or fork is judged on its own transcript, context and nudge count.
  The hook never denies a call, and the block's switches and thresholds are config.
  While `shuttle.edit_loop_edits` is above 0, an autonomous run's file edits,
  `Edit` and `Write` on claude and `apply_patch` on codex, run the hidden `lym shuttle hook-edit` for the edit-loop notice.
  Every Claude run, and every opened session in a hub, runs the hidden `lym shuttle hook-web`
  on `WebSearch` and `WebFetch`, which logs the query or URL with the strand, its task and the session id
  in the hub's web log beside the event record;
  it never holds up or denies the call, and Codex sessions carry no such hook.
  While a permission dialog or question of a Claude run is open, the end of each tool call runs the hidden
  `lym shuttle hook-ask-end`, so the session stops reading as asking once the call that raised it has run.
  The ask of a denied or timed-out call stands until the call's whole batch has ended.

  The provider is swappable behind an **engine** seam;
  the engine is picked from the registry by the `shuttle.engine` key, or per run by a model-spec naming it.
  The registered engines are `claude` and `codex`.
  `codex` drives the Codex CLI's TUI:

  - It runs under one shared lym Codex home
    (`codex.home`, linked to the operator's own login and sessions, its folder trust rendered by lym),
    with `-a never -s` and the mode `codex.sandbox_mode` settles.
  - `codex.sandbox_mode` is a machine key the hub's machine override may pin.
    `auto`, the template's, probes Codex's sandbox at each launch and runs `workspace-write` when it starts,
    `danger-full-access` with a warning when it refuses to start,
    as on a machine whose bubblewrap cannot create a user namespace,
    and refuses the launch when the probe itself cannot run.
    An explicit `workspace-write` refuses the launch where the sandbox cannot start, naming the cause.
  - Under `workspace-write` the writable roots are the records checkout (none outside a hub),
    the checkout's git dir and the common git dir it links to, so a session in a linked worktree can commit,
    and the folders of `codex.writable_roots` that exist (template: the host's Go build cache).
  - It loads skills as SKILL.md files the model reads by absolute path under `codex.skill_roots`.
  - It installs the shell guard rows of the `shellguard` table with Codex's own steer and notice texts
    (`apply_patch` in place of Read, Edit and Write).
    The python row is in every launch and asks the hidden `lym shuttle hook-python-allowed` on a match,
    its notice following `shuttle.deny_python` at launch.
    The push row is in every launch.
    The publish and `lym fabric git-push` rows follow their switches, the refuse-raw row a non-empty `gate.refuse_raw` list,
    and the `lym-dir-outside-anchor` row an anchor that is a subdirectory of the worktree root.
    The `foreign-script` row is installed and announced in every launch that is not interactive
    when the hub's language rows all list source extensions.
  - An autonomous launch also denies `request_user_input` and `request_user_input_async`.
  - While the `codex.batching_nudge` block is on, `lym shuttle hook-batching codex`
    judges the thread's exec cells by Claude's rules and hands the line over as context, never a block.
  - While `shuttle.edit_loop_edits` is above 0, an autonomous launch runs `lym shuttle hook-edit codex` on `apply_patch`.
  - A run in a hub carries creel's hook delivery and the creel trust sentence:
    mail arrives after a tool call and at a turn end, and an idle session is woken through `codex queue`.
    An opened session stays a pane-mail strand.
  - The launch line carries as `developer_instructions`, in this order,
    the deny notice with the creel trust sentence, the subagent passage, the heddle passages,
    the user's Claude instruction files, the instruction-file pointers, the skill listing and the plugin contexts.
    A launch whose setting reaches the 128 KiB argument cap is refused naming the largest item.
  - The subagent passage always has each fresh subagent's brief forbid `cd`.
    It and `agents.default_subagent_reasoning_effort` carry the effort `agents.efforts` gives the role
    when `codex.efforts` lists it, and `agents.max_concurrent_threads_per_session` carries `codex.max_subagent_threads`.
  - The user's Claude setup is the global `CLAUDE.md` and each `CLAUDE.md` above the repository root
    with its `@` imports expanded, the skills the session scope turns on,
    and the context of each plugin `SessionStart` command hook of a plugin it turns on,
    each hook bounded by its own timeout, or by `codex.plugin_hook_timeout` when it sets none.
  - `project_doc_max_bytes` is raised to the size of the files Codex reads from the checkout root down to its anchor,
    never below Codex's own default, and `CLAUDE.md` is a fallback instruction file.
  - heddle's `codex-file` render writes `AGENTS.override.md` opening with `AGENTS.md` and never carrying `CLAUDE.md`,
    and the pointers name each `CLAUDE.md` Codex does not read itself, bar the one beside that render.
  - It has no fork audit, and the model registry's `sol`, `astra` and `luna` aliases name it.

  `lym shuttle run --model` takes the model spec `lym shuttle open` takes,
  so an alias picks its engine from the model registry and the bracket the effort;
  the engine validates both.
  `lym shuttle run --skill`, repeatable as on `lym shuttle open`, sets `Spec.Skills`,
  so a run started by hand preloads skills, and under the session scope turns their plugins on.
  `Spec.Version` is an engine-validated version pin with no CLI flag; set it with the model-spec notation's `v=` param.
  A prompt deferred behind the skill-load turn that no turn start carries is typed again
  at a held turn end, or when `Attach` takes over the run.
  Starting a run returns only once its provider is past its startup gates.
  A provider that never comes up is torn down (run dir and last pane capture kept)
  and reported as an error from `Start`, or as `died`/`timeout` from `Run`.
  See the `internal/shuttleengine` package documentation.
- **orch** — the hub orchestrator hosted as an interactive Claude session
  in a reed strand of the prime worktree or of a beam, cycled before its context fills
  (`internal/orchcli` + `internal/orchengine`; `lym orch stop|status|refresh|distill|withdraw|rules`,
  in the prime and in any beam).
  `lym beam start` first ensures the worktree's `runs` strand, which runs `lym batten overview` as the beam's window,
  named `beam: prime` or `beam: <slug>` opened with the beam's board handle as in `P1: beam: <slug>`;
  `stop` leaves it.
  A failure to add, replace or record it is a warning on the bring-up report naming `lym beam start`, never a stop.
  The orchestrator has a window of its own,
  and the session's windows run the beam window, agents, shell.
  A detached watcher has the session write a handoff,
  then clears it and resumes it from that handoff (`refresh`) or compacts it in place (`distill`),
  never clearing or compacting without one.
  See the `internal/orchengine` package documentation, and Autonomy below for the levels the orch works under.
- **weaver** — the implementer module (`internal/weaverengine` + `internal/weavercli`; `lym weaver reset`):
  loom's `Weave` row runs it, building each batch as one cold reed strand per attempt
  and climbing the `weaver.ladder` model ladder when an attempt fails.
  It consumes the flat card-list plan through `internal/planparser`;
  the plan format is pinned in the blocks `contracts/stencils/loom/loom-block-plan-*.md`,
  which the Plan producer's stencil `contracts/stencils/loom/loom-template-plan.md` includes.
  `internal/batcher` groups the cards into batches by the `batcher.profiles` entry `weaver.batch_profile` names,
  by default the `dag` profile, the dependency-graph batchifier with each batch priced as a cold session.
  Weaver runs the batches in the order returned and records the partition in `state.json`;
  `internal/runplan` holds the run-plan part of that file and the batch machinery.
  After the last batch, the plan-level verify runs the `weaver.verify_gate` key's call through `internal/verifytree`:
  a failure is rerun once, and one that survives goes to a cold verify fixer on the next ladder rung.
  A failure no source edit can fix, such as a call the host refused, stops the row with no fixer.
  A batch gate that judged no code stops the row with no further attempt,
  and the re-entry records the batch done once its checks, its gate and the row's own gate entries pass.
  When only budget findings stand, some naming a landing the branch lacks,
  the batch gate and the plan-level verify each merge the parent branch and run again;
  a merge that conflicts stops the row for the run's parent.
  `lym weaver reset` starts a stopped run over from its start commit and the plan it started with,
  and keeps the task branch's old tip under a local tag.
  The board status and the batten overview show the implementer beside the row, as `Weave · Weaver`;
  the shown implementer is display only, and every decision reads the row alone.
  Under that row the batten overview lists the batches:
  how many are done and left with the tokens they used,
  then each batch with its card count, its cards and whether it is done, running or waits,
  with how long it took or has run and its tokens.
  Under each batch come Weaver's attempts, each with its state, time and tokens.
  Tokens show fresh beside cache reads, and are read every 30 seconds.
  See the `internal/weaverengine` and `internal/weavercli` package documentation,
  and [implementer-spec.md](../../contracts/specs/implementer-spec.md), the contract of that row.
- **planparser** — the sole parser of the on-disk flat card-list plan format
  (`_lym/plan/`, see [loom-plan-spec.md](../../contracts/specs/loom-plan-spec.md));
  no other package reads that tree directly,
  and it also declares where that tree *is*:
  the worktree-relative form (`PlanDirName`/`PlanDirRel`)
  and the absolute told-anchor form (`PlanDir`/`PlanOverview`), with the caller supplying the anchor path
  (`internal/planparser`).
- **planglyph** — the sole owner of every `quarry.Repo` call (`Open`, `Resolve`, `EncloseAt`, `DeltaGit`)
  and of the package-level `quarry.Name`, plus the resolve-backed validation pass:
  its plan gates call `planparser.ValidateFormat`/`Validate` and append only resolve findings (`internal/planglyph`).
  Every quarry repository it opens runs its git through `gitexec`.
- **planindex** — the cgo-free seam over `planglyph`:
  the plan gates' finding types, `ErrQuarryUnavailable` and the `Index` and `Delta` interfaces
  a package receives instead of importing the package that links tree-sitter (`internal/planindex`).
- **help** — cobra's help command, replaced:
  `lym help [<command>...]` prints a command's help and refuses a word that names no subcommand,
  and `lym help index [--audience <audience>]` prints a one-line-per-command index of the running binary,
  filtered by the `audience` annotation every invocable command carries
  (`internal/helpcli`; the renderer is `clihelp.RenderIndex`).
  See the `internal/helpcli` package documentation.
- **shortcuts** — `lym a` (`lym reed attach`),
  `lym s` (`lym adopt --here --no-orch`, then `lym beam start`, then `lym reed attach`),
  `lym p` (`lym tender pause`) and `lym r` (`lym tender resume`) are top-level operator shortcuts, not modules.
  They are declared in `internal/shortcutcli/shortcuts.yaml` and added only by a commit to that file.
  Global verbosity flags reach every expanded command, and other words the last.
  See the `internal/shortcutcli` package documentation.
- **cleanup** — the routine cleanups of the hub prime's leftover state, as one verb
  (`internal/cleanupcli`; `lym cleanup [--apply]`, from the prime and from any beam).
  Without `--apply` it is a dry run that lists, per segment, what `--apply` would remove.
  The segments run in order and each calls its owner's own cleanup in-process:
  `lym batten cleanup`,
  `lym board prune`,
  the orch's handoff cleanup,
  the `.scratch/` children at the prime's anchor older than 14 days that no open board entry cites,
  logger's trace retention sweep with the gate run log's sweep,
  the trim of the build caches of the hub's languages,
  and the temp root's sweep of dead owners' run directories and of session directories whose owner path is gone.
  A failing segment never stops the later ones.
  See the `internal/cleanupcli` package documentation.
- **adopt** — the takeover of beam projects, or of root, and of the runs under them from another machine
  of the operator, as one verb (`internal/adoptcli`; `lym adopt <beam>...`, `lym adopt root` and `lym adopt --all`,
  from the prime and from any beam).
  The call prints each step as it ends;
  nothing is detached and no record is written, so a re-run goes on from the tracked state.
  `lym adopt --here` adopts the subject of the worktree it runs in, `root` in the prime and the beam in a beam:
  it pulls Bolt and ends `owned_here` when no other machine owns the subject;
  `lym s` runs it with `--no-orch` before `lym beam start`.
  `lym adopt --archives <subject>...` lists the `archive-owner/` tags the old owner pushed
  whose commit the slug's branch on origin lacks, and the adopt's end envelope names that call.
  The steps run in order.
  One pushed Bolt commit writes the hold, this machine as the owner of the beams and of the prime,
  and this machine's registry entry.
  Each adopted beam's pair is added from origin, or completed when it stands half-made,
  and each run the other machine left is taken over from origin with a pushed takeover entry,
  judged by its record on origin and by the hold's prior owners.
  The catch-up over the hub follows,
  then the landing deploy when the call adopts the prime, the landing config deploys into the prime's branch
  and the prime's head is ahead of the running lym's build, then the workspace.
  Before each of those steps the call pulls Bolt and reads the hold again:
  a hold another machine took, or one that cleared, ends the adopt and starts nothing.
  The hub's `adopt` gate then runs in the foreground in each subject's worktree, reports each tier to the subject's orch,
  shows its tier in flight, time, tiers done and result on the prime's reed status bar, and shows in `lym beam status`.
  A green check clears the hold,
  and a failing one files a fix task and keeps the hold, with its try counts, as an adopt-fix hold,
  so the call exits non-zero.
  The beam steps then start each dobby and its orch, on green and on red,
  and `--no-orch` leaves the orch down;
  a call from an orch session passes it by default.
  The end envelope then names `lym beam start <subject>` for each subject whose orch is down.
  `--take-hold` moves another machine's hold over the same subjects here and is denied to agents.
  See the `internal/adoptcli` package documentation.
- **beam** — the making, landing, starting and stopping of a beam, a long-lived pair that groups board work,
  and dobby, the daemon every self-driven beam and the prime run (`internal/beamcli` + `internal/dobbyengine`).
  `lym beam create <slug>` makes a root-driven beam, whose tasks and landing the dobby and orch
  of the nearest self-driven worktree above it drive, the prime's at the top.
  `lym adopt <slug>` makes it self-driven, with a dobby and orch of its own.
  `lym beam start-goal <slug>` makes a project whose goal the operator has approved a self-driven beam at once,
  at the approved level for that beam alone, and a second run finishes one that stopped halfway.
  `lym beam root-drive <slug>` makes a self-driven beam root-driven again, on the machine that owns the beam:
  it takes the beam's orch and dobby down, clears its owner and sets its root-driven mark,
  and the dobby and orch of the nearest self-driven worktree above it then drive its tasks,
  its runs in flight and its landing.
  `lym beam ready <slug>` flags the beam ready to merge,
  so the dobby that drives it writes the land request once nothing works under it,
  under `beam.pull_request: review` only after the operator approves or merges the beam's pull request,
  which the verb opens or updates.
  The flag is final: no verb takes it back.
  `lym beam land <slug>` writes the land request the beam's pawl run consumes at Beam-Await,
  so the beam merges into its parent at once and any wait for the operator's review ends.
  It refuses a beam not flagged ready, and a beam with members or forked pairs remaining under it,
  Otherwise it starts a short batten run over the `beam` recipe.
  `lym beam merge-parent <slug>` files a darn task in the beam, its Code-Review perch on only when the merge conflicts,
  whose run merges the beam's parent branch into the beam.
  `lym beam start [slug] [--all]` brings up a beam's dobby and orch,
  the one the acting worktree is or the one a slug names,
  or with `--all` the prime and every self-driven beam this machine owns, each part only when it is not live.
  `lym beam stop [slug] [--all]` takes a beam's orch and dobby down,
  and with `--all` the whole hub down on this machine from a detached process.
  `lym beam status` runs from the prime and from any beam.
  `lym beam autonomy`, also from either, prints the worktree's `beam.autonomy` level,
  whether it is the worktree's own or inherited and from where, beside the settlement table's action rows.
  With `lym beam chase-wait <slug> <stall-key> --until <time>`
  the orch answers a `[dobby chase]` with a wait that keeps that stall quiet until the time.
  `lym beam dobby` and `lym beam autonomy-set` are hidden;
  a click on the `auto` toggle on reed's status bar runs the latter.
  Create runs from the beam's parent worktree, claims the root when none is recorded,
  records this machine as a board project's owner with the beam flag and the pawl recipe,
  and starts the beam's pawl run as a detached first pass.
  That run's Worktree-Create makes the pair, forked from the parent beam of a nested beam,
  its Record-Write writes the project record from the project entry's body under `_lym/project/<slug>/`,
  and its Beam-Up sets `beam.pull_request: off` in the new beam's own `beam.yaml`, whatever its parent has set,
  which `lym config beam --set pull_request=<value>` in the beam's worktree changes
  for the beam's own landing and for the tasks started after that,
  removes the accounts and the `beam.autonomy` that file forked with, so the beam inherits them,
  except that a self-driven beam under an approved goal gets auto and away of the approved level instead,
  and marks it.
  The create envelope names how the beam gets an orch of its own:
  for a root-driven beam `lym adopt <slug>` and then `lym beam start <slug>`,
  and for a self-driven beam that is up with its orch down `lym beam start <slug>` alone.
  Before it starts that run, create removes a done batten run under the same slug
  whose pair is gone and whose child ran motif, reporting `motif_run_cleared`;
  any other done run is refused, naming `lym batten cleanup --apply`, until the parent's dobby removes it.
  The dobby does so once its landing is counted, its notice decided, no `[run watch]` line of it is owed
  and its `beam.run_watch` has been read.
  The project record binds every member:
  a member's Discussion-Write lead and darn writer read each enclosing beam's record from that beam's worktree.
  Once the record exists and until the run reaches Finalize,
  the board takes an edit of the project's body only from the operator or an orch,
  as a correction of its wording that never reaches the record,
  and `lym loom decision add <beam-slug>` or `lym loom decision replace <beam-slug>`,
  run by the orch that drives the beam, are the only ways its scope changes,
  its notice reaching every live member run under the beam.
  The pawl recipe is a loom recipe whose rows are Preflight, Record-Write, Beam-Up, Beam-Await, Finalize and Beam-Down,
  with Beam-Await as its build row and no review round of its own.
  At Beam-Await the beam's orch works the landing with the operator through these verbs:
  `lym beam describe`, which records the change description the orch writes, the end result and every member pull request,
  never the record's added entries, and updates a recorded pull request;
  `lym beam pr open`, `update`, `status` and `close`;
  and `lym beam ready`.
  Finalize then merges the beam into its parent,
  through the pull request the beam's landing record names when one is recorded, and keeps that pull request's text.
  Once GitHub merged that pull request into the beam's parent with every beam commit,
  the dobby flags the beam ready by itself,
  and Finalize records the landing with no merge-in and no gate.
  While a pull request is recorded, the beam's dobby spawns a describer agent after each member landing
  to rewrite the description, and records its draft as `lym beam describe` records the orch's text.
  A beam's Beam-Await row posts one `[beam drained]` line to its orch
  once the beam holds commits beyond its parent and no member, child pair or ready record stands.
  Under an approved goal it also waits until the goal is reached or a limit has stopped the work,
  and a task the limit holds, or a parked one, keeps the line back while it is open.
  Status prints, once, the dobby section a beam's window draws, for the prime and for each local beam:
  alive or not;
  the runs it drives with their state, stage, time in stage and last pass,
  under a run at the implementer row its batches;
  each released task it has not started with what the task waits on;
  the beam's orch (strand live, watcher live and the recorded session);
  then the same accounts block the window draws;
  then one adopt check item per subject, shown only when the hub holds a record of it:
  the subject, its state, the tier in flight, the tiers done and the paths of its log and output.
  Dobby starts the beam's released tasks from an empty status and drives their batten runs in short passes.
  A task whose start died after it claimed the entry and before the run had a status counts as released,
  and goes ahead of the release queue.
  It sends its beam's orch, or while that orch is not started or is stopped the nearest live orch above, these lines:
  its own notices;
  the `[dobby notice]` lines of a running child (a dead driver, an API-error stall, a usage limit, idle agents);
  a `[dobby notice]` for a gate slot a driven run holds past its bound;
  and the `[run watch]` lines of every run it drives, one per stop or, under `beam.run_watch: rows`, one per change.
  A landing gets no `[run watch]` line.
  A stop is told only once the run's arbiter no longer holds it,
  and a stop of batten's own only once its live batten driver lets go of the run, unless a pause or a cancel covers it.
  A pause a trial asked for is told to no orch, and one an orch asked for to every orch but that one,
  by the dobby and by the run's drivers alike:
  an untold pause's line stands in the dobby's log alone.
  Dobby also spawns the board-tidy agent every few landings, and when places stand free with nothing ready to start.
  The prime's dobby also concludes the intake agent with a `[dobby intake]` line.
  Where the settlement table's intake row gives the autonomy module the step, the module's timer starts the agent,
  and mails the orch once each issue waiting for the operator's vetting that a listing finds with no agent started,
  and once a flood of such issues, which starts no agent until it is gone.
  Every dobby also ends the session of a cold agent whose start was cut off,
  in its own worktree and in that of each root-driven beam it drives,
  after one `[dobby cut-off start]` line to the nearest live orch naming the agent and the way forward.
  A board-tidy, describer, friction reflection or piecer agent that sits idle with its start line never started
  is ended before its deadline and started again, a capped number of times, as the triage agent is.
  A beam's dobby whose worktree is gone ends the worktree's reed session, with every agent in it,
  stops the describer agents it started for the beams it drives, and exits.
  The prime's dobby also trims the build caches of the hub's languages daily,
  and after a landing into any beam on the machine once six hours have passed since the last trim.
  It also squashes the board branch's history once a day, behind the default-off `fabric.bolt_squash`,
  where this machine does not read the root as owned elsewhere and no hub pause stands,
  and records each changed outcome as a hub event.
  It also expires the records store's archive tags on origin once a day
  past the default-off `fabric.origin_archive_tag_retention_days`, under the same owner and pause gates,
  and records each changed outcome as a hub event.
  It also tells the orch once per account whose login runs out within two days,
  with a `[login]` line naming `lym claude login` for it.
  It also tells the operator once when the threads a farm lets gate runs use change, up or down,
  with a `[farm threads]` line naming the farm and both counts, as the farm names them in the gate records.
  The line goes to Slack while the operator is away and the slack button is on, else to the orch, which says it in its pane.
  Every dobby sends its own orch `[dobby triage]` lines on its beam's cadence,
  listing the covered notes under its beam, one line per level:
  with auto on the line asks for tasks, and with auto off the orch proposes the tasks.
  Where the `release-draft` row also gives the orch the release, the line asks it to release each task in the same step;
  a line of two or more notes asks so only where the row also gives it
  at the level of the project `board.bundled_fixes_project` names.
  Each note then names what its task waits on:
  the open tasks that run or stand released, do not wait on it and overlap it by paths,
  or share a module label with it where either has none,
  and the task made from each overlapping note of the line that goes ahead of it,
  bug notes first and then the older ones.
  A bug note also names the released enhancements that are to wait on its task.
  Otherwise each task stays a draft and reaches the orch as the autonomy module's draft offer.
  With auto on the triage also covers enhancement notes and every note under an approved goal,
  and leaves out a note whose `triage_skip` holds a reason, one that can wait under an approved goal,
  a `feature` note while the `feature-note` row keeps it for the operator, and a note titled `Decision for <slug>:`.
  While the autonomy module runs, the line goes to it in place of the orch, as the Autonomy section says.
  A line never walks up to an ancestor orch:
  it fails while the dobby's own orch is not live, and the notes stay fresh for a later tick.
  Every dobby on a machine shares the hub friction directory, where each run's `Land` hands on its friction notes,
  one directory per run slug.
  With `selfreport.agent_issues` off, the default, no run hands notes on and no reflection starts.
  Otherwise, once at least `loom.friction.reflect_every` runs have handed on notes,
  the first dobby to take the directory's lock without waiting copies them into an attempt directory
  under its own worktree's `.lym/beam/` and starts one friction reflection agent over the copies,
  on its worktree's `loom.friction.model` for at most `loom.friction.timeout_min` plus its waits at a usage limit.
  The agent reports each distinct lym problem once,
  through `lym selfreport create` under `send` and `lym selfreport propose` under `ask`.
  At most one reflection runs per hub and machine.
  The starter's dobby alone settles it:
  on the agent's report it deletes the covered notes,
  and on a passed deadline it keeps them and backs off, waiting `loom.friction.timeout_min`,
  doubled per further failure up to a day, before the next attempt.
  Any dobby clears a reflection whose starting worktree is gone or whose deadline passed a day ago, keeping every note.
  Friction reflection posts nothing to the orch.
  Dobby logs to its `dobby.log` the changes it sees, such as a task start, a start refused,
  a run changing state and a failing pass episode, plus a heartbeat line every ten minutes.
  A front task, filed through `internal/fronttask`, is the one open task of its worktree that dobby starts first,
  past `beam.max_runs`, while no other task of that worktree starts.
  A front task that would start ahead of its dependencies still waits while the plan-ahead runs number `beam.max_runs`.
  A project whose board entry carries `lane: fast` is a fast-lane project:
  while it has no run going, its ready tasks take the first free slot ahead of dead starts
  and the rest of the release queue,
  never past `beam.max_runs`.
  A fast-lane project left with no released task that can start, even while a run of it goes,
  gets one dry notice to the orch, naming the member runs going and the released tasks waiting with what they wait on,
  and the orch proposes its next task to the operator.
  Under an approved goal, once nothing in the project waits to be done and something is new since the last evaluation,
  such as a task that ran or a step the operator closed,
  the dobby has the board file and release an evaluation of the goal, and tells the orch its result once.
  Where the first evaluation to meet every check starts a polish round, its notes become tasks through triage,
  and every check is tried again once they are done.
  Where every check of a beam's goal is met and no such round has work left, the dobby reads whether the parent branch has moved:
  the goal counts as reached at once when it has not.
  Otherwise the orch brings it in with one `lym beam merge-parent`, the musts are tried again on the result,
  and the goal then counts as reached, however the parent moves meanwhile.
  Once the budget of an approved goal reaches a limit, that on evaluations without progress included, the dobby starts no further task of that project;
  its runs in flight go on and land, and a front task still starts.
  The orch gets one notice naming the limit, and the operator a user note,
  which lym closes once nothing holds the work back.
  When the project is the dobby's own beam, the dobby also turns auto and away off for that beam,
  and so it does once the goal is reached or the approval is withdrawn;
  the operator's `lym beam start-goal` sets the approved level again.
  While an open `user` note of the project states a step the goal waits for, its runs in flight go on and no task starts:
  the operator gets one knock-off post on `SLACK` for the note, the orch one notice,
  and the orch another once the last such note is closed and the work goes on.
  With auto on, a goal project where nothing runs though its goal is not reached and nothing holds it
  has its orch woken by the dobby within ten minutes.
  An orch that gets it going no more is started anew, and the operator is told once that has not helped either.
  A front task's `on_land` action runs once it lands or its entry is removed by hand with `lym board remove`,
  from a closed action table and on the subject's owner machine only.
  See the `internal/beamcli` package documentation.
- **report** — the convergence, timing, cost, raddle, replies, fixers, digest and stretch reports
  (`internal/reportcli` + `internal/reportengine` + `internal/stretchengine` + `internal/reportconfig`;
  `lym report convergence [--since <date>] [--fresh-days <n>] [--format json|markdown]`,
  `lym report timing [--since <date>] [--by day|week] [--format json|markdown]`,
  `lym report cost [--since <date>] [--format json|markdown]`,
  `lym report raddle [--format json|markdown]`,
  `lym report replies`,
  `lym report landed [--slug <slug>] [--tag <tag>] [--extract <dir>]`,
  `lym report fixers [--since <date>] [--format json|markdown]`
  and `lym report digest [--since <time|duration>] [--important] [--format json|markdown]`, prime only;
  `lym report stretch --since <time|duration> [--until <time|duration>] [--format json|markdown]`,
  from any worktree of the hub).
  The convergence report says, per finished run and per ISO week, what woke the orch, what stopped and repaired runs,
  how many review rounds each segment took and how landings fared,
  and per stop class how many stops the orch settled, how many took longer than `beam.halt_chase_min`
  and the median settle time.
  The timing report says where run time went, per run, per phase and per day or week,
  with machine sleep, waits and the time a run stood paused apart, and who settled each stop;
  its JSON gives each stop's class and how long it held the run beside who settled it.
  The cost report says, per recipe, profile and stored-record flag, what landed runs cost in dollars and hours,
  with a fixed cost and a cost per 100 changed lines fitted over the runs that landed code;
  a cell under `report.cost_min_runs` reads "too few runs".
  It also splits the same runs' spend by session role, by model and by role and model together.
  Each model with sessions of unknown cost gives a warning.
  Each fork or subagent a session's usage record lists counts there under its own role,
  the session's role with `-fork` or `-subagent`.
  A session with no role gives them the roles `fork` and `subagent`.
  The digest summarizes a span of the hub's event record, grouped by entry.
  The raddle report says, per Sketch a raddle run filed,
  the cost its approved proposal predicted against the summed cost of its filed parts' runs,
  the parts not yet landed and whether its approver changed the proposal,
  read from the raddle store on the board branch and, for a store a prune removed, from the branch's history.
  Once `fabric.bolt_squash` has folded the days, the history read misses some removed stores.
  It misses a store added and removed within one folded group, or removed before the baseline.
  It also misses an earlier group's store whose slug a later group removes and files again,
  and the new store then takes the missed store's filing time.
  Any other store takes the commit time of the group that added it as its filing time.
  A store added in the baseline has no filing time, so it counts every tag before the next store of the part was filed.
  The replies report counts, per receiver role over the creel journal's seven days,
  the replies creel was asked for, the replies it got, the chases it sent and the messages left unanswered.
  Convergence and timing cover tapestry, arras, darn and hardener runs, each tagged with its recipe.
  The stretch report says what the hub did between two times:
  the stops by class, hold and settler, the orch's turns by what started them, the gate's slots and queue per machine,
  the runs in flight against the places, the starts held or refused,
  the fixes the installed build lacks and the events that woke the orch.
  It gives the figures per hour and marks each hour that stands out from the hours around it.
  It names each record the hub lacks, and it prints no message's text.
  See the `internal/reportengine` and `internal/stretchengine` package documentation.
- **rewrite** — the tools of a rewrite of a repository's docstrings, comments and doc files by agents
  (`internal/rewritecli` + `internal/rewriteengine`; `lym rewrite new|divide|check|reflow|swap`).
  `new` files a draft sampler task whose agent coordinates the rewrite with the operator
  by the `rewrite-coordinator-spec` text.
  `divide` packs the files of a round into blocks, one per worker, and the blocks into areas, one per lead,
  and stores the plan under the worktree's `.lym/rewrite`.
  A source file too large for the round's workers gets a block of its own,
  for one worker on a larger model that takes the text of `short` and `long` in one pass.
  Every other block of those two rounds gets a reviewer after its worker.
  The plan holds a short prompt for each agent, which names the file beside the plan that holds its full one.
  `check` judges a finished block by the transcripts of its worker and reviewer
  and by whether only comments and docstrings changed.
  It formats the block's source files with their language's formatter, unless `gate.format` is false.
  It stores the peak context of a block that passes,
  and `divide` sizes later blocks of the same round, model and effort from the stored peaks.
  `reflow` and `swap` need no agent and no hub, and run only when someone asks for them.
  `reflow` puts the prose of Markdown files on one sentence per line and changes line breaks alone.
  `swap` replaces one word by another in files of any language, keeps its case and names each place it cannot judge.
  See the `internal/rewriteengine` package documentation.
- **retro** — one command that audits recent runs and proposes fixes (`internal/retrocli` + `internal/retroengine`;
  `lym retro [<slug>...] [--since <date>] [--until <date>] [--max-runs <n>]`, prime only).
  It files one darn task on the `research` profile from the `retro-template-task` stencil,
  with its writer set to Opus through `run_settings`, and releases it.
  With no slug it covers the runs landed since the last retro,
  the newest stamp among the report directories under `docs/research/retro` and the retro tasks on the board,
  up to a cap of runs;
  past the cap it keeps the oldest, and the next retro starts after them.
  The task's writer runs `tools/retro/retro.sh` and `tools/tokencount` over the runs' records and transcripts,
  reads at most a fixed number of moments the figures point at,
  and writes a report under `docs/research/retro/<slug>/` of proposals, most severe first,
  each routed to a check, a rubric line or a deletion.
  The run files nothing on the board: the operator picks which proposals become notes.
  The retro files no lym issue from the notes agents chose to write:
  a dobby's friction reflection agent reports those, as `selfreport.agent_issues` allows.
  See the `internal/retrocli` package documentation.
- **hindsight** — one command that audits what the hub did in a stretch of time, in and between its runs, and proposes fixes
  (`internal/hindsightcli` + `internal/hindsightengine`;
  `lym hindsight --since <time|duration> [--until <time|duration>]`, prime only).
  It files and releases a darn task as retro does, from the `hindsight-template-task` stencil.
  The task's writer computes the figures with `lym report stretch`, reads at most the same number of moments,
  and writes its report under `docs/research/hindsight/<slug>/`.
  Its proposals have the retro's homes and one more, the autonomy table.
  It needs no script of the repository, so it works in any hub, and its report never quotes the operator's messages.
  A stop that an agent in a run caused is reported with what it cost, and the why is left to `lym retro`.
  What both verbs share is in `internal/audittask` and the `audit-fragment-*` stencils.
  See the `internal/hindsightcli` package documentation.
- **tender** — the one ordered pause that makes the hub safe to suspend within seconds
  (`internal/tendercli` + `internal/tenderengine`; `lym tender pause [<slug>] [--grace <seconds>] [--hold <reason>]`,
  `lym tender resume [<slug>]`, `lym tender revive [<slug>]`, `lym tender status`, `lym tender held`
  and `lym tender reap`, from any worktree of the hub;
  `lym p` and `lym r` are shortcuts for the first two verbs).
  `lym tender pause` records an entry, waits a short grace for busy agent sessions and network operations to finish,
  interrupts every covered session still in a running turn with Esc
  and holds every path that would start agent or network work;
  a pair with no reed session is reported under `skipped` and the pause goes on;
  the orchestrator is interrupted by its own watcher at the grace end.
  `lym tender resume` lifts the entry and gives each interrupted session one line to carry on.
  `lym tender revive [<slug>]` gives one fixed carry-on line to each session stalled on an API error,
  and the orch a checked creel inject, reported with its id.
  Revive types only while the session still reads stalled, sends no key and kills nothing.
  A session it leaves stopped, as behind a draft or on an unanswered question,
  is listed under `stopped` with the reason and the way out, and the orch above its run is told by creel mail.
  `lym tender status` lists the live entries, the network operations in flight and the parent locks held,
  every live session in the hub with its state, cause and whether an entry covers it,
  each pair with no reed session under `skipped`, the lym processes running a replaced binary,
  the processes registered to runs with their orphans,
  and each pair's owner machine with the run-held entries owned by another machine;
  it changes nothing, and any caller may run it.
  When the dobby starts, after a re-exec too,
  each run paused or held since before then gets its reed session back with a window named `paused`,
  and its terminal window with it.
  That window runs `lym tender held`, which shows the pause with its reason and closes once the pause lifts,
  and no agent starts before then.
  `lym tender reap` ends the orphans of one fresh reading of that processes part,
  which are the processes of a slug with no pair and no running batten
  and the unregistered lym processes in a deleted hub directory,
  never a hub-owner process or one working inside a registered worktree;
  the prime's orch and an external caller may run it,
  and a survivor makes it exit non-zero naming the pid and role.
  An agent may pause, resume or revive only its own pair;
  the orchestrator and an external caller may do each for the hub or any pair.
  A piecer may pause, hold, resume or revive only the run it was started for,
  which the check reads from the state record of the dobby that started it.
  A beam's orch may pause, resume or revive its beam and every pair under it,
  but not the whole hub or another pair, and it may not reap.
  A run session of another hub whose `creel.sandbox_hubs` lists this hub may pause, resume or revive any pair
  or the whole hub, unless it is a piecer.
  Every lym process in a hub runs its network git and GitHub calls under a gate that waits while a pause covers it,
  and every reader that reacts to an unexpected stop or to idle time consults the record (`internal/pauserecord`).
  See the `internal/tenderengine` and `internal/tendercli` package documentation.
- **hibernate** — a queued hibernate of the machine that lym's own Go code carries out
  once every session in the hub is safely paused, so no LLM session runs it
  (`internal/hibernatecli` + `internal/hibernateengine` + `internal/hibernateconfig`;
  `lym hibernate request [--after <slug>] [--after-all] [--resume-on-wake]`, `lym hibernate cancel`
  and `lym hibernate status`, from any worktree of the hub; Linux only).
  `request` records the hub's one request and returns;
  the trigger is at once, the end of one batten run's Land row, or no batten run in flight.
  The prime's dobby carries the request, and no beam's dobby does:
  it waits for the trigger, also after a restart, pauses the hub through tender's engine,
  confirms every session paused, hibernates the machine, detects the wake and reconciles the hub with origin,
  then posts creel mail to the orch when it is done or failed.
  The orch also gets mail when the request cannot read the run it waits for, and the request then goes on waiting.
  The wake lifts the request's own pause entry only when the request resumes on wake,
  chosen by `--resume-on-wake` or else the hub-wide `hibernate.resume_on_wake`, off by default;
  otherwise the hub stays paused until `lym tender resume` or `lym hibernate cancel` lifts it,
  and a new request is refused meanwhile.
  `cancel` ends the request and lifts the entry unless someone has since asked for a hub pause,
  and is refused while the machine is going into hibernation;
  `status` changes nothing and any caller may run it.
  Only the orch or an external caller may request or cancel; an agent asks its parent session.
  The sequence waits a fixed window for the pause to confirm and for the wake,
  and fails the request, leaving its reason in the file, when either runs out.
  See the `internal/hibernateengine` and `internal/hibernatecli` package documentation.
- **machine** — this machine's name (`internal/machinecli` + `internal/machinename`; `lym machine name [<name>]`:
  show, or set and sweep owners on every live hub and the hub of the working directory, from any directory).
  The show gives the name, whether it comes from the machine file or the hostname rule,
  the file's path and the former names the file records.
  The set writes the machine file
  and rewrites the owners recorded under the former names, on each swept hub, to the new name.
  `lym machine start [<shortname>]` brings back what this machine owns in every live hub, or the one named,
  from any directory:
  it starts the owned prime and beams through `lym beam start` in each hub's prime,
  skipping and naming what another machine owns or no owner claims,
  then opens the hub's workspace file and a terminal per started worktree, and prints a standing adopt hold.
  Under placement each terminal window opens on the desktop planned for it before its launch,
  and the placement child runs `desktop.window_command` for those of the terminal windows it did not move;
  otherwise they run none.
  `internal/desktoplauncher` writes the desktop launchers that run it, one per hub and one for every hub:
  a dobby start adds a hub's launcher for a worktree this machine owns,
  and the verb or a catch-up removes it once this machine owns nothing there.
  A hub's launcher shows the name of the hub's repository,
  followed by the shortname when another live hub has the same name.
  The verb also keeps one launcher per Claude account the machine-wide registry holds,
  adding a missing one and removing an unregistered one.
  A dev build leaves every launcher as it stands,
  and refuses before the first hub when one it would start is not its sandbox.
  `lym machine setup [--language <row>]...` reports what this machine lacks for lym and its live hubs,
  one line per item with the hubs that need it and its fix,
  shows the commands that install what has a route,
  and runs them only at a terminal after the operator answers y or yes.
  After an install it checks every item again,
  and it exits non-zero while an item of its last check is missing, below its floor or refused (`internal/machinesetup`).
  `lym machine release key` creates this machine's release key when it has none and prints its public key,
  and `lym machine release trust <machine> <public-key>` pins another machine's key,
  which `--clear` removes (`lymnet/lymrelease`).
  See the `internal/machinecli` package documentation.
- **creel** — the per-hub message daemon, the one way to reach an agent
  (`internal/creelcli` + `internal/creelengine` + `internal/creelconfig`;
  `lym creel post`, `inject`, `interrupt`, `read`, `inbox`, `log` and `hubs`,
  from any worktree of the hub,
  and the hidden `lym creel daemon`, `lym creel hook-read` and `lym creel hook-wait`).
  Mail to a Claude strand shuttle launched with creel's hooks arrives in full through those hooks,
  while every other strand, a hand-added one or a session launched without those hooks included,
  gets a typed notice or reminder and pulls its mail with `lym creel read`.
  Lines are injected into a pane, each opening with its sender
  unless it is a slash command with no argument whose name holds only ASCII letters, digits, `-`, `_` and `:`.
  A hook strand gets each post in full, quoted with its sender,
  at its next tool call in the `PostToolUse` hook's additional context
  and at its turn end in the `Stop` hook's additional context, which continues the turn and records no turn end,
  at most 6 a turn.
  Only the main thread takes mail,
  so a subagent's hook claims nothing.
  An idle hook strand is woken by an `asyncRewake` waiter the daemon rings once per claimable set,
  which wakes it with the mail itself, or by a typed fixed bell line where no waiter reaches,
  and the woken turn's hooks hand it the mail.
  Every line a claim hands out fits one hook field,
  so `lym creel post` refuses a longer one with the way forward of writing the text to a file and posting its path.
  `lym creel post --interrupt` stops the receiver's running turn and then posts.
  The daemon also carries mail from a strand to a strand of another hub on the machine:
  the receiving daemon confirms the post with the sending one before any agent sees it,
  and the orch of a hub `creel.trusted_hubs` lists is obeyed.
  Mail from the orch of another machine is obeyed over the Slack relay when `%lym approve` let that machine through,
  and over a peer link only when `lym peer join --trust-orch` named it.
  A hub's run sessions may write the hub-wide config of,
  create tasks, set a task's profile, release a draft task, change a run status and reopen a done task or project
  on the board of,
  and pause, resume and revive the runs of,
  each hub of the machine its `creel.sandbox_hubs` lists,
  as `internal/sandboxhub` decides, while every other hub refuses them those writes.
  The listed hub still refuses them a write of its `creel` config, whose hub lists would let them reach their own hub.
  The same list names the sandboxes of a dev build made in the hub, beside its worktree's own harden sandboxes.
  In any other hub, the one it was made in included, a dev build refuses `lym beam start`, `lym beam start-goal`,
  `lym machine start` and `lym adopt`,
  as well as `lym stencil sync`, `lym config preset` and an applied `lym config reconcile`,
  and every other verb brings none of the hub's config, stencils and specs up to date and warns of it once,
  while an explicit edit, such as `lym config <module> --set`, is still saved.
  A run drives such a hub with `lym sandbox <shortname> <verb path>`, through one row of a closed verb table.
  Every Claude session shuttle launches gets, through one `append-system-prompt.txt` file,
  the sentence that tells it to follow `[creel]` mail and how to reply;
  it names the session's own hub and the stamps of mail from another hub.
  The first verb of a hub starts its daemon, which delivers through shuttle only into a pane that reads idle.
  A post that expects a reply (`post --expect-reply`, or `--wait-reply`)
  is chased when its holder read it and did not answer:
  two content-free `CREEL` chases a quarter of an hour of the holder's running time apart,
  then a journaled `unanswered` outcome that answers a waiting `--wait-reply` and, for a sender that will read it,
  a notice.
  Notices and the orch's typed lines go through creel:
  batten, loom, burler and hibernate post their notices as mail to the orch strand, signed as their own program.
  See the `internal/creelengine` and `internal/creelcli` package documentation.
- **slack** — the per-hub relay between the operator's Slack channels and the hub's orchs
  (`internal/slackcli` + `internal/slackengine` + `internal/slackdeploy`;
  `lym slack login`, `setup`, `start`, `stop`, `away`, `back`, `inherit` and `status`,
  and the hidden `lym slack relay`, `hook` and `toggle`).
  `login` stores the app's bot token and app-level token in a machine credential file in one run
  and `setup` records the hub's one operator, each after Slack confirms it;
  only the operator's terminal may run them, `away` and `inherit`,
  and an orch's pane may run `start`, `stop` and `back`.
  The app's scopes and events are the manifest in `docs/guides/slack-app.md`.
  Each orch with a status bar, the prime's and each beam's, has its own `slack` button there,
  kept in the hub's forwarding file;
  the first press gives the orch a channel of its own,
  `<machine>-<shortname>-<project handle>-<project slug>` such as `laptop-ly-p0-root`,
  which the relay makes, adopts when the bot made it, and joins,
  and a second press switches the orch's forwarding off and leaves the channel in place.
  The relay runs only while some orch of the hub has its button on.
  One relay of the machine holds the Socket Mode connection,
  and each event it receives wakes the relay of the hub whose channel it belongs to.
  The relay forwards the operator's messages in an orch's channel to that orch
  as creel mail from `<shortname>:SLACK` that carries their text alone,
  answers the relay commands `%lym away`, `%lym back`, `%lym status`, `%lym approve`, `%lym revoke` and `%lym deploy` in the channel,
  as well as any other message that starts with `%lym`,
  and posts the mail the orchs and programs leave for `SLACK` to their own channel, at least once,
  and a message Slack accepted is not posted again within one relay process.
  Each post goes under its sender's name in the cross-machine address form `<machine>::<sender>`.
  A channel is archived only when its orch retires, under a dated name, and `lym slack stop` archives nothing.
  The relay's files sit in the hub's `.lym/slack/` directory.
  Away is a state of each orch with a status bar, kept in the hub's `.lym/slack/` directory,
  and it works with no Slack setup:
  the operator is away from an orch or present at it.
  A beam's away is on, off or inherited, and a new beam inherits:
  its orch then follows the nearest orch above it that has a value of its own, up to the prime's.
  A change for one orch reaches those that follow it and no other, and each orch it changes gets one mail.
  The operator's message to an orch in Slack makes them away from it,
  and a line they type in its pane ends that, through the orch's prompt hook (`lym slack hook`),
  which tells those lines from the ones lym types.
  In a beam that inherits its away, the line makes the operator present for that beam alone,
  until away is next set above it.
  In a beam with auto on whose goal is approved at full auto, a typed line does not end the away while the work goes on.
  A message sent through Remote Control does not end it, since its sender is not at the machine;
  the hook reads the message's origin from the session's transcript,
  at the turn's end when the transcript does not hold it before.
  While Remote Control is connected, a line taken in during a turn does not end it either,
  since the transcript does not tell such a line from a message sent through Remote Control.
  A slash command typed in the pane does not end it,
  since the hook cannot tell the operator's from one typed by lym or by `lym creel inject`.
  A message written before they came back changes nothing.
  A click on the `away` toggle, `lym slack away`, `back` and `inherit`,
  and `%lym away` and `%lym back` in the orch's channel change it too.
  The same two and `%lym status` work typed in the orch's pane or sent through Remote Control:
  the prompt hook runs the command and tells the orch how it ended, and the line itself ends no away.
  reed types no text that starts with `%lym` into a pane, so no agent gives a command that way.
  While the operator is away,
  the prompt hook adds one line saying so to each turn that starts for another reason, such as mail,
  and wakes no idle orch.
  The pointer an orch reads after a start, a restart, a compaction or a reload
  always states whether the operator is away or present.
  While the operator is away from an orch whose button is on,
  its turn-end hook posts the reply that answers the operator's own Slack message, and no other turn's.
  reed's status bar shows the toggles `RC`, `slack`, `auto` and `away` in that order,
  the last three only in a prime's or a beam's session.
  A click on `slack` flips the session orch's button,
  and one on `away` goes on to the next of off, on and, in a beam, inherited, which it shows as `[away]`.
  `auto` is lit red while the orch's `beam.autonomy` is `on` and unlit while it is `off`,
  and reads `[auto]` while a beam inherits the level.
  A click on it goes on to the next of off, on and, in a beam, inherit, through `lym config beam`.
  A click that fails shows why on the bar, and in the trace log when the click runs in a lym worktree.
  While the operator is away from its orch,
  each worktree's dobby leaves `SLACK` one line for a run waiting at PR-Review,
  every `slack.remind_after_min` minutes of the wait.
  It reminds the same way of each knock-off open on its runs, its own of a halt and those another sender posted to `SLACK`,
  such as a `held` line, until the event that settles it.
  A step the operator must take at the machine stands as a user note on the board, and is posted and reminded of
  only when it holds a project with an approved goal.
  A run waiting at Sampler-Session gets such a note too, which the dobby closes once the run has left the row.
  A thread reply under a knock-off or a reminder line reaches the orch with that line quoted first,
  and the relay reads the thread of an open knock-off past a day.
  See the `internal/slackengine` and `internal/slackcli` package documentation.
- **gate** — the tier runner:
  `lym gate test` runs the numbered tiers the hub declares in `gate.tiers` over explicit targets or `--all`.
  Each tier takes the hub-wide gate slots it asks for, is bounded by its `gate.tiers.<tier>.timeout_min`,
  is counted by its counter, of a counter kind `internal/langtable` declares,
  and is logged with a summary line and a run record under the board.
  A `--card` scope under the `go` scoper takes the cards' packages
  and every package whose build or tests reach one of them,
  and it also vets those packages under each other tier tag that adds a file to one of them,
  so a tag-set compile break fails at the card;
  a failing tier stops no later tier, vet or guard run;
  the gate key's lint steps run after the tiers;
  a failure report lists every failure with its package, test and first lines,
  the files the change touches and each failed run's log;
  a closing line names every failed run,
  and the call exits with the first failing run's code;
  another names each run that stayed on this machine though the call asked for the farm.
  A call from an agent strand without `--wait` runs in a detached runner it starts or joins.
  When the caller's keep-warm cap passes before the run ended, it answers `done: false` and exits 75,
  which is no failure,
  and the same command again prints the run's result once it ended;
  that call joins a run still going even after an edit to the tree,
  saying its result is for the tree the run started over,
  and `--restart` starts over;
  once a run has ended, a call over a changed tree starts a fresh one.
  `--wait`, and a call with no strand, run in-process and block until the slots free and the tiers end
  (`internal/gatecli`;
  `lym gate test [-C <dir>] [--gate <key>] [--tier N]... [--all] [--guards] [--wait] [<targets>...] [-- <args>]`).
  `--gate <key>` runs the tiers and scope `gate.yaml`'s gate key names,
  and with `--guards` the verb also runs every `//lym:guard` test of the module
  and, unless the call is `--all`, the `//lym:seam` tests over the structs of the packages the change edits,
  under the command of the tier its file belongs to;
  beside explicit targets, `--guards` also compiles the packages the branch's change reaches
  and runs their recording replays.
  `lym gate card-verify <card id>` runs a plan card's `**Verify:**` line through the shared `internal/cardverify` runner
  and exits with the line's code.
  `lym gate timed-host-rule` prints the hub's rule on the `--host` value of the gate calls whose times a run compares.
  `gate.farm.enabled`, false in the hub's template, is the hub's one farm switch:
  while it is true, tier runs may go to every linked peer that runs tier runs for this machine,
  and equal peers are taken by machine name.
  The two machines' peer services carry every farm connection, over the tailnet, over SSH or through a relay,
  and the listener opens no TCP port.
  A tier run on the farm takes the tier's `gate.farm.tier_parallel.<farm machine>` count,
  or else the number of CPUs the farm's runs may use as the lease is granted,
  as its parallel and as the `GOMAXPROCS` its env sets.
  The farm's server offers one pool of run slots its machine keeps, shared by every sender,
  read again at every lease and resized live.
  `lym gate farm throttle on [--for <duration>] [<farm-machine>]` holds a farm machine, named by its machine name,
  at one slot and a parallel of 2 for every hub on this machine
  until the duration, 4h by default, runs out or `lym gate farm throttle off` ends it;
  `lym gate farm throttle status` lists each paired farm machine's throttle.
  The throttle is machine state in the farm machine's directory, never a config edit,
  and a gate call placed under it says so in its placement record and summary line.
  The operator's one-time setup of a farm machine on the tailnet, over SSH or in WSL is in [gate-farm.md](../guides/gate-farm.md).
  A gate call in a hub with the farm on and a live peer creates the hub's farm token and starts the listener.
  The farm machine's own `lym` writes both root steps:
  `lym peer start` writes and prints the Windows script and the peer setup script.
  The Windows script creates the farm user and its RAM root and makes the desktop shortcut that turns the farm on and off;
  nothing on the Windows host starts WSL or the farm by itself.
  The peer setup script installs the base packages and writes the login, the keys command and sshd's settings.
  The farm server runs as the farm user and refuses to start as root.
  It keeps the files of a hub on its disk or in its RAM root, as the hub's `gate.farm.storage` says;
  a run on disk may have its temporary files in the RAM root.
  `lym peer disk-root` on the farm machine allows, bounds or empties the disk root.
  The farm machine's own peer service starts the farm server while the machine has a farm role,
  and stops it once the role goes, no run is active and its disk root holds no peer's files.
  It reaches the farm user over the machine's own loopback sshd, and no other machine logs in there.
  The farm swaps its server only to a release signed by the key its own machine trusts and newer than the one it runs.
  [gate-farm.md](../guides/gate-farm.md) states the swap rule in full.
  `lym gate farm listen` serves the hub's farm on a unix socket in the hub, holding one connection per live peer,
  or one farm of any machine with none live, each of a farm that proves it holds the hub's token,
  and relaying gate calls' runs to it,
  and `lym gate status` shows each held slot's host and whether that farm is up.
  `lym gate farm replace-listener` brings the listener onto the installed `lym`:
  it ends a live listener of another binary or farm config that records no active run and starts another,
  and leaves one with an active run to drain.
  It also replaces a listener that records a farm lacking only a release of this machine's own `lym`,
  so the farm is offered that release;
  such a listener with an active run it leaves as it is, and that farm is offered the release at its next connection.
  A production deploy (`go run ./tools/deploy`) on a machine that holds a release key first runs the hub's `release`
  gate key, `lym gate test --wait --gate release`, with the `lym` already installed.
  Only when that call passes does it sync the plugins, install the new `lym`, write a signed release
  and run `replace-listener` in each hub whose farm is on;
  when it fails, nothing is installed and no release is written.
  When the checkout's HEAD moved while the deploy built and tested `lym`,
  a passing call installs nothing either, and the deploy succeeds.
  A linked machine that trusts that key has its listener install the release its farm offers.
  Each peer link carries releases both ways, so a deploy reaches a machine through any peer that holds its release.
  A tier run goes to the farm in the language of its tier.
  The listener provisions the farm it holds for each of the hub's languages:
  it sends its own toolchain distribution when the farm lacks its version,
  such as a Go distribution, a .NET SDK or a uv-managed CPython,
  and names the OS packages of `gate.farm.packages` with the libraries the toolchains load,
  such as the .NET runtime's:
  the peer link carries them into the peer setup script that `lym peer start` prints on the farm machine;
  a farm that lacks one serves without it.
  `gate.farm.toolchains` names languages that are none of the hub's own, such as `[dotnet]` for a Go hub whose tests run `dotnet`;
  the farm then also gets this machine's toolchain of each, with its libraries,
  and a run gets each on PATH and the dependencies the worktree's lock files name in it,
  but a python entry sends its CPython alone, with no wheels.
  A run sends the Go modules or NuGet packages the farm lacks from this machine's own cache, so the farm reaches no feed.
  A Python hub's farm gets the uv-managed CPython of the anchor worktree's `.venv` with this machine's `uv`.
  A Python run gets the wheels the run's `uv.lock` reaches, which this machine fetches from the lock's URLs.
  `docs/languages/python-hub.md` sets such a hub up.
  A run also gets the directories below the user's home that `gate.tiers.<tier>.farm_data` lists,
  whose files the farm keeps by content.
  An attempt whose worktree toolchain the farm neither holds nor is provisioned with runs here before it sends.
  The listener drains once the anchor worktree's toolchain changes.
  `lym gate red-first --gate <key> [--base <rev>]` runs the tests the worktree's diff adds or changes,
  which `internal/testreach` names, once under the key's tiers,
  with a Go overlay that puts the base's production files and the non-Go files they embed back,
  and exits 0 when one of them fails there;
  under the `dotnet` scoper it runs the changed C# test methods, which `internal/dotnetimpact` names,
  by fully qualified name in a checkout of the base
  where the changed files of their test projects keep their working-tree text,
  and a test that does not build there counts as failing;
  under the `python` scoper it runs the changed pytest test functions by node id in a checkout of the base,
  with the worktree's `.venv` linked in, judged from each tier run's JUnit file;
  a run in which every one passes, a diff with no test, and a run the check cannot judge
  each exit with their own code from `internal/gateslot`.
  The check runs once per language of the changed tests, through the key's tiers of that language,
  and a red test of any one of them exits 0.
  It cannot judge changed tests of a language the key has no tier of.
  Nor can it judge those of a row that names the red-first kind none, C# tests no filter or tier can reach,
  a C# test file whose project cannot be told, a C# run that started and discovered no test,
  a Python key with no tier that holds `{targets}` and sets results `junit`,
  or a Python run in which a changed test ran in no tier.
  A run inside a slot an enclosing gate run holds takes no second one,
  and a git worktree outside every hub runs unslotted under its own `gate.yaml`.
  A Go test binary that keeps a core busy past `gate.busy_quit_sec`,
  or on a full CPU uses that much CPU time with a runnable thread at every sample, gets one SIGQUIT,
  so its goroutine stacks reach the log long before the tier's own timeout.
  A memory guard kills a Go test binary whose process tree holds more than `gate.memory_quit_mb`,
  or the largest one once the memory limit lym sits under runs short, and names its package;
  a tier's `memory_mb` runs its whole command under a kernel memory cap.
  `gate.languages` lists the hub's languages, in any order and none of them the main one.
  Each is a row of lym's language table in `internal/langtable`, which every choice that differs by language reads.
  A tier names its own in `gate.tiers.<tier>.scoper`, which a hub of one language may leave out,
  and each language's tiers are narrowed through its own row
  and skip a changed source file of another language and a file in another tier's folder,
  bar under a gate key of scope `all`, which skips no such file,
  and `gate.tiers.<tier>.input_paths` names further files whose change runs a tier whole;
  `docs/languages/README.md` says what a row holds and how a language is added.
  The `dotnet` scoper narrows a C# hub's computed, `--base` and `--card` scopes
  to the test projects and classes that name a changed type or extension member,
  rendered into the tier's `{filter}` placeholder (`internal/dotnetimpact`),
  the `python` scoper narrows a computed, `--base` or `--card` scope
  to the pytest test files the diff's imports reach, a `--card` scope starting from the cards' Python files and modules
  (`internal/pythonimpact` over `internal/importimpact`),
  the `typescript` scoper narrows them to the vitest test files the diff's imports reach,
  a `--card` scope starting from the files the cards name (`internal/typescriptimpact` over `internal/importimpact`),
  and the `rust` scoper narrows them to the Cargo workspace crates the change touches and the crates depending on them,
  read from `cargo metadata` (`internal/rustimpact`).
  A tier's build step is its own `gate.tiers.<tier>.build`, or else its language's `gate.languages.<language>.build`.
  Each distinct step, told by its command and directory,
  runs once per call inside the slots of the first tier with it that sets `shared_build`,
  with its own summary line and run record,
  and once per call on the farm, as the first command of the call's first such tier run sent there,
  whose built tree the farm keeps for the call's later runs.
  A build on this machine that crashes runs once more.
  A repository that holds no code of a tier's language yet gives that tier nothing to run,
  so the tier passes and says so.
  In a hub that takes Go's extras, a whole run also leaves out `./...` in a run directory where it matches no package,
  unless the change itself took one from there.
  `gate.inert_paths` makes a diff of files no test reads run no tier,
  and a tier with `carry: false` runs whole under every scope form but explicit targets, bar one with nothing to run,
  and never carries.
  `gate.risk` ranks a task's change by the paths it touches:
  a high-risk change widens the scope-`own` keys to the packages that depend on it,
  a low-risk change narrows the scope-`diff` keys to the changed packages alone,
  with each package whose tests name a variable a `//go:embed` directive fills from a changed file,
  on the `finalize` key a low-risk change runs every tier over its diff through its own language's row,
  as `gate.tiers.<tier>.diff_only` does,
  a high-risk change runs a `gate.tiers.<tier>.diff_only` tier whole and keeps Finalize from narrowing its gate call,
  and each level may name the run profile whose Code-Review settings, every `loom.code` key of its block, the run takes.
  [dotnet-hub.md](../languages/dotnet-hub.md) sets a .NET hub up.
  See the `internal/gatecli` package documentation.
- **quarry** — the planner's only source of glyph spellings:
  read-only repository queries over the current worktree's own glyph alphabet, plus two verbs that write
  (`internal/quarrycli`; `lym quarry toc|glyphs|resolve|expand|move|reencode`).
  Each query delegates to a `planglyph` wrapper and emits quarry's own rendering verbatim,
  with no repository-path flag on any of them.
  Every verb takes an absolute path inside the worktree, alone or in a glyph, as the repository-relative one,
  and refuses one outside it.
  The internal `lym quarry probe` checks that the binary parses a source file it carries and prints the build's commit;
  an install runs it on a new `lym`.
  `toc` answers a table-of-contents query for a path;
  `glyphs` answers the same query under quarry's frozen depth-all/symbols-on preset,
  projected into a flat, depth-first index — the spelling the planner copies verbatim,
  and with `--text` quarry's own one-line-per-symbol view, which a line filter can cut whole symbols from;
  `resolve` checks that one or more copied spellings, given positionally in one call, name something real,
  answering each glyph separately:
  it prints every answer and exits non-zero when any glyph is negative,
  unless a glyph holds an absolute path outside the worktree, which fails the whole call;
  `expand` reports a type glyph's own head plus every member whose owner chain begins with it.
  `lym quarry move` moves a declaration, named by glyph,
  or a `path:start-end` line span to another file or within one, byte for byte,
  so an agent whose shell edits are refused never retypes a block to move it.
  Source and destination may each lie under the worktree's `.scratch` link,
  which takes a block out of the code and back into it.
  `lym quarry reencode` converts one file of the worktree to UTF-8 from the encoding its `--from` names,
  so an agent whose edit tools refuse the file never writes it again from what it read.
  It refuses a file whose bytes the result does not encode back to, one that holds UTF-8 already,
  and one git or lym keeps.
  An all-ASCII file reads as UTF-8 already,
  so it converts from UTF-16 only when most of its characters are not NUL
  and have a high byte that is NUL or a control byte other than tab, LF and CR,
  as in English, Russian or Thai text, so mostly Chinese or Devanagari text is refused,
  and it never converts from EBCDIC.
  It refuses `utf-16` as a name, since that gives no byte order.
  `delta` and `name` are absent:
  both are pipeline-internal,
  and `name` in an agent's hands is a glyph-spelling machine, the one thing the copied-verbatim rule exists to prevent.
  `quarrycli` is a named deviation from the package-naming rule:
  it imports `internal/planglyph`, `internal/linemove` and `internal/reencode`, not a `quarryengine`.
- **discussionparser** (`internal/discussionparser`) — the sole reader of `_lym/discussion/`'s on-disk format;
  it reads the decision record's required sections, the support log's existence and the relevant list's format.
  This leaf, which imports only the standard library, `internal/codefence` and `internal/fsx`,
  takes told absolute paths and declares no location of its own.
  `loomshed.ValidateDiscussion` consumes it, and through it `loomshed.NewDiscussionGate`:
  the own gates of the Discussion-Write and Discussion-Burler-Fix rows.
  The Darn-Write row's post-session guard and `lym loom validate-discussion` read it too.
- **summaryparser** (`internal/summaryparser`) — the sole parser of the final-summary artifact's format
  and the sole declarer of its filename.
  The format is defined in [loom-final-summary-spec.md](../../contracts/specs/loom-final-summary-spec.md).
  It takes told paths and declares no directory of its own.
  It imports only the standard library and `internal/codefence`.
  `internal/landingshed`'s `Finalize` and `internal/weaverengine` consume it;
  so do the `description` gate on loom's `Describe` row and the `lym loom validate-description` verb.
- **batcher** — the batchifier registry that groups a plan's flat card list into an implementer's execution batches.
  The named `batcher.profiles` define the groupings, and Weaver picks one in its own config:
  `weaver.batch_profile` defaults to `dag`.
  `dag` uses the dependency-graph batchifier, which groups cards that share code,
  out of plan order where no dependency forbids it, within a budget priced per cold session;
  an empty value resolves to identity, one card per batch.
  It is its own standalone configreg module, separate from Weaver's (`internal/batcher`).
- **stencil** — the operator surface over the hub's producer-prompt stencils:
  `lym stencil list|validate|diff|changed|sync|promote`, in `internal/stencilcli` and `internal/stencilstore`.
  `list` reports every registered stencil's board-copy path and edit state.
  `validate` reports marker mismatches between a board copy and its shipped default.
  `diff` shows upstream changes not yet taken or, with `--all` or `--exit-code`, board edits not yet ported back.
  `changed <slug>` lists the stencils whose board copies changed since that task's run started,
  and tells a copy lym rewrote, as after an update, from one changed by hand.
  `sync` force-refreshes every stencil against the shipped registry, even from an unstamped build,
  and from a `-dev` build in its sandbox hubs alone.
  It commits under its own `lym: sync <subtree> (...)` subject.
  `promote` copies a board-copy edit back into the worktree's `contracts/stencils/` source tree.
  The port-back drift warning classifies a differing board copy as hand-edited, source-ahead, both, neither or behind.
  A hand-edited copy takes `promote`, and a source-ahead copy takes a production deploy.
  A copy that is both takes a manual reconcile, and a copy that is neither takes `lym stencil sync`.
  A behind copy, from a worktree whose HEAD lacks the binary's build commit, takes a sync of the worktree with main.
  `list` and `sync` also cover the deployed `contracts/specs` registry; the other verbs do not:
  a run's start records no spec for `changed` to compare,
  a spec declares no markers for `validate` to compare,
  and `diff` and `promote` both need the worktree source directory a deployed spec does not have.
  The root pre-run seeds both subtrees only when a write is due.
  A board copy moves forward only, by the build ancestry or commit time recorded in its banner (the writer keys).
  It moves only from a clean, stamped production binary;
  an unstamped build, or a dev build in its sandbox, seeds an absent file and warns instead of refreshing.
  Every build with a revision records itself in the banner of what it writes,
  and a dev build's `sync` records it in every untouched copy,
  so a production build leaves the copies of a newer dev build as they stand.
  A due write pulls Bolt first and writes nothing when Bolt cannot be brought up to date.
  Each seed commit is labelled `lym: seed <subtree> (<revision> <channel> <executable>)`.
  A seed commit that conflicts at push is dropped and regenerated.
- **loom** — phased orchestrator: drives its flat, ordered producer list, each row gated by a `Bouncer` review segment.
  The list is `contracts/recipes/tapestry-recipe.yaml`, assembled by `internal/loomrecipe`:
  its `Motif` block runs the rows of `motif-recipe.yaml`
  and its `Arras` block runs `arras-recipe.yaml`'s rows after them.
  Arras's `Ahead-Check` row, after `Record-Seed`,
  decides before any plan is written whether the run plans ahead of its unlanded dependencies.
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
  The packages are `internal/loomcli`, `internal/loomengine`, `internal/loomshed`, `internal/loomrecipe`
  and `internal/shedverbs`.
  The verbs are `lym loom start|resume|step|status|pause|goto|commit-records|validate-discussion|validate-plan|validate-parts|join-parts|insert-card|remove-card|restore-renumber|validate-description|description-rules|call-rules|output-paths|set-aside|lint-comments|lint-pattern|lint-tiers|lint-limits|strip-notebooks|pr-comments|pr-continue|autorun-approve|sampler-done|arbiter|circling accept|continue|decision add|decision replace|decision rule|decision store|parent-review answer|parent-review await|peers|peers show|raddle-propose|raddle-approve|goal-propose|goal-approve`.
  `lym loom raddle-propose` checks the raddle agent's proposal against the format checks.
  `lym loom raddle-approve` records the approval of a proposal that passed, given by the run's parent.
  The raddle agent asks for it with a creel post that expects a reply,
  and that post is the parent's one item about the waiting proposal.
  `lym loom goal-propose` checks a goal interview's record and notes that it is put to the operator.
  `lym loom goal-approve` writes the goal, checks, budget and approval at the record's level to the project,
  once the operator has typed `approve goal` in the Goal-Approval session over that same record.
  `internal/shedverbs` owns the generic `step`/`status`/`pause` verb bodies that `loomcli` arms;
  `internal/loomcli` hosts only `start` and the arming glue.
  `insert-card`, `remove-card` and `restore-renumber` are the plan-editing verbs.
  They add or drop one card and renumber the cards after it through `internal/planparser`.
  A journal makes an interrupted call restorable.
  They refuse a position at or before the last card Weaver has begun.
  They leave card references in done cards,
  and in the overview outside its Card Index once a batch has begun, as they are.
  They hold Weaver's state-mutation lease while they run.
  A second embedded recipe, `contracts/recipes/darn-recipe.yaml`, drives a darn run.
  `Record-Write` writes the decision record and support log from the board entry, with no agent.
  `Drift-Baseline` records the regression scope from config with no agent and starts the baseline capture.
  `Drift-Await` holds the run until the capture passed or the parent deferred it.
  `Drift-Expect` seals the changes the task is expected to make.
  One gated `Darn-Write` writer reads the record as its scope, edits, tests and commits;
  its `drift` gate entry checks the code's changes against that expectation,
  and halts for the parent's `lym drift amend` once only values the writer was told of and left are unexpected.
  For an entry labelled `bug`, unless the run ends as a dossier, its `red-first` gate entry runs `lym gate red-first`
  and holds the handoff until a test the diff adds or changes fails on the merge base,
  unless the parent or the run relay's answerer recorded an added decision titled `No test seam`,
  or the parent one titled `No bug fixed` for a change that only adds tests pinning existing behaviour;
  a diff from the merge base that changes only prose, every path a `.md` file, passes with no decision;
  a diff with no test holds the handoff without spending an attempt until a new commit or that record;
  the check judges each test by the red-first kind of its own language's row,
  and tests of a row that names the kind `none` pass the gate, since the check cannot judge them;
  the fix's commit carries a `Root-Cause:` trailer that the `Code-Review` perch checks.
  Its `followup` gate entry holds the handoff while the entry's open follow-up note waits for the run's text,
  and so does that of the `Describe` row of every recipe.
  `Drift-Verify` checks the writer's code by containment and has a judge rule on the expected changes.
  The judge also rules on each loosened check,
  an assertion, tolerance or limit widened or removed in a test existing at the review base,
  as caused or uncaused.
  A removed assertion that another test still holds, no looser, is no loosened check.
  An uncaused one makes the row Stuck until a `Loosened-Check` trailer commit, a revert
  or a commit adding the dropped checks to a test, then `lym loom resume`.
  A change to a file of the review range has the judge rule on the uncaused file again.
  The `Code-Review` perch (`Code-Bouncer`, `Code-Burler-Review` and `Code-Burler-Fix`) reviews the committed diff.
  It carries its open findings into the record.
  `Drift-Recheck` then checks again, by containment and the judge, the code the perch's fixes committed.
  `Describe` rewrites the change description from the final diff.
  PR-Review and Finalize follow, with no discussion, plan or Weave rows.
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
  so a task switches them on with `{"drift": {"scope": "full"}}` in its `run_settings`,
  and otherwise each is recorded skipped.
  With them on, the `lym drift` verbs serve the run's worktree,
  and a Drift Stuck routes the code fix to `Sampler-Session`.
  Then one `Sampler-Session` row keeps a single interactive agent session in the run's worktree.
  The agent works with the operator and commits as it goes.
  The operator ends the build with `lym loom sampler-done`.
  The row's session is kept like PR-Review's, and the row wakes on the file event of its record.
  `lym loom sampler-done` writes the done flag that ends the row, at the row's current entry stamp.
  The operator or the agent runs it on a committed worktree.
  The verb refuses, by the recipe's rows, on a recipe with no `SamplerSession` row.
  The `Code-Review` perch follows; its rows are recorded skipped unless `sampler.code_review` holds.
  `Describe` runs either way.
  Then PR-Review and Finalize, with no discussion, plan or Weave rows.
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
  A run of any other recipe is refused, naming the `lym batten` verbs;
  a seed naming no recipe this lym knows is refused, naming the re-seed.
  A verb that applies to some loom recipes refuses on the others by the recipe's rows, never its name:
  `validate-plan`, `insert-card`, `remove-card` and `restore-renumber` refuse on a recipe with no Plan-Write row;
  such a recipe has no plan.
  `validate-parts` refuses on a recipe with no Parts-Write row, which writes no parts file.
  `join-parts` refuses on a recipe with no Parts-Plan-Write row, which has no parts to join.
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
  The window is opened with the worktree's console title,
  the recipe standing where the slug does, as in `T4 [ly:P3] tapestry`.
  In a beam's session the window sits right after the `runs` strand's.
  It then spawns the per-hub watchdog daemon, best-effort.
  With both the run lock and the driver lock free, it spawns the detached Go driver,
  `internal/sheddriver` mounted by `lym loom drive`, whose driver lock the handshake waits for.
  Before that spawn it ends any driver session an earlier lym left in the worktree's reed session.
  It prints the success envelope and never attaches a tmux client (`lym reed attach` shows the session);
  the operator's terminal is Selvage, not a strand.
  A driver holding the run lock over a run halted at a hand-back is finishing its post-run work,
  and one holding its driver lock is still settling the stop,
  so `start` and `resume` wait for the park or the lock's release, up to the caller's keep-warm cap, and then act;
  past the cap, or at once with `--no-wait`, they refuse with the retryable kind `driver_not_parked`.
  A Go driver waiting out a network failure is answered at once, naming the wait.
  Batten starts its child with `--no-wait`, and its Inner-Run retries the refusal,
  at most once per `notice_probe_s`.
  `start` refuses with the retryable kind `driver_starting` when its spawned Go driver is still starting.
  Such a driver is alive but holds no driver lock when the handshake's wait ends.
  Batten's Inner-Run then yields, and adopts that driver on a later pass once it holds the lock.
  `start` refuses with the non-retryable kind `merge_in_progress` over a pair with an unfinished merge.
  The refusal applies when `start` would spawn a driver.
  It lists the conflicted paths under `conflicts` and names the remedy.
  A parked fabric `merge-in` of the run's own parent branch does not stop a run at Ahead-Await, Dependency-Await or Finalize.
  Each of these rows aborts and redoes the merge.
  Ahead-Await and Dependency-Await make the exception only while their parent merge is still to come.
  `lym loom resume` makes the same exception.
  `start` and `resume` refuse a run a live pause covers with the retryable kind `paused`,
  which batten records as a stop the pause caused.
  `lym loom resume` spawns a driver for a halted run that has none.
  A run awaiting at a review segment's Bouncer row with a pending circling decision is resumed the same way:
  its driver's step re-calls the Bouncer, which acts on the decision.
  `start` and `resume` refuse a run parked at a dependency wait row with the retryable kind `parked`,
  unless the dobby's `--resume-parked` pass starts it.
  Batten's Inner-Run yields on that refusal, and the dobby resumes the run once its dependencies land.
  Before `resume` spawns a driver it brings reed up and restores the run's status strand, as `start` does.
  It refuses every other state with its way forward.
  [refusal-spec.md](../../contracts/specs/refusal-spec.md) defines a way forward.
  `step` bootstraps idempotently, as `start` does, but never adds or removes the status strand.
  It drives one producer through `shedengine.Shed`'s own `Step` and emits a JSON envelope.
  It spawns no detached driver, which makes it the single-producer primitive an external supervisor drives.
  `step --until-stop` runs one child step after another in a loop.
  It returns the one envelope of the first stop, with a `loop` object beside the stop step's envelope.
  A step at a row that waits on the operator reads as active to the loop's watchdog and as a live wait to dobby.
  Those rows are Beam-Await, PR-Review and Sampler-Session.
  `status` reports the current phase as a single JSON envelope and, with `--watch`, tails it.
  It prints a line only when the composed activity changes;
  a wait's growing elapsed time alone is no change.
  On a terminal `status` renders a human view instead, and `--json` forces the envelope there;
  `--watch --json` is refused.
  `status` also carries a waiting note while a run waits, such as on a verify, a shuttle wait or an agent's open dialog.
  The note names the producer, what it waits on and for how long.
  The envelope carries `run_id`, `progress` and `last_step`.
  `progress` is the main-line position and bounce count over the recipe's producer graph.
  `last_step` is the record the `step` verb keeps under `.lym`.
  It also carries the build identity (`vcs_revision`, `vcs_modified`) of the `lym` that ran that step.
  `binary_changed` is true when the running `lym` is a different known build.
  `idle_gaps`, an `idle` line each in the human view,
  names every stretch of the history of five minutes or more in which no step ran.
  Each history entry a producer call writes records the call's start in `started_at` beside its `at`.
  A routed `stuck` reads as `bounced to <row>` in `activity.last`.
  The run directory is named by the worktree slug (`_lym/shed/<slug>/`).
  `self` is an alias that resolves to it.
  `pause` records a `--before` or `--after` condition and refuses bare.
  The refusal names `lym tender pause` for stopping the agents.
  `validate-discussion` runs the same checks Discussion-Write's and Discussion-Burler-Fix's own gates run, standalone.
  It exits 0 on a clean gate and 1 otherwise, with findings in the failure envelope.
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
  or once that segment has run, until its Finalize row;
  a later call on how the run goes on becomes a ruling recorded with `decision rule`,
  and work outside the run becomes a board note in the task's project.
  `decision rule` sends each live agent one notice quoting the ruling.
  At the Describe row, where no agent can change the work any more,
  it takes only a call with `--no-change`, and sends no notice.
  `decision add` still takes a `bug` entry's record titled `No test seam` or `No bug fixed` that changes nothing else.
  At a Code-Review decision escalation,
  `lym loom circling continue --in-scope <finding-id>` rules a finding the record already asks for in scope,
  and the next round's fixer takes it.
  `--pattern-entry <id> --pattern-action adds|changes|removes|withdraws` writes the entry's bullet too.
  The bullet goes under `## PATTERN changes`; for `withdraws`, the call strikes it in the same commit.
  `--from <file>` in place of the per-entry flags records a JSON array of such calls in one write and one commit.
  Each live agent gets one notice naming the new headings.
  The verb also works on a Record-Write run once Record-Write has committed the record, under these checks:
  the record equals its committed copy;
  it holds every `Added after Discussion` entry its history held;
  and the committed record holds the appended entry afterwards.
  `decision replace` takes `[<slug>] --by parent|operator|arbiter --from <file> --title <t> --base-sha256 <hex>`.
  It writes the file as the record, changing or withdrawing earlier calls and folding added entries,
  and commits it with a `Lym-Record-Replaced` trailer.
  The dropped-entry check reads the record's history back to the newest replace only.
  It is refused unless the record at HEAD hashes to the base,
  and refuses a file that changes a carry-over block, drops or changes a ruling block,
  or inserts or rewrites an added entry.
  Before the Discussion approval, and between the plan's approval and the last Weave row,
  it is refused and `add` records the call.
  `add`, `replace`, `store`, `rule`, the arbiter's ruling writer and the review carry-over writer
  hold one per-run decision lock.
  `add`, `replace` and `rule` refresh the board copy of every stored record, a raddle run's included,
  and `store` makes that copy by hand;
  `add`, `replace` and `store` are refused on a raddle run whose filing is done.
  A Sketch's stored record is folded with `lym board upsert --record-file`.
  Each refusal names its way forward by the run's current row.
  `--amends-plan` marks a decision that amends the approved plan.
  The call also appends the title of each entry to the plan amendment record, committed with the entries.
  It is refused on a recipe with no Plan-Write row and for a plan that is not approved.
  It is refused while Discussion-Write or Goal-Approval is running.
  It refuses a named session that is not an orch on the run's beam chain:
  the orchs above the run's pair, or for a beam's project record the beam's own orch and those above it.
  The operator's own unnamed shell always passes.
  It resumes nothing.
  After the commit it sends one creel line to each live shuttle run of the worktree.
  The line names the record and the heading of each entry.
  The tackler, the arbiter and the caller get no line.
  It reports the strands told under `notified` and any failed notice under `notice_errors`, without failing.
  A Weaver strand, which reads no whole record, gets every entry's text inline,
  and the verb records each such notice in Weaver's state.
  A Weaver strand of a run that is not running gets no notice and is named under `notice_held_back`.
  `validate-plan` runs the same checks a non-twill Plan-Write run's and Plan-Burler-Fix's own gates run, standalone.
  The exit-code and findings-envelope contract is the same as `validate-discussion`'s.
  It works over the current worktree's plan instead of its discussion.
  `validate-plan --lens-review` runs the check a twill-spawned Plan-Write run's own gate runs:
  the flag-less checks plus a check that the plan directory's `lens-review.md` holds a recorded lens review.
  `validate-plan --overlay` runs the flag-less checks over the plan with proposed file contents laid over it in memory.
  The contents are for its existing plan files and come from stdin as one JSON object.
  It writes no plan file, so a fix can be checked before any file is edited.
  `validate-plan --part <name>` runs the check a part writer's own gate runs over the named part's plan.
  The part's external exports are in scope.
  It refuses on a recipe with no Parts-Plan-Write row.
  `validate-parts` runs the check the parts gate runs over the parts file, standalone.
  It has the same exit-code and findings-envelope contract.
  `join-parts` is the chair's one call that joins the parts' plans into the plan directory;
  it runs only from the chair of a running Parts-Plan-Write row,
  so a halted or later run, a part writer, a Plan-Burler-Fix fixer and Weaver cannot reach it,
  and it overwrites only the plan directory.
  It renumbers the card references in the parts' text and lists the lines it cannot judge.
  `validate-description` runs the same checks the `Describe` row's `description` gate runs, standalone.
  It checks `_lym/landing/summary.md`, with the same exit-code and findings-envelope contract,
  from any directory of the worktree or its records sibling.
  `lint-comments [--base <commit>]` runs `internal/commentlint` over the worktree:
  it reports the fixed-column-wrapped breaks and the over-long lines in `//` comment blocks that the working tree creates,
  uncommitted edits and untracked files included.
  In a hub one of whose languages takes Go's gate extras it reads the source files of that language,
  and none on any other hub.
  It compares the working tree with HEAD, or with `--base` when given.
  `lint-pattern [--base <commit>]` runs `internal/patternlint` over the worktree:
  it compares the working tree's `PATTERN.md` with HEAD's, or with that of `--base` when given.
  It fails when the overview grew past its headroom line, naming the bytes to cut.
  An overview that stays above the line or shrinks passes,
  and so does the size a merge of the parent since `--base` left, up to the hard cap.
  `lint-tiers [--base <commit>]` runs `internal/tierlint` over the worktree:
  it reports each `_test.go` file the working tree changes that breaks the test tier rule, untracked files included.
  It compares the working tree with HEAD, or with `--base` when given.
  `lint-limits` checks two limits that the source alone can break, and is no lint step of a gate key.
  It runs `internal/helplint` for the help texts over the cap the repository declares,
  and the test count check of `lym gate test`
  for the packages that declare more tests than at the merge base with the parent branch.
  A repository without a cap or without Go tests passes that part.
  The lints only read git and files.
  `strip-notebooks [--base <commit>]` runs `internal/notebooklint` over the worktree:
  it clears the outputs and execution counts of each `.ipynb` file the working tree changes against HEAD,
  or against `--base`,
  untracked files included, and never rewrites a notebook the change leaves alone.
  The row verify gate refuses a notebook the branch changed that still holds them.
  The functions of `lint-comments`, `lint-pattern` and `lint-tiers`
  run as the lint steps that a `gate.yaml` gate key lists,
  such as the template's `card` key.
  They run inside that key's `lym gate test` call.
  `lint-comments` and `lint-limits` run from the anchored directory, any directory below it,
  or anywhere in the records sibling,
  and from each they act on the same worktree's code checkout.
  `output-paths` prints the output files of the caller's run as absolute paths, by name, from the run's shuttle record.
  An agent asks it right before it writes an output file, from any directory of the worktree,
  so no handoff or note of an agent carries an output path.
  A caller that is no agent of the worktree gets the runs of the row in progress,
  unless it is a strand and a record there does not read.
  `set-aside` moves untracked files that came after the run's start under `.scratch/`, by the ids it lists them with.
  `lym loom description-rules` prints the hub's copy of the final-summary spec,
  the format and content rules of a change description, from any worktree of the hub, and arms no run.
  `lym loom call-rules` prints the hub's copy of the run-calls spec the same way:
  the causes of a review escalation, who settles a run-level call, how a call is recorded and what a closed scope takes.
  A review segment's escalation to the run's parent halts the run `awaiting`, the planned hand-off state:
  it behaves like `blocked` for resume.
  It spends no bounce budget, triggers no friction reflection and raises no anomaly.
  A `blocked` or `failed` halt writes a Go halt note.
  Neither the halt nor any row of the run starts a reflection;
  a dobby reflects over the note once the run's `Land` hands it on.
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
  At either stop both verbs refuse a named session that is not an orch on the run's beam chain.
  The run's arbiter passes at a review segment's escalation while its attempt holds the stop, and never at Finalize.
  A `continue` past the soft cap runs one more round without spending budget;
  no round at or past the hard cap is continued.
  In an amendment that cap is at most one past `loom.review.amend_max_bounces`.
  The arbiter may grant a segment one extra round past its hard cap with `lym loom circling continue --extra-round`,
  once per segment per run.
  For every reader of the cap, the grant raises it to one past the later of the cap and the granted round,
  so the round after the granted one runs even where the granted round was already past the cap.
  A grant carried into a later generation, whose round numbers start afresh, raises the cap by one.
  The grant also admits `--in-scope` at an escalation of any cause.
  Batten does not resume a batten-driven run on such a decision.
  The run is resumed the same way, with `lym loom resume` in the task worktree.
  The `Weave` row commits the plan directory alongside its run record.
  `commit-records` commits the run's records through fabric and starts the pair's pusher,
  which pushes them and the task branch.
  The records are the status file, the review round record, friction notes and drive reports.
  The driver commits them itself at a hand-back, before it leaves the park marker the next `lym loom start` clears.
  A tree with nothing to commit succeeds without a commit.
  Friction notes live under `_lym/loom/friction/`.
  Drive reports live under `_lym/shed/<slug>/drive-reports/`.
  Both are committed with the run.
  Every `lym loom start` or `step` commits whatever the friction directory holds along with the seed.
  A task's first one clears the directory first.
  Besides the agents' notes, the friction directory holds the Go-written halt notes, which name their anomaly kind.
  It holds the crash-resume notes written at a `step` entry too.
  So are the driver's `go-driver-paused` notes, written when a run paused with no reason given.
  `lym loom start` writes a handoff voucher before it spawns a driver,
  so a deliberate resume never reads as a crash.
  A tapestry run's tail is:
  `Weave → Drift-Verify → Code-Review → Drift-Recheck → Describe → PR-Review → Finalize`.
  `Code-Review` is the Code-Perch of `Code-Bouncer`, `Code-Burler-Review` and `Code-Burler-Fix`.
  A darn run's tail is:
  `Darn-Write → Drift-Verify → Code-Review → Drift-Recheck → Describe → Dossier-File → No-Change-Check → PR-Review → Finalize`.
  `Dossier-File` runs only with `darn.dossier` on, and `PR-Review` and `Finalize` only with it off.
  It makes the writer's report `_lym/landing/dossier.md` the body of the run's board entry, which becomes a dossier.
  It halts Stuck when the report is missing or blank, or when the task branch changes a path.
  `No-Change-Check` runs only with `darn.no_change` on, as the profile `evaluation` sets it,
  and halts Stuck when the task branch changes a path.
  `Drift-Recheck` runs the `DriftVerify` engine again on code committed after `Drift-Verify`'s last check,
  and its Stuck goes through the stop chain to the parent, with no route back to `Drift-Verify`.
  It rules on each loosened check as `Drift-Verify` does, and an uncaused one makes it Stuck the same way.
  The regression rows are `Drift-Baseline`, `Drift-Await`, `Drift-Expect`, `Drift-Verify` and `Drift-Recheck`.
  Each carries the entry gate `drift.enabled` of the hub-wide `drift.yaml`.
  A row whose entry gate fails is recorded skipped, and nothing is spawned or run for it.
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
  `beam.pull_request: review`, the default, waits for the operator;
  `off` opens none unless GitHub's rules for the parent branch require one;
  `trail` passes, and `Finalize` opens the pull request and squash-merges it at once.
  Under `review` the row keeps one interactive PR-Review session in the task's window, whatever the run's autonomy,
  on `landing.pr_reviewer`'s model and under the publish shell guard.
  The operator works the pull request with its agent, which answers comments and commits fixes.
  The agent reads the comments with `lym loom pr-comments`, since the guard refuses a raw `gh` read of them.
  The verb trusts the accounts intake trusts, and prints every other account's comments apart, as data with the author named.
  The row stops the session at every verdict and around each read that may end the review, and resumes it after;
  a session that ends while the review is open halts the row, and the resume resumes it.
  The wait gates and pushes a commit made in the task worktree through the `pr-review` gate key,
  never onto a merged pull request.
  It mails a failure to the session once per head;
  a failure it cannot mail, and one in an ended review, halts the row.
  A failure outside the change, such as a file another process held open, is retried with `lym loom pr-continue`.
  That verb also ends the review once a head passes the gate, so it needs the operator's word.
  It reads the pull request at most once a minute and before each gate.
  It ends Done when the pull request is merged or approved at the gated head.
  It also ends Done when `lym loom pr-continue` ends the review on the operator's word.
  The operator runs the verb, or the session or an orch runs it when the operator says so;
  it refuses any other lym agent session.
  That ending leaves the pull request for `Finalize` to merge on GitHub.
  A commit pushed to the pull request's branch on GitHub by hand, which the task worktree lacks, halts the row.
  A re-entry on a review not ended, with the pull request open, halts on it before any push.
  Any other ending is Stuck.
  A pause that covers the run holds it.
  `Finalize` merges the parent's tip into the task in place with no parent lock held.
  It runs its owner checks before that merge, and again under the lock.
  It resolves a conflict with the conflict session,
  which hands back one whose two sides ask for different results,
  whose other side it cannot find out, or whose result needs content the task worktree lacks.
  After each merge of the parent it halts a change that adds or changes a file an editor or direnv runs on open,
  as `internal/autorunfiles` lists them,
  until the operator approves those files as they stand with `lym loom autorun-approve` from a host shell.
  When the anchor is a subdirectory of the worktree root,
  it also halts a change that adds a path under the `_lym` or `.lym` directory at that root,
  and the way forward is to remove the path from the task branch and then run `lym loom resume`.
  While another live run holds the parent lock, it then gates its lock-free merge with no lock held,
  unless that run's batch gates it or its gate is young enough to take it.
  A failure runs the merge fixer, and a fixer change sends it back to the lock-free merge.
  Unless that gate passed, it then waits up to `landing.batch_wait_min`, with no lock held, for other runs on its parent.
  Those are the runs past their recipe's last review row and at `Finalize` or estimated to reach it within that time.
  A run whose landing an action holds is not waited for: it waits for that action before its own lock-free merge.
  It then waits in the parent lock's queue,
  and the lock's holder gates and lands up to `landing.batch_max` queued runs together.
  What that gate changes in tracked files, such as a package manager's lock file, is discarded.
  A run that joins the queue early in the holder's gate stops that gate,
  and the holder gates again with the run in its batch.
  That holds for the holder's first gate after each take of its batch, within `landing.batch_restart_min` of its start.
  It holds too for each rerun of a batch gate that failed with no failed run.
  A gate that failed so under the lock, as in a farm outage, runs again with the lock held until a call judges the code or a pause that names Finalize halts the row.
  Under the lock, a run whose task head and parent head are those that gate passed leads a batch
  only while another run waits, and otherwise runs no gate and lands alone.
  A landing that takes or drops a pull request, or holds a fixer change no gate has passed, cannot share a batch.
  It frees the lock once and waits for the runs already queued to land first.
  Any other run merges the parent again under the lock,
  then runs the `finalize` gate key and the merge fixer in finalize mode.
  When a gate fails and the parent has moved since the gated merge,
  it merges the parent and gates again before a fixer turn.
  When every failed test also fails on the parent alone, the row halts naming the parent, and no fixer runs.
  A run on the parent that gets no verdict halts the row with no fixer too.
  After a passing gate it fetches the parent again,
  and when the parent or the task branch has moved since, it merges the parent and gates once more;
  a second move stops the run.
  It lands on the parent with the credit block and releases the lock on every exit.
  It frees the lock while its fixer or fix review works.
  It then runs both passes again and retakes the lock at the front of the queue.
  It merges the parent anew and verifies under the lock before it lands;
  a tree already verified under the same gate config skips the verify, unless a gate key the verify runs sets `reuse` to false.
  Finalize never reroutes.
  A fixer change over the caps goes to its fix review, which reads only the fixer's commits.
  A rejection hands the findings back to the fixer to fix in place,
  for up to `landing.finalize_fix_review_rounds` reviews.
  An approval lands the change.
  The last review that does not approve halts for the operator.
  The operator's `lym loom circling accept` lands the change with the open findings in the change description.
  The landing commit's message and the GitHub merge list what the fixer changed and why, from its reports.
  A halt at `Finalize` is handed back to the orch through every driver.
  Its causes include a spent or failed fixer, fix reviews out of rounds, a failure the parent has too
  and a conflict handed back for a decision.
  The status marks the halt `hand_back`.
  On a loom run a fixer's escalate halts with `EscalateStopPrefix` instead.
  It is not marked `hand_back`, and it goes to the arbiter first, reaching the orch only as the arbiter's hand-on.
  `Weave` reroutes to `Plan-Burler-Review` after a stuck run leaves a new plan conflict.
  `Describe` writes the change description at `_lym/landing/summary.md`, the single source for the landing commit.
  Code-Review raises no finding about that text, since `Describe` writes it anew after the review.
  `Describe` is told the changed tests a passing verify call left unrun and no later one ran,
  and the description names them.
  Its `description` gate, `validate-description` and `lym beam describe`
  refuse each line that matches a `landing.describe_forbidden_terms` pattern.
  The template's patterns name LoomYard's own vocabulary, which a repository's reader never sees;
  a hub whose repository owns those names, as LoomYard's own hub does, sets the key to `[]`.
  A reviewer assistant on `landing.describe_review`'s model checks the description against the diff and the scope.
  Once the description passes that gate, the reviewer is released to read it,
  and the writer's turn end waits for the reviewer's report,
  at most `landing.describe_review_timeout_min` without a break.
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
  At the implementer row it also shows the implementer, as `running · Weave · Weaver`.
  The run's start write is one of them and names its first row.
  The board README shows where each run stands from these writes; a failed board write only warns.
  Batten writes the same form for its own rows before `Run-Shed`, from its `Worktree-Create` claim on.
  A run with no `Finalize` row ends by closing its entry.
  A motif run makes the entry a Sketch, a note of the built-in type `sketch` that never runs and waits for triage.
  A raddle run ends the entry done in its own Raddle-File, never as a Sketch.
  A darn run with `darn.dossier` on makes the entry a dossier in its Dossier-File:
  a note of the built-in type `dossier`, which never runs and waits for the operator's judgement.
  The `landing.fixer` model-spec and `landing.fixer_timeout_min` govern the merge fixer.
  They also govern the fix review session `Finalize` runs over an over-cap fixer change.
  `landing.deploy_branches` lists the base branches whose landing runs `landing.deploy`.
  That command runs after every such landing; for a script at one chosen moment, use an action.
  The other landing keys include `landing.finalize_fix_attempts`, `landing.finalize_fix_max_lines`,
  `landing.finalize_fix_review_rounds`, `landing.describe` (the `Describe` row's model),
  `landing.describe_timeout_min` and the `landing.credit*` keys.
  An existing hub takes their template defaults until `lym config reconcile --apply` writes them.
  That run also prunes the retired `landing.co_authored_by`, `landing.trailer_text`
  and `landing.engine_trailers` keys.
  `lym loom status --watch` is this module's registered interactive-handoff exception.
  The `internal/clihelp` package documentation defines the exception.
  It self-displays the polled status line, then blocks forever as its own keepalive tail.
  Every fallible step runs pre-flight, on the envelope, and only that tail is exempt from emitting JSON.
  loom's config module is `loom.yaml`, which holds what every loom recipe shares,
  such as the `loom.review.judge` role model-spec
  and the shared `loom.review.reviewer_model` and `loom.review.fixer_model`.
  `loom.review.reviewer_model` and `loom.review.fixer_model` each take one model-spec or a per-round list.
  `loom.review.seed` names the Bouncer seed pass model.
  `motif.discussion.judge`/`loom.code.judge` and `motif.discussion.seed`/`loom.code.seed`
  override the judge and seed per review segment.
  An empty one takes its fallback.
  `loom.code.reviewer_model`/`loom.code.fixer_model` and `motif.discussion.reviewer_model`/`motif.discussion.fixer_model`
  override them per review segment, Code and Discussion.
  `motif.yaml` is the motif recipe's module and holds the Discussion keys,
  including the `motif.discussion.model` role model-spec.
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
  `motif.discussion.timeout_min`/`loom.review.timeout_min` are timeouts.
  `loom.raddle.model` is the raddle agent's model-spec.
  `loom.raddle.auto_approve` files a raddle proposal once its gate passes, with no operator approval.
  The key decides at every `beam.autonomy` level; at `false` the run's parent approves the proposal.
  `motif.discussion.review_ask_parent` has each Discussion-Review round ask the parent orch to review the decision record.
  `motif.discussion.review_parent_timeout_min` sets the minutes from that ask to its deadline,
  capped so the reviewer keeps room to consolidate before `loom.review.timeout_min`; both are open to `run_settings`.
  The parent answers with `lym loom parent-review answer`, and the reviewer waits with `lym loom parent-review await`.
  A round asks when the record is new to the parent or rewritten since its last ask,
  or to confirm the fixes of its findings.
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
  A round with an open BLOCKING finding escalates instead of being accepted,
  and the arbiter settles it by its budget rules or hands it on to the run's parent.
  A verifier pass first checks each such finding the fixer reported fixed against the fix commits,
  and closes the ones it confirms.
  `arras.yaml` is the arras recipe's module, per-worktree, and holds the plan perch's own keys.
  Those are the `arras.plan.model` model-spec, `arras.plan.timeout_min`
  and `arras.plan.lenses`.
  They also include `arras.plan.reviewer_model`/`arras.plan.fixer_model`
  and `arras.plan.reviewer_fan`/`arras.plan.fixer_fan`.
  `arras.plan.assist_reviewer_model`/`arras.plan.assist_reviewer_fan`
  and `arras.plan.judge`/`arras.plan.seed` are plan keys too.
  So are `arras.plan.max_bounces`, `arras.plan.hard_max_bounces` and `arras.plan.auto_accept`.
  An unset model list, judge or seed, a null budget and a hard cap of 0 take `loom.yaml`'s value.
  Both modules reconcile via `lym config reconcile --apply`.
  The bare verb is a dry run that only reports added and removed keys and writes nothing.
  Reconcile drops the retired `merge_*` perch keys, `rework`, `alignment_pr_approve`, `alignment`,
  `alignment_timeout_min`, `skip_alignment` and `parent_review_wait_min`.
  The driver, tackler and arbiter keys live in `shed.yaml` alone.
  A loom recipe that needs other values sets them in its profile block's `shed` object.
  That object lands in the pair's local `shed.yaml` layer like any run setting.
  The Discussion producer is a seat table run on `MultiLLMProducer`,
  built by `DiscussionTable` in `internal/loomengine`'s `discussiontable.go`.
  Its prompt is `contracts/stencils/loom/loom-template-discussion.md`,
  an embedded default in the top-level `contracts/stencils` package, read at call time from the hub's stencils directory.
  The producer runs in one of two modes, selected by `motif.discussion.interactive`.
  Interactive mode lets an operator interview the agent from its pane.
  Autonomous mode, the default, has the agent self-judge every answer.
  `motif.discussion.goal_interview`, set beside it in a task's `run_settings`,
  makes an interactive Discussion the interview a goal project starts with.
  The lead then reads the project and every dossier it names before its first question, asks what the operator pictures,
  and writes a record that also states the goal's checks and budget, and the level the project is worked at.
  Its review passes with what it leaves open filed in the record, and no escalation of it awaits the parent.
  The `Goal-Approval` row then runs one interactive session, on the Discussion's model and timeout,
  that settles what is open with the operator and has them approve the goal.
  Only after that approval does the run's entry hold the record; every other run passes over the row.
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
  With `motif.discussion.lenses` naming a `lenses.yaml` fan,
  the lead settles its design and writes and self-checks the record.
  It then forks itself once per lens of that fan, takes the forks' findings in and finalises.
  The forks review the record their inherited context holds, without reading it again.
  Only the lead forks, never an advisor.
  An empty `motif.discussion.lenses` turns the forks off, and the key is closed to the local layer.
  The lead opens with `contracts/stencils/loom/loom-template-discussion-chair.md`.
  That stencil includes the discussion stencil whole and adds the advisors section.
  The section also covers a lead with no advisors.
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
  `contracts/specs/twill-lens-report-spec.md` pins its format.
  The plan writer runs `validate-plan --lens-review` as its last self-check.
  Its gate refuses Done until `lens-review.md` holds the lens review.
  The row keeps its name, `gates` key and routing.
  With `arras.plan.lenses` empty, the plan writer writes the plan alone with no forks.
  The key is open to the local layer,
  so a run profile or a task's `run_settings` can name another fan or turn the forks off.
  Plan has no advisor key.
  With `arras.plan.split` true, the plan is written in two steps by the `Parts-Write` and `Parts-Plan-Write` rows.
  They sit between `Drift-Baseline` and `Plan-Write`.
  Each carries the entry gate `arras.plan.split`, and `Plan-Write` carries `arras.plan.split != true`.
  With the flag off, both rows are recorded skipped and `Plan-Write` runs;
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
  `internal/shedadapters` holds the engine adapters with their shared context and archive helpers:
  the `Weaver` adapter, the Burler review row and fix row producers and `MultiLLMProducer` over `seatengine`.
  The Bouncer, the generic review-gate producer, is not a wrapper over an engine.
  The engine has no verb of its own:
  a product's own CLI constructs a `Shed` with its own producer list and calls `Step`.
  `internal/testkit/shedcheckkit` is the structural checker over an assembled producer list,
  and a `go test` invariant enforces it over loom's own list.
  Its package documentation lists the finding kinds it reports.
  The `registry` map literal of `internal/shedrecipe` declares every engine name a recipe row may use.
  The recipe file format and the loader/builder are `internal/shedbuild`.
  Loom's own recipe is `contracts/recipes/tapestry-recipe.yaml`.
  `internal/loomrecipe` assembles it into the `*shedengine.Shed` that `internal/loomcli` runs.
  `internal/shedverbs` holds the `step`/`status`/`pause`/`goto` cobra bodies
  every arming module builds its own subtree from.
  It owns no path of its own and derives nothing.
  `lym loom` arms them for every recipe but `batten`, and `lym batten` for that one.
  `lym shed seed <run-id> --recipe <name> [--driver <name>] [--param k=v]`, in `internal/shedcli`,
  writes a run's first seed without starting it.
  `go` is the one driver there is, and the default.
  A seed written by an earlier lym that names the removed `llm` driver reads as `go`.
  The seed verb refuses fabric's own checkouts, the Board checkout and a pair's other side, where no run is ever driven.
  It also refuses a recipe's seed wherever that recipe's own verbs would refuse to drive it:
  a batten seed anywhere but the hub's prime worktree.
  The generic `step` envelope printed on stdout names the `trace_file` the invocation wrote,
  and the `envelope_path` of the full envelope.
  A batten step that succeeds then moves its trace into the file the day's steps of that run share,
  `trace-shared-<day>-batten-step-<slug>.log` in the same directory, where its `trace_id` finds its lines;
  see the `internal/logger` package documentation.
  The full envelope holds the run's `friction_dir` and `scratch_dir`.
  `status` names `trace_dir`, and fabric writes every recorded mutation to that trace.
  At a stop it cannot settle, the driver spawns a cold arbiter agent, whose verdict it applies or hands on.
  While the task worktree exists, the arbiter may make one fix of its own, committed on the task branch.
  A resume after its commits names a goto, so the run's own rows check the fix.
  A tackler's own hand-back reaches the arbiter before the run's parent.
  The arbiter takes the tackler's recommended option, or its own, where the call stays within the entry's goal and record.
  It then records the call with `lym loom decision add --by arbiter` and resumes the run.
  Otherwise it hands the stop on, and the parent's question ends with the tackler's.
  `internal/shedrun` is the sole builder of the run-directory paths under the `shed` segment.
  The segment is `_lym/shed/<run-id>/` durable and `.lym/shed/<run-id>/` ephemeral.
  It also declares the run-id vocabulary, including the default literal `self`, and the `seed.json` contract:
  the closed `recipe`/`driver` vocabularies and the sole `ReadSeed`/`WriteSeed`/`List` reader-writer.
  See [PATTERN-shed-driver](../../pattern/PATTERN-shed-driver.md).
  See the package documentation of each `internal/shed*` package and of `internal/loomrecipe`,
  and [the recipe format](../../contracts/specs/shed-recipe-spec.md).
- **burler** — one review+fix round (`internal/burlerengine` and `internal/burlercli`).
  It runs two fresh sessions, a reviewer and a fixer, with no self-grading, over the shuttle file contract.
  Each is the unnamed lead of its own one-seat table on the seats engine, in strands `burler-review` and `burler-fix`.
  Each review perch's fan key turns the lens fan on for it, and its fix fan key turns on the twill fixer.
  Both are per round and off by default.
  The keys are `motif.discussion.reviewer_fan`, `loom.code.reviewer_fan` and `arras.plan.reviewer_fan`.
  Their partners are `motif.discussion.fixer_fan`, `loom.code.fixer_fan` and `arras.plan.fixer_fan`,
  and the `arras.plan` pair serves a darn run's Code-Review too.
  The `motif.discussion.assist_reviewer_fan`, `loom.code.assist_reviewer_fan` and `arras.plan.assist_reviewer_fan` keys
  name the fan that perch's assistant reviewer runs.
  The forks of a code perch reach the diff through read-only git.
  A round fails when the working tree, the index or HEAD changed while its forks ran,
  or the branch's head on origin moved other than by taking in the branch's own commits,
  whatever their commands look like,
  when a branch, tag or stash changed that a fork's command writes,
  or when a fork tried to push from it.
  The `lenses.fans.review-code` and `lenses.fans.fix-code` fans carry lenses for a committed diff.
  The reviewer writes the review, Go accepts it and records its digest, and only then does a fixer start.
  The fixer validates and fixes the findings.
  It disputes a finding only with evidence that its premise is false or that every fix makes the target worse.
  It fixes a real finding with its own change when the proposed one is wrong.
  A round is profile-driven: `{overlay, source}` fix-scope, tool-use and `language-skills`.
  A code round's seats load the hub's `language.yaml` skills after their own,
  in a `lym loom` run only those of [the languages the task touches](../languages/README.md#the-session-group).
  Each review segment's `<module>.<segment>.reviewer_model` and `<module>.<segment>.fixer_model` keys
  pick each seat's model per round.
  They fall back to `loom.review.reviewer_model` and `loom.review.fixer_model`.
  Cluster review fans the reviewer out into N fork-subagent reviewers by naming a fan from `lenses.yaml`,
  in the segment's reviewer fan setting or in the `cluster-fan` key of a `lym burler run` profile.
  It is never on by default.
  The verdict parse of the frontmatter is strict.
  `lym burler run` is the debug CLI.
  `lym burler validate-review <review-file>` is the read-only review-gate self-check.
  See the `internal/burlerengine` package documentation.
- **hardener** — the `hardener` loom recipe, an autonomous behaviour-review campaign.
  It *runs* a live-substrate module on the substrate `hardener.substrate` names,
  throwaway lym sandbox hubs by default, round after round,
  through the Bouncer, the `burler` review row and a fix row gated by a Go-run live gate,
  and lands the fixes through Finalize.
  The Bouncer's seed pass reads the modules and writes the campaign's charter,
  so a task needs only the modules and an optional focus.
  On the `lym-hub` substrate, `lym harden sandbox new` builds the sandbox hubs,
  two-repository or, with `--single-repo`, one-repository.
  See the `internal/hardenshed` package documentation, which also holds the campaign's method.
- **batten** — drives one task worktree's whole lifecycle as a single Shed run from the hub's prime worktree.
  The lifecycle is to create the worktree, seed the child's own inner run from the Board task's own `recipe`,
  run it to a terminal state, land it into the prime, and tear down.
  The `recipe` is one of `tapestry`, `arras`, `motif`, `raddle`, `darn` and `sampler`.
  An empty `recipe` means `board.default_recipe`.
  `tapestry` runs the `Motif` block and then the `Arras` block.
  `arras` is for a child whose entry holds a stored decision record, such as a part raddle files:
  it runs tapestry's rows after Discussion.
  `motif` is for a Discussion-only child that lands no code.
  `raddle` is for a child that files a Sketch's split on the board, each part under `arras` or `darn`.
  `darn` is for a darn child, and `sampler` for a sampler child.
  Once the child's run is done, the `Close-Window` row runs `batten.close_window_command`,
  by default `lym reed detach` on the task worktree,
  so the task window closes while `Land` still runs.
  A run at `Close-Window` or a later row opens no window again while `batten.close_window` is on.
  A run's place under `beam.max_runs` frees when its board entry ends.
  `Land` first copies the child's friction notes into the hub friction directory under the Bolt checkout's `.lym`,
  when the task's `loom.friction.model` is set and `selfreport.agent_issues` is not off; a failed copy only warns.
  A dobby reflects over the notes there once enough runs have handed theirs on, as the dobby section says.
  The code is `internal/battenshed`, `internal/battenrecipe` and `internal/battencli`.
  Its verbs are `lym batten run|step|status|pause|goto|cancel <run-id>` and `lym batten cleanup [--apply]`.
  `lym batten lock list|release` lists and releases the hub's parent locks.
  A start claims its board entry before it makes a worktree,
  and gives way when the task was set to `draft` before that claim.
  The Worktree-Create row claims again after it pulls the board,
  and refuses the row when the pulled entry is a draft from another machine.
  From the claim on, the board refuses to set the entry to `draft` and names the pause and the cancel.
  `lym batten cancel <slug> [--remove]` ends a run for good from the prime, whatever its state.
  It leaves the task's claim `draft` and keeps batten's record with the cancel's finish, state `cancelled`.
  `--remove` also removes its pair and task branches and deletes the record.
  It archives the task branch's tip first, unless the parent branch contains that tip.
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
  A running run no pause covers shows `waits on a dialog <minutes>` there while an agent of it waits on one.
  Below the dobby come the hub's Claude accounts registered on the machine,
  each by its letters and number with its windows' use, reset, reading age and forecast,
  an absent window, a stale reading and a block named;
  below them the orch lines of the worktree's own orch and of every beam below it.
  The prime's window shows every orch.
  It reads files, taking the dobby's and each driver's lock for an instant to learn whether it is held.
  `lym batten cleanup` is a dry run unless given `--apply`.
  It removes each done run's records run directory with a records commit and a spawned push.
  It also empties that run's scratch beside its lock files, and any orphan scratch older than a day.
  A done motif run is also cleared by `lym beam create` and by the start of a raddle run under its slug.
  The parent worktree's dobby removes any done run itself, with its task branch.
  It does so once its landing is counted, its notice decided, no `[run watch]` line of it is owed
  and its `beam.run_watch` has been read.
  A run is one pass after another.
  The dobby that drives the run runs each pass inside its own process, one goroutine per pass.
  A pass carries a network gate of its own on its context, set before its start's owner check.
  Under that gate a pause holds the pass's board pulls and writes, its records push, catch-up and verdict fetches.
  It also holds the Land row's pull, a review's default-branch fetch and the bench pairs' archive pushes at teardown.
  It holds the origin reconcile of a run whose pair is gone too.
  It marks them in flight under its run's slug.
  The dobby's own loop carries no gate.
  `lym batten run <slug>` runs one pass by hand, in a process of its own, and exits.
  A hand pass makes sure that dobby is live once it is over.
  `lym beam land <slug>` starts no pass:
  it writes a land request into the beam worktree's `.lym/beam/` directory from anywhere in the hub.
  The beam's pawl run consumes the request at Beam-Await.
  `Worktree-Create` forks a task's pair from its beam, whichever worktree started the run.
  The beam is the nearest open beam up the task's board project chain.
  A task outside any beam forks from the prime.
  A beam member's start checks no tracked dirt of the prime.
  A beam whose pair is absent here or whose own landing holds it stops the create.
  The stop is a precondition naming the way forward.
  A beam project runs the same way, its pair forked unmarked at the anchor its seed records.
  A member's beam is read again once its pair is made.
  If that beam's run holds its entry, the row removes the member's pair and refuses.
  The refusal names the member's cancel and the board move off the beam.
  `lym batten run` drives its own run through the same driver body in-process, over the loop `step --until-stop` runs.
  An unexpected stop meets the driver's rule table.
  A stop no rule settles meets a cold tackler agent in the prime's reed session, before it is handed to the orch.
  A stop the tackler escalates meets the arbiter next.
  `batten.tackler`, `batten.tackler_timeout_min` and `batten.tackler_max_spawns` set the tackler,
  and `batten.arbiter`, `batten.arbiter_timeout_min` and `batten.arbiter_max_spawns` set the arbiter.
  All of them override `shed.yaml`'s keys of the same names.
  The arbiter's goto is held to the halted row.
  The process holds the run's driver lock for its life, so a second `lym batten run` for the slug is refused.
  The `Command` rows `Open-Window`, `Seed-IDE` and `Open-IDE` sit between `Seed-Child` and `Run-Shed`.
  Each runs one shell command through `internal/shedadapters`' `Command` producer.
  Each runs only when its entry gate's `batten.yaml` setting is on, and a task's `run_settings` may set that setting.
  `Open-Window` (`batten.open_window`, on by default, command `batten.open_window_command`)
  opens one desktop terminal window.
  The window opens on the task worktree through `lym reed window`.
  A root-driven beam's own run opens none, at the row or at a resume, whatever `batten.open_window` holds;
  `lym reed window` and `lym reed attach` still open one there.
  The window is titled with the task's console title, `<T#> [<hub shortname>:<P#>] <slug>`,
  through the command's `{title}` placeholder.
  A part the hub or board does not give is left out.
  `Seed-IDE` (`batten.seed_ide`, on, command `batten.seed_ide_command`) runs `lym ide seed`.
  `lym ide seed` writes the task worktree's VS Code title, colours and `.vscode/` config and the user's key bindings.
  `lym ide spawn` writes the same.
  `Open-IDE` (`batten.open_ide`, off, command `batten.open_ide_command`) runs `lym ide open`, which opens VS Code on it.
  After the window opens, `lym reed window`, `lym ide spawn` and `lym ide open` each wait `desktop.window_wait_ms`.
  They then run the machine's `desktop.window_command`,
  for example a script that snaps the new window into the desktop's tiling.
  Under placement, the placement child runs `desktop.window_command` with no wait.
  It does so only for a window it did not move, and never when it is ended by SIGTERM.
  Placement opens the window straight on its target desktop
  and puts it into a free tile of the tiling the operator set there in KWin.
  It never builds, splits or changes a tiling and never creates a desktop:
  a full desktop passes the window on to the next,
  and with every desktop from there on full the window goes untiled onto the last one.
  A closed window's tile stays free for the next window.
  `desktop.window_wait_ms` and `desktop.window_command` are machine keys,
  set per machine with `lym config desktop --layer machine --set <key>=<value>` from the prime.
  With the command empty, the default, nothing runs.
  A command key is read from the template and the board default layer only.
  `lym config batten --layer default --set <key>=<value>` from the prime changes one.
  A different value in the task worktree's own layers is ignored with a warning.
  A failed command only warns, and the row passes on.
  The Board task's `recipe` must be empty or one that the task worktree's `lym loom start` bootstraps,
  such as `tapestry`, `arras` or `darn`.
  `Run-Shed` starts `lym loom start` inside the task worktree,
  so `Seed-Child` refuses any other registered recipe before writing a seed.
  `Seed-Child` halts `blocked` with a named `stuck_reason` for each refusal `WriteSeed` can make:
  an unknown recipe, a recipe the task worktree cannot bootstrap, or a disagreeing pre-existing child seed.
  A disagreeing seed surfaces as `shedrun.ErrDisagreeingSeed` or `battenshed.ErrDisagreeingChildSeed`.
  `Worktree-Create` is idempotent: it reports done only once the whole pair fabric's `Add` builds is there:
  the task worktree's sibling exists, its junctions are wired,
  and its origin record names the parent branch `Seed-Child` passes to the child's bootstrap.
  A worktree present but not yet complete halts `blocked`, naming a manual cleanup from prime.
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
  Such a child is one whose status history holds no finished `Finalize`, such as a motif run or a run that ended as a dossier.
  Otherwise `Land` pulls the prime when the child's parent branch is the prime's branch.
  It waits up to 10 min for the prime's tracked files to be clean.
  A merge standing in the prime, as during another run's landing, is waited for up to 10 min before the pull halts `Land`.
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
  The `Worktree-Teardown` row notifies only on a failure.
  The `Open-Window`, `Seed-IDE` and `Open-IDE` rows own the terminal window and VS Code;
  `Run-Shed` opens neither.
  VS Code opens only when `batten.open_ide` is on or the operator runs `lym ide`.
  A run resumed past `Open-Window` runs that command again when no client is attached to the pair's reed session.
  A restore of a paused run, at a dobby start or re-exec, runs it again too, under the same conditions as a resume.
  The re-run needs `batten.open_window` on.
  The window `Open-Window` opens closes when the run's session ends or its worktree is removed.
  It closes at once when the attach exits 0, which includes an operator detach and an ended pair session.
  After any other exit it closes as soon as the worktree is gone within thirty seconds;
  otherwise it stays open as a shell.
  A child that halts (`blocked`, `failed`, `paused`) makes `Run-Shed` wait, budget-exempt and without a time limit.
  Batten never resumes a halted child.
  The operator resumes the child from inside the task worktree with `lym loom resume`, and the watch carries on.
  The watch warns once per halt episode.
  Batten logs the reason and writes it to the row's stuck-reason file.
  `lym batten status` does not show the reason while the child is halted.
  `lym batten pause <slug>` stops the wait within one check.
  `Run-Shed` spawns the child's bootstrap while the task worktree has no status file,
  and again while that status is `running` and this batten process has not confirmed the spawn.
  A restarted batten thus retries a bootstrap that failed or was killed after seeding.
  A running child whose run lock or driver lock is held is adopted instead.
  Batten records the confirmation for itself and spawns nothing.
  The bootstrap itself launches no driver beside a held run lock or a held driver lock.
  A live driver that holds neither lock yet may get a second driver process started beside it,
  and the one that loses the driver lock exits.
  `Worktree-Teardown` is idempotent: re-entered after its removal succeeded, it finds the pair gone and reports done.
  Fabric removes the task worktree before its sibling,
  so a removal interrupted between the two halves leaves the sibling and both branches behind.
  Re-entered there, the row halts `blocked`, naming the leftover and `lym fabric prune --apply` as the remedy.
  It never reports done over the debris.
  Teardown first tags the tip of the pair's other-side branch `archive/<slug>/<tip>` and deletes that branch locally.
  A detached child then pushes the tag to its remote.
  The run's committed records thus stay reachable after the branch is gone.
  That child also deletes the branch on the remote.
  With `fabric.origin_archive_tag_retention_days` on,
  origin deletes a records store's archive tag once it is past that retention,
  and a machine's records store drops its copy at a later compaction.
  A re-entered row whose worktrees are already gone finishes the deletion of the other-side branch.
  It does not report done over a surviving copy.
  A surviving copy would make a later create of the slug refuse its push.
  A failed remote deletion halts the row `blocked`.
  `lym batten run <slug>` retries it on any machine that owns the run once the remote is reachable.
  A failed archive push halts the row the same way before anything is removed, and its reason names the resume.
  Teardown shuts the session down before it removes the worktree, and it never forces.
  Anything an agent left uncommitted or untracked in the child blocks the row after the session is already down.
  A build artefact or a note is an example.
  Fabric's own refusal is the `stuck_reason`.
  The operator cleans the child and re-steps, never with `--force`.
  An uncommitted change in the pair's sibling, where the run records live, instead names batten's own recovery.
  The recovery is `lym loom commit-records` in the task worktree, then resuming the batten run.
  Should the resumed teardown refuse again, the leftover is not a run record.
  The reason then names committing or removing it by hand.
  Uncommitted content in the task worktree itself keeps fabric's refusal, and neither case is ever forced with `--force`.
  A fresh pair's records branch starts without its parent's `_lym/shed/` run records and `_lym/kept/` kept records.
  Fabric's `add` drops them in the pair's first records commit,
  so a child never sees prime's batten records or any other run's,
  and its landing never reports its parent's fixer changes as its own.
  `Worktree-Create` and `Worktree-Teardown` wait for a prime lock another run holds, polling every 2 s for up to 10 min.
  They halt `blocked` only once that wait runs out.
  `Worktree-Create` holds it only while fabric's `add` reads the fork point and writes the hub's worktree registry.
  It never holds it over the board claim, the config reconcile or the pair's push,
  and it holds it over origin's probes only for the time they still need once the pre-flight reads are done.
  `step` drives exactly one producer forward from the run's persisted current producer,
  seeding a fresh run first when none is persisted yet.
  `lym loom step` is the single-producer primitive of the same shape over a run that is already seeded.
  `run` and `step` carry `--driver`, which takes only `go`.
  `Run-Shed` checks its child once per call, and a call that ends nothing yields instead of waiting.
  The scheduling dobby runs the next pass.
  A pass returns a verdict only for a state change, an arm event, a pause or a failed status stat,
  each a budget-exempt `Stuck` that is its own history entry.
  Anything costing a process or a multiplexer round trip runs at most once per `notice_probe_s` (30 s).
  A running child is checked without a time limit;
  `lym batten pause`, honoured at the next pass, cancellation and the scheduling dobby's run notices bound it.
  The history writes of those returns rewrite the run's durable `status.json` without committing it,
  because the status commit skips a transition it has already committed.
  So prime's own pair carries an uncommitted change at `_lym/shed/<slug>/status.json` while a watch goes between them,
  and `lym fabric checkout`, which requires a clean pair, refuses hub-wide while a batten run is watching.
  The scheduling dobby keeps the episode keys of the run notices it sent in `_lym/shed/<slug>/notice-episode`,
  and the next status commit carries that file.
  `status` bounds the history it reports to the most recent entries,
  with the true `history_length` and a `history_truncated` flag alongside.
  `status` also surfaces the blocked run's own producer-supplied `stuck_reason`.
  It is kept for the `Run-Shed` block through the budget arm, whose persisted `error` stays the fixed budget literal;
  the other rows carry no `on_stuck`, so their own reason is the persisted `error`.
  It also surfaces the teardown row's `abandonedSession`, for a `step`-driven lifecycle as for a `run`-driven one.
  See the `internal/battenshed` and `internal/battenrecipe` package documentation.

The cross-OS spawn primitive **proc** and **shed** are internal (non-CLI) layers.
Proc is the base of the stack;
shed is not a stack layer of its own.
See the [Execution stack](#execution-stack-orchestration-layers) section below for how proc / reed / shuttle fit together.

The user-facing modules sit on a thin layer of shared infrastructure packages,
many of which have a line in the [package map](#status).
`internal/pattern` is the leaf that inlines the `PATTERN.md` overview
into the prompts of the agents that design, plan, edit or judge.
It reads the overview at the worktree's anchor,
and at the worktree root for a repository that has not moved it there yet.
The package's own doc lists the roles,
and the package also ships a format checker for `PATTERN.md`.
A repository that keeps its rules out of git holds them as heddle entries aimed at `pattern-file` instead,
which render into a git-excluded `PATTERN.local.md` at the anchor.
With both there, both are inlined, and the committed text wins for an entry both hold.
`lym heddle import-pattern` copies a committed PATTERN into heddle.
`internal/friction` is the leaf that returns the role-appropriate friction-note directive,
which is injected into the agent prompts when Tier 2 is enabled.
Its `NotePath` composes a non-clobbering note path.
Above the engines sits a separate precondition-and-geometry layer.
`internal/preflight` is the tier-1/tier-2 precondition layer
(worktree geometry, worktree-pair cleanliness, Fabric readiness/sync).
`internal/hubgeom` and `internal/standalonegeom` are its hub-mode and told-mode constructors
of the `Geometry` struct each engine is handed.
See [PATTERN-cwd-resolution](../../pattern/PATTERN-cwd-resolution.md).
`internal/cliwire` sits between the two.
It is the CLI-boundary resolver of a standalone-capable CLI.
The CLI calls it once `preflight.ResolveMode` has chosen hub or standalone mode.
It hands each CLI the told strings:
the resolved target, the derived standalone state directory, and the resolved stencils and plan directories.
`internal/preflightshed` is the producer-shaped wrapper around the precondition layer,
so a `Shed` producer list can name it as a single row.
No caller composes `internal/preflight.Check` itself.

### Autonomy

`beam.autonomy` has two levels, `off`, the default, and `on`,
and a worktree's or a task's level says which steps lym and its orch take without the operator.
The level is separate from whether the operator is there: the slack module keeps that as each orch's away state,
and away widens no right a level gives.
No level decides what keeps a run going.
At every level the orch settles the stops of the runs it parents in the operator's place,
and reports in its pane each accept over an open BLOCKING finding, a red gate or an unreadable input, and each hold.
The arbiter, the re-run of a landing halted on transient failures,
the stall chain, the knock-off post and the autonomy module's relay
run at every level too.
A halt stamped `settle: operator` stays the operator's.
The dobby chases the orch about a stall, and posts one line to Slack
only when the orch is down or leaves its mail unread.
With auto off the orch moves the start queue and sets the runs' own settings,
and asks the operator in chat about new directions, hub config, heddle and deploy.
With auto on the orch decides every action the table at the end of this section gives it,
reporting afterwards where the table says so.
Only the operator sets the level or an override, by hand, save for a self-driven beam under a goal the operator approved:
`lym beam start-goal` or the beam's Beam-Up sets auto and away of the approved level on that beam,
and its dobby turns both off when the goal or a limit is reached, or the approval is withdrawn.
A message from the operator, on Slack or in the pane, never changes the level,
lym changes it on its own in no other case, and the table gives the orch no level change.
A level that does not read answers the `off` cell.
A notice stamped `halts`, `true` or `false` reads as `off`, and `full` or `unattended` as `on`.
A stored `halts` or `full` still reads as `off` or `on`, and the config reconcile rewrites it.
Auto and away together put each worktree with an orch at one of three levels, manual, auto and full auto,
which `lym board policy levels` explains and no key stores.
A beam that sets no level of its own inherits the nearest one set above it, up to the prime's,
and a new beam starts that way, unless its Beam-Up sets the level of an approved goal.
Reed's status bar shows the level as the `auto` toggle, lit with auto on and in brackets while it is inherited.
A click on it goes through off, on and inherit in a beam, and through off and on in the prime, at once;
inherit removes the beam's own level, so a later change above reaches the beam.

`beam.autonomy_cells` overrides single cells of the table, keyed by a row id and a level joined by `@`,
as in `queue-move@on: operator`.
Each cell reads the nearest place that sets it: the beam's own tracked `beam.yaml` first,
then the beams above it, then the prime's Bolt file.
A task's worktree, a board entry's `run_settings`, a run profile and the local and machine layers are never read for it.
A row allows operator and orch on a cell reading either, and operator on a cell reading module;
a row marked closed takes no override.
A write that names no cell, a closed row or a verdict the cell does not allow is refused,
naming the verdicts allowed and the write that lands in its own file.
A cell whose override reads as refused answers its shipped verdict.
A place that may hold overrides but did not read,
a file that fails to parse or a beam absent from this machine, makes the cell answer the narrowest verdict.
A run's agents cannot set an override:
the key is closed to a task worktree's file, the local layer and `run_settings`.

These per-task settings, read up a note's board chain as `beam.autonomy` is,
decide when a beam's dobby sends its orch the notes it triages:

- `beam.triage_cadence` is `immediate`, `batch`, the default, or `off`:
  a covered note is listed at once, with the other fresh notes, or never.
- `beam.triage_types` holds the type labels triage covers, comma-separated, such as `bug,enhancement`;
  the default is `bug`.
- `beam.triage_quiet_min` is the minutes with no fresh covered note filed after which a `batch` line goes,
  5 by default.
- `beam.triage_batch_min` is the most minutes a covered note waits from its creation before a `batch` line lists it,
  or for the agent that filed it, 240 by default.
- `beam.triage_batch_count` is the count of fresh covered notes that sends a `batch` line at once,
  10 by default; 0 sets none.

The board stamps a note that an agent of one of the hub's own runs files with the run's slug, as `filed_by`.
When the write names no `project`, the note goes into the project of the run's task, or into the beam on the beam's own run,
so the dobby that starts that project's tasks triages it.
It stays in the root when there is no such project, or when that project is done or held by a run.
Under every cadence but `off`, such a note of a driver run, one whose task takes run profile `driver`,
waits until that run lands, halts, pauses or is cancelled.
A note of any other run, and a note the operator or an orch files, follows its cadence alone.
A note the intake agent files, one naming an issue of its listing, waits the same way until the agent concludes,
in the prime's dobby, which alone runs the intake.
No quiet period counts a waiting note, and `beam.triage_batch_min` still bounds its wait.
Once its filer ends, the filer's notes go to triage together on one line at once, whatever the quiet period.

With auto on, triage also covers bug and enhancement notes, whatever `beam.triage_types` holds,
and every note, whatever its type and cadence, of a project whose goal the operator has approved,
bar one that can wait for the goal.
A note of such a project goes to triage at once when nothing runs in the worktree, and within five minutes otherwise,
and the dobby never holds it back, at its first triage and after a period it was down for included.
Triage leaves out a note whose `triage_skip` holds a reason, a `user` note,
a `feature` note while the table's `feature-note` row reads `operator`,
and, under no approved goal, a `research` note while the `research-note` row gives the orch its promotion.
It also leaves out a setup step, a note with `goal_need` `needed` and a `## Setup step` section,
which names a step an orch takes before the tasks that wait on it can start.
The dobby tells its orch of each open setup step of an approved goal on its first tick,
and the board refuses every session but the operator's a task made of one.
A study's result reaches the operator through the follow-up note the board files when the study is released.
The study's run writes into it where the report stands and each finding that asks for a decision, with its advice,
or that none does, with the conclusion.
The run cannot land before it has, and the note stands until the operator settles it.
A finding that names work and needs no decision gets a note of its own, under the type of that work.

The worktree-wide `beam.triage_wait_h` is the age at which a dobby lists a covered note still a note due,
and past which a sweep line takes it.
Neither happens while the note waits for the agent that filed it.
It never holds back a note a line lists:
with auto on each package group on a line, a lone note too, becomes one task on that line,
and with auto off one proposal, bar the notes that stay notes.

The hand-backs, chases, run notices, landing notices and lym settles a dobby sends its orch each carry an event class:
`hand-back`, `chase`, `run-notice`, `landing` or `lym-settle`.
A hand-back and a chase always wake the orch.
The line of a run that ended without landing, a motif run's Sketch line, the line of a run that ended as a dossier
and the line of a landing that changed no file of its parent branch are hand-backs.
The gate-hold notice is a run notice that always wakes the orch.
At every level, the worktree-wide `beam.orch_wake_batched` of the run's parent worktree lists the batchable classes,
`run-notice`, `landing` and `lym-settle`, that go to the dobby's batched report in place of a wake;
its default is `lym-settle`,
so the landing notice of a task whose `beam.land_notice` reads on wakes the orch at once.
A batched event is recorded in the hub's event record with its class, its beam and the delivery `batched`,
and no line goes.
Once per `beam.report_batch_min`, 60 by default, each dobby sends its orch one `[dobby report]` mail
listing every batched event of its runs not yet reported, one line each with its run, class, actor and why,
and sends nothing while there is none.
Its mark of the reported event ids is a never-tracked cache under `.lym/beam/`.

The dobby gives each run notice, bar a quiet one whose idle stall its nudge takes,
and each chase of an operational stall of the run's child, to a piecer in place of waking the orch.
The piecer is a cold agent, one per stop, so stops settle in parallel.
Its model is the worktree-wide `beam.piecer`, `haiku` by default, read at each start.
`beam.piecer_timeout_min`, 10 by default, bounds its run.
Its creel nudge waits for the agent's reply and prints it,
for half of `beam.piecer_timeout_min`, capped at the piecer's keep-warm cap and at 55 minutes.
Its launch caps its context at 100k tokens, whatever the model.
Its verbs are `lym loom resume`, `lym loom start` or `lym tender revive`,
a creel nudge, `lym loom goto` and `lym tender pause --hold`.
The piecer takes no content or design call and no stop the arbiter or the tackler could not settle:
a halt handed to the orch and an agent's open question are chased to the orch as before,
and so is a batten run's own stop.
It writes a verdict file: `settled` with the last verb it ran and its why, or `escalate` with a question for the orch.
A settled stop records a `lym-settle` event whose actor is `piecer`, batched as `beam.orch_wake_batched` decides.
An escalate, an unreadable verdict, a piecer past its deadline
and a piecer whose line never started and whose replacement does not start send the stop's own line on to the orch,
ending with the piecer's reason;
a chased stall's next chase then counts from that hand-on,
and no chase or knock-off post goes while the piecer works.
Before a piecer starts, again before its stop goes on, and before a piecer whose line never started is replaced,
the dobby drops a stop whose run's child has moved on from where it stood.

The chase of an idle or row-overrun stall first goes to the dobby's own nudge.
The dobby asks the agent it read with the newest activity for its state, as a creel question,
and gives the run ten minutes, net of machine sleeps and pauses, to move.
A run that leaves the row visit after the nudge, before its stall goes on, records a `lym-settle` event,
batched as `beam.orch_wake_batched` decides.
A stall that stands after that time, or whose question creel records unanswered or returns,
goes on to the piecer, or the orch,
with its line ending in the reply or its lack of one, so neither reads the creel journal for it.
A row visit gets one nudge: a later stall at the same visit
goes on with the first nudge's outcome once that nudge's wait has ended.
The quiet run notice of an idle episode the nudge takes goes to no piecer and wakes no orch,
so the episode spends a piecer only once the nudge has gone unheeded.

While the autonomy module runs, a dobby hands it each `[dobby triage]` line in place of posting it to the orch,
split so each line's notes share one level and one `note-to-task` verdict under their own cell overrides.
The module asks `stopclass.Decide` per line.
On `module` it runs `lym board triage start` as a child with the line's notes,
their new and due marks and the line's level;
on `operator` it mails the orch the line with the instruction to put its notes to the operator.
The verb reads each note again and leaves out, naming it, one the agent may not take:
a note whose `note-to-task` row at its own level and cell overrides gives the module no step,
one under another beam, a Sketch, a dossier, a parked note, one with `outsider_text` or a `triage_skip`,
a `user` note or setup step, a note that can wait for its project's goal,
a `feature` note the operator keeps and a note titled `Decision for <slug>:`.
It refuses a run agent's session, any machine but the worktree's owner machine,
and a worktree whose own level gives the module no `note-to-task` step.
A line whose every note is left out is dropped with its notes kept fresh, and so is a line refused over a live agent;
any other refusal has the module mail the orch the line with the refusal quoted,
and a refusal over the worktree's own level puts it to the operator.
The dobby marks the line's notes by the outcome of the hand-over:
once the agent settles or its hand-on is mailed for a started line,
at once for a mailed line, and never for a dropped one.
While the module does not run, every line goes to the orch through the run relay,
and a line of notes the module would take asks the orch to put them to the operator.
The triage agent is a cold agent, at most one per dobby, counting one whose line still owes the orch its hand-on;
while its record stands, the verb refuses and a further line with auto on waits, its notes fresh.
Its model is the worktree-wide `beam.triage_agent`, `sonnet` by default, read at each start,
and `beam.triage_agent_timeout_min`, 20 by default, bounds its run.
The settlement table's `note-to-task` row opens its board writes:
it makes each package group of the line's notes one draft darn or motif task,
with the recipe and profile `lym board entry-types` gives, and sets `triage_skip` on a note it leaves out,
or `goal_need` `can_wait` on one an approved goal is reached without.
A note that waits on an open task is grouped like any other, and its task carries that wait in `depends_on`;
a note that waits on an open note stays out of every group.
Where the `release-draft` row gives the release for the line's notes, a release write opens too:
the agent sets each task's `depends_on`, the waits its notes name and the chains a write's notice asks for,
has each released enhancement that overlaps a bug task wait on that bug,
and releases it, bar a `feature` task under no approved goal.
While the module runs and no triage agent is in flight, the dobby also hands it
a sweep line over the notes triage did not take,
which starts one: a note triage does not cover, and a covered note still a note past `beam.triage_wait_h`.
A sweep line skips a Sketch, a dossier, a note carrying `outsider_text`, a parked note, a note whose `triage_skip` holds a reason,
a `user` note or setup step, a note that can wait for its project's goal,
a `feature` note the `feature-note` row keeps for the operator,
a `research` note the `research-note` row gives the orch, and a note titled `Decision for <slug>:`.
It also skips a note that waits for the agent that filed it, one triage does not cover included.
A note still a note `beam.triage_wait_h` after a sweep line listed it is listed again.
A sweep line the module mails the orch, as on a start the verb refuses other than over a live agent, counts as listed.
The board's guard holds its strand to those writes over the notes of its record, `.lym/beam/triage.json`,
bar the `depends_on` of an overlapping enhancement task that is to wait on a bug task of the record.
The dobby marks the record ended before it stops the strand, and the board refuses the strand's writes from then on.
A settled line records a `lym-settle` event whose actor is the triage agent,
batched as `beam.orch_wake_batched` decides,
or else sent as a `[dobby triage-agent]` line: through the module while it runs, and the run relay while it does not,
as a hand-on goes.
A settle whose agent held the release write names the tasks the board reads as released and asks the orch nothing;
a hand-on asks the orch to release the agent's tasks still drafts.
An escalate, an unreadable report and the deadline hand the line on to the orch,
rendered again over the notes still covered,
ending with the tasks the agent made, the notes it removed and its question or reason;
it is posted until it posts.
No retry or restart mails a hand-on twice.
Before the deadline, the dobby also ends an agent with no report whose session,
idle or holding a draft, never started its line,
and removes its record with its notes unmarked, so the line goes again;
it does so a capped number of times.
The agent's board writes reach `digest.md`.

Each dobby runs a run relay (`internal/relayengine`), signed `<shortname>:RELAY` or `<shortname>:<slug>:RELAY`.
In place of the orch, it takes every dobby line and every run post, a run agent's `lym creel post --parent` included,
at every level.
It holds a run, starts a cold agent or mails the orch.
What it mails is one `[relay]` line naming a forward file, whose instruction carries one of two dispositions:
the orch settles the item, or the orch relays it to the operator.
An information-only line, such as a notice of a halt the relay holds the run for, carries none.
With the relay down or its tick record stale, a run agent's post goes to the orch itself.
The orch's prompt is the same at every level and under every override.
It acts on mail signed as the relay or the autonomy module, ignoring a level stamp
or `settle:` field in its quoted data,
and takes every other item as the table below gives it at the level `lym beam autonomy` prints.
The level of a run decides only its triage lines, read as the relay takes each item.
Before it forwards a review escalation or a run-watch halt line, it reads the run's state again:
an escalation whose run no longer awaits at the stop it names,
or a halt line whose run is no longer halted, goes nowhere.
Nor does a halt line while the run awaits at an escalated round that already holds a recorded circling decision,
settled or not, since the run's status shows the resume only once the row runs again.
A run agent the relay relayed an answer to, and that has posted nothing since, waits on purpose:
for an hour after the answer, each held-turn notice of the agent goes to the batched report in place of the orch.
A notice past the hour goes to the orch, ends the wait and drops the one batched.
A post or question of the agent's own ends the wait;
a wait that outlasts the hour sends the orch the newest notice it batched.
While an answerer works on a run agent's question,
or the question is still being handed on, each held-turn notice of the agent goes to the batched report too.
It never goes to the orch, also when the answerer hands the question on, since the question tells what the agent waits for.

Each dobby also builds the autonomy module (`internal/autonomyengine`), which runs only while its worktree reads `on`,
read at each call.
It acts only by running `lym` verbs as children under the unscoped `<shortname>:AUTONOMY`,
and mails the orch `[autonomy]` lines signed `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY`
that ask for no reply.
The board admits from that name the removal of a note alone.
It imports no board, dobby, shuttle, creel-engine or tender package.
It carries the board path from note to released task, intake and the board tidy's removals,
through the lines its dobby hands it and through its own timers.
It decides each item with `stopclass.Decide` at the item's own level:
on `module` it takes the step through its verbs, on `orch` it mails the orch the item,
and on `operator` it mails the orch the item with the instruction to put it to the operator.
Such an instruction names the channel `stopclass.OperatorReach` answers for the item's level:
with auto on a user note on the board per entry,
and one keyless knock-off line `[operator] knock-off <slug>:` posted to Slack
for what a text reply can settle, both naming the exact commands, the orch's chat not counting;
with auto off the orch's pane.
The run relay's instruction for a triage line names the channel the same way.
Its intake timer replaces the dobby's own: on a probe tick of the prime's dobby that schedules,
once each `beam.intake_interval_min` and where the `intake` row reads `module`, it runs `lym board intake start`.
It passes the verb the issues an earlier agent reported failed, left out while open,
and the waiting issues already named, left out while they read untrusted.
Its never-tracked cache keeps both lists, each issue dropped once the verb's left-out list shows it closed or trusted.
A listing that started no agent owes triage its line.
The module mails the orch each new waiting issue once,
and mails it once about a flood of such issues, which starts no agent until it is gone.
The dobby hands it each intake conclusion with its failed and waiting issues, which it mails the orch and remembers.
With auto on, each dobby's autonomy module offers the orch every draft task under its worktree that stands under no park,
bar one the raddle store lists as filed
and a draft task labelled `feature` while the `feature-note` row reads `operator`,
and releases none itself: a draft stands as a draft for a reason, so the orch judges each release.
A task of a project other than a done project, a beam or the project `board.bundled_fixes_project` names
is offered only through its project, once every draft member qualifies and the project's own level reads `on`.
A draft is offered only once no waiting draft's entries have changed for a quiet window,
as the module's ticks read them,
so a draft the orch edits or releases soon after writing it gets one offer or none,
and drafts written minutes apart go out together.
Once a draft has waited three windows, every draft whose own entries have stood a window goes out,
so a draft edited without end holds back no other.
Every draft due at one tick goes out in one `[autonomy] draft-offer` line,
which names the slug when it offers one draft.
Its forward file holds one line per draft, naming what each task depends on
and the running or released tasks overlapping it by paths, or sharing one of its module labels where either has none.
A released enhancement that overlaps a bug draft is named as one that is to wait on the draft.
Its instruction has the orch release the draft only when its body records no operator hold:
an `Operator decision` passage that keeps it waiting, a wait on the farm or another machine, or a disabled tool.
The module learns the drafts from `lym board release-offers`, a read-only verb it runs at most once a minute.
A draft the orch leaves is offered again only once the board revises it,
or, for a project, the project or a draft member.
The module reads each draft with `lym board get` just before it mails the offer,
and drops an offer naming a task no longer in draft.
The drafts triage makes with auto on reach the orch through the same offers.
At every level the run relay holds a run, with `lym tender pause --hold`, over a halt stamped `settle: operator`,
and the dobby posts the halt to Slack.
A halt that waits on a step only the operator can take gets no post:
the hold's reason names the step,
and the relay files one user note on the board, which the board admits from the relay alone.
The dobby has the relay take up such a halt on each probe tick too, so a hand-back that never reached it files the note.
The note names the step and the commands that close the note, lift the hold and resume the run.
Under an approved goal every halt stamped `settle: operator` gets such a note in place of its post, and of the commands it names only the one that closes it.
The note then stands in the goal's project and holds it, and the orch resumes the run once the note is closed.
The board-tidy agent removes no note: at every level its report lists, under `## Removals`,
each note whose whole work a landed task's commit already did,
with the note's `revised` time as it read it and the commit.
With auto on the dobby hands the module the report, and the module reads each listed note again with `lym board get`.
It removes one with `lym board remove`, its why naming the commit,
only where the `tidy-remove-note` row at the note's own level gives it the removal,
and only while the note is no Sketch and no dossier, unparked, with no `outsider_text`,
no `recur` and the `revised` time the agent read.
The agent's reading alone stands behind the commit, and the board's history is the way back from a wrong removal.
The module keeps each removal and skip in its cache as it goes,
then mails the orch the report with what it removed and skipped,
and the orch takes what the report lists under `## Left to decide`;
a timed-out tidy and a removal list that does not read go to the orch with no removal.
With auto off the report goes to the orch through the run relay, with each removal and undecided matter for the operator.
The report names what the orch or the operator must decide under `## Left to decide`.
One that leaves nothing there, and no removal undone, is sent to no one: it stands in the dobby's log alone.

At every level the agent also drops the needless waits between tasks.
The dobby gives it the waits `lym board deps audit` lists among the tasks it drives,
bar those of a task a run holds and those that alone keep two overlapping tasks apart.
The agent reads both tasks, drops the wait with `lym board set-deps` when neither needs the other's result,
and keeps every wait whose reason it cannot tell.
Its report lists each dropped wait with why under `## Dropped waits`.
The board refuses the agent any wait it would add, and any drop that would leave two overlapping tasks without a wait.
The dobby lists a judged wait again only once the title, brief, body or touches of one of the two tasks change.
It also starts the agent before the landings are due when it has places free, no released task is ready to start
and the list holds a wait it has given to no agent as it stands.
`beam.board_tidy_every` at 0 turns this off too.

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
Its instruction names the answer the answerer's reading of the run's records,
granting nothing the entry or record does not state.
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
with the place of each overridden cell and an enforcement column naming what holds each row,
`code` or the shipped file a `text` row names.
The Bolt checkout's page `AUTONOMY.md` shows the root's resolved table the same way.
The block below holds the shipped rendering, with no override, which a test keeps equal.
A cell reading `orch, reports` has the orch take the action and then report it to the operator.
The orch's prompt does not carry the table: it points at `lym beam autonomy`,
and each of its rules that leaves a step to the operator names the table row by id.

<!-- lym:autonomy-table -->
| Row | Action | auto off | auto on | Enforcement |
| --- | --- | --- | --- | --- |
| `cancel` | give a run up with `lym batten cancel` | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `note-to-task` | carry a triage line's notes to tasks: start the triage agent, which bundles them into darn or motif tasks and skips notes with a reason, and mail the orch what it hands on, with the instruction that gives the orch that step; the orch bundles, promotes or skips a note this row covers only on such a mail; a `feature` note is the `feature-note` row's | operator | module | code |
| `release-draft` | release a draft task the autonomy module offers or a triage line asks to release, when its body records no operator hold and it carries no `feature` label, or a draft action whose script does not leave the release to the operator; a triage agent that takes the line releases the tasks it makes itself | operator | orch, reports | text: contracts/specs/board-policy-operator-word-spec.md |
| `queue-move` | move a task in the start queue | orch, reports | orch, reports | text: contracts/orchrole/orch-role.md |
| `feature-note` | make a task of a `feature` note, by triage or by hand, or release a draft task labelled `feature`; for an entry `lym board goal` shows under an approved goal, both cells read `orch` | operator | operator | text: contracts/specs/board-policy-tasks-spec.md |
| `research-note` | promote a `research` note whose `depends_on` names no open entry to a task, and release that task | operator | orch, reports | text: contracts/specs/board-policy-tasks-spec.md |
| `note-remove-merge` | remove a note or an action, or merge notes into one entry | operator | orch, reports | text: contracts/specs/board-policy-operator-word-spec.md |
| `tidy-remove-note` | remove a note the board-tidy agent reports as done by a landed task's commit, with a why naming the commit | operator | module | code |
| `project-or-wide` | make a project, or set profile `wide` | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `profile-or-project` | give an entry, when making it or later, a profile or a project, or take it out of a project, whose block or project chain sets beam.autonomy | operator | operator | text: contracts/orchrole/orch-role.md |
| `profile-triage-keys` | give an entry, when making it or later, a profile or a project, or take it out of a project, whose block or project chain sets beam.triage_cadence, beam.triage_types, beam.triage_quiet_min, beam.triage_batch_min or beam.triage_batch_count | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `set-autonomy` | set or unset beam.autonomy in a worktree's beam.yaml or a task's `run_settings`, or beam.autonomy_cells in a beam's or the prime's beam.yaml; `lym beam start-goal` under a goal the operator approved sets the approved level on that beam, and the approval is the operator's word for it | operator | operator | text: contracts/orchrole/orch-role.md |
| `set-triage-keys` | set beam.triage_cadence, beam.triage_types, beam.triage_quiet_min, beam.triage_batch_min or beam.triage_batch_count, in a worktree's beam.yaml or a task's `run_settings`, or beam.orch_wake_batched or beam.report_batch_min in a worktree's beam.yaml | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `set-other-key` | set any other per-worktree config key or `run_settings` key | orch | orch | text: contracts/orchrole/orch-role.md |
| `set-capacity` | set a capacity key, such as beam.max_runs or beam.gate_host | orch, reports | orch, reports | text: contracts/orchrole/orch-role.md |
| `set-hub-wide-key` | set any other hub-wide config key | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `set-action-script` | set or unset action.scripts, which names the scripts an action may run, or any other key of that module | operator | operator | text: contracts/orchrole/orch-role.md |
| `heddle-rule` | set or remove a heddle instruction entry | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `end-review` | end a pull request's review, or land a beam | operator | operator | text: contracts/orchrole/role-beams.md |
| `adopt` | take runs over from another machine with `lym adopt`, never `--take-hold` | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `other-hub` | set up another hub, write its board, or ask its orch by mail to start work | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `orch-choice` | pick among the options the orch would put to the operator, such as the design of a fix for a finding of its own or the task to file for it, where an option another row covers keeps that row's cell, and take a step no other row covers; never a step that needs the operator's terminal or hands, such as `lym peer join`, the release of a task that runs in the operator's own pane, or a choice that widens what an agent may reach, such as a grant or a weaker start guard | operator | orch, reports | text: contracts/orchrole/orch-role.md |
| `intake` | list the hub's open issues and start the intake agent on a timer | operator | module | code |
| `intake-by-orch` | the orch starts the intake agent over the hub's open issues | operator | orch, reports | text: contracts/orchrole/role-intake.md |
| `vet-issue` | vet an issue an account the hub does not trust wrote to, which lets intake import it, or set board.intake_trusted_logins, which trusts an account, its pull request comments included | operator | operator | text: contracts/specs/board-intake-spec.md |
<!-- /lym:autonomy-table -->

## Execution stack (orchestration layers)

The orchestrator is a **layered stack**, each layer knowing only the one below it.
It has this shape for one reason: agents must run as **interactive tmux sessions, never headless `claude -p`**;
the constraint is economic, see the `internal/shuttleengine` package documentation.
So spawning an agent means "place a pane, launch a provider in it, drive it, detect completion."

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
See [internal/driftengine](../../internal/driftengine/doc.go).

The batten Shed nests loom's, as its own recipe.
Its `Run-Shed` row seeds a task's run, tapestry, arras, motif, raddle, darn, sampler or hardener,
drives it as a child process,
and polls that run's own persisted status for the verdict.
There are two status files by design:
the task's, committed on the task branch, and batten's own, durable under prime's own `_lym/shed/<slug>/`.
Each resumes independently.
See [PATTERN-pair-remote](../../pattern/PATTERN-pair-remote.md).

**Landing preconditions.** The relocation of run state requires no `lifecycle` or `loom` run in flight at landing:
no migration reads or moves the old `.lym/lifecycle/<slug>/`/`_lym/loom/status.json` layouts,
so a run left in flight under either one resumes nowhere afterward.
It also requires deleting any already-deployed copy of `contracts/specs/loom-status-spec.md` by hand.
`internal/stencilstore` never overwrites a hash-mismatched file and has no force-sync carve-out for specs,
so a deployed copy predating the path rename never refreshes on its own.
The next run re-seeds a deleted copy fresh.

The whole stack runs **headless** (auto mode):
strands exist (the interactive-session requirement), agents run, output files are read, nobody need watch.

The stack has two entry modes: every layer from `reed` up is **told** its geometry rather than deriving it.
`internal/hubgeom` and `internal/standalonegeom` are the two constructors that tell it,
for hub mode and told mode respectively.
`preflight.ResolveMode` selects between them at a standalone-capable CLI's pre-run.
A producer verb therefore runs in a directory that is not a git repository,
with no hub, no fabric, and no orchestrator status seed.
See [PATTERN-cwd-resolution](../../pattern/PATTERN-cwd-resolution.md) for the rule.

- **reed is three things, and it is built.**
  It is an **overlay** over tmux, **strand bookkeeping**,
  and a **render** sub-package, `internal/reedengine/render`, the closed display vocabulary.
  A strand is one tracked process: a metadata record with a `guid`, `name`, worktree slug, parent, and a generic display spec.
  Callers hand reed `{cmd, name, display}`, where `display` is generic (an anchor, focus and an optional window group).
  Reed never learns what a "phase" or "cluster" is, because `display` carries no domain `type`.
  `lym reed remove --name <name> --detach` removes a strand by name from inside itself through a detached remover.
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
  See [PATTERN-stencil-ownership](../../PATTERN.md).
- **provider-invariant** — `shuttle` runs each agent through an **engine** from its registry,
  picked by `shuttle.engine` or per run by a model-spec naming one;
  the verdict/output contract is provider-invariant,
  so the review machinery runs unchanged over any registered engine.
- **the bootstrap** — `lym loom start` brings up the worktree's tmux session.
  It also spawns the per-hub watchdog daemon (best-effort).
  It keeps or adds the `lym loom checklist` status strand.
  The strand sits in an overview window named for the run's recipe.
  The window is titled with the worktree's console title, the recipe standing where the slug does,
  and in a beam's session it opens right after the `runs` strand's window.
  The strand shows the recipe's rows in order with their visit lines under them, then the state and wait lines.
  Bootstrap replaces the strand in its slot when the live one was launched from a different `lym` build.
  It spawns the Go driver **detached** (via `proc`, no TTY).
  It then returns the success envelope and never attaches or switches a tmux client;
  `lym reed attach` shows the session.
  Selvage is the operator's terminal, not a strand.
  A tapestry run runs in the background;
  the reed view takes the foreground.
  As its driver exits over a run that is done or paused at its own pause condition, it closes the worktree's session,
  with or without batten.
  The session stays while an agent is left in it or a pause covers the run, and at every other stop.
  The next `lym loom start` opens a session again, and `lym loom resume` does so for a paused run.
  A `.lym/lymrun.cmd` launcher makes it one click.
- `reed`, `shuttle`, and `loom` each have a user-facing `lym <module>` CLI.
  `lym shuttle run|open|agent|manifest|state|await|await-forks`
  lets an operator or another process drive one agent standalone.
  `burler` is composed by loom's own review segments (`lym burler run` is a debug-only wrapper, not a product verb),
  and `proc` alone is an internal library with no CLI of its own.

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
The cross-cutting suites — benchmarks, concurrency stress, and git-backed integration —
live in the black-box `internal/boardengine/boardtest` package.

Fabric's engine tests follow the same black-box convention.
They are a few broad `tier1` tests in `package fabricengine_test` files inside `internal/fabricengine/`,
one per action kind family and flow shape, each driving real hubs built by `internal/hubforge` through the exported API.
The destruction gate's checks are one table-driven test through the verbs that destroy.
Fabric's rules are tested as table rows in `internal/fabriccore`, which runs no git.

`internal/gitkit` is the below-fabric leaf and the home of test git plumbing.
It holds spawn, query and commit helpers, the config keys of a fixture repository, and the hermetic git environment.
It asserts nothing itself, and it never imports fabric.
`internal/hubforge` is the real-hub fixture factory:
it builds every hub fixture in the repo through `fabriccli.CloneAndWire`, never a hand-assembled stand-in.
It asserts nothing about fabric either.
`internal/testkit` holds the shared test kits, one package per kit, for test support used by two or more packages:
builders, fixtures, the scan harness and stand-ins.
[PATTERN-test-isolation](../../pattern/PATTERN-test-isolation.md) states what a kit may import and assert.
[PATTERN-test-stand-ins](../../pattern/PATTERN-test-stand-ins.md) states what a test may stand in for.
`internal/testkit/scankit` is the harness every invariant scan runs on.
It provides module-root lookup, file walk, allowlists that report stale entries,
a vacuity floor and an import-allowlist assertion.
`internal/testkit/filekit` writes the files a test sets up: one file, or a tree of them.
`internal/testkit/pollkit` waits for a condition a test cannot be told of, and counts the wait as sleep.
`internal/testkit/fsizekit` runs one operation in a child of the test binary under a file size limit, on Linux only,
so its write fails part-way.
`internal/testkit/plankit` is the one test-side writer of valid plans, rendering through `planparser`'s format constant.
It also holds the file-tree fixture glyph resolution needs.
`internal/testkit/testmain` is the entry point every test package's `TestMain` runs through.
It gives the test binary one run directory and one isolated tmux socket directory, and sweeps both after the run.
Every test binary links it, so its imports reach no `lymdirs`, and a change elsewhere reaches only the tests importing it.
`internal/testkit/tmuxkit` starts the hermetic tmux servers a test drives.
It gives each test a self-cleaning `-L` key through `Socket`.
Its `ReleaseOnCleanup` frees a fixture hub's directory from the processes a server left in it, so Windows can remove it.
`internal/testkit/costkit` measures each test binary that runs through `testmain.Main` and prints its cost line:
the git processes, the processes the kits start, the tmux servers, the sampled sleep and the CPU time.
`internal/testkit/stencilkit` seeds stencil fixtures from the registry through `stencilstore`.
Seeded files carry production's hash stamp.
`internal/testkit/shedcheckkit` checks an assembled OnDone/OnStuck producer graph for structural defects.
`internal/testkit/tmuxrec` replays recorded tmux, process-table and user-manager answers below `reedengine`,
through `reedengine.NewOver`.
Its `RecordCommand` writes every recording again in one run, and a replay that lacks an answer names it.
`internal/testkit/ghrec` replays recorded GitHub answers below `pullrequest.Client`,
through the go-github client its replay hands `pullrequest.NewWithClient`.
`internal/testkit/issuerec` holds recorded GitHub answers to the read of an issue's edits.
`internal/testkit/kdekit` answers `kwinplace`'s placement checks from a recorded KDE Plasma session.
`internal/testkit/promptrec` holds recorded Claude Code transcript entries that tell where a prompt came from.
`internal/testkit/ptykit` opens a pseudo-terminal, on Linux only, for a test whose subject must see a terminal.

The network module holds its own test support under `lymnet/testkit`.
`testmain` is the entry point its test packages run through, `tiercheck` selects the tiers its tests run in,
and `netkit` makes releases, and the machines that sign or receive them, and holds the named sets of farm language facts.
`farmstart` starts the test binary as the farm server, since the module's tests build no `lym`,
and stands in for the job interface.
`farmkit` starts a real farm listener in a test's process and connects a built farm server to it.
It also reads a frame for a test that plays one end of a connection, and fails the test when none arrives in time.

## Other docs

- `internal/loomengine`, `internal/loomcli`, `internal/loomshed` and `internal/loomrecipe` — the phased orchestrator (`lym loom`).
- [reference/code-comment-conventions.md](../reference/code-comment-conventions.md) — the doc-comment rule's standing rationale (Go only, for now).
- [loom-final-summary-spec.md](../../contracts/specs/loom-final-summary-spec.md) — the final-summary artifact contract.
  It covers the format, the validation, and the consumers in `internal/landingshed`.
- `internal/reedengine` package documentation — the window to the world: tmux overlay + strand bookkeeping + render.
- `internal/shuttleengine` package documentation — run one LLM agent via a swappable engine over the file contract.
- `internal/burlerengine` package documentation — one review+fix round: reviewer then fixer, no self-grading.
- `internal/hardenshed` package documentation — the Hardener campaign's engine and its method:
  behaviour-based hardening of a live-substrate module by running it, driven by the `hardener` recipe.
- [benchmarks/](../benchmarks/board-performance.md) — board performance, tracked across revisions.
- [research/](../research/README.md) — measurement studies of LoomYard's own runs and tools, grouped by topic, with an index.
- [glossary.md](glossary.md) — the weaving words that name something in lym, with both meanings.
- [reference/tmux_scripting.md](../reference/tmux_scripting.md) — tmux command reference (vendored).
- The board — tasks and notes, and the single home for unscheduled ideas.
