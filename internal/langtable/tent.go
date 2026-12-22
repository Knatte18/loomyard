// tent.go declares a row's tent block and parses it.
// The block holds the variables a tented start of a hub of the row sets.

package langtable

import (
	"fmt"
	"slices"
	"strings"
)

// Tent are the facts about the tented starts of a hub of one language.
type Tent struct {
	// Settings map the name of each environment variable every tented start of the hub sets to its value.
	// They place what a build or package tool writes where a confined process may write it.
	// A value may open with AgentCachePlaceholder, which lym fills with the hub's agent cache directory.
	// It may instead open with ~/, which names a path under the home directory of the start's user.
	// It is nil for a language whose tented starts set none.
	Settings map[string]string
}

// AgentCachePlaceholder stands in a tent setting's value for the hub's agent cache directory.
const AgentCachePlaceholder = "{agent_cache}"

// tentFile is a row's tent block as it is spelled, each setting a NAME=value entry.
type tentFile struct {
	Settings []string `yaml:"settings"`
}

// parseTent resolves a row's tent settings into variable names and values.
// It refuses an entry that is not NAME=value and a name given twice.
// It refuses a placeholder other than AgentCachePlaceholder, and that one anywhere but as a value's first path component.
// It refuses a value with a .. path component, so a value under the agent cache never leaves it.
func parseTent(spelled tentFile) (Tent, error) {
	if len(spelled.Settings) == 0 {
		return Tent{}, nil
	}
	settings := make(map[string]string, len(spelled.Settings))
	for _, setting := range spelled.Settings {
		name, value, ok := strings.Cut(setting, "=")
		if !ok || name == "" {
			return Tent{}, fmt.Errorf("its tent setting %q; want NAME=value", setting)
		}
		if _, repeated := settings[name]; repeated {
			return Tent{}, fmt.Errorf("its tent settings name %s twice; want each variable once", name)
		}
		for _, placeholder := range placeholderPattern.FindAllString(value, -1) {
			if placeholder != AgentCachePlaceholder {
				return Tent{}, fmt.Errorf("its tent setting %q holds the placeholder %s; want only %s", setting, placeholder, AgentCachePlaceholder)
			}
		}
		if strings.Contains(value, AgentCachePlaceholder) {
			rest, opens := strings.CutPrefix(value, AgentCachePlaceholder)
			if !opens || (rest != "" && !strings.HasPrefix(rest, "/")) || strings.Contains(rest, AgentCachePlaceholder) {
				return Tent{}, fmt.Errorf("its tent setting %q; want %s only at the value's start, followed by its end or a /",
					setting, AgentCachePlaceholder)
			}
		}
		if slices.Contains(strings.Split(value, "/"), "..") {
			return Tent{}, fmt.Errorf("its tent setting %q holds a .. path component; want a path without one", setting)
		}
		settings[name] = value
	}
	return Tent{Settings: settings}, nil
}
