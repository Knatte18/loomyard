# PATTERN

## Code

- `PATTERN-code-conventions` — Writing code: a name or path that can go stale is one named constant; no hard-coded engine or code branch. — [background](pattern/PATTERN-code-conventions.md)
- `PATTERN-language-table` — Choosing behaviour by a hub's language: only `langtable`'s rows; code only behind a declared kind, one registry per concern covering every kind. (test) — [background](pattern/PATTERN-language-table.md)
- `PATTERN-file-length` — Production Go file under `internal/`, `cmd/` or `lymnet/`: at most 1000 lines; a file the ratchet lists may only shrink. (test) — [background](pattern/PATTERN-file-length.md)
- `PATTERN-network-module` — Network or farm code: in `lymnet`, importing no lym package, network layer never farm layer; lym reaches it only via its API and its interfaces; what it defends against: [threat model](docs/security.md). (test) — [background](pattern/PATTERN-network-module.md)

## Paths and geometry

- `PATTERN-cwd-resolution` — Resolving a cwd, worktree root or anchor: only `lymcwd`; engines are told absolute paths, bar the three the background names; hub containers and workspace files are hub-reachable only. (test) — [background](pattern/PATTERN-cwd-resolution.md)
- `PATTERN-lym-files` — Placing a file, temp dir, lock or link: tracked in `_lym`, cache in `.lym`, machine-wide or session-unreachable state in the user state dir; names only in `lymdirs`; temp, locks, links via `lymtemp`, `lock`, `fslink`. (test) — [background](pattern/PATTERN-lym-files.md)
- `PATTERN-leaf-packages` — Importing into a leaf package: only its closed import set; `fabriccore` and `fabriclayout` run no git and do no I/O. (test) — [background](pattern/PATTERN-leaf-packages.md)

## CLI and config

- `PATTERN-config-layers` — Changing config: layers only via `configengine`; a hub base file holds tuned units only; a changed meaning ships a reinterpretation, a moved key a move table; a per-task beam setting is read only via `dobbyengine`'s lookup. (test) — [background](pattern/PATTERN-config-layers.md)
- `PATTERN-config-key-names` — Naming a config key in a message, comment, doc or stencil: in full, `<module>.<dotted path>`; Go renders it via `configengine`'s one key-name helper from named constants. (test)
- `PATTERN-refusal-way-forward` — A weaver, shed or loom refusal: names the way forward; no refusal, stencil or spec names a step agents' settings deny. (test) — [background](pattern/PATTERN-refusal-way-forward.md)

## Fabric and git

- `PATTERN-fabric-boundary` — Git on warp or weft: only `internal/fabricengine`, in-process; sending a commit to origin, destroying, gc and expiry, and the board branch's rewrite each only in its one file; hub writes via a hub `os.Root`. (test) — [background](pattern/PATTERN-fabric-boundary.md)
- `PATTERN-decision-cores` — Deciding a fabric or loom verb: rules only in `fabriccore` or `loomcore`, over read facts, no git or I/O, as tier0 rows; `fabricengine` and `loomcli` keep reads, locks and effects, tested by broad flows. (test) — [background](pattern/PATTERN-decision-cores.md)
- `PATTERN-single-repo-hub` — A one-repository hub: code and records stores of one origin, records and board under its `refs/lym/`; only fabric reads the layout. (test) — [background](pattern/PATTERN-single-repo-hub.md)
- `PATTERN-gitrepo-client-boundary` — Running git or writing remote-tracking refs: only via gitexec/gitrepo, with lym's own hooks; only gitrepo/dotgit parse git output; fetch/pull/push under the remote-refs lock; an in-process git-dir write only as the background allows. (test) — [background](pattern/PATTERN-gitrepo-client-boundary.md)
- `PATTERN-pair-remote` — Record pushes, pair teardown, tag deletion: one background pusher per target, records before code; teardown only by locked `pairteardown`; archive tags expire only in housekeeping. (test) — [background](pattern/PATTERN-pair-remote.md)
- `PATTERN-owner-machine` — Starting, resuming, stepping with no driver, pushing or landing a run, or picking a pair's parent: only on the entry's owner machine, read via hubgeom's `ParentOf`; after absence, a catch-up from origin first. (test) — [background](pattern/PATTERN-owner-machine.md)
- `PATTERN-landing` — Landing or deciding a pull request: only in Finalize under `internal/parentlock`'s lock, only the commits its gate passed on, never a task an open action holds; a PR review ends only on the operator's word. — [background](pattern/PATTERN-landing.md)
- `PATTERN-github-auth` — Calling GitHub: auth and gh only via internal/githubclient; issues only via lym selfreport create; pull requests only in the callers the background names. (test) — [background](pattern/PATTERN-github-auth.md)

## Shed and loom

