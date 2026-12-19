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
const foreignScriptWayForward = " run is refused in a run session here, since none of them runs the language this repository is written in: " +
	"analyse with lym verbs, with jq, grep or awk, or with a helper written in that language, " +
	"and never read the record files lym keeps, such as its gate run records, in place of the lym verb that reports them. " +
	"Name a figure no lym verb reports in your report, and the orch files it as a note"

// foreignScriptInterpreters returns the script interpreters a run session of a hub of language may not call.
// They are the interpreters of every row of languages in table order and then the unrowed ones.
// Each appears once, and none that language lists appears.
func foreignScriptInterpreters(languages langtable.Table, language langtable.Row) []string {
	var every []string
	for _, row := range languages.Rows() {
		every = append(every, row.Files.ScriptInterpreters...)
	}
	var refused []string
	for _, interpreter := range append(every, languages.UnrowedScriptInterpreters()...) {
		if !slices.Contains(language.Files.ScriptInterpreters, interpreter) && !slices.Contains(refused, interpreter) {
			refused = append(refused, interpreter)
		}
	}
	return refused
}

// foreignScriptRows returns the row that refuses a run session of a hub of language every foreign script interpreter,
// or no row when languages leaves none to refuse.
// The interpreters are read from languages.
func foreignScriptRows(languages langtable.Table, language langtable.Row) []Row {
	interpreters := foreignScriptInterpreters(languages, language)
	if len(interpreters) == 0 {
		return nil
	}
	last := len(interpreters) - 1
	listed := interpreters[last]
	if last > 0 {
		listed = strings.Join(interpreters[:last], ", ") + " or " + listed
	}
	steer := "a " + listed + foreignScriptWayForward
	return []Row{{
		// Installed for every run that is not interactive, on every engine, when the launch knows the hub's language.
		// A guardrail, not a barrier: foreignScriptPattern states what it lets through and what it falsely denies.
		Name:     "foreign-script",
		Patterns: []string{foreignScriptPattern(interpreters)},
		Steer:    steer,
		Notice:   steer + ".",
		Switch:   SwitchDenyForeignScripts,
	}}
}

// foreignScriptPattern returns the grep -E pattern the foreign-script row matches in the raw PreToolUse payload JSON.
// It matches one of interpreters as a whole word in command position, optionally path-prefixed.
// A version suffix such as the .12 of python3.12 may follow the word.
// It sees static text only.
// An interpreter behind a launcher such as uv run or npx, behind eval, or behind env with an assignment passes.
// So does one a script's shebang names.
// A program of the same name under another directory, such as tools/node, is falsely denied.
// So is a matching spelling after a separator inside a quote commandPositionPattern misreads.
func foreignScriptPattern(interpreters []string) string {
	quoted := make([]string, len(interpreters))
	for i, interpreter := range interpreters {
		quoted[i] = regexp.QuoteMeta(interpreter)
	}
	return commandPositionPattern + `(` + strings.Join(quoted, "|") + `)(\.[0-9]+)*` + wordEndPattern
}
