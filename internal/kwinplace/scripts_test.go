// scripts_test.go pins the input filled into the apply and desktops scripts.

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

	script := ApplyScript("run1", ApplyOrder{
		TilingOutput: "DP-2",
		Desktop:      "desktop-3",
		Rows:         2,
		Cols:         2,
		Zones:        []string{"{a}", "{b}", "{c}", ""},
		Moved:        []string{"{c}", "{a}"},
	})

	got := scriptInput(t, script)
	want := map[string]any{
		"runId":        "run1",
		"tilingOutput": "DP-2",
		"desktop":      "desktop-3",
		"rows":         2.0,
		"cols":         2.0,
		"zones":        []any{"{a}", "{b}", "{c}", ""},
		"moved":        []any{"{c}", "{a}"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("input = %v; want %v", got, want)
	}
}

func TestDesktopsScript_CarriesEachDesktopToCreate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := scriptInput(t, DesktopsScript("run2", []NewDesktop{{Position: 3, Name: "B3"}, {Position: 4}}))
	want := map[string]any{
		"runId": "run2",
		"create": []any{
			map[string]any{"position": 3.0, "name": "B3"},
			map[string]any{"position": 4.0, "name": ""},
		},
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
