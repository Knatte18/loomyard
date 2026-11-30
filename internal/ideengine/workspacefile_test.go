// workspacefile_test.go covers the workspace builder over settings files in temporary directories.

package ideengine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// builtWorkspace is the part of a built workspace file the builder's tests read.
type builtWorkspace struct {
	Folders  []vscode.WorkspaceFolder `json:"folders"`
	Settings map[string]any           `json:"settings"`
	Tasks    *struct {
		Tasks []map[string]any `json:"tasks"`
	} `json:"tasks"`
}

// settingsDir returns a temporary anchor whose .vscode/settings.json holds content; "" writes no file.
func settingsDir(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if content == "" {
		return dir
	}
	if err := os.MkdirAll(filepath.Join(dir, ".vscode"), 0o755); err != nil {
		t.Fatalf("create .vscode: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".vscode", "settings.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	return dir
}

// unreadableSettingsDir returns a temporary anchor with a directory where settings.json belongs.
func unreadableSettingsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".vscode", "settings.json"), 0o755); err != nil {
		t.Fatalf("plant a directory at settings.json: %v", err)
	}
	return dir
}

// buildWorkspace builds file and decodes the result.
func buildWorkspace(t *testing.T, file fabriclayout.WorkspaceFile) builtWorkspace {
	t.Helper()
	data, err := BuildWorkspaceFile(file)
	if err != nil {
		t.Fatalf("BuildWorkspaceFile: %v", err)
	}
	if !strings.HasPrefix(string(data), "{\n") {
		t.Errorf("built file starts %q; want a first line that is a bare {", data[:min(len(data), 20)])
	}
	var built builtWorkspace
	if err := json.Unmarshal(data, &built); err != nil {
		t.Fatalf("built file is not valid JSON: %v\n%s", err, data)
	}
	return built
}

