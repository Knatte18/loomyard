// entries_implementer.go implements the "Implementer" registry entry.
// It builds a recipe's implementer row with the engine that a config setting names.
// It also holds the closed table of implementer engines the setting chooses from.

package shedrecipe

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// implementerSettingKey is the row Config key holding the `module.key` reference of the setting that names the implementer.
const implementerSettingKey = "implementer_setting"

// implementers maps each value the implementer setting may hold to the Constructor that builds the implementer row.
// Every implementer builds the same row with the same edges, so a choice never skips a row or enters one conditionally.
var implementers = map[string]Constructor{
	"webster": websterEntry,
	"weaver":  weaverEntry,
}

// implementerEntry is the Constructor for the "Implementer" registry row.
// It reads the setting that the row's implementer_setting key names, through Env.Setting.
// It builds the row with that implementer's Constructor, which gets every other key of the row's Config.
// The built row runs the format step once it reports Done.
// It refuses a row whose implementer_setting is absent, empty or not a string.
// It also refuses a setting that holds anything but one implementer name.
// Each refusal names the way forward.
func implementerEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if raw, present := cfg[implementerSettingKey]; present {
		text, isString := raw.(string)
		if !isString {
			return nil, fmt.Errorf("shedrecipe: Implementer: row %q: config key %q holds %#v, want a module.key string; way forward: set %s to a module.key string such as %q", row.Name, implementerSettingKey, raw, implementerSettingKey, "arras.implementer")
		}
		if text == "" {
			return nil, fmt.Errorf("shedrecipe: Implementer: row %q: config key %q is empty; way forward: set %s to the module.key setting naming the implementer, such as %q", row.Name, implementerSettingKey, implementerSettingKey, "arras.implementer")
		}
	}
	value, ref, named, err := readSetting("Implementer", row, cfg, implementerSettingKey, env)
	if err != nil {
		return nil, err
	}
	if !named {
		return nil, fmt.Errorf("shedrecipe: Implementer: row %q: config key %q is absent; way forward: set %s to the module.key setting naming the implementer, such as %q", row.Name, implementerSettingKey, implementerSettingKey, "arras.implementer")
	}
	name, _ := value.(string)
	build, ok := implementers[name]
	if !ok {
		accepted := strings.Join(slices.Sorted(maps.Keys(implementers)), ", ")
		return nil, fmt.Errorf("shedrecipe: Implementer: row %q: setting %q (%s) holds %#v, want one of %s; way forward: run \"lym config %s --set %s=<implementer>\" with one of %s", row.Name, ref.Text, ref, value, accepted, ref.Module, ref.Key, accepted)
	}
	rest := maps.Clone(cfg)
	delete(rest, implementerSettingKey)
	producer, err := build(row, rest, env)
	if err != nil {
		return nil, err
	}
	return formatWhenDone(producer, row, env), nil
}

// formatWhenDone returns a build row's producer with the format step run once it reports Done.
// An env with no format step or no merge base reader gets producer back.
func formatWhenDone(producer shedengine.ShedProducer, row RowIdentity, env Env) shedengine.ShedProducer {
	if env.FormatStep == nil || env.VerifyMergeBase == nil {
		return producer
	}
	return loomshed.WithFormatStepOnDone(producer, row.Name, env.VerifyMergeBase, env.FormatStep, env.NotifyParent)
}
