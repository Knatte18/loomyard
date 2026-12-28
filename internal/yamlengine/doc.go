// Package yamlengine reconciles, fills, checks and sets YAML configuration against a template.
// It keeps the template's comments and key order.
//
// The per-file operations are [Reconcile], [FillMissing], [MissingKeys], [SetValues], [SetEntries] and [FollowTemplate].
// [SetTypedEntries] sets values in a document whose top-level keys are names the user owns, each entry of one [Shape].
// The layer operations below work on the layer stack.
// [MoveKeys] moves renamed keys to their new paths in one document, keeping their comments.
// [AreaLeafMoves] expands an area to a table of leaf moves, which [MoveKeys] takes within one document.
// [MoveBetween] moves keys from one document into another by the same rules.
// Both report each change as a [Move], whose Line words it for a person.
// [FindValueNode] looks up the value at a dotted path in a parsed document.
//
// # Layer operations
//
// These operations work on raw unexpanded YAML bytes for the layer stack.
// Each takes openMaps except two.
// [RemoveKeys] takes the keys to remove and the mappings whose emptied entries stay.
// [DropTemplateEqualNames] takes the per-name maps alone.
// [Merge], [Strip], [LeafPaths], [Units] and [AnnotateLeaves] also take a wholeEntries flag.
// The operations are:
//
//   - [Merge] lays an upper layer over a lower one key by key;
//     no layer deletes a key from the one below.
//   - [Strip] removes from an upper layer every unit equal to the lower layer's, and reports the removed paths.
//   - [SetSparse] writes only the set keys into a sparse layer, never scaffolding from the template.
//   - [Prune] removes from a sparse layer every unit the template does not know, and adds nothing.
//   - [RemoveKeys] removes the named dotted keys from a layer, whatever the template holds.
//   - [DropTemplateEqualNames] removes from a sparse layer every per-name entry whose value equals the template's.
//     It reports the removed P.<name> paths, adds nothing, and leaves an untouched layer byte for byte.
//   - [LeafPaths] lists the sorted dotted paths of every unit of a document.
//   - [Units] reads every unit of a document with its value's text and the comment that explains it.
//   - [AnnotateLeaves] writes a note as the line comment of the unit at a path.
//
// A unit is a mapping key that is descended into.
// The exceptions are a key at a declared open-map path and, when wholeEntries is true, every top-level key:
// each is carried or compared whole.
// A scalar or a sequence is always one unit.
//
// # Open maps
//
// Reconcile, MissingKeys, FillMissing and SetValues each take a trailing variadic openMaps:
// dotted key paths whose value is an open map, a mapping whose keys the user owns.
// An absent argument keeps exact-key behaviour on every mapping.
// For a declared path P:
//
//   - SetValues and SetSparse know P.<name> for any name, set it in the mapping at P, and append the key when absent.
//     The entry is a string scalar, except that a value whose first non-blank character is { is a YAML flow mapping,
//     and one whose first non-blank character is [ is a YAML flow list;
//     each replaces the entry whole and keeps its own scalar tags.
//     A braced or bracketed value must be one node of its kind, with no text after its closing bracket.
//     A string holding a brace, comma or bracket is double-quoted inside it.
//     A list at P is never converted, so P must be a mapping when present.
//     Known lists each open map as P and as P.<name>.
//   - SetValues and SetSparse set P itself when P holds a scalar or a list, not a mapping.
//     They replace it whole with the shape the value spells:
//     a value starting with [ is a YAML flow list of scalars or mappings of scalars, and any other value a string.
//     A bracketed value must be such a list;
//     it is never written as a string.
//     A key of such a mapping may also hold a list or mapping when the template's own list has one under that key.
//     A module declares a key that takes one value or a list, such as a per-round model list, this way.
//   - SetValues and SetSparse set P itself when P holds a mapping.
//     They replace it whole with the YAML flow mapping the value spells, {} included.
//     The value must be one YAML flow mapping;
//     for a single key, use the per-key form P.<key>.
//     Where the shape takes a string, the value must be a string.
//   - SetValues and SetSparse also take a map from an open-map path to its [Shape].
//     [ShapeOf] derives a Shape from the module's decode type.
//     A shaped P takes a dotted key at any path its shape reaches.
//     An example is P.<name>.env.<var> under a mapping of names whose entries hold a map.
//     It sets that one value and creates every mapping on the way:
//     a text value is a string, and any other scalar takes the tag its own text resolves to.
//     Only paths the shape reaches are set, so a misspelled field never lands as a new entry;
//     an unshaped P keeps the dotted rest as one entry name.
//
// Only declared paths change behaviour.
//
// # Per-name maps
//
// Reconcile, Prune, DropTemplateEqualNames, SetValues and SetSparse each take a perNameMaps argument.
// It comes before the open maps,
// and DropTemplateEqualNames takes no open maps.
// A per-name map is a dotted key path whose template value is a mapping of names, each name one unit carried whole.
// An empty argument keeps every other behaviour byte for byte.
// Merge, Strip, LeafPaths, AnnotateLeaves and FillMissing take no per-name maps.
// Under P, each name, and each key of the name's mapping, is a unit of its own.
// For a declared path P:
//
//   - Reconcile requires a file value at P to be a mapping of names or null.
//     A name Reconcile drops takes its value from the template at load,
//     so a later template edit to it reaches the loaded value.
//   - SetValues and SetSparse know P.<name> for any one dot-free name.
//     Apart from the case below, the key must be P.<name>, never P itself or a deeper key under P.
//     The pair sets the name to the shape the template's entries at P decide:
//     a string scalar under a mapping of scalars, whatever its first character;
//     a YAML flow list under a mapping of lists;
//     and a YAML flow mapping under a mapping of mappings.
//     Under a mapping of mappings they also know P.<name>.<rest> for any name.
//     Here rest is a scalar or list path some template entry holds.
//     They set that one key, creating the name's mapping when absent.
//     The key is written under the tag a set over that entry's leaf takes, or as a flow list.
//     SetValues also carries every name the file holds under P and the template lacks,
//     and leaves out every name holding the template's value once the pairs apply, as Reconcile does.
//     A pair needs P to hold a mapping or null.
package yamlengine
