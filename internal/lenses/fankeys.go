// fankeys.go holds the per-round fan grammar that a module's review fan keys share.
// It defines FanList, FanShapeError, and ValidateFanKeys, which resolves each named fan through lenses.yaml.

package lenses

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

// FanList is the value of a fan key: a list of fan names, one per round, whose last entry serves every later round.
// An empty entry runs its round solo, or with the single fixer.
// A YAML scalar loads as a list of one.
type FanList []string

// FanShapeError reports a fan key whose value is neither a scalar nor a sequence of scalars.
// Line is the value's line in the file.
type FanShapeError struct {
	Line int
}

// Error implements error and names the line of the refused value.
func (e *FanShapeError) Error() string {
	return fmt.Sprintf(`value at line %d is neither a fan name nor a list of fan names; set the key to a fan name, or to a list of fan names, with "" for a solo or single round`, e.Line)
}

// UnmarshalYAML accepts a scalar, or a sequence whose entries are all scalars.
func (l *FanList) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*l = FanList{node.Value}
		return nil
	case yaml.SequenceNode:
		fans := make(FanList, 0, len(node.Content))
		for _, entry := range node.Content {
			if entry.Kind != yaml.ScalarNode {
				return &FanShapeError{Line: entry.Line}
			}
			fans = append(fans, entry.Value)
		}
		*l = fans
		return nil
	default:
		return &FanShapeError{Line: node.Line}
	}
}

// FanKey pairs the name of a config key with the FanList it holds.
type FanKey struct {
	Key  string
	Fans FanList
}

// ValidateFanKeys checks that each of keys holds a non-empty list,
// and that each non-empty entry names a fan that resolves through lenses.yaml under dirs.
// A lens or fan that only the template defines counts too.
// module is the config module the keys belong to, as the returned error names them.
// With every entry empty, lenses.yaml is never read.
func ValidateFanKeys(dirs configengine.Dirs, module string, keys []FanKey) error {
	var loadedConfig *Config
	for _, fan := range keys {
		if len(fan.Fans) == 0 {
			return fmt.Errorf(`config key %q: the list is empty; write "" to run the round solo or with the single fixer`, configengine.KeyName(module, fan.Key))
		}
		for i, name := range fan.Fans {
			if name == "" {
				continue
			}
			if loadedConfig == nil {
				loaded, err := Load(dirs)
				if err != nil {
					return fmt.Errorf("config key %q: %w; fix lenses.yaml, or set the key to empty to run the segment solo", configengine.KeyName(module, fan.Key), err)
				}
				loadedConfig = &loaded
			}
			if _, err := ResolveFan(*loadedConfig, name); err != nil {
				return fmt.Errorf(`config key %q entry %d: %w; define the fan in lenses.yaml, or set the entry to ""`, configengine.KeyName(module, fan.Key), i+1, err)
			}
		}
	}
	return nil
}
