# PATTERN

## Code

- `PATTERN-code-conventions` — Writing code: a package's `doc.go` documents only that package; a name or path that can go stale is one named constant; no language, engine or code branch is hard-coded, and a branch lym owns in its records namespace is one named constant in fabric. — [background](pattern/PATTERN-code-conventions.md)
- `PATTERN-language-table` — Choosing behaviour by a hub's language: only `langtable`'s rows; code only behind a declared kind, in one registry per concern that covers every kind; no row's file-name literal or named glyph alphabet elsewhere. (test) — [background](pattern/PATTERN-language-table.md)
- `PATTERN-file-length` — Production Go file under `internal/`, `cmd/` or `lymnet/`: at most 1000 lines; a file the ratchet lists may only shrink. (test) — [background](pattern/PATTERN-file-length.md)
- `PATTERN-network-module` — Writing network or farm code: in the `lymnet` module, importing no lym package, its network layer never its farm layer; lym reaches it through its API and its two interfaces; each owner a lym rule names has one module counterpart; tests use the module's test main. (test) — [background](pattern/PATTERN-network-module.md)

## Docs

- `PATTERN-research-preamble` — Writing or acting on a study under `docs/research/`: each listed report opens with the index's yaml preamble; a change that acts on, declines or replaces a study updates its preamble and index entry with it. (test) — [background](pattern/PATTERN-research-preamble.md)

## Paths and geometry

- `PATTERN-cwd-resolution` — Resolving a cwd, worktree root or anchor: only `lymcwd`, from the worktree's weft-root `.lym-anchor`; only `fabricengine` writes or git-reads it; engines get absolute paths, never import lymcwd; hub containers and workspace files stay hub-reachable only. (test) — [background](pattern/PATTERN-cwd-resolution.md)
- `PATTERN-lym-files` — Placing a file, temp dir, lock or link: tracked under `_lym`; cache under `.lym`; machine-wide and session-unreachable state under the user state dir; names only in `lymdirs`; temp via `lymtemp`; locks via `lock`, links via `fslink`. (test) — [background](pattern/PATTERN-lym-files.md)
- `PATTERN-leaf-packages` — Importing into a leaf package: only closed import set; `fabriccore` and `fabriclayout` run no git and do no I/O. — [background](pattern/PATTERN-leaf-packages.md)

## CLI and config

- `PATTERN-cli-cobra` — Adding or wiring a CLI module: a cobra subtree under one root in `cmd/lym/main.go`; standalone wiring only through `internal/cliwire`; the gate farm server's modes, `lym farm` (new), run ahead of that root. (test) — [background](pattern/PATTERN-cli-cobra.md)
- `PATTERN-hub-view` — Serving a browser page: only `lym view`'s one machine-wide loopback server, cookie token, own-origin CSP; its actions run lym verbs as children from its action table, board writes in process. (test) — [background](pattern/PATTERN-hub-view.md)
- `PATTERN-config-layers` — Changing config: layers only via `configengine`; a hub base file holds only tuned units; a meaning change ships a reinterpretation, a key move a move table, run by `hubreconcile`; a per-task setting is read only via `dobbyengine`'s lookup. — [background](pattern/PATTERN-config-layers.md)
- `PATTERN-config-key-names` — Naming a config key in a message, comment, doc or stencil: in full, `<module>.<dotted path>`, rendered in Go by `configengine`'s one key-name helper from named constants. (test)
- `PATTERN-refusal-way-forward` — Adding webster, shed or loom refusal: message names the way forward; reaching tests as the shipped test-economy stencil rules; no refusal, stencil or spec names a step agents' settings deny. (test) — [background](pattern/PATTERN-refusal-way-forward.md)

## Fabric and git

