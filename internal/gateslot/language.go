// language.go reads the language rows a gate config names: the hub's own and each tier's.

package gateslot

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// Language returns the row of the language table that the config's scoper names.
// A loaded config always names a row; a config built in code naming none gets the zero row, which narrows nothing.
func (c Config) Language() langtable.Row {
	row, _ := c.Languages.Lookup(c.Scoper)
	return row
}

// LanguageOf returns the row of the language table that tier's scoper names, or the hub's own row when it names none.
func (c Config) LanguageOf(tier Tier) langtable.Row {
	row, _ := c.Languages.Lookup(c.scoperOf(tier))
	return row
}

// OfHubLanguage reports whether tier is of the language the config's own scoper names.
// A tier that names no scoper always is.
func (c Config) OfHubLanguage(tier Tier) bool {
	return c.scoperOf(tier) == c.Scoper
}

// HubLanguages returns the names of the hub's language rows, each once.
// The one the config's own scoper names comes first, then each other one a tier names, in tier order.
func (c Config) HubLanguages() []string {
	names := []string{c.Scoper}
	for _, number := range c.TierNumbers() {
		if name := c.scoperOf(c.Tiers[tierKey(number)]); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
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

// scoperOf returns the name of tier's language row: the one it names itself, or the hub's.
func (c Config) scoperOf(tier Tier) string {
	return cmp.Or(tier.Scoper, c.Scoper)
}

// planSpelling returns the language row named name as a plan's overview spells it: its glyph alphabet, or else its name.
func (c Config) planSpelling(name string) string {
	row, _ := c.Languages.Lookup(name)
	return cmp.Or(row.Plan.GlyphAlphabet, name)
}

// RedFirstMode returns the red-first kind of the config's language row.
// The kind decides how `lym gate red-first` runs the changed tests on the diff's base.
func (c Config) RedFirstMode() langtable.RedFirstKind {
	return c.Language().Gate.RedFirst
}

// goExtrasByKind holds, for each gate extras kind, whether the gate takes Go's extras.
// They are the guard step, the `//lym:only` markers and the comment lint.
// They also hold the carry-over of a green package entry and the tmux tier's prebuild.
// A tier run's `-trimpath` line and started line come with them too.
var goExtrasByKind = map[langtable.ExtrasKind]bool{
	langtable.ExtrasNone: false,
	langtable.ExtrasGo:   true,
}

// GoExtras reports whether the config's language row takes Go's extras.
func (c Config) GoExtras() bool {
	return goExtrasByKind[c.Language().Gate.Extras]
}

// CommentLintExtensions returns the extensions of the source files the comment lint reads: the row's source extensions.
// A row that takes no Go extras gets none.
func (c Config) CommentLintExtensions() []string {
	if !c.GoExtras() {
		return nil
	}
	return c.Language().Files.SourceExtensions
}

// docsDir is the worktree-relative directory of prose that no test reads.
const docsDir = "docs/"

// NarrowingTrusted reports whether a gate narrowed to the scope of the config's language may judge a change of paths.
// The paths are worktree-relative with forward slashes.
// It holds when every path lies under docs/ or is a narrowing source file.
// A narrowing source file has the extension the row's narrowing names and lies outside its fixture directory.
// Any other file may be read by a test the scope does not reach from the change.
// Such a file is a template, a skill, a config file or a module file, and a narrowed gate could miss it.
// A row with no narrowing source is never trusted.
func (c Config) NarrowingTrusted(paths []string) bool {
	source := c.Language().Gate.Narrowing
	if source == nil {
		return false
	}
	for _, changed := range paths {
		if strings.HasPrefix(changed, docsDir) {
			continue
		}
		if path.Ext(changed) != source.Extension || slices.Contains(strings.Split(path.Dir(changed), "/"), source.FixtureDir) {
			return false
		}
	}
	return true
}

// englishList joins names as one English list, such as "go, none or dotnet".
func englishList(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
