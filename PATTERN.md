# PATTERN

## Code

- `PATTERN-code-conventions` — Writing code: `doc.go` documents only its own package; a name or path that can go stale is one named constant; no hard-coded language, engine or code branch. — [background](pattern/PATTERN-code-conventions.md)
- `PATTERN-language-table` — Choosing behaviour by a hub's language: only `langtable`'s rows; code only behind a declared kind, one registry per concern covering every kind. (test) — [background](pattern/PATTERN-language-table.md)
- `PATTERN-file-length` — Production Go file under `internal/`, `cmd/` or `lymnet/`: at most 1000 lines; a file the ratchet lists may only shrink. (test) — [background](pattern/PATTERN-file-length.md)
- `PATTERN-network-module` — Network or farm code: in `lymnet`, importing no lym package, network layer never farm layer; lym reaches it only via its API and its interfaces; what it defends against: [threat model](docs/security.md). (test) — [background](pattern/PATTERN-network-module.md)

## Docs

- `PATTERN-research-preamble` — A study under `docs/research/`: each listed report opens with the index's yaml preamble; a change that acts on, declines or replaces one updates its preamble and index entry. (test) — [background](pattern/PATTERN-research-preamble.md)

## Paths and geometry

- `PATTERN-cwd-resolution` — Resolving a cwd, worktree root or anchor: only `lymcwd`; only `fabricengine` writes or git-reads the weft-root `.lym-anchor` it resolves from; engines take absolute paths, bar the three the background names; hub containers and workspace files are hub-reachable only. (test) — [background](pattern/PATTERN-cwd-resolution.md)
- `PATTERN-lym-files` — Placing a file, temp dir, lock or link: tracked in `_lym`, cache in `.lym`, machine-wide or session-unreachable state in the user state dir; names only in `lymdirs`; temp, locks, links via `lymtemp`, `lock`, `fslink`. (test) — [background](pattern/PATTERN-lym-files.md)
- `PATTERN-leaf-packages` — Importing into a leaf package: only its closed import set; `fabriccore` and `fabriclayout` run no git and do no I/O. (test) — [background](pattern/PATTERN-leaf-packages.md)

## CLI and config

- `PATTERN-cli-cobra` — A CLI module: a cobra subtree under the one root in `cmd/lym/main.go`; standalone wiring only via `internal/cliwire`; `lym farm`'s modes run ahead of that root. (test) — [background](pattern/PATTERN-cli-cobra.md)
- `PATTERN-hub-view` — Serving a browser page: only `lym view`'s machine-wide loopback server; its actions run its action table's lym verbs as children, board writes in process. (test) — [background](pattern/PATTERN-hub-view.md)
- `PATTERN-config-layers` — Changing config: layers only via `configengine`; a hub base file holds tuned units only; `hubreconcile` runs a meaning change's reinterpretation and a key move's table; a per-task beam setting is read only via `dobbyengine`'s lookup. (test) — [background](pattern/PATTERN-config-layers.md)
- `PATTERN-config-key-names` — Naming a config key in a message, comment, doc or stencil: in full, `<module>.<dotted path>`; Go renders it via `configengine`'s one key-name helper from named constants. (test)
- `PATTERN-refusal-way-forward` — A weaver, shed or loom refusal: names the way forward; no refusal, stencil or spec names a step agents' settings deny. (test) — [background](pattern/PATTERN-refusal-way-forward.md)

## Fabric and git

