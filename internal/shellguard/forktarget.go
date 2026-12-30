// forktarget.go declares the row that keeps a fork's shell from writing into the worktree the fork must leave unchanged.
// It holds the row's texts, the pattern of a call a fork makes and the patterns of a path outside a scratch directory.

package shellguard

import "strings"

// SwitchForkTarget marks the row a launch spec turns on by naming a worktree its forks must leave unchanged.
// The row refuses only a call that a fork makes.
const SwitchForkTarget Switch = "fork_target"

// ForkCallPattern is the grep -E pattern matching the PreToolUse payload of a call that a fork of the session makes.
// The payload names the type of the agent that calls in a field of its own, which Claude Code sets to fork for a fork.
// Text of a tool's input never matches, since its quotes are escaped there.
// With another value both fork guards let every call pass, and only the comparison after the round remains.
const ForkCallPattern = `"agent_type"[[:space:]]*:[[:space:]]*"fork"`

// ScratchDirName is the directory of a worktree that holds throwaway files, the one place a fork may write.
const ScratchDirName = ".scratch"

// forkTargetRefusal is what the fork target row refuses.
// It must contain no single/double quote or backslash (checked at init).
const forkTargetRefusal = "a fork of this session writes files only under " + ScratchDirName + "/: an output redirect, tee, touch, mkdir, cp, mv, ln, install, rsync, truncate, chmod or dd into any other path is refused in a fork, and so is a git command that changes the working tree, the index or the checkout, or lym loom undo"

// steerForkTargetWrite refuses a fork's shell write and names where and how the fork may write instead.
// It must contain no single/double quote or backslash (checked at init).
const steerForkTargetWrite = forkTargetRefusal + ". Spell the written path out literally, " + ScratchDirName + " included, as in " + ScratchDirName + "/trial-x/out.txt, or open the command with a cd into such a folder; run a git write as git -C on a throwaway repository there; and quote a > that is meant as text"

// forkAnyWordWriters are the commands the row refuses when any of their words is a path outside a scratch directory.
var forkAnyWordWriters = []string{"tee", "touch", "mkdir", "mv"}

// forkLastWordWriters are the commands the row refuses when their last word is such a path.
// Their earlier words are sources or modes.
// rm is in neither list: a fork removes a file its own trial left in the worktree.
var forkLastWordWriters = []string{"cp", "ln", "install", "rsync", "truncate", "chmod"}

// forkGitWriters are the git subcommands the row refuses.
var forkGitWriters = []string{
	"add", "am", "apply", "checkout", "checkout-index", "cherry-pick", "clean", "commit", "merge", "mv", "pull",
	"read-tree", "rebase", "reset", "restore", "revert", "rm", "switch", "update-index",
	"worktree[[:space:]]+(add|move|remove)",
}

// pathBreakers is the bracket body of the characters that end an unquoted path.
const pathBreakers = `[:space:]"\\;&|()<>'` + "`"

// outsideScratchPath returns a grep -E pattern matching a non-empty path up to a character of pathBreakers or its end.
// No directory of the path is a scratch directory, and the path is not below /dev.
// firstExcluded is the bracket body of further characters that may not open a relative path, a literal dash last.
// What follows the pattern must start with a character that ends the path, or the match may cover only its opening.
func outsideScratchPath(firstExcluded string) string {
	segment := func(refused []string, first string) string { return notWordFrom("/"+pathBreakers, refused, first) }
	further := `(/` + segment([]string{ScratchDirName}, "") + `)*`
	return `(` + segment([]string{ScratchDirName}, "&"+firstExcluded) + further +
		`|/` + segment([]string{ScratchDirName, "dev"}, "") + further + `)`
}

// forkCommandOpeningPattern matches the payload of a command that does not open with a cd into a scratch directory.
var forkCommandOpeningPattern = commandFieldPattern + `[[:space:]]*([^c[:space:]]|c([^d]|d[^[:space:]])` +
	`|cd[[:space:]]+(\\"|')?` + outsideScratchPath("") + `[` + pathBreakers + `])`

