// overlay.go composes a module's effective template from the overlay that its base-layer selector picks.
// It also refuses a selector value held by a file other than the base layer's.
// A document is judged against the effective template, never the bare spec template.

package configengine

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// Overlay describes a module's optional template overlay.
// Selector names the top-level template key whose value in the base layer picks the overlay.
// Documents maps each name the selector may hold to its overlay document.
// The zero Overlay means the module has none.
type Overlay struct {
	Selector  string
	Documents map[string][]byte
	// Compose returns the one overlay document of a selector that lists names, each a key of Documents, each once.
	// Nil means the selector holds one name alone and no list.
	// A module that sets it also declares the selector an open map, so a set may write a list there.
	Compose func(names []string) []byte
}

// selection is what a selector's value picks: the overlay names in order, and whether they were written as a list.
// The zero selection picks none.
type selection struct {
	names []string
	list  bool
}

// equal reports whether s and other pick the same names in the same form.
func (s selection) equal(other selection) bool {
	return s.list == other.list && slices.Equal(s.names, other.names)
}

// String returns the picked names joined by commas.
func (s selection) String() string {
	return strings.Join(s.names, ",")
}

// EffectiveTemplate returns the template a document is judged against:
// the spec's template with the overlay document picked by the selector in base laid over it.
// base is the base layer's document, nil when absent.
// hub says whether the module is read inside a hub, which only picks the way forward of a refusal.
// A selector value that names an unknown overlay is an [ErrInvalid] error naming a way forward.
// So is a value of a shape the spec does not take.
func EffectiveTemplate(spec Spec, base []byte, hub bool) ([]byte, error) {
	picked, _, err := selectorValue(spec, base)
	if err != nil {
		return nil, MarkInvalid(fmt.Errorf("%w; way forward: %s", err, selectorWayForward(spec, hub)))
	}
	return overlayTemplate(spec, picked, hub)
}

// TemplateUnder returns the effective template picked by the base layer's file under dirs, an absent file picking none.
// It gives the template to judge a file above the base against, with no need to read a layer file first.
func TemplateUnder(dirs Dirs, spec Spec) ([]byte, error) {
	path, applies := LayerFile(dirs, spec, BaseLayer(dirs, spec))
	if !applies {
		return spec.Template, nil
	}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read config file %s: %w", path, err)
	}
	return EffectiveTemplate(spec, data, dirs.Board != "")
}

// overlayTemplate composes the effective template for a selection.
// An empty selection or a spec with no overlay returns the template unchanged;
// otherwise the selection's document is merged over the template under the spec's open maps,
// so an overlay name under a per-name map replaces or adds one entry whole.
func overlayTemplate(spec Spec, picked selection, hub bool) ([]byte, error) {
	if len(picked.names) == 0 || len(spec.Overlay.Documents) == 0 {
		return spec.Template, nil
	}
	for _, name := range picked.names {
		if _, ok := spec.Overlay.Documents[name]; !ok {
			shipped := make([]string, 0, len(spec.Overlay.Documents))
			for name := range spec.Overlay.Documents {
				shipped = append(shipped, name)
			}
			sort.Strings(shipped)
			return nil, MarkInvalid(fmt.Errorf("%s %q names no shipped layer (shipped: %s); way forward: %s", KeyName(spec.Name, spec.Overlay.Selector), name, strings.Join(shipped, ", "), selectorWayForward(spec, hub)))
		}
	}
	merged, err := yamlengine.Merge(spec.Template, overlayDocument(spec, picked), spec.OpenMaps, spec.WholeEntries)
	if err != nil {
		return nil, MarkInvalid(fmt.Errorf("%s %q layer: %w", KeyName(spec.Name, spec.Overlay.Selector), picked, err))
	}
	return merged, nil
}

// overlayDocument returns the overlay document of picked, whose names all have one, and nil when picked is empty.
func overlayDocument(spec Spec, picked selection) []byte {
	switch {
	case len(picked.names) == 0:
		return nil
	case picked.list:
		return spec.Overlay.Compose(picked.names)
	default:
		return spec.Overlay.Documents[picked.names[0]]
	}
}

// selectorWayForward returns the way forward of a refusal of a base-layer selector value.
func selectorWayForward(spec Spec, hub bool) string {
	if hub {
		return fmt.Sprintf("run \"lym config %s --layer default --set %s=<name>\" from the hub's prime worktree%s", spec.Name, spec.Overlay.Selector, boardDirWayForwardClause)
	}
	return fmt.Sprintf("set %s to a shipped name with \"lym config %s\", which opens the file in an editor", KeyName(spec.Name, spec.Overlay.Selector), spec.Name)
}

