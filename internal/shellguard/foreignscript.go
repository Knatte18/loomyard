// foreignscript.go declares the row that refuses a run session the script interpreters of other languages.

package shellguard

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// foreignScriptWayForward follows the list of refused interpreters in the foreign-script row's steer.
// It names the analysis routes a run session keeps and who acts on a figure no lym verb reports.
const foreignScriptWayForward = " run is refused in a run session here, since none of them runs a language this repository is written in: " +
	"analyse with lym verbs, with jq, grep or awk, or with a helper written in such a language, " +
	"and never read the record files lym keeps, such as its gate run records, in place of the lym verb that reports them. " +
	"Name a figure no lym verb reports in your report, and the orch files it as a note"

// foreignScriptNamedByTask ends the foreign-script row's steer.
// It says what a session does when its task names a refused program.
// It must contain no single/double quote or backslash (checked by a test).
const foreignScriptNamedByTask = ". When the task itself names such a program, the refusal still stands " +
	"and nothing the record says lifts it; leave the step out, name it in your report as not made, " +
	"and ask your parent with lym creel post --parent --expect-reply to record that the step is dropped or run outside the run; " +
	"with no parent, or in a session that may not send mail, the report alone carries it, " +
	"and your own instructions say whether to stop"

// knowsEveryLanguage reports whether hub, a hub's language rows, holds a row and each row lists source extensions.
// A row that lists none stands for a language the table does not know, whose interpreters are unknown too.
func knowsEveryLanguage(hub []langtable.Row) bool {
	return len(hub) > 0 && !slices.ContainsFunc(hub, func(row langtable.Row) bool { return len(row.Files.SourceExtensions) == 0 })
}

// foreignScriptInterpreters returns the script interpreters a run session of a hub of the rows hub may not call.
// They are the interpreters of every row of languages in table order and then the unrowed ones.
// Each appears once, and none that a row of hub lists appears.
func foreignScriptInterpreters(languages langtable.Table, hub []langtable.Row) []string {
	var own, every []string
	for _, row := range hub {
		own = append(own, row.Files.ScriptInterpreters...)
	}
	for _, row := range languages.Rows() {
		every = append(every, row.Files.ScriptInterpreters...)
	}
	var refused []string
	for _, interpreter := range append(every, languages.UnrowedScriptInterpreters()...) {
		if !slices.Contains(own, interpreter) && !slices.Contains(refused, interpreter) {
			refused = append(refused, interpreter)
		}
	}
	return refused
}

// foreignScriptRows returns the row that refuses a run session of a hub of the rows hub every foreign script interpreter,
// or no row when languages leaves none to refuse.
func foreignScriptRows(languages langtable.Table, hub []langtable.Row) []Row {
	interpreters := foreignScriptInterpreters(languages, hub)
	if len(interpreters) == 0 {
		return nil
	}
	last := len(interpreters) - 1
	listed := interpreters[last]
	if last > 0 {
		listed = strings.Join(interpreters[:last], ", ") + " or " + listed
	}
	refusal := "a " + listed + foreignScriptWayForward
	return []Row{{
		// Installed for every run that is not interactive, on every engine, when the launch knows the hub's languages.
		// A guardrail, not a barrier: foreignScriptPattern states what it lets through and what it falsely denies.
		Name:     "foreign-script",
		Patterns: []string{foreignScriptPattern(interpreters)},
		Steer:    refusal + foreignScriptNamedByTask,
		Notice:   refusal + ".",
		Switch:   SwitchDenyForeignScripts,
	}}
}

// foreignScriptPattern returns a grep -E pattern matching, in the raw PreToolUse payload JSON,
// one of interpreters as a whole word in command position, optionally path-prefixed.
// A version suffix such as the .12 of python3.12 may follow the word.
// It sees static text only.
// An interpreter behind a launcher such as uv run or npx, or behind eval, passes.
// So does one a script's shebang names.
// A program of the same name under another directory, such as tools/node, is falsely denied.
// So is a matching spelling after a separator inside a misread quote.
func foreignScriptPattern(interpreters []string) string {
	quoted := make([]string, len(interpreters))
	for i, interpreter := range interpreters {
		quoted[i] = regexp.QuoteMeta(interpreter)
	}
	return commandPositionPattern() + `(` + strings.Join(quoted, "|") + `)(\.[0-9]+)*` + wordEndPattern
}