// forkWritePattern is the grep -E pattern matching the shell writes the fork target row refuses.
// It matches a redirect into a path outside a scratch directory, a file descriptor duplication aside.
// It matches a command of forkAnyWordWriters in command position with such a path among its words.
// It matches one of forkLastWordWriters whose last word is such a path.
// It matches a dd with such a path as the value of of=.
// It also matches a git subcommand of forkGitWriters and a git stash that writes.
// Each is matched where the shell stands and with -C on such a path.
// It matches lym loom undo, whatever files it names.
var forkWritePattern = `(` + commandRowPattern(forkWriteCommandIn) + `)|(` + redirectIntoPattern(
	`((\\"|')?`+outsideScratchPath("")+`|&[[:space:]]*`+outsideScratchPath("0123456789-")+`)([`+pathBreakers+`]|$)`) + `)`

// forkWriteCommandIn returns the fork target row's alternatives after a command word in the scope, grouped.
func forkWriteCommandIn(scope shellScope) string {
	arguments := `([[:space:]]+` + scope.argument() + `)*[[:space:]]+`
	// A redirect counts as an end only behind a space, so the 2 of 2>/dev/null is never read as the last word.
	lastWord := `(\\"|')?` + outsideScratchPath("") + `(\\"|')?` +
		`([[:space:]]+[0-9]*[<>&]|[[:space:]]*([;&|()"` + "`" + `]|\\n|$))`
	// A redirect is no end here, so the 2 of 2>/dev/null is never read as a path.
	anyWord := `(\\"|')?` + outsideScratchPath("-") + `([[:space:]"\\;&|()'` + "`" + `]|$)`
	git := `git([[:space:]]+(-c[[:space:]]+` + scope.argument() + `|-C[[:space:]]+(\\"|')?` + outsideScratchPath("") + `(\\"|')?` +
		`|-[pP]|--no-pager|--paginate|--no-optional-locks))*[[:space:]]+`
	return `((` + strings.Join(forkAnyWordWriters, "|") + `)` + arguments + anyWord +
		`|(` + strings.Join(forkLastWordWriters, "|") + `)` + arguments + lastWord +
		`|dd` + arguments + `of=` + outsideScratchPath("") + `([` + pathBreakers + `]|$)` +
		`|` + lymWithFlagsIn(scope) + `loom[[:space:]]+undo` + wordEndPattern +
		`|` + git + `(` + strings.Join(forkGitWriters, "|") + `)` + wordEndPattern +
		`|` + git + `stash([[:space:]]+(-|(push|save|pop|apply|drop|clear|branch|create|store)` + wordEndPattern + `)|[[:space:]]*([` + `"\\;&|()<>'` + "`" + `]|$)))`
}

// forkTargetRow returns the row that refuses a fork's shell write outside a scratch directory.
func forkTargetRow() Row {
	return Row{
		// Installed only for a launch spec that names a worktree its forks must leave unchanged.
		// A guardrail, not a barrier.
		// A write by a script file or by the program the command runs passes.
		// So does one behind xargs or find -exec, a quoted path with a space, and one through .scratch/.. or a link.
		// So does every write after an opening cd into a scratch directory, also once the command has left it.
		// So do a git write by --git-dir or --work-tree, the plumbing that moves HEAD, a new branch or tag, and an rm.
		// A path spelled through a variable is falsely denied, and so is one outside every worktree but for /dev.
		// So is a relative write after a cd into a scratch directory that does not open the command.
		// So are a > in shell arithmetic, cp -t, a flag as the last word, a git write behind env -C and its dry run.
		// So are a trailing comment, as in cp a .scratch/t/ # copy, and a value of an option, as in mkdir -m 755 .scratch/a.
		Name:     "fork-target-write",
		Patterns: []string{ForkCallPattern, forkCommandOpeningPattern, forkWritePattern},
		Steer:    steerForkTargetWrite,
		Notice:   forkTargetRefusal + ".",
		Switch:   SwitchForkTarget,
	}
}