- `PATTERN-fabric-boundary` — Running git on warp or weft: only `internal/fabricengine`, in-process; destroying only in `destroy.go`, gc and expiry only in `housekeeping.go`, the board branch's rewrite only in `boltsquash.go`; hub writes via a hub `os.Root`. (test) — [background](pattern/PATTERN-fabric-boundary.md)
- `PATTERN-bolt-squash` — Rewriting Bolt's board branch: only fabric's daily squash, where the root is not owned elsewhere and the squash switch is on; trees kept and checked, pushed leased on the tip it read; a Bolt realigns onto a rewrite only from its last-held tip's twin or a folded day. (test) — [background](pattern/PATTERN-bolt-squash.md)
- `PATTERN-fabric-core` — Deciding a fabric verb: rules only in `fabriccore`, snapshot to action list, no git or I/O, tested at tier0; `fabricengine` reads a field once a phase unless reread, one runner per action kind, under the verb's locks, broad flow tests only; seams speak fabric's vocabulary. — [background](pattern/PATTERN-fabric-core.md)
- `PATTERN-single-repo-hub` — Running a hub as one repository: a code store and a records store of one origin, records and the board under origin's `refs/lym/`, mapped by the records store's refspecs; only fabric reads the layout. — [background](pattern/PATTERN-single-repo-hub.md)
- `PATTERN-gitrepo-client-boundary` — Running git or writing remote-tracking refs: via gitexec/gitrepo, raw if pinned; lym hooks only, no repo programs (git shim: agent git and hooks), freeze while a `git_check` start runs; fabric parses no git output, gitrepo/dotgit do; fetch/pull/push under remote-refs lock. (test) — [background](pattern/PATTERN-gitrepo-client-boundary.md)
- `PATTERN-tent-git-writes` — Writing the code store's git from a tent: only a typed op from lym's git shim via the strand broker, run on the host in the caller's worktree on its own branch above its pushed tip, or a gated lym run; the tent holds no write grant on either store's objects, refs or logs. (test) — [background](pattern/PATTERN-tent-git-writes.md)
- `PATTERN-pair-remote` — Record pushes, pair teardown, tag deletion: hub-round background push per repo on milestone or max age, records then code, yielding only to Bolt holds; only locked `pairteardown` tears down; only housekeeping expires archive tags. (test) — [background](pattern/PATTERN-pair-remote.md)
- `PATTERN-owner-machine` — Starting, resuming, pushing or landing a run, a Finalize past its merge included, or picking a pair's parent: only on the entry's owner machine, read via hubgeom's `ParentOf` and Bolt's machine registry; a loom pusher reconciles first; after absence, a catch-up from origin first. — [background](pattern/PATTERN-owner-machine.md)
- `PATTERN-landing` — Landing on a local parent branch or deciding on a pull request: only in a run's Finalize under `internal/parentlock`'s lock, alone or in a queue batch; landingshed's one resolver decides it; a pull request's review ends only on the operator's word, whatever the run's autonomy. — [background](pattern/PATTERN-landing.md)
- `PATTERN-github-auth` — Calling GitHub: auth and gh only via internal/githubclient; issues only via lym selfreport create; pull requests and `internal/pullrequest` only in PR-Review, Finalize, `lym beam pr`, `lym beam ready` and pair teardown; no beam verb merges. (test) — [background](pattern/PATTERN-github-auth.md)

## Shed and loom

- `PATTERN-shed-recipe-registry` — Adding a producer, recipe row, block gate or loom recipe: one `shedrecipe` map, row values by key; a loom recipe declares `contract: loom`. — [background](pattern/PATTERN-shed-recipe-registry.md)
- `PATTERN-shed-driver` — Driving or stopping a shed run: verbs in `shedverbs`, the loop in `sheddriver`, paths in `shedrun`, shared machinery in shed; one stop chain; transient marks only via `shedengine`. (test) — [background](pattern/PATTERN-shed-driver.md)
- `PATTERN-run-fsm` — Reading or acting on a run's lifecycle state: only `internal/runfsm`'s states and act rule; a transition commits and the run acts at once, a background pusher bringing every commit to origin in order; a run whose record holds another machine's takeover hands over, never replays. — [background](pattern/PATTERN-run-fsm.md)
- `PATTERN-autonomy-table` — Deciding what an autonomy level lets lym or the orch do without the operator: only `stopclass`'s settlement table and the cell overrides it allows; Go asks the resolved cell, the overviews render it, the orch reads it through `lym beam autonomy`. (test) — [background](pattern/PATTERN-autonomy-table.md)
- `PATTERN-autonomy-module` — Bringing a run's item autonomy covers to the orch at a level other than off: only the autonomy module, by the table's verdict, mails it, and with the module down or stale the orch takes it as at off; the orch's prompt is the same at every level. — [background](pattern/PATTERN-autonomy-module.md)
- `PATTERN-dobby-runs` — Starting or holding a board task's run: only its parent's dobby, started with its orch bar `lym adopt --no-orch`; front tasks only via `fronttask`; an adopt holds the hub through Bolt's holds until an adopt's check is green. — [background](pattern/PATTERN-dobby-runs.md)
- `PATTERN-run-records` — Writing a run's friction note, usage or project record: only its one writer; findings, ask answers, fixer records and reports, landing record and index row are tracked. (test) — [background](pattern/PATTERN-run-records.md)
- `PATTERN-tolerant-records` — Go-written JSON records: never refuse an unknown key; rewrite via `internal/state`. (test) — [background](pattern/PATTERN-tolerant-records.md)
- `PATTERN-hub-events` — Recording a hub event or a web lookup: only via `internal/hubevents`, into its Bolt event record or web log under the board's write lock, from each verb's choke point and dobby; a failed write fails no verb; lines merge by id on replay and drop past `report.event_retention_days`. — [background](pattern/PATTERN-hub-events.md)
- `PATTERN-gate-slot` — Running or clearing a gate: in held `internal/gateslot` slots, verify via `verifytree.Verify`; a cold fixer only via `gatefixer`, judged by Go's re-run. (test) — [background](pattern/PATTERN-gate-slot.md)
- `PATTERN-gate-farm` — Peer tier runs: only `farmlisten` to `farmserve` over `farmwire`, both machines approving the hub; only the run's inputs travel; RAM and loopback only, no `/run`, vsock or root; forced-command logins; home masked; own-user: subuids. (test) — [background](pattern/PATTERN-gate-farm.md)
- `PATTERN-sole-parsers` — Parsing an on-disk format its background lists, or classifying a plan ref: only its sole parser. (test) — [background](pattern/PATTERN-sole-parsers.md)

