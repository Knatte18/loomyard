// config.go defines the lenses.yaml configuration: its decode shape, its seed template and its layered loader.
// It also resolves fans to their lenses and checks that every fan of the loaded config resolves.

package lenses

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

//go:embed template.yaml
var configTemplate string

// lensSetFiles holds the shipped language layers, one document per file under sets/.
//
//go:embed sets/*.yaml
var lensSetFiles embed.FS

// lensSets returns each shipped language layer's bytes keyed by its file's base name without .yaml.
func lensSets() map[string][]byte {
	entries, err := lensSetFiles.ReadDir("sets")
	if err != nil {
		panic(fmt.Sprintf("lenses: read the embedded sets directory: %v", err))
	}
	sets := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		data, err := lensSetFiles.ReadFile("sets/" + entry.Name())
		if err != nil {
			panic(fmt.Sprintf("lenses: read the embedded layer %s: %v", entry.Name(), err))
		}
		sets[strings.TrimSuffix(entry.Name(), ".yaml")] = data
	}
	return sets
}

// lensSetKey is the lenses.yaml key that picks the language layers.
const lensSetKey = "lens_set"

// MaxFanLenses caps the number of lenses a single fan may resolve to.
// It is the bound on the parallel fork reviewers of one cluster round.
const MaxFanLenses = 16

// Config is the decode shape of lenses.yaml.
type Config struct {
	// LensSet names the embedded language layers whose lenses and fans replace or add base entries by name;
	// empty picks none.
	LensSet LensSet `yaml:"lens_set"`
	// Lenses maps a lens name to its review prose.
	Lenses map[string]string `yaml:"lenses"`
	// Fans maps a fan name to an ordered list of lens names.
	Fans map[string][]string `yaml:"fans"`
	// Remove lists lens names to drop from Lenses and from every fan once the layers are resolved.
	Remove []string `yaml:"remove"`
	// EmptiedFans maps each fan the removal emptied to the removed lens names it held, in its order.
	// It is nil when no fan was emptied, and never decoded.
	EmptiedFans map[string][]string `yaml:"-"`
}

// Lens is one resolved fan entry: the lens name and the review prose it contributes to a fork's prompt.
type Lens struct {
	Name string
	Text string
}

// ConfigTemplate returns the seed content for lenses.yaml.
// It is the standard lens library and its fans.
func ConfigTemplate() string {
	return configTemplate
}

// ConfigPerNameMaps returns the lenses.yaml keys whose entries are named by the operator.
// A name the template lacks is kept through reconcile and --set, never pruned.
func ConfigPerNameMaps() []string {
	return []string{"lenses", "fans"}
}

// ConfigOpenMaps returns the lenses.yaml keys whose value a layer replaces whole.
// lens_set takes one language layer's name or a list of them.
func ConfigOpenMaps() []string {
	return []string{lensSetKey}
}

// ConfigSpec returns lenses's layered-load spec.
// Both maps are per-name maps and guard keys: a lens's prose and a fan's lens set are what a review is given,
// so no local override may hold them.
// lenses.lens_set is a guard key too, since the language layers it picks are prose a review is given.
// remove is a guard key as well: it lets a hub take a review lens out of every fan.
// The module is per-worktree, not hub-wide.
// The language layers are the template overlay lenses.lens_set picks, read from the base layer only.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:        "lenses",
		Template:    []byte(ConfigTemplate()),
		OpenMaps:    ConfigOpenMaps(),
		PerNameMaps: ConfigPerNameMaps(),
		Overlay:     configengine.Overlay{Selector: lensSetKey, Documents: lensSets(), Compose: composeLensSets},
		Categories: map[string]configengine.Category{
			lensSetKey: configengine.CategoryGuard,
			"lenses":   configengine.CategoryGuard,
			"fans":     configengine.CategoryGuard,
			"remove":   configengine.CategoryGuard,
		},
	}
}

