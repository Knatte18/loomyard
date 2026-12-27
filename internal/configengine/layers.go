// layers.go implements a module's layer stack: where each layer's file lives and which keys each upper layer may hold.
// It merges the present layers into one unexpanded document.

package configengine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// Dirs is the geometry a layered load is given.
// Anchor is the reading worktree's anchor, and Board is the hub's board dir, empty standalone.
// Records is the absolute path of the records checkout paired with the anchor's worktree;
// it is empty outside a hub or when that checkout does not exist.
// No layer reads it.
// Local, when not nil, is a local layer held in memory, which a load reads in place of every local file under Anchor.
// Like those files it applies only when Anchor is set, and no write reaches it.
// It serves a load that must answer for a worktree whose local files are not yet written.
// It is a pointer so that Dirs stays comparable.
// NoBoard, when Board is empty, states why the hub holds no board dir and the way forward, as the caller found them.
// A refusal over an absent base file then names it in place of the worktree reconcile.
// Prime marks Anchor as the hub's prime worktree, whose tracked config is the board dir's file:
// with Board set, the prime has no worktree layer and no write reaches one.
// The caller sets each field, since none is derived.
type Dirs struct {
	Anchor  string
	Board   string
	Records string
	Local   *LocalDocuments
	NoBoard string
	Prime   bool
}

// LocalDocuments is a local layer's documents, keyed by module name; a module it lacks has no local layer.
type LocalDocuments map[string][]byte

// Layer names one layer of the stack, for provenance and for choosing a layer to write.
type Layer string

const (
	// LayerTemplate is the embedded template, the lowest layer; it has no file.
	LayerTemplate Layer = "template"
	// LayerDefault is the board dir's file: the repo default of a per-worktree module, or a hub-wide module's hub file.
	LayerDefault Layer = "default"
	// LayerWorktree is the worktree's own tracked file under its anchor.
	LayerWorktree Layer = "worktree"
	// LayerMachine is the untracked machine override file under the board dir's .lym, between the worktree and local layers.
	// It applies only to a module with a machine key, and only when both Anchor and Board are set.
	LayerMachine Layer = "machine"
	// LayerLocal is the untracked local override file under the anchor's .lym.
	LayerLocal Layer = "local"
)

// Category is why a config key may not be set in the local layer.
// CategoryNone means the key meets no category and the local layer may hold it.
// CategoryMachine is the one category that opens a key to another layer, the machine layer.
// CategoryExecutable and CategorySourcedFile also close a key to a hub worktree's tracked file.
type Category string

const (
	// CategoryNone is a key that meets no category.
	CategoryNone Category = ""
	// CategoryExecutable is a key that runs an executable.
	CategoryExecutable Category = "executable"
	// CategorySourcedFile is a key that sources a file into a shared process.
	CategorySourcedFile Category = "sourced-file"
	// CategoryCrossPair is a key reaching across pairs: a shared process's boot option, or what lands on the parent branch.
	CategoryCrossPair Category = "cross-pair"
	// CategoryGuard is a key that switches off or hollows a guard, a review or an approval gate.
	CategoryGuard Category = "guard"
	// CategoryMachine is a key whose value is a machine property; the machine layer holds it and the local layer refuses it.
	// Such a value bounds a resource shared by a hub's worktrees.
	// It may also be a machine fact such as its desktop or disk path.
	// It may also be a convention of the person working on the machine, such as the prefix of the branches made there.
	CategoryMachine Category = "machine"
)

