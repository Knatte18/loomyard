// straylymdirs.go declares the row that refuses a shell write into a lym directory at a worktree root.
// The row stands only where that root is not the anchor.

package shellguard

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// StrayLymDirs names a worktree root that is not its anchor.
// lym keeps its directories under the anchor alone, so none of them may stand at such a root.
// The zero value names no root, and Rows then adds no row for it.
type StrayLymDirs struct {
	// Root is the absolute worktree root.
	Root string
	// Anchor is the absolute anchor, a subdirectory of Root.
	Anchor string
	// DirNames are the names of the directories lym keeps under the anchor alone, such as its tracked and cache ones.
	// A value with a Root names at least one.
	DirNames []string
}

// Check returns an error when a path of stray holds a character the lym directory row's texts cannot carry.
// Such a row would break the hook command or the deny payload, so its caller must not pass stray to Rows.
func (stray StrayLymDirs) Check() error {
	return checkTexts([]Row{strayLymDirsRow(stray)})
}

// strayLymPathBreakers is the bracket body of the characters that end a path word, the slash aside.
const strayLymPathBreakers = `[:space:]"\\;&|()'<>` + "`"

// strayLymDirsRow returns the row that refuses a shell write, create or move into a lym directory at stray's root.
// Its texts name each path with forward slashes, the spelling every shell lym runs reads.
func strayLymDirsRow(stray StrayLymDirs) Row {
	var rootDirs, rootSpelled, anchorSpelled []string
	for _, name := range stray.DirNames {
		rootDirs = append(rootDirs, filepath.Join(stray.Root, name))
		rootSpelled = append(rootSpelled, filepath.ToSlash(filepath.Join(stray.Root, name)))
		anchorSpelled = append(anchorSpelled, filepath.ToSlash(filepath.Join(stray.Anchor, name)))
	}
	steer := "a shell write, create or move into " + strings.Join(rootSpelled, " or ") +
		" is refused here: the worktree root is not the anchor " + filepath.ToSlash(stray.Anchor) +
		", and lym keeps its " + strings.Join(stray.DirNames, " and ") + " directories under the anchor alone, so write the path under " +
		strings.Join(anchorSpelled, " or ") + " instead"
	return Row{
		// Installed for every run whose worktree root is not its anchor, the orch included, with no config key.
		// A guardrail, not a barrier: strayLymDirsPattern states what it lets through.
		Name:     "lym-dir-outside-anchor",
		Patterns: []string{strayLymDirsPattern(rootDirs)},
		Steer:    steer,
		Notice:   steer + ".",
		Switch:   SwitchNone,
	}
}

// strayLymDirsPattern returns the grep -E pattern the lym directory row matches against the raw PreToolUse payload JSON.
// dirs are the absolute lym directories at the root;
// each is matched as written and with forward slashes, a backslash as JSON escapes it.
// It matches a redirect into one of them or a path below it.
// It also matches tee, mkdir, touch or truncate in command position with such a path among its words.
// It matches cp, mv, git mv, ln, install or rsync with such a path, quoted or not, as its last word.
// Redirects and a comment may follow that word.
// It matches cp, mv, ln or install with one as the value of -t, alone or ending a flag cluster, or --target-directory.
// It matches dd with one as the value of of=.
// It sees static text only.
// A relative path, a path spelled through a variable, a write behind a script file, eval or find -exec pass.
// So does a copy into the root itself that creates a lym directory there.
// So does a destination that a flag or another word follows.
// A remove, and a move or copy out of such a directory, pass, since either clears the misplaced path.
// Reads that name such a path where a write target stands are falsely denied:
// truncate with it as the value of -r or --reference, ln -s or rsync with it as the only path,
// and a copy out of it whose destination is the value of -t.
// A matching spelling after a separator inside a quote that the command-position match misreads is falsely denied.
func strayLymDirsPattern(dirs []string) string {
	var spellings []string
	for _, dir := range dirs {
		for _, spelling := range []string{dir, filepath.ToSlash(dir)} {
			quoted := regexp.QuoteMeta(strings.ReplaceAll(spelling, `\`, `\\`))
			if !slices.Contains(spellings, quoted) {
				spellings = append(spellings, quoted)
			}
		}
	}
	dir := `(` + strings.Join(spellings, "|") + `)`
	// target is a path word at or below a lym directory, matched up to the directory's end.
	target := `(\\"|')?` + dir + `([/` + strayLymPathBreakers + `]|$)`
	// word is such a path as one word: unquoted, or in quotes that may hold spaces.
	word := `(\\"` + dir + `(/([^"\\]|\\[^"])*)?\\"` +
		`|'` + dir + `(/[^'"\\]*)?'` +
		`|` + dir + `(/[^` + strayLymPathBreakers + `]*)?)`
	// destination is such a word that ends its command's words.
	// A comment or a redirect may follow it, or else only a separator or the end of the scope.
	// A quote closes a shell -c script only when no word follows it directly.
	// A redirect's file descriptor digits stand apart from the word, so they never end a longer directory name.
	destination := word + `([[:space:]]+#|([[:space:]]+[0-9]+)?[[:space:]]*[<>]` +
		`|[[:space:]]*([;&|()"` + "`" + `]|(\\"|')([[:space:];&|()<>"]|$)|\\n|$))`
	commands := commandRowPattern(func(scope shellScope) string {
		arguments := `([[:space:]]+` + scope.argument() + `)*[[:space:]]+`
		gitMove := `git([[:space:]]+-` + scope.word() + `([[:space:]]+` + scope.argument() + `)?)*[[:space:]]+mv`
		return `((tee|mkdir|touch|truncate)` + arguments + target +
			`|(cp|mv|ln|install|rsync|` + gitMove + `)` + arguments + destination +
			`|(cp|mv|ln|install)` + arguments + `(-[A-Za-z]*t[[:space:]]*|--target-directory(=|[[:space:]]+))` + target +
			`|dd` + arguments + `of=` + target + `)`
	})
	return `(` + commands + `)|(` + redirectIntoPattern(target) + `)`
}
