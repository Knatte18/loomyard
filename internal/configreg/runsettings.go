// runsettings.go holds the one validation step for run settings and run profiles, and their layering.

package configreg

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// RunSettingsError is a refusal of a task's run settings.
// Module names the module refused; Cause is the reason, which for a key-level refusal names the key.
type RunSettingsError struct {
	Module string
	Cause  error
}

// Error names the module and the cause.
func (e *RunSettingsError) Error() string {
	return fmt.Sprintf("run_settings for module %q: %v", e.Module, e.Cause)
}

// Unwrap returns the cause, so a key refusal still matches [configengine.ErrInvalid].
func (e *RunSettingsError) Unwrap() error {
	return e.Cause
}

// PrepareRunSettings validates a task's run settings.
// The settings are decoded from JSON as module name to an object of that module's keys.
// It returns each named module's local-layer YAML document.
// It drops a module whose object is empty, a retired one included, and every empty area at an old name inside one.
// A module that is not registered is refused, and so is each leaf of a retired module, naming the new full key.
// A key another module's move table took out of a registered module is refused the same way.
// A top-level key the module's Spec maps to a RetiredWayForward or HubOnlyWayForward text is refused with that text.
// A top-level old name of the module's Spec.MovedKeys is refused naming both full names, with no way forward.
// The beam account is refused naming the entry's account field, which holds it instead.
// beam.task_account is refused naming the beam.yaml of the prime or a beam that sets it.
// Every refusal is a [*RunSettingsError]; value semantics are left to the module's load.
// Nil or empty settings return an empty map.
func PrepareRunSettings(settings map[string]any) (map[string][]byte, error) {
	names := make([]string, 0, len(settings))
	for name := range settings {
		names = append(names, name)
	}
	sort.Strings(names)

	retired := RetiredModules()
	documents := map[string][]byte{}
	for _, name := range names {
		module, ok := Lookup(name)
		if !ok {
			if keys, isObject := settings[name].(map[string]any); isObject {
				keys = withoutEmptyOldAreas(retired, name, nil, keys, "")
				if _, isRetired := retired[name]; isRetired && len(keys) == 0 {
					continue
				}
				if err := refuseMovedAcross(retired, name, keys, ""); err != nil {
					return nil, &RunSettingsError{Module: name, Cause: err}
				}
			}
			return nil, &RunSettingsError{Module: name, Cause: configengine.MarkInvalid(fmt.Errorf("module %q is not registered", name))}
		}
		keys, ok := settings[name].(map[string]any)
		if !ok {
			return nil, &RunSettingsError{Module: name, Cause: configengine.MarkInvalid(fmt.Errorf("the value must be an object of keys"))}
		}
		keys = withoutEmptyOldAreas(retired, name, module.Spec().MovedKeys, keys, "")
		if len(keys) == 0 {
			continue
		}
		if err := runprofile.RefuseAccountSetting(name, keys); err != nil {
			return nil, &RunSettingsError{Module: name, Cause: err}
		}
		if err := refuseRetiredKeys(module, keys); err != nil {
			return nil, &RunSettingsError{Module: name, Cause: err}
		}
		if err := refuseMovedKeys(retired, module, keys); err != nil {
			return nil, &RunSettingsError{Module: name, Cause: err}
		}
		if err := refuseHubOnlyKeys(module, keys); err != nil {
			return nil, &RunSettingsError{Module: name, Cause: err}
		}
		document, err := yaml.Marshal(wholeNumbersAsIntegers(keys))
		if err != nil {
			return nil, &RunSettingsError{Module: name, Cause: configengine.MarkInvalid(err)}
		}
		if err := checkLocalDocument(module, document); err != nil {
			return nil, &RunSettingsError{Module: name, Cause: err}
		}
		documents[name] = document
	}
	return documents, nil
}

// withoutEmptyOldAreas returns keys without every empty object that sits at an old name of module, at any depth.
// retired is the result of RetiredModules, and moved is the module's own Spec.MovedKeys.
// prefix is the dotted path of keys inside the module.
// An empty area sets nothing, so a leftover one at an old name is no old name in use.
// An empty object at any other path is kept for the module's own checks.
func withoutEmptyOldAreas(retired map[string]string, module string, moved map[string]string, keys map[string]any, prefix string) map[string]any {
	kept := make(map[string]any, len(keys))
	for key, value := range keys {
		path := dottedPath(prefix, key)
		if nested, isArea := value.(map[string]any); isArea {
			nested = withoutEmptyOldAreas(retired, module, moved, nested, path)
			if len(nested) == 0 {
				_, isOwnOld := moved[path]
				_, isAcrossOld := movedAcrossName(retired, module, path)
				if isOwnOld || isAcrossOld {
					continue
				}
			}
			value = nested
		}
		kept[key] = value
	}
	return kept
}