// Spec describes one module to the layered loaders.
// OpenMaps are the dotted paths of the module's open maps;
// OpenMapShapes maps an open-map path to the shape the module decodes there, so a set reaches one key inside it,
// and a per-name map path whose template holds no entry to the map's shape, so a set reaches one key of an entry;
// PerNameMaps are the dotted paths of the module's per-name maps:
// mappings of names the operator owns, such as a lens's prose or a batcher profile;
// a layer adds to or overrides each entry by name.
// ListMaps are the dotted paths of the mappings whose entries mean something by being there,
// so an entry an unset empties stays as an empty mapping.
// HubWide marks a module whose file lives at the hub only;
// WholeEntries makes each top-level key one unit, open to the local layer.
// JSONEntries makes a set write a pair with an undotted key as one whole top-level entry from a JSON object,
// and a pair with a dotted key as the one value below an entry, with no template key check.
// EntryType, when not nil, is a value of the type every top-level entry decodes into, for a WholeEntries module;
// a set then takes any entry name and only the keys that type holds.
// CheckEntries, set beside EntryType, returns the error a load gives the document of the layer file at path.
// FallbackEntries, set beside EntryType, is a YAML document of the entries a load takes for a name no layer file holds.
// Categories classifies the template by dotted path: an entry covers its own path and every path under it.
// RetiredKeys maps each dotted key the module has retired to the category it held as a template key;
// they stay out of Categories and OpenMaps, and the local and machine layers admit or refuse them by that category.
// KeptRetiredKeys are the retired keys a file keeps for a machine that still runs an older build:
// a load warns of each with the unset that removes it, and never with a reconcile.
// RetiredWayForward maps a retired dotted key to the text telling the operator where the key is set instead;
// the local layer's refusal of that key ends with that text as the way forward.
// HubOnlyWayForward maps a top-level key that a task's run settings may not carry.
// The map gives the text telling the operator where to set it instead;
// the key still loads from the hub layers.
// MovedKeys maps each old dotted key the module has moved to its new dotted path;
// the local rule, the loads and a set refuse an old name.
// CrossMoves is the table of keys other modules hand to this one, each entry naming the old module, key and new path;
// a Drop entry instead names a key, of this module or another, that every reconcile removes.
// Upgrade rewrites a base or worktree document of an older shape that no move table can express, one line per change;
// it returns a document of the present shape as it is, and nil means the module has no such shape.
// MovedAway maps each old dotted key that another module's table moved out of this module to its full new name;
// the local rule and a set refuse such a key, naming the new full name.
// SeedOnly marks the module whose file is the operator's registry: it is seeded whole and never pruned to the template,
// so its base stays full in a hub too.
// Overlay is the module's optional template overlay, picked by a selector key in the base layer;
// its zero value means none.
// HubView marks which keys the hub view writes, and a key it does not mark is shown there only.
type Spec struct {
	Name              string
	Template          []byte
	OpenMaps          []string
	OpenMapShapes     map[string]*yamlengine.Shape
	PerNameMaps       []string
	ListMaps          []string
	HubWide           bool
	WholeEntries      bool
	JSONEntries       bool
	EntryType         any
	CheckEntries      func(document []byte, path string) error
	FallbackEntries   []byte
	Categories        map[string]Category
	RetiredKeys       map[string]Category
	KeptRetiredKeys   []string
	RetiredWayForward map[string]string
	HubOnlyWayForward map[string]string
	MovedKeys         map[string]string
	CrossMoves        []CrossMove
	Upgrade           func(document []byte) (upgraded []byte, lines []string, err error)
	MovedAway         map[string]string
	SeedOnly          bool
	Overlay           Overlay
	HubView           HubViewKeys
}

// CrossMove is one entry of the table of keys that move into a module from another module.
// Module is the old module, and Key is the old dotted key in it; an empty Key names the whole old module.
// Path is the dotted path in the owning module the key moves to; an empty Path names the owning module's root.
// ScalarLeaf is the leaf a non-mapping value at Key lands at under Path, such as `model`;
// when it is empty, that value lands at Path itself.
// Drop removes every leaf under Key from the old module's files, with no new place, so Path and ScalarLeaf are unused;
// Module may then name the owning module itself.
// It retires a key whose value no loader reads any more, never one whose value another key takes over.
type CrossMove struct {
	Module     string
	Key        string
	Path       string
	ScalarLeaf string
	Drop       bool
}

// Leaves expands the move's old area in document to a table mapping each leaf under area to the same leaf under newArea.
// prefix holds one key per level and leads to the mapping area and newArea are relative to.
// A non-mapping value at area maps to newArea, joined with ScalarLeaf when that is set.
// A Drop entry maps every leaf to the empty path, which marks a leaf to drop.
// An absent area yields an empty table.
func (m CrossMove) Leaves(document []byte, prefix []string, area, newArea string) (map[string]string, error) {
	table, err := yamlengine.AreaLeafMoves(document, prefix, area, newArea, m.ScalarLeaf)
	if err != nil || !m.Drop {
		return table, err
	}
	for old := range table {
		table[old] = ""
	}
	return table, nil
}

// MovedAwayName reports whether another module's move table took path out of the module.
// The path is a dotted key of the module spec describes.
// It also returns the full new name of path.
// It answers when path equals a MovedAway key, or lies under one, the rest of path following the new name.
// The longest MovedAway key covering path decides.
func MovedAwayName(spec Spec, path string) (newName string, moved bool) {
	best := ""
	for oldKey, name := range spec.MovedAway {
		if path != oldKey && !strings.HasPrefix(path, oldKey+".") {
			continue
		}
		if !moved || len(oldKey) > len(best) {
			best, newName, moved = oldKey, name+strings.TrimPrefix(path, oldKey), true
		}
	}
	return newName, moved
}

// LocalFile returns the path of a module's local override file under anchor:
// the ephemeral .lym counterpart of the config directory, never the editor staging copy's path.
func LocalFile(anchor, module string) string {
	return filepath.Join(ScratchDir(anchor), module+".local.yaml")
}

