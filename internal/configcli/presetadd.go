// presetadd.go fits a language row's preset to a hub that has other languages.
// The language's tests then become tiers of their own beside the others'.

package configcli

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/langtable"
)

const (
	// presetTierPrefix opens the gate key of a tier's mapping, before the tier's number.
	presetTierPrefix = "tiers.tier"
	// inertPathsKey is the gate key of the files no tier of the hub tests, whatever the tier's language.
	inertPathsKey = "inert_paths"
)

// hubPreset is a row's preset as one hub takes it.
type hubPreset struct {
	langtable.Preset
	// beside names the hub's other languages; empty for a hub that has none, which takes the row's preset as it stands.
	beside []string
	// tiers names the hub's tiers the preset writes, in order; nil when beside is empty.
	tiers []string
	// wholeHub names the preset's single-value keys outside the gate module, which act for every language;
	// nil when beside is empty.
	wholeHub []string
}

// presetForHub returns the preset of row as the hub whose board dir is board takes it.
// A hub with no other language takes the preset unchanged.
// Otherwise the language gets tiers of its own, each with its scoper and build.
// The gate keys that run the hub's lowest tier, itself or through a tier that covers it, list them too.
// The other languages keep their tiers and builds; a list both have holds the entries of both.
func presetForHub(board string, row langtable.Row) (hubPreset, error) {
	dirs := configengine.Dirs{Board: board}
	gate, err := gateslot.LoadConfig(dirs)
	if errors.Is(err, gateslot.ErrConfigAbsent) {
		return hubPreset{Preset: row.Preset}, nil
	}
	if err != nil {
		return hubPreset{}, err
	}
	fitted := hubPreset{beside: languagesBeside(gate, row.Name)}
	if len(fitted.beside) == 0 {
		return hubPreset{Preset: row.Preset}, nil
	}
	for _, part := range row.Preset {
		module, _ := configreg.Lookup(part.Module)
		spec := module.Spec()
		settings := slices.Clone(part.Settings)
		if spec.Name == gateslot.ConfigSpec().Name {
			settings, fitted.tiers = gateSettingsBeside(gate, row.Name, settings)
		}
		for i, setting := range settings {
			list := takesList(spec, setting)
			if !list && spec.Name != gateslot.ConfigSpec().Name {
				fitted.wholeHub = append(fitted.wholeHub, configengine.KeyName(spec.Name, setting.Key))
			}
			// The dotted lists are the gate keys' tiers, which already hold the hub's own.
			if !list || strings.Contains(setting.Key, ".") {
				continue
			}
			if settings[i], err = joinedWithHub(dirs, spec, setting); err != nil {
				return hubPreset{}, err
			}
		}
		fitted.Preset = append(fitted.Preset, langtable.PresetModule{Module: part.Module, Settings: settings})
	}
	return fitted, nil
}

// languagesBeside returns the names of the languages of gate's hub other than language.
// A row that lists no source extension and that no tier is of, such as a new hub's, is none.
func languagesBeside(gate gateslot.Config, language string) []string {
	var beside []string
	for _, row := range gate.HubLanguageRows() {
		hasTier := slices.ContainsFunc(gate.TierNumbers(), func(number int) bool {
			tier, err := gate.Tier(number)
			return err == nil && gate.LanguageOf(tier).Name == row.Name
		})
		if row.Name != language && (hasTier || len(row.Files.SourceExtensions) > 0) {
			beside = append(beside, row.Name)
		}
	}
	// A tier that names no scoper may still count another language's tests.
	for _, number := range gate.TierNumbers() {
		tier, err := gate.Tier(number)
		if err != nil {
			continue
		}
		if name := gate.TestedLanguage(tier); name != language && !slices.Contains(beside, name) {
			beside = append(beside, name)
		}
	}
	return beside
}

// gateSettingsBeside returns the gate settings of the preset of language for a hub that has other languages,
// and the names of the hub's tiers they write.
// The settings that act on every tier are left out.
// A hub whose gate.scoper names language keeps the gate.scoper and gate.build of the preset.
func gateSettingsBeside(gate gateslot.Config, language string, settings []langtable.PresetSetting) ([]langtable.PresetSetting, []string) {
	ownsHub := gate.Scoper == language
	var kept, perTier []langtable.PresetSetting
	var presetTiers []string
	for _, setting := range settings {
		number, _, isTier := cutTierKey(setting.Key)
		switch {
		case isTier && !slices.Contains(presetTiers, number):
			presetTiers = append(presetTiers, number)
		case !ownsHub && (setting.Key == gateslot.ScoperKey || setting.Key == gateslot.BuildKey):
			perTier = append(perTier, setting)
		}
	}
	numbers, added := tierNumbersFor(gate, language, len(presetTiers))
	for _, setting := range settings {
		number, leaf, isTier := cutTierKey(setting.Key)
		switch {
		case isTier:
			setting.Key = presetTierPrefix + strconv.Itoa(numbers[slices.Index(presetTiers, number)]) + leaf
			kept = append(kept, setting)
		case ownsHub && (setting.Key == gateslot.ScoperKey || setting.Key == gateslot.BuildKey),
			takesList(gateslot.ConfigSpec(), setting) && setting.Key != inertPathsKey:
			kept = append(kept, setting)
		}
	}
	tiers := make([]string, len(numbers))
	for i, number := range numbers {
		tiers[i] = "tier" + strconv.Itoa(number)
		for _, setting := range perTier {
			kept = append(kept, langtable.PresetSetting{Key: presetTierPrefix + strconv.Itoa(number) + "." + setting.Key, Value: setting.Value})
		}
	}
	return append(kept, gateKeysWith(gate, added)...), tiers
}

