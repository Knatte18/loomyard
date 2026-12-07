// publish.go holds the publish row's steer and pattern.
// They name the gh calls the row lets through and read a gh or git push command.

package shellguard

import (
	"maps"
	"slices"
	"strings"
)

// githubAllowed maps each gh command the publish row lets through to the subcommands of it the row lets through.
// A nil entry lets every subcommand through.
// They read GitHub, comment on a pull request or edit its title and body.
// Every other gh command and subcommand is refused.
// Each word is lowercase letters only, which notWordPattern relies on.
var githubAllowed = map[string][]string{
	"api": nil,
	"pr":  {"checks", "comment", "diff", "edit", "list", "review", "view"},
	"run": {"view"},
}

// steerPublishDeny returns the publish row's steer, naming the gh calls githubAllowed lets through.
// It must contain no single/double quote or backslash (checked at init).
func steerPublishDeny() string {
	commands := slices.Sorted(maps.Keys(githubAllowed))
	calls := make([]string, len(commands))
	for i, command := range commands {
		calls[i] = "gh " + command
		if subcommands := githubAllowed[command]; subcommands != nil {
			calls[i] += " " + joinWords(subcommands, "or")
		}
	}
	return "git push is refused in this session, and gh runs only its reads and comments: " + joinWords(calls, "and") +
		"; gh api takes no writing method, no --input and no GraphQL mutation, gh pr review no approval or change request, and gh pr edit no new base." +
		" lym pushes the task branch after it gates your commits, and only lym opens, merges or closes the pull request; commit your change and tell the operator"
}

// joinWords joins words with commas and conjunction before the last, as in a, b or c.
func joinWords(words []string, conjunction string) string {
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + conjunction + " " + words[len(words)-1]
}

// ghWordClass is the grep -E bracket body of the characters one gh argument word holds.
// Such a word holds neither whitespace, a separator, a quote, a redirect nor a backtick.
const ghWordClass = `[:space:]"\\;&|()<>` + "`"

// ghWordChars returns the bracket body of the characters one gh argument word holds in the scope.
func (scope shellScope) ghWordChars() string {
	return ghWordClass + scope.closing
}

// mutationScan returns a grep -E pattern matching the rest of a gh api command in the scope.
// The match runs up to a GraphQL mutation word.
// The scan stays on one command: it stops at an unquoted separator or newline.
// It crosses a newline only inside a quoted string, so a mutation on a later line of a multi-line query is found.
func (scope shellScope) mutationScan() string {
	return `([^;&|\\'"]|\\[^"n]|` + scope.quoted + `)*(mutation|` + scope.quotedOpen + `mutation)`
}

// ghRepoFlagsPattern returns a pattern matching any run of -R or --repo flags with their repository word in the scope.
// It is the one flag gh takes between a command and its subcommand.
func ghRepoFlagsPattern(scope shellScope) string {
	return `([[:space:]]+(-R|--repo)([[:space:]]+|=)[^` + scope.ghWordChars() + `]+)*`
}

// ghArgumentsPattern returns a pattern matching any argument words in the scope after a gh subcommand.
// It also matches the whitespace before the next word, on one command.
func ghArgumentsPattern(scope shellScope) string {
	return `([[:space:]]+` + scope.argument() + `)*[[:space:]]+`
}

// ghWriteMethodPattern matches an HTTP method that writes, in upper or lower case.
const ghWriteMethodPattern = `([Pp][Oo][Ss][Tt]|[Pp][Uu][Tt]|[Pp][Aa][Tt][Cc][Hh]|[Dd][Ee][Ll][Ee][Tt][Ee])`

// optionalQuotePattern matches one JSON-escaped double quote or nothing.
// It is the quote a shell double-quoted word opens or closes with.
const optionalQuotePattern = `(\\")?`

// quotableWord returns a grep -E pattern matching word bare or inside a pair of JSON-escaped double quotes.
func quotableWord(word string) string {
	return optionalQuotePattern + word + optionalQuotePattern
}

// notWordPattern returns a grep -E pattern matching one whole gh argument word in the scope, up to a word end.
// The word is none of words and opens with no dash, so a flag word never matches.
// A word in double quotes is read by what is inside them, so a listed word in quotes is no match and an unlisted one is.
// Each word must be lowercase letters only.
func notWordPattern(scope shellScope, words []string) string {
	return optionalQuotePattern + notWordFrom(scope.ghWordChars(), words, "-") + wordEndPattern
}

// publishCommandPattern returns the grep -E pattern the publish deny matches against the raw PreToolUse payload JSON.
// Each command it matches stands in command position, optionally path-prefixed.
// It matches git followed by any flag words, with -C taking its directory word, and then push as a whole word.
// It matches a gh command, or a subcommand of a command githubAllowed limits, that githubAllowed does not list.
// It matches gh pr review with an approve or request-changes flag, alone or in a cluster of short flags.
// It matches gh pr edit with a base flag, any value attached to the short one included.
// It matches gh api with a writing -X or --method, with --input, or with mutation anywhere in the rest of its command.
// A quoted multi-line query counts for that mutation.
// A command, subcommand or method word may sit in double quotes.
// A gh word opening with a dash is no command, so gh --version passes.
func publishCommandPattern() string {
	return commandRowPattern(publishCommandIn)
}

// publishCommandIn returns the publish deny's alternatives after a command word in the scope, grouped.
func publishCommandIn(scope shellScope) string {
	gh := `gh` + ghRepoFlagsPattern(scope) + `[[:space:]]+`
	subcommand := func(command, sub string) string {
		return quotableWord(command) + ghRepoFlagsPattern(scope) + `[[:space:]]+` + sub
	}
	arguments := ghArgumentsPattern(scope)
	word := scope.word()
	alternatives := []string{
		`git([[:space:]]+(-C[[:space:]=]+` + word + `|-` + word + `))*[[:space:]]+push` + wordEndPattern,
		gh + notWordPattern(scope, slices.Sorted(maps.Keys(githubAllowed))),
		gh + subcommand("pr", quotableWord("review")) + arguments + `(-[A-Za-z]*[ar][A-Za-z]*|--approve|--request-changes)` + wordEndPattern,
		gh + subcommand("pr", quotableWord("edit")) + arguments + `(-B|--base` + wordEndPattern + `)`,
		gh + quotableWord(`api`) + arguments + `(-X[[:space:]=]*|--method([[:space:]]+|=))` + optionalQuotePattern + ghWriteMethodPattern + wordEndPattern,
		gh + quotableWord(`api`) + arguments + `--input` + wordEndPattern,
		gh + quotableWord(`api`) + wordEndPattern + scope.mutationScan(),
	}
	for _, command := range slices.Sorted(maps.Keys(githubAllowed)) {
		if subcommands := githubAllowed[command]; subcommands != nil {
			alternatives = append(alternatives, gh+subcommand(command, notWordPattern(scope, subcommands)))
		}
	}
	return `(` + strings.Join(alternatives, "|") + `)`
}
