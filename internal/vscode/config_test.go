// config_test.go covers config generation for WriteConfig, across fresh and existing .vscode files.

package vscode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testLook is a look with a light worktree colour, so the two bars take different text colours.
var testLook = Look{Title: "TST: test-slug", ProjectColor: PrimeColor, WorktreeColor: "#ffeb3b"}

// assertLook asserts settings carry testLook's window title and exactly lym's title-bar and activity-bar colour keys.
func assertLook(t *testing.T, settings map[string]any) {
	t.Helper()
	if got := settings["window.title"]; got != testLook.Title {
		t.Errorf("window.title = %v; want %q", got, testLook.Title)
	}
	want := map[string]any{
		"titleBar.activeBackground":      PrimeColor,
		"titleBar.inactiveBackground":    PrimeColor,
		"titleBar.activeForeground":      "#ffffff",
		"titleBar.inactiveForeground":    "#ffffffaa",
		"activityBar.background":         "#ffeb3b",
		"activityBar.foreground":         "#000000",
		"activityBar.inactiveForeground": "#000000aa",
	}
	if got := settings["workbench.colorCustomizations"]; !reflect.DeepEqual(got, want) {
		t.Errorf("workbench.colorCustomizations = %v; want %v", got, want)
	}
}

// TestWriteVSCodeConfigCreatesFilesWhenAbsent pins the full generated config:
// the settings.json keys, and the one on-demand reed attach task with its command, args and presentation.
// The config has no folder-open trigger, and its settings hold no workspace trust key.
//
//testtiming:keep pins the whole settings.json and the attach task's shape, which no covering test asserts
func TestWriteVSCodeConfigCreatesFilesWhenAbsent(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	lymPath := "/opt/lym/bin/lym"

	if err := WriteConfig(dir, ".", testLook, true, lymPath); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	settingsData, err := os.ReadFile(filepath.Join(dir, ".vscode", "settings.json"))
	if err != nil {
		t.Fatalf("failed to read settings.json: %v", err)
	}
	var settings map[string]any
	if err := json.Unmarshal(settingsData, &settings); err != nil {
		t.Fatalf("settings.json is not valid JSON: %v", err)
	}
	assertLook(t, settings)
	var keys []string
	for key := range settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	wantKeys := []string{
		"files.watcherExclude",
		"terminal.integrated.defaultLocation",
		"window.title",
		"workbench.colorCustomizations",
		"workbench.editorAssociations",
		"workbench.secondarySideBar.defaultVisibility",
		"workbench.startupEditor",
	}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Errorf("settings.json keys = %q; want %q", keys, wantKeys)
	}
	if got := settings["terminal.integrated.defaultLocation"]; got != "editor" {
		t.Errorf("terminal.integrated.defaultLocation = %v; want \"editor\" so the reed attach terminal opens in the main area", got)
	}
	watcherExclude, ok := settings["files.watcherExclude"].(map[string]any)
	if !ok {
		t.Fatalf("files.watcherExclude not found or not a map in settings.json")
	}
	if excludeLym := watcherExclude["**/_lym/**"]; excludeLym != true {
		t.Fatalf("files.watcherExclude[**/_lym/**] = %v; want true", excludeLym)
	}

	tasks := readTasksFile(t, dir).Tasks
	if len(tasks) != 2 {
		t.Fatalf("got %d tasks, want exactly 2: %v", len(tasks), tasks)
	}
	assertBoardOpenTask(t, tasks[1], lymPath)
	task := tasks[0]
	if task["label"] != "reed attach" {
		t.Errorf("label = %v; want reed attach", task["label"])
	}
	if task["command"] != lymPath {
		t.Errorf("command = %v; want %q", task["command"], lymPath)
	}
	args, _ := task["args"].([]any)
	if len(args) != 2 || args[0] != "reed" || args[1] != "attach" {
		t.Errorf("args = %v; want [reed attach]", task["args"])
	}
	for _, key := range []string{"runOptions", "dependsOn"} {
		if _, ok := task[key]; ok {
			t.Errorf("task carries %s = %v; want none, so opening the folder runs nothing", key, task[key])
		}
	}
	presentation, ok := task["presentation"].(map[string]any)
	if !ok {
		t.Fatalf("task missing presentation")
	}
	wantPresentation := map[string]any{"reveal": "always", "panel": "new", "echo": true, "focus": true}
	for key, want := range wantPresentation {
		if presentation[key] != want {
			t.Errorf("presentation.%s = %v; want %v", key, presentation[key], want)
		}
	}
}

