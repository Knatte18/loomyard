// push.go declares the rows that refuse a push by hand, raw or through lym, with their steers, notices and patterns.

package shellguard

// steerPushDeny refuses a Bash git push and names a plain commit as the way forward.
// It also names the checked verb, for a session that pushes by hand.
// It must contain no single/double quote or backslash (checked at init).
const steerPushDeny = "git push is refused in every session, since it checks no commit for secrets: " +
	"lym pushes the commits of a run by itself, after that check, so commit and leave the push to lym; " +
	"a commit made outside a run may stay unpushed, so name it to the operator; " +
	"the orch, and a session started to push by hand, runs lym fabric git-push, which takes the arguments of git push after --"

// noticePushDeny announces the push deny in the same wording as its steer.
const noticePushDeny = steerPushDeny + "."

// steerHandPushDeny refuses a Bash lym fabric git-push and names a plain commit as the way forward.
// It must contain no single/double quote or backslash (checked at init).
const steerHandPushDeny = "lym fabric git-push is refused in this session: commit and leave the push to lym; " +
	"when a step needs a push by hand, ask the orch or the operator to run it"

// noticeHandPushDeny announces the deny of the checked push by hand in the same wording as its steer.
const noticeHandPushDeny = steerHandPushDeny + "."

// pushRow returns the row that refuses git push.
func pushRow() Row {
	return Row{
		// Installed for every run, one that may push by hand included, since a raw push passes no check for secrets.
		// A static pattern cannot tell where a push goes, so one between two throwaway repositories is refused too.
		// A guardrail, not a barrier.
		// A script file, a git alias, eval, a variable-spelled word and git send-pack pass.
		// So does a push behind an environment assignment or a wrapper the command-position prefix does not list.
		// A matching spelling after a separator inside a misread quote is falsely denied.
		Name:     "push",
		Patterns: []string{pushCommandPattern},
		Steer:    steerPushDeny,
		Notice:   noticePushDeny,
		Switch:   SwitchNone,
		Forms:    [][]string{{"git", "push"}},
	}
}

// handPushRow returns the row that refuses lym fabric git-push.
func handPushRow() Row {
	return Row{
		// Installed for every run whose launch spec does not set AllowPush, interactive sessions included.
		// It lets through and falsely denies what the git push row does.
		Name:     "hand-push",
		Patterns: []string{handPushCommandPattern},
		Steer:    steerHandPushDeny,
		Notice:   noticeHandPushDeny,
		Switch:   SwitchDenyPush,
		Forms:    [][]string{{"lym", "fabric", "git-push"}},
	}
}

// pushCommandPattern is the grep -E pattern the push deny matches against the raw PreToolUse payload JSON.
// It matches git in command position, optionally path-prefixed, any flag words and then push as a whole word.
// A subcommand before the word, as in git stash push, ends the match.
// It also matches a push at the top level after closed heredocs.
// An example is a command that commits with a heredoc message and then pushes.
var pushCommandPattern = pastHeredocsPattern(func(scope shellScope) string {
	return gitSubcommandIn(scope, "push") + wordEndPattern
})

// handPushCommandPattern is the grep -E pattern the hand push deny matches against the raw PreToolUse payload JSON.
// It matches lym in command position, optionally path-prefixed, then fabric and git-push as whole words.
// Flag words may stand before either, and the top level after closed heredocs matches too.
// A --dir flag takes its directory word, which may be quoted, after a space or an =.
var handPushCommandPattern = pastHeredocsPattern(func(scope shellScope) string {
	flags := `([[:space:]]+(--dir[[:space:]=]+` + scope.argument() + `|-` + scope.word() + `))*[[:space:]]+`
	return `lym` + flags + `fabric` + flags + `git-push` + wordEndPattern
})

// pastHeredocsPattern returns the pattern of the command build gives.
// It matches in every scope, and at the top level after closed heredocs too.
func pastHeredocsPattern(build func(scope shellScope) string) string {
	return commandRowPattern(build) + `|(` + afterClosedHeredocsPattern() + commandWordPrefixPattern + build(shellScopes[0]) + `)`
}
