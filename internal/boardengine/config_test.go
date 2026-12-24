// config_test.go holds the unit tests for boardengine.LoadConfig.

package boardengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoadConfig_ScalarKeysAndTemplateDefaults checks two things:
// that LoadConfig reads the scalar keys and the board.intake_trusted_logins list,
// and that it resolves absent board.types and board.labels keys to the template defaults.
// A path: key of any shape is ignored, because Config.Path is tagged yaml:"-".
// The board data dir is owned by fabriclayout.BoltDir, with no relative-path resolution and no env override.
// It sets an environment variable, so it runs serially.
func TestLoadConfig_ScalarKeysAndTemplateDefaults(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("TEST_BOARD_PATH", t.TempDir())
	tests := []struct {
		name    string
		pathKey string
	}{
		{"no path key", ""},
		{"absolute path key", "path: " + t.TempDir() + "\n"},
		{"relative path key", "path: ../custom_board\n"},
		{"env path key", "path: ${env:TEST_BOARD_PATH}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeBoardConfig(t, tt.pathKey+"readme: Home.md\ndesign_prefix: proposal-\nintake_trusted_logins: [work-login]\n")

			cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Path != "" {
				t.Errorf("expected Path to be empty; got %q", cfg.Path)
			}
			if cfg.Readme != "Home.md" {
				t.Errorf("expected Readme %q, got %q", "Home.md", cfg.Readme)
			}
			if cfg.DesignPrefix != "proposal-" {
				t.Errorf("expected DesignPrefix %q, got %q", "proposal-", cfg.DesignPrefix)
			}
			if !reflect.DeepEqual(cfg.IntakeTrustedLogins, []string{"work-login"}) {
				t.Errorf("IntakeTrustedLogins = %v; want [work-login]", cfg.IntakeTrustedLogins)
			}
			if got := cfg.Outputs().Types; !reflect.DeepEqual(got, []string{boardengine.SketchType, "bug", "enhancement", "feature", "research", boardengine.UserType}) {
				t.Errorf("type names = %v; want [sketch bug enhancement feature research user]", got)
			}
			for _, l := range cfg.Types {
				if l.Description == "" {
					t.Errorf("template type %q has no description", l.Name)
				}
			}
			if len(cfg.Labels) != 0 {
				t.Errorf("Labels = %v; want none", cfg.Labels)
			}
		})
	}
}

// TestLoadConfig_NotInitialized checks the not-initialized error for two cases:
// an absent _lym/, and an absent board.yaml under a present _lym/config/.
// Both return the board-specific error, which names the file and the way forward.
func TestLoadConfig_NotInitialized(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		createDir bool
	}{
		{name: "absent _lym", createDir: false},
		{name: "absent board.yaml under present _lym/config", createDir: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			if tt.createDir {
				if err := os.MkdirAll(configengine.ConfigDir(tmpDir), 0755); err != nil {
					t.Fatalf("failed to create _lym/config: %v", err)
				}
			}

			cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: tmpDir}, "board")
			if err == nil {
				t.Fatalf("expected error for not initialized, got nil; config: %+v", cfg)
			}

			errMsg := err.Error()
			if !strings.Contains(errMsg, "not initialized") {
				t.Errorf("expected error containing 'not initialized', got: %v", err)
			}
			if !strings.Contains(errMsg, configengine.ConfigFile(tmpDir, "board")) {
				t.Errorf("expected error naming the board.yaml path, got: %v", err)
			}
			if !strings.Contains(errMsg, "lym fabric reconcile\"; a session lym refuses the verb from reports status: FAILED and the orch runs it") {
				t.Errorf("expected error containing the reconcile way forward and the orch clause, got: %v", err)
			}
		})
	}
}

// writeBoardConfig writes content as the board config file under a fresh base dir and returns it.
func writeBoardConfig(t *testing.T, content string) string {
	t.Helper()
	tmpDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(tmpDir, lymdirs.LymDirName), 0755); err != nil {
		t.Fatalf("failed to create _lym: %v", err)
	}
	if err := os.Mkdir(configengine.ConfigDir(tmpDir), 0755); err != nil {
		t.Fatalf("failed to create _lym/config: %v", err)
	}
	if err := os.WriteFile(configengine.ConfigFile(tmpDir, "board"), []byte(content), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	return tmpDir
}