// assertBoardOpenTask asserts task is the on-demand board open task running lymPath, with no folder-open trigger.
// Its terminal shows on every run without taking focus.
func assertBoardOpenTask(t *testing.T, task map[string]any, lymPath string) {
	t.Helper()
	if task["label"] != "board open" || task["type"] != "shell" || task["command"] != lymPath {
		t.Errorf("task = %v; want the shell task board open running %q", task, lymPath)
	}
	args, _ := task["args"].([]any)
	if len(args) != 2 || args[0] != "board" || args[1] != "open" {
		t.Errorf("args = %v; want [board open]", task["args"])
	}
	if _, ok := task["runOptions"]; ok {
		t.Errorf("task carries runOptions %v; want none", task["runOptions"])
	}
	presentation, _ := task["presentation"].(map[string]any)
	wantPresentation := map[string]any{"reveal": "always", "focus": false, "echo": true, "panel": "shared"}
	if !reflect.DeepEqual(presentation, wantPresentation) {
		t.Errorf("presentation = %v; want %v", presentation, wantPresentation)
	}
}

// tasksFile is the decoded shape of a generated tasks.json.
type tasksFile struct {
	Version string           `json:"version"`
	Tasks   []map[string]any `json:"tasks"`
}

// readTasksFile reads and decodes the tasks.json that WriteConfig wrote under dir.
func readTasksFile(t *testing.T, dir string) tasksFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".vscode", "tasks.json"))
	if err != nil {
		t.Fatalf("failed to read tasks.json: %v", err)
	}
	var tasks tasksFile
	if err := json.Unmarshal(data, &tasks); err != nil {
		t.Fatalf("tasks.json is not valid JSON: %v", err)
	}
	return tasks
}

// TestWriteConfigFallsBackToBareName pins that an empty lym path degrades to the bare binary name in the generated task.
func TestWriteConfigFallsBackToBareName(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	if err := WriteConfig(dir, ".", testLook, true, ""); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	tasks := readTasksFile(t, dir).Tasks
	if len(tasks) != 2 {
		t.Fatalf("got %d tasks, want exactly 2: %v", len(tasks), tasks)
	}
	for _, task := range tasks {
		if task["command"] != "lym" {
			t.Errorf("%v command = %v; want lym", task["label"], task["command"])
		}
	}
}

// TestWriteConfigRewritesOwnSettingsKeysAndOverwritesTasks pins a rerun over existing files.
// It sets lym's title and colour keys in settings.json, keeping its other keys and colour customizations;
// it replaces tasks.json.
//
//testtiming:keep pins the kept settings keys and the overwritten tasks.json, which the gitignore test does not assert
func TestWriteConfigRewritesOwnSettingsKeysAndOverwritesTasks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	vscodePath := filepath.Join(dir, ".vscode")
	if err := os.MkdirAll(vscodePath, 0o755); err != nil {
		t.Fatalf("failed to create .vscode: %v", err)
	}
	settingsPath := filepath.Join(vscodePath, "settings.json")
	existing := "{\n  // operator note\n  \"custom\": \"value\",\n  \"window.title\": \"old\",\n  \"workbench.colorCustomizations\": {\"titleBar.activeBackground\": \"#2d7d46\", \"statusBar.background\": \"#123456\"},\n}"
	if err := os.WriteFile(settingsPath, []byte(existing), 0o644); err != nil {
		t.Fatalf("failed to write original settings.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vscodePath, "tasks.json"), []byte(`{"version":"999.0.0"}`), 0o644); err != nil {
		t.Fatalf("failed to write original tasks.json: %v", err)
	}

	if err := WriteConfig(dir, ".", testLook, true, "/opt/lym/bin/lym"); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("failed to read settings.json: %v", err)
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatalf("settings.json is not valid JSON: %v\n%s", err, data)
	}
	if settings["custom"] != "value" {
		t.Errorf("custom = %v; want the operator's value kept", settings["custom"])
	}
	customizations, _ := settings["workbench.colorCustomizations"].(map[string]any)
	if customizations["statusBar.background"] != "#123456" {
		t.Errorf("statusBar.background = %v; want the operator's value kept", customizations["statusBar.background"])
	}
	delete(customizations, "statusBar.background")
	assertLook(t, settings)
	if _, ok := settings["files.watcherExclude"]; ok {
		t.Errorf("files.watcherExclude added to an existing settings.json; want only lym's title and colour keys set")
	}
	tasks := readTasksFile(t, dir)
	if tasks.Version != "2.0.0" {
		t.Errorf("tasks.json was not overwritten: version = %v", tasks.Version)
	}
	if len(tasks.Tasks) != 2 || tasks.Tasks[0]["label"] != "reed attach" {
		t.Fatalf("tasks = %v; want the reed attach and board open tasks", tasks.Tasks)
	}
	assertBoardOpenTask(t, tasks.Tasks[1], "/opt/lym/bin/lym")
}