// refuseRetiredKeys refuses the first key, in name order, that the module's Spec maps to a RetiredWayForward text.
// The refusal is marked [configengine.ErrInvalid] and names the key in full.
// It ends with that text as its way forward.
func refuseRetiredKeys(module Module, keys map[string]any) error {
	wayForward := module.Spec().RetiredWayForward
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if text, retired := wayForward[key]; retired {
			return configengine.MarkInvalid(fmt.Errorf("key %q is retired; way forward: %s", configengine.KeyName(module.Name, key), text))
		}
	}
	return nil
}

// refuseMovedKeys refuses the first key, in name order, that is an old name in the module's Spec.MovedKeys.
// An old name that is also the area its new path lies under is refused only while its value is not an object.
// The refusal is marked [configengine.ErrInvalid] and names both full names.
// It carries no way forward, since each caller prints its own.
// A key another module's move table took out of the module is refused after them.
// Each leaf under it is refused by its full new name, with the new name as its way forward.
func refuseMovedKeys(retired map[string]string, module Module, keys map[string]any) error {
	moved := module.Spec().MovedKeys
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		newPath, isOld := moved[key]
		if !isOld {
			continue
		}
		if _, isArea := keys[key].(map[string]any); isArea && strings.HasPrefix(newPath, key+".") {
			continue
		}
		return configengine.MarkInvalid(fmt.Errorf("key %s was moved to %s", configengine.KeyName(module.Name, key), configengine.KeyName(module.Name, newPath)))
	}
	return refuseMovedAcross(retired, module.Name, keys, "")
}

// refuseMovedAcross refuses the first leaf of keys, in name order, that movedAcrossName answers for module.
// retired is the result of RetiredModules.
// prefix is the dotted path of keys inside the module.
// A moved-away area is walked leaf by leaf, so the refusal names the full key of a leaf, not its area.
// An empty area holds no leaf and is never refused.
// The refusal is marked [configengine.ErrInvalid] and ends with the new full key as its way forward.
func refuseMovedAcross(retired map[string]string, module string, keys map[string]any, prefix string) error {
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		path := dottedPath(prefix, key)
		if nested, isArea := keys[key].(map[string]any); isArea {
			if err := refuseMovedAcross(retired, module, nested, path); err != nil {
				return err
			}
			continue
		}
		if newName, moved := movedAcrossName(retired, module, path); moved {
			return configengine.MarkInvalid(fmt.Errorf("run setting %s was moved to %s; way forward: name it %s", configengine.KeyName(module, path), newName, newName))
		}
	}
	return nil
}

// RetiredModules maps each retired module name to the registered module that took it over.
// A module is retired when a registered module's CrossMoves entry takes it whole and no registered module bears its name.
func RetiredModules() map[string]string {
	modules := Modules()
	registered := map[string]bool{}
	for _, module := range modules {
		registered[module.Name] = true
	}
	retired := map[string]string{}
	for _, module := range modules {
		for _, move := range module.Spec().CrossMoves {
			if move.Key == "" && !registered[move.Module] {
				retired[move.Module] = module.Name
			}
		}
	}
	return retired
}

// CheckModuleName refuses a retired module name, naming the module that took it over as its way forward.
// It answers nil for every other name.
func CheckModuleName(name string) error {
	owner, retired := RetiredModules()[name]
	if !retired {
		return nil
	}
	return fmt.Errorf("config module %q was renamed to %q; way forward: run \"lym config %s …\"", name, owner, owner)
}

// movedAcrossName answers the full new name of the key at path in module when another module's move table took it.
// retired is the result of RetiredModules.
// A key of a retired module lands at the same path in the module that took it over.
// A key of a registered module is answered by the longest moved-away key of its spec that covers it.
func movedAcrossName(retired map[string]string, module, path string) (newName string, moved bool) {
	if owner, isRetired := retired[module]; isRetired {
		return configengine.KeyName(owner, path), true
	}
	registered, ok := Lookup(module)
	if !ok {
		return "", false
	}
	return configengine.MovedAwayName(registered.Spec(), path)
}

