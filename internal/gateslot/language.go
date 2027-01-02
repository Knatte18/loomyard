// language.go reads the languages a gate config lists and the language each tier is of.
// A view reads the config as one of those languages.

package gateslot

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// LanguageEntry is what a hub declares for one language it lists.
type LanguageEntry struct {
	// Build is the build step of each tier of the language that declares none of its own; its zero value declares none.
	Build BuildStep `yaml:"build"`
}

// unlistedLanguage is the row a hub that lists no language is of.
const unlistedLanguage = langtable.NoLanguage

// languageFile is one language's entry as gate.yaml spells it, before defaults and validation.
type languageFile struct {
	Build buildFile `yaml:"build"`
}

// decodeLanguages returns a config that holds what files, the entries of gate.languages by name, declares, and table.
// Each name must be a row of table.
// The one entry of a hub of one language becomes the language the config is read as.
// A hub that lists none is of the row unlistedLanguage names.
func decodeLanguages(files map[string]languageFile, table langtable.Table) (Config, error) {
	entries := make(map[string]LanguageEntry, len(files))
	for _, name := range sortedKeys(files) {
		if _, known := table.Lookup(name); !known {
			return Config{}, fmt.Errorf("config key %q: no language lym knows; want %s", keyName(LanguagesKey+"."+name), englishList(table.Names()))
		}
		build, err := decodeBuild(BuildStep{Language: name}, files[name].Build)
		if err != nil {
			return Config{}, err
		}
		entries[name] = LanguageEntry{Build: build}
	}
	return configOfLanguages(entries, table), nil
}

// configOfLanguages returns a config that holds nothing but the hub's language entries and table.
func configOfLanguages(entries map[string]LanguageEntry, table langtable.Table) Config {
	if len(entries) > 1 {
		return Config{LanguageEntries: entries, Languages: table}
	}
	cfg := Config{Scoper: unlistedLanguage, Languages: table}
	for name, entry := range entries {
		cfg.Scoper, cfg.Build = name, entry.Build
	}
	return cfg
}

// namedLanguages returns a config that holds only the names of a hub's languages and each tier's scoper.
// languages and tiers are the gate.yaml mappings of those names.
// An entry that does not decode names none.
func namedLanguages(languages, tiers yaml.Node) Config {
	var names map[string]yaml.Node
	// The decoder keeps the entries it could read beside its error, and the load reports the broken one.
	_ = languages.Decode(&names)
	entries := make(map[string]LanguageEntry, len(names))
	for name := range names {
		entries[name] = LanguageEntry{}
	}
	cfg := configOfLanguages(entries, langtable.Shipped())
	cfg.Tiers = tierScopers(tiers)
	return cfg
}

// lists reports whether the row named name is one of the languages the hub lists.
func (c Config) lists(name string) bool {
	_, listed := c.LanguageEntries[name]
	return listed || name == c.Scoper
}

// Language returns the row of the one language the config is read as.
// A config of several languages that is no view of one gives the zero row, which narrows nothing.
func (c Config) Language() langtable.Row {
	row, _ := c.Languages.Lookup(c.Scoper)
	return row
}

// LanguageOf returns the row of the language table that tier is of:
// the one its scoper names, or the hub's only language when it names none.
func (c Config) LanguageOf(tier Tier) langtable.Row {
	row, _ := c.Languages.Lookup(c.scoperOf(tier))
	return row
}

// OfViewedLanguage reports whether tier is of the one language the config is read as.
// A tier that names no scoper is, unless it counts another language's tests.
func (c Config) OfViewedLanguage(tier Tier) bool {
	return c.scoperOf(tier) == c.Scoper && !c.CountsAnotherLanguage(tier)
}

// CountsAnotherLanguage reports whether tier names no scoper, but its counter reads another language's test runner.
// Targets of the hub's only language would select none of such a tier's tests.
// A hub whose language narrows nothing hands out no targets, so it has no such tier.
// Neither has a hub of several languages, where every tier names its scoper.
func (c Config) CountsAnotherLanguage(tier Tier) bool {
	kind, declared := tier.CounterKind()
	if tier.Scoper != "" || !declared || c.Language().Gate.Scope == langtable.ScopeWhole {
		return false
	}
	owner, owned := c.Languages.CounterOwner(kind)
	return owned && owner.Name != c.Scoper
}

// TestedLanguage returns the name of the language row whose tests tier runs:
// the row its counter belongs to when that is not the one its targets would be of, else its own row.
func (c Config) TestedLanguage(tier Tier) string {
	if kind, declared := tier.CounterKind(); declared && c.CountsAnotherLanguage(tier) {
		if owner, owned := c.Languages.CounterOwner(kind); owned {
			return owner.Name
		}
	}
	return c.LanguageOf(tier).Name
}

// ViewOf returns the config read as the row named language.
// Every tier keeps its language and its build, and the view still lists every language of the hub.
func (c Config) ViewOf(language string) Config {
	if language == c.Scoper {
		return c
	}
	view := c
	view.LanguageEntries = maps.Clone(c.LanguageEntries)
	if view.LanguageEntries == nil {
		view.LanguageEntries = map[string]LanguageEntry{}
	}
	if c.Scoper != "" {
		view.LanguageEntries[c.Scoper] = LanguageEntry{Build: c.Build}
	}
	view.Tiers = maps.Clone(c.Tiers)
	for key, tier := range view.Tiers {
		tier.Scoper = c.scoperOf(tier)
		view.Tiers[key] = tier
	}
	view.Scoper, view.Build = language, c.LanguageEntries[language].Build
	return view
}

