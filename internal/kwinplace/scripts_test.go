// scripts_test.go pins the input filled into the apply and arm scripts.

package kwinplace

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestApplyScript_AddressesWindowsByInternalID(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	script := ApplyScript("run1", reportTargetFor(":1.7"), ApplyOrder{
		TilingOutput: "DP-2",
		Desktop:      "desktop-3",
		Moved:        []string{"{c}", "{a}"},
		Snaps:        []Snap{{Window: "{c}", Tile: 1}, {Window: "{b}", Tile: 0}},
		KeepActive:   true,
	})

	got := scriptInput(t, script)
	want := map[string]any{
		"runId": "run1",
		"report": map[string]any{
			"destination": ":1.7",
			"path":        "/org/loomyard/KWinPlace",
			"interface":   "org.loomyard.KWinPlace",
			"method":      "Report",
		},
		"tilingOutput": "DP-2",
		"desktop":      "desktop-3",
		"moved":        []any{"{c}", "{a}"},
		"snaps": []any{
			map[string]any{"window": "{c}", "tile": 1.0},
			map[string]any{"window": "{b}", "tile": 0.0},
		},
		"keepActive": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("input = %v; want %v", got, want)
	}
}

func TestArmScript_CarriesTheWindowTheDesktopAndTheScriptsOwnName(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	script := ArmScript("run3", ReportTarget{}, "lym-kwinplace-run3", "DP-2", "desktop-3", "T1 [ly:P0] slug")

	got := scriptInput(t, script)
	want := map[string]any{
		"runId":         "run3",
		"report":        map[string]any{"destination": "", "path": "", "interface": "", "method": ""},
		"plugin":        "lym-kwinplace-run3",
		"tilingOutput":  "DP-2",
		"desktop":       "desktop-3",
		"title":         "T1 [ly:P0] slug",
		"resourceClass": "org.kde.konsole",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("input = %v; want %v", got, want)
	}
}

// scriptInput returns the JSON input object filled into script.
func scriptInput(t *testing.T, script string) map[string]any {
	t.Helper()
	_, rest, found := strings.Cut(script, "const input = ")
	if !found {
		t.Fatal("script holds no input line")
	}
	line, _, _ := strings.Cut(rest, ";\n")
	var input map[string]any
	if err := json.Unmarshal([]byte(line), &input); err != nil {
		t.Fatalf("input line %q: %v", line, err)
	}
	return input
}
