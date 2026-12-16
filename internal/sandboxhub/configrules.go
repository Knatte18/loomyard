// configrules.go judges a config write row's request on a sandbox before its child runs:
// the modules and keys it refuses, read from each module's spec, and the one write that turns the sandbox's tenting on.

package sandboxhub

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// tentingKey is the shuttle key of the tenting switch.
const tentingKey = shuttleengine.TentingKey

// envMarkerOpening opens a marker that a config load expands from the environment, such as `${env:NAME}`.
const envMarkerOpening = "${env:"

// shuttleModule is the name of the module holding the tenting switch.
func shuttleModule() string {
	return shuttleengine.ConfigSpec().Name
}

// envModule is the name of the module whose variables lym exports to every process it starts.
func envModule() string {
	return envconfig.ConfigSpec().Name
}

// launchPreparedKey reports whether key of the module named module is, lies under or lies above a launch-prepared key.
// Such a key names where a registered engine's untented launch preparation writes files and makes links.
func launchPreparedKey(module, key string) bool {
	for _, engine := range shuttleengines.ConfigModules() {
		if engine.Name != module {
			continue
		}
		if slices.ContainsFunc(engine.LaunchPreparedKeys, func(prepared string) bool { return covers(prepared, key) || covers(key, prepared) }) {
			return true
		}
	}
	return false
}

// launchPreparedNames lists the full names of every registered engine's launch-prepared keys.
func launchPreparedNames() []string {
	var names []string
	for _, engine := range shuttleengines.ConfigModules() {
		for _, key := range engine.LaunchPreparedKeys {
			names = append(names, configengine.KeyName(engine.Name, key))
		}
	}
	return names
}

// ruleCreel is the rule refusing every write of the creel module, whose lists would let a run reach its own hub.
func ruleCreel() string {
	return "no write of the " + creelconfig.Module + " module"
}

// ruleEnv is the rule refusing every write of the env module.
func ruleEnv() string {
	return "no write of the " + envModule() + " module, whose variables lym exports to every process it starts for the sandbox"
}

// ruleLaunchPrepared is the rule refusing a write of a key naming where an engine's untented launch preparation writes.
func ruleLaunchPrepared() string {
	return "no write of " + strings.Join(launchPreparedNames(), " or ") +
		", where lym's untented launch preparation writes files and makes links"
}

// ruleEnvMarker is the rule refusing a set value that a config load would expand from the environment.
func ruleEnvMarker() string {
	return "no --" + flagSet + " value holding an " + envMarkerOpening + " marker, in its raw text or in any scalar it decodes to as YAML"
}

// ruleCategory is the rule refusing a write of a key whose category is not none, or that has such a key under it.
func ruleCategory() string {
	return "a --" + flagSet + " or --" + flagUnset + " only of a key whose longest covering category entry in its module's spec is none, " +
		"with no entry of another category under it"
}

// ruleConfinement is the rule refusing a write that would confine the sandbox's programs less.
func ruleConfinement() string {
	return "a " + string(configengine.CategoryConfinement) + " key only set to its most confining value, on, and never unset"
}

// configRules lists the rules of the refused config writes, for the help text.
func configRules() []string {
	return []string{ruleCreel(), ruleEnv(), ruleCategory(), ruleConfinement(), ruleLaunchPrepared(), ruleEnvMarker()}
}

// configWayForward is the way forward of a refused config write on the sandbox target.
func configWayForward(target string) string {
	return fmt.Sprintf("way forward: ask the operator or the orch of the sandbox %s to make the write from its prime", target)
}

