// preset.go parses a row's preset: the hub config a new hub of the language starts from.

package langtable

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Preset is the hub config a new hub of one language starts from, module by module in file order.
// A row with no preset holds none.
type Preset []PresetModule

// PresetModule is the part of a preset that one config module holds.
type PresetModule struct {
	// Module is the config module's name, such as gate.
	Module string
	// Settings are the module's keys and their values, in file order.
	Settings []PresetSetting
}

// PresetSetting is one config key of a preset and the value it takes.
type PresetSetting struct {
	// Key is the dotted key inside the module, such as tiers.tier0.
	Key string
	// Value is the value as a config set takes it: a scalar's text, or a mapping or list as one flow YAML node.
	Value string
}

// Keys returns the module's dotted keys in file order.
func (m PresetModule) Keys() []string {
	keys := make([]string, len(m.Settings))
	for i, setting := range m.Settings {
		keys[i] = setting.Key
	}
	return keys
}

// parsePreset reads a row's spelled preset: a mapping of module names, each to a mapping of dotted keys and their values.
// An absent preset is none.
// It refuses any other shape, an empty name, a module or a key named twice and a module with no key.
// It also refuses a null value and a quoted scalar value.
func parsePreset(spelled yaml.Node) (Preset, error) {
	if spelled.Kind == 0 {
		return nil, nil
	}
	if spelled.Kind != yaml.MappingNode {
		return nil, errors.New("its preset is no mapping; want a mapping of config module names, each to its dotted keys and their values")
	}
	var preset Preset
	for i := 0; i < len(spelled.Content); i += 2 {
		name, keys := spelled.Content[i], spelled.Content[i+1]
		if strings.TrimSpace(name.Value) == "" {
			return nil, errors.New("its preset names a module with no name; want each module named")
		}
		if keys.Kind != yaml.MappingNode || len(keys.Content) == 0 {
			return nil, fmt.Errorf("its preset module %s holds no mapping of keys; want one or more dotted keys and their values", name.Value)
		}
		for _, earlier := range preset {
			if earlier.Module == name.Value {
				return nil, fmt.Errorf("its preset names the module %s twice; want each module once", name.Value)
			}
		}
		module := PresetModule{Module: name.Value}
		for j := 0; j < len(keys.Content); j += 2 {
			setting, err := parsePresetSetting(name.Value, keys.Content[j], keys.Content[j+1])
			if err != nil {
				return nil, err
			}
			for _, earlier := range module.Settings {
				if earlier.Key == setting.Key {
					return nil, fmt.Errorf("its preset names the key %s.%s twice; want each key once", name.Value, setting.Key)
				}
			}
			module.Settings = append(module.Settings, setting)
		}
		preset = append(preset, module)
	}
	return preset, nil
}

// parsePresetSetting reads one key of a preset module and renders its value as a config set takes it.
// A mapping or a list is rendered as one flow YAML node, with its comments dropped and its scalars' quoting kept.
func parsePresetSetting(module string, key, value *yaml.Node) (PresetSetting, error) {
	if strings.TrimSpace(key.Value) == "" {
		return PresetSetting{}, fmt.Errorf("its preset module %s names a key with no name; want each key named", module)
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			return PresetSetting{}, fmt.Errorf("its preset key %s.%s holds no value; want a scalar, a list or a mapping", module, key.Value)
		}
		if value.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			return PresetSetting{}, fmt.Errorf("its preset key %s.%s holds a quoted scalar, which a config set reads as its bare text; "+
				"want it unquoted, or as a |- block scalar where YAML cannot hold it unquoted", module, key.Value)
		}
		return PresetSetting{Key: key.Value, Value: value.Value}, nil
	case yaml.MappingNode, yaml.SequenceNode:
		toFlow(value)
		rendered, err := yaml.Marshal(value)
		if err != nil {
			return PresetSetting{}, fmt.Errorf("its preset key %s.%s: %w", module, key.Value, err)
		}
		return PresetSetting{Key: key.Value, Value: strings.TrimSpace(string(rendered))}, nil
	}
	return PresetSetting{}, fmt.Errorf("its preset key %s.%s holds an alias or a document; want a scalar, a list or a mapping", module, key.Value)
}

// toFlow sets every mapping and list at or under node to flow style and drops every comment there.
// A comment inside a flow node renders as invalid YAML.
func toFlow(node *yaml.Node) {
	if node.Kind == yaml.MappingNode || node.Kind == yaml.SequenceNode {
		node.Style = yaml.FlowStyle
	}
	node.HeadComment, node.LineComment, node.FootComment = "", "", ""
	for _, child := range node.Content {
		toFlow(child)
	}
}
