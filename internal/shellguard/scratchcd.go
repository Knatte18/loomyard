// scratchcd.go declares the row that refuses a cd through the scratch link of a worktree.
// It holds the row's texts and the pattern of such a cd.

package shellguard

// steerScratchCdDeny refuses a Bash cd through a scratch directory and names the ways to work there from outside.
// It must contain no single/double quote or backslash (checked by a test).
const steerScratchCdDeny = "a cd or pushd through " + ScratchDirName + " is refused here: " + ScratchDirName +
	" is a link into the records lym keeps, so the shell would stay among them and every later relative command would run there; " +
	"stay in the directory the session started in and reach a directory under " + ScratchDirName +
	" by its path, with git -C or env -C, as in env -C " + ScratchDirName + "/trial-x ls"

// scratchCdPattern returns the grep -E pattern the scratch cd deny matches against the raw PreToolUse payload JSON.
// It matches cd or pushd in command position, any flag words and then a path with a scratch directory in it.
// The path may be relative or absolute, and quoted whole or in part.
// It sees static text only.
// A cd to a path held in a variable, to the directory the link leads to, or behind eval, builtin or command passes.
// So does one to a double-quoted path in a double-quoted shell -c script.
// So does one with an unquoted backtick substitution before the link,
// or an unquoted substitution there that holds a quote, a parenthesis or a backslash.
// So does one with a redirect before the path.
// A cd in a subshell or a shell -c script, which leaves the session's own directory alone, is refused like any other.
var scratchCdPattern = lazyCommandRowPattern(func(scope shellScope) string {
	parent := `(` + scope.argument() + `|` + simpleSubstitutionPattern + `)+`
	parents := `((` + parent + `/)?|(` + parent + `)?` + scope.quotedOpen + `/)(\\"|')?`
	return `(cd|pushd)([[:space:]]+-` + scope.word() + `)*[[:space:]]+` + parents + `\` + ScratchDirName + `([/` + pathBreakers + `]|$)`
})

// scratchCdRow returns the row that refuses a cd through a scratch directory.
func scratchCdRow() Row {
	return Row{
		// Installed for every run, the orch included, with no config key.
		// A guardrail, not a barrier: scratchCdPattern states what it lets through.
		Name:     "scratch-cd",
		Patterns: []string{scratchCdPattern()},
		Steer:    steerScratchCdDeny,
		Notice:   steerScratchCdDeny + ".",
		Switch:   SwitchNone,
	}
}
