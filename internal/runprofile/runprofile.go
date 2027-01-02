// runprofile.go holds the profiles.yaml template and its layered-load spec.
// It also holds the loader and lookups of the hub's run profiles and each recipe's default profile.

package runprofile

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// ModuleName is the config module name of the profiles file, profiles.yaml.
const ModuleName = "profiles"

// RefuseAccountSetting refuses keys, the settings of module, that carry an account key in the beam module.
// An entry holds its account in its own account field, so neither a run profile nor an entry's run settings carries it.
// beam.task_account is set only in the prime's or a beam's beam.yaml.
// The refusal is marked configengine.ErrInvalid and names the way forward.
func RefuseAccountSetting(module string, keys map[string]any) error {
	if module != beamsetting.Module {
		return nil
	}
	if _, carried := keys[beamsetting.TaskAccountKey]; carried {
		return configengine.MarkInvalid(fmt.Errorf(
			"key %s is set only in the prime's or a beam's beam.yaml; way forward: drop the key, and set it with `lym config beam --set %s=<value>` in that worktree, or set the entry's account with `lym board upsert`",
			configengine.KeyName(beamsetting.Module, beamsetting.TaskAccountKey), beamsetting.TaskAccountKey))
	}
	if _, carried := keys[beamsetting.AccountKey]; !carried {
		return nil
	}
	return configengine.MarkInvalid(fmt.Errorf(
		"key %s is an entry's account field, never a setting; way forward: drop the key, and set the entry's account with `lym board upsert` or `lym board promote --account`",
		configengine.KeyName(beamsetting.Module, beamsetting.AccountKey)))
}

// DefaultsEntry is the reserved top-level entry of profiles.yaml.
// It maps a recipe name to the profile a task of that recipe takes when it names none.
const DefaultsEntry = "defaults"

// SpeedProfile names the template's profile of a small change that needs no review.
const SpeedProfile = "speed"

// LightProfile names the template's profile of an ordinary change.
// A discussed task that names no profile takes it, since its Discussion already reviewed the design.
const LightProfile = "light"

// SolidProfile names the template's profile of a change that needs more review.
const SolidProfile = "solid"

// LeanProfile names the template's darn-only profile for a small change its task describes in full.
// A Sonnet writer makes the change, and a Sonnet reviewer gives it one plain review.
const LeanProfile = "lean"

// DocsProfile names the template's darn-only profile for documentation changes.
// Its writer writes no report.
const DocsProfile = "docs"

// ResearchProfile names the template's darn-only profile for studies, benches and spikes.
// Its writer commits the study's report under the research directory.
const ResearchProfile = "research"

// GroundworkProfile names the template's darn-only profile for a study of whether something can and should be built.
// Its run lands no code, and its report becomes the body of the task's board entry.
const GroundworkProfile = "groundwork"

// DriverProfile names the template's darn-only profile for trials, walks and test drives against a real hub.
// Its Sonnet writer commits a report of what it ran and recorded under the research directory.
const DriverProfile = "driver"

// EvaluationProfile names the template's darn-only profile for a task that evaluates a project's approved goal.
// Its run lands no code: it tries the result, answers each check and files notes.
const EvaluationProfile = "evaluation"

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the seed content of profiles.yaml.
// It holds the starting profiles and defaults written to a hub when the file is absent.
func ConfigTemplate() string {
	return configTemplate
}

// ConfigSpec returns the module's layered-load spec.
// It is hub-wide.
// Each profile, like the defaults entry, is one whole entry set from a JSON object.
// A dotted key sets one value below an entry instead.
// No entry is open to the local layer:
// each template entry is cross-pair, since every pair naming it reads it.
// The hub view only shows the entries, since a profile may hold any run setting, an approval skipped among them.
func ConfigSpec() configengine.Spec {
	entries := templateEntries()
	categories := make(map[string]configengine.Category, len(entries))
	var shown []string
	for name := range entries {
		categories[name] = configengine.CategoryCrossPair
		shown = append(shown, name)
	}
	return configengine.Spec{
		Name:         ModuleName,
		Template:     []byte(ConfigTemplate()),
		HubWide:      true,
		WholeEntries: true,
		JSONEntries:  true,
		SeedOnly:     true,
		Categories:   categories,
		HubView:      configengine.HubViewKeys{Shown: shown},
	}
}

// templateEntries returns the embedded template's top-level entries, each profile and the defaults entry, decoded.
func templateEntries() map[string]any {
	var entries map[string]any
	if err := yaml.Unmarshal([]byte(ConfigTemplate()), &entries); err != nil {
		panic(fmt.Sprintf("runprofile: parse the embedded template: %v", err))
	}
	return entries
}

