// llmcredit.go declares the row that refuses a git commit whose command text credits an LLM or links its session.

package shellguard

import (
	"strings"
	"unicode"
)

// llmCreditRefused names the commit and the lines the LLM credit row refuses.
const llmCreditRefused = "a git commit whose command holds a Co-Authored-By line naming Claude, Anthropic, Codex or OpenAI, or a Claude-Session line, is refused in every lym session"

// steerLLMCreditDeny refuses a Bash git commit that carries such a line.
// It names the same commit without the line as the way forward.
// It must contain no single/double quote or backslash (checked at init).
const steerLLMCreditDeny = llmCreditRefused + ": the operator wants no such line in a commit; make the same commit again without that line"

// noticeLLMCreditDeny tells the agent to leave such a line out, and announces the deny.
const noticeLLMCreditDeny = "A commit message carries no Co-Authored-By line naming Claude, Anthropic, Codex or OpenAI and no Claude-Session line, so never add one: " + llmCreditRefused + "."

// llmCreditRow returns the row that refuses a git commit whose command text holds an LLM credit line.
func llmCreditRow() Row {
	return Row{
		// Installed for every run, the orch included, with no config key.
		// Claude Code's attribution setting drops its own instruction to add the line and stops no agent that writes it.
		// A guardrail, not a barrier.
		// A message file given with -F is not read, so a line that stands only in the file passes.
		// So do a commit made inside a script file, a git alias, eval and a line spelled through a variable.
		// A line given as an unquoted value to -m, as in -m Co-Authored-By:Claude, passes too.
		// So do a name behind a quote or an apostrophe on the line,
		// and a name run together with other letters, such as ClaudeCode.
		// A commit behind an environment assignment, as in GIT_EDITOR=true git commit, passes, as does one behind { or !.
		// So does one behind a wrapper command the command-position prefix does not list, such as timeout.
		// So does one behind a listed wrapper that takes a flag, as in env -i git commit.
		// A co-author whose own name holds one of the four names as a word, such as Claude Monet, is falsely denied.
		// So is a commit beside another command that holds such a line, as in git commit -m x && grep 'Claude-Session: x' f.
		// So is a message that mentions the line right after a quote or a --trailer flag, or at the start of a line.
		// An example is git commit -m "Refuse 'Co-Authored-By: Claude' lines".
		Name:     "llm-credit",
		Patterns: []string{commitCommandPattern, llmCreditLinePattern},
		Steer:    steerLLMCreditDeny,
		Notice:   noticeLLMCreditDeny,
		Switch:   SwitchNone,
	}
}

// commitCommandPattern is the grep -E pattern matching a git commit in command position of the payload JSON.
// It also matches one at the top level after closed heredocs, as when the command first writes its message to a file.
var commitCommandPattern = commandRowPattern(func(scope shellScope) string {
	return gitCommitCommandIn(scope) + wordEndPattern
}) + `|(` + afterClosedHeredocsPattern() + commandWordPrefixPattern + gitCommitCommandIn(shellScopes[0]) + wordEndPattern + `)`

// llmCreditLinePattern is the grep -E pattern matching an LLM credit line anywhere in the payload's command string.
// The line opens after a newline, a quote or a --trailer flag,
// so a message that names one mid-sentence, with no quote or --trailer flag directly before it, is no match.
// A newline spelled \n, as in $'...' or a printf format, counts.
// Its key and the names match in any letter case, and an = may stand for the colon, as git reads a trailer.
// A Co-Authored-By line matches only when one of the names stands in it as a word before any quote.
var llmCreditLinePattern = commandFieldPattern + commandStringRestPattern +
	`(\\n|\\\\n|\\"|'|--trailer([[:space:]]+|=))([[:space:]]|\\t)*(` +
	anyLetterCase("claude-session") + `[[:space:]]*[:=]` +
	`|` + anyLetterCase("co-authored-by") + `[[:space:]]*[:=](([^"\\']|\\t)*([^A-Za-z"\\']|\\t))?(` +
	anyLetterCase("claude") + `|` + anyLetterCase("anthropic") + `|` + anyLetterCase("codex") + `|` + anyLetterCase("openai") +
	`)([^A-Za-z]|$))`

// anyLetterCase returns a grep -E pattern matching word in any letter case.
// word must hold only lowercase letters and dashes.
func anyLetterCase(word string) string {
	var pattern strings.Builder
	for _, char := range word {
		if char == '-' {
			pattern.WriteRune(char)
			continue
		}
		pattern.WriteString("[" + string(unicode.ToUpper(char)) + string(char) + "]")
	}
	return pattern.String()
}
