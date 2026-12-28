// settings.go reads a module's config as a list of settings:
// each key with its explanation, value, layer and shipped value.
// It also holds the marks that say which keys the hub view writes.

package configengine

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/envsource"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// HubViewKeys marks a module's keys, by dotted path, for the settings page of the hub view.
// A mark covers its own path and every path under it, and the longest mark covering a path decides.
// A key no mark covers is shown only.
// So is every key classified guard, executable or sourced-file, which needs no mark.
type HubViewKeys struct {
	// Writable are the keys the page sets.
	Writable []string
	// Shown are the keys the page only shows: their value widens what an agent may reach or decide,
	// or the key is set automatically and no run reads a value written there.
	Shown []string
	// Common are the writable keys that also stand on the page's first view, for an operator's day-to-day changes.
	Common []string
}

// KeysUnder returns the dotted path of each of leaves under area.
func KeysUnder(area string, leaves ...string) []string {
	paths := make([]string, len(leaves))
	for i, leaf := range leaves {
		paths[i] = area + "." + leaf
	}
	return paths
}

// HubViewAccess reports whether the hub view may write the key at path, and whether anything marks the key either way.
func HubViewAccess(spec Spec, path string) (writable, marked bool) {
	switch category, _ := CoveringCategory(spec, path); category {
	case CategoryGuard, CategoryExecutable, CategorySourcedFile:
		return false, true
	}
	shown, isShown := longestCovering(slices.Values(spec.HubView.Shown), path)
	written, isWritten := longestCovering(slices.Values(spec.HubView.Writable), path)
	return isWritten && (!isShown || len(written) > len(shown)), isWritten || isShown
}

// longestCovering returns the longest of keys that is path or a dotted prefix of it, and whether there is one.
func longestCovering(keys iter.Seq[string], path string) (longest string, found bool) {
	for key := range keys {
		if (path == key || strings.HasPrefix(path, key+".")) && len(key) >= len(longest) {
			longest, found = key, true
		}
	}
	return longest, found
}

// Setting is one key of a module's config as the layers under some directories leave it.
type Setting struct {
	// Path is the key's dotted path within its module.
	Path string
	// About is the explanation the module's template gives the key.
	About string
	// Value is the value now, as its layer spells it, with environment markers unexpanded.
	Value string
	// Expanded is Value with its environment markers expanded, which may leave it empty.
	Expanded string
	// HasMarker reports that Value holds an environment marker and that Expanded holds what it reads as.
	HasMarker bool
	// Boolean reports that Value is true or false.
	Boolean bool
	// Layer is the layer Value comes from, never the local one.
	Layer Layer
	// Shipped is the template's value.
	Shipped string
	// HasShipped is false for an entry the operator named, which the template lacks.
	HasShipped bool
	// Changed reports that Value differs from the shipped value, or that there is none.
	Changed bool
	// Overridden reports that the local layer overrides the key.
	Overridden bool
	// Writable reports that the hub view may write the key.
	Writable bool
}

// Settings returns the module's settings under dirs, in the template's order.
// The entries the operator named come last, sorted.
// Values come from the layers below the local one, and the template gives every value they lack.
// With JSONEntries, the template gives values only when no layer file exists.
// A key the template lacks is left out, unless the operator names the entries there.
// An environment marker that does not expand is reported as an error beside the settings.
func Settings(dirs Dirs, spec Spec) ([]Setting, error) {
	layers, err := Layers(dirs, spec)
	if err != nil {
		return nil, err
	}
	template, err := EffectiveTemplate(spec, baseDocument(dirs, spec, layers), dirs.Board != "")
	if err != nil {
		return nil, err
	}
	shipped, err := settingUnits(spec, template)
	if err != nil {
		return nil, fmt.Errorf("%s config template: %w", spec.Name, err)
	}
	held := heldUnits{units: map[string]heldUnit{}, local: map[string]bool{}}
	for _, layer := range layers {
		units, err := settingUnits(spec, layer.Bytes)
		if err != nil {
			return nil, MarkInvalid(fmt.Errorf("config file %s: %w", layer.Path, err))
		}
		held.add(layer.Layer, units)
	}

	var settings []Setting
	known := map[string]bool{}
	for _, unit := range shipped {
		known[unit.Path] = true
		if held.replace(spec, unit.Path) {
			continue
		}
		now, isHeld := held.units[unit.Path]
		if !isHeld {
			// A file of JSON entries is never filled from the template, so an entry it lacks was removed.
			if spec.JSONEntries && len(layers) > 0 {
				continue
			}
			now = heldUnit{Unit: unit, layer: LayerTemplate}
		}
		setting := held.setting(spec, now)
		setting.About, setting.Shipped, setting.HasShipped = unit.Comment, unit.Text, true
		setting.Changed = !now.SameValue(unit)
		settings = append(settings, setting)
	}
	for _, path := range slices.Sorted(maps.Keys(held.units)) {
		if !known[path] && operatorNamed(spec, path) {
			setting := held.setting(spec, held.units[path])
			setting.Changed = true
			settings = append(settings, setting)
		}
	}
	return settings, expandSettings(dirs, spec, settings, held, shipped)
}