// Profile maps a recipe name to that recipe's settings:
// module name to a mapping of that module's config keys, the shape of a board task's run_settings.
type Profile map[string]map[string]any

// Profiles holds the hub's run profiles by name.
// Defaults holds the profile name each recipe takes when a task names none.
type Profiles struct {
	ByName   map[string]Profile
	Defaults map[string]string
}

// Names returns the profile names in sorted order.
func (p Profiles) Names() []string {
	return slices.Sorted(maps.Keys(p.ByName))
}

// Lookup returns the named profile.
func (p Profiles) Lookup(name string) (Profile, error) {
	profile, ok := p.ByName[name]
	if !ok {
		return nil, fmt.Errorf("unknown run profile %q (known: %s); way forward: name a known profile in the task's profile field, or add %s with \"lym config profiles --set %s='<json object>'\" from the hub's prime worktree", name, strings.Join(p.Names(), ", "), configengine.KeyName(ModuleName, name), name)
	}
	return profile, nil
}

// recipeRename names a recipe's former name and the name that replaced it.
type recipeRename struct {
	from, to string
}

// formerArrasRecipe names the arras recipe's former name, jacquard, as a profile block key and a defaults key.
const formerArrasRecipe = "jacquard"

// recipeRenames lists every recipe lym renamed.
// No recipe carries a from name, so a block or defaults entry keyed by one is refused, never read.
var recipeRenames = []recipeRename{{from: "loom", to: shedrun.RecipeTapestry}, {from: formerArrasRecipe, to: shedrun.RecipeArras}}

// renameWayForward is the way forward of a refusal that finds a recipe held only under its former name.
const renameWayForward = `rename the block or entry to the recipe's current name by hand, with "lym config profiles" from the hub's prime worktree`

// heldFormerName returns the first former name of recipe that entries holds as a key, and reports whether one exists.
func heldFormerName[V any](entries map[string]V, recipe string) (string, bool) {
	for _, rename := range recipeRenames {
		if rename.to != recipe {
			continue
		}
		if _, held := entries[rename.from]; held {
			return rename.from, true
		}
	}
	return "", false
}

// Block returns the named profile's settings for recipe, module name to keys, and whether the profile holds them.
// An unknown name holds none.
func (p Profiles) Block(name, recipe string) (map[string]any, bool, error) {
	profile := p.ByName[name]
	if settings, held := profile[recipe]; held {
		return settings, true, nil
	}
	if former, held := heldFormerName(profile, recipe); held {
		return nil, false, fmt.Errorf("run profile %q holds no %s block but a %s block, the recipe's former name; way forward: %s", name, recipe, former, renameWayForward)
	}
	return nil, false, nil
}

// Settings returns the named profile's settings for recipe, module name to keys.
func (p Profiles) Settings(name, recipe string) (map[string]any, error) {
	profile, err := p.Lookup(name)
	if err != nil {
		return nil, err
	}
	settings, held, err := p.Block(name, recipe)
	if err != nil {
		return nil, err
	}
	if !held {
		return nil, fmt.Errorf("run profile %q holds no %s block (it covers: %s); way forward: name a profile that covers %s in the task's profile field, or add a %s block, %s, with \"lym config profiles\" from the hub's prime worktree", name, recipe, strings.Join(slices.Sorted(maps.Keys(profile)), ", "), recipe, recipe, configengine.KeyName(ModuleName, name+"."+recipe))
	}
	return settings, nil
}

// Default returns the profile name recipe takes when a task names none, empty when the hub names no default for it.
func (p Profiles) Default(recipe string) (string, error) {
	if name, ok := p.Defaults[recipe]; ok {
		return name, nil
	}
	if former, held := heldFormerName(p.Defaults, recipe); held {
		return "", fmt.Errorf("the run profiles' %s hold no %s entry but a %s entry, the recipe's former name; way forward: %s", configengine.KeyName(ModuleName, DefaultsEntry), recipe, former, renameWayForward)
	}
	return "", nil
}

// TaskProfile returns the profile name a task's run takes: named, when the task names one.
// A discussed task that names none takes LightProfile when that profile holds a block for recipe.
// Its Discussion already reviewed the design, so the extra review a heavier default buys is spent twice.
// Any other task takes recipe's default, empty when the hub names no default for it.
func (p Profiles) TaskProfile(named, recipe string, discussed bool) (string, error) {
	if named != "" {
		return named, nil
	}
	if discussed {
		_, held, err := p.Block(LightProfile, recipe)
		if err != nil {
			return "", err
		}
		if held {
			return LightProfile, nil
		}
	}
	return p.Default(recipe)
}