- `PATTERN-fabric-boundary` — Git on warp or weft: only `internal/fabricengine`, in-process; destroying, gc and expiry, and the board branch's rewrite each only in its one file; hub writes via a hub `os.Root`. (test) — [background](pattern/PATTERN-fabric-boundary.md)
- `PATTERN-bolt-squash` — Rewriting Bolt's board branch: only fabric's daily squash, root unowned and switch on, trees checked, a leased push; a Bolt realigns only onto a chain that holds its last-held tip's twin or, while still at that tip, has folded its day. (test) — [background](pattern/PATTERN-bolt-squash.md)
- `PATTERN-fabric-core` — Deciding a fabric verb: rules only in `fabriccore`, snapshot to action list, no git or I/O, tier0 tests; `fabricengine` runs the actions, one runner per kind, under the verb's locks. (test) — [background](pattern/PATTERN-fabric-core.md)
- `PATTERN-single-repo-hub` — A one-repository hub: code and records stores of one origin, records and board under its `refs/lym/`; only fabric reads the layout. (test) — [background](pattern/PATTERN-single-repo-hub.md)
- `PATTERN-gitrepo-client-boundary` — Running git or writing remote-tracking refs: via gitexec/gitrepo; lym hooks only; only gitrepo/dotgit parse git output; fetch/pull/push under the remote-refs lock; a git-dir write in process only where git writes the same bytes, a ref or config write under git's lock file. (test) — [background](pattern/PATTERN-gitrepo-client-boundary.md)
- `PATTERN-pair-remote` — Record pushes, pair teardown, tag deletion: one background pusher per target, records before code, records on a hub milestone or max age, in shared push rounds; teardown only by locked `pairteardown`; archive tags expire only in housekeeping. (test) — [background](pattern/PATTERN-pair-remote.md)
- `PATTERN-owner-machine` — Starting, resuming, pushing or landing a run, or picking a pair's parent: only on the entry's owner machine, read via hubgeom's `ParentOf`; after absence, a catch-up from origin first. (test) — [background](pattern/PATTERN-owner-machine.md)
- `PATTERN-landing` — Landing or deciding a pull request: only in Finalize under `internal/parentlock`'s lock, never a task an open action holds, only the parent and task commits its gate passed on, decided by landingshed's one resolver; a PR review ends only on the operator's word. — [background](pattern/PATTERN-landing.md)
- `PATTERN-github-auth` — Calling GitHub: auth and gh only via internal/githubclient; issues only via lym selfreport create, from an agent only as selfreport.agent_issues allows; pull requests only in the callers the background names; no beam verb merges. (test) — [background](pattern/PATTERN-github-auth.md)

## Shed and loom

- `PATTERN-shed-recipe-registry` — Adding a producer, recipe row, block gate or loom recipe: one `shedrecipe` map, row values by key; a loom recipe declares `contract: loom`. — [background](pattern/PATTERN-shed-recipe-registry.md)
- `PATTERN-shed-driver` — Driving or stopping a shed run: verbs in `shedverbs`, the loop in `sheddriver`, paths in `shedrun`; one stop chain; transient marks only via `shedengine`. (test) — [background](pattern/PATTERN-shed-driver.md)
- `PATTERN-loom-core` — Deciding a loom verb: rules in `loomcore` over read facts, as tier0 rows; `loomcli` keeps reads and effects, tested by broad flows, never per core rule. (test) — [background](pattern/PATTERN-loom-core.md)
- `PATTERN-run-fsm` — A run's lifecycle state: only `internal/runfsm`'s states and act rule; a transition commits and the run acts at once; a run another machine took over hands over, never replays. (test) — [background](pattern/PATTERN-run-fsm.md)
- `PATTERN-autonomy-table` — Who takes a step at an autonomy level: only `stopclass`'s settlement table and its allowed cell overrides; run machinery has no row. (test) — [background](pattern/PATTERN-autonomy-table.md)
- `PATTERN-autonomy-module` — Board work with auto on: only the autonomy module, run by the dobby via `lym` child verbs; run machinery and the run relay run at every level, outside it. (test) — [background](pattern/PATTERN-autonomy-module.md)
- `PATTERN-run-relay` — A run's post or dobby line the autonomy module leaves: to the orch only via the run relay, signed `RELAY`, with one orch prompt, at every level; with its tick record stale, straight to the orch. — [background](pattern/PATTERN-run-relay.md)
- `PATTERN-action-scripts` — Running or stopping an action script: only `internal/actionengine`'s detached runner runs it, under land, then parent lock, writing only its run record; only `lym action stop` ends it; the prime's dobby settles it, reporting each state once; only the operator writes the config. — [background](pattern/PATTERN-action-scripts.md)
- `PATTERN-dobby-runs` — Starting or holding a board task's run or an action: only its parent's dobby, started with its orch bar `lym adopt --no-orch`; front tasks only via `fronttask`; an adopt holds the hub until its check is green. — [background](pattern/PATTERN-dobby-runs.md)
- `PATTERN-run-records` — A run's friction note, usage or project record: only its one writer; findings, ask answers, fixer records and reports, landing record and index row are tracked. (test) — [background](pattern/PATTERN-run-records.md)
- `PATTERN-tolerant-records` — Go-written JSON records: never refuse an unknown key; rewrite via `internal/state`. (test) — [background](pattern/PATTERN-tolerant-records.md)
- `PATTERN-hub-events` — Recording a hub event or web lookup: only `internal/hubevents`, under the board's write lock; a failed write fails no verb. — [background](pattern/PATTERN-hub-events.md)
- `PATTERN-gate-slot` — Running or clearing a gate: in held `internal/gateslot` slots, verify via `verifytree.Verify`; a cold fixer only via `gatefixer`, judged by Go's re-run. (test) — [background](pattern/PATTERN-gate-slot.md)
- `PATTERN-gate-farm` — Peer tier runs: only `farmlisten` to `farmserve` over `farmwire`, carried by the two peer services inside Tailscale or SSH; each machine enforces its own role; only the run's inputs travel; a `ram` hub's files never on disk; loopback only, no `/run`, vsock or root. (test) — [background](pattern/PATTERN-gate-farm.md)
- `PATTERN-peer-join` — Joining a peer: only the operator's `lym peer join` at a terminal; keys only from their untagged tailnet nodes, SSH or a linked relay, proven on every connection; a LAN announcement links nothing; release key pinned only in a join; farm keys only via `AuthorizedKeysCommand`. (test) — [background](pattern/PATTERN-peer-join.md)
- `PATTERN-sole-parsers` — Parsing an on-disk format its background lists, or classifying a plan ref: only its sole parser. (test) — [background](pattern/PATTERN-sole-parsers.md)