// settingUnits returns the units of doc that are set one by one.
// A module of whole entries that takes no JSON entry is set key by key below each entry.
func settingUnits(spec Spec, doc []byte) ([]yamlengine.Unit, error) {
	return yamlengine.Units(doc, spec.OpenMaps, spec.JSONEntries)
}

// operatorNamed reports whether path lies where the operator names the entries.
func operatorNamed(spec Spec, path string) bool {
	return spec.WholeEntries || slices.ContainsFunc(spec.PerNameMaps, func(perName string) bool {
		return strings.HasPrefix(path, perName+".")
	})
}

// expandSettings fills Expanded and HasMarker of each of settings whose value holds an environment marker.
func expandSettings(dirs Dirs, spec Spec, settings []Setting, held heldUnits, shipped []yamlengine.Unit) error {
	var env map[string]string
	for i := range settings {
		if !strings.Contains(settings[i].Value, "${env:") {
			continue
		}
		if env == nil {
			var err error
			if env, err = envsource.Build(expansionDir(dirs, spec)); err != nil {
				return fmt.Errorf("%s config: build environment: %w", spec.Name, err)
			}
		}
		path := settings[i].Path
		unit := held.units[path].Unit
		if settings[i].Layer == LayerTemplate {
			unit = shipped[slices.IndexFunc(shipped, func(unit yamlengine.Unit) bool { return unit.Path == path })]
		}
		expanded, err := unit.Expand(env)
		if err != nil {
			return MarkInvalid(fmt.Errorf("config key %s: %w", KeyName(spec.Name, path), err))
		}
		settings[i].Expanded, settings[i].HasMarker = expanded, true
	}
	return nil
}

// heldUnit is one unit a layer file holds.
type heldUnit struct {
	yamlengine.Unit
	layer Layer
}

// heldUnits is what a module's layer files hold.
type heldUnits struct {
	// units maps each path to the unit of the highest layer below the local one that holds it.
	units map[string]heldUnit
	// local holds each path the local layer holds.
	local map[string]bool
}

// add lays the units of layer over those of the layers below it.
func (h heldUnits) add(layer Layer, units []yamlengine.Unit) {
	for _, unit := range units {
		if layer == LayerLocal {
			h.local[unit.Path] = true
			continue
		}
		h.units[unit.Path] = heldUnit{Unit: unit, layer: layer}
	}
}

// setting returns the setting of a unit, without what the template says of it.
func (h heldUnits) setting(spec Spec, unit heldUnit) Setting {
	writable, _ := HubViewAccess(spec, unit.Path)
	return Setting{
		Path: unit.Path, Value: unit.Text, Boolean: unit.Boolean, Layer: unit.layer, Overridden: h.overrides(spec, unit.Path),
		// A per-name map with no entry is set entry by entry, never as one key.
		Writable: writable && !slices.Contains(spec.PerNameMaps, unit.Path),
	}
}

// overrides reports whether the local layer overrides the key at path.
func (h heldUnits) overrides(spec Spec, path string) bool {
	if !spec.WholeEntries {
		return h.local[path]
	}
	// A local entry replaces the whole entry, the keys it leaves out included.
	entry, _, _ := strings.Cut(path, ".")
	for held := range h.local {
		if first, _, _ := strings.Cut(held, "."); first == entry {
			return true
		}
	}
	return false
}

// replace reports whether the held units stand in place of the template's unit at path:
// they fill the empty mapping there, or they hold its whole entry without it.
func (h heldUnits) replace(spec Spec, path string) bool {
	if _, holds := h.units[path]; holds {
		return false
	}
	entry, _, _ := strings.Cut(path, ".")
	for held := range h.units {
		if strings.HasPrefix(held, path+".") || spec.WholeEntries && strings.HasPrefix(held, entry+".") {
			return true
		}
	}
	return false
}
