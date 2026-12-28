// guards.go renders the PreToolUse denies a Codex launch carries: the question-tool deny and the shell guard table.
// The same denies also render as the deny notice that opens the Codex developer instructions.
// The installed rows are one Bash entry that prints Codex's deny decision for the first row whose patterns all match.

package codexengine

import (
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// foregroundPhrase is Codex's phrase for running a long command in the foreground.
const foregroundPhrase = "with the shell command timeout set to 3600000 milliseconds"

// toolMatcherBash is the tool name that Codex's PreToolUse payload carries for a shell command.
const toolMatcherBash = "Bash"

// guardInputs are the launch inputs that decide which shell guard rows a launch installs and announces.
// A read-only launch installs the read-only shell rows alone.
// Codex has no edit deny of the spec's output files:
// the one hook the engine places on apply_patch is the PostToolUse edit record,
// which runs after the patch and cannot refuse it.
// The engine therefore meets no read-only requirement.
type guardInputs struct {
	shellguard.SwitchInputs
	// strayLymDirs follows the `StrayLymDirs` field of the shuttle config; a root it names adds the lym directory row.
	strayLymDirs shellguard.StrayLymDirs
	// hubLanguages are the rows of the hub's languages from its gate config;
	// they add the foreign-script row when each lists source extensions.
	hubLanguages []langtable.Row
	// languages is the language table hubLanguages are rows of, which the foreign-script row is built over.
	languages langtable.Table
}

// pythonAllowedCheck returns the command the python row's hook runs on a matching call.
// It asks the lym binary at lymPath whether the shuttle config the launch read allows Python now.
// The command answers for the session whose working directory it runs in.
// It exits 0 only when Python is allowed, and it prints nothing.
func pythonAllowedCheck(lymPath string) string {
	return shell.Posix().Quote(lymPath) + " shuttle " + shuttleengine.PythonAllowedHookVerb + " >/dev/null 2>&1"
}

// switchLiveCheck maps a shellguard.Switch whose hook decides on each matching call to the command it asks.
// The command is rendered over the path of the lym binary that runs it.
// The hook denies a matching call unless that command exits 0.
var switchLiveCheck = map[shellguard.Switch]func(lymPath string) string{
	shellguard.SwitchDenyPython: pythonAllowedCheck,
}

// installedGuards returns the shell guard rows a launch with in installs over the hub's refuse list, in table order.
func installedGuards(refuseRaw []string, in guardInputs) []shellguard.Row {
	var rows []shellguard.Row
	for _, row := range shellguard.Rows(foregroundPhrase, refuseRaw, in.strayLymDirs, in.languages, in.hubLanguages...) {
		if row.Switch.Installed(in.SwitchInputs) {
			rows = append(rows, row)
		}
	}
	return rows
}

// sharedPatternVariable returns the name of the shell variable that holds the i-th shared pattern in a guard command.
func sharedPatternVariable(i int) string {
	return "p" + strconv.Itoa(i)
}

// quoteGuardPattern returns pattern as one shell word.
// Each shared pattern in it is an expansion of that pattern's variable.
func quoteGuardPattern(pattern string) string {
	posix := shell.Posix()
	word := posix.Quote(pattern)
	for i, shared := range shellguard.SharedPatterns() {
		quoted := posix.Quote(shared)
		word = strings.ReplaceAll(word, quoted[1:len(quoted)-1], `'"$`+sharedPatternVariable(i)+`"'`)
	}
	return word
}

// guardClause returns the part of a guard command that decides on row.
// It prints the row's Codex deny and exits 0 when the payload matches all the row's patterns.
// For a row whose switch has a live check, that check, run through the lym binary at lymPath, must also fail.
// A pattern may hold a single quote.
func guardClause(row shellguard.Row, lymPath string) string {
	conditions := make([]string, len(row.Patterns))
	for i, pattern := range row.Patterns {
		conditions[i] = `printf '%s' "$in" | grep -Eq ` + quoteGuardPattern(pattern)
	}
	if check, live := switchLiveCheck[row.Switch]; live {
		conditions = append(conditions, "! "+check(lymPath))
	}
	return "if " + strings.Join(conditions, " && ") + "; then echo " + shell.Posix().Quote(shellguard.DenyOutput(row.SteerFor(engineName))) + "; exit 0; fi; "
}

// guardCommand returns the one hook command of rows, over the lym binary at lymPath.
// The command prints the Codex deny of the first row that refuses the payload, in order,
// and the empty hook output when none does, exiting 0 either way.
// It holds the text the rows' patterns share once, since every guard rides one launch argument of bounded size.
func guardCommand(rows []shellguard.Row, lymPath string) string {
	var command strings.Builder
	command.WriteString(`in=$(cat); `)
	for i, shared := range shellguard.SharedPatterns() {
		command.WriteString(sharedPatternVariable(i) + "=" + shell.Posix().Quote(shared) + "; ")
	}
	for _, row := range rows {
		command.WriteString(guardClause(row, lymPath))
	}
	return command.String() + emptyHookOutput
}

// questionToolPattern matches a payload whose tool name ends in request_user_input or request_user_input_async,
// so a name Codex prefixes with its namespace, as it prefixes spawn_agent, still matches.
const questionToolPattern = `"tool_name":[[:space:]]*"[^"]*request_user_input(_async)?"`

// steerQuestionDeny is the reason the question-tool deny gives the model: an autonomous run has no operator to answer.
// It holds no quote or backslash, since it rides a shell-quoted JSON constant.
const steerQuestionDeny = "you cannot ask the operator a question here. If you are blocked or need operator input, state the question as your final message and end your turn WITHOUT writing the result file. The run then waits for the answer, which arrives as your next turn."

// noticeQuestionDeny announces the question-tool deny in the developer instructions.
const noticeQuestionDeny = "request_user_input is unavailable: when blocked or needing operator input, state the question as your final message and end your turn without writing the result file; the run then waits for the answer, which arrives as your next turn."

// questionDenyCommand returns the hook command of the question-tool deny.
// The command prints Codex's deny when the payload names a question tool and the empty hook output otherwise,
// exiting 0 either way.
func questionDenyCommand() string {
	posix := shell.Posix()
	return `grep -Eq ` + posix.Quote(questionToolPattern) + ` && echo ` + posix.Quote(shellguard.DenyOutput(steerQuestionDeny)) + ` || ` + emptyHookOutput
}

// denyNotice returns the sentences announcing a launch's denies to a Codex session, space-separated, or "" for none:
// the question-tool deny's when questionDeny is set, then each of rows' that a launch with in announces.
func denyNotice(questionDeny bool, rows []shellguard.Row, in guardInputs) string {
	var notices []string
	if questionDeny {
		notices = append(notices, noticeQuestionDeny)
	}
	for _, row := range rows {
		if row.Switch.Announced(in.SwitchInputs) {
			notices = append(notices, row.NoticeFor(engineName))
		}
	}
	return strings.Join(notices, " ")
}