## Agents and prompts

- `PATTERN-stencil-ownership` — Prompts, specs, stencils: read at call time via `stencilstore`; engine wording only in engine blocks; spawned roles render parent and edit directives. (test) — [background](pattern/PATTERN-stencil-ownership.md)
- `PATTERN-one-job-text` — Agent instructions: one shipped text per job's rules, a fragment or `specverb` spec, never a skill body. (test) — [background](pattern/PATTERN-one-job-text.md)
- `PATTERN-heddle-instructions` — Agent instructions: heddle entries only via `heddleengine`; each placed by heddle's placement rules. — [background](pattern/PATTERN-heddle-instructions.md)
- `PATTERN-reed-panes` — Spawning an agent or touching its pane: an interactive tmux session through reed, never headless; text typed only via guarded paths. (test) — [background](pattern/PATTERN-reed-panes.md)
- `PATTERN-agent-addressing` — Naming or messaging an agent: names via `internal/agentname`, messages only through creel; authority only for the orch of a trusted hub or of a machine the operator named as trusted, never by a peer link alone. (test) — [background](pattern/PATTERN-agent-addressing.md)
- `PATTERN-shuttle-provider-seam` — Touching a provider or shuttle run: specifics only under `internal/shuttleengine/<engine>`; model-specs, prompts, strand stops and negative finishes only through shuttle's seams. (test) — [background](pattern/PATTERN-shuttle-provider-seam.md)
- `PATTERN-engine-parity` — Launching a role on an engine: through that engine's own channel, the session gets all a session of the role gets on another; launch manifests compared by test. (test) — [background](pattern/PATTERN-engine-parity.md)
- `PATTERN-shell-guard-table` — Guarding a shell command or building a pane-shell string: only `internal/shellguard`'s table, every engine rendering every row, and `internal/shell`, importing only stdlib.

## Processes and waits

- `PATTERN-child-processes` — Starting or ending a process: logged via `internal/logger`; its starter waits on it, bar a double fork's middle; a run's processes register and end only via `internal/runproc`. (test) — [background](pattern/PATTERN-child-processes.md)
- `PATTERN-daemon-wakeups` — Waiting: an unbounded wait wakes at most once a second and backs off while idle; a wait an agent blocks on takes its cap from the keep-warm resolver. (test) — [background](pattern/PATTERN-daemon-wakeups.md)
- `PATTERN-lym-release` — Another machine's lym installs only as a verified, newer release, probed before it runs. (test) — [background](pattern/PATTERN-lym-release.md)

## Testing

- `PATTERN-test-speed` — Writing or running a test: via `lym gate test` by key; the lowest fitting `tiergate.Require` tier (`lymnet`: its tier check); a package within its time budget, cost baseline and merge base's test count; a new case a row, not a new test. (test) — [background](pattern/PATTERN-test-speed.md)
- `PATTERN-test-stand-ins` — A stand-in: none for a repository module's state, records, config or output, bar `lymnet`'s contract-tested ones; an outside one is a recording, one per boundary, held by a contract test. (test) — [background](pattern/PATTERN-test-stand-ins.md)
- `PATTERN-test-isolation` — Test packages: hermetic git and `testmain.Main`; tmux via `tmuxkit`; shared support in one `internal/testkit/<kit>/`; hub fixtures via `hubforge`; `lymnet` uses its counterparts. (test) — [background](pattern/PATTERN-test-isolation.md)
- `PATTERN-test-only-code` — A function only tests call lives in a `_test.go` file or test-support package; every other is reachable from a `main` package. (test) — [background](pattern/PATTERN-test-only-code.md)