// MachineFile returns the path of a module's machine override file under board:
// the never-tracked .lym counterpart of the hub file, never the editor staging copy's path.
func MachineFile(board, module string) string {
	return filepath.Join(ScratchDir(board), module+".machine.yaml")
}

// LayerFile returns the file of a layer and whether that layer applies under dirs.
// The default layer applies when Board is set;
// the worktree layer when Anchor is set and either Board is empty or the module is per-worktree and Anchor no prime's;
// the machine layer when [HasMachineLayer] holds and both Anchor and Board are set;
// the local layer when Anchor is set.
// The template layer never has a file.
func LayerFile(dirs Dirs, spec Spec, layer Layer) (string, bool) {
	switch layer {
	case LayerDefault:
		if dirs.Board != "" {
			return ConfigFile(dirs.Board, spec.Name), true
		}
	case LayerWorktree:
		if dirs.Anchor != "" && (dirs.Board == "" || (!spec.HubWide && !dirs.Prime)) {
			return ConfigFile(dirs.Anchor, spec.Name), true
		}
	case LayerMachine:
		if dirs.Anchor != "" && dirs.Board != "" && HasMachineLayer(spec) {
			return MachineFile(dirs.Board, spec.Name), true
		}
	case LayerLocal:
		if dirs.Anchor != "" {
			return LocalFile(dirs.Anchor, spec.Name), true
		}
	}
	return "", false
}

// BaseLayer returns the lowest file layer: the default layer when Board is set, else the worktree layer.
// In a hub the base is sparse over the template, a key-less one holding [SparseBaseHeader];
// only a seed-only module's base and a standalone worktree base stay full.
func BaseLayer(dirs Dirs, spec Spec) Layer {
	if dirs.Board != "" {
		return LayerDefault
	}
	return LayerWorktree
}

// LocalKeys returns the sorted paths the spec classifies as CategoryNone, the keys the local layer may hold.
func LocalKeys(spec Spec) []string {
	return categoryPaths(spec, func(category Category) bool { return category == CategoryNone })
}

// LocalDenied returns the sorted paths the spec classifies outside CategoryNone: the keys the local layer refuses.
func LocalDenied(spec Spec) []string {
	return categoryPaths(spec, func(category Category) bool { return category != CategoryNone })
}

// MachineKeys returns the sorted paths the spec classifies as CategoryMachine, the keys the machine layer may hold.
func MachineKeys(spec Spec) []string {
	return categoryPaths(spec, func(category Category) bool { return category == CategoryMachine })
}

// HasMachineLayer reports whether the spec has a machine file:
// it classifies a machine key, or it retired a key that held the machine category and a machine file may still hold it.
func HasMachineLayer(spec Spec) bool {
	if len(MachineKeys(spec)) > 0 {
		return true
	}
	for _, category := range spec.RetiredKeys {
		if category == CategoryMachine {
			return true
		}
	}
	return false
}

