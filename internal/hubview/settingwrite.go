// settingwrite.go checks the settings panel's writes against the hub's config and builds the verb that makes each.

package hubview

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// settingKey returns the key within a hub of the writes of the config key at path of module.
func settingKey(module, path string) string {
	return "setting/" + configengine.KeyName(module, path)
}

// layerWords returns the words that point the config verb, run in a hub's prime, at the layer setting is written in:
// this machine's own when the value comes from there, else the hub's.
func layerWords(setting configengine.Setting) []string {
	if setting.Layer == configengine.LayerMachine {
		return []string{"--layer", string(configengine.LayerMachine)}
	}
	return nil
}

// settingCommand returns the command that sets setting, a key of the module of spec, from a shell in the hub's prime.
func settingCommand(spec configengine.Spec, setting configengine.Setting) string {
	words := append([]string{"lym", "config", spec.Name}, layerWords(setting)...)
	key := setting.Path
	if slices.Contains(spec.PerNameMaps, key) {
		key += ".<name>"
	}
	return strings.Join(append(words, "--set", "'"+key+"=<value>'"), " ")
}

// resetLabel labels the way back from the value of setting, empty when no layer holds one or it is the shipped one.
func resetLabel(setting configengine.Setting) string {
	switch {
	case setting.Layer == configengine.LayerMachine:
		return "drop this machine's value"
	case setting.Layer == configengine.LayerTemplate || !setting.Changed:
		return ""
	case !setting.HasShipped:
		return "remove"
	}
	return "back to shipped"
}

// setSettingWords returns the words that give setting the value the form holds.
func setSettingWords(_ configengine.Spec, setting configengine.Setting, form url.Values) ([]string, error) {
	if !form.Has("value") {
		return nil, errors.New("fill in value")
	}
	// A browser sends every line end of a text area as CRLF.
	value := strings.ReplaceAll(form.Get("value"), "\r\n", "\n")
	if value == setting.Value {
		return nil, errors.New("the key has that value already")
	}
	return []string{"--set", setting.Path + "=" + value}, nil
}

// resetSettingWords returns the words that take the value of setting out of its layer.
func resetSettingWords(spec configengine.Spec, setting configengine.Setting, _ url.Values) ([]string, error) {
	if resetLabel(setting) == "" {
		return nil, errors.New("the key has its shipped value already")
	}
	// An operator's registry is a whole file, and an entry of it that lacks a key does not load.
	if spec.SeedOnly && setting.HasShipped {
		return []string{"--set", setting.Path + "=" + setting.Shipped}, nil
	}
	return []string{"--unset", setting.Path}, nil
}

// checkSettingAction returns the request of a write of the config key the posted form names, in hub's own config.
// A key that its module does not mark as writable here is refused, naming the command that sets it.
func checkSettingAction(name string, spec actionSpec, hub Hub, form url.Values) (actionRequest, error) {
	module, found := configreg.Lookup(form.Get("module"))
	if !found {
		return actionRequest{}, fmt.Errorf("there is no config module %q; pick one from the menu", form.Get("module"))
	}
	moduleSpec := module.Spec()
	settings, err := configengine.Settings(hub.ConfigDirs, moduleSpec)
	// A value that does not expand comes beside the settings, and must not stop the write that repairs it.
	if err != nil && settings == nil {
		return actionRequest{}, fmt.Errorf("the %s config of this hub cannot be read: %w", module.Name, err)
	}
	path := form.Get("key")
	at := slices.IndexFunc(settings, func(setting configengine.Setting) bool { return setting.Path == path })
	if at < 0 {
		return actionRequest{}, fmt.Errorf("the %s config has no key %q; refresh the page for the ones it has", module.Name, path)
	}
	setting := settings[at]
	if !setting.Writable {
		return actionRequest{}, fmt.Errorf("%s is only shown here; set it in a shell in the hub's prime with %s",
			configengine.KeyName(module.Name, path), settingCommand(moduleSpec, setting))
	}
	words, err := spec.settingWords(moduleSpec, setting, form)
	if err != nil {
		return actionRequest{}, err
	}
	return actionRequest{
		name: name, owner: runproc.HubOwner, key: settingKey(module.Name, path), dir: hub.Prime,
		args: slices.Concat(spec.verb, []string{module.Name}, layerWords(setting), words, []string{"--why", ViewWhy}),
	}, nil
}