// refuseHubOnlyKeys refuses the first key, in name order, that the module's Spec maps to a HubOnlyWayForward text.
// The refusal is marked [configengine.ErrInvalid] and names the key in full.
// It ends with that text as its way forward.
func refuseHubOnlyKeys(module Module, keys map[string]any) error {
	wayForward := module.Spec().HubOnlyWayForward
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if text, hubOnly := wayForward[key]; hubOnly {
			return configengine.MarkInvalid(fmt.Errorf("key %q is set only in the hub's config; way forward: %s", configengine.KeyName(module.Name, key), text))
		}
	}
	return nil
}

// LayerRunSettings returns the local-layer documents of a task's run settings layered over the run profile profileName.
// Both maps are validated per module before the merge.
// Each module's task document is laid over its profile document key by key.
// It is merged with yamlengine.Merge, using the module's open maps.
// A task key replaces the profile's, and a profile key the task lacks stays.
// The merged document is checked again.
// Every refusal is a [*RunSettingsError], one in the profile's settings wrapped with the profile's name.
func LayerRunSettings(profileName string, profile, settings map[string]any) (map[string][]byte, error) {
	documents, err := PrepareRunSettings(profile)
	if err != nil {
		return nil, fmt.Errorf("run profile %q: %w", profileName, err)
	}
	upper, err := PrepareRunSettings(settings)
	if err != nil {
		return nil, err
	}
	for name, document := range upper {
		lower, found := documents[name]
		if !found {
			documents[name] = document
			continue
		}
		module, _ := Lookup(name)
		spec := module.Spec()
		merged, err := yamlengine.Merge(lower, document, spec.OpenMaps, spec.WholeEntries)
		if err != nil {
			return nil, &RunSettingsError{Module: name, Cause: configengine.MarkInvalid(err)}
		}
		if err := checkLocalDocument(module, merged); err != nil {
			return nil, &RunSettingsError{Module: name, Cause: fmt.Errorf("layered over run profile %q: %w", profileName, err)}
		}
		documents[name] = merged
	}
	return documents, nil
}

// MoveSettings moves the old keys of one module-keyed settings object in document.
// The keys another module's cross-module table names move first, leaf by leaf, into the module that owns them;
// then each module's own moved keys move within it, so a flat name the first step carried is nested.
// prefix holds one key per level leading to the object, and an empty prefix names the document root.
// It returns the moved bytes and one line per change, naming both full names.
// Comments and every key it does not move are kept, and a document with no old key comes back unchanged.
func MoveSettings(document []byte, prefix []string) ([]byte, []string, error) {
	crossMoves, err := crossMoveTable(document, prefix)
	if err != nil {
		return nil, nil, fmt.Errorf("expand the cross-module moves: %w", err)
	}
	document, changes, err := yamlengine.MoveKeys(document, prefix, crossMoves)
	if err != nil {
		return nil, nil, fmt.Errorf("move the keys other modules took: %w", err)
	}
	lines := moveLines(changes, func(path string) string { return path })
	for _, module := range Modules() {
		moves := module.Spec().MovedKeys
		if len(moves) == 0 {
			continue
		}
		under := append(slices.Clone(prefix), module.Name)
		moved, changes, err := yamlengine.MoveKeys(document, under, moves)
		if err != nil {
			return nil, nil, fmt.Errorf("move the old keys of %s: %w", module.Name, err)
		}
		document = moved
		lines = append(lines, moveLines(changes, func(path string) string { return configengine.KeyName(module.Name, path) })...)
	}
	return document, lines, nil
}

// crossMoveTable returns the leaf table of every registered module's cross-module moves.
// The table covers the object at prefix of document.
// Each CrossMoves entry expands its old area, `<entry.Module>[.<entry.Key>]`, to the leaves document holds under it;
// each leaf maps to the same leaf under the new area, `<module>[.<entry.Path>]`.
// The table's keys are relative to prefix, so it passes to yamlengine.MoveKeys unchanged.
func crossMoveTable(document []byte, prefix []string) (map[string]string, error) {
	table := map[string]string{}
	for _, module := range Modules() {
		for _, move := range module.Spec().CrossMoves {
			leaves, err := yamlengine.AreaLeafMoves(document, prefix, dottedPath(move.Module, move.Key), dottedPath(module.Name, move.Path), move.ScalarLeaf)
			if err != nil {
				return nil, err
			}
			maps.Copy(table, leaves)
		}
	}
	return table, nil
}

