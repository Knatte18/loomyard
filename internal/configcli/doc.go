// Package configcli is the `lym config` command.
// It edits or sets a module's configuration under `_lym/config/` and syncs fabric on success.
//
// A hub-wide module (`configreg.Module.HubWide`) is edited at the Bolt checkout's `_lym/config/` instead.
// Its edit is committed in the Bolt checkout through `fabricengine.Bolt.CommitWritten`,
// and the board's background pusher is started to push it;
// a per-worktree module syncs fabric.
// A config write never pushes the Bolt checkout itself,
// so it never waits on a push that another pusher holds through a network failure.
// A write runs under the board write lock, except that an editor works on a staging copy so it never holds the lock.
// `--print` and `lym config menu` read a hub-wide module in the Bolt checkout too.
//
// # Layers
//
// A module's config resolves through these layers, lowest first:
//
//   - the embedded template;
//   - the repo default in the Bolt checkout;
//   - the worktree's own file;
//   - an untracked machine override under the Bolt checkout's `.lym`;
//   - an untracked local override under the worktree's `.lym`.
//
// `--layer default|worktree|machine|local` selects the file a verb addresses.
// With no flag, a verb addresses the module's own file:
// the worktree file of a per-worktree module and the hub file of a hub-wide one.
// The hub's prime has no worktree file, since its tracked config is the Bolt checkout's file.
// With no flag, a verb in the prime addresses that file for every module.
// `--layer default` writes the Bolt checkout's file of any module through the hub write path.
// `--layer worktree` writes the worktree file and syncs fabric.
// A hub-wide module has none, nor has the prime, and the refusal names the way forward.
// In a hub it refuses a key the worktree's tracked file closes (`configengine.ValidateWorktree`) and writes nothing.
// `--layer machine` and `--layer local` never commit and run no fabric sync.
// Each refuses a key its layer closes (`configengine.ValidateLocal`, `configengine.MachineKeys`) and writes nothing.
// `--layer machine` is refused on a module with no machine key.
// Under a board every file layer of a module that is not seed-only is sparse, so `--set` writes only the keys set.
// `--print --layer <name>` prints that layer's file verbatim.
// `lym config <module> --resolved` prints the merged result through `configengine.Provenance`.
// It is read-only and refused beside `--print`, `--set`, `--unset` or `--layer` and without a module.
//
// Every write path to the default or the machine layer is guarded.
// A write is refused from any worktree that is not the hub's prime.
// It is also refused from a session whose `LYM_STRAND_NAME` parses as a name carrying a slug.
// A session that runs in another hub listing the written hub in `creel.sandbox_hubs` passes, as `sandboxhub` decides.
// Such a session is still refused a write of the `creel` module, whose hub lists would let it reach its own hub.
// The refusal names the way forward, leaves the file unchanged and opens no editor.
// A print, a worktree write and a local write never consult the guard.
// The guard stops a mistaken write, not a determined agent.
//
// A worktree-layer `--set` or `--unset` of `beam.autonomy_cells` is refused from a task strand:
// a `LYM_STRAND_NAME` that carries a slug and is no orch strand.
// A beam's orch passes, and so does a session with no strand name.
// The refusal names the operator or the beam's orch writing it in the beam's worktree.
// A bare `lym config beam` editor save at that layer is unguarded, since it needs a terminal a run's agents do not hold.
//
// A `--set` or `--unset` of `board.intake_trusted_logins` is refused from every agent session, the hub orch's included:
// any `LYM_STRAND_NAME`.
// The list says whose GitHub issues reach the board with no vetting, so only the operator's own shell writes it.
// An editor save is unguarded here too, for the same reason.
//
// A write of the `action` module is refused from every agent session too, whatever its key and layer.
// That holds for `--set`, `--unset`, the editor and the menu alike.
// The module names the commands lym runs for an action on the board.
// `lym config reconcile` still fits its file to the template, since that sets no value of the caller's choosing.
//
// With a module name, `lym config <module>` opens the file in the editor through `configengine.Edit`.
// An empty or whitespace-only result aborts the edit and leaves the file unchanged.
// With no module and neither `--print` nor `--set`, it prints its help and resolves no cwd.
// `lym config menu` is the interactive module picker; it edits through the same path.
//
// Every editor path refuses and writes nothing when the command's input is not a terminal.
// It does so before layer dispatch, the guard, any scaffolding and the editor.
// The refusal names `--print` and `--set` as the way forward, which need no terminal.
//
// `--set key=value` (repeatable) writes values through `configengine.Set` with no editor and syncs once.
// A value of two double quotes or two single quotes is the empty string, the same as `key=`.
// Keys under a declared open map (`configreg.Module.OpenMaps`) add or rewrite one entry.
// Where the map has no shape, a value starting with `{` or `[` writes the entry as a YAML flow mapping or list.
// A map with a shape takes the form of each value from the shape.
// Any other key must exist in the template; pre-existing keys the template lacks are preserved and reported.
// A spec that sets `configengine.Spec.JSONEntries` takes a top-level name and a JSON object, or a dotted key below one.
// A dot in a key always separates levels.
// A hub worktree write that picks a template overlay layer the base does not pick is refused.
// The refusal names `--layer default` from the prime.
// A worktree or local `--set` of `beam.window_placement` is refused in the worktree of a task, note or plain project.
// Such a worktree's own files never decide the key.
// The refusal names the entry's `run_settings` and a set in the beam or prime above it.
// A local `--set`, `--unset` or editor save is refused in a task worktree whose run has not passed Seed-Child.
// The board entry's run status tells: a run standing at Worktree-Create or Seed-Child has not.
// Until Seed-Child is Done it may replace the local file of each module the task's run settings name, losing the write.
// The refusal names the row and says to retry once it is Done.
//
// `--unset key` (repeatable) removes a key, or one entry of a map, from the layer's file through `configengine.Unset`,
// so its value resolves from the layers below; a key the template lacks, a retired key included, is removed the same way.
// It takes the guard, the commit or sync and the load check `--set` takes, and is refused beside `--set` or `--print`.
//
// A `--set` or `--unset` write on any layer and a hub-wide editor save are then checked by the module's own loader.
// This is `configreg.Module.CheckLoad`, and the written file is put back when the load fails.
// A hub-wide write of a module that `hubgeom.HubConfigChecks` names also runs that check over the hub's places.
// One such check compares the account letter list with every letter a board entry or a beam.yaml names.
// A write is refused only when the load after it fails with a different error than the load before it.
// A module that sets `configreg.Module.CheckResult` has the stack a write leaves checked too,
// and the write is refused whenever that check errs, whatever the stack gave before it.
// The beam module's check refuses an override of `beam.autonomy_cells` outside what its row allows,
// so a `--set` or `--unset` over a file already holding one is refused until the entry is fixed or unset.
// An editor save, a hand edit and the machine layer's editor run no such check.
// A refused hub-wide editor save keeps the staging copy, and its refusal names the copy's path.
//
// A module name a registered module took over, such as `tapestry`, is refused (`configreg.CheckModuleName`).
// The refusal names the new module as its way forward.
// A write to the profiles module passes through its `configreg.Module.CheckWrite`.
// That check refuses an old cross-module name.
// An editor save at the worktree or default layer is refused if it holds a moved key.
// A moved key is one the module's `configengine.Spec.MovedAway` names.
// The refusal names the new full key; a worktree file is put back, and a default-layer save keeps its staging copy.
// A load keeps warning of such a key and never refuses it.
// `lym config reconcile --layer default --apply` also removes a retired module's hub file that holds no key.
//
// A write that succeeds through `--set`, `--unset`, the editor or `lym config menu`, on any layer, re-renders the board.
// It does so only when the write may change a value the board's settings show, as `hubgeom.BoardSettingKeys` names them.
// An editor save counts as a write of every key of its module.
// A failed render only warns: the config write stands, and the next board write shows the value.
// A successful `lym config reconcile` apply re-renders the board too, with or without `--layer default`.
// It renders once, and only when it rewrote a file of a module that holds such a setting.
// A hand edit of a config file, or one pulled from another machine, re-renders nothing.
//
// A `--set`, `--unset` or editor save that succeeds on any layer records one hub event per changed key.
// The events go through `boardengine.RecordEvents`.
// Each names the key, the layer and the session's actor,
// and an event of the default or worktree layer also its old and new value.
// An event of the machine or local layer carries no value.
// Those layers stay off git, and the event record is pushed.
// `--why` adds the reason to each event; a rolled-back or aborted write, and a worktree with no board, record none.
//
// `lym config reconcile` drops or fills keys across every module against its template.
// It is a dry run unless applied.
// A key the template lacks, a retired key included, is pruned only by this verb or removed by `--unset`.
// A key a module's move table names is the exception:
// every reconcile moves it to its new path, or drops it when it holds null or the new path is already set.
// With no `--layer` it reconciles the worktree's own and local files;
// `--layer default` reconciles every file under the Bolt checkout's `_lym/config/` instead.
// A seed-only file, such as `profiles`, is never pruned down to the template.
// `--apply` with `--layer default` passes the default-layer write guard and writes and commits under the lock.
// It then starts the board's background pusher.
// A write that fails part-way is undone, and one left uncommitted is reported as an error.
// A reconcile never reads or writes a machine file.
// Any other `--layer` value is refused, and so is a reconcile whose worktree is the Bolt checkout itself.
//
// # Presets
//
// `lym config preset <language>` writes the preset of the language table's row of that name into the hub's default layer.
// The preset is the hub config a new hub of the language starts from, such as the scoper, the shared build and a tier.
// Each module of the preset is one write to its hub file, in the preset's order.
// The write is checked by the module's loader and committed as a `--set` at that layer is.
// A key's value replaces the one the hub file held, and a module the preset does not name is left as it was.
// It takes the default-layer write guard, and a worktree of no hub is refused.
// A language whose row holds no preset is refused, naming the languages whose rows hold one.
// The verb stops at the first module whose write fails or stays uncommitted, naming the modules already written;
// running it again writes every key anew.
package configcli
