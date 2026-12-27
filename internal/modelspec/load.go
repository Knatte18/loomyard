// load.go holds the models.yaml loader and its layered-load spec.
// The registry layers are optional, every entry is validated against the package's closed vocabularies,
// and the layers merge onto the built-in fallback set by whole-entry replacement.

package modelspec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

// ConfigSpec returns the layered-load spec for models.
// Each top-level key is one alias, carried whole through the stack.
// The template's aliases meet no category, so the local layer may hold them and any alias of its own.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:         "models",
		Template:     []byte(ConfigTemplate()),
		WholeEntries: true,
		EntryType:    Entry{},
		// A load resolves a name no file holds from the built-ins, not from the template.
		FallbackEntries: fallbackEntries(),
		CheckEntries:    checkEntries,
		SeedOnly:        true,
		Categories: map[string]configengine.Category{
			"sonnet": configengine.CategoryNone,
			"opus":   configengine.CategoryNone,
			"haiku":  configengine.CategoryNone,
			"fable":  configengine.CategoryNone,
			"sol":    configengine.CategoryNone,
			"astra":  configengine.CategoryNone,
			"luna":   configengine.CategoryNone,
		},
		HubView: configengine.HubViewKeys{Writable: []string{"sonnet", "opus", "haiku", "fable", "sol", "astra", "luna"}},
	}
}

// LoadRegistry loads the models.yaml registry through the layer stack under dirs.
// With no layer file, it returns the built-in registry unchanged.
// Each present layer is validated strictly.
// The stack's merged entries are laid over the built-in ones by whole-entry replacement.
func LoadRegistry(dirs configengine.Dirs) (Registry, error) {
	stack, err := configengine.StackLayers(dirs, ConfigSpec())
	if err != nil {
		return nil, fmt.Errorf("modelspec: %w", err)
	}
	for _, layer := range stack.Layers {
		if err := checkEntries(layer.Bytes, layer.Path); err != nil {
			return nil, err
		}
	}

	entries, err := decodeEntries(stack.Doc, "the merged layers")
	if err != nil {
		return nil, err
	}
	registry := builtins()
	for alias, entry := range entries {
		// A field-level merge would let an override leak a stale built-in default.
		registry[alias] = entry
	}

	return registry, nil
}

// fallbackEntries returns the built-in aliases as a models.yaml document.
func fallbackEntries() []byte {
	document, err := yaml.Marshal(builtins())
	if err != nil {
		panic(fmt.Sprintf("modelspec: marshal the built-in registry: %v", err))
	}
	return document
}

// checkEntries checks every alias of the models.yaml content data, read from path.
// The error joins one fault per invalid alias, in sorted alias order, after any fault of a key or a value's type.
func checkEntries(data []byte, path string) error {
	entries, err := decodeEntries(data, path)
	// A type error leaves the other entries decoded, so their aliases are still checked.
	var typeError *yaml.TypeError
	if err != nil && !errors.As(err, &typeError) {
		return err
	}
	faults := []error{err}
	for _, alias := range sortedKeys(entries) {
		faults = append(faults, validateAlias(alias, entries[alias], path))
	}
	return errors.Join(faults...)
}

// decodeEntries strictly decodes models.yaml content into its alias entries.
// An empty or comments-only document yields none.
// source names the content in a parse error.
// Beside an error that wraps a *yaml.TypeError, the entries hold what did decode.
func decodeEntries(data []byte, source string) (map[string]Entry, error) {
	var entries map[string]Entry
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&entries); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return entries, fmt.Errorf("modelspec: parse %s: %w", source, err)
	}
	return entries, nil
}

// validateAlias checks one models.yaml entry against closed vocabularies and charset.
func validateAlias(alias string, entry Entry, path string) error {
	if err := validateCharset(alias, "alias", isIdentChar); err != nil {
		return fmt.Errorf("modelspec: %s: invalid alias %q: %w", path, alias, err)
	}
	if entry.Engine == "" {
		return fmt.Errorf("modelspec: %s: alias %q has no engine", path, alias)
	}
	if !knownEngines[entry.Engine] {
		return fmt.Errorf("modelspec: %s: alias %q has unknown engine %q", path, alias, entry.Engine)
	}
	if entry.Model == "" {
		return fmt.Errorf("modelspec: %s: alias %q has no model", path, alias)
	}
	for _, key := range slices.Sorted(maps.Keys(entry.Defaults)) {
		if !knownParams[key] {
			return fmt.Errorf("modelspec: %s: alias %q has unknown defaults key %q; defaults holds %s", path, alias, key, strings.Join(slices.Sorted(maps.Keys(knownParams)), ", "))
		}
		if entry.Defaults[key] == "" {
			return fmt.Errorf("modelspec: %s: alias %q has empty defaults value for key %q", path, alias, key)
		}
	}
	return nil
}