// categoryPaths returns the sorted Categories paths whose category satisfies keep.
func categoryPaths(spec Spec, keep func(Category) bool) []string {
	paths := []string{}
	for path, category := range spec.Categories {
		if keep(category) {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return paths
}

// CoveringCategory returns the category of the longest Categories entry covering path, and whether any entry covers it.
func CoveringCategory(spec Spec, path string) (Category, bool) {
	best := ""
	var category Category
	found := false
	for entry, entryCategory := range spec.Categories {
		if path != entry && !strings.HasPrefix(path, entry+".") {
			continue
		}
		if !found || len(entry) > len(best) {
			best, category, found = entry, entryCategory, true
		}
	}
	return category, found
}

// retiredCovering returns the longest retired key equal to path or a dotted prefix of it.
// It also reports that key's category and whether any retired key covers path.
func retiredCovering(spec Spec, path string) (string, Category, bool) {
	best := ""
	var category Category
	found := false
	for key, keyCategory := range spec.RetiredKeys {
		if path != key && !strings.HasPrefix(path, key+".") {
			continue
		}
		if !found || len(key) > len(best) {
			best, category, found = key, keyCategory, true
		}
	}
	return best, category, found
}

// MovedKeyIn returns the first old key of spec's MovedKeys, in sorted order, that doc holds, with its new dotted path.
// A key is held when doc has a value at exactly that path.
// An old key that is also the area its new path lies under is held only while its value is not a mapping.
// A mapping there is the new area.
func MovedKeyIn(spec Spec, doc []byte) (oldKey, newPath string, found bool, err error) {
	var parsed yaml.Node
	if err := yaml.Unmarshal(doc, &parsed); err != nil {
		return "", "", false, fmt.Errorf("%s config: %w", spec.Name, err)
	}
	for _, oldKey := range slices.Sorted(maps.Keys(spec.MovedKeys)) {
		newPath := spec.MovedKeys[oldKey]
		value := nodeAt(&parsed, oldKey)
		if value == nil || (value.Kind == yaml.MappingNode && strings.HasPrefix(newPath, oldKey+".")) {
			continue
		}
		return oldKey, newPath, true, nil
	}
	return "", "", false, nil
}

// movedKeyError is the refusal of an old key name, naming both full names and the site's way forward.
func movedKeyError(module, oldKey, newPath, wayForward string) error {
	return movedAwayError(module, oldKey, KeyName(module, newPath), wayForward)
}

// movedAwayError is the refusal of an old key name that moved to newName, a full name, possibly in another module.
func movedAwayError(module, oldKey, newName, wayForward string) error {
	return fmt.Errorf("key %s was moved to %s; way forward: %s", KeyName(module, oldKey), newName, wayForward)
}

// splitFullName splits a full key name, `<module>.<dotted path>`, into its module and its dotted path.
func splitFullName(name string) (module, path string) {
	module, path, _ = strings.Cut(name, ".")
	return module, path
}

// refuseMovedKey returns the refusal, marked [ErrInvalid], of the first old key name doc holds, or nil.
func refuseMovedKey(spec Spec, doc []byte, wayForward string) error {
	oldKey, newPath, found, err := MovedKeyIn(spec, doc)
	if err != nil || !found {
		return err
	}
	return MarkInvalid(movedKeyError(spec.Name, oldKey, newPath, wayForward))
}

// ValidateLocal checks a local override document against the spec.
// An old key name of the spec's MovedKeys is refused first, naming its new path.
// A unit that another module's move table took out of the module, a MovedAway key, is refused next.
// The refusal names its new full name.
// A unit a retired key covers is judged by that key's category alone:
// CategoryNone admits it with no shape check, and any other category refuses it.
// Every other unit path must exist in the template, or be a top-level key when the spec holds whole entries.
// A path under a per-name map exists when the template holds it.
// Otherwise, whatever the name, some template entry of that map holds the rest of it.
// A path found through an entry is judged against that entry;
// a name under a map holding no template entry is judged as a scalar.
// The path's shape, mapping or not, must match the template's where the template holds the path.
// The longest category entry covering it must be CategoryNone;
// a hub-wide module also refuses a path no entry covers.
// A failure is marked [ErrInvalid] and names the key; an empty or comment-only document passes.
func ValidateLocal(spec Spec, doc []byte) error {
	paths, err := yamlengine.LeafPaths(doc, spec.OpenMaps, spec.WholeEntries)
	if err != nil {
		return MarkInvalid(err)
	}
	if len(paths) == 0 {
		return nil
	}
	if err := refuseMovedKey(spec, doc, `run "lym config reconcile --apply" in this worktree`); err != nil {
		return err
	}
	for _, path := range paths {
		if newName, moved := MovedAwayName(spec, path); moved {
			newModule, newPath := splitFullName(newName)
			return MarkInvalid(movedAwayError(spec.Name, path, newName, fmt.Sprintf(
				`run "lym config reconcile --apply" in this worktree to move a value the file holds, or "lym config %s --layer local --set %s=<value>" to set a new one`,
				newModule, newPath)))
		}
	}
	var docNode, templateNode yaml.Node
	if err := yaml.Unmarshal(doc, &docNode); err != nil {
		return MarkInvalid(err)
	}
	if err := yaml.Unmarshal(spec.Template, &templateNode); err != nil {
		return fmt.Errorf("%s config template: %w", spec.Name, err)
	}

	for _, path := range paths {
		name := KeyName(spec.Name, path)
		if retiredKey, retiredCategory, retired := retiredCovering(spec, path); retired {
			if retiredCategory != CategoryNone {
				message := fmt.Sprintf("key %q is %s and cannot be set in a local override", name, retiredCategory)
				if text := spec.RetiredWayForward[retiredKey]; text != "" {
					message += "; way forward: " + text
				}
				return MarkInvalid(errors.New(message))
			}
			continue
		}
		templateValue := templateValueAt(spec, &templateNode, path)
		if templateValue == nil && !spec.WholeEntries {
			return MarkInvalid(fmt.Errorf("key %q is not in the %s template", name, spec.Name))
		}
		if templateValue != nil {
			docIsMapping := nodeAt(&docNode, path).Kind == yaml.MappingNode
			if docIsMapping != (templateValue.Kind == yaml.MappingNode) {
				return MarkInvalid(fmt.Errorf("key %q: the %s template holds a different shape", name, spec.Name))
			}
		}
		category, covered := CoveringCategory(spec, path)
		if covered && category != CategoryNone {
			return MarkInvalid(fmt.Errorf("key %q is %s and cannot be set in a local override", name, category))
		}
		if !covered && spec.HubWide {
			return MarkInvalid(fmt.Errorf("key %q is not classified for a local override", name))
		}
	}
	return nil
}

// defaultLayerWayForward is the way forward of a refusal whose key only the hub's default layer may hold.
func defaultLayerWayForward(module, path string) string {
	return fmt.Sprintf("set it in the hub's default layer with \"lym config %s --layer default --set %s=<value>\" from the hub's prime worktree%s", module, path, boardDirWayForwardClause)
}

// closedToWorktree reports whether a hub worktree's tracked file refuses a key of category.
func closedToWorktree(category Category) bool {
	return category == CategoryExecutable || category == CategorySourcedFile
}

// ValidateWorktree checks a hub worktree's tracked file against the spec.
// The file is tracked and lands with its task, and every worktree forked after it inherits it,
// so it may not hold a key that runs a program or sources a file.
// It refuses a unit whose longest covering Categories entry is executable or sourced-file.
// Every other unit passes, a retired key and a key the template lacks included, since no loader reads those.
// A failure is marked [ErrInvalid] and names the key, the unset that removes it and the default-layer set;
// an empty or comment-only document passes.
// A standalone worktree's file is its base layer, which this rule never judges.
func ValidateWorktree(spec Spec, doc []byte) error {
	paths, err := yamlengine.LeafPaths(doc, spec.OpenMaps, spec.WholeEntries)
	if err != nil {
		return MarkInvalid(err)
	}
	for _, path := range paths {
		if _, _, retired := retiredCovering(spec, path); retired {
			continue
		}
		category, covered := CoveringCategory(spec, path)
		if covered && closedToWorktree(category) {
			return MarkInvalid(fmt.Errorf("key %q is %s and cannot be set in a worktree's tracked config file; way forward: remove it with \"lym config %s --layer worktree --unset %s\", then %s",
				KeyName(spec.Name, path), category, spec.Name, path, defaultLayerWayForward(spec.Name, path)))
		}
	}
	return nil
}

// machineRemoval is the way forward of a refusal whose key belongs in no machine override.
const machineRemoval = "; way forward: remove it from the machine override"

// machineMoveWayForward returns the way forward for a machine override holding oldKey, which moved to newPath.
// The new name goes to the machine layer when newPath is a machine key, and to the hub's default layer otherwise.
func machineMoveWayForward(spec Spec, oldKey, newPath string) string {
	setNew := defaultLayerWayForward(spec.Name, newPath)
	if category, _ := CoveringCategory(spec, newPath); category == CategoryMachine {
		setNew = fmt.Sprintf(`set it with "lym config %s --layer machine --set %s=<value>" there%s`, spec.Name, newPath, boardDirWayForwardClause)
	}
	return fmt.Sprintf(`remove it with "lym config %s --layer machine --unset %s" from the hub's prime worktree, then %s`,
		spec.Name, oldKey, setNew)
}

// ValidateMachine checks a machine override document against the spec.
// An old key name of the spec's MovedKeys is refused first, naming its new path.
// A unit a retired key covers is admitted only when that key's category is CategoryMachine;
// its value shape is never checked.
// Every other unit path must exist in the template and match its shape.
// The longest category entry covering it must be CategoryMachine.
// A path under a per-name map exists when the template holds it.
// Otherwise, whatever the name, some template entry of that map holds the rest of it.
// A path found through an entry is judged against that entry;
// a name under a map holding no template entry is judged as a scalar.
// A failure is marked [ErrInvalid], names the key and a way forward; an empty or comment-only document passes.
func ValidateMachine(spec Spec, doc []byte) error {
	paths, err := yamlengine.LeafPaths(doc, spec.OpenMaps, spec.WholeEntries)
	if err != nil {
		return MarkInvalid(fmt.Errorf("%w%s", err, machineRemoval))
	}
	if len(paths) == 0 {
		return nil
	}
	oldKey, newPath, moved, err := MovedKeyIn(spec, doc)
	if err != nil {
		return MarkInvalid(fmt.Errorf("%w%s", err, machineRemoval))
	}
	if moved {
		return MarkInvalid(movedKeyError(spec.Name, oldKey, newPath, machineMoveWayForward(spec, oldKey, newPath)))
	}
	var docNode, templateNode yaml.Node
	if err := yaml.Unmarshal(doc, &docNode); err != nil {
		return MarkInvalid(fmt.Errorf("%w%s", err, machineRemoval))
	}
	if err := yaml.Unmarshal(spec.Template, &templateNode); err != nil {
		return fmt.Errorf("%s config template: %w", spec.Name, err)
	}

	for _, path := range paths {
		name := KeyName(spec.Name, path)
		if _, retiredCategory, retired := retiredCovering(spec, path); retired {
			if retiredCategory != CategoryMachine {
				return MarkInvalid(fmt.Errorf("key %q is retired and cannot be set in a machine override%s", name, machineRemoval))
			}
			continue
		}
		templateValue := templateValueAt(spec, &templateNode, path)
		if templateValue == nil {
			return MarkInvalid(fmt.Errorf("key %q is not in the %s template%s", name, spec.Name, machineRemoval))
		}
		docIsMapping := nodeAt(&docNode, path).Kind == yaml.MappingNode
		if docIsMapping != (templateValue.Kind == yaml.MappingNode) {
			return MarkInvalid(fmt.Errorf("key %q: the %s template holds a different shape%s", name, spec.Name, machineRemoval))
		}
		category, covered := CoveringCategory(spec, path)
		switch {
		case !covered:
			return MarkInvalid(fmt.Errorf("key %q is not classified for a machine override%s", name, machineRemoval))
		case category == CategoryNone:
			return MarkInvalid(fmt.Errorf("key %q is not a machine key; way forward: remove it from the machine override and set it in the hub file through \"lym config %s\" from the prime, or in the local override through \"lym config %s --layer local\"", name, spec.Name, spec.Name))
		case category != CategoryMachine:
			return MarkInvalid(fmt.Errorf("key %q is %s and cannot be set in a machine override; way forward: remove it from the machine override and set it in the hub file through \"lym config %s\" from the prime", name, category, spec.Name))
		}
	}
	return nil
}

// scalarEntry is the node a name under a per-name map with no template entry is judged against:
// such a map holds scalars, as a set writes them.
var scalarEntry = &yaml.Node{Kind: yaml.ScalarNode}

// templateValueAt returns the template node a unit path is judged against.
// That is the node at path when the template holds it.
// For a path P.<name> or P.<name>.<rest> that the template lacks under a per-name map P:
// the first template entry at P is used for P.<name>;
// for P.<name>.<rest>, the node at <rest> in the first entry holding it is used.
// P.<name> under a P holding no template entry is judged as a scalar.
// It returns nil when neither holds the path.
func templateValueAt(spec Spec, template *yaml.Node, path string) *yaml.Node {
	if node := nodeAt(template, path); node != nil {
		return node
	}
	for _, perName := range spec.PerNameMaps {
		under, found := strings.CutPrefix(path, perName+".")
		if !found {
			continue
		}
		entries := nodeAt(template, perName)
		if entries == nil || entries.Kind != yaml.MappingNode {
			continue
		}
		_, rest, _ := strings.Cut(under, ".")
		if rest == "" && len(entries.Content) == 0 {
			return scalarEntry
		}
		for i := 1; i < len(entries.Content); i += 2 {
			if rest == "" {
				return entries.Content[i]
			}
			if node := nodeAt(entries.Content[i], rest); node != nil {
				return node
			}
		}
	}
	return nil
}

// nodeAt returns the value node of the mapping key at the dotted path in a parsed document.
// It returns nil when a step is absent or not a mapping.
func nodeAt(doc *yaml.Node, path string) *yaml.Node {
	node := doc
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		node = node.Content[0]
	}
	for _, key := range strings.Split(path, ".") {
		if node.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				next = node.Content[i+1]
				break
			}
		}
		if next == nil {
			return nil
		}
		node = next
	}
	return node
}

