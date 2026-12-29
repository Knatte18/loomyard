// set.go implements the non-interactive `lym config <module> --set key=value` and `--unset key` write paths.
// Each write replaces one layer's file whole through a rename, so a reader never sees it part-written.

package configengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// layerPath returns the file of layer under dirs and the dir whose _lym/ must exist for it.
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
// Only the keys set are written, so a key the file lacks stays absent.
// A default or worktree file of an older shape is written in the present one, as the spec's Upgrade rewrites it.
// A write to the local, machine or worktree layer is checked against that layer's rule.
// A refused write writes nothing.
// A spec with an overlay is judged against its effective template:
// the one the written base document picks, or for a layer above the base the one the base file picks.
// A spec with JSONEntries writes a pair with an undotted key as one whole top-level entry on every layer,
// and a pair with a dotted key as the one value below an entry that the key names;
// an absent base layer is scaffolded from the template first.
// A spec with an EntryType writes the same two kinds of pair, a whole entry being a YAML flow mapping.
// It takes only keys the type holds.
// There a dotted key into a missing entry starts from the one in the layers below or in the spec's FallbackEntries.
// A document that newly fails the spec's CheckEntries is refused.
func Set(dirs Dirs, spec Spec, layer Layer, pairs []yamlengine.KV) error {
	path, owner, err := layerPath(dirs, spec, layer)
	if err != nil {
		return err
	}
	if _, err := FindBaseDir(owner); err != nil {
		return err
	}
	if err := refuseMovedPairs(spec, layer, pairs); err != nil {
		return err
	}
	existing, err := readLayerFile(path)
	if err != nil {
		return err
	}
	effective, err := writeTemplate(dirs, spec, layer, existing, pairs)
	if err != nil {
		return err
	}
	spec.Template = effective

	if spec.JSONEntries {
		return setEntries(spec, layer, path, layer == BaseLayer(dirs, spec), func(existing []byte) ([]byte, error) {
			return yamlengine.SetEntries(existing, pairs)
		})
	}
	if spec.EntryType != nil {
		return setEntries(spec, layer, path, layer == BaseLayer(dirs, spec), func(existing []byte) ([]byte, error) {
			return mergeTypedEntries(dirs, spec, layer, path, existing, pairs)
		})
	}
	merged, err := mergeSparse(dirs, spec, layer, path, existing, pairs)
	if err != nil {
		return err
	}
	return writeLayerFile(path, merged)
}

// UnsetAndSet removes keys from the layer's file of spec under dirs and writes pairs into it, in one write of the file.
// Each key is removed as Unset removes it and each pair written as Set writes it, after the removals.
// Either list may be empty, but not both, and a refused call writes nothing.
// The spec must have neither JSONEntries nor an EntryType.
func UnsetAndSet(dirs Dirs, spec Spec, layer Layer, keys []string, pairs []yamlengine.KV) error {
	path, owner, err := layerPath(dirs, spec, layer)
	if err != nil {
		return err
	}
	if _, err := FindBaseDir(owner); err != nil {
		return err
	}
	if err := refuseMovedPairs(spec, layer, pairs); err != nil {
		return err
	}
	var document []byte
	if len(keys) > 0 {
		document, err = documentWithoutKeys(dirs, spec, layer, path, keys)
	} else {
		document, err = readLayerFile(path)
	}
	if err != nil {
		return err
	}
	if len(pairs) > 0 {
		if spec.Template, err = writeTemplate(dirs, spec, layer, document, pairs); err != nil {
			return err
		}
		if document, err = mergeSparse(dirs, spec, layer, path, document, pairs); err != nil {
			return err
		}
	}
	return writeLayerFile(path, document)
}

// refuseMovedPairs returns a refusal for the first pair whose key spec has moved.
// A pair that writes a whole area under its old name, as a flow mapping, is no refusal.
func refuseMovedPairs(spec Spec, layer Layer, pairs []yamlengine.KV) error {
	for _, pair := range pairs {
		newPath, moved := spec.MovedKeys[pair.Key]
		setsNewArea := strings.HasPrefix(newPath, pair.Key+".") && strings.HasPrefix(strings.TrimSpace(pair.Value), "{")
		if moved && !setsNewArea {
			return movedKeyError(spec.Name, pair.Key, newPath, fmt.Sprintf(`run "lym config %s --layer %s --set %s=%s"`, spec.Name, layer, newPath, pair.Value))
		}
		if newName, movedAway := MovedAwayName(spec, pair.Key); movedAway {
			newModule, newPath := splitFullName(newName)
			return movedAwayError(spec.Name, pair.Key, newName, fmt.Sprintf(`run "lym config %s --layer %s --set %s=%s"`, newModule, layer, newPath, pair.Value))
		}
	}
	return nil
}