// TestBuildWorkspaceFile is not parallel at its top level: its task rows swap the package's LymBinary seam.
// The rows that swap nothing run as one parallel group after them.
func TestBuildWorkspaceFile(t *testing.T) {
	tiergate.Require(t, 0)

	taskRows := []struct {
		name        string
		resolve     func() (string, error)
		beam        string
		noAnchor    bool
		wantCommand string
		wantBeam    string
	}{
		{"HubFileRunsForRoot", func() (string, error) { return "/opt/lym", nil }, "", false, "/opt/lym", "root"},
		{"BeamFileRunsForThatBeam", func() (string, error) { return "/opt/lym", nil }, "some-beam", false, "/opt/lym", "some-beam"},
		{"UnresolvedBinaryFallsBackToBareLym", func() (string, error) { return "", errors.New("no binary") }, "some-beam", false, "lym", "some-beam"},
		{"NoAnchorCarriesNoTask", func() (string, error) { return "/opt/lym", nil }, "some-beam", true, "", ""},
	}
	for _, tt := range taskRows {
		t.Run(tt.name, func(t *testing.T) {
			previous := LymBinary
			t.Cleanup(func() { LymBinary = previous })
			LymBinary = tt.resolve
			anchor := settingsDir(t, "")
			file := fabriclayout.WorkspaceFile{Beam: tt.beam, Title: "T", Anchor: anchor, PrimeAnchor: anchor}
			if tt.noAnchor {
				file.Anchor = ""
			}

			built := buildWorkspace(t, file)

			if tt.noAnchor {
				if built.Tasks != nil {
					t.Errorf("tasks = %+v; want none with no anchor", built.Tasks)
				}
				return
			}
			if built.Tasks == nil || len(built.Tasks.Tasks) != 1 {
				t.Fatalf("tasks = %+v; want one task", built.Tasks)
			}
			task := built.Tasks.Tasks[0]
			if task["command"] != tt.wantCommand ||
				!reflect.DeepEqual(task["args"], []any{"beam", "start", tt.wantBeam}) ||
				!reflect.DeepEqual(task["options"], map[string]any{"cwd": anchor}) {
				t.Errorf("task = %v; want command %q, args [beam start %s], cwd %s", task, tt.wantCommand, tt.wantBeam, anchor)
			}
		})
	}

	t.Run("Settings", func(t *testing.T) {
		const beamColor = "#7d2d6b"
		beamSettings := `{"source": "beam", "workbench.colorCustomizations": {"titleBar.activeBackground": "` + beamColor + `"}}`
		rows := []struct {
			name string
			beam string
			// anchor makes the file's own anchor; nil leaves it empty, and the hub file takes the prime's.
			anchor       func(t *testing.T) string
			wantSource   string
			wantTitleBar string
		}{
			{"HubFileSplicesThePrimes", "", nil, "prime", vscode.PrimeColor},
			{"BeamFileSplicesItsOwn", "b", func(t *testing.T) string { return settingsDir(t, beamSettings) }, "beam", beamColor},
			{"BeamWithNoSettingsSplicesThePrimes", "b", func(t *testing.T) string { return settingsDir(t, "") }, "prime", vscode.PrimeColor},
			{"BeamWithUnreadableSettingsSplicesThePrimes", "b", unreadableSettingsDir, "prime", vscode.PrimeColor},
			{"BeamWithNoAnchorSplicesThePrimes", "b", nil, "prime", vscode.PrimeColor},
		}
		for _, tt := range rows {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				prime := settingsDir(t, `{"source": "prime"}`)
				folders := []fabriclayout.WorkspaceFolder{{Name: "one", Path: "a/one"}, {Name: "two", Path: "two"}}
				file := fabriclayout.WorkspaceFile{Beam: tt.beam, Folders: folders, Title: "the title", PrimeAnchor: prime}
				switch {
				case tt.anchor != nil:
					file.Anchor = tt.anchor(t)
				case tt.beam == "":
					file.Anchor = prime
				}

				built := buildWorkspace(t, file)

				wantFolders := []vscode.WorkspaceFolder{{Name: "one", Path: "a/one"}, {Name: "two", Path: "two"}}
				if !slices.Equal(built.Folders, wantFolders) {
					t.Errorf("folders = %v; want %v", built.Folders, wantFolders)
				}
				colors, _ := built.Settings["workbench.colorCustomizations"].(map[string]any)
				if built.Settings["source"] != tt.wantSource || built.Settings["window.title"] != "the title" ||
					colors["titleBar.activeBackground"] != tt.wantTitleBar || colors["activityBar.background"] != vscode.WorkspaceColor {
					t.Errorf("settings = %v; want source %q, title %q, title bar %s and activity bar %s", built.Settings, tt.wantSource, "the title", tt.wantTitleBar, vscode.WorkspaceColor)
				}
			})
		}

		t.Run("UnreadablePrimeSettingsAreTheError", func(t *testing.T) {
			t.Parallel()
			prime := unreadableSettingsDir(t)

			checkErr := CheckPrimeSettings(prime)
			_, buildErr := BuildWorkspaceFile(fabriclayout.WorkspaceFile{Title: "T", Anchor: prime, PrimeAnchor: prime})

			for call, err := range map[string]error{"CheckPrimeSettings": checkErr, "BuildWorkspaceFile": buildErr} {
				if err == nil || !strings.HasPrefix(err.Error(), "read prime settings: ") {
					t.Errorf("%s error = %v; want one starting %q", call, err, "read prime settings: ")
				}
			}
			if err := CheckPrimeSettings(settingsDir(t, "")); err != nil {
				t.Errorf("CheckPrimeSettings with no settings file = %v; want nil", err)
			}
		})
	})
}

// TestBuildWorkspaceFile_WarnsAboutRelativeSettingKeys is not parallel: it captures the process-wide logger.
func TestBuildWorkspaceFile_WarnsAboutRelativeSettingKeys(t *testing.T) {
	tiergate.Require(t, 0)
	prime := settingsDir(t, `{"x": "./rel"}`)
	logs := logcapture.Capture(t)

	buildWorkspace(t, fabriclayout.WorkspaceFile{Title: "T", Anchor: prime, PrimeAnchor: prime})

	if got := logs.String(); !strings.Contains(got, "x") || !strings.Contains(got, "hub directory") {
		t.Errorf("log = %q; want a warning naming the key x and the hub directory", got)
	}
}