// LayerDoc is one present layer file: its layer, its path and its bytes, in the module's present shape.
type LayerDoc struct {
	Layer Layer
	Path  string
	Bytes []byte
}

// Layers returns the present file layers in stack order, base first:
// default, worktree, machine, local.
// Each file is parsed.
// A default or worktree file of an older shape is read as the spec's Upgrade rewrites it.
// A worktree file above a default file is checked by [ValidateWorktree].
// The machine file is checked by [ValidateMachine] and the local one by [ValidateLocal];
// a failure is marked [ErrInvalid] and names the file.
// An absent file is skipped, and an empty or comment-only machine or local file is dropped.
func Layers(dirs Dirs, spec Spec) ([]LayerDoc, error) {
	return readLayers(dirs, spec, true)
}

// readLayers reads the present file layers in stack order, base first.
// With anchorLayers false the worktree and local layers are skipped.
// That is the case for an anchor with no _lym/ beside a told board dir.
// The machine layer is judged on dirs alone.
func readLayers(dirs Dirs, spec Spec, anchorLayers bool) ([]LayerDoc, error) {
	var docs []LayerDoc
	var defaultBytes []byte
	for _, layer := range []Layer{LayerDefault, LayerWorktree, LayerMachine, LayerLocal} {
		if !anchorLayers && (layer == LayerWorktree || layer == LayerLocal) {
			continue
		}
		path, applies := LayerFile(dirs, spec, layer)
		if !applies {
			continue
		}
		data, err := readLayer(dirs, spec.Name, layer, path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read config file %s: %w", path, err)
		}
		if spec.Upgrade != nil && (layer == LayerDefault || layer == LayerWorktree) {
			if data, _, err = spec.Upgrade(data); err != nil {
				return nil, MarkInvalid(fmt.Errorf("config file %s: %w", path, err))
			}
		}
		units, err := yamlengine.LeafPaths(data, spec.OpenMaps, spec.WholeEntries)
		if err != nil {
			return nil, MarkInvalid(fmt.Errorf("config file %s: %w", path, err))
		}
		switch layer {
		case LayerDefault:
			defaultBytes = data
		case LayerWorktree:
			if dirs.Board != "" {
				if err := ValidateWorktree(spec, data); err != nil {
					return nil, MarkInvalid(fmt.Errorf("worktree config file %s: %w", path, err))
				}
			}
			// Only the base picks a layer:
			// a hub worktree file holding another value than the base's would change the template the base is judged against.
			if dirs.Board != "" && spec.Overlay.Selector != "" {
				other, err := worktreeSelectorOther(spec, data, defaultBytes)
				if err != nil {
					return nil, err
				}
				if other {
					return nil, selectorRefusal(dirs, spec, path, true)
				}
			}
		case LayerMachine:
			if len(units) == 0 {
				continue
			}
			if err := ValidateMachine(spec, data); err != nil {
				return nil, MarkInvalid(fmt.Errorf("machine config file %s: %w", path, err))
			}
		case LayerLocal:
			if len(units) == 0 {
				continue
			}
			if err := ValidateLocal(spec, data); err != nil {
				return nil, MarkInvalid(fmt.Errorf("local config file %s: %w", path, err))
			}
		}
		docs = append(docs, LayerDoc{Layer: layer, Path: path, Bytes: data})
	}
	return docs, nil
}