- `PATTERN-shed-driver` — Driving or stopping a shed run: verbs in `shedverbs`, the loop in `sheddriver`, paths in `shedrun`; one stop chain; transient marks only via `shedengine`. (test) — [background](pattern/PATTERN-shed-driver.md)
- `PATTERN-run-fsm` — A run's lifecycle state: only `internal/runfsm`'s states and act rule; a transition commits and the run acts at once; a run another machine took over hands over, never replays. (test) — [background](pattern/PATTERN-run-fsm.md)
- `PATTERN-autonomy` — Acting by autonomy level: only `stopclass`'s table decides; board work with auto on only in the autonomy module, via `lym` child verbs; run machinery asks no level; a run's post reaches the orch only via the run relay, or directly when that is stale. (test) — [background](pattern/PATTERN-autonomy.md)
- `PATTERN-dobby-runs` — Starting or holding a board task's run or an action: only its parent's dobby, started with its orch bar `lym adopt --no-orch`; an action script only via `actionengine`, its config the operator's; front tasks only via `fronttask`; an adopt holds the hub until its check is green. — [background](pattern/PATTERN-dobby-runs.md)
- `PATTERN-run-records` — A run's friction note, usage or project record: only its one writer; findings, ask answers, fixer records and reports, landing record and index row are tracked. (test) — [background](pattern/PATTERN-run-records.md)
- `PATTERN-tolerant-records` — Go-written JSON records: never refuse an unknown key; rewrite via `internal/state`. (test) — [background](pattern/PATTERN-tolerant-records.md)
- `PATTERN-gate-slot` — Running or clearing a gate: in held `internal/gateslot` slots, verify via `verifytree.Verify`; a cold fixer only via `gatefixer`, judged by Go's re-run. (test) — [background](pattern/PATTERN-gate-slot.md)
- `PATTERN-gate-farm` — Peer tier runs: only `farmlisten` to `farmserve` over `farmwire`, carried by the peer services; each machine enforces its own role; a run has loopback only and never root; a `ram` hub's files never on disk. (test) — [background](pattern/PATTERN-gate-farm.md)
- `PATTERN-peer-join` — Joining a peer: only the operator's `lym peer join` at a terminal; no announcement or exchange opts a machine in or pins a release key; every connection proves its keys. (test) — [background](pattern/PATTERN-peer-join.md)
- `PATTERN-sole-parsers` — Parsing an on-disk format its background lists, or classifying a plan ref: only its sole parser. (test) — [background](pattern/PATTERN-sole-parsers.md)

## Agents and prompts

- `PATTERN-stencil-ownership` — Prompts, specs, stencils: read at call time via `stencilstore`; engine wording only in engine blocks; spawned roles render parent and edit directives. (test) — [background](pattern/PATTERN-stencil-ownership.md)
- `PATTERN-agent-texts` — Agent instructions: one shipped text per job's rules, never a skill body; heddle entries only via `heddleengine`; each placed by heddle's placement rules. (test) — [background](pattern/PATTERN-agent-texts.md)
- `PATTERN-reed-panes` — Spawning an agent or touching its pane: an interactive tmux session through reed, never headless; text typed only via guarded paths. (test) — [background](pattern/PATTERN-reed-panes.md)
- `PATTERN-agent-addressing` — Naming or messaging an agent: names via `internal/agentname`, messages only through creel; authority only for the orch of a trusted hub or of a machine the operator named as trusted, never by a peer link alone. (test) — [background](pattern/PATTERN-agent-addressing.md)
- `PATTERN-shuttle-provider-seam` — Touching a provider or shuttle run: specifics only under `internal/shuttleengine/<engine>`; model-specs, prompts, strand stops and negative finishes only through shuttle's seams. (test) — [background](pattern/PATTERN-shuttle-provider-seam.md)
- `PATTERN-engine-parity` — Launching a role on an engine: through that engine's own channel, the session gets all a session of the role gets on another; launch manifests compared by test. (test) — [background](pattern/PATTERN-engine-parity.md)

## Processes and waits

- `PATTERN-child-processes` — Starting or ending a process: logged via `internal/logger`; its starter waits on it, bar a double fork's middle; a run's processes register and end only via `internal/runproc`. (test) — [background](pattern/PATTERN-child-processes.md)
- `PATTERN-daemon-wakeups` — Waiting: an unbounded wait wakes at most once a second and backs off while idle; a wait an agent blocks on takes its cap from the keep-warm resolver. (test) — [background](pattern/PATTERN-daemon-wakeups.md)
- `PATTERN-lym-release` — Another machine's lym installs only as a verified, newer release, probed before it runs. (test) — [background](pattern/PATTERN-lym-release.md)

## Testing

- `PATTERN-test-speed` — Writing or running a test: via `lym gate test` by key; the lowest fitting `tiergate.Require` tier; a package within its time budget, cost baseline and merge base's test count; a new case a row, not a new test. (test) — [background](pattern/PATTERN-test-speed.md)
- `PATTERN-test-stand-ins` — A stand-in: none for a repository module's state, records, config or output, bar `lymnet`'s contract-tested ones; an outside one is a recording, one per boundary, held by a contract test. (test) — [background](pattern/PATTERN-test-stand-ins.md)
- `PATTERN-test-isolation` — Test packages: hermetic git and `testmain.Main`; tmux via `tmuxkit`; shared support in one `internal/testkit/<kit>/`; hub fixtures via `hubforge`; `lymnet` uses its counterparts. (test) — [background](pattern/PATTERN-test-isolation.md)
- `PATTERN-test-only-code` — A function only tests call lives in a `_test.go` file or test-support package; every other is reachable from a `main` package. (test) — [background](pattern/PATTERN-test-only-code.md)