## Agents and prompts

- `PATTERN-stencil-ownership` — Reading or writing a prompt, spec or stencil: read at call time via `stencilstore`; engine wording only in engine blocks; a spawned role's stencil renders the parent and edit directives; rules roles share are one `specverb`-printed spec. (test) — [background](pattern/PATTERN-stencil-ownership.md)
- `PATTERN-heddle-instructions` — Rendering or writing agent instructions: heddle entries only via `heddleengine`; lym's own instructions in its code, stencils, specs or heddle's shipped layer; each instruction placed by heddle's placement rules. — [background](pattern/PATTERN-heddle-instructions.md)
- `PATTERN-reed-panes` — Spawning an agent or touching its pane: an interactive tmux session through reed, never headless; text typed only via guarded paths; the wait mark is display only. (test) — [background](pattern/PATTERN-reed-panes.md)
- `PATTERN-agent-addressing` — Naming or messaging an agent: names only via `internal/agentname`; only through creel; across hubs sender-confirmed, across machines orch to orch via Slack relay; authority only for a trusted hub's or approved machine's orch; never tented to untented but mail to own hub's orch. (test) — [background](pattern/PATTERN-agent-addressing.md)
- `PATTERN-shuttle-provider-seam` — Touching a provider or shuttle run: specifics only under `internal/shuttleengine/<engine>`, model-specs via `NewModelChoice`, a spec's prompt rendered for its launch's engine, a strand stopped via the stop verb, a negative finish after `allOutputFilesExist`. (test) — [background](pattern/PATTERN-shuttle-provider-seam.md)
- `PATTERN-engine-parity` — Launching a role on an engine: the session gets every skill, standing passage, instruction file, guard, hook and directive a session of that role gets on another engine, through its own channel; each engine's launch manifest is compared by test. (test) — [background](pattern/PATTERN-engine-parity.md)
- `PATTERN-shell-guard-table` — Guarding a shell command or building a pane-shell string: only `internal/shellguard`'s table, every engine rendering every row, and `internal/shell`, importing only stdlib.

## Processes and waits

- `PATTERN-child-processes` — Starting or ending a process: logged via `internal/logger`; its starter waits on it, bar a double fork's middle; a run's processes register in and end only via `internal/runproc`, orphans via `EndProcess`; lym named via `selfexec.LymBinary`. — [background](pattern/PATTERN-child-processes.md)
- `PATTERN-tent-exits` — Reaching out of a tent: network only via tenter's proxy, routes holding tokens; no lym credential readable bar an older lym's mid-session write; Slack within creel's daily budget, no mail to untented strands but own hub's orch; no GitHub write but the host's `webster-reset` push. (test) — [background](pattern/PATTERN-tent-exits.md)
- `PATTERN-strand-broker` — A tent reaching reed's tmux server, code-store or records-store git writes, or a sandbox hub: via creel's broker, for the caller its pane's identity record names; no keys or command line, caller text only in typed fields; a tent's tmux socket or guard-directory write is refused. (test) — [background](pattern/PATTERN-strand-broker.md)
- `PATTERN-daemon-wakeups` — Waiting: an unbounded wait wakes at most once a second and backs off while idle; a wait an agent blocks on takes its cap from the keep-warm resolver. (test) — [background](pattern/PATTERN-daemon-wakeups.md)
- `PATTERN-lym-release` — Another machine's lym installs only as a verified, newer release, probed before it runs. — [background](pattern/PATTERN-lym-release.md)

## Testing

- `PATTERN-test-speed` — Writing or running a test: via `lym gate test` by key; one `tiergate.Require` tier (`lymnet`: its tier check), lowest that fits; which tests to write as the shipped test-economy stencil rules; a package within the gate's time budget and its cost baseline. (test) — [background](pattern/PATTERN-test-speed.md)
- `PATTERN-test-stand-ins` — A stand-in: never for a repository module's state, records, config or output, save `lymnet`'s contract-tested stand-ins for lym; drive that module or move the test there. Outside: below the one module reaching it, one per boundary, only recordings, held by a contract test. — [background](pattern/PATTERN-test-stand-ins.md)
- `PATTERN-test-isolation` — Testing package: hermetic git and `testmain.Main`, whose imports reach no `lymdirs`; tmux servers via `tmuxkit`; shared support in one `internal/testkit/<kit>/`; a read-only or unreadable directory via `permkit.Chmod`; hub fixtures via `hubforge`; a farm server started only through `lymbin`; in `lymnet`, its counterparts. (test) — [background](pattern/PATTERN-test-isolation.md)
- `PATTERN-test-only-code` — Writing a function only tests call: it lives in a `_test.go` file or a test-support package, never a production file; every other function is reachable from a `main` package. (test) — [background](pattern/PATTERN-test-only-code.md)
