// readonly.go declares the read-only rows.
// A launch spec turns them on for a session that may only read and write its one output file.
// It holds each row's allow list, the patterns generated from it and the steer and notice text.

package shellguard

import (
	"maps"
	"slices"
	"strings"
)

// SwitchReadOnly marks the rows a launch spec turns on to keep a session read-only:
// every lym verb but the reads, every git write and a shell write to a file are refused.
const SwitchReadOnly Switch = "read_only"

// lymConfigModule is the lym module whose reads are told apart from its writes by a flag, not by a subcommand.
const lymConfigModule = "config"

// lymConfigReadFlag is the flag that makes a lym config call print the merged config instead of opening an editor.
const lymConfigReadFlag = "--resolved"

// lymReadOnlyAllowed maps each lym module the read-only lym row lets through to the subcommands it lets through.
// A nil list lets through every subcommand.
// They read the board, the hub's instruction entries, the glyph alphabet, the peers and the pause state.
// The quarry probe writes nothing either.
// The loom verbs also read the caller's output paths.
// The one gate verb prints the rule on the host of timed gate calls, which a session quotes and runs nothing by.
// Every other module and subcommand is refused.
// The config module is listed for its module word alone: lymConfigReadFlag decides which of its calls pass.
// Each word is lowercase letters and dashes only, which notWordPattern relies on.
var lymReadOnlyAllowed = map[string][]string{
	"board":         {"entry-types", "find", "get", "labels", "list", "list-full", "profiles"},
	lymConfigModule: nil,
	"gate":          {"timed-host-rule"},
	"heddle":        {"get", "glossary", "list", "show"},
	"help":          nil,
	"loom":          {"output-paths", "peers"},
	"quarry":        {"expand", "glyphs", "probe", "resolve", "toc"},
	"tender":        {"status"},
}

// gitReadOnlyAllowed lists the git subcommands the read-only git row lets through.
// The branch subcommand is listed too.
// Its own alternatives refuse a call that creates, moves, copies or deletes a branch.
// Each word is lowercase letters and dashes only, which notWordPattern relies on.
var gitReadOnlyAllowed = []string{
	"blame", "branch", "cat-file", "describe", "diff", "for-each-ref", "grep", "log", "ls-files", "ls-tree",
	"merge-base", "rev-list", "rev-parse", "shortlog", "show", "show-ref", "status",
}

// shellWriteCommands are the commands the read-only write row refuses in command position.
// An in-place sed, perl or ruby edit is refused beside them.
var shellWriteCommands = []string{"tee", "rm", "rmdir", "mv", "cp", "mkdir", "touch", "ln", "chmod", "truncate", "dd", "install"}

// readOnlyWayForward ends the read-only lym row's steer and notice: what the session may do in place of what is refused.
const readOnlyWayForward = "this session is read-only, so read and search files, and write only your one output file with your edit tool"

// bracketBody returns the body of a grep -E bracket expression holding breakers, letters and firstExcluded.
// A dash among letters is moved to the end, where it is a literal and never opens a range.
// firstExcluded may be a range of its own, such as 0-9-, and is kept as it is.
func bracketBody(breakers, letters, firstExcluded string) string {
	body := breakers + strings.ReplaceAll(letters, "-", "") + firstExcluded
	if strings.Contains(letters, "-") && !strings.HasSuffix(firstExcluded, "-") {
		body += "-"
	}
	return body
}

// lymReadOnlyModules returns the module words the read-only lym row lets through, sorted.
func lymReadOnlyModules() []string {
	return slices.Sorted(maps.Keys(lymReadOnlyAllowed))
}

// readOnlyLymRefusal returns what the read-only lym row refuses and lets through.
// It names the lym calls lymReadOnlyAllowed lets through.
// It must contain no single/double quote or backslash (checked at init).
func readOnlyLymRefusal() string {
	modules := lymReadOnlyModules()
	calls := make([]string, len(modules))
	for i, module := range modules {
		calls[i] = "lym " + module
		switch subcommands := lymReadOnlyAllowed[module]; {
		case module == lymConfigModule:
			calls[i] += " with " + lymConfigReadFlag
		case subcommands != nil:
			calls[i] += " " + joinWords(subcommands, "or")
		}
	}
	return "lym runs only its reads in this session: " + joinWords(calls, "and") +
		"; lym config takes no --set or --unset, and every other lym verb is refused, every board write, lym gate test, lym creel and lym shuttle among them"
}