// cutTierKey splits a gate key of a tier into the tier's number and the rest of the key, such as ".dir" or "".
// isTier is false for any other key.
func cutTierKey(key string) (number, leaf string, isTier bool) {
	rest, isTier := strings.CutPrefix(key, presetTierPrefix)
	if !isTier {
		return "", "", false
	}
	number, leaf, dotted := strings.Cut(rest, ".")
	if dotted {
		leaf = "." + leaf
	}
	return number, leaf, true
}

// tierNumbersFor returns the numbers of count tiers of language in gate's hub,
// and those of them to put under the gate keys: each new one, and each that no gate key lists.
// The tiers the hub has of the language come first, so writing a preset again adds none.
// A manual tier and the one numbered for a billed tier are never taken.
// A new tier gets a number above every declared one, and never the number kept for a billed tier.
func tierNumbersFor(gate gateslot.Config, language string, count int) (numbers, added []int) {
	next := 0
	for _, number := range gate.TierNumbers() {
		next = number + 1
		tier, err := gate.Tier(number)
		if err != nil || number == gateslot.BilledTier || tier.Manual ||
			gate.TestedLanguage(tier) != language || len(numbers) == count {
			continue
		}
		numbers = append(numbers, number)
		listed := false
		for _, key := range gate.Gates {
			listed = listed || slices.Contains(key.Tiers, number)
		}
		if !listed {
			added = append(added, number)
		}
	}
	for ; len(numbers) < count; next++ {
		if next != gateslot.BilledTier {
			numbers, added = append(numbers, next), append(added, next)
		}
	}
	return numbers, added
}

// runsTier reports whether a run of the tier numbered number runs the tests of the tier numbered target:
// it is that tier, or covers it, directly or through another covered tier.
func runsTier(gate gateslot.Config, number, target int) bool {
	if number == target {
		return true
	}
	tier, err := gate.Tier(number)
	return err == nil && slices.ContainsFunc(tier.Covers, func(covered int) bool { return runsTier(gate, covered, target) })
}

// gateKeysWith returns the settings that add the tiers numbered added to the gate keys that run the hub's lowest tier.
// A key runs it when it lists it or a tier that covers it.
// A key of scope marked is left out, since it runs marked tests alone.
// So is the hardener's live key, whose copies run one tier.
func gateKeysWith(gate gateslot.Config, added []int) []langtable.PresetSetting {
	lowest := 0
	if declared := gate.TierNumbers(); len(declared) > 0 {
		lowest = declared[0]
	}
	var settings []langtable.PresetSetting
	for _, name := range slices.Sorted(maps.Keys(gate.Gates)) {
		key := gate.Gates[name]
		missing := slices.DeleteFunc(slices.Clone(added), func(number int) bool { return slices.Contains(key.Tiers, number) })
		runsLowest := slices.ContainsFunc(key.Tiers, func(number int) bool { return runsTier(gate, number, lowest) })
		if len(missing) == 0 || key.Scope == gateslot.ScopeMarked || name == hardenshed.LiveGateKey || !runsLowest {
			continue
		}
		tiers := make([]string, 0, len(key.Tiers)+len(missing))
		for _, number := range slices.Concat(key.Tiers, missing) {
			tiers = append(tiers, strconv.Itoa(number))
		}
		settings = append(settings, langtable.PresetSetting{
			Key: gateslot.GatesKey + "." + name + ".tiers", Value: "[" + strings.Join(tiers, ", ") + "]",
		})
	}
	return settings
}

// takesList reports whether the key of setting, a key of the module spec, holds a list:
// its preset value is one, or the module composes the layers a list there names.
func takesList(spec configengine.Spec, setting langtable.PresetSetting) bool {
	composes := spec.Overlay.Compose != nil && setting.Key == spec.Overlay.Selector
	return composes || strings.HasPrefix(setting.Value, "[")
}

// joinedWithHub returns setting with the entries the hub already holds at its top-level key first, each entry once.
// Its value is always a list, so a layer it names covers the files of its own language alone.
func joinedWithHub(dirs configengine.Dirs, spec configengine.Spec, setting langtable.PresetSetting) (langtable.PresetSetting, error) {
	held, _, _, err := configengine.TopLevelValue(dirs, spec, setting.Key)
	if err != nil {
		return langtable.PresetSetting{}, err
	}
	var own any
	if err := yaml.Unmarshal([]byte(setting.Value), &own); err != nil {
		return langtable.PresetSetting{}, fmt.Errorf("the preset's %s: %w", configengine.KeyName(spec.Name, setting.Key), err)
	}
	list := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	var entries []string
	for _, entry := range slices.Concat(listEntries(held), listEntries(own)) {
		if !slices.Contains(entries, entry) {
			entries = append(entries, entry)
			list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: entry})
		}
	}
	rendered, err := yaml.Marshal(list)
	if err != nil {
		return langtable.PresetSetting{}, err
	}
	setting.Value = strings.TrimSpace(string(rendered))
	return setting, nil
}

// listEntries returns the entries of value, a decoded YAML list of texts or one text.
// An empty text and a null have none.
func listEntries(value any) []string {
	switch value := value.(type) {
	case string:
		if value != "" {
			return []string{value}
		}
	case []any:
		entries := make([]string, len(value))
		for i, entry := range value {
			entries[i] = fmt.Sprint(entry)
		}
		return entries
	}
	return nil
}
