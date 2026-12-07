package languageconfig

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

// moduleName is the language module's own configreg name, the Name of the spec ConfigSpec returns.
const moduleName = "language"

// skillsKey is the key holding the skills every code role loads.
const skillsKey = "skills"

// retiredVerifyTiersKey is the retired language.yaml key for verify tiers; gate.tiers replaces it.
const retiredVerifyTiersKey = "verify_tiers"

// renameToolsKey is the key holding the hub's structure-aware rename tools.
const renameToolsKey = "rename_tools"

// renameChecksKey is the key holding the commands that prove the hub's rename tools run.
const renameChecksKey = "rename_checks"

// RenameChecksKeyName returns the full name of the language.yaml key holding the rename checks, as a refusal cites it.
func RenameChecksKeyName() string {
	return configengine.KeyName(moduleName, renameChecksKey)
}

// wayForward is the clause every content failure ends with.
const wayForward = `; way forward: fix it with "lym config language" from the prime`

// ErrUnusable marks a content failure of language.yaml whose error already carries its own way forward.
var ErrUnusable = errors.New("language config unusable")

// config holds language.yaml's list keys as raw nodes, so Load can check their YAML shape.
type config struct {
	Skills       yaml.Node `yaml:"skills"`
	RenameTools  yaml.Node `yaml:"rename_tools"`
	RenameChecks yaml.Node `yaml:"rename_checks"`
}

// Language is the hub's resolved language.yaml.
// Every list is in file order and never nil.
type Language struct {
	// Skills are the skills every code role loads after its own.
	Skills []string
	// RenameTools are the hub's structure-aware rename tools, one rule per language naming the tool and how to run it.
	RenameTools []string
	// RenameChecks are shell commands that each exit 0 only when a rename tool the rules name runs on this machine.
	RenameChecks []string
}

// ConfigSpec returns the language module's layered-load spec.
// The skill and rename tool lists are classed as configengine.CategoryGuard,
// and the rename checks, which run commands, as configengine.CategoryExecutable,
// so a local override holding any key is refused.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     moduleName,
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		Categories: map[string]configengine.Category{
			skillsKey:       configengine.CategoryGuard,
			renameToolsKey:  configengine.CategoryGuard,
			renameChecksKey: configengine.CategoryExecutable,
		},
		RetiredKeys: map[string]configengine.Category{
			retiredVerifyTiersKey: configengine.CategoryGuard,
		},
		RetiredWayForward: map[string]string{
			retiredVerifyTiersKey: `set the verify tiers in gate.yaml with "lym config gate" from the prime`,
		},
	}
}

// Load resolves the hub's language.yaml through the layer stack under dirs, each list in file order and repeats kept.
// An empty dirs.Board resolves every list empty without reading any file;
// an absent hub language.yaml resolves the template's empty lists.
// A content failure returns an error marked configengine.ErrInvalid that wraps ErrUnusable.
// The error names the failing key where there is one, and it ends with the way forward.
// Any other failure, such as an unreadable file, is returned unwrapped.
func Load(dirs configengine.Dirs) (Language, error) {
	if dirs.Board == "" {
		return Language{Skills: []string{}, RenameTools: []string{}, RenameChecks: []string{}}, nil
	}
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		if errors.Is(err, configengine.ErrInvalid) {
			return Language{}, unusable("", err.Error())
		}
		return Language{}, err
	}

	var cfg config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Language{}, unusable("", err.Error())
	}
	skills, err := stringList(skillsKey, cfg.Skills)
	if err != nil {
		return Language{}, err
	}
	tools, err := stringList(renameToolsKey, cfg.RenameTools)
	if err != nil {
		return Language{}, err
	}
	// An entry renders as one bullet line, so a line break would split it.
	for _, entry := range tools {
		if strings.ContainsAny(entry, "\r\n") {
			return Language{}, unusable(renameToolsKey, fmt.Sprintf("entry %q holds a line break", entry))
		}
	}
	checks, err := stringList(renameChecksKey, cfg.RenameChecks)
	if err != nil {
		return Language{}, err
	}
	return Language{Skills: skills, RenameTools: tools, RenameChecks: checks}, nil
}

// stringList returns node's entries in order when it is a list of non-empty strings without surrounding whitespace.
// A violation returns the marked content-failure error naming key.
func stringList(key string, node yaml.Node) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, unusable(key, "must be a list of strings")
	}
	list := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
			return nil, unusable(key, "must be a list of strings")
		}
		if item.Value == "" {
			return nil, unusable(key, "holds an empty entry")
		}
		if item.Value != strings.TrimSpace(item.Value) {
			return nil, unusable(key, fmt.Sprintf("entry %q carries leading or trailing whitespace", item.Value))
		}
		list = append(list, item.Value)
	}
	return list, nil
}

// BulletListValue renders entries as the value every rename_tools marker takes:
// each entry verbatim and in order as a "- " bullet line, or "none" for an empty list.
func BulletListValue(entries []string) string {
	if len(entries) == 0 {
		return "none"
	}
	lines := make([]string, len(entries))
	for i, entry := range entries {
		lines[i] = "- " + entry
	}
	return strings.Join(lines, "\n")
}

// unusable returns the marked content-failure error with detail and the way forward, naming key when it is not empty.
func unusable(key, detail string) error {
	if key == "" {
		return configengine.MarkInvalid(fmt.Errorf("language config: %s (%w)%s", detail, ErrUnusable, wayForward))
	}
	return configengine.MarkInvalid(fmt.Errorf("language config: %s: %s (%w)%s", key, detail, ErrUnusable, wayForward))
}