// Load reads lenses.yaml through the layer stack under dirs and decodes the resolved document strictly.
// An absent base file resolves the template,
// and a lens or fan the stack lacks resolves to its template value,
// so the returned Config holds every template entry.
// The names in remove are then dropped from the lenses and every fan,
// and a name matching no lens is skipped with a warning.
// Every error carries the "lenses: " prefix.
func Load(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, fmt.Errorf("lenses: %w", err)
	}
	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(resolved))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("lenses: parse the resolved config: %w", err))
	}
	if skipped := applyRemove(&cfg); len(skipped) > 0 {
		if err := configengine.WarnSkippedEntries(dirs, ConfigSpec(), "remove", skipped); err != nil {
			return Config{}, fmt.Errorf("lenses: %w", err)
		}
	}
	return cfg, nil
}

// applyRemove deletes each cfg.Remove name from cfg.Lenses and every occurrence of it from every fan.
// A fan that had entries and is left empty moves from cfg.Fans into cfg.EmptiedFans.
// It returns the Remove entries that named no lens, in list order.
func applyRemove(cfg *Config) []string {
	var skipped []string
	removed := map[string]bool{}
	for _, name := range cfg.Remove {
		if removed[name] {
			continue
		}
		if _, defined := cfg.Lenses[name]; !defined {
			if !slices.Contains(skipped, name) {
				skipped = append(skipped, name)
			}
			continue
		}
		delete(cfg.Lenses, name)
		removed[name] = true
	}
	if len(removed) == 0 {
		return skipped
	}

	for fanName, entries := range cfg.Fans {
		kept := make([]string, 0, len(entries))
		var dropped []string
		for _, lensName := range entries {
			if removed[lensName] {
				dropped = append(dropped, lensName)
				continue
			}
			kept = append(kept, lensName)
		}
		switch {
		case len(dropped) == 0:
		case len(kept) == 0:
			if cfg.EmptiedFans == nil {
				cfg.EmptiedFans = map[string][]string{}
			}
			cfg.EmptiedFans[fanName] = dropped
			delete(cfg.Fans, fanName)
		default:
			cfg.Fans[fanName] = kept
		}
	}
	return skipped
}

// ResolveFan resolves a fan name into its ordered lenses, preserving order and repeats.
// Each error names the fan and carries the "lenses: " prefix.
// It reads cfg alone and resolves only the names cfg holds.
func ResolveFan(cfg Config, name string) ([]Lens, error) {
	if removedNames, emptied := cfg.EmptiedFans[name]; emptied {
		return nil, fmt.Errorf("lenses: fan %q is empty after remove dropped %s; way forward: drop a name from remove, or point the tapestry or darn fan key at another fan or \"\" for a later run", name, strings.Join(removedNames, ", "))
	}
	entries, ok := cfg.Fans[name]
	if !ok {
		return nil, fmt.Errorf("lenses: unknown fan %q (known fans: %s)", name, strings.Join(fanNames(cfg.Fans), ", "))
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("lenses: fan %q is empty", name)
	}
	if len(entries) > MaxFanLenses {
		return nil, fmt.Errorf("lenses: fan %q has %d entries, exceeding the maximum of %d", name, len(entries), MaxFanLenses)
	}

	lenses := make([]Lens, 0, len(entries))
	for _, lensName := range entries {
		text, ok := cfg.Lenses[lensName]
		if !ok {
			return nil, fmt.Errorf("lenses: fan %q names undefined lens %q", name, lensName)
		}
		lenses = append(lenses, Lens{Name: lensName, Text: text})
	}
	return lenses, nil
}

// CheckLoad loads lenses.yaml under dirs and resolves every fan of the loaded config in name order.
// It returns every failure joined in that order,
// so the text is deterministic, or only the load's error when the load fails.
func CheckLoad(dirs configengine.Dirs) error {
	cfg, err := Load(dirs)
	if err != nil {
		return err
	}
	var failures []error
	for _, name := range fanNames(cfg.Fans) {
		if _, err := ResolveFan(cfg, name); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// fanNames returns the sorted fan names in fans.
func fanNames(fans map[string][]string) []string {
	names := make([]string, 0, len(fans))
	for name := range fans {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