// readLayer returns the bytes of a module's layer: from the local layer dirs hold in memory, else from the file at path.
// An absent layer is an error matching fs.ErrNotExist.
func readLayer(dirs Dirs, module string, layer Layer, path string) ([]byte, error) {
	if layer != LayerLocal || dirs.Local == nil {
		return os.ReadFile(path)
	}
	document, held := (*dirs.Local)[module]
	if !held {
		return nil, os.ErrNotExist
	}
	return document, nil
}

// Stack is one module's stacked layers.
// Doc is the present file layers merged unexpanded in stack order, with no template key filled.
// Layers are the layers Doc was merged from.
// Origins maps each top-level key Doc holds to the highest layer holding it.
type Stack struct {
	Doc     []byte
	Layers  []LayerDoc
	Origins map[string]LayerDoc
}

// StackLayers returns the module's stack under dirs.
// No present layer yields an empty Doc.
func StackLayers(dirs Dirs, spec Spec) (Stack, error) {
	return stackLayers(dirs, spec, true)
}

// TopLevelValue returns the value of the top-level key that the highest present file layer under dirs sets.
// The value is as yaml.v3 decodes it, returned with that layer's file path.
// set is false when no present file layer sets the key.
// The template is never read, so a caller reads what one place's own files set by telling only that place's dir.
func TopLevelValue(dirs Dirs, spec Spec, key string) (value any, path string, set bool, err error) {
	layers, err := Layers(dirs, spec)
	if err != nil {
		return nil, "", false, err
	}
	for i := len(layers) - 1; i >= 0; i-- {
		var document map[string]any
		if err := yaml.Unmarshal(layers[i].Bytes, &document); err != nil {
			return nil, "", false, MarkInvalid(fmt.Errorf("config file %s: %w", layers[i].Path, err))
		}
		if value, set := document[key]; set {
			return value, layers[i].Path, true, nil
		}
	}
	return nil, "", false, nil
}

