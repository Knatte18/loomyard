// set.go implements the non-interactive `lym config <module> --set key=value` and `--unset key` write paths.
// Each writes one layer's file with a single mutation, without opening an editor or looping on validation.
// A standalone or seed-only base is scaffolded from the template when absent,
// and a freshly scaffolded file is removed when the write fails.
// Each write replaces the file whole through a rename, so a reader never sees it part-written.
// A hub's base and every layer above it are sparse and hold only the keys set.
// A local write is checked against the local rule, and a machine write against the machine rule.
// A hub worktree write is checked against the worktree rule.
// Each check runs before anything is written.
// An overlay module's base scaffold holds empty per-name maps,
// and a hub worktree write that picks a layer the base does not pick is refused.

package configengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// layerPath returns the file of layer under dirs and the dir whose _lym/ must exist for it.
// A layer that does not apply under dirs is an error.
func layerPath(dirs Dirs, spec Spec, layer Layer) (path, owner string, err error) {
	path, applies := LayerFile(dirs, spec, layer)
	if !applies {
		return "", "", fmt.Errorf("the %s layer of the %s config does not apply here", layer, spec.Name)
	}
	owner = dirs.Anchor
	if layer == LayerDefault || layer == LayerMachine {
		owner = dirs.Board
	}
	return path, owner, nil
}

// Set writes pairs into the layer's file of spec under dirs.
// It never opens an editor and never loops on validation failure.
// A standalone or seed-only base layer is scaffolded from the template when absent,
// and a freshly scaffolded file is removed when the write fails.
// A hub's base layer and every layer above the base are sparse:
// only the keys set are written, and nothing is scaffolded.
// A local-layer write is checked against the local rule, and a machine-layer write against the machine rule.
// A worktree-layer write above a hub's default file is checked against the worktree rule.
// A refused write writes nothing.
// A pair whose key is an old name of the spec's MovedKeys is refused, naming the set of the new path.
// An old name that is also the area its new path lies under is not refused as moved when its value is a flow mapping;
// the template judges that pair as any other pair naming the area.
// A pair whose key is a MovedAway key or lies under one is refused too.
// Another module's move table took that key out of the module.
// The refusal names the set of the new full name in its module.
// A spec with an overlay is judged against its effective template:
// the one the written base document picks, or for a layer above the base the one the base file picks.
// An unknown selector value fails before anything is written,
// and a hub worktree write that leaves the selector with a value other than the default file's is refused.
// A spec with JSONEntries writes a pair with an undotted key as one whole top-level entry on every layer,
// and a pair with a dotted key as the one value below an entry that the key names;
// an absent base layer is scaffolded from the template first.
// Returns the sorted list of pre-existing keys not in the template that were preserved verbatim;
// nil on any error.
func Set(dirs Dirs, spec Spec, layer Layer, pairs []yamlengine.KV) ([]string, error) {
	path, owner, err := layerPath(dirs, spec, layer)
	if err != nil {
		return nil, err
	}
	if _, err := FindBaseDir(owner); err != nil {
		return nil, err
	}
	for _, pair := range pairs {
		newPath, moved := spec.MovedKeys[pair.Key]
		setsNewArea := strings.HasPrefix(newPath, pair.Key+".") && strings.HasPrefix(strings.TrimSpace(pair.Value), "{")
		if moved && !setsNewArea {
			return nil, movedKeyError(spec.Name, pair.Key, newPath, fmt.Sprintf(`run "lym config %s --layer %s --set %s=%s"`, spec.Name, layer, newPath, pair.Value))
		}
		if newName, movedAway := MovedAwayName(spec, pair.Key); movedAway {
			newModule, newPath := splitFullName(newName)
			return nil, movedAwayError(spec.Name, pair.Key, newName, fmt.Sprintf(`run "lym config %s --layer %s --set %s=%s"`, newModule, layer, newPath, pair.Value))
		}
	}
	effective, err := writeTemplate(dirs, spec, layer, path, pairs)
	if err != nil {
		return nil, err
	}
	spec.Template = effective

	if spec.JSONEntries {
		return nil, setEntries(spec, layer, path, layer == BaseLayer(dirs, spec), pairs)
	}
	if layer != BaseLayer(dirs, spec) || sparseBase(dirs, spec) {
		return setSparse(dirs, spec, layer, path, pairs)
	}

	scaffolded, err := scaffoldIfMissing(path, filepath.Dir(path), BaseScaffold(dirs, spec))
	if err != nil {
		return nil, err
	}
	removeIfScaffolded := func() {
		if scaffolded {
			_ = os.Remove(path)
		}
	}

	existingBytes, err := os.ReadFile(path)
	if err != nil {
		removeIfScaffolded()
		return nil, err
	}

	result, err := yamlengine.SetValues(spec.Template, existingBytes, pairs, spec.PerNameMaps, spec.OpenMapShapes, spec.OpenMaps...)
	if err != nil {
		removeIfScaffolded()
		return nil, err
	}

	if len(result.Unknown) > 0 {
		removeIfScaffolded()
		return nil, fmt.Errorf("unknown config key(s): %s (known: %s)", strings.Join(result.Unknown, ", "), strings.Join(result.Known, ", "))
	}

	if err := fsx.AtomicWriteBytes(path, result.Merged); err != nil {
		removeIfScaffolded()
		return nil, err
	}

	return result.Preserved, nil
}