// selectorValue reads the selector's top-level value from doc.
// held reports whether the key is present; an absent key or an empty value picks none.
// A value of a shape the spec does not take is an [ErrInvalid] error naming the key, with no way forward.
func selectorValue(spec Spec, doc []byte) (picked selection, held bool, err error) {
	selector := spec.Overlay.Selector
	if selector == "" {
		return selection{}, false, nil
	}
	var parsed yaml.Node
	if err := yaml.Unmarshal(doc, &parsed); err != nil {
		return selection{}, false, MarkInvalid(err)
	}
	node := yamlengine.FindValueNode(&parsed, selector)
	if node == nil {
		return selection{}, false, nil
	}
	picked, err = selectionOf(spec, node)
	return picked, true, err
}

// selectionOf returns the selection node spells: a scalar, or a list of scalars where the spec composes one.
// A repeated name counts once.
// Any other node is an [ErrInvalid] error naming the selector, with no way forward.
func selectionOf(spec Spec, node *yaml.Node) (selection, error) {
	switch {
	case node.Kind == yaml.ScalarNode && (node.Tag == "!!null" || node.Value == ""):
		return selection{}, nil
	case node.Kind == yaml.ScalarNode:
		return selection{names: []string{node.Value}}, nil
	case spec.Overlay.Compose == nil:
		return selection{}, MarkInvalid(fmt.Errorf("%s config: %s must be one layer name", spec.Name, spec.Overlay.Selector))
	}
	refusal := MarkInvalid(fmt.Errorf("%s config: %s must be one layer name or a list of layer names", spec.Name, spec.Overlay.Selector))
	if node.Kind != yaml.SequenceNode {
		return selection{}, refusal
	}
	var names []string
	for _, entry := range node.Content {
		if entry.Kind != yaml.ScalarNode {
			return selection{}, refusal
		}
		if !slices.Contains(names, entry.Value) {
			names = append(names, entry.Value)
		}
	}
	return selection{names: names, list: len(names) > 0}, nil
}

// selectionOfPair returns the selection value picks once a set has written it at the selector.
func selectionOfPair(spec Spec, value string) (selection, error) {
	if spec.Overlay.Compose == nil || !strings.HasPrefix(strings.TrimSpace(value), "[") {
		return selectionOf(spec, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
	var parsed yaml.Node
	if err := yaml.Unmarshal([]byte(value), &parsed); err != nil {
		return selection{}, MarkInvalid(fmt.Errorf("%s config: the value of %s is no YAML list: %w", spec.Name, spec.Overlay.Selector, err))
	}
	return selectionOf(spec, parsed.Content[0])
}

// selectorRefusal returns the refusal of a worktree file of a hub holding a selector value other than the base's.
// heldBefore says the file held the selector before the write or edit being refused, so its line must be deleted first.
func selectorRefusal(dirs Dirs, spec Spec, path string, heldBefore bool) error {
	basePath, _ := LayerFile(dirs, spec, BaseLayer(dirs, spec))
	selector := spec.Overlay.Selector
	var wayForward strings.Builder
	if heldBefore {
		fmt.Fprintf(&wayForward, "delete the %s line from %s in an editor, then ", KeyName(spec.Name, selector), path)
	}
	fmt.Fprintf(&wayForward, "set it in the base with \"lym config %s --layer default --set %s=<name>\" from the hub's prime worktree%s", spec.Name, selector, boardDirWayForwardClause)
	return MarkInvalid(fmt.Errorf("config file %s holds %s, which only the base file %s may hold; way forward: %s", path, KeyName(spec.Name, selector), basePath, wayForward.String()))
}

// baseDocument returns the bytes of the base layer among layers, nil when it is absent.
func baseDocument(dirs Dirs, spec Spec, layers []LayerDoc) []byte {
	for _, layer := range layers {
		if layer.Layer == BaseLayer(dirs, spec) {
			return layer.Bytes
		}
	}
	return nil
}

// worktreeSelectorOther reports whether a hub's worktree document holds the selector with a value other than the base's.
// A value of a shape the spec does not take counts as other.
func worktreeSelectorOther(spec Spec, worktree, base []byte) (other bool, err error) {
	picked, held, err := selectorValue(spec, worktree)
	if err != nil {
		return true, nil
	}
	if !held {
		return false, nil
	}
	basePicked, _, err := selectorValue(spec, base)
	if err != nil {
		return false, MarkInvalid(fmt.Errorf("%w; way forward: %s", err, selectorWayForward(spec, true)))
	}
	return !picked.equal(basePicked), nil
}
