// amend.go holds the steer, notice and pattern of the amend deny, which refuses git commit --amend in every run session.
// It also holds the patterns matching a git subcommand and a git commit command.

package shellguard

// steerAmendDeny refuses a Bash git commit --amend and names a new commit as the way forward.
// It must contain no single/double quote or backslash (checked at init).
const steerAmendDeny = "git commit --amend is refused in every lym session: amending a commit that is already pushed makes the branch diverge from origin and stops the push of the run; make a new commit instead"

// noticeAmendDeny announces the amend deny in the same wording as its steer.
const noticeAmendDeny = steerAmendDeny + "."

// gitCommitCommandIn returns a grep -E pattern matching git, any flag words and then commit in the scope.
// The match ends at the letters of commit, so what follows must rule out a longer word.
func gitCommitCommandIn(scope shellScope) string {
	return gitSubcommandIn(scope, "commit")
}

// gitSubcommandIn returns a grep -E pattern matching git, any flag words and then subcommand in the scope.
// A -C flag takes its directory word and a -c flag its value word, each of which may be quoted.
// So may the value of --git-dir, --work-tree, --namespace, --config-env and --attr-source, after a space or an =.
// Inside a double-quoted shell -c script only a single-quoted value is read.
// The match ends at the letters of subcommand, so what follows must rule out a longer word.
// subcommand must hold only letters and dashes.
func gitSubcommandIn(scope shellScope, subcommand string) string {
	argument := scope.argument()
	flag := `(-C[[:space:]=]+` + argument + `|-c[[:space:]]+` + argument +
		`|--(git-dir|work-tree|namespace|config-env|attr-source)[[:space:]=]+` + argument + `|-` + scope.word() + `)`
	return `git([[:space:]]+` + flag + `)*[[:space:]]+` + subcommand
}

// amendCommandPattern is the grep -E pattern the amend deny matches against the raw PreToolUse payload JSON.
// It matches a git commit in command position, optionally path-prefixed.
// Then come any argument words on the same command and the --amend flag word, the flag with an = value included.
// A word that crosses a separator ends the match, so a flag of a later command passes.
// It sees static text only.
// A written script, a command substitution inside a quoted string and a git alias pass.
// So does the flag spelled through a variable.
// It falsely denies --amend as the unquoted value of another flag, as in git commit -m --amend.
var amendCommandPattern = commandRowPattern(func(scope shellScope) string {
	return gitCommitCommandIn(scope) + `([[:space:]]+` + scope.argument() + `)*[[:space:]]+--amend` + wordEndPattern
})
