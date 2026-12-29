// Package hubreconcile reconciles a hub's config once after a binary change, under a hub lock.
// It commits everything it wrote.
// Call Ensure, or EnsureOrWarn, before loading a reconciled config.
//
// The package is told the hub's geometry and derives none (PATTERN-cwd-resolution).
//
// # Stamp and lock
//
// The build stamp, `.lym/config/build-stamp.json` in the Bolt checkout, holds a key for the running binary.
// A stamp naming the running key makes Ensure return without a lock or git;
// an absent or unreadable stamp counts as stale.
// So does a per-worktree module whose repo default is absent.
// A lock still held after Options' wait returns *LockTimeoutError and touches nothing.
// No remote call under the lock sleeps the machine's wait on origin's host.
// A board pull that wait refuses counts as a board that cannot be brought up to date.
//
// A dev build in a hub that is not its sandbox, as `internal/sandboxhub` decides, takes no lock and writes nothing:
// no config, marker, stamp or rendered page.
// Ensure then returns nil, and the caller goes on with the config as it stands.
//
// # The walk
//
// The walk pulls the board, reconciles and commits the board's config, then reconciles each code worktree the hub lists.
// It commits each worktree's applied files in that worktree.
// Ensure does not wait for the board's push.
// A failed render of heddle targets or of the overview is logged and never fails the walk.
//
// The walk removes no key the running binary's template lacks, so an older binary never strips a newer one's settings.
// The exception is a key a module's move table names: it is moved, or dropped when null or when its new path is set.
// The operator removes such a key with `lym config reconcile --apply` or `lym config <module> --unset <key>`;
// a local override file is pruned of every one.
// Every non-seed-only base file stays sparse over the template (PATTERN-config-layers).
// A seed-only file follows its template changes and keeps every value the operator set.
// An older binary than a seed-only board file's template base removes a key of that base still at the base's value,
// and the newer binary's next walk adds the key back.
//
// A failed step restores that step's config files to their prior bytes, so a retry rewrites them.
// A worktree's step that fails after its reconcile returned restores only the files its own walk wrote.
// It restores a file only while no one has written it since.
// A config file another process writes meanwhile, such as an operator's local override, keeps its bytes.
// Where that file is a worktree's beam.yaml, the marker of its autonomy cells' level names stays beside it.
// A failure inside the reconcile restores every config file of the step.
// Steps that already committed keep their commits.
//
// # Skips
//
// An incomplete pair, a worktree whose directory is gone and a mid-merge worktree are skipped.
// A mid-merge skip leaves the stamp absent, so the next Ensure retries.
// So do a skipped hub-wide write and a failed carry of the board entries' run_settings.
// The hub-wide write is skipped, leaving the stamp absent, when the board cannot be brought up to date.
// A board with no upstream is never skipped.
// A hub-wide commit that landed locally writes the stamp whether or not its push has landed.
//
// # Moved keys
//
// A reconcile moves the old keys of every config file it reconciles to the paths their module's move table names.
// The walk mails the hub's orch one line of what it moved, even when a later step failed;
// the pair call only logs its moves.
// After a committed hub-wide write, the walk moves the old keys of the board entries' run_settings.
// It renames a renamed beam.pull_request or beam.autonomy value there too, on every walk, since no layer admits one.
// A failed carry leaves board.json as it was and the stamp stale.
// Each walked worktree's own beam.yaml has such a value renamed too, on every walk, committed with its reconcile;
// the mail and the pair call treat those lines as moves.
//
// Keys that move between modules take the same path.
// Moving them can create, rewrite or remove a file of a module no longer registered.
// A failed step therefore restores two files of every module that a registered module's moves name.
// Those are the module's config file and its local override file.
// The restore puts back a file the move emptied and removes one it created.
//
// # Reinterpretations
//
// A binary that changes what a base-file value means registers a reinterpretation.
// The walk applies each once per hub, guarded by the board marker `_lym/config/reinterpreted-<id>`.
// One that also judges the board's entries flags them behind the same marker, and rewrites none.
// One that carries the board entries' run_settings runs that carry over every entry once.
// It runs in the run_settings carry that follows the walk that set its marker.
// A failed carry is not retried, since the marker is committed, and the log names the way forward.
// A new hub holds no earlier value whose meaning changed.
// Therefore call MarkReinterpretationsOnFirstWrite before a new hub's first config write:
// on a board that holds no module's config file it writes every marker, so no change is applied and nothing is mailed.
// The walk does the same for such a board.
// Once the commit landed, a `[reconcile notice]` line goes to the hub's orch through the InstallNotifier notifier.
// A reinterpretation rewrites no machine-local override file, since its marker is shared by every machine of the hub.
//
// A separate step renames beam.autonomy's halts, false and true to off and its full to on in local beam.yaml files.
// It runs on every walk that skipped nothing, with no marker,
// so a value an older build writes there later is carried too.
// It matches a YAML boolean as it matches text, and flags a file it cannot rewrite with the command that sets the level.
//
// A reinterpretation that also carries the local layers runs that carry once per machine.
// The untracked marker `.lym/config/carried-<id>` of its own ID, beside the build stamp, guards it,
// and a walk that skips leaves it for the next walk.
//
// A reinterpretation is removed once every hub holds its marker.
// One that carries the local layers also waits until every machine holds its `carried-<id>` marker.
// A hub that lacks one must run a build that still has the reinterpretation first.
// Its ID is never used again: the markers stay in the hubs, so a new change under that ID would never be applied.
//
// The change that renamed beam.autonomy's levels to off and on also marks each worktree but the prime.
// The marker has the name of the board's and stands beside the worktree's beam.yaml, tracked with it.
// It says that the file's beam.autonomy_cells entries use the current level names.
// A file without it may still hold a retired beam.autonomy value or an earlier level name.
// An entry at off in such a file is one of an earlier level off that is gone.
// The walk carries a worktree's entries and marks it in one commit, and only once the board is marked.
//
// # The prime's config
//
// The board's file of a module is the prime's tracked config, so the prime keeps no config file of its own.
// Such a file can come back, as when an older build's commit restores it, and the prime then reads nothing from it.
// The walk logs a warning that names each one and leaves moving the values worth keeping to the operator.
// It reconciles the file as it does any worktree's, so an old key or a renamed value in it is rewritten and committed.
// A default the board lacks is seeded from it.
//
// # Events
//
// Every config layer file the walk rewrites records one hub event per changed key.
// The actor is `hubreconcile` and the why is empty.
// The board's files are of the default layer.
// A worktree's files are of the worktree layer, and its local override files of the local layer.
// The events are recorded once the step's write has landed, and a step whose files were restored records none.
//
// # The pair call
//
// Options.Pair reconciles that one pair unconditionally.
// It uses the same lock and mid-merge refusal, reads and writes no stamp, and commits only that pair's files.
//
// # Errors
//
// *WorktreeError names the worktree, the file and the cause, and ends with the way forward.
// EnsureOrWarn logs one Warn for a failure and lets the caller go on with the config as it was.
package hubreconcile