// TestLoadConfig_DefaultRecipe asserts board.default_recipe resolves to the template's darn when absent;
// when set, it resolves to the hub's own value, the arras recipe's former name read as arras.
func TestLoadConfig_DefaultRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"absent takes the template", "readme: Home.md\n", "darn"},
		{"hub choice", "default_recipe: tapestry\n", "tapestry"},
		{"the arras recipe's former name reads as arras", "default_recipe: jacquard\n", "arras"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: writeBoardConfig(t, tt.content)}, "board")
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			if cfg.DefaultRecipe != tt.want {
				t.Errorf("DefaultRecipe = %q; want %q", cfg.DefaultRecipe, tt.want)
			}
			if got := cfg.Outputs().DefaultRecipe; got != tt.want {
				t.Errorf("Outputs().DefaultRecipe = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestLoadConfig_DesignPrefixRefused asserts a board.design_prefix naming a design file decision-<slug>.md is refused.
// The error gives the way forward, and an ordinary prefix loads.
func TestLoadConfig_DesignPrefixRefused(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		prefix  string
		wantErr bool
	}{
		{"Decision", `"decision-"`, true},
		{"Empty", `""`, true},
		{"PrefixOfDecision", `"dec"`, true},
		{"StartsWithDecision", `"decision-x-"`, true},
		{"Design", `"design-"`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := writeBoardConfig(t, "readme: Home.md\ndesign_prefix: "+tt.prefix+"\n")
			_, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("LoadConfig(design_prefix %s): %v", tt.prefix, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "design_prefix") || !strings.Contains(err.Error(), "set board.design_prefix in board.yaml") {
				t.Errorf("LoadConfig(design_prefix %s) error = %v; want a refusal naming design_prefix and its way forward", tt.prefix, err)
			}
		})
	}
}

// TestLoadConfig_LabelMaps asserts both label maps resolve in file order with their descriptions.
func TestLoadConfig_LabelMaps(t *testing.T) {
	tiergate.Require(t, 0)
	dir := writeBoardConfig(t, `readme: Home.md
design_prefix: proposal-
types:
  idea: A thing to try
  bug: Broken
labels:
  urgent: Do first
  later:
`)

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantTypes := []boardengine.Label{sketchLabel(t, cfg.Types), {Name: "idea", Description: "A thing to try"}, {Name: "bug", Description: "Broken"}, userLabel(t, cfg.Types)}
	if !reflect.DeepEqual(cfg.Types, wantTypes) {
		t.Errorf("Types = %v; want %v", cfg.Types, wantTypes)
	}
	wantLabels := []boardengine.Label{{Name: "urgent", Description: "Do first"}, {Name: "later"}}
	if !reflect.DeepEqual(cfg.Labels, wantLabels) {
		t.Errorf("Labels = %v; want %v", cfg.Labels, wantLabels)
	}
}

// TestLoadConfig_LabelLists asserts the read-only list shape loads with empty descriptions.
func TestLoadConfig_LabelLists(t *testing.T) {
	tiergate.Require(t, 0)
	dir := writeBoardConfig(t, `readme: Home.md
design_prefix: proposal-
types: [bug, idea]
labels: [urgent, later]
`)

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantTypes := []boardengine.Label{sketchLabel(t, cfg.Types), {Name: "bug"}, {Name: "idea"}, userLabel(t, cfg.Types)}
	if !reflect.DeepEqual(cfg.Types, wantTypes) {
		t.Errorf("Types = %v; want %v", cfg.Types, wantTypes)
	}
	wantLabels := []boardengine.Label{{Name: "urgent"}, {Name: "later"}}
	if !reflect.DeepEqual(cfg.Labels, wantLabels) {
		t.Errorf("Labels = %v; want %v", cfg.Labels, wantLabels)
	}
}

