// Package configcli is the `lym config` command.
// It edits or sets a module's configuration under `_lym/config/` and syncs fabric on success.
//
// A hub-wide module is edited at the Bolt checkout's `_lym/config/` instead.
// Its edit is committed in the Bolt checkout and pushed in the background;
// a per-worktree module syncs fabric.
// `--print` reads a hub-wide module in the Bolt checkout too.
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
// `--layer default` writes the Bolt checkout's file of any module as a hub-wide write does.
// `--layer worktree` writes the worktree file and syncs fabric.
// A hub-wide module has no worktree file, nor has the prime.
// `--layer machine` and `--layer local` never commit and run no fabric sync.
// Under a board every file layer of a module that is not seed-only is sparse, so `--set` writes only the keys set.
// `--print --layer <name>` prints that layer's file verbatim.
// `lym config <module> --resolved` prints the merged result and is read-only.
//
// # Guards
//
// Every write path to the default or the machine layer is guarded,
// by the worktree the write comes from and the session's `LYM_STRAND_NAME`.
// A print, a worktree write and a local write never consult that guard.
// It stops a mistaken write, not a determined agent.
//
// `beam.autonomy` and `beam.autonomy_cells` decide which steps agents take without asking.
// So a `--set` or `--unset` of either in the worktree or the local layer is refused from a task session,
// and the guard above covers the other two layers.
// An orch's session passes.
//
// `board.intake_trusted_logins` says whose GitHub issues reach the board with no vetting.
// It also says whose pull request comments a run's PR-Review session acts on.
// So only the operator's own shell writes it with `--set` or `--unset`.
// An editor save of it is unguarded, since it needs a terminal a run's agents do not hold.
//
// The `action` module names the commands lym runs for an action on the board,
// and the `tent` module decides which programs lym confines in a tent.
// So every write of either is guarded against agent sessions, the orch's included, whatever its key and layer.
// `lym config reconcile` still fits their files to the template, since that sets no value of the caller's choosing.
//
// # Editing and setting
//
// With a module name, `lym config <module>` opens the file in the editor.
// An empty or whitespace-only result aborts the edit and leaves the file unchanged.
// With no module and neither `--print` nor `--set`, it prints its help and resolves no cwd.
// `--print` and `--set` need no terminal.
//
// `--set key=value` (repeatable) writes values with no editor and syncs once.
// It is refused in a worktree that belongs to no hub, whose file the editor writes.
// A value of two double quotes or two single quotes is the empty string, the same as `key=`.
// Keys under a declared open map add or rewrite one entry.
// Where the map has no shape, a value starting with `{` or `[` writes the entry as a YAML flow mapping or list.
// A map with a shape takes the form of each value from the shape.
// Any other key must exist in the template; pre-existing keys the template lacks are kept.
// A module that takes JSON entries takes a top-level name and a JSON object, or a dotted key below one.
// The `models` module takes any alias: a name with a YAML flow mapping, or a dotted key inside an alias.
// A layer replaces an alias whole.
// Setting a key inside an alias that only a lower layer holds therefore copies that alias into the written file.
// A set in `models` keeps the file's other aliases.
// A dot in a key always separates levels.
//
// `--unset key` (repeatable) removes a key, or one entry of a map, from the layer's file,
// so its value resolves from the layers below; a key the template lacks, a retired key included, is removed the same way.
// It takes the guard and the commit or sync `--set` takes.
//
// A `--set` or `--unset` of a `beam.autonomy_cells` entry needs files that use the current autonomy level names.
// It first reconciles the hub's config and the worktree's where they do not.
// It refuses the write while a reconcile cannot reach them.
// Either may name an entry by a level's earlier name.
// Where the file does not hold that name, the write acts on the entry under the current one.
// An editor save reconciles nothing, so that it can repair a file a reconcile cannot read.
// In a file not yet carried to the current names, an entry at `off` counts only while the file holds neither of these:
// a retired `beam.autonomy` value, or an earlier level name.
// A save that adds such an entry there, or changes its verdict, is refused whatever names the file holds.
//
// A `--set` or `--unset` write on any layer and a hub-wide editor save are then checked by the module's own loader.
// A hub-wide write of some modules is also checked against the hub's places.
//
// Two `--set` or `--unset` writes of one file at once wait for one another, on every layer.
// So neither replaces the other's keys, and a refused one undoes only its own.
// An editor save of a worktree, machine or local file does not wait with them.
//
// A write that succeeds through `--set`, `--unset` or the editor, on any layer, re-renders the board.
// It does so only when the write may change a value the board's settings show.
// An editor save counts as a write of every key of its module.
// A failed render only warns: the config write stands, and the next board write shows the value.
// A successful `lym config reconcile` apply re-renders the board too, with or without `--layer default`.
// It renders once, and only when it rewrote a file of a module that holds such a setting.
// A hand edit of a config file, or one pulled from another machine, re-renders nothing.
//
// A `--set`, `--unset` or editor save that succeeds on any layer records one hub event per changed key.
// Each names the key, the layer and the session's actor,
// and an event of the default or worktree layer also its old and new value.
// An event of the machine or local layer carries no value.
// Those layers stay off git, and the event record is pushed.
// `--why` adds the reason to each event.
// A rolled-back or aborted write, and a worktree with no board, record none.
//
// # Reconcile
//
// `lym config reconcile` drops or fills keys across every module against its template.
// It is a dry run unless applied.
// A key the template lacks, a retired key included, is pruned only by this verb or removed by `--unset`.
// A key a module's move table names is the exception:
// every reconcile moves it to its new path, or drops it when it holds null or the new path is already set.
// With no `--layer` it reconciles the worktree's own and local files;
// `--layer default` reconciles every file under the Bolt checkout's `_lym/config/` instead.
// A seed-only file, such as `profiles`, is never pruned down to the template.
// `--apply` with `--layer default` passes the default-layer write guard, commits and pushes in the background.
// It also removes a retired module's hub file that holds no key.
// A reconcile never reads or writes a machine file.
// A dev build applies a reconcile, with or without `--layer default`, only in a hub that is its sandbox.
//
// # Presets
//
// `lym config preset <language>` writes the preset of the language table's row of that name into the hub's default layer.
// The preset is the hub config a new hub of the language starts from, such as any shared build and a tier.
// Each module of the preset is one write to its hub file, in the preset's order.
// The write is checked by the module's loader and committed as a `--set` at that layer is.
// Its values are fitted to the languages the hub has once the write holds the hub's lock.
// Two presets written at once so leave the hub with both languages.
// A key's value replaces the one the hub file held, and a module the preset does not name is left as it was.
// It takes the default-layer write guard.
// Running it again writes every key anew.
// A dev build writes it only in a hub that is its sandbox.
//
// In a hub with no other language, `gate.languages` then lists the preset's language alone.
// A hub that has another language gets the preset's language beside it in `gate.languages`, with any build it has.
// A listed row that names no source extension and that no tier is of is no such language.
// Each tier of the preset becomes a tier that names the language in its `scoper`:
// a tier the hub has of the language, or a new number above every declared one, never `gateslot.BilledTier`.
// A manual tier and the tier of that number are never reused, and stay untouched.
// `gate.inert_paths` and the scopes of the gate keys stay as they are.
// So do the entries of the other languages, and each of their tiers that named no `scoper` names the one it had.
// Such a tier that ran the hub's build keeps it: a newly listed language takes that build,
// and a tier that names the preset's language declares it itself.
// A gate key that runs the hub's lowest tier, itself or through a tier that covers it, lists a new tier too,
// and a reused one that no gate key lists.
// Left out are a key of scope `marked` and the hardener's live key, whose copies run one tier.
// Every other list, `lenses.lens_set` among them, keeps the hub's entries and gains the preset's.
// A scalar of another module, such as `shuttle.deny_python`, is written as it stands.
package configcli