// TestWriteConfigOwnsMarkdownPreviewEntry pins the "*.md" editor association.
// It sets the association to the markdown preview when asked to render;
// when not, it removes the association only while it names the preview.
// Every other association is kept.
func TestWriteConfigOwnsMarkdownPreviewEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		render   bool
		// want is the workbench.editorAssociations value after the write, nil for no key.
		want any
	}{
		{name: "FreshFileRendered", render: true, want: map[string]any{"*.md": "vscode.markdown.preview.editor"}},
		{name: "FreshFileNotRendered", render: false, want: nil},
		{
			name:     "RenderKeepsOtherAssociations",
			existing: `{"workbench.editorAssociations": {"*.png": "imagePreview.previewEditor", "*.md": "default"}}`,
			render:   true,
			want:     map[string]any{"*.png": "imagePreview.previewEditor", "*.md": "vscode.markdown.preview.editor"},
		},
		{
			name:     "OffRemovesPreviewAndEmptyMap",
			existing: `{"workbench.editorAssociations": {"*.md": "vscode.markdown.preview.editor"}}`,
			render:   false,
			want:     nil,
		},
		{
			name:     "OffKeepsOperatorsMarkdownEditor",
			existing: `{"workbench.editorAssociations": {"*.md": "default"}}`,
			render:   false,
			want:     map[string]any{"*.md": "default"},
		},
		{
			name:     "RenderReplacesNullAssociations",
			existing: `{"workbench.editorAssociations": null}`,
			render:   true,
			want:     map[string]any{"*.md": "vscode.markdown.preview.editor"},
		},
		{
			name:     "RenderKeepsArrayFormAssociations",
			existing: `{"workbench.editorAssociations": [{"viewType": "imagePreview.previewEditor", "filenamePattern": "*.png"}]}`,
			render:   true,
			want:     []any{map[string]any{"viewType": "imagePreview.previewEditor", "filenamePattern": "*.png"}},
		},
		{
			name:     "OffKeepsArrayFormAssociations",
			existing: `{"workbench.editorAssociations": [{"viewType": "imagePreview.previewEditor", "filenamePattern": "*.png"}]}`,
			render:   false,
			want:     []any{map[string]any{"viewType": "imagePreview.previewEditor", "filenamePattern": "*.png"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			settingsPath := filepath.Join(dir, ".vscode", "settings.json")
			if tt.existing != "" {
				if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(settingsPath, []byte(tt.existing), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if err := WriteConfig(dir, ".", testLook, tt.render, "/opt/lym/bin/lym"); err != nil {
				t.Fatalf("WriteConfig(render %v) failed: %v", tt.render, err)
			}

			data, err := os.ReadFile(settingsPath)
			if err != nil {
				t.Fatalf("read settings.json: %v", err)
			}
			var settings map[string]any
			if err := json.Unmarshal(data, &settings); err != nil {
				t.Fatalf("settings.json is not valid JSON: %v\n%s", err, data)
			}
			if got := settings["workbench.editorAssociations"]; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("WriteConfig(render %v) workbench.editorAssociations = %v; want %v", tt.render, got, tt.want)
			}
		})
	}
}

// TestWriteConfigLeavesUndecodableSettingsAlone pins that a settings.json that is not a JSON object keeps its bytes;
// tasks.json is still written.
func TestWriteConfigLeavesUndecodableSettingsAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, content := range []string{"{not json", "[1, 2]", "null"} {
		dir := t.TempDir()
		settingsPath := filepath.Join(dir, ".vscode", "settings.json")
		if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settingsPath, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := WriteConfig(dir, ".", testLook, true, "/opt/lym/bin/lym"); err != nil {
			t.Fatalf("WriteConfig(%q settings) failed: %v", content, err)
		}

		if got, _ := os.ReadFile(settingsPath); string(got) != content {
			t.Errorf("settings.json = %q; want %q untouched", got, content)
		}
		if tasks := readTasksFile(t, dir); len(tasks.Tasks) != 2 {
			t.Errorf("tasks = %v; want the reed attach and board open tasks", tasks.Tasks)
		}
	}
}

// TestWriteConfigLeavesGitignoreAlone pins that WriteConfig neither creates a .gitignore nor modifies an existing one.
//
//testtiming:keep pins that no .gitignore is created or modified, which its covering tests do not assert
func TestWriteConfigLeavesGitignoreAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	if err := WriteConfig(dir, ".", testLook, true, "/opt/lym/bin/lym"); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); !os.IsNotExist(err) {
		t.Errorf(".gitignore should not exist, stat err = %v", err)
	}

	existing := []byte("build/\n")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), existing, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteConfig(dir, ".", testLook, true, "/opt/lym/bin/lym"); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(got) != string(existing) {
		t.Errorf(".gitignore modified: %q", got)
	}
}