// Unset removes each dotted key from the layer's file of spec under dirs, with no editor,
// so the key's value resolves from the layers below and the template.
// It removes a key the template lacks as it removes any other.
// That includes a retired key and an old name of the spec's MovedKeys.
// A mapping the removal leaves empty is removed with its key.
// A file left with no key holds a comment line, never zero bytes.
// An absent file, or a key the file does not hold, is an error naming the file, and nothing is written.
func Unset(dirs Dirs, spec Spec, layer Layer, keys []string) error {
	path, owner, err := layerPath(dirs, spec, layer)
	if err != nil {
		return err
	}
	if _, err := FindBaseDir(owner); err != nil {
		return err
	}
	existing, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fmt.Errorf("%s does not exist, so it holds no key to remove; way forward: \"lym config %s --resolved\" names the layer holding each value", path, spec.Name)
	}
	if err != nil {
		return err
	}
	removed, err := yamlengine.RemoveKeys(existing, keys)
	if err != nil {
		return fmt.Errorf("%s: %w; way forward: \"lym config %s --resolved\" names the layer holding each value", path, err, spec.Name)
	}
	if len(removed) == 0 {
		// A zero-length layer file is indistinguishable from one being written, so a comment keeps it non-empty.
		removed = []byte(emptyLayerComment)
		if layer == BaseLayer(dirs, spec) && sparseBase(dirs, spec) {
			removed = []byte(SparseBaseHeader)
		}
	}
	return fsx.AtomicWriteBytes(path, removed)
}

// setEntries writes each pair into the layer file at path:
// an undotted key as a whole top-level entry, a dotted key as the one value below an entry it names.
// An absent base file starts from the template and any other absent file from nothing;
// a write above the base is checked against its layer's rule first, and a refused write leaves the file as it was.
func setEntries(spec Spec, layer Layer, path string, base bool, pairs []yamlengine.KV) error {
	existing, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err) && base:
		existing = spec.Template
	case err != nil && !os.IsNotExist(err):
		return err
	}
	merged, err := yamlengine.SetEntries(existing, pairs)
	if err != nil {
		return err
	}
	if err := validateOverride(spec, layer, base, merged); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	return fsx.AtomicWriteBytes(path, merged)
}

// validateOverride checks doc against the rule of layer, and checks nothing when layer is the base.
// The machine layer takes the machine rule, the local layer the local rule and the worktree layer the worktree rule;
// any other layer takes none.
func validateOverride(spec Spec, layer Layer, base bool, doc []byte) error {
	if base {
		return nil
	}
	switch layer {
	case LayerMachine:
		return ValidateMachine(spec, doc)
	case LayerLocal:
		return ValidateLocal(spec, doc)
	case LayerWorktree:
		return ValidateWorktree(spec, doc)
	}
	return nil
}

// writeTemplate returns the effective template a write to layer is judged against.
// A base-layer write is judged against the template its own document picks:
// the selector's value is the last pair setting it, else the one the file holds.
// A write to any layer above the base is judged against the template the base layer picks.
func writeTemplate(dirs Dirs, spec Spec, layer Layer, path string, pairs []yamlengine.KV) ([]byte, error) {
	if spec.Overlay.Selector == "" {
		return spec.Template, nil
	}
	if layer != BaseLayer(dirs, spec) {
		return TemplateUnder(dirs, spec)
	}
	for i := len(pairs) - 1; i >= 0; i-- {
		if pairs[i].Key == spec.Overlay.Selector {
			return overlayTemplate(spec, pairs[i].Value, dirs.Board != "")
		}
	}
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return EffectiveTemplate(spec, existing, dirs.Board != "")
}

// setSparse writes pairs into the sparse layer file at path, creating it when absent.
// The merged document is checked against the layer's rule before it is written,
// so a refused write leaves the file as it was.
// A hub's worktree-layer write is refused if it leaves the overlay selector with a value other than the default file's.
func setSparse(dirs Dirs, spec Spec, layer Layer, path string, pairs []yamlengine.KV) ([]string, error) {
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	result, err := yamlengine.SetSparse(spec.Template, existing, pairs, spec.PerNameMaps, spec.OpenMapShapes, spec.OpenMaps...)
	if err != nil {
		return nil, err
	}
	if len(result.Unknown) > 0 {
		return nil, fmt.Errorf("unknown config key(s): %s (known: %s)", strings.Join(result.Unknown, ", "), strings.Join(result.Known, ", "))
	}
	if hubWorktreeGuardsSelector(dirs, spec, layer) {
		_, heldBefore, _ := selectorValue(spec, existing)
		if err := worktreeSelectorRefusal(dirs, spec, path, result.Merged, heldBefore); err != nil {
			return nil, err
		}
	}
	if err := validateOverride(spec, layer, layer == BaseLayer(dirs, spec), result.Merged); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create config directory: %w", err)
	}
	if err := fsx.AtomicWriteBytes(path, result.Merged); err != nil {
		return nil, err
	}
	return result.Preserved, nil
}