// stackLayers returns the module's stack under dirs; anchorLayers false leaves out the worktree and local layers.
func stackLayers(dirs Dirs, spec Spec, anchorLayers bool) (Stack, error) {
	layers, err := readLayers(dirs, spec, anchorLayers)
	if err != nil {
		return Stack{}, err
	}
	stack := Stack{Doc: []byte{}, Layers: layers, Origins: map[string]LayerDoc{}}
	for _, layer := range layers {
		stack.Doc, err = yamlengine.Merge(stack.Doc, layer.Bytes, spec.OpenMaps, spec.WholeEntries)
		if err != nil {
			return Stack{}, MarkInvalid(fmt.Errorf("config file %s: %w", layer.Path, err))
		}
		var parsed yaml.Node
		if err := yaml.Unmarshal(layer.Bytes, &parsed); err != nil {
			return Stack{}, MarkInvalid(fmt.Errorf("config file %s: %w", layer.Path, err))
		}
		for _, key := range topLevelKeys(&parsed) {
			stack.Origins[key] = layer
		}
	}
	return stack, nil
}

// Provenance returns the module's resolved configuration with each unit's line comment naming the layer it came from:
// the highest layer whose document holds the unit, or the template layer when none does.
// The template layer is labelled template:<value> when the overlay document the base picks holds the unit.
// There the names of a list are joined by commas.
func Provenance(dirs Dirs, spec Spec) ([]byte, error) {
	resolved, err := Load(dirs, spec)
	if err != nil {
		return nil, err
	}
	anchorLayers := true
	if dirs.Board != "" && dirs.Anchor != "" {
		if _, err := FindBaseDir(dirs.Anchor); err != nil {
			anchorLayers = false
		}
	}
	layers, err := readLayers(dirs, spec, anchorLayers)
	if err != nil {
		return nil, err
	}
	held := make(map[Layer]map[string]bool, len(layers))
	for _, doc := range layers {
		paths, err := yamlengine.LeafPaths(doc.Bytes, spec.OpenMaps, spec.WholeEntries)
		if err != nil {
			return nil, MarkInvalid(fmt.Errorf("config file %s: %w", doc.Path, err))
		}
		held[doc.Layer] = make(map[string]bool, len(paths))
		for _, path := range paths {
			held[doc.Layer][path] = true
		}
	}
	units, err := yamlengine.LeafPaths(resolved, spec.OpenMaps, spec.WholeEntries)
	if err != nil {
		return nil, err
	}
	picked, _, err := selectorValue(spec, baseDocument(dirs, spec, layers))
	if err != nil {
		return nil, err
	}
	// The load above refused a name with no overlay document.
	overlayPaths, err := yamlengine.LeafPaths(overlayDocument(spec, picked), spec.OpenMaps, spec.WholeEntries)
	if err != nil {
		return nil, MarkInvalid(fmt.Errorf("%s config: %s %q layer: %w", spec.Name, spec.Overlay.Selector, picked, err))
	}
	overlayUnits := make(map[string]bool, len(overlayPaths))
	for _, path := range overlayPaths {
		overlayUnits[path] = true
	}
	notes := make(map[string]string, len(units))
	for _, unit := range units {
		origin := string(LayerTemplate)
		if overlayUnits[unit] {
			origin = string(LayerTemplate) + ":" + picked.String()
		}
		for _, doc := range layers {
			if held[doc.Layer][unit] {
				origin = string(doc.Layer)
			}
		}
		notes[unit] = origin
	}
	return yamlengine.AnnotateLeaves(resolved, notes, spec.OpenMaps, spec.WholeEntries)
}

