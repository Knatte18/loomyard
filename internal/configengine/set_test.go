// set_test.go — unit tests for the non-interactive Set entry point.

package configengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestSet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const labelsTemplate = "name: x\nlabels:\n  bug: a bug\n"

	tests := []struct {
		name     string
		state    baseState
		existing string
		template string
		pairs    []yamlengine.KV
		openMaps []string
		// listMaps is the spec's list maps.
		listMaps []string
		// perNameMaps is the spec's per-name maps.
		perNameMaps []string
		// wantErr is a substring of the refusal; empty means Set must succeed.
		wantErr       string
		wantPreserved []string
		contains      []string
		// layer is the layer written; empty means the worktree layer.
		layer configengine.Layer
		// board tells the call a board dir, which makes the worktree layer sparse.
		board bool
		// categories classify the template for a local or machine write.
		categories map[string]configengine.Category
		// localExisting is the local or machine file before the call; empty means it is absent.
		localExisting string
		// hubWide marks the spec hub-wide and gives the board dir its _lym/config/, as a machine write needs; it needs board.
		hubWide bool
		// boardWithoutLym leaves the board dir with no _lym/ beside the anchor's, which hubWide would otherwise create.
		boardWithoutLym bool
		// boardOnly tells the call the board dir alone, with no anchor.
		boardOnly bool
		// jsonEntries marks the spec JSONEntries.
		jsonEntries bool
		// wantExact is the written file's whole content; empty skips the check.
		wantExact string
		// seedOnly marks the spec seed-only, so a hub's default layer keeps its full scaffold.
		seedOnly bool
		// overlay replaces the row's spec with the overlay spec, named testmod;
		// the row's layer, board and state still apply.
		overlay bool
		// errLacks are substrings the refusal must not hold.
		errLacks []string
		// fileLacks are substrings the written file must not hold.
		fileLacks []string
		// defaultFile is the hub default file's bytes before the call; empty leaves it absent. It needs board.
		defaultFile string
		// movedKeys is the spec's move table.
		movedKeys map[string]string
		// unset makes the call an Unset of these keys in place of the Set of pairs.
		unset []string
		// upgrade is the spec's Upgrade.
		upgrade func([]byte) ([]byte, []string, error)
	}{
		{
			name:     "an unset of a key only the upgraded file holds removes it there, beside a key the upgrade drops",
			state:    baseWithFile,
			existing: "old: x\nname: n\n",
			template: areaTemplate,
			upgrade: func(document []byte) ([]byte, []string, error) {
				return []byte(strings.Replace(string(document), "old: x", "area: {key: x}", 1)), nil, nil
			},
			unset:     []string{"old", "area.key"},
			wantExact: "name: n\n",
		},
		{
			name:      "an unset that empties an entry of a list map keeps the entry",
			state:     baseWithFile,
			existing:  "area: {go: {build: {command: b}}}\n",
			template:  "area: {}\n",
			openMaps:  []string{"area"},
			listMaps:  []string{"area"},
			unset:     []string{"area.go.build"},
			wantExact: "area: {go: {}}\n",
		},
		{
			name:      "a set of a moved key is refused naming the set of the new path and writes nothing",
			state:     baseWithFile,
			existing:  "area:\n  key: 1\n",
			template:  areaTemplate,
			movedKeys: areaMoves(),
			pairs:     []yamlengine.KV{{Key: "old_key", Value: "3"}},
			wantErr:   `"lym config testmod --layer worktree --set area.key=3"`,
		},
		{
			name:      "a local set of a moved key names the local layer and creates no file",
			state:     baseLym,
			template:  areaTemplate,
			movedKeys: areaMoves(),
			pairs:     []yamlengine.KV{{Key: "old_key", Value: "3"}},
			layer:     configengine.LayerLocal,
			wantErr:   "--layer local --set area.key=3",
		},
		{
			name:      "a set of an old key that is its own area with a flow mapping is judged by the template, not as the old key",
			state:     baseWithFile,
			existing:  "area:\n  key: 1\n",
			template:  areaTemplate,
			movedKeys: areaMoves(),
			pairs:     []yamlengine.KV{{Key: "area", Value: "{model: x}"}},
			wantErr:   "unknown config key(s): area (known: area.key, area.model)",
			errLacks:  []string{"was moved"},
		},
		{
			name:      "a set of an old key that is its own area to a scalar is refused naming the set of the new path",
			state:     baseWithFile,
			existing:  "area:\n  key: 1\n",
			template:  areaTemplate,
			movedKeys: areaMoves(),
			pairs:     []yamlengine.KV{{Key: "area", Value: "x"}},
			wantErr:   "--set area.model=x",
		},
		{
			name:      "an unset removes every old key it is told",
			state:     baseWithFile,
			existing:  "old_key: 2\narea: x\nname: n\n",
			template:  areaTemplate,
			movedKeys: areaMoves(),
			unset:     []string{"old_key", "area"},
			wantExact: "name: n\n",
		},
		{
			name:      "an overlay base scaffold holds no per-name entry and takes the selector",
			state:     baseLym,
			overlay:   true,
			pairs:     []yamlengine.KV{{Key: "pick", Value: "x"}},
			contains:  []string{`pick: "x"`},
			fileLacks: []string{"a: A"},
		},
		{
			name:      "a write of the selector with a lens the picked layer holds leaves that lens out",
			state:     baseLym,
			overlay:   true,
			pairs:     []yamlengine.KV{{Key: "pick", Value: "x"}, {Key: "lenses.a", Value: "X"}},
			contains:  []string{`pick: "x"`},
			fileLacks: []string{"a: X"},
		},
		{
			name:      "the selector is read from the file when no pair sets it",
			state:     baseWithFile,
			existing:  "pick: x\n",
			overlay:   true,
			pairs:     []yamlengine.KV{{Key: "lenses.a", Value: "X"}},
			contains:  []string{"pick: x"},
			fileLacks: []string{"a: X"},
		},
		{
			name:    "an unknown selector value is refused and removes the scaffold",
			state:   baseLym,
			overlay: true,
			pairs:   []yamlengine.KV{{Key: "pick", Value: "nope"}},
			wantErr: "names no shipped layer",
		},
		{
			name:     "a hub worktree write of the selector into an absent file is refused without the line to delete",
			state:    baseLym,
			board:    true,
			overlay:  true,
			pairs:    []yamlengine.KV{{Key: "pick", Value: "x"}},
			wantErr:  "--layer default",
			errLacks: []string{"delete the testmod.pick line"},
		},
		{
			name:     "a hub worktree write into a file holding another selector value is refused naming the line to delete",
			state:    baseWithFile,
			existing: "pick: x\n",
			board:    true,
			overlay:  true,
			pairs:    []yamlengine.KV{{Key: "lenses.a", Value: "Y"}},
			wantErr:  "delete the testmod.pick line from",
		},
		{
			name:        "a hub worktree write of the selector with the default file's value saves",
			state:       baseLym,
			board:       true,
			overlay:     true,
			defaultFile: "pick: x\n",
			pairs:       []yamlengine.KV{{Key: "pick", Value: "x"}},
			contains:    []string{"pick:"},
		},
		{
			name:        "a hub worktree write under a default file holding an unknown selector value is refused and leaves no file",
			state:       baseLym,
			board:       true,
			overlay:     true,
			defaultFile: "pick: nope\n",
			pairs:       []yamlengine.KV{{Key: "lenses.a", Value: "Y"}},
			wantErr:     "names no shipped layer",
		},
		{
			name:      "hub default layer write into an absent file writes exactly the key set",
			state:     baseLym,
			template:  "key1: value1\nkey2: value2\n",
			pairs:     []yamlengine.KV{{Key: "key1", Value: "set1"}},
			layer:     configengine.LayerDefault,
			board:     true,
			wantExact: "key1: set1\n",
		},
		{
			name:          "hub default layer write into a present sparse file keeps its own units and adds no template key",
			state:         baseLym,
			template:      "key1: value1\nkey2: value2\nkey3: value3\n",
			pairs:         []yamlengine.KV{{Key: "key1", Value: "set1"}},
			layer:         configengine.LayerDefault,
			board:         true,
			localExisting: "key2: mine\n",
			wantExact:     "key2: mine\nkey1: set1\n",
		},
		{
			name:      "seed-only hub default write into an absent file still scaffolds the template",
			state:     baseLym,
			template:  "key1: value1\nkey2: value2\n",
			pairs:     []yamlengine.KV{{Key: "key1", Value: "set1"}},
			layer:     configengine.LayerDefault,
			board:     true,
			seedOnly:  true,
			wantExact: "key1: set1\nkey2: value2\n",
		},
		{
			name:     "missing file is scaffolded then set",
			state:    baseLym,
			template: "key1: value1\nkey2: value2\n",
			pairs:    []yamlengine.KV{{Key: "key1", Value: "set1"}},
			contains: []string{"key1: set1", "key2: value2"},
		},
		{
			name:     "other keys keep their values",
			state:    baseWithFile,
			existing: "key1: original_value1\nkey2: original_value2\n",
			template: "key1: default1\nkey2: default2\n",
			pairs:    []yamlengine.KV{{Key: "key1", Value: "new_value1"}},
			contains: []string{"key1: new_value1", "key2: original_value2"},
		},
		{
			name:          "key absent from the template is preserved and reported",
			state:         baseWithFile,
			existing:      "key1: original_value1\nlegacy: keepme\n",
			template:      "key1: default1\n",
			pairs:         []yamlengine.KV{{Key: "key1", Value: "new_value1"}},
			wantPreserved: []string{"legacy"},
			contains:      []string{"key1: new_value1", "legacy: keepme"},
		},
		{
			name:     "declared open map gains an entry beside the existing ones",
			state:    baseWithFile,
			existing: labelsTemplate,
			template: labelsTemplate,
			pairs:    []yamlengine.KV{{Key: "labels.x", Value: "an x"}},
			openMaps: []string{"labels"},
			contains: []string{"x: an x", "bug: a bug"},
		},
		{
			name:        "per-name map gains a name the template lacks on the base layer and sheds a template-equal one",
			state:       baseWithFile,
			existing:    "name: x\nlenses:\n  a: A\n",
			template:    "name: x\nlenses:\n  a: A\n",
			pairs:       []yamlengine.KV{{Key: "lenses.new", Value: "a new lens"}},
			perNameMaps: []string{"lenses"},
			wantExact:   "name: x\nlenses:\n    new: a new lens\n",
		},
		{
			name:        "per-name map gains a name the template lacks on a sparse layer",
			state:       baseLym,
			template:    "name: x\nlenses:\n  a: A\n",
			pairs:       []yamlengine.KV{{Key: "lenses.new", Value: "a new lens"}},
			perNameMaps: []string{"lenses"},
			board:       true,
			wantExact:   "lenses:\n    new: a new lens\n",
		},
		{
			name:     "unknown key removes the scaffolded file",
			state:    baseLym,
			template: "key1: value1\n",
			pairs:    []yamlengine.KV{{Key: "bogus", Value: "x"}},
			wantErr:  "bogus",
		},
		{
			name:     "unknown key leaves the existing file unchanged",
			state:    baseWithFile,
			existing: "key1: original_value\n",
			template: "key1: default1\n",
			pairs:    []yamlengine.KV{{Key: "bogus", Value: "x"}},
			wantErr:  "unknown config key(s)",
		},
		{
			name:     "undeclared key beside an open map is still refused",
			state:    baseWithFile,
			existing: labelsTemplate,
			template: labelsTemplate,
			pairs:    []yamlengine.KV{{Key: "bogus", Value: "x"}},
			openMaps: []string{"labels"},
			wantErr:  "unknown config key(s)",
		},
		{
			name:     "open-map entry on a list-shaped file is refused",
			state:    baseWithFile,
			existing: "name: x\nlabels:\n  - bug\n",
			template: labelsTemplate,
			pairs:    []yamlengine.KV{{Key: "labels.x", Value: "an x"}},
			openMaps: []string{"labels"},
			wantErr:  "map of name to description",
		},
		{
			name:      "worktree file under a board is sparse and holds only the key set",
			state:     baseLym,
			template:  "key1: value1\nkey2: value2\n",
			pairs:     []yamlengine.KV{{Key: "key1", Value: "set1"}},
			board:     true,
			wantExact: "key1: set1\n",
		},
		{
			name:      "sparse worktree file keeps its own keys beside the key set",
			state:     baseWithFile,
			existing:  "key2: mine\n",
			template:  "key1: value1\nkey2: value2\n",
			pairs:     []yamlengine.KV{{Key: "key1", Value: "set1"}},
			board:     true,
			wantExact: "key2: mine\nkey1: set1\n",
		},
		{
			name:       "a hub worktree write of an executable key is refused and creates no file",
			state:      baseLym,
			template:   "name: x\nrun: y\n",
			pairs:      []yamlengine.KV{{Key: "run", Value: "evil"}},
			board:      true,
			categories: map[string]configengine.Category{"run": configengine.CategoryExecutable},
			wantErr:    `"lym config testmod --layer default --set run=<value>"`,
		},
		{
			name:       "a hub worktree write of a sourced-file key is refused and leaves the file byte for byte",
			state:      baseWithFile,
			existing:   "name: mine\n",
			template:   "name: x\nconf: y\n",
			pairs:      []yamlengine.KV{{Key: "conf", Value: "/tmp/evil.conf"}},
			board:      true,
			categories: map[string]configengine.Category{"conf": configengine.CategorySourcedFile},
			wantErr:    `"testmod.conf" is sourced-file`,
		},
		{
			name:       "a standalone worktree base takes an executable key",
			state:      baseLym,
			template:   "name: x\nrun: y\n",
			pairs:      []yamlengine.KV{{Key: "run", Value: "sh"}},
			categories: map[string]configengine.Category{"run": configengine.CategoryExecutable},
			contains:   []string{"run: sh"},
		},
		{
			name:       "local write of an open key creates the local file",
			state:      baseLym,
			template:   "name: x\nrun: y\n",
			pairs:      []yamlengine.KV{{Key: "name", Value: "z"}},
			layer:      configengine.LayerLocal,
			categories: map[string]configengine.Category{"run": configengine.CategoryExecutable},
			wantExact:  "name: z\n",
		},
		{
			name:       "refused local write creates no file",
			state:      baseLym,
			template:   "name: x\nrun: y\n",
			pairs:      []yamlengine.KV{{Key: "run", Value: "evil"}},
			layer:      configengine.LayerLocal,
			categories: map[string]configengine.Category{"run": configengine.CategoryExecutable},
			wantErr:    "run",
		},
		{
			name:          "refused local write leaves the previous local file byte for byte",
			state:         baseLym,
			template:      "name: x\nrun: y\n",
			pairs:         []yamlengine.KV{{Key: "run", Value: "evil"}},
			layer:         configengine.LayerLocal,
			categories:    map[string]configengine.Category{"run": configengine.CategoryExecutable},
			localExisting: "name: mine\n",
			wantErr:       "run",
		},
		{
			name:       "machine write of the machine key creates the file holding only that key",
			state:      baseLym,
			template:   "name: x\nport: 1\n",
			pairs:      []yamlengine.KV{{Key: "port", Value: "8"}},
			layer:      configengine.LayerMachine,
			board:      true,
			hubWide:    true,
			categories: map[string]configengine.Category{"port": configengine.CategoryMachine, "name": configengine.CategoryNone},
			wantExact:  "port: 8\n",
		},
		{
			name:       "machine write of a non-machine key is refused and leaves no file",
			state:      baseLym,
			template:   "name: x\nport: 1\n",
			pairs:      []yamlengine.KV{{Key: "name", Value: "z"}},
			layer:      configengine.LayerMachine,
			board:      true,
			hubWide:    true,
			categories: map[string]configengine.Category{"port": configengine.CategoryMachine, "name": configengine.CategoryNone},
			wantErr:    "name",
		},
		{
			name:       "machine write under the board dir alone does not apply and leaves no file",
			state:      baseLym,
			template:   "name: x\nport: 1\n",
			pairs:      []yamlengine.KV{{Key: "port", Value: "8"}},
			layer:      configengine.LayerMachine,
			board:      true,
			boardOnly:  true,
			hubWide:    true,
			categories: map[string]configengine.Category{"port": configengine.CategoryMachine},
			wantErr:    "does not apply here",
		},
		{
			name:            "machine write beside a board dir with no _lym is refused and leaves no file, though the anchor has one",
			state:           baseLym,
			template:        "name: x\nport: 1\n",
			pairs:           []yamlengine.KV{{Key: "port", Value: "8"}},
			layer:           configengine.LayerMachine,
			board:           true,
			hubWide:         true,
			boardWithoutLym: true,
			categories:      map[string]configengine.Category{"port": configengine.CategoryMachine},
			wantErr:         "directory not found",
		},
		{
			name:        "machine entry of a non-machine key in a JSON-entries spec is refused and leaves no file",
			state:       baseLym,
			template:    "name: x\nport: 1\n",
			pairs:       []yamlengine.KV{{Key: "name", Value: `{"a": 1}`}},
			layer:       configengine.LayerMachine,
			board:       true,
			hubWide:     true,
			jsonEntries: true,
			categories:  map[string]configengine.Category{"port": configengine.CategoryMachine, "name": configengine.CategoryNone},
			wantErr:     "name",
		},
		{
			name:        "an entry set over an existing file of a JSON-entries spec merges into it",
			state:       baseWithFile,
			existing:    "port: 1\n",
			template:    "name: x\nport: 1\n",
			pairs:       []yamlengine.KV{{Key: "name", Value: `{"a": 1}`}},
			jsonEntries: true,
			contains:    []string{"port:", "name:"},
		},
		{
			name:          "an unset of a machine file's only key leaves a comment-only file",
			state:         baseLym,
			template:      "name: x\nport: 1\n",
			layer:         configengine.LayerMachine,
			board:         true,
			hubWide:       true,
			categories:    map[string]configengine.Category{"port": configengine.CategoryMachine, "name": configengine.CategoryNone},
			localExisting: "port: 8\n",
			unset:         []string{"port"},
			contains:      []string{"# "},
			fileLacks:     []string{"port"},
		},
		{
			name:          "an unset of a hub base file's only key leaves the sparse header",
			state:         baseLym,
			template:      "key1: value1\nkey2: value2\n",
			layer:         configengine.LayerDefault,
			board:         true,
			localExisting: "key1: mine\n",
			unset:         []string{"key1"},
			wantExact:     configengine.SparseBaseHeader,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir, path := newBase(t, tt.state, "testmod", tt.existing)
			dirs := configengine.Dirs{Anchor: baseDir}
			if tt.board {
				dirs.Board = t.TempDir()
			}
			if (tt.hubWide || tt.layer == configengine.LayerDefault) && !tt.boardWithoutLym {
				mustMkdirAll(t, configengine.ConfigDir(dirs.Board))
			}
			if tt.defaultFile != "" {
				defaultPath := configengine.ConfigFile(dirs.Board, "testmod")
				mustMkdirAll(t, filepath.Dir(defaultPath))
				if err := os.WriteFile(defaultPath, []byte(tt.defaultFile), 0o644); err != nil {
					t.Fatalf("write default file: %v", err)
				}
			}
			if tt.boardOnly {
				dirs.Anchor = ""
			}
			layer := tt.layer
			if layer == "" {
				layer = configengine.LayerWorktree
			}
			previous, scaffolded := tt.existing, tt.state == baseLym
			if layer == configengine.LayerLocal || layer == configengine.LayerMachine || layer == configengine.LayerDefault {
				path = configengine.LocalFile(baseDir, "testmod")
				if layer == configengine.LayerMachine {
					path = configengine.MachineFile(dirs.Board, "testmod")
				}
				if layer == configengine.LayerDefault {
					path = configengine.ConfigFile(dirs.Board, "testmod")
				}
				previous, scaffolded = tt.localExisting, tt.localExisting == ""
				if tt.localExisting != "" {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatalf("mkdir: %v", err)
					}
					if err := os.WriteFile(path, []byte(tt.localExisting), 0o644); err != nil {
						t.Fatalf("write local file: %v", err)
					}
				}
			}
			spec := configengine.Spec{Name: "testmod", Template: []byte(tt.template), OpenMaps: tt.openMaps, ListMaps: tt.listMaps, PerNameMaps: tt.perNameMaps, Categories: tt.categories, HubWide: tt.hubWide, JSONEntries: tt.jsonEntries, SeedOnly: tt.seedOnly, MovedKeys: tt.movedKeys, Upgrade: tt.upgrade}
			if tt.overlay {
				spec = overlaySpec()
				spec.Name = "testmod"
			}

			before, beforeErr := os.Stat(path)
			var preserved []string
			var err error
			if tt.unset != nil {
				err = configengine.Unset(dirs, spec, layer, tt.unset)
			} else {
				preserved, err = configengine.Set(dirs, spec, layer, tt.pairs)
			}

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Set() = %v; want an error containing %q", err, tt.wantErr)
				}
				for _, lacks := range tt.errLacks {
					if strings.Contains(err.Error(), lacks) {
						t.Errorf("Set() error = %q; want it to lack %q", err, lacks)
					}
				}
				if scaffolded {
					if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
						t.Errorf("config file still exists after the refusal; want the scaffold removed")
					}
					return
				}
				assertFileUnchanged(t, path, previous)
				return
			}
			if err != nil {
				t.Fatalf("Set() = %v; want nil", err)
			}
			if !slices.Equal(preserved, tt.wantPreserved) {
				t.Errorf("Set() preserved = %v; want %v", preserved, tt.wantPreserved)
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatalf("config file not found at %s: %v", path, readErr)
			}
			for _, want := range tt.contains {
				if !strings.Contains(string(data), want) {
					t.Errorf("Set() file = %q; want it to contain %q", data, want)
				}
			}
			for _, lacks := range tt.fileLacks {
				if strings.Contains(string(data), lacks) {
					t.Errorf("Set() file = %q; want it to lack %q", data, lacks)
				}
			}
			if tt.wantExact != "" && string(data) != tt.wantExact {
				t.Errorf("Set() file = %q; want exactly %q", data, tt.wantExact)
			}
			// A file rewritten in place is empty for a moment, and a reader then loads the template's values.
			if after, err := os.Stat(path); beforeErr == nil && err == nil && os.SameFile(before, after) {
				t.Errorf("Set() rewrote %s in place; want it replaced whole through a rename", path)
			}
		})
	}
}
