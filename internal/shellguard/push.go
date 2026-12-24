// push.go declares the row that refuses git push, with its steer, notice and pattern.

package shellguard

// steerPushDeny refuses a Bash git push and names a plain commit as the way forward.
// It must contain no single/double quote or backslash (checked at init).
const steerPushDeny = "git push is refused in this session: lym pushes the commits of a run by itself, after it checks them for secret files, so commit and leave the push to lym; a commit made outside a run may stay unpushed, so name it to the operator"

// noticePushDeny announces the push deny in the same wording as its steer.
const noticePushDeny = steerPushDeny + "."

// pushRow returns the row that refuses git push.
func pushRow() Row {
	return Row{
		// Installed for every run whose launch spec does not set AllowPush, interactive sessions included.
		// A static pattern cannot tell where a push goes, so one between two throwaway repositories is refused too.
		// A guardrail, not a barrier.
		// A script file, a git alias, eval, a variable-spelled word and git send-pack pass.
		// So does a push behind an environment assignment or a wrapper the command-position prefix does not list.
		// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
		Name:     "push",
		Patterns: []string{pushCommandPattern},
		Steer:    steerPushDeny,
		Notice:   noticePushDeny,
		Switch:   SwitchDenyPush,
		Forms:    [][]string{{"git", "push"}},
	}
}

// pushCommandPattern is the grep -E pattern the push deny matches against the raw PreToolUse payload JSON.
// It matches git in command position, optionally path-prefixed, any flag words and then push as a whole word.
// A subcommand before the word, as in git stash push, ends the match.
// It also matches a push at the top level after closed heredocs.
// An example is a command that commits with a heredoc message and then pushes.
var pushCommandPattern = commandRowPattern(func(scope shellScope) string {
	return gitSubcommandIn(scope, "push") + wordEndPattern
}) + `|(` + afterClosedHeredocsPattern() + commandWordPrefixPattern + gitSubcommandIn(shellScopes[0], "push") + wordEndPattern + `)`
