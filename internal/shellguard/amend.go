// amend.go holds the steer, notice and pattern of the amend deny, which refuses git commit --amend in every run session.

package shellguard

// steerAmendDeny refuses a Bash git commit --amend and names a new commit as the way forward.
// It must contain no single/double quote or backslash (checked at init).
const steerAmendDeny = "git commit --amend is refused in every lym session: amending a commit that is already pushed makes the branch diverge from origin and stops the push of the run; make a new commit instead"

// noticeAmendDeny announces the amend deny in the same wording as its steer.
const noticeAmendDeny = steerAmendDeny + "."

// amendCommandPattern is the grep -E pattern the amend deny matches against the raw PreToolUse payload JSON.
// It matches git in command position, optionally path-prefixed, followed by any flag words.
// A -C flag takes its directory word and a -c flag its value word, each of which may be quoted.
// So may the value of --git-dir, --work-tree, --namespace, --config-env and --attr-source, after a space or an =.
// Inside a double-quoted shell -c script only a single-quoted value is read.
// Then come commit, any argument words on the same command and the --amend flag word, the flag with an = value included.
// A word that crosses a separator ends the match, so a flag of a later command passes.
// It sees static text only.
// A written script, a command substitution inside a quoted string and a git alias pass.
// So does the flag spelled through a variable.
// It falsely denies --amend as the unquoted value of another flag, as in git commit -m --amend.
var amendCommandPattern = commandRowPattern(func(scope shellScope) string {
	argument := scope.argument()
	flag := `(-C[[:space:]=]+` + argument + `|-c[[:space:]]+` + argument +
		`|--(git-dir|work-tree|namespace|config-env|attr-source)[[:space:]=]+` + argument + `|-` + scope.word() + `)`
	return `git([[:space:]]+` + flag + `)*[[:space:]]+commit([[:space:]]+` + argument + `)*[[:space:]]+--amend` + wordEndPattern
})