// TestLoadConfig_LabelsRefused asserts that a scalar key and a non-scalar description are refused.
// Each such refusal names board.yaml and the key or label at fault.
// Type labels that share a handle letter, with each other or with tasks, or that have none, are refused too.
func TestLoadConfig_LabelsRefused(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name, content, key string
	}{
		{"scalar labels", "labels: urgent\n", "labels"},
		{"mapping description", "types:\n  bug:\n    nested: x\n", "types"},
		{"sequence description", "labels:\n  area: [a, b]\n", "labels"},
		{"types sharing a first letter", "types:\n  bug: x\n  Build: y\n", `"Build"`},
		{"a type on the task letter", "types:\n  todo: x\n", `"todo"`},
		{"a type on the project letter", "types:\n  plan: x\n", `"plan"`},
		{"a type on the action letter", "types:\n  audit: x\n", `"audit"`},
		{"a type not beginning with a letter", "types:\n  '1st': x\n", `"1st"`},
		{"a type on the sketch letter", "types:\n  spike: x\n", `"spike"`},
		{"a type on the operator step letter", "types:\n  urgent: x\n", `"user"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeBoardConfig(t, "readme: Home.md\ndesign_prefix: proposal-\n"+tt.content)
			_, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), "board.yaml") || !strings.Contains(err.Error(), tt.key) {
				t.Errorf("error %q must name board.yaml and %q", err, tt.key)
			}
		})
	}

	t.Run("a local labels entry", func(t *testing.T) {
		board, anchor := writeBoardConfig(t, "readme: Home.md\ndesign_prefix: proposal-\n"), writeBoardConfig(t, "")
		if err := os.MkdirAll(configengine.ScratchDir(anchor), 0755); err != nil {
			t.Fatalf("failed to create .lym/config: %v", err)
		}
		localPath := configengine.LocalFile(anchor, "board")
		if err := os.WriteFile(localPath, []byte("labels:\n  urgent: Do first\n"), 0644); err != nil {
			t.Fatalf("failed to write local config: %v", err)
		}

		_, err := boardengine.LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "board")
		if !errors.Is(err, configengine.ErrInvalid) {
			t.Fatalf("LoadConfig() error = %v; want ErrInvalid", err)
		}
		for _, want := range []string{localPath, "labels"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q must contain %q", err, want)
			}
		}
	})
}

// sketchLabel returns the first of types, failing t unless it is the built-in sketch type label with a description.
// LoadConfig puts that label ahead of the types board.yaml lists.
func sketchLabel(t *testing.T, types []boardengine.Label) boardengine.Label {
	t.Helper()
	if len(types) == 0 || types[0].Name != boardengine.SketchType || types[0].Description == "" {
		t.Fatalf("Types = %v; want the described sketch type label first", types)
	}
	return types[0]
}

// userLabel returns the last of types, failing t unless it is the built-in user type label with a description.
// LoadConfig puts that label after the types board.yaml lists.
func userLabel(t *testing.T, types []boardengine.Label) boardengine.Label {
	t.Helper()
	if len(types) == 0 || types[len(types)-1].Name != boardengine.UserType || types[len(types)-1].Description == "" {
		t.Fatalf("Types = %v; want the described user type label last", types)
	}
	return types[len(types)-1]
}

// TestLoadConfig_SketchListedInBoardYAML asserts that a listed sketch type label keeps its position and description.
// The load adds no second sketch label.
func TestLoadConfig_SketchListedInBoardYAML(t *testing.T) {
	tiergate.Require(t, 0)
	dir := writeBoardConfig(t, "readme: Home.md\ndesign_prefix: proposal-\ntypes:\n  bug: Broken\n  sketch: Approved, awaiting triage\n")
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
	if err != nil {
		t.Fatalf("LoadConfig() error = %v; want nil", err)
	}
	want := []boardengine.Label{{Name: "bug", Description: "Broken"}, {Name: boardengine.SketchType, Description: "Approved, awaiting triage"}, userLabel(t, cfg.Types)}
	if !reflect.DeepEqual(cfg.Types, want) {
		t.Errorf("Types = %v; want %v", cfg.Types, want)
	}
}

// TestVocabulary asserts IsType and Known for a type, a plain label and an unknown label.
// It also asserts that a path-only Config has an empty vocabulary that answers false to both.
//
//testtiming:keep pins the IsType and Known answers for a type, a plain label, an unknown label and the empty vocabulary, which its covering test never asserts
func TestVocabulary(t *testing.T) {
	tiergate.Require(t, 0)
	v := boardengine.Config{Types: []boardengine.Label{{Name: "bug"}}, Labels: []boardengine.Label{{Name: "undecided"}}}.Vocabulary()
	tests := []struct {
		label         string
		isType, known bool
	}{
		{"bug", true, true},
		{"undecided", false, true},
		{"other", false, false},
	}
	for _, tt := range tests {
		if got := v.IsType(tt.label); got != tt.isType {
			t.Errorf("IsType(%q) = %v; want %v", tt.label, got, tt.isType)
		}
		if got := v.Known(tt.label); got != tt.known {
			t.Errorf("Known(%q) = %v; want %v", tt.label, got, tt.known)
		}
	}

	empty := boardengine.Config{Path: "/some/path"}.Vocabulary()
	if empty.IsType("bug") || empty.Known("bug") {
		t.Errorf("empty vocabulary must answer false to IsType and Known")
	}
}

// TestOutputs asserts Outputs carries the readme name, the design prefix and the type names in the map's file order.
//
//testtiming:keep pins the readme name, design prefix and type order that Outputs carries, which its covering test does not assert
func TestOutputs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		cfg  boardengine.Config
		want boardengine.Outputs
	}{
		{
			name: "all fields",
			cfg: boardengine.Config{
				Path:         "/some/path",
				Readme:       "Home.md",
				DesignPrefix: "proposal-",
				Types:        []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}},
				Labels:       []boardengine.Label{{Name: "area"}},
			},
			want: boardengine.Outputs{Readme: "Home.md", DesignPrefix: "proposal-", Types: []string{"bug", "enhancement"}, Labels: []string{"area"}},
		},
		{
			name: "types follow file order",
			cfg:  boardengine.Config{Types: []boardengine.Label{{Name: "idea"}, {Name: "bug"}, {Name: "enhancement"}}},
			want: boardengine.Outputs{Types: []string{"idea", "bug", "enhancement"}, Labels: []string{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.cfg.Outputs(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Outputs() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