// readLayerFile returns the content of the layer file at path, nil when it is absent.
func readLayerFile(path string) ([]byte, error) {
	existing, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return existing, err
}

// writeLayerFile replaces the layer file at path with document, creating its directory when absent.
func writeLayerFile(path string, document []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	return fsx.AtomicWriteBytes(path, document)
}

// Unset removes each dotted key from the layer's file of spec under dirs, with no editor,
// so the key's value resolves from the layers below and the template.
// It removes a key the template lacks as it removes any other.
// That includes a retired key and an old name of the spec's MovedKeys.
// A mapping the removal leaves empty is removed with its key.
// An entry of one of the spec's ListMaps is the exception: it stays as an empty mapping.
// A file left with no key holds a comment line, never zero bytes.
// A default or worktree file of an older shape is written in the present one when a key exists only there.
func Unset(dirs Dirs, spec Spec, layer Layer, keys []string) error {
	path, owner, err := layerPath(dirs, spec, layer)
	if err != nil {
		return err
	}
	if _, err := FindBaseDir(owner); err != nil {
		return err
	}
	removed, err := documentWithoutKeys(dirs, spec, layer, path, keys)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteBytes(path, removed)
}

// documentWithoutKeys returns the document of the layer file at path with each dotted key of keys removed.
// The file must exist and hold the keys.
func documentWithoutKeys(dirs Dirs, spec Spec, layer Layer, path string, keys []string) ([]byte, error) {
	existing, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%s does not exist, so it holds no key to remove; way forward: \"lym config %s --resolved\" names the layer holding each value", path, spec.Name)
	}
	if err != nil {
		return nil, err
	}
	removed, err := yamlengine.RemoveKeys(existing, keys, spec.ListMaps)
	if err != nil && spec.Upgrade != nil && (layer == LayerDefault || layer == LayerWorktree) {
		upgraded, _, upgradeErr := spec.Upgrade(existing)
		if upgradeErr != nil {
			return nil, upgradeErr
		}
		if fromUpgraded, retryErr := yamlengine.RemoveKeys(upgraded, keysLeftByUpgrade(existing, upgraded, keys), spec.ListMaps); retryErr == nil {
			removed, err = fromUpgraded, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w; way forward: \"lym config %s --resolved\" names the layer holding each value", path, err, spec.Name)
	}
	if len(removed) == 0 {
		// A zero-length layer file is indistinguishable from one being written, so a comment keeps it non-empty.
		removed = []byte(emptyLayerComment)
		if layer == BaseLayer(dirs, spec) && sparseBase(dirs, spec) {
			removed = []byte(SparseBaseHeader)
		}
	}
	return removed, nil
}

// keysLeftByUpgrade returns keys without those that existing holds and upgraded no longer does.
func keysLeftByUpgrade(existing, upgraded []byte, keys []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool {
		_, notInExisting := yamlengine.RemoveKeys(existing, []string{key}, nil)
		_, notInUpgraded := yamlengine.RemoveKeys(upgraded, []string{key}, nil)
		return notInExisting == nil && notInUpgraded != nil
	})
}

// mergeTypedEntries returns existing, the document of the layer file at path, with pairs set in its typed entries.
// It refuses a result that fails the spec's CheckEntries with a fault existing did not have.
func mergeTypedEntries(dirs Dirs, spec Spec, layer Layer, path string, existing []byte, pairs []yamlengine.KV) ([]byte, error) {
	below, err := entriesBelow(dirs, spec, layer)
	if err != nil {
		return nil, err
	}
	merged, err := yamlengine.SetTypedEntries(existing, below, pairs, yamlengine.ShapeOf(spec.EntryType))
	if err != nil {
		return nil, err
	}
	before := spec.CheckEntries(existing, path)
	if after := spec.CheckEntries(merged, path); AddsFault(before, after) {
		return nil, fmt.Errorf("the %s config would not load after this write: %w; way forward: correct what the error names, and give a new entry every key it needs in one call, each with its own --set <entry>.<key>=<value>", spec.Name, after)
	}
	return merged, nil
}

