// Package lenses is the `lenses` config module:
// the lens and fan library, its file lenses.yaml, and the fan key grammar.
//
// A lens maps a name to review prose, and a fan maps a name to an ordered list of lens names.
//
// # Reconcile
//
// lenses.yaml holds only the lenses and fans the repo tuned or added,
// so a later template edit to any other name reaches the repo.
// Reconcile never copies a template entry into the file and drops, reporting each, an entry equal to the template's.
// A lens or fan the template lacks is kept and reported, never pruned.
//
// # Language layers
//
// The embedded files under `sets/` are language layers, picked by the base file's `lenses.lens_set` key; `""` picks none.
// Each file is named for a row of the language table, by the row's name or its glyph alphabet's.
// The key holds one layer's name, or a list of names for a hub of several languages.
// One name picks its layer for every file:
// a layer entry replaces the base entry of the same name, and a name the repo's own file defines still beats the layer.
// A layer fan holds the base fan's entries first, so a layer only appends.
// Under a list, of one name too, each layer covers only files of its row's source extensions.
// A lens some layer defines then holds one part per layer that defines it, headed by the endings it covers,
// and the base entry's prose, when the base has one, for every other file.
// A fan holds the base fan's entries and what each layer appends, a lens two layers append once.
// Only the base file may hold `lenses.lens_set`; set it with `lym config lenses --layer default --set lens_set=<name>`.
// A list is spelled `lens_set=[<name>, <name>]` there.
//
// # Remove
//
// The key `lenses.remove` lists lens names.
// Load deletes each from the lenses and every fan; a fan it empties is recorded in `Config.EmptiedFans`.
// A name matching no lens is skipped with one Warn, so a template edit or layer switch is harmless.
// A worktree file's `lenses.remove` list replaces the hub's whole.
//
// # Guard keys
//
// `lenses.lenses`, `lenses.fans`, `lenses.lens_set` and `lenses.remove` are guard keys.
// They decide what every review fork is given.
// No local override layer and no run setting holds them.
// The module is per-worktree, not hub-wide.
//
// # Load
//
// Load reads the layer stack and decodes the resolved document strictly.
// A lens or fan the stack lacks resolves to its effective template value.
// A lens prose holding `${env:NAME}` expands at load.
//
// # Fan resolution
//
// ResolveFan returns a fan's lenses in order, repeats kept.
//
// # Fan key grammar
//
// A fan key holds a FanList: one fan name for every round, or one per round with the last serving every later round.
// An empty entry runs its round solo, or with the single fixer.
//
// The package imports only the standard library, `internal/configengine`, `internal/langtable` and `gopkg.in/yaml.v3`.
package lenses