// judgeConfigWrite refuses a config write of module on the sandbox target that a refused-write rule names.
func judgeConfigWrite(target, module string, flags []FlagValue) error {
	switch module {
	case creelconfig.Module:
		return fmt.Errorf("sandbox: the config write of the %s module is refused by the rule %s; %s", module, ruleCreel(), configWayForward(target))
	case envModule():
		return fmt.Errorf("sandbox: the config write of the %s module is refused by the rule %s; %s", module, ruleEnv(), configWayForward(target))
	}
	registered, found := configreg.Lookup(module)
	if !found {
		return fmt.Errorf("sandbox: no config module is named %q; way forward: name one of %s", module, strings.Join(configreg.Names(), ", "))
	}
	spec := registered.Spec()
	for _, flag := range flags {
		var err error
		switch flag.Name {
		case flagSet:
			key, value, found := strings.Cut(flag.Value, "=")
			if !found {
				return fmt.Errorf("sandbox: --%s %q is no key=value; way forward: give it as --%s <key>=<value>", flagSet, flag.Value, flagSet)
			}
			err = judgeKey(target, spec, key, value, true)
		case flagUnset:
			err = judgeKey(target, spec, flag.Value, "", false)
		case flagLayer:
			if flag.Value != string(configengine.LayerDefault) {
				err = fmt.Errorf("sandbox: a config write goes to the %s layer alone, and --%s %s was given; way forward: give --%s %s or leave the flag out",
					configengine.LayerDefault, flagLayer, flag.Value, flagLayer, configengine.LayerDefault)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// judgeKey refuses a set of key to value, or an unset of key when set is false, in the module spec describes.
func judgeKey(target string, spec configengine.Spec, key, value string, set bool) error {
	name := configengine.KeyName(spec.Name, key)
	if launchPreparedKey(spec.Name, key) {
		return fmt.Errorf("sandbox: the write of %s is refused by the rule %s; %s", name, ruleLaunchPrepared(), configWayForward(target))
	}
	if set && holdsEnvMarker(value) {
		return fmt.Errorf("sandbox: the value set for %s is refused by the rule %s; %s", name, ruleEnvMarker(), configWayForward(target))
	}
	category, covered := configengine.CoveringCategory(spec, key)
	if covered && category == configengine.CategoryConfinement {
		if !set || !confinesMost(value) {
			return fmt.Errorf("sandbox: the write of %s, of the %s category, is refused by the rule %s; %s",
				name, category, ruleConfinement(), configWayForward(target))
		}
		return nil
	}
	if covered && category != configengine.CategoryNone {
		return fmt.Errorf("sandbox: the write of %s, of the %s category, is refused by the rule %s; %s", name, category, ruleCategory(), configWayForward(target))
	}
	// An entry under the key goes with a write of the key, as an unset of its parent area removes it.
	for _, entry := range slices.Sorted(maps.Keys(spec.Categories)) {
		under := spec.Categories[entry]
		if under != configengine.CategoryNone && strings.HasPrefix(entry, key+".") {
			return fmt.Errorf("sandbox: the write of %s is refused by the rule %s, since %s under it is of the %s category; %s",
				name, ruleCategory(), configengine.KeyName(spec.Name, entry), under, configWayForward(target))
		}
	}
	if !covered {
		return uncoveredKeyRefusal(target, spec, key)
	}
	return nil
}

// uncoveredKeyRefusal refuses a key no Categories entry of spec covers, which a config write refuses every caller too.
// Its way forward is the key's new name when the module moved it, else a read of the module's resolved config.
func uncoveredKeyRefusal(target string, spec configengine.Spec, key string) error {
	wayForward := fmt.Sprintf("way forward: check the name with `lym sandbox %s config %s --%s`", target, spec.Name, flagResolved)
	if newName, moved := movedKeyName(spec, key); moved {
		wayForward = "way forward: write its new name, " + newName
	}
	return fmt.Errorf("sandbox: the %s module classifies no key %s; %s", spec.Name, configengine.KeyName(spec.Name, key), wayForward)
}

// movedKeyName answers the full new name of key when the module's MovedKeys or MovedAway holds it or a key above it.
// The longest such old key decides.
func movedKeyName(spec configengine.Spec, key string) (string, bool) {
	best, newPath := "", ""
	for oldKey, path := range spec.MovedKeys {
		if covers(oldKey, key) && len(oldKey) > len(best) {
			best, newPath = oldKey, path
		}
	}
	if best != "" {
		return configengine.KeyName(spec.Name, newPath+strings.TrimPrefix(key, best)), true
	}
	return configengine.MovedAwayName(spec, key)
}

// covers reports whether the dotted key entry is path or lies above it.
func covers(entry, path string) bool {
	return path == entry || strings.HasPrefix(path, entry+".")
}

// holdsEnvMarker reports whether a set value holds an environment marker, in its raw text or in a scalar it decodes to.
// A quoted YAML scalar can spell the marker's dollar sign as an escape, which only the decoded scalar shows.
func holdsEnvMarker(value string) bool {
	if strings.Contains(value, envMarkerOpening) {
		return true
	}
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(value), &document); err != nil {
		return false
	}
	return scalarHolds(&document, envMarkerOpening)
}

// scalarHolds reports whether any scalar under node holds text.
func scalarHolds(node *yaml.Node, text string) bool {
	if node.Kind == yaml.ScalarNode && strings.Contains(node.Value, text) {
		return true
	}
	return slices.ContainsFunc(node.Content, func(child *yaml.Node) bool { return scalarHolds(child, text) })
}

// confinesMost reports whether a confinement key's value is its most confining one, on.
// Confinement values rank on, above any partial state, above off; only on decodes to the boolean true.
func confinesMost(value string) bool {
	var decoded any
	if err := yaml.Unmarshal([]byte(value), &decoded); err != nil {
		return false
	}
	on, isBool := decoded.(bool)
	return isBool && on
}

// isTentingOnRequest reports whether a config write request only turns the sandbox's tenting on:
// one set of the tenting switch to on, the default layer and a reason, and no other flag.
func isTentingOnRequest(req Request) bool {
	if req.Row != configRowID || req.Payload != shuttleModule() || len(req.Flags) != 3 {
		return false
	}
	var set, layer, why bool
	for _, flag := range req.Flags {
		switch flag.Name {
		case flagSet:
			key, value, _ := strings.Cut(flag.Value, "=")
			set = key == tentingKey && confinesMost(value)
		case flagLayer:
			layer = flag.Value == string(configengine.LayerDefault)
		case flagWhy:
			why = strings.TrimSpace(flag.Value) != ""
		}
	}
	return set && layer && why
}