// AddsFault reports whether after names a fault that before does not.
// Both are one check's error, before from ahead of a write and after from behind it.
// Each line of an error's text is one fault, and a nil error names none.
// When both errors hold a YAML decode error inside the same surrounding text, the faults are that error's entries.
func AddsFault(before, after error) bool {
	if after == nil {
		return false
	}
	if before == nil {
		return true
	}
	var decodeBefore, decodeAfter *yaml.TypeError
	if errors.As(before, &decodeBefore) && errors.As(after, &decodeAfter) &&
		textAround(before, decodeBefore) == textAround(after, decodeAfter) {
		return holdsNew(decodeBefore.Errors, decodeAfter.Errors)
	}
	return holdsNew(strings.Split(before.Error(), "\n"), strings.Split(after.Error(), "\n"))
}

// textAround returns the text of err with the text of the decode error it holds removed.
func textAround(err error, decode *yaml.TypeError) string {
	return strings.Replace(err.Error(), decode.Error(), "", 1)
}

// holdsNew reports whether after has a fault that before lacks.
func holdsNew(before, after []string) bool {
	return slices.ContainsFunc(after, func(fault string) bool {
		return !slices.Contains(before, fault)
	})
}

// entriesBelow returns the present files of the layers below layer merged over the spec's FallbackEntries, unexpanded.
func entriesBelow(dirs Dirs, spec Spec, layer Layer) ([]byte, error) {
	below := spec.FallbackEntries
	for _, lower := range []Layer{LayerDefault, LayerWorktree, LayerMachine} {
		if lower == layer {
			break
		}
		path, applies := LayerFile(dirs, spec, lower)
		if !applies {
			continue
		}
		document, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if below, err = yamlengine.Merge(below, document, spec.OpenMaps, spec.WholeEntries); err != nil {
			return nil, MarkInvalid(fmt.Errorf("config file %s: %w", path, err))
		}
	}
	return below, nil
}

// setEntries writes the document merge makes of the layer file at path back to it.
// An absent base file starts from the template and any other absent file from nothing;
// the write is checked against its layer's rule first, and a refused write leaves the file as it was.
func setEntries(spec Spec, layer Layer, path string, base bool, merge func(existing []byte) ([]byte, error)) error {
	existing, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err) && base:
		existing = spec.Template
	case err != nil && !os.IsNotExist(err):
		return err
	}
	merged, err := merge(existing)
	if err != nil {
		return err
	}
	if err := validateOverride(spec, layer, merged); err != nil {
		return err
	}
	return writeLayerFile(path, merged)
}

// validateOverride checks doc against the rule of layer.
// The machine layer takes the machine rule, the local layer the local rule and the worktree layer the worktree rule;
// any other layer takes none.
func validateOverride(spec Spec, layer Layer, doc []byte) error {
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
// existing is the document of the layer's file, nil for an absent one.
// A base-layer write is judged against the template its own document picks:
// the selector's value is the last pair setting it, else the one the file holds.
// A write to any layer above the base is judged against the template the base layer picks.
func writeTemplate(dirs Dirs, spec Spec, layer Layer, existing []byte, pairs []yamlengine.KV) ([]byte, error) {
	if spec.Overlay.Selector == "" {
		return spec.Template, nil
	}
	if layer != BaseLayer(dirs, spec) {
		return TemplateUnder(dirs, spec)
	}
	for i := len(pairs) - 1; i >= 0; i-- {
		if pairs[i].Key == spec.Overlay.Selector {
			picked, err := selectionOfPair(spec, pairs[i].Value)
			if err != nil {
				return nil, err
			}
			return overlayTemplate(spec, picked, dirs.Board != "")
		}
	}
	return EffectiveTemplate(spec, existing, dirs.Board != "")
}

// mergeSparse returns existing, the document of the sparse layer file at path, with pairs written into it.
// It refuses a result that fails the layer's rule.
// It also refuses a hub's worktree-layer result whose overlay selector has a value other than the default file's.
func mergeSparse(dirs Dirs, spec Spec, layer Layer, path string, existing []byte, pairs []yamlengine.KV) ([]byte, error) {
	if spec.Upgrade != nil && (layer == LayerDefault || layer == LayerWorktree) {
		var err error
		if existing, _, err = spec.Upgrade(existing); err != nil {
			return nil, err
		}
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
	if err := validateOverride(spec, layer, result.Merged); err != nil {
		return nil, err
	}
	return result.Merged, nil
}
