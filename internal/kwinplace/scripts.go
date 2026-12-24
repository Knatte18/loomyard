// scripts.go fills the KWin scripts the package loads with their input.

package kwinplace

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed query.js
var queryScriptSource string

//go:embed apply.js
var applyScriptSource string

//go:embed arm.js
var armScriptSource string

// scriptInputPlaceholder is what each script holds where its JSON input object goes.
const scriptInputPlaceholder = "__LYM_KWINPLACE_INPUT__"

// Each script logs its report to the journal, and sends it to the report target it is given.

// QueryScript returns the script that reports KWin's state and the tiles of the output named tilingOutput,
// to the report target to, with each line tagged with runID.
func QueryScript(runID string, to ReportTarget, tilingOutput string) string {
	return fillScript(queryScriptSource, struct {
		RunID        string       `json:"runId"`
		Report       ReportTarget `json:"report"`
		TilingOutput string       `json:"tilingOutput"`
	}{runID, to, tilingOutput})
}

// ApplyScript returns the script that carries out order and reports the result to the report target to,
// with each line tagged with runID.
func ApplyScript(runID string, to ReportTarget, order ApplyOrder) string {
	return fillScript(applyScriptSource, struct {
		RunID  string       `json:"runId"`
		Report ReportTarget `json:"report"`
		ApplyOrder
	}{runID, to, order})
}

// ArmScript returns the script that waits for KWin to add the Konsole window whose caption holds title.
// It puts that window on the desktop of id desktop and on the output named tilingOutput.
// An empty desktop moves it nowhere.
// It hands the focus back to the window that held it should KWin give it to the new one.
// It then unloads itself, being loaded under plugin.
// The script tags every line with runID and reports to the target `to` once it waits.
func ArmScript(runID string, to ReportTarget, plugin, tilingOutput, desktop, title string) string {
	return fillScript(armScriptSource, struct {
		RunID         string       `json:"runId"`
		Report        ReportTarget `json:"report"`
		Plugin        string       `json:"plugin"`
		TilingOutput  string       `json:"tilingOutput"`
		Desktop       string       `json:"desktop"`
		Title         string       `json:"title"`
		ResourceClass string       `json:"resourceClass"`
	}{runID, to, plugin, tilingOutput, desktop, title, konsoleResourceClass})
}

// fillScript returns source with its first input placeholder replaced by input as JSON.
// input must be a value that encodes as JSON.
func fillScript(source string, input any) string {
	data, err := json.Marshal(input)
	if err != nil {
		panic(fmt.Sprintf("kwinplace: marshal script input: %v", err))
	}
	return strings.Replace(source, scriptInputPlaceholder, string(data), 1)
}