// readOnlyGitRefusal returns what the read-only git row refuses and lets through.
// It names the git subcommands gitReadOnlyAllowed lets through.
// It must contain no single/double quote or backslash (checked at init).
func readOnlyGitRefusal() string {
	return "git runs only its reads in this session: " + joinWords(gitReadOnlyAllowed, "and") +
		"; git branch only lists branches, and every other git command is refused, commit, checkout and stash among them"
}

// readOnlyWriteRefusal is what the read-only write row refuses.
// It must contain no single/double quote or backslash (checked at init).
const readOnlyWriteRefusal = "a shell write to a file is refused in this session: an output redirect to anything but /dev/null, tee, rm, rmdir, mv, cp, mkdir, touch, ln, chmod, truncate, dd, install, and sed -i, perl -i or ruby -i"

// readOnlyLymCommandPattern returns the grep -E pattern the read-only lym row matches against the raw payload JSON.
// In command position and optionally path-prefixed, it matches lym followed by any flag words.
// A module word that lymReadOnlyAllowed does not list then matches.
// So does a listed module followed by a subcommand it does not list.
// It also matches lym config with no unquoted --resolved word among its words.
// And it matches lym config with --set, --unset or --apply.
// A module or subcommand word may sit in double quotes.
// A lym word opening with a dash is no module, so lym --help passes.
func readOnlyLymCommandPattern() string {
	return commandRowPattern(readOnlyLymIn)
}

// readOnlyLymIn returns the read-only lym row's alternatives after a command word in the scope, grouped.
func readOnlyLymIn(scope shellScope) string {
	lym := `lym([[:space:]]+-` + scope.word() + `)*[[:space:]]+`
	alternatives := []string{
		lym + notWordPattern(scope, lymReadOnlyModules()),
		lym + quotableWord(lymConfigModule) + `([[:space:]]+` + unquotedWordOtherThan(lymConfigReadFlag) + `)*[[:space:]]*` + unquotedWordRunEnd(),
		lym + quotableWord(lymConfigModule) + ghArgumentsPattern(scope) + `--(set|unset|apply)` + wordEndPattern,
	}
	for _, module := range lymReadOnlyModules() {
		if subcommands := lymReadOnlyAllowed[module]; subcommands != nil {
			alternatives = append(alternatives, lym+quotableWord(module)+`[[:space:]]+`+notWordPattern(scope, subcommands))
		}
	}
	return `(` + strings.Join(alternatives, "|") + `)`
}

// readOnlyGitCommandPattern returns the grep -E pattern the read-only git row matches against the raw payload JSON.
// In command position and optionally path-prefixed, it matches git followed by any flag words.
// The flags -C and -c take their value word.
// A subcommand gitReadOnlyAllowed does not list then matches.
// It also matches git branch with a short flag cluster or a long flag that creates, moves, copies, deletes or tracks.
// And it matches git branch with a first argument that is no flag, which creates a branch.
func readOnlyGitCommandPattern() string {
	return commandRowPattern(readOnlyGitIn)
}

// readOnlyGitIn returns the read-only git row's alternatives after a command word in the scope, grouped.
func readOnlyGitIn(scope shellScope) string {
	breakers := `[:space:]"\\;&|()` + scope.closing + "`"
	// A flag word is none of -C and -c alone, so a directory or config value is never read as the subcommand.
	flag := `-([^Cc` + breakers + `][^` + breakers + `]*|[Cc][^` + breakers + `]+)`
	git := `git([[:space:]]+(-[Cc][[:space:]=]+[^` + breakers + `]+|` + flag + `))*[[:space:]]+`
	branchWriteFlags := `(-[A-Za-z]*[dDmMcCfut][A-Za-z]*|--(delete|move|copy|force|set-upstream-to|unset-upstream|edit-description|track|no-track)` + wordEndPattern + `)`
	branchFirstWord := `(\\"|'|[^[:space:]"\\;&|()<>'` + "`" + `-])`
	alternatives := []string{
		git + notWordPattern(scope, gitReadOnlyAllowed),
		git + `branch([[:space:]]+` + scope.argument() + `)*[[:space:]]+` + branchWriteFlags,
		git + `branch[[:space:]]+` + branchFirstWord,
	}
	return `(` + strings.Join(alternatives, "|") + `)`
}

