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

// QueryScript returns the script that reports KWin's state.
// The script tags every line with runID and reads the tiles of the output named tilingOutput.
func QueryScript(runID, tilingOutput string) string {
	return fillScript(queryScriptSource, struct {
		RunID        string `json:"runId"`
		TilingOutput string `json:"tilingOutput"`
	}{runID, tilingOutput})
}

// ApplyScript returns the script that carries out order and reports the result, tagging every line with runID.
func ApplyScript(runID string, order ApplyOrder) string {
	return fillScript(applyScriptSource, struct {
		RunID string `json:"runId"`
		ApplyOrder
	}{runID, order})
}

// ArmScript returns the script that waits for KWin to add the Konsole window whose caption holds title.
// It puts that window on the desktop of id desktop and on the output named tilingOutput.
// An empty desktop moves it nowhere.
// It hands the focus back to the window that held it should KWin give it to the new one.
// It then unloads itself, being loaded under plugin.
// The script tags every line with runID and reports once it waits.
func ArmScript(runID, plugin, tilingOutput, desktop, title string) string {
	return fillScript(armScriptSource, struct {
		RunID         string `json:"runId"`
		Plugin        string `json:"plugin"`
		TilingOutput  string `json:"tilingOutput"`
		Desktop       string `json:"desktop"`
		Title         string `json:"title"`
		ResourceClass string `json:"resourceClass"`
	}{runID, plugin, tilingOutput, desktop, title, konsoleResourceClass})
}

func fillScript(source string, input any) string {
	data, err := json.Marshal(input)
	if err != nil {
		panic(fmt.Sprintf("kwinplace: marshal script input: %v", err))
	}
	return strings.Replace(source, scriptInputPlaceholder, string(data), 1)
}
