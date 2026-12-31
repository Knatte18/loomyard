// config_test.go holds the unit tests for boardengine.LoadConfig, Config.Vocabulary and Config.Outputs.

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
			if got := cfg.Outputs().Types; !reflect.DeepEqual(got, []string{boardengine.SketchType, "bug", "enhancement", "feature", "research", boardengine.DossierType, boardengine.UserType, boardengine.ChoreType}) {
				t.Errorf("type names = %v; want [sketch bug enhancement feature research dossier user chore]", got)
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

func TestLoadConfig_NotInitialized(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		createDir bool
		noHub     string
	}{
		{name: "absent _lym", createDir: false},
		{name: "absent board.yaml under present _lym/config", createDir: true},
		{name: "a worktree in no hub", noHub: "/src/shop is no hub worktree"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			if tt.createDir {
				if err := os.MkdirAll(configengine.ConfigDir(tmpDir), 0755); err != nil {
					t.Fatalf("failed to create _lym/config: %v", err)
				}
			}

			dirs := configengine.Dirs{Board: tmpDir}
			if tt.noHub != "" {
				dirs = configengine.Dirs{Anchor: tmpDir, NoHub: tt.noHub}
			}

			cfg, err := boardengine.LoadConfig(dirs, "board")
			if err == nil {
				t.Fatalf("expected error for not initialized, got nil; config: %+v", cfg)
			}
			if tt.noHub != "" {
				if err.Error() != tt.noHub {
					t.Errorf("LoadConfig() error = %q; want the told %q", err, tt.noHub)
				}
				return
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

// writeBoardConfig returns a fresh base dir whose board config file holds content.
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
	wantTypes := []boardengine.Label{sketchLabel(t, cfg.Types), {Name: "idea", Description: "A thing to try"}, {Name: "bug", Description: "Broken"}, dossierLabel(t, cfg.Types), userLabel(t, cfg.Types), choreLabel(t, cfg.Types)}
	if !reflect.DeepEqual(cfg.Types, wantTypes) {
		t.Errorf("Types = %v; want %v", cfg.Types, wantTypes)
	}
	wantLabels := []boardengine.Label{{Name: "urgent", Description: "Do first"}, {Name: "later"}}
	if !reflect.DeepEqual(cfg.Labels, wantLabels) {
		t.Errorf("Labels = %v; want %v", cfg.Labels, wantLabels)
	}
}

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
	wantTypes := []boardengine.Label{sketchLabel(t, cfg.Types), {Name: "bug"}, {Name: "idea"}, dossierLabel(t, cfg.Types), userLabel(t, cfg.Types), choreLabel(t, cfg.Types)}
	if !reflect.DeepEqual(cfg.Types, wantTypes) {
		t.Errorf("Types = %v; want %v", cfg.Types, wantTypes)
	}
	wantLabels := []boardengine.Label{{Name: "urgent"}, {Name: "later"}}
	if !reflect.DeepEqual(cfg.Labels, wantLabels) {
		t.Errorf("Labels = %v; want %v", cfg.Labels, wantLabels)
	}
}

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
		{"a type on the dossier letter", "types:\n  design: x\n", `"dossier"`},
		{"a type on the operator step letter", "types:\n  urgent: x\n", `"user"`},
		{"a type on the chore letter", "types:\n  cleanup: x\n", `"chore"`},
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

// sketchLabel returns the first of types, the built-in sketch type label with its description.
func sketchLabel(t *testing.T, types []boardengine.Label) boardengine.Label {
	t.Helper()
	if len(types) == 0 || types[0].Name != boardengine.SketchType || types[0].Description == "" {
		t.Fatalf("Types = %v; want the described sketch type label first", types)
	}
	return types[0]
}

// labelFromEnd returns the label fromEnd places before the end of types.
// It fails t unless that label is the one called name and has a description.
func labelFromEnd(t *testing.T, types []boardengine.Label, fromEnd int, name string) boardengine.Label {
	t.Helper()
	at := len(types) - fromEnd
	if at < 0 || types[at].Name != name || types[at].Description == "" {
		t.Fatalf("Types = %v; want the described %s type label %d from the end", types, name, fromEnd)
	}
	return types[at]
}

// dossierLabel returns the built-in dossier type label of types, the first of the three that end them.
func dossierLabel(t *testing.T, types []boardengine.Label) boardengine.Label {
	t.Helper()
	return labelFromEnd(t, types, 3, boardengine.DossierType)
}

// userLabel returns the built-in user type label of types, the last but one.
func userLabel(t *testing.T, types []boardengine.Label) boardengine.Label {
	t.Helper()
	return labelFromEnd(t, types, 2, boardengine.UserType)
}

// choreLabel returns the built-in chore type label of types, the last.
func choreLabel(t *testing.T, types []boardengine.Label) boardengine.Label {
	t.Helper()
	return labelFromEnd(t, types, 1, boardengine.ChoreType)
}

func TestLoadConfig_SketchListedInBoardYAML(t *testing.T) {
	tiergate.Require(t, 0)
	dir := writeBoardConfig(t, "readme: Home.md\ndesign_prefix: proposal-\ntypes:\n  bug: Broken\n  sketch: Approved, awaiting triage\n")
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
	if err != nil {
		t.Fatalf("LoadConfig() error = %v; want nil", err)
	}
	want := []boardengine.Label{{Name: "bug", Description: "Broken"}, {Name: boardengine.SketchType, Description: "Approved, awaiting triage"}, dossierLabel(t, cfg.Types), userLabel(t, cfg.Types), choreLabel(t, cfg.Types)}
	if !reflect.DeepEqual(cfg.Types, want) {
		t.Errorf("Types = %v; want %v", cfg.Types, want)
	}
}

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
