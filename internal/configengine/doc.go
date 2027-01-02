// Package configengine loads, resolves and writes a module's YAML configuration under a base directory's `_lym/config/`.
// [KeyName] renders a key's full name, `<module>.<dotted path>`.
//
// [Load] is strict: an absent base layer is an error.
// With no board dir, the caller may tell in [Dirs] why it is absent.
// [LoadOrTemplate] degrades to the caller's embedded template on proven absence of the base layer's `_lym/` or file.
// A module degrades when it has, or is slated to have, a standalone entry point.
// It also degrades when a hub with no base file for it must still load.
// Any other module is strict, since an absent config then means the hub is broken.
//
// Both resolve a layer stack and fill the template keys the merged stack lacks, in memory; neither writes a file.
// A key missing inside a list element is the one gap the fill cannot close.
// A default- or worktree-layer file holding keys the template lacks still loads, with one Warn naming the file and keys.
// [WarnSkippedEntries] reports list entries that match nothing.
//
// A present file that fails to parse or resolve, or lacks a key inside a list element, yields an [ErrInvalid] error.
// An absent base file or `_lym/`, an unreadable file and a base directory failure stay unmarked.
// [Decode] turns the resolved document into the module's own type, and a failure there is an [ErrInvalid] error too.
// A caller marks its own validation failures with [MarkInvalid].
// For an absent `_lym/`, [WithReconcileHint] and [WithReconcileHintForSession] word the refusal with the way forward.
// For a worktree in no hub, the refusal is the text the caller told in [Dirs] instead.
//
// [Set] writes dotted key=value pairs into a module's file with no editor.
// It writes only the keys set.
// In a module whose [Spec] has an `EntryType`, it adds and changes top-level entries of any name,
// and an absent base file starts from the template.
// It checks the document with the spec's `CheckEntries` before it writes the file.
// [Unset] removes dotted keys from a module's file the same way, so their values resolve from the layers below.
// A file whose last key it removes keeps one comment line, so no write leaves a zero-length layer file.
// [UnsetAndSet] does both in one write of the file.
// [Edit] is the interactive counterpart.
// An editor that leaves the file empty or whitespace-only aborts the edit with [ErrAborted],
// so a layer cannot be emptied through the editor.
// Every file the package writes, the scaffold and a restore included, replaces the old file whole,
// so a reader loading the layer never sees it part-written and never fills a truncated file from the template.
//
// # Layers
//
// [Dirs] tells the geometry: `Anchor`, the reading worktree's anchor, and `Board`, the hub's board dir.
// Both are told, never derived.
// A [Spec] describes one module: its name, embedded template, open maps, per-name maps and overlay;
// whether the module is hub-wide, whether each top-level key is one unit and each key's [Category].
//
// A per-worktree module stacks, lowest first:
//
//   - the embedded template, [LayerTemplate], which has no file;
//   - the repo default, `<Board>/_lym/config/<module>.yaml`, [LayerDefault];
//   - the worktree's own tracked file, `<Anchor>/_lym/config/<module>.yaml`, [LayerWorktree];
//   - the untracked machine override, `<Board>/.lym/config/<module>.machine.yaml`, [LayerMachine];
//   - the untracked local override, `<Anchor>/.lym/config/<module>.local.yaml`, [LayerLocal].
//
// A hub-wide module stacks the template and the hub file `<Board>/_lym/config/<module>.yaml`.
// It stacks the machine file and the local file above them.
// So does every module in the hub's prime, which `Dirs.Prime` marks:
// the board dir's file is the prime's tracked config, and the prime has no worktree layer.
// The machine layer applies only to a module with a [CategoryMachine] key.
// It applies only when `Dirs` carries both `Anchor` and `Board`.
// A higher layer's list, scalar or open map replaces the lower one whole.
// With `Board` empty every module stacks the template, the worktree file and the local file;
// with `Anchor` empty there is no worktree or local layer.
// No reconcile reads, rewrites or removes the machine file.
//
// The base layer ([BaseLayer]) is the lowest file layer:
// the repo default or hub file when `Board` is set, else the worktree file.
// In a hub it is sparse over the template, and [Edit] scaffolds an absent one through [BaseScaffold].
// Only a standalone worktree base and a [Spec] with `SeedOnly`, the operator's registry, stay full.
// Strictness applies to the base layer: [Load] errors on an absent one;
// [LoadOrTemplate] takes the template as the base and still stacks the upper layers present.
//
// [Layers] is the one reader of layer files, and [StackLayers] the one place layers are merged.
// [TopLevelValue] answers the one top-level key the highest present layer under the told dirs sets.
// Told one anchor alone, it reads what that worktree's own files set and no layer below them.
// The merged document's environment markers are expanded once, with the variables [Environment] returns.
//
// [Provenance] returns the resolved document of [Load], with strictness and refusals unchanged.
//
// [Settings] lists a module's keys as the layers below the local one leave them.
// Each has its template's explanation, its value as its layer spells it, that layer and the shipped value.
// A [Spec]'s `HubView` marks which of them the hub view writes, and [HubViewAccess] answers for one key.
//
// # The `.env` rule
//
// A marker takes its value from the process environment, else from one `.env` file, else from its own default.
// That file is the one beside the base layer: `<Board>/.env` when `Board` is set, for every module, else `<Anchor>/.env`.
// With `Board` set, the `.env` at a worktree's anchor, the prime's included, is therefore never read.
// An agent can write that file, and a marker may stand in a key that names a program or a folder.
// Reading it would get round what [ValidateWorktree] and the local rule refuse.
// Outside a hub the worktree's tracked file may name programs itself, so its `.env` opens nothing more.
//
// # The local rule
//
// The local layer holds only keys classified [CategoryNone], and the machine layer only [CategoryMachine].
// [ValidateLocal] and [ValidateMachine] check a document:
// every unit path must exist in the template, its shape must match,
// and the longest `Categories` entry covering it must have the layer's category.
// A hub-wide module also refuses a path no entry covers.
// A failing file is an [ErrInvalid] error.
// [Set] and [Edit] apply the same check to a write, and a refused key writes nothing.
// A [Spec]'s `RetiredKeys` map keys the module no longer reads to the category they held;
// such a unit is judged by that category alone, with its value shape unchecked.
// `RetiredWayForward` and `HubOnlyWayForward` texts end the matching refusal.
// In a default or worktree layer a retired key is an unknown key:
// only `lym config reconcile --apply` or [Unset] removes it.
// A key in `KeptRetiredKeys` stays in the files for a machine on an older build that still reads it.
// A load warns of each such key in a default, worktree or machine file, naming the unset that removes it from that layer.
//
// A hub worktree's tracked file lands with its task.
// [ValidateWorktree] refuses there a key classified [CategoryExecutable] or [CategorySourcedFile].
// A load reading such a file and [Set] or [Edit] writing it refuse the same way.
// A standalone worktree's file is its base and takes no such check.
//
// A [Spec]'s move table, `MovedKeys`, maps each old dotted key the module moved to its new dotted path,
// and every layer refuses an old name.
// An old name that is also the area its new path lies under is refused only while it holds no mapping.
// [Unset] removes an old name as any other key.
//
// A [Spec]'s `CrossMoves` is the table of keys that move into the module from another module, each a [CrossMove].
// A Drop entry in it names a key no loader reads any more, of the module or another, which every reconcile removes.
// Its `MovedAway` maps each old key that such a table took out of the module to its full new name.
// [MovedAwayName] answers that name.
// [ValidateLocal] and [Set] refuse such a key.
//
// A [Spec]'s `Upgrade` rewrites a document whose older shape no move table can express.
// Every load reads a default or worktree file through it, so a file nothing has rewritten loads in the new shape.
// A reconcile and a [Set] write the rewritten file.
// An [Unset] of a key that only the rewritten file holds writes it too.
// An [Unset] removes each mapping it leaves empty, except an entry of a mapping the spec's `ListMaps` names.
//
// # Open maps
//
// A [Spec] carries `OpenMaps`: the dotted paths of mappings whose keys the user owns.
// Package yamlengine defines what a declared path changes.
// `OpenMapShapes` maps an open-map path to the shape the module decodes there.
// [Set] therefore writes a key inside a shaped open map alone and refuses a path the shape does not reach.
// A key naming an open map that holds a mapping replaces it whole from a YAML flow mapping.
// A per-name map path whose template holds no entry may map to the map's shape too.
// [Set] then writes one key of an entry there.
//
// # Template overlay
//
// A spec's [Overlay] names a top-level template `Selector`.
// It maps each name the selector may hold to an overlay document.
// The selector's scalar value in the base layer's file picks one document, merged over the template.
// Where the overlay has a `Compose`, the selector may list names too,
// and the document `Compose` makes of them is merged instead, for a list of one as well.
// An absent or empty selector picks none.
// [EffectiveTemplate] and [TemplateUnder] compose the template that files are judged against.
// A name with no document, or a value of any other shape, is an [ErrInvalid] error.
// Only the base layer picks:
// in a hub, a worktree file holding a selector value other than the default file's is refused when read or written.
// [BaseScaffold] returns the template with every per-name map emptied,
// so no scaffolded entry pins itself over the picked layer.
//
// # Per-name maps
//
// A [Spec]'s `PerNameMaps` are the dotted paths of mappings of names the operator owns.
// Package yamlengine defines what a declared path changes for the unknown-keys warning and [Set].
// The layer merge and the template fill need no declaration.
// The local and machine layers judge a path under a per-name map against the template entry holding the rest of it.
// This holds whatever the name.
//
// # Repeated loads
//
// [InputDigest] digests what a load reads, without parsing any of it.
// A caller that needs a value again and again loads it once more only when the digest changes.
//
// # Build skew
//
// [ConfigWriterPath] names the file that records the lym build that last committed the hub-wide config.
// [RefusalOfNewerBuild] turns a module's config refusal into a [NewerBuildError].
// It does so only when that build is newer than the running one, since a newer build may write a value only it reads.
// The way forward is the current binary, and the stop is a build skew, never a config at fault.
package configengine