// topLevelKeys returns the keys of a parsed document's root mapping.
func topLevelKeys(doc *yaml.Node) []string {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	root := doc.Content[0]
	keys := make([]string, 0, len(root.Content)/2)
	for i := 0; i+1 < len(root.Content); i += 2 {
		keys = append(keys, root.Content[i].Value)
	}
	return keys
}

// KeyAtLine returns the dotted path of the deepest mapping key whose entry spans line in a resolved document.
// It returns "" when no entry spans line.
// An entry spans from its key's line up to the next key's line.
// A mapping written in flow style is a value, so its keys are not part of the path.
func KeyAtLine(contents []byte, line int) string {
	var root yaml.Node
	if err := yaml.Unmarshal(contents, &root); err != nil || len(root.Content) == 0 {
		return ""
	}
	var path []string
	for mapping := root.Content[0]; mapping != nil; {
		var key, value *yaml.Node
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if mapping.Content[i].Line <= line {
				key, value = mapping.Content[i], mapping.Content[i+1]
			}
		}
		mapping = nil
		if key == nil {
			break
		}
		path = append(path, key.Value)
		if value.Kind == yaml.MappingNode && value.Style&yaml.FlowStyle == 0 {
			mapping = value
		}
	}
	return strings.Join(path, ".")
}

// NestPaths turns a map of dotted paths to values into the nested object the paths name.
// Two paths sharing an area share one mapping.
func NestPaths(values map[string]any) map[string]any {
	nested := map[string]any{}
	for path, value := range values {
		areas := strings.Split(path, ".")
		mapping := nested
		for _, area := range areas[:len(areas)-1] {
			inner, ok := mapping[area].(map[string]any)
			if !ok {
				inner = map[string]any{}
				mapping[area] = inner
			}
			mapping = inner
		}
		mapping[areas[len(areas)-1]] = value
	}
	return nested
}