// OtherLanguageFile reports whether rel, a worktree-relative slash path, is another language's to the row named language.
// Such a file is code of another of the hub's languages, and none of that row's own.
// A row that names no source file may test any file, so no file is another language's to it.
func (c Config) OtherLanguageFile(language, rel string) bool {
	own, _ := c.Languages.Lookup(language)
	if len(own.Files.SourceExtensions) == 0 || own.IsCodeFile(rel) {
		return false
	}
	return slices.ContainsFunc(c.HubLanguageRows(), func(other langtable.Row) bool { return other.IsCodeFile(rel) })
}

// HubLanguages returns the names of the hub's languages, each once, in the order of the language table.
// They are the listed ones, the one the config is read as and each one a tier names.
// A name that is no row of the table comes after the rows, in name order.
func (c Config) HubLanguages() []string {
	held := map[string]bool{}
	for name := range c.LanguageEntries {
		held[name] = true
	}
	if c.Scoper != "" {
		held[c.Scoper] = true
	}
	for _, tier := range c.Tiers {
		if name := c.scoperOf(tier); name != "" {
			held[name] = true
		}
	}
	var names []string
	for _, name := range c.Languages.Names() {
		if held[name] {
			names = append(names, name)
			delete(held, name)
		}
	}
	return append(names, slices.Sorted(maps.Keys(held))...)
}

// HubLanguageRows returns the hub's language rows, in the order of their names in HubLanguages.
// A name that is no row of the table gives the zero row.
func (c Config) HubLanguageRows() []langtable.Row {
	names := c.HubLanguages()
	rows := make([]langtable.Row, len(names))
	for i, name := range names {
		rows[i], _ = c.Languages.Lookup(name)
	}
	return rows
}

// PlanDefault returns the default for a plan of the hub that names no language.
// A hub whose only language is the row with no language counts as one that lists none.
// The zero config gives the default of a hub that lists none.
func (c Config) PlanDefault() langtable.PlanDefault {
	if names := c.HubLanguages(); len(names) == 0 || slices.Equal(names, []string{unlistedLanguage}) {
		return langtable.HubWithoutLanguages
	}
	return langtable.HubWithLanguages
}

// scoperOf returns the name of tier's language: the one it names itself, or the one the config is read as.
func (c Config) scoperOf(tier Tier) string {
	return cmp.Or(tier.Scoper, c.Scoper)
}

// planSpelling returns the language row named name as a plan's overview spells it: its glyph alphabet, or else its name.
func (c Config) planSpelling(name string) string {
	row, _ := c.Languages.Lookup(name)
	return cmp.Or(row.Plan.GlyphAlphabet, name)
}

// RedFirstMode returns the red-first kind of the one language the config is read as.
// The kind decides how `lym gate red-first` runs the changed tests on the diff's base.
func (c Config) RedFirstMode() langtable.RedFirstKind {
	return c.Language().Gate.RedFirst
}

// goExtrasByKind holds, for each gate extras kind, whether the gate takes Go's extras.
// They are the guard step, the `//lym:only` markers and the comment lint.
// They also hold the carry-over of a green package entry.
// A tier run's `-trimpath` line and started line come with them too.
var goExtrasByKind = map[langtable.ExtrasKind]bool{
	langtable.ExtrasNone: false,
	langtable.ExtrasGo:   true,
}

// GoExtras reports whether the row of one of the hub's languages takes Go's extras.
func (c Config) GoExtras() bool {
	return goExtrasByKind[c.ExtrasView().Language().Gate.Extras]
}

// TakesGoExtras reports whether Go's extras act on tier: its own row takes them, and it counts that row's tests.
func (c Config) TakesGoExtras(tier Tier) bool {
	return goExtrasByKind[c.LanguageOf(tier).Gate.Extras] && !c.CountsAnotherLanguage(tier)
}

// ExtrasView returns the config's view of the first of the hub's languages whose row takes Go's extras.
// The view's own tiers are the ones the extras act on.
// A hub with no such language gets the config itself.
func (c Config) ExtrasView() Config {
	for _, name := range c.HubLanguages() {
		if row, _ := c.Languages.Lookup(name); goExtrasByKind[row.Gate.Extras] {
			return c.ViewOf(name)
		}
	}
	return c
}

// CommentLintExtensions returns the extensions of the source files the comment lint reads:
// the source extensions of the hub's language that takes Go's extras.
// A hub with no such language gets none.
func (c Config) CommentLintExtensions() []string {
	if !c.GoExtras() {
		return nil
	}
	return c.ExtrasView().Language().Files.SourceExtensions
}

// docsDir is the worktree-relative directory of prose that only guard tests read, which a narrowed gate still runs.
const docsDir = "docs/"

// NarrowingTrusted reports whether a gate narrowed to the scopes of the hub's languages may judge a change of paths.
// The paths are worktree-relative with forward slashes.
// It holds when every path lies under docs/ or is a narrowing source file of one of those languages.
// A narrowing source file has the extension its row's narrowing names and lies outside that row's fixture directory.
// Any other file may be read by a test no scope reaches from the change.
// Such a file is a template, a skill, a config file or a module file, and a narrowed gate could miss it.
// A hub none of whose rows has a narrowing source is never trusted.
func (c Config) NarrowingTrusted(paths []string) bool {
	rows := slices.DeleteFunc(c.HubLanguageRows(), func(row langtable.Row) bool { return row.Gate.Narrowing == nil })
	if len(rows) == 0 {
		return false
	}
	return !slices.ContainsFunc(paths, func(changed string) bool {
		narrows := slices.ContainsFunc(rows, func(row langtable.Row) bool {
			source := row.Gate.Narrowing
			return path.Ext(changed) == source.Extension && !slices.Contains(strings.Split(path.Dir(changed), "/"), source.FixtureDir)
		})
		return !narrows && !strings.HasPrefix(changed, docsDir)
	})
}

// englishList joins names as one English list, such as "go, none or dotnet".
func englishList(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
