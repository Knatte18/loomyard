// language.go reads the hub's language row, which gate.scoper names: the gate's reads of the row start here.

package gateslot

import (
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
// A row that takes no Go extras gets none, since the lint scans its files' `//` comments as Go source.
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