// Load reads the hub's run profiles through the layer stack under dirs.
// The merged layers are never filled from the template.
// A profile removed from the file therefore stays removed;
// with no layer file present the template's profiles are returned.
// Each profile must be a mapping of recipe name to a mapping of module name to a mapping of keys,
// and each default must name a profile holding a block for its recipe.
func Load(dirs configengine.Dirs) (Profiles, error) {
	stack, err := configengine.StackLayers(dirs, ConfigSpec())
	if err != nil {
		return Profiles{}, fmt.Errorf("runprofile: %w", err)
	}
	document, source := stack.Doc, "the merged layers"
	if len(stack.Layers) == 0 {
		document, source = []byte(ConfigTemplate()), "the profiles template"
	}
	return decode(document, source)
}

// decode parses a profiles document into Profiles, an empty or comments-only document yielding none.
// source names the document in an error.
func decode(document []byte, source string) (Profiles, error) {
	profiles := Profiles{ByName: map[string]Profile{}, Defaults: map[string]string{}}
	var raw map[string]any
	if err := yaml.NewDecoder(bytes.NewReader(document)).Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return profiles, nil
		}
		return Profiles{}, configengine.MarkInvalid(fmt.Errorf("runprofile: parse %s: %w", source, err))
	}
	for name, value := range raw {
		if name == "" {
			return Profiles{}, configengine.MarkInvalid(fmt.Errorf("runprofile: %s: a profile name must not be empty", source))
		}
		if name == DefaultsEntry {
			continue
		}
		profile, err := decodeProfile(name, value)
		if err != nil {
			return Profiles{}, configengine.MarkInvalid(fmt.Errorf("runprofile: %s: %w; way forward: give each profile one block per recipe, recipe name to module name to keys, with \"lym config profiles\"", source, err))
		}
		profiles.ByName[name] = profile
	}
	if value, ok := raw[DefaultsEntry]; ok {
		defaults, err := decodeDefaults(value, profiles)
		if err != nil {
			return Profiles{}, configengine.MarkInvalid(fmt.Errorf("runprofile: %s: %w; way forward: map each recipe to a profile that covers it under %s with \"lym config profiles\"", source, err, configengine.KeyName(ModuleName, DefaultsEntry)))
		}
		profiles.Defaults = defaults
	}
	return profiles, nil
}

// decodeProfile checks that value, the profile called name, is a mapping of recipe name to settings, and returns it.
// Each recipe's settings must be a mapping of module name to a mapping of keys, and they carry no beam account.
func decodeProfile(name string, value any) (Profile, error) {
	recipes, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("profile %q must be a mapping of recipe name to settings", name)
	}
	profile := make(Profile, len(recipes))
	for recipe, settings := range recipes {
		modules, ok := settings.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("profile %q: recipe %q must be a mapping of module name to keys", name, recipe)
		}
		for module, keys := range modules {
			moduleKeys, ok := keys.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("profile %q: recipe %q: module %q must be a mapping of keys", name, recipe, module)
			}
			if err := RefuseAccountSetting(module, moduleKeys); err != nil {
				return nil, fmt.Errorf("profile %q: recipe %q: %w", name, recipe, err)
			}
		}
		profile[recipe] = modules
	}
	return profile, nil
}

// decodeDefaults checks that value is a mapping of recipe name to profile name, and returns it.
// Each named profile must hold a block for its recipe.
// The value is the DefaultsEntry entry, which is never read as a profile.
func decodeDefaults(value any, profiles Profiles) (map[string]string, error) {
	entries, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a mapping of recipe name to profile name", DefaultsEntry)
	}
	defaults := make(map[string]string, len(entries))
	for recipe, entry := range entries {
		name, ok := entry.(string)
		if !ok {
			return nil, fmt.Errorf("%s: recipe %q must name a profile", DefaultsEntry, recipe)
		}
		profile, ok := profiles.ByName[name]
		if !ok {
			return nil, fmt.Errorf("%s: recipe %q names unknown profile %q", DefaultsEntry, recipe, name)
		}
		if _, ok := profile[recipe]; !ok {
			return nil, fmt.Errorf("%s: recipe %q names profile %q, which holds no %s block", DefaultsEntry, recipe, name, recipe)
		}
		defaults[recipe] = name
	}
	return defaults, nil
}
