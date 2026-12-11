// edit_test.go holds the unit tests for the interactive config editing machinery in edit.go.

package configengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// editStep is one editor invocation: it writes content, fails with err, or leaves the file as it found it.
type editStep struct {
	write string
	err   error
	leave bool
}

// TestEdit pins the editing loop.
// A missing file is scaffolded from the template before the editor runs, and invalid YAML re-opens the editor.
// An editor that leaves invalid YAML unchanged or fails aborts with ErrAborted, and removes only a file Edit scaffolded.
// An empty or whitespace-only result aborts and restores the entry bytes of a pre-existing file;
// a comment-only result saves.
// A base directory without _lym/ is refused with the not-initialized error before any editor runs.
func TestEdit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const template = "key1: value1\nkey2: value2\n"
	const original = "original: value\n"
	const invalid = "invalid: {\n"
	editorFailure := errors.New("simulated editor failure")

	tests := []struct {
		name  string
		state baseState
		steps []editStep
		// wantSaw is what the first editor invocation read from the file; empty skips the check.
		wantSaw     string
		wantAborted bool
		wantErr     string
		// wantFile is the file's final content; nil means the file must not exist.
		wantFile *string
		// layer is the layer edited; empty means the worktree layer.
		layer configengine.Layer
		// board tells the call a board dir, which makes the worktree layer sparse.
		board bool
		// categories classify the template for a local or machine edit.
		categories map[string]configengine.Category
		// localExisting is the local or machine file before the call; empty means it is absent.
		localExisting string
		// hubWide marks the spec hub-wide and gives the board dir its _lym/config/, as a machine edit needs.
		// It needs board.
		hubWide bool
		// seedOnly marks the spec seed-only, so a hub's default layer scaffolds from the template.
		seedOnly bool
		// overlay swaps in overlaySpec, renamed to testmod.
		overlay bool
		// existing is the worktree file's bytes before the call; empty keeps original.
		existing string
		// defaultFile is the hub default file's bytes before the call; empty leaves it absent. It needs board.
		defaultFile string
		// restores marks a row whose abort or refusal writes the entry bytes back, which replaces the file whole.
		restores bool
	}{
		{
			name:    "a hub worktree edit writing the selector into an absent file is refused and leaves no file",
			state:   baseLym,
			board:   true,
			overlay: true,
			steps:   []editStep{{write: "pick: x\n"}},
			wantErr: "--layer default",
		},
		{
			name:     "a hub worktree edit adding the selector to a file without it is refused and leaves the file",
			state:    baseWithFile,
			board:    true,
			overlay:  true,
			existing: "lenses:\n  a: Z\n",
			steps:    []editStep{{write: "pick: x\n"}},
			wantErr:  "--layer default",
			wantFile: ptr("lenses:\n  a: Z\n"),
		},
		{
			name:     "a hub worktree edit of a file already holding the selector is refused naming the line to delete",
			state:    baseWithFile,
			board:    true,
			overlay:  true,
			existing: "pick: x\n",
			steps:    []editStep{{write: "pick: x\nlenses:\n  a: Z\n"}},
			wantErr:  "delete the testmod.pick line from",
			wantFile: ptr("pick: x\n"),
		},
		{
			name:     "a hub worktree edit leaving the selector out saves",
			state:    baseWithFile,
			board:    true,
			overlay:  true,
			existing: "lenses:\n  a: Z\n",
			steps:    []editStep{{write: "lenses:\n  a: W\n"}},
			wantFile: ptr("lenses:\n  a: W\n"),
		},
		{
			name:        "a hub worktree edit writing the selector with the default file's value saves",
			state:       baseWithFile,
			board:       true,
			overlay:     true,
			existing:    "lenses:\n  a: Z\n",
			defaultFile: "pick: x\n",
			steps:       []editStep{{write: "pick: x\nlenses:\n  a: Z\n"}},
			wantFile:    ptr("pick: x\nlenses:\n  a: Z\n"),
		},
		{
			name:     "absent hub base shows the sparse header and a save leaving it keeps the header-only file",
			state:    baseLym,
			layer:    configengine.LayerDefault,
			board:    true,
			steps:    []editStep{{leave: true}},
			wantSaw:  configengine.SparseBaseHeader,
			wantFile: ptr(configengine.SparseBaseHeader),
		},
		{
			name:     "absent seed-only hub base still shows the template",
			state:    baseLym,
			layer:    configengine.LayerDefault,
			board:    true,
			seedOnly: true,
			steps:    []editStep{{leave: true}},
			wantSaw:  template,
			wantFile: ptr(template),
		},
		{
			name:       "refused machine save removes a file the call created",
			state:      baseLym,
			layer:      configengine.LayerMachine,
			board:      true,
			hubWide:    true,
			categories: map[string]configengine.Category{"key1": configengine.CategoryMachine, "key2": configengine.CategoryNone},
			steps:      []editStep{{write: "key2: bad\n"}},
			wantErr:    "key2",
		},
		{
			name:          "refused machine save restores the previous bytes",
			state:         baseLym,
			layer:         configengine.LayerMachine,
			board:         true,
			hubWide:       true,
			categories:    map[string]configengine.Category{"key1": configengine.CategoryMachine, "key2": configengine.CategoryNone},
			localExisting: "key1: mine\n",
			steps:         []editStep{{write: "key2: bad\n"}},
			wantErr:       "key2",
			wantFile:      ptr("key1: mine\n"),
			restores:      true,
		},
		{
			name:       "a hub worktree save of an executable key is refused and restores the previous bytes",
			state:      baseWithFile,
			board:      true,
			categories: map[string]configengine.Category{"key2": configengine.CategoryExecutable},
			existing:   "key1: mine\n",
			steps:      []editStep{{write: "key1: mine\nkey2: evil\n"}},
			wantErr:    `"testmod.key2" is executable`,
			wantFile:   ptr("key1: mine\n"),
			restores:   true,
		},
		{
			name:        "missing worktree file under a board is scaffolded empty and an editor that leaves it empty aborts and removes it",
			state:       baseLym,
			board:       true,
			steps:       []editStep{{leave: true}},
			wantSaw:     "",
			wantAborted: true,
		},
		{
			name:        "an empty write over a pre-existing file aborts and restores it",
			state:       baseWithFile,
			steps:       []editStep{{write: ""}},
			wantAborted: true,
			wantFile:    ptr(original),
			restores:    true,
		},
		{
			name:        "an invalid write then an empty one restores the entry bytes, not the invalid ones",
			state:       baseWithFile,
			steps:       []editStep{{write: invalid}, {write: ""}},
			wantAborted: true,
			wantFile:    ptr(original),
		},
		{
			name:        "a whitespace-only write over a template scaffold aborts and removes the file",
			state:       baseLym,
			steps:       []editStep{{write: " \n\t\n"}},
			wantAborted: true,
		},
		{
			name:     "a comment-only write over a pre-existing file saves",
			state:    baseWithFile,
			steps:    []editStep{{write: "# nothing yet\n"}},
			wantFile: ptr("# nothing yet\n"),
		},
		{
			name:     "local edit of an open key is kept",
			state:    baseLym,
			layer:    configengine.LayerLocal,
			steps:    []editStep{{write: "key1: mine\n"}},
			wantFile: ptr("key1: mine\n"),
		},
		{
			name:       "refused local save removes a file the call created",
			state:      baseLym,
			layer:      configengine.LayerLocal,
			categories: map[string]configengine.Category{"key2": configengine.CategoryExecutable},
			steps:      []editStep{{write: "key2: evil\n"}},
			wantErr:    "key2",
		},
		{
			name:          "refused local save restores the previous bytes",
			state:         baseLym,
			layer:         configengine.LayerLocal,
			categories:    map[string]configengine.Category{"key2": configengine.CategoryExecutable},
			localExisting: "key1: mine\n",
			steps:         []editStep{{write: "key2: evil\n"}},
			wantErr:       "key2",
			wantFile:      ptr("key1: mine\n"),
			restores:      true,
		},
		{
			name:     "missing file is scaffolded from the template before the editor runs",
			state:    baseLym,
			steps:    []editStep{{leave: true}},
			wantSaw:  template,
			wantFile: ptr(template),
		},
		{
			name:     "existing file is edited in place",
			state:    baseWithFile,
			steps:    []editStep{{write: "modified: true\n"}},
			wantSaw:  original,
			wantFile: ptr("modified: true\n"),
		},
		{
			name:     "invalid YAML re-opens the editor until it is valid",
			state:    baseLym,
			steps:    []editStep{{write: invalid}, {write: "valid: true\n"}},
			wantFile: ptr("valid: true\n"),
		},
		{
			name:        "unchanged invalid YAML aborts and removes the scaffolded file",
			state:       baseLym,
			steps:       []editStep{{write: invalid}, {leave: true}},
			wantAborted: true,
		},
		{
			name:        "unchanged invalid YAML aborts and keeps a pre-existing file",
			state:       baseWithFile,
			steps:       []editStep{{write: invalid}, {leave: true}},
			wantAborted: true,
			wantFile:    ptr(invalid),
		},
		{
			name:        "editor failure aborts, wraps the failure and removes the scaffolded file",
			state:       baseLym,
			steps:       []editStep{{err: editorFailure}},
			wantAborted: true,
		},
		{
			name:    "base directory without _lym is refused before the editor runs",
			state:   baseNone,
			wantErr: "not initialized",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content := original
			if tt.existing != "" {
				content = tt.existing
			}
			baseDir, path := newBase(t, tt.state, "testmod", content)
			dirs := configengine.Dirs{Anchor: baseDir}
			if tt.board {
				dirs.Board = t.TempDir()
			}
			if tt.hubWide || tt.layer == configengine.LayerDefault {
				if err := os.MkdirAll(configengine.ConfigDir(dirs.Board), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			}
			if tt.defaultFile != "" {
				defaultPath := configengine.ConfigFile(dirs.Board, "testmod")
				if err := os.MkdirAll(filepath.Dir(defaultPath), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(defaultPath, []byte(tt.defaultFile), 0o644); err != nil {
					t.Fatalf("write default file: %v", err)
				}
			}
			layer := tt.layer
			if layer == "" {
				layer = configengine.LayerWorktree
			}
			if layer == configengine.LayerLocal || layer == configengine.LayerMachine || layer == configengine.LayerDefault {
				path = configengine.LocalFile(baseDir, "testmod")
				if layer == configengine.LayerMachine {
					path = configengine.MachineFile(dirs.Board, "testmod")
				}
				if layer == configengine.LayerDefault {
					path = configengine.ConfigFile(dirs.Board, "testmod")
				}
				if tt.localExisting != "" {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatalf("mkdir: %v", err)
					}
					if err := os.WriteFile(path, []byte(tt.localExisting), 0o644); err != nil {
						t.Fatalf("write local file: %v", err)
					}
				}
			}
			spec := configengine.Spec{Name: "testmod", Template: []byte(template), Categories: tt.categories, HubWide: tt.hubWide, SeedOnly: tt.seedOnly}
			if tt.overlay {
				spec = overlaySpec()
				spec.Name = "testmod"
			}

			var calls int
			var saw string
			editor := func(editPath string) error {
				if calls >= len(tt.steps) {
					t.Fatalf("editor invoked %d times; want at most %d", calls+1, len(tt.steps))
				}
				step := tt.steps[calls]
				if calls == 0 {
					data, err := os.ReadFile(editPath)
					if err != nil {
						t.Fatalf("editor could not read %s: %v", editPath, err)
					}
					saw = string(data)
				}
				calls++
				if step.err != nil {
					return step.err
				}
				if step.leave {
					return nil
				}
				return os.WriteFile(editPath, []byte(step.write), 0644)
			}

			before, beforeErr := os.Stat(path)
			err := configengine.Edit(dirs, spec, layer, editor)

			if aborted := errors.Is(err, configengine.ErrAborted); aborted != tt.wantAborted {
				t.Fatalf("Edit() = %v; ErrAborted = %v, want %v", err, aborted, tt.wantAborted)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Edit() = %v; want an error containing %q", err, tt.wantErr)
				}
			} else if !tt.wantAborted && err != nil {
				t.Fatalf("Edit() = %v; want nil", err)
			}
			if calls != len(tt.steps) {
				t.Errorf("editor invoked %d times; want %d", calls, len(tt.steps))
			}
			if tt.wantSaw != "" && saw != tt.wantSaw {
				t.Errorf("editor saw %q; want %q", saw, tt.wantSaw)
			}
			if len(tt.steps) > 0 && tt.steps[0].err != nil && !errors.Is(err, tt.steps[0].err) {
				t.Errorf("Edit() error does not wrap the editor error; got %v", err)
			}

			if tt.wantFile == nil {
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Errorf("config file still exists; want it absent (stat err = %v)", statErr)
				}
				return
			}
			assertFileUnchanged(t, path, *tt.wantFile)
			// A file restored in place is empty for a moment, and a reader then loads the template's values.
			if after, err := os.Stat(path); tt.restores && beforeErr == nil && err == nil && os.SameFile(before, after) {
				t.Errorf("Edit() restored %s in place; want it replaced whole through a rename", path)
			}
		})
	}
}

// TestEditPath_ScaffoldsIntoMissingParentDir pins that EditPath creates a missing parent directory.
// It scaffolds the template there, applies the editor's write, and returns nil.
//
//testtiming:keep pins that EditPath creates a missing parent directory chain, which the covering Edit tests never exercise
func TestEditPath_ScaffoldsIntoMissingParentDir(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	path := filepath.Join(t.TempDir(), "missing", "parent", "staged.yaml")
	template := "key1: value1\n"

	fakeEditor := func(editPath string) error {
		return os.WriteFile(editPath, []byte("key1: edited\n"), 0o644)
	}

	if err := configengine.EditPath(path, template, fakeEditor); err != nil {
		t.Fatalf("EditPath() = %v; want nil", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read staged file: %v", err)
	}
	if string(got) != "key1: edited\n" {
		t.Errorf("staged file = %q; want the editor's write", got)
	}
}

// ptr returns a pointer to s, for a table field where nil means "absent".
func ptr(s string) *string { return &s }