// dottedPath joins the non-empty segments with dots.
func dottedPath(segments ...string) string {
	return strings.Join(slices.DeleteFunc(slices.Clone(segments), func(segment string) bool { return segment == "" }), ".")
}

// moveLines renders one line per change, naming each path through name.
func moveLines(changes []yamlengine.Move, name func(path string) string) []string {
	var lines []string
	for _, change := range changes {
		oldName, newName := name(change.Old), name(change.New)
		switch change.Outcome {
		case yamlengine.MoveDone:
			lines = append(lines, fmt.Sprintf("moved %s to %s", oldName, newName))
		case yamlengine.MoveDroppedNull:
			lines = append(lines, fmt.Sprintf("dropped %s, which was null", oldName))
		case yamlengine.MoveDroppedNewSet:
			lines = append(lines, fmt.Sprintf("dropped %s, since %s is set", oldName, newName))
		}
	}
	return lines
}

// MoveRunSettings moves the old keys of a module-keyed settings object decoded from JSON.
// It returns the moved object and one line per change, naming both full names.
// An object with no old key comes back as it was, with no line.
func MoveRunSettings(settings map[string]any) (map[string]any, []string, error) {
	document, err := yaml.Marshal(wholeNumbersAsIntegers(settings))
	if err != nil {
		return nil, nil, fmt.Errorf("marshal the run settings: %w", err)
	}
	moved, lines, err := MoveSettings(document, nil)
	if err != nil || len(lines) == 0 {
		return settings, nil, err
	}
	var object map[string]any
	if err := yaml.Unmarshal(moved, &object); err != nil {
		return nil, nil, fmt.Errorf("decode the moved run settings: %w", err)
	}
	return object, lines, nil
}

// checkLocalDocument checks a module's local-layer document against the local rule and then the module's value checks.
func checkLocalDocument(module Module, document []byte) error {
	if err := configengine.ValidateLocal(module.Spec(), document); err != nil {
		return err
	}
	if module.CheckValues != nil {
		return module.CheckValues(document)
	}
	return nil
}

// checkProfiles loads the run profiles under dirs.
// It moves the old names of each recipe block in memory and prepares each moved block as run settings.
// It writes nothing, so a profile an older build wrote with an old cross-module name still loads.
// A refusal names the profile and the recipe.
func checkProfiles(dirs configengine.Dirs) error {
	return checkProfileRecipes(dirs, true)
}

// checkProfilesWrite loads the run profiles under dirs and prepares each recipe block as it stands, moving nothing.
// An old cross-module name is refused naming the profile, the recipe and the new full key.
func checkProfilesWrite(dirs configengine.Dirs) error {
	return checkProfileRecipes(dirs, false)
}

// checkProfileRecipes prepares each recipe block of each profile under dirs as run settings.
// It moves the block's old names first when moveFirst is set.
func checkProfileRecipes(dirs configengine.Dirs, moveFirst bool) error {
	profiles, err := runprofile.Load(dirs)
	if err != nil {
		return err
	}
	for _, name := range profiles.Names() {
		profile := profiles.ByName[name]
		for _, recipe := range slices.Sorted(maps.Keys(profile)) {
			settings := profile[recipe]
			if moveFirst {
				if settings, _, err = MoveRunSettings(settings); err != nil {
					return fmt.Errorf("run profile %q, recipe %q: %w", name, recipe, err)
				}
			}
			if _, err := PrepareRunSettings(settings); err != nil {
				return fmt.Errorf("run profile %q, recipe %q: %w", name, recipe, err)
			}
		}
	}
	return nil
}

// wholeNumbersAsIntegers rewrites every whole-valued float64 in a JSON-decoded value to an int64,
// so it marshals as a YAML integer.
func wholeNumbersAsIntegers(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for key, entry := range typed {
			converted[key] = wholeNumbersAsIntegers(entry)
		}
		return converted
	case []any:
		converted := make([]any, len(typed))
		for i, entry := range typed {
			converted[i] = wholeNumbersAsIntegers(entry)
		}
		return converted
	case float64:
		if typed == math.Trunc(typed) && math.Abs(typed) < 1<<53 {
			return int64(typed)
		}
	}
	return value
}