// redirectIntoPattern returns a grep -E pattern matching a > or >> redirect whose target matches target.
// A >| clobbering redirect is included.
// It is reached through a run of shell units from the start of the command, a heredoc operator's line included.
// A redirect inside the script of a shell -c in command position counts.
func redirectIntoPattern(target string) string {
	return commandFieldPattern + `(` + topLevelReachPattern + commandWordPrefixPattern + shellDashCPattern +
		`('` + singleQuotedScriptUnitPattern + `*(<<-?` + singleQuotedScriptLineUnitPattern + `*)?` +
		`|\\"` + doubleQuotedScriptUnitPattern + `*(<<-?` + doubleQuotedScriptLineUnitPattern + `*)?)|` +
		shellUnitPattern + `*(<<-?` + shellLineUnitPattern + `*)?)>[>|]?[[:space:]]*` + target
}

// devNullRedirectTargetBreakers is the bracket body of the characters that end a redirect target word.
// The target pattern built from it matches any word but /dev/null.
// It matches none that opens with &;
// the write pattern reads the word after >& itself, since a digit or a dash there is a fd duplication.
const devNullRedirectTargetBreakers = `[:space:]"\\;&|()<>'` + "`"

// readOnlyWritePattern is the grep -E pattern the read-only write row matches against the raw PreToolUse payload JSON.
// It matches a redirect to any target but /dev/null and a fd duplication,
// and an in-place sed, perl or ruby edit or a command of shellWriteCommands in command position.
// The target must end where its word ends, so a prefix of /dev/null never stands for a target of its own.
var readOnlyWritePattern = `(` + commandRowPattern(func(scope shellScope) string {
	return `(` + inPlaceEditCommandIn(scope) + `|(` + strings.Join(shellWriteCommands, "|") + `)` + wordEndPattern + `)`
}) + `)|(` + redirectIntoPattern(`(`+notWordFrom(devNullRedirectTargetBreakers, []string{"/dev/null"}, "&")+
	`([`+devNullRedirectTargetBreakers+`]|$)|\\"|'|&[[:space:]]*(`+
	notWordFrom(devNullRedirectTargetBreakers, []string{"/dev/null"}, "0123456789-")+
	`([`+devNullRedirectTargetBreakers+`]|$)|\\"|'))`) + `)`

// readOnlyRows returns the rows hanging on SwitchReadOnly, in table order.
func readOnlyRows() []Row {
	// The way forward closes the lym row's steer and notice alone, so the system prompt states it once.
	lymRefusal, gitRefusal := readOnlyLymRefusal(), readOnlyGitRefusal()
	return []Row{
		{
			// Installed only for a launch spec that sets ReadOnly, such as the answerer's.
			// That session reads the board and the repository and posts nothing but its one output file.
			// A guardrail, not a barrier.
			// A script file, env forms the pattern does not list, an alias and a lym spelled through a variable pass.
			// So does a flag word between a module and its subcommand.
			// lym config passes only with an unquoted --resolved word, so --print and --help are falsely denied.
			// A lym spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "read-only-lym",
			Patterns: []string{readOnlyLymCommandPattern()},
			Steer:    lymRefusal + ". " + readOnlyWayForward,
			Notice:   lymRefusal + ". " + readOnlyWayForward + ".",
			Switch:   SwitchReadOnly,
		},
		{
			// Installed only for a launch spec that sets ReadOnly.
			// A guardrail, not a barrier.
			// A script file, env forms the pattern does not list and a git alias pass.
			// A quoted -C directory and a flag taking a separate value word are falsely denied.
			// A git diff or git log writing its output through --output passes.
			// A git spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "read-only-git",
			Patterns: []string{readOnlyGitCommandPattern()},
			Steer:    gitRefusal + ". " + readOnlyWayForward,
			Notice:   gitRefusal + ".",
			Switch:   SwitchReadOnly,
		},
		{
			// Installed only for a launch spec that sets ReadOnly.
			// A guardrail, not a barrier.
			// A write behind a script file, awk, curl -o or wget passes.
			// So does a redirect after a heredoc operator's line.
			// A redirect into a target spelled through a quote or a variable is refused.
			// So is every redirect but one to /dev/null or a fd duplication.
			// An unquoted > or -> inside a word, as in a=>b, is falsely denied.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "read-only-write",
			Patterns: []string{readOnlyWritePattern},
			Steer:    readOnlyWriteRefusal + ". " + readOnlyWayForward,
			Notice:   readOnlyWriteRefusal + ".",
			Switch:   SwitchReadOnly,
		},
	}
}
