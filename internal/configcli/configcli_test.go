// configcli_test.go holds the unit and integration tests for configcli.
//
// The unit tests run at tier 0 over temp base dirs, with a fake editor and sync.
// They cover dispatch, editOne, printModule and printAll.
// The integration test, under the integration build tag, runs clihelp.Execute end to end over a hub.
// The hub is built by the hubforge package.
// The git-backed reconcile scenario lives in reconcile_integration_test.go, per the Test Tier Purity Invariant.

package configcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeEditor stands in for the editor: it writes validYAML to the path, or returns returnErr when it is set.
func fakeEditor(validYAML string, returnErr error) configengine.EditorFunc {
	return func(path string) error {
		if returnErr != nil {
			return returnErr
		}
		return os.WriteFile(path, []byte(validYAML), 0o644)
	}
}

// fakeHubCommit counts the commits made through commitFunc.
// Each commit runs its write closure and reports the write's error, or err when the write succeeded.
type fakeHubCommit struct {
	calls int
	err   error
}

// commitFunc returns the commit function of this fake.
func (f *fakeHubCommit) commitFunc() hubCommitFunc {
	return func(module string, write func() error) error {
		f.calls++
		if err := write(); err != nil {
			return err
		}
		return f.err
	}
}

// worktreeDirs returns config dirs for per-worktree modules only: the board dir is left empty.
func worktreeDirs(baseDir string) configDirs {
	return configDirs{worktree: baseDir}
}

// hubFixture is a layout whose worktree and board dir are separate directories under one hub.
type hubFixture struct {
	layout   *lymcwd.Location
	worktree string
	board    string
}

// newHubFixture returns a hub fixture with an initialized (empty) config dir at the worktree and at the board dir.
func newHubFixture(t *testing.T) hubFixture {
	t.Helper()
	hub := t.TempDir()
	layout := &lymcwd.Location{HubPath: hub, WorktreeName: "wt", AnchorRel: "."}
	fx := hubFixture{layout: layout, worktree: baseDirOf(layout), board: fabriclayout.BoardDir(hub)}
	for _, dir := range []string{fx.worktree, fx.board} {
		if err := os.MkdirAll(configengine.ConfigDir(dir), 0o755); err != nil {
			t.Fatalf("failed to create config dir: %v", err)
		}
	}
	return fx
}

func TestEditOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		module     string
		editor     configengine.EditorFunc
		syncExit   int
		syncOutput string
		wantCode   int
		wantSynced bool
		wantOut    []string
		// wantOKModule is the module the JSON success envelope names;
		// empty skips the check.
		wantOKModule string
		// wantErr are substrings the JSON error envelope's error field must hold.
		wantErr []string
		// wantFile is the whole worktree file after the edit;
		// empty skips the check.
		wantFile string
	}{
		{
			name:     "an editor save holding a moved-away key is refused, runs no sync and restores the file",
			module:   "loom",
			editor:   fakeEditor("discussion:\n  max_bounces: 1\n", nil),
			wantCode: 1,
			wantErr:  []string{"motif.discussion.max_bounces", "unchanged"},
			wantFile: "# temp\n",
		},
		{
			name:     "an editor save adding an off cell to a file without the current level names is refused and restores the file",
			module:   "beam",
			editor:   fakeEditor("autonomy_cells:\n  queue-move@off: operator\n", nil),
			wantCode: 1,
			wantErr:  []string{"lym config beam --set autonomy_cells.queue-move@off=<verdict>", "unchanged"},
			wantFile: "# temp\n",
		},
		{
			name:         "valid edit is synced and reported",
			module:       "loom",
			editor:       fakeEditor("friction:\n  timeout_min: 1\n", nil),
			wantCode:     0,
			wantSynced:   true,
			wantOut:      []string{"edited and synced"},
			wantOKModule: "loom",
		},
		{
			name:     "unknown module is refused before the sync",
			module:   "unknown",
			editor:   fakeEditor("test\n", nil),
			wantCode: 1,
			wantErr:  []string{"unknown config module", "known:"},
		},
		{
			name:     "editor failure aborts before the sync",
			module:   "loom",
			editor:   fakeEditor("test\n", errors.New("simulated editor exit 1")),
			wantCode: 1,
			wantOut:  []string{"aborted"},
		},
		{
			name:       "failing sync is reported with its output",
			module:     "loom",
			editor:     fakeEditor("friction:\n  timeout_min: 1\n", nil),
			syncExit:   1,
			syncOutput: "sync error: something went wrong",
			wantCode:   1,
			wantSynced: true,
			wantOut:    []string{"fabric sync failed", "sync error: something went wrong"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir := t.TempDir()
			seedModuleConfig(t, baseDir, "loom", "# temp\n")
			seedModuleConfig(t, baseDir, "beam", "# temp\n")

			var out bytes.Buffer
			synced := false
			sync := func(w io.Writer) int {
				synced = true
				fmt.Fprint(w, tt.syncOutput)
				return tt.syncExit
			}
			// An existing board dir makes the worktree part of a hub, the case that keeps its fabric sync.
			dirs := worktreeDirs(baseDir)
			dirs.board = t.TempDir()
			code := editOne(dirs, &out, tt.module, tt.editor, sync, nil)

			if code != tt.wantCode {
				t.Errorf("editOne() = %d; want %d; output: %q", code, tt.wantCode, out.String())
			}
			if synced != tt.wantSynced {
				t.Errorf("sync called = %v; want %v", synced, tt.wantSynced)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Errorf("editOne output missing %q; got %q", want, out.String())
				}
			}
			if tt.wantOKModule != "" {
				assertJSONOkContains(t, out.String(), map[string]any{"module": tt.wantOKModule})
			}
			for _, want := range tt.wantErr {
				assertJSONErrContains(t, out.String(), want)
			}
			if tt.wantFile != "" {
				if got, err := os.ReadFile(configengine.ConfigFile(baseDir, tt.module)); err != nil || string(got) != tt.wantFile {
					t.Errorf("worktree %s.yaml = %q, %v; want %q", tt.module, got, err, tt.wantFile)
				}
			}
		})
	}
}

func TestCommand_FromNonGitDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		args     []string
		wantCode int
		// wantHelp expects help text naming the verbs and every module instead of an envelope.
		wantHelp bool
		// wantErr are substrings of the envelope's error field;
		// wantErrExact is its whole text.
		wantErr      []string
		wantErrExact string
		// viaProcessCwd runs the row in the process cwd instead of a temporary directory.
		viaProcessCwd bool
	}{
		// A bare row passes an empty argument list, since a nil one would make cobra read the test binary's own flags.
		{name: "bare config prints help", args: []string{}, wantCode: 0, wantHelp: true},
		{name: "bare config through the process-cwd seam prints help", args: []string{}, wantCode: 0, wantHelp: true, viaProcessCwd: true},
		{
			name:     "unknown argument names itself and the way forward",
			args:     []string{"bogus"},
			wantCode: 1,
			wantErr:  []string{"unknown subcommand", "bogus", `run "lym config" to list modules and verbs`},
		},
		{
			name:     "a retired module name is refused naming the module that took it over",
			args:     []string{"tapestry", "--set", "implementer=weaver"},
			wantCode: 1,
			wantErr:  []string{"arras", "lym config arras"},
		},
		{
			name:     "menu rejects an argument before resolving any cwd",
			args:     []string{"menu", "bogus"},
			wantCode: 1,
			wantErr:  []string{"bogus"},
		},
		{
			name:         "reconcile surfaces the bare not-a-repository sentinel",
			args:         []string{"reconcile"},
			wantCode:     1,
			wantErrExact: "not a git repository",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			var code int
			if tt.viaProcessCwd {
				code = clihelp.Execute(Command(), &out, tt.args)
			} else {
				code = clihelp.ExecuteIn(Command(), t.TempDir(), &out, tt.args)
			}

			if code != tt.wantCode {
				t.Fatalf("lym config %v = %d; want %d; output: %q", tt.args, code, tt.wantCode, out.String())
			}
			got := out.String()
			if tt.wantHelp {
				if strings.HasPrefix(strings.TrimSpace(got), "{") {
					t.Errorf("lym config printed an envelope; want help text: %q", got)
				}
				for _, want := range append([]string{"reconcile", "menu"}, configreg.Names()...) {
					if !strings.Contains(got, want) {
						t.Errorf("lym config output does not name %q: %q", want, got)
					}
				}
				return
			}
			var env map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(got)), &env); err != nil {
				t.Fatalf("output is not a JSON envelope: %v; got %q", err, got)
			}
			msg, _ := env["error"].(string)
			for _, want := range tt.wantErr {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not contain %q", msg, want)
				}
			}
			if tt.wantErrExact != "" && msg != tt.wantErrExact {
				t.Errorf("error = %q; want exactly %q", msg, tt.wantErrExact)
			}
		})
	}
}

func TestNoModuleSharesNameWithSubcommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A subcommand name always routes as a subcommand.
	subs := map[string]bool{}
	for _, c := range Command().Commands() {
		subs[c.Name()] = true
	}
	for _, name := range configreg.Names() {
		if subs[name] {
			t.Errorf("module %q shares its name with a config subcommand", name)
		}
	}
}

func TestConfigLong(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	longText := Command().Long
	wants := append([]string{"EDITOR", "VISUAL", "code --wait", "nano", "--set", "--layer"}, configreg.Names()...)
	for _, want := range wants {
		if !strings.Contains(longText, want) {
			t.Errorf("config Long missing %q; Long = %q", want, longText)
		}
	}
}

// runMenuWith runs menu over a hub fixture with the given input, terminal answer and editor.
// It returns the exit code, the output and the sync tracker.
// Each seed is a module name, optionally with a layer: <module>:default, <module>:machine or <module>:local.
// The layer names the file to seed;
// a bare name seeds the module's own default file.
func runMenuWith(t *testing.T, input string, terminal bool, editor configengine.EditorFunc, seed ...string) (int, string, *fakeSyncTracker) {
	t.Helper()
	fx := newHubFixture(t)
	dirs := dirsOf(fx.layout)
	for _, entry := range seed {
		name, layer, _ := strings.Cut(entry, ":")
		mod, _ := configreg.Lookup(name)
		path, _, err := dirs.layerFile(mod)
		switch layer {
		case "default":
			path = configengine.ConfigFile(dirs.board, name)
		case "machine":
			path = configengine.MachineFile(dirs.board, name)
		case "local":
			path = configengine.LocalFile(dirs.worktree, name)
		case "":
			if err != nil {
				t.Fatalf("layerFile(%s): %v", name, err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("failed to create the dir of %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatalf("failed to write %s: %v", path, err)
		}
	}

	var out bytes.Buffer
	tracker := &fakeSyncTracker{exitCode: 0}
	code := menu(dirs, strings.NewReader(input), &out, editor, tracker.syncFunc(), nil, terminal)
	return code, out.String(), tracker
}

func TestMenu(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		input string
		seed  []string
		// editsAllowed lets the editor run;
		// otherwise the editor fails the test if called.
		editsAllowed bool
		// noTerminal runs the menu with no terminal on its input.
		noTerminal bool
		wantCode   int
		wantSynced bool
		wantOut    []string
		// wantNotOut is text the output must not hold.
		wantNotOut []string
	}{
		{name: "no terminal refuses before reading a choice", input: "1\n", noTerminal: true, wantCode: 1, wantOut: []string{"--print", "--set"}, wantNotOut: []string{"1) "}},
		{name: "valid selection", input: fmt.Sprintf("%d\nq\n", slices.Index(configreg.Names(), "batcher")+1), seed: []string{"batcher"}, editsAllowed: true, wantSynced: true, wantOut: []string{"board"}},
		{name: "quit", input: "q\n"},
		{name: "non-number", input: "abc\n", wantCode: 1, wantOut: []string{"invalid"}},
		{name: "out-of-range number", input: "999\n", wantCode: 1, wantOut: []string{"invalid"}},
		{
			name:    "status marks seeded and unseeded modules",
			input:   "q\n",
			seed:    []string{"board", "loom"},
			wantOut: []string{"board (default)", "loom (worktree)", "fabric (template)", "reed (template)"},
		},
		{
			name:    "status lists every layer that holds a file",
			input:   "q\n",
			seed:    []string{"loom:default", "loom", "loom:local", "darn:local", "gate:default", "gate:machine"},
			wantOut: []string{"loom (default, worktree, local)", "darn (local)", "gate (default, machine)"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			editor := makeNeverCalledEditor(t)
			if tt.editsAllowed {
				editor = fakeEditor("test: value\n", nil)
			}

			code, output, tracker := runMenuWith(t, tt.input, !tt.noTerminal, editor, tt.seed...)

			if code != tt.wantCode {
				t.Errorf("menu(%q) = %d; want %d", tt.input, code, tt.wantCode)
			}
			if tracker.called != tt.wantSynced {
				t.Errorf("menu(%q) sync called = %v; want %v", tt.input, tracker.called, tt.wantSynced)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(output, want) {
					t.Errorf("menu(%q) output missing %q; got %q", tt.input, want, output)
				}
			}
			for _, unwanted := range tt.wantNotOut {
				if strings.Contains(output, unwanted) {
					t.Errorf("menu(%q) output holds %q; got %q", tt.input, unwanted, output)
				}
			}
		})
	}
}

// assertJSONOkContains checks that output is a JSON success envelope with ok:true.
// For each key in wantFields, the envelope must hold an equal value.
// A test that needs a field's absence decodes the envelope itself.
func assertJSONOkContains(t *testing.T, output string, wantFields map[string]any) {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &env); err != nil {
		t.Fatalf("output is not valid JSON: %v; got %q", err, output)
	}
	if ok, _ := env["ok"].(bool); !ok {
		t.Errorf("JSON envelope ok = false; want true")
	}
	for key, want := range wantFields {
		got, present := env[key]
		if !present {
			t.Errorf("JSON envelope missing field %q; got %v", key, env)
			continue
		}
		if wantStr, ok := want.(string); ok {
			if gotStr, _ := got.(string); gotStr != wantStr {
				t.Errorf("JSON envelope field %q = %q; want %q", key, gotStr, wantStr)
			}
			continue
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("JSON envelope field %q = %v; want %v", key, got, want)
		}
	}
}

func TestPrint(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const loomYAML = "friction:\n  timeout_min: 60\n"
	aggregateWants := []string{loomYAML[:len(loomYAML)-1]}
	for _, name := range configreg.Names() {
		aggregateWants = append(aggregateWants, "# "+name)
	}

	tests := []struct {
		name string
		// seedLoom is the loom.yaml content;
		// empty seeds nothing but still creates the config dir.
		seedLoom string
		args     []string
		wantCode int
		// wantExact is the whole output;
		// wantContains are substrings of it;
		// wantErr is a substring of the error envelope.
		wantExact    string
		wantContains []string
		wantErr      string
		// minNotConfigured is the least number of "# (not configured)" lines expected.
		minNotConfigured int
	}{
		{name: "seeded module is printed verbatim", seedLoom: loomYAML, args: []string{"loom"}, wantExact: loomYAML},
		{name: "known module with no file is not configured", args: []string{"loom"}, wantCode: 1, wantErr: "not configured"},
		{name: "unknown module is refused", args: []string{"bogus"}, wantCode: 1, wantErr: "unknown config module"},
		{name: "aggregate with a partial seed", seedLoom: loomYAML, wantContains: aggregateWants, minNotConfigured: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir := t.TempDir()
			if err := os.MkdirAll(configengine.ConfigDir(baseDir), 0o755); err != nil {
				t.Fatalf("failed to create config dir: %v", err)
			}
			if tt.seedLoom != "" {
				seedModuleConfig(t, baseDir, "loom", tt.seedLoom)
			}

			var out bytes.Buffer
			code := dispatch(makeLayoutAt(baseDir), &out, tt.args, makeNeverCalledEditor(t), nil, nil, true, nil, nil, "", nil, true, "")

			if code != tt.wantCode {
				t.Errorf("dispatch(print=true, %v) = %d; want %d; output: %q", tt.args, code, tt.wantCode, out.String())
			}
			if tt.wantExact != "" && out.String() != tt.wantExact {
				t.Errorf("output = %q; want %q", out.String(), tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output missing %q; output:\n%s", want, out.String())
				}
			}
			if count := strings.Count(out.String(), "# (not configured)"); count < tt.minNotConfigured {
				t.Errorf("got %d '# (not configured)' lines; want at least %d; output:\n%s", count, tt.minNotConfigured, out.String())
			}
			if tt.wantErr != "" {
				assertJSONErrContains(t, out.String(), tt.wantErr)
			}
		})
	}
}

// TestDispatchSet pins the --set and --unset paths on a per-worktree module.
// They never open the editor, and they sync once for a successful write but never for a refused one.
// --set keeps an orphan key of a sparse worktree file and omits the "preserved" field.
// It refuses an unknown key, a --print/--set pair, a missing module, and a value without '='.
// --unset is refused beside --set or --print.
// A text value set on a key whose template value is a boolean lands as text that the module's loader takes.
// A fraction set on an integer key is refused.
func TestDispatchSet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// module is the module written and named in the success envelope;
		// empty means loom.
		module string
		// seed is the module's file content;
		// empty seeds nothing.
		seed       string
		args       []string
		printOnly  bool
		setFlags   []string
		unsetFlags []string
		wantCode   int
		wantSyncs  int
		// wantErr is a substring of the error envelope; empty means a success envelope naming loom.
		wantErr string
		// wantPreserved is the "preserved" field; nil means the field must be absent.
		wantPreserved []string
		// wantGone is a key the loom.yaml must no longer hold after a successful write.
		wantGone string
		// wantValues are top-level keys the module's file must decode to after a successful write.
		wantValues map[string]any
	}{
		{
			name:       "a text level set on a boolean template key lands and reads back",
			module:     "beam",
			seed:       "pull_request: review\n",
			args:       []string{"beam"},
			setFlags:   []string{"autonomy=on"},
			wantSyncs:  1,
			wantValues: map[string]any{"autonomy": "on"},
		},
		{
			name:     "a fraction set on an integer key is refused",
			module:   "beam",
			seed:     "pull_request: review\n",
			args:     []string{"beam"},
			setFlags: []string{"max_runs=1.5"},
			wantCode: 1,
			wantErr:  "would not load after this write",
		},
		{
			name:      "set on a clean file syncs once and reports nothing preserved",
			seed:      "friction:\n  timeout_min: 480\n",
			args:      []string{"loom"},
			setFlags:  []string{"friction.timeout_min=60"},
			wantSyncs: 1,
		},
		{
			name:      "orphan key in a sparse worktree file is kept and left to reconcile to report",
			seed:      "friction:\n  timeout_min: 480\nlegacy_key: keepme\n",
			args:      []string{"loom"},
			setFlags:  []string{"friction.timeout_min=60"},
			wantSyncs: 1,
		},
		{
			name:     "unknown key never syncs",
			seed:     "friction:\n  timeout_min: 480\n",
			args:     []string{"loom"},
			setFlags: []string{"bogus_key=x"},
			wantCode: 1,
			wantErr:  "unknown config key",
		},
		{
			name:      "print and set are mutually exclusive",
			args:      []string{"loom"},
			printOnly: true,
			setFlags:  []string{"friction.timeout_min=60"},
			wantCode:  1,
			wantErr:   "mutually exclusive",
		},
		{
			name:     "set with no module is refused",
			setFlags: []string{"friction.timeout_min=60"},
			wantCode: 1,
			wantErr:  "module required with --set",
		},
		{
			name:     "value without an equals sign is refused",
			args:     []string{"loom"},
			setFlags: []string{"no-equals-sign"},
			wantCode: 1,
			wantErr:  "expected key=value",
		},
		{
			name:       "unset on a worktree file syncs once",
			seed:       "friction:\n  timeout_min: 480\n",
			args:       []string{"loom"},
			unsetFlags: []string{"friction.timeout_min"},
			wantSyncs:  1,
			wantGone:   "timeout_min",
		},
		{
			name:     "set of a moved key is refused naming the set of its new path",
			seed:     "friction:\n  timeout_min: 480\n",
			args:     []string{"loom"},
			setFlags: []string{"code_max_bounces=2"},
			wantCode: 1,
			wantErr:  "--set code.max_bounces=2",
		},
		{
			name:       "unset removes a moved key from the file that holds it",
			seed:       "friction:\n  timeout_min: 480\ncode_max_bounces: 2\n",
			args:       []string{"loom"},
			unsetFlags: []string{"code_max_bounces"},
			wantGone:   "code_",
		},
		{
			name:       "one unset removes every old key of a file holding two",
			seed:       "friction:\n  timeout_min: 480\ncode_max_bounces: 2\ncode_judge: opus\n",
			args:       []string{"loom"},
			unsetFlags: []string{"code_max_bounces", "code_judge"},
			wantGone:   "code_",
		},
		{
			name:       "unset of a cell by its earlier level name removes it under the current one",
			module:     "beam",
			seed:       "autonomy_cells:\n  queue-move@off: operator\n",
			args:       []string{"beam"},
			unsetFlags: []string{"autonomy_cells.queue-move@halts"},
			wantSyncs:  1,
			wantGone:   "queue-move",
		},
		{
			name:       "set of a cell by its earlier level name writes it under the current one",
			module:     "beam",
			seed:       "autonomy_cells:\n  queue-move@off: operator\n",
			args:       []string{"beam"},
			setFlags:   []string{"autonomy_cells.queue-move@halts=orch"},
			wantSyncs:  1,
			wantValues: map[string]any{"autonomy_cells": map[string]any{"queue-move@off": "orch"}},
		},
		{
			name:       "unset with no module is refused",
			unsetFlags: []string{"friction.timeout_min"},
			wantCode:   1,
			wantErr:    "module required with --unset",
		},
		{
			name:       "unset of a key the worktree file does not hold is refused",
			seed:       "# no units\n",
			args:       []string{"loom"},
			unsetFlags: []string{"friction.timeout_min"},
			wantCode:   1,
			wantErr:    "no key friction.timeout_min",
		},
		{
			name:       "set and unset are mutually exclusive",
			args:       []string{"loom"},
			setFlags:   []string{"friction.timeout_min=60"},
			unsetFlags: []string{"friction.timeout_min"},
			wantCode:   1,
			wantErr:    "--set and --unset are mutually exclusive",
		},
		{
			name:       "print and unset are mutually exclusive",
			args:       []string{"loom"},
			printOnly:  true,
			unsetFlags: []string{"friction.timeout_min"},
			wantCode:   1,
			wantErr:    "--print and --unset are mutually exclusive",
		},
		{
			name:     "a whole new model alias lands beside the file's own, and a shipped alias the file dropped stays out",
			module:   "models",
			seed:     "mine: {engine: claude, model: opus}\n",
			args:     []string{"models"},
			setFlags: []string{"opus48={engine: claude, model: claude-opus-4-8, defaults: {effort: high}}"},
			wantValues: map[string]any{
				"mine":   map[string]any{"engine": "claude", "model": "opus"},
				"opus48": map[string]any{"engine": "claude", "model": "claude-opus-4-8", "defaults": map[string]any{"effort": "high"}},
				"sonnet": nil,
			},
		},
		{
			name:     "a key an alias cannot hold is refused with the ones it can",
			module:   "models",
			seed:     "mine: {engine: claude, model: opus}\n",
			args:     []string{"models"},
			setFlags: []string{"mine.weight=5"},
			wantCode: 1,
			wantErr:  "it holds defaults, engine, model",
		},
		{
			name:       "unset removes a model alias the template lacks",
			module:     "models",
			seed:       "mine: {engine: claude, model: opus}\nopus48: {engine: claude, model: claude-opus-4-8}\n",
			args:       []string{"models"},
			unsetFlags: []string{"opus48"},
			wantGone:   "opus48",
			wantValues: map[string]any{"mine": map[string]any{"engine": "claude", "model": "opus"}},
		},
		{
			name:     "a half-written model alias is refused beside an invalid one that sorts before it",
			module:   "models",
			seed:     "aaa: {engine: claude}\n",
			args:     []string{"models"},
			setFlags: []string{"zzz.engine=claude"},
			wantCode: 1,
			wantErr:  `alias "zzz" has no model`,
		},
		{
			name:     "one of two broken model aliases is repaired while the other stays",
			module:   "models",
			seed:     "aaa: {engine: claude}\nzzz: {engine: claude}\n",
			args:     []string{"models"},
			setFlags: []string{"zzz.model=opus"},
			wantValues: map[string]any{
				"zzz": map[string]any{"engine": "claude", "model": "opus"},
			},
		},
		{
			name:     "a key set inside a shipped alias the file lacks starts from the built-in alias",
			module:   "models",
			seed:     "mine: {engine: claude, model: opus}\n",
			args:     []string{"models"},
			setFlags: []string{"sonnet.defaults.version=4.5"},
			wantValues: map[string]any{
				"sonnet": map[string]any{"engine": "claude", "model": "sonnet", "defaults": map[string]any{"version": "4.5"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir := t.TempDir()
			module := tt.module
			if module == "" {
				module = "loom"
			}
			if tt.seed != "" {
				seedModuleConfig(t, baseDir, module, tt.seed)
			}
			if module == "loom" && tt.seed != "" {
				// A loom seed needs motif.yaml beside it for the discussion keys.
				motifTemplate, _ := configreg.Template("motif")
				seedModuleConfig(t, baseDir, "motif", motifTemplate())
			}

			// A board dir marks the worktree as a hub,
			// and a hub keeps its fabric sync.
			layout := makeLayoutAt(baseDir)
			if tt.wantSyncs > 0 {
				if err := os.MkdirAll(fabriclayout.BoardDir(layout.HubPath), 0o755); err != nil {
					t.Fatalf("create the hub's board dir: %v", err)
				}
			}

			var out bytes.Buffer
			editorCalls, syncCalls := 0, 0
			sync := func(w io.Writer) int {
				syncCalls++
				return 0
			}
			code := dispatch(layout, &out, tt.args, countingEditor(&editorCalls), sync, nil, tt.printOnly, tt.setFlags, tt.unsetFlags, "", nil, true, "")

			if code != tt.wantCode {
				t.Fatalf("dispatch(--set) = %d; want %d; output: %q", code, tt.wantCode, out.String())
			}
			if editorCalls != 0 {
				t.Errorf("dispatch(--set) invoked the editor %d times; want 0", editorCalls)
			}
			if syncCalls != tt.wantSyncs {
				t.Errorf("dispatch(--set) called sync %d times; want %d", syncCalls, tt.wantSyncs)
			}
			if tt.wantErr != "" {
				assertJSONErrContains(t, out.String(), tt.wantErr)
				return
			}
			assertJSONOkContains(t, out.String(), map[string]any{"module": module})
			if tt.wantValues != nil {
				data, err := os.ReadFile(configengine.ConfigFile(baseDir, module))
				if err != nil {
					t.Fatalf("read %s.yaml: %v", module, err)
				}
				var got map[string]any
				if err := yaml.Unmarshal(data, &got); err != nil {
					t.Fatalf("decode %s.yaml %q: %v", module, data, err)
				}
				for key, want := range tt.wantValues {
					if !reflect.DeepEqual(got[key], want) {
						t.Errorf("%s.yaml %s = %#v; want %#v; file %q", module, key, got[key], want, data)
					}
				}
			}
			if tt.wantGone != "" {
				data, err := os.ReadFile(configengine.ConfigFile(baseDir, module))
				if err != nil && !os.IsNotExist(err) {
					t.Fatalf("read %s.yaml: %v", module, err)
				}
				if strings.Contains(string(data), tt.wantGone) {
					t.Errorf("%s.yaml = %q; want %q removed", module, data, tt.wantGone)
				}
			}

			var env map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &env); err != nil {
				t.Fatalf("output is not valid JSON: %v; got %q", err, out.String())
			}
			preserved, present := env["preserved"]
			if tt.wantPreserved == nil {
				if present {
					t.Errorf("JSON envelope has a \"preserved\" field on a clean write; got %v", env)
				}
				return
			}
			var got []string
			list, _ := preserved.([]any)
			for _, entry := range list {
				got = append(got, fmt.Sprint(entry))
			}
			if !slices.Equal(got, tt.wantPreserved) {
				t.Errorf("preserved = %v; want %v", preserved, tt.wantPreserved)
			}
		})
	}
}

// countingEditor returns a configengine.EditorFunc that increments *calls on every invocation.
func countingEditor(calls *int) configengine.EditorFunc {
	return func(path string) error {
		*calls++
		return nil
	}
}

func TestDispatchHubWideBoard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const seeded = "readme: Home.md\ndesign_prefix: d-\ntypes:\n  bug: a defect\nlabels:\n  old: kept\n"
	const edited = "readme: Edited.md\ndesign_prefix: d-\ntypes:\n  bug: a defect\nlabels:\n  old: kept\n"
	const rival = "readme: Rival.md\ndesign_prefix: d-\ntypes:\n  bug: a defect\nlabels:\n  old: kept\n"
	const invalid = "readme: [a]\ndesign_prefix: d-\ntypes:\n  bug: a defect\nlabels:\n  old: kept\n"
	const unresolved = "readme: ${env:LYM_CONFIGCLI_TEST_UNSET}\ndesign_prefix: d-\ntypes:\n  bug: a defect\nlabels:\n  old: kept\n"
	const listShaped = "types:\n  bug: a defect\nlabels:\n  - old\n"
	loomRival := configengine.SparseBaseHeader + "review:\n  max_bounces: 3\n"

	darnSeeded := darnWithTreeScope("\n  tools: ./tools/...")
	darnOneWrongType := strings.Replace(darnengine.ConfigTemplate(), "writer_timeout_min: 180", "writer_timeout_min: soon", 1)
	darnTwoWrongTypes := strings.Replace(darnOneWrongType, "verify_attempts: 3", "verify_attempts: few", 1)
	gateOneWrongType := strings.Replace(gateslot.ConfigTemplate(), "slots: 2", "slots: few", 1)
	gateTwoWrongTypes := strings.Replace(gateOneWrongType, "fixer_timeout_min: 30", "fixer_timeout_min: soon", 1)

	rows := []struct {
		name string
		// module is the module the row seeds, dispatches and reads the board file and staging copy of;
		// empty means board.
		module string
		// seed is the board dir file's starting bytes;
		// empty means seeded.
		seed string
		// absent leaves the board dir file unwritten before the dispatch.
		absent bool
		// layer is the --layer value the row dispatches with.
		layer      string
		printOnly  bool
		setFlags   []string
		unsetFlags []string
		editor     func(fx hubFixture) configengine.EditorFunc
		commitErr  error
		// guard is the hub-wide write guard;
		// nil allows the write.
		guard       func(module string) (string, error)
		wantCode    int
		wantCommits int
		// check runs after the common assertions, with the board dir file's bytes and the output.
		check func(t *testing.T, fx hubFixture, hubFile, out string)
	}{
		{
			name:     "set refused by the write guard commits nothing and leaves the file",
			setFlags: []string{"labels.x=desc"},
			guard:    func(string) (string, error) { return "refused: write from the prime", nil },
			wantCode: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != seeded {
					t.Errorf("hub file changed on a refused write; got %q", hubFile)
				}
				assertJSONErrContains(t, out, "refused: write from the prime")
			},
		},
		{
			name:     "editor edit refused by the write guard opens no editor",
			guard:    func(string) (string, error) { return "refused: write from the prime", nil },
			wantCode: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != seeded {
					t.Errorf("hub file changed on a refused write; got %q", hubFile)
				}
				assertJSONErrContains(t, out, "refused: write from the prime")
			},
		},
		{
			name:     "write guard that cannot decide fails the write",
			setFlags: []string{"labels.x=desc"},
			guard:    func(string) (string, error) { return "", errors.New("no prime worktree") },
			wantCode: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertJSONErrContains(t, out, "no prime worktree")
			},
		},
		{
			name:      "print never calls the write guard",
			printOnly: true,
			guard:     func(string) (string, error) { return "refused", nil },
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if out != seeded {
					t.Errorf("print output = %q; want %q", out, seeded)
				}
			},
		},
		{
			name:        "set writes the board dir file and commits it",
			setFlags:    []string{"labels.x=desc"},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if !strings.Contains(hubFile, "x: desc") || !strings.Contains(hubFile, "old: kept") {
					t.Errorf("hub file lacks the new and the existing label; got %q", hubFile)
				}
				assertJSONOkContains(t, out, map[string]any{"module": "board", "message": "edited and committed " + configengine.ConfigFile(fx.board, "board") + " in " + fabriclayout.BoltDirName})
			},
		},
		{
			name:      "print reads the board dir file",
			printOnly: true,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if out != seeded {
					t.Errorf("print output = %q; want %q", out, seeded)
				}
			},
		},
		{
			// The file already holds an env marker that cannot resolve, which the set leaves alone;
			// the strict load refuses the result of the set,
			// and the file is put back.
			name:        "set the strict load rejects restores the file",
			seed:        unresolved,
			setFlags:    []string{"labels.x=desc"},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != unresolved {
					t.Errorf("hub file changed on a refused set; got %q", hubFile)
				}
				assertJSONErrContains(t, out, "unchanged")
			},
		},
		{
			name:        "open-map entry into a list-shaped map is refused and writes nothing",
			seed:        listShaped,
			setFlags:    []string{"labels.x=desc"},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != listShaped {
					t.Errorf("hub file changed on a refused set; got %q", hubFile)
				}
			},
		},
		{
			name:        "undeclared key beside open maps is refused",
			setFlags:    []string{"bogus_key=x"},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != seeded {
					t.Errorf("hub file changed on a refused set; got %q", hubFile)
				}
				assertJSONErrContains(t, out, "unknown config key")
			},
		},
		{
			name:        "commit error leaves the edit on disk and says so",
			setFlags:    []string{"labels.x=desc"},
			commitErr:   errors.New("push refused"),
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if !strings.Contains(hubFile, "x: desc") {
					t.Errorf("hub file lost the edit after a commit error; got %q", hubFile)
				}
				assertJSONErrContains(t, out, configengine.ConfigFile(fx.board, "board"))
				assertJSONErrContains(t, out, "uncommitted")
			},
		},
		{
			name: "editor edit writes the staged bytes to the board dir file",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(edited, nil)
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != edited {
					t.Errorf("hub file = %q; want the staged bytes %q", hubFile, edited)
				}
				if _, err := os.Stat(configengine.StagingFile(fx.worktree, "board")); !os.IsNotExist(err) {
					t.Errorf("staging file remains after a committed edit; stat err = %v", err)
				}
			},
		},
		{
			name: "editor edit the strict load rejects leaves the file unchanged and no staging copy",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(invalid, nil)
			},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != seeded {
					t.Errorf("hub file changed on a rejected edit; got %q", hubFile)
				}
				if _, err := os.Stat(configengine.StagingFile(fx.worktree, "board")); !os.IsNotExist(err) {
					t.Errorf("staging file remains after a rejected edit; stat err = %v", err)
				}
				assertJSONErrContains(t, out, "unchanged")
			},
		},
		{
			name: "an empty editor result commits nothing and leaves the hub file",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(" \n", nil)
			},
			wantCode: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != seeded {
					t.Errorf("hub file changed on an empty editor result; got %q", hubFile)
				}
				if _, err := os.Stat(configengine.StagingFile(fx.worktree, "board")); !os.IsNotExist(err) {
					t.Errorf("staging file remains after an aborted edit; stat err = %v", err)
				}
				assertJSONErrContains(t, out, "aborted")
			},
		},
		{
			name: "hub file changed while the editor was open is refused and the staging copy kept",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return func(path string) error {
					if err := os.WriteFile(configengine.ConfigFile(fx.board, "board"), []byte(rival), 0o644); err != nil {
						return err
					}
					return os.WriteFile(path, []byte(edited), 0o644)
				}
			},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != rival {
					t.Errorf("hub file = %q; want the other writer's bytes %q", hubFile, rival)
				}
				staged, err := os.ReadFile(configengine.StagingFile(fx.worktree, "board"))
				if err != nil || string(staged) != edited {
					t.Errorf("staging file = %q, %v; want the kept edit %q", staged, err, edited)
				}
				assertJSONErrContains(t, out, "changed while the editor was open")
				assertJSONErrContains(t, out, configengine.StagingFile(fx.worktree, "board"))
			},
		},
		{
			// The editor appends to the bytes the staging copy started from, so the board file proves what the editor was shown.
			name:   "editor edit of an absent loom default shows the sparse header and commits the header with the added unit",
			module: "loom",
			absent: true,
			layer:  "default",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return func(path string) error {
					shown, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					return os.WriteFile(path, append(shown, "review:\n  max_bounces: 2\n"...), 0o644)
				}
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if want := configengine.SparseBaseHeader + "review:\n  max_bounces: 2\n"; hubFile != want {
					t.Errorf("hub file = %q; want %q", hubFile, want)
				}
			},
		},
		{
			name:   "editor save of the unchanged header commits a key-less base that prints as the header",
			module: "loom",
			absent: true,
			layer:  "default",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return func(path string) error { return nil }
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != configengine.SparseBaseHeader {
					t.Errorf("hub file = %q; want the header alone %q", hubFile, configengine.SparseBaseHeader)
				}
				var printed bytes.Buffer
				code := dispatch(fx.layout, &printed, []string{"loom"}, makeNeverCalledEditor(t), (&fakeSyncTracker{}).syncFunc(), (&fakeHubCommit{}).commitFunc(), true, nil, nil, "default", nil, true, "")
				if code != 0 || printed.String() != configengine.SparseBaseHeader {
					t.Errorf("print --layer default = %d, %q; want 0, %q", code, printed.String(), configengine.SparseBaseHeader)
				}
			},
		},
		{
			name:   "editor edit of an absent seed-only profiles file still shows the template",
			module: "profiles",
			absent: true,
			editor: func(fx hubFixture) configengine.EditorFunc {
				return func(path string) error { return nil }
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != runprofile.ConfigTemplate() {
					t.Errorf("hub file = %q; want the profiles template", hubFile)
				}
			},
		},
		{
			name:   "absent loom default created by another writer while the editor is open is refused and keeps their bytes",
			module: "loom",
			absent: true,
			layer:  "default",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return func(path string) error {
					if err := os.WriteFile(configengine.ConfigFile(fx.board, "loom"), []byte(loomRival), 0o644); err != nil {
						return err
					}
					return os.WriteFile(path, []byte(configengine.SparseBaseHeader+"review:\n  max_bounces: 2\n"), 0o644)
				}
			},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != loomRival {
					t.Errorf("hub file = %q; want the other writer's bytes %q", hubFile, loomRival)
				}
				assertJSONErrContains(t, out, "changed while the editor was open")
			},
		},
		{
			name:        "drift set of a dir missing in the prime is refused naming the resolved path",
			module:      "drift",
			seed:        driftengine.ConfigTemplate(),
			setFlags:    []string{`capture={command: "p {baseline_dir}", dir: dotnet, timeout_min: 3}`},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != driftengine.ConfigTemplate() {
					t.Errorf("hub file changed on a refused set; got %q", hubFile)
				}
				assertJSONErrContains(t, out, `config key "drift.capture.dir"`)
				assertJSONErrContains(t, out, filepath.Join(fx.layout.WorktreePath(), "dotnet"))
			},
		},
		{
			name:        "drift set of a dir present in the prime is written",
			module:      "drift",
			seed:        driftengine.ConfigTemplate(),
			setFlags:    []string{`capture={command: "p {baseline_dir}", dir: _lym, timeout_min: 3}`},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if !strings.Contains(hubFile, "dir: _lym") {
					t.Errorf("hub file lacks the written dir; got %q", hubFile)
				}
			},
		},
		{
			name:        "gate set of a build dir missing in the prime is refused naming the resolved path",
			module:      "gate",
			seed:        gateslot.ConfigTemplate(),
			setFlags:    []string{`languages.go.build={command: make, dir: gone, timeout_min: 1}`},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != gateslot.ConfigTemplate() {
					t.Errorf("hub file changed on a refused set; got %q", hubFile)
				}
				assertJSONErrContains(t, out, `key "gate.languages.go.build.dir"`)
				assertJSONErrContains(t, out, filepath.Join(fx.layout.WorktreePath(), "gone"))
			},
		},
		{
			name:        "unset of a scope-less gate key the load refuses writes a file that loads",
			module:      "gate",
			seed:        "gates:\n  harden-live-copies:\n    tiers: [1]\n  darn-write: {tiers: [0], scope: diff}\n",
			unsetFlags:  []string{"gates.harden-live-copies"},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if strings.Contains(hubFile, "harden-live-copies") || !strings.Contains(hubFile, "darn-write: {tiers: [0], scope: diff}") {
					t.Errorf("hub file = %q; want darn-write alone", hubFile)
				}
				if _, err := gateslot.LoadConfig(configengine.Dirs{Board: fx.board}); err != nil {
					t.Errorf("LoadConfig() after the unset error = %v; want nil", err)
				}
			},
		},
		{
			name:        "unset of the last entry of a map drops the emptied map",
			unsetFlags:  []string{"labels.old"},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if strings.Contains(hubFile, "labels") || !strings.Contains(hubFile, "readme: Home.md") {
					t.Errorf("hub file = %q; want readme kept and labels gone", hubFile)
				}
			},
		},
		{
			name:        "unset of a key the file does not hold is refused and leaves the file",
			unsetFlags:  []string{"labels.absent"},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != seeded {
					t.Errorf("hub file changed on a refused unset; got %q", hubFile)
				}
				assertJSONErrContains(t, out, "no key labels.absent")
			},
		},
		{
			name:        "unset of a present key beside an absent one removes nothing",
			unsetFlags:  []string{"labels.old", "labels.absent"},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != seeded {
					t.Errorf("hub file changed on a refused unset; got %q", hubFile)
				}
				assertJSONErrContains(t, out, "no key labels.absent")
			},
		},
		{
			name:        "unset of a key named twice removes it once",
			unsetFlags:  []string{"labels.old", "labels.old"},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if strings.Contains(hubFile, "labels") || !strings.Contains(hubFile, "readme: Home.md") {
					t.Errorf("hub file = %q; want readme kept and labels gone", hubFile)
				}
			},
		},
		{
			name:   "drift editor save of a dir missing in the prime is refused and the staging copy kept",
			module: "drift",
			seed:   driftengine.ConfigTemplate(),
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(driftWithCaptureDir("dotnet"), nil)
			},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertSaveRefused(t, fx, "drift", hubFile, out, driftengine.ConfigTemplate(), driftWithCaptureDir("dotnet"),
					[]string{`config key "drift.capture.dir"`, filepath.Join(fx.layout.WorktreePath(), "dotnet")}, nil)
			},
		},
		{
			name:   "drift editor save over a file whose dir already failed the same check keeps the failure and is written",
			module: "drift",
			seed:   driftWithCaptureDir("dotnet"),
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(strings.Replace(driftWithCaptureDir("dotnet"), "judge_model: opus[high]", "judge_model: opus[medium]", 1), nil)
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if want := strings.Replace(driftWithCaptureDir("dotnet"), "judge_model: opus[high]", "judge_model: opus[medium]", 1); hubFile != want {
					t.Errorf("hub file = %q; want the saved bytes %q", hubFile, want)
				}
				if _, err := os.Stat(configengine.StagingFile(fx.worktree, "drift")); !os.IsNotExist(err) {
					t.Errorf("staging file remains after a written save; stat err = %v", err)
				}
			},
		},
		{
			name:   "loom editor save at the default layer holding a moved-away key is refused and the staging copy kept",
			module: "loom",
			seed:   loomRival,
			layer:  "default",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor("discussion: {max_bounces: 1}\n", nil)
			},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertSaveRefused(t, fx, "loom", hubFile, out, loomRival, "discussion: {max_bounces: 1}\n",
					[]string{"motif.discussion.max_bounces"}, nil)
			},
		},
		{
			name:   "beam editor save at the default layer adding an off cell to a file without the current level names is refused and the staging copy kept",
			module: "beam",
			seed:   "max_runs: 3\n",
			layer:  "default",
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor("max_runs: 3\nautonomy_cells:\n  queue-move@off: operator\n", nil)
			},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertSaveRefused(t, fx, "beam", hubFile, out, "max_runs: 3\n", "max_runs: 3\nautonomy_cells:\n  queue-move@off: operator\n",
					[]string{"lym config beam --layer default --set autonomy_cells.queue-move@off=<verdict>"}, nil)
			},
		},
		{
			name:   "darn editor save emptying tree_scope is written",
			module: "darn",
			seed:   darnSeeded,
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(darnWithTreeScope(" {}"), nil)
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertDarnSaveWritten(t, fx, hubFile, darnWithTreeScope(" {}"))
			},
		},
		{
			name:   "darn editor save holding a tree twice is refused with the copy-out way forward",
			module: "darn",
			seed:   darnSeeded,
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(darnWithTreeScope("\n  tools: ./tools/...\n  tools/: ./tools/..."), nil)
			},
			wantCode:    1,
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertDarnSaveRefused(t, fx, hubFile, out, darnSeeded, darnWithTreeScope("\n  tools: ./tools/...\n  tools/: ./tools/..."),
					[]string{`"tools" and "tools/"`, `copy it out of that path, re-open "lym config darn"`}, nil)
			},
		},
		{
			name:   "darn editor save adding a tree is written",
			module: "darn",
			seed:   darnSeeded,
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(darnWithTreeScope("\n  tools: ./tools/...\n  docs: \"\""), nil)
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertDarnSaveWritten(t, fx, hubFile, darnWithTreeScope("\n  tools: ./tools/...\n  docs: \"\""))
			},
		},
		{
			name:   "darn editor save over a file already failing keeps the same failure and is written",
			module: "darn",
			seed:   darnWithTreeScope("\n  ./tools: x"),
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(strings.Replace(darnWithTreeScope("\n  ./tools: x"), "writer: opus[medium]", "writer: sonnet[high]", 1), nil)
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertDarnSaveWritten(t, fx, hubFile, strings.Replace(darnWithTreeScope("\n  ./tools: x"), "writer: opus[medium]", "writer: sonnet[high]", 1))
			},
		},
		{
			name:   "darn editor save fixing one of two wrong types is written",
			module: "darn",
			seed:   darnTwoWrongTypes,
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(darnOneWrongType, nil)
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				assertDarnSaveWritten(t, fx, hubFile, darnOneWrongType)
			},
		},
		{
			// The gate loader writes its way forward after the decode error's last entry.
			name:   "gate editor save fixing the last-listed of two wrong types is written",
			module: "gate",
			seed:   gateTwoWrongTypes,
			editor: func(fx hubFixture) configengine.EditorFunc {
				return fakeEditor(gateOneWrongType, nil)
			},
			wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, hubFile, out string) {
				if hubFile != gateOneWrongType {
					t.Errorf("hub file = %q; want the saved bytes %q", hubFile, gateOneWrongType)
				}
			},
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()

			module := "board"
			if row.module != "" {
				module = row.module
			}
			fx := newHubFixture(t)
			seed := seeded
			if row.seed != "" {
				seed = row.seed
			}
			if !row.absent {
				seedModuleConfig(t, fx.board, module, seed)
			}
			if module == "loom" {
				// A loom module needs motif.yaml in the hub for the discussion keys.
				motifTemplate, _ := configreg.Template("motif")
				seedModuleConfig(t, fx.board, "motif", motifTemplate())
			}
			edit := makeNeverCalledEditor(t)
			if row.editor != nil {
				edit = row.editor(fx)
			}
			commit := &fakeHubCommit{err: row.commitErr}
			sync := &fakeSyncTracker{}
			var out bytes.Buffer

			code := dispatch(fx.layout, &out, []string{module}, edit, sync.syncFunc(), commit.commitFunc(), row.printOnly, row.setFlags, row.unsetFlags, row.layer, row.guard, true, "")

			if code != row.wantCode {
				t.Errorf("dispatch = %d; want %d; output: %q", code, row.wantCode, out.String())
			}
			if commit.calls != row.wantCommits {
				t.Errorf("hub commit ran %d times; want %d", commit.calls, row.wantCommits)
			}
			if sync.called {
				t.Error("fabric sync ran for a hub-wide module")
			}
			if _, err := os.Stat(configengine.ConfigFile(fx.worktree, module)); !os.IsNotExist(err) {
				t.Errorf("a worktree %s.yaml exists; stat err = %v", module, err)
			}
			hubFile, err := os.ReadFile(configengine.ConfigFile(fx.board, module))
			if err != nil {
				t.Fatalf("read hub %s.yaml: %v", module, err)
			}
			row.check(t, fx, string(hubFile), out.String())
		})
	}
}

// darnWithTreeScope returns darn's template with its darn.tree_scope replaced by the given text after the key.
func darnWithTreeScope(trees string) string {
	return strings.Replace(darnengine.ConfigTemplate(), "tree_scope: {}", "tree_scope:"+trees, 1)
}

// driftWithCaptureDir returns drift's template with a capture declared in dir.
func driftWithCaptureDir(dir string) string {
	return strings.Replace(driftengine.ConfigTemplate(), "capture: {}", `capture: {command: "p {baseline_dir}", dir: `+dir+`, timeout_min: 3}`, 1)
}

// assertDarnSaveRefused checks a refused darn editor save.
// The board file still holds seeded,
// and the staging copy holds saved.
// The error names each of wantErr, none of notErr, and the staging path.
func assertDarnSaveRefused(t *testing.T, fx hubFixture, hubFile, out, seeded, saved string, wantErr, notErr []string) {
	t.Helper()
	assertSaveRefused(t, fx, "darn", hubFile, out, seeded, saved, wantErr, notErr)
}

// assertSaveRefused checks a refused editor save of module.
// The board file still holds seeded,
// and the staging copy holds saved.
// The error names each of wantErr, none of notErr, and the staging path.
func assertSaveRefused(t *testing.T, fx hubFixture, module, hubFile, out, seeded, saved string, wantErr, notErr []string) {
	t.Helper()
	if hubFile != seeded {
		t.Errorf("hub file changed on a refused save; got %q", hubFile)
	}
	staging := configengine.StagingFile(fx.worktree, module)
	if kept, err := os.ReadFile(staging); err != nil || string(kept) != saved {
		t.Errorf("staging file = %q, %v; want the saved bytes %q", kept, err, saved)
	}
	assertJSONErrContains(t, out, "unchanged")
	assertJSONErrContains(t, out, staging)
	for _, want := range wantErr {
		assertJSONErrContains(t, out, want)
	}
	for _, absent := range notErr {
		if strings.Contains(out, absent) {
			t.Errorf("error output = %q; want it not to contain %q", out, absent)
		}
	}
}

// assertDarnSaveWritten checks an accepted darn editor save: the board file holds saved and the staging copy is gone.
func assertDarnSaveWritten(t *testing.T, fx hubFixture, hubFile, saved string) {
	t.Helper()
	if hubFile != saved {
		t.Errorf("hub file = %q; want the saved bytes %q", hubFile, saved)
	}
	if _, err := os.Stat(configengine.StagingFile(fx.worktree, "darn")); !os.IsNotExist(err) {
		t.Errorf("staging file remains after a written save; stat err = %v", err)
	}
}

//testtiming:keep pins the profiles module's written bytes and its profile validation refusals, which TestDispatchLayers does not assert
func TestDispatchSetProfiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const seeded = "# operator notes\nlight:\n  tapestry:\n    arras: {plan: {max_bounces: 1}}\n"
	rows := []struct {
		name string
		// absent leaves the hub file unwritten instead of seeded.
		absent      bool
		setFlag     string
		layer       string
		wantCode    int
		wantFile    string
		wantContain []string
		wantErr     string
	}{
		{
			name:     "a local write is refused because no profile key is open to the local layer",
			setFlag:  `broad={"loom":{"loom":{"code":{"max_bounces":2}}}}`,
			layer:    "local",
			wantCode: 1,
			wantFile: seeded,
			wantErr:  "local override",
		},
		{
			name:     "a new profile is added beside the existing one",
			setFlag:  `broad={"loom":{"loom":{"code":{"max_bounces":2}}}}`,
			wantFile: "# operator notes\nlight:\n    tapestry:\n        arras: {plan: {max_bounces: 1}}\nbroad:\n    loom: {loom: {code: {max_bounces: 2}}}\n",
		},
		{
			name:     "an existing profile is replaced whole",
			setFlag:  `light={"darn":{"loom":{"code":{"max_bounces":1}}}}`,
			wantFile: "# operator notes\nlight:\n    darn: {loom: {code: {max_bounces: 1}}}\n",
		},
		{
			name:        "an absent hub file starts from the template's profiles",
			absent:      true,
			setFlag:     `broad={"loom":{"loom":{"code":{"max_bounces":2}}}}`,
			wantContain: []string{"defaults:", "light:", "solid:", "docs:", "broad:\n    loom: {loom: {code: {max_bounces: 2}}}"},
		},
		{
			name:     "a default naming an unknown profile is refused",
			setFlag:  `defaults={"loom":"heavy"}`,
			wantCode: 1,
			wantFile: seeded,
			wantErr:  `unknown profile "heavy"`,
		},
		{
			name:     "a value that is not a JSON object is refused",
			setFlag:  `light=3`,
			wantCode: 1,
			wantFile: seeded,
			wantErr:  "JSON object",
		},
		{
			name:     "a profile key no module takes is refused",
			setFlag:  `odd={"tapestry":{"loom":{"no_such_key":1}}}`,
			wantCode: 1,
			wantFile: seeded,
			wantErr:  `run profile "odd", recipe "tapestry"`,
		},
		{
			name:     "a dotted key changes one value and keeps the rest of the profile",
			setFlag:  `light.tapestry.arras.plan.max_bounces=2`,
			wantFile: "# operator notes\nlight:\n    tapestry:\n        arras: {plan: {max_bounces: 2}}\n",
		},
		{
			name:        "a dotted key set to two double quotes holds the empty string",
			setFlag:     `light.tapestry.arras.plan.lenses=""`,
			wantContain: []string{`lenses: ""`},
		},
		{
			name:        "a dotted key set to two single quotes holds the empty string",
			setFlag:     `light.tapestry.arras.plan.lenses=''`,
			wantContain: []string{`lenses: ""`},
		},
		{
			name:     "a dotted key naming an old cross-module module is refused with the new key and the file restored",
			setFlag:  `light.tapestry.tapestry.implementer=weaver`,
			wantCode: 1,
			wantFile: seeded,
			wantErr:  "arras.implementer",
		},
		{
			name:     "a dotted key leaving the profile in a wrong shape is refused and the file restored",
			setFlag:  `light.tapestry.loom.no_such_key=1`,
			wantCode: 1,
			wantFile: seeded,
			wantErr:  `run profile "light"`,
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()

			fx := newHubFixture(t)
			if !row.absent {
				seedModuleConfig(t, fx.board, "profiles", seeded)
			}
			commit := &fakeHubCommit{}
			sync := &fakeSyncTracker{}
			var out bytes.Buffer

			code := dispatch(fx.layout, &out, []string{"profiles"}, makeNeverCalledEditor(t), sync.syncFunc(), commit.commitFunc(), false, []string{row.setFlag}, nil, row.layer, nil, true, "")

			if code != row.wantCode {
				t.Errorf("dispatch = %d; want %d; output: %q", code, row.wantCode, out.String())
			}
			hubFile, err := os.ReadFile(configengine.ConfigFile(fx.board, "profiles"))
			if err != nil {
				t.Fatalf("read hub profiles.yaml: %v", err)
			}
			if row.wantFile != "" && string(hubFile) != row.wantFile {
				t.Errorf("hub file = %q; want %q", hubFile, row.wantFile)
			}
			for _, want := range row.wantContain {
				if !strings.Contains(string(hubFile), want) {
					t.Errorf("hub file = %q; want it to contain %q", hubFile, want)
				}
			}
			if row.wantErr != "" {
				assertJSONErrContains(t, out.String(), row.wantErr)
			}
		})
	}
}

func TestDispatchLayers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loomTemplate, _ := configreg.Template("loom")
	tapestryTemplateFunc, _ := configreg.Template("arras")
	// tapestryTemplate is the tapestry board file.
	// loomBoard is the loom board file that tapestry's load reads for the run-wide review keys.
	tapestryTemplate, loomBoard := tapestryTemplateFunc(), loomTemplate()
	gateTemplate, _ := configreg.Template("gate")
	lensesTemplate := lenses.ConfigTemplate
	taskSession, err := agentname.Format("ly", "task-a", "loom")
	if err != nil {
		t.Fatalf("agentname.Format: %v", err)
	}
	const refused = "refused: write from the prime"
	const loadWayForward = "way forward: --set the keys it leaves invalid to values the loader takes, or leave the key as it is"
	refusingGuard := func(hubFixture) func(string) (string, error) {
		return func(string) (string, error) { return refused, nil }
	}
	creelTemplate, _ := configreg.Template(creelconfig.Module)
	// taskSessionGuard is the real refusal for a write from taskSession.
	// The session's hub owns the written hub as a sandbox when permitted is true.
	taskSessionGuard := func(permitted bool) func(hubFixture) func(string) (string, error) {
		sandboxOf := func(string, string) (bool, error) { return permitted, nil }
		return func(fx hubFixture) func(string) (string, error) {
			return func(module string) (string, error) {
				return hubWriteRefusal(fx.layout, module, taskSession, sandboxOf)
			}
		}
	}
	// assertFile fails the test unless path holds want, or is absent when absent is true.
	assertFile := func(t *testing.T, path, want string, absent bool) {
		t.Helper()
		data, err := os.ReadFile(path)
		switch {
		case absent && !os.IsNotExist(err):
			t.Errorf("%s exists; read err = %v; want it absent", path, err)
		case !absent && (err != nil || string(data) != want):
			t.Errorf("%s = %q, %v; want %q", path, data, err, want)
		}
	}

	rows := []struct {
		name      string
		module    string
		layer     string
		setFlags  []string
		printOnly bool
		// noTerminal runs the call with no terminal on its input.
		noTerminal bool
		// seedBoard and seedLocal are the module's board file and local file before the call;
		// empty seeds nothing.
		seedBoard string
		// seedLoomBoard is the loom board file a tapestry call also reads, for the run-wide review keys; empty seeds nothing.
		seedLoomBoard string
		seedLocal     string
		// seedMachine is the module's machine file before the call;
		// empty seeds nothing.
		seedMachine string
		// editor is the editor the call opens;
		// nil fails the test if one opens.
		editor configengine.EditorFunc
		// noBoard removes the hub's board dir, so the worktree is a standalone one.
		noBoard bool
		// prime makes the worktree its repository's main worktree, the hub's prime.
		prime    bool
		guard    func(fx hubFixture) func(module string) (string, error)
		wantCode int
		// wantErr is a substring of the error envelope;
		// empty means a success.
		wantErr     string
		wantCommits int
		wantSyncs   int
		// check runs after the common assertions.
		check func(t *testing.T, fx hubFixture, out string)
	}{
		{
			name: "an unknown layer is refused naming the four and writes nothing", module: "loom", layer: "bogus",
			setFlags: []string{"review.max_bounces=2"}, wantCode: 1, wantErr: "default, worktree, machine or local",
			check: func(t *testing.T, fx hubFixture, out string) {
				for _, path := range []string{configengine.ConfigFile(fx.worktree, "loom"), configengine.ConfigFile(fx.board, "loom"), configengine.LocalFile(fx.worktree, "loom")} {
					if _, err := os.Stat(path); !os.IsNotExist(err) {
						t.Errorf("%s exists after a refused layer; stat err = %v", path, err)
					}
				}
			},
		},
		{
			name: "default layer writes and commits the repo default from the prime", module: "loom", layer: "default",
			setFlags: []string{"review.max_bounces=2"}, seedBoard: loomTemplate(), wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.ConfigFile(fx.board, "loom"))
				if err != nil || !strings.Contains(string(data), "max_bounces: 2") {
					t.Errorf("board loom.yaml = %q, %v; want review.max_bounces: 2", data, err)
				}
			},
		},
		{
			name: "default layer is refused from a pair", module: "loom", layer: "default",
			setFlags: []string{"review.max_bounces=2"}, seedBoard: loomTemplate(), wantCode: 1, wantErr: refused,
			guard: refusingGuard,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, _ := os.ReadFile(configengine.ConfigFile(fx.board, "loom"))
				if string(data) != loomTemplate() {
					t.Errorf("board loom.yaml changed by a refused write")
				}
			},
		},
		{
			name: "default layer is refused from a slug-named session", module: "loom", layer: "default",
			setFlags: []string{"review.max_bounces=2"}, seedBoard: loomTemplate(), wantCode: 1, wantErr: taskSession,
			guard: taskSessionGuard(false),
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, "creel.sandbox_hubs")
			},
		},
		{
			name: "default layer is written from a run of a hub that owns this hub as a sandbox", module: "loom", layer: "default",
			setFlags: []string{"review.max_bounces=2"}, seedBoard: loomTemplate(), prime: true, wantCommits: 1,
			guard: taskSessionGuard(true),
		},
		{
			name: "default layer of creel is refused from a slug-named session without suggesting a sandbox listing", module: creelconfig.Module, layer: "default",
			setFlags: []string{creelconfig.TrustedHubsKey + "=[owner/repo]"}, seedBoard: creelTemplate(), prime: true, wantCode: 1, wantErr: "from the prime worktree",
			guard: taskSessionGuard(false),
			check: func(t *testing.T, fx hubFixture, out string) {
				if strings.Contains(out, "creel.sandbox_hubs") {
					t.Errorf("refusal = %q; want no creel.sandbox_hubs way forward", out)
				}
			},
		},
		{
			name: "default layer of creel is refused from a run of a hub that owns this hub as a sandbox", module: creelconfig.Module, layer: "default",
			setFlags: []string{creelconfig.TrustedHubsKey + "=[owner/repo]"}, seedBoard: creelTemplate(), prime: true, wantCode: 1, wantErr: taskSession,
			guard: taskSessionGuard(true),
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, "creel.trusted_hubs")
				assertFile(t, configengine.ConfigFile(fx.board, creelconfig.Module), creelTemplate(), false)
			},
		},
		{
			name: "worktree layer of a hub-wide module is refused with the ways forward", module: "darn", layer: "worktree",
			setFlags: []string{"writer=opus"}, wantCode: 1, wantErr: "--layer default",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, "--layer local")
			},
		},
		{
			name: "local layer writes an open key uncommitted", module: "darn", layer: "local",
			setFlags: []string{"writer=opus"},
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.LocalFile(fx.worktree, "darn"))
				if err != nil || string(data) != "writer: opus\n" {
					t.Errorf("local darn.yaml = %q, %v; want only the writer key", data, err)
				}
			},
		},
		{
			name: "local layer refuses a closed key naming it and leaves no file", module: "darn", layer: "local",
			setFlags: []string{"verify=make"}, wantCode: 1, wantErr: "verify",
			check: func(t *testing.T, fx hubFixture, out string) {
				if _, err := os.Stat(configengine.LocalFile(fx.worktree, "darn")); !os.IsNotExist(err) {
					t.Errorf("local darn.yaml exists after a refused key; stat err = %v", err)
				}
			},
		},
		{
			name: "set into an absent worktree file writes only that key", module: "loom",
			setFlags: []string{"review.max_bounces=2"}, wantSyncs: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.ConfigFile(fx.worktree, "loom"))
				if err != nil || string(data) != "review:\n    max_bounces: 2\n" {
					t.Errorf("worktree loom.yaml = %q, %v; want only the key set", data, err)
				}
			},
		},
		{
			name: "local layer refuses a value the loader rejects naming the key and leaves no file", module: "arras", layer: "local",
			setFlags: []string{`plan.model=["opus[medium]", "sonnet[high]"]`}, seedBoard: tapestryTemplate, seedLoomBoard: loomBoard, wantCode: 1, wantErr: `config key "arras.plan.model"`,
			check: func(t *testing.T, fx hubFixture, out string) {
				if _, err := os.Stat(configengine.LocalFile(fx.worktree, "arras")); !os.IsNotExist(err) {
					t.Errorf("local arras.yaml exists after a refused value; stat err = %v", err)
				}
			},
		},
		{
			name: "local layer refusing a value puts the present file back", module: "arras", layer: "local",
			setFlags: []string{"plan.model=opus[medium] x"}, seedBoard: tapestryTemplate, seedLoomBoard: loomBoard, seedLocal: "plan:\n  timeout_min: 5\n", wantCode: 1, wantErr: `config key "arras.plan.model"`,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.LocalFile(fx.worktree, "arras"))
				if err != nil || string(data) != "plan:\n  timeout_min: 5\n" {
					t.Errorf("local arras.yaml = %q, %v; want the file as seeded", data, err)
				}
			},
		},
		{
			name: "local layer still writes a per-round list the loader takes", module: "arras", layer: "local",
			setFlags: []string{`plan.reviewer_model=["opus[medium]", "sonnet[high]"]`}, seedBoard: tapestryTemplate, seedLoomBoard: loomBoard,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.LocalFile(fx.worktree, "arras"))
				if err != nil || !strings.Contains(string(data), "reviewer_model: [\"opus[medium]\", \"sonnet[high]\"]\n") {
					t.Errorf("local arras.yaml = %q, %v; want plan.reviewer_model as a list", data, err)
				}
			},
		},
		{
			name: "a write onto a stack already failing to load the same way still goes through", module: "arras", layer: "local",
			setFlags: []string{"plan.timeout_min=2"}, seedBoard: tapestryTemplate, seedLoomBoard: loomBoard, seedLocal: "plan:\n  model: opus[medium] x\n",
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.LocalFile(fx.worktree, "arras"))
				if err != nil || !strings.Contains(string(data), "timeout_min: 2") {
					t.Errorf("local arras.yaml = %q, %v; want plan.timeout_min: 2", data, err)
				}
			},
		},
		{
			name: "worktree layer refuses a value the loader rejects and never syncs", module: "arras",
			setFlags: []string{`plan.model=["opus[medium]", "sonnet[high]"]`}, seedBoard: tapestryTemplate, seedLoomBoard: loomBoard, wantCode: 1, wantErr: `config key "arras.plan.model"`,
			check: func(t *testing.T, fx hubFixture, out string) {
				if _, err := os.Stat(configengine.ConfigFile(fx.worktree, "arras")); !os.IsNotExist(err) {
					t.Errorf("worktree arras.yaml exists after a refused value; stat err = %v", err)
				}
			},
		},
		{
			name: "default layer refuses a value the loader rejects and leaves the board file as it was", module: "arras", layer: "default",
			setFlags: []string{`plan.model=["opus[medium]", "sonnet[high]"]`}, seedBoard: tapestryTemplate, seedLoomBoard: loomBoard, wantCode: 1, wantErr: `config key "arras.plan.model"`, wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, _ := os.ReadFile(configengine.ConfigFile(fx.board, "arras"))
				if string(data) != tapestryTemplate {
					t.Errorf("board arras.yaml changed by a refused value")
				}
			},
		},
		{
			name: "default layer writes a per-task beam key, which the prime reads from the board file", module: "beam", layer: "default",
			setFlags: []string{"autonomy=off"}, seedBoard: "max_runs: 3\n", wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.ConfigFile(fx.board, "beam"))
				if err != nil || !strings.Contains(string(data), "autonomy: off") || !strings.Contains(string(data), "max_runs: 3") {
					t.Errorf("board beam.yaml = %q, %v; want autonomy: off beside max_runs: 3", data, err)
				}
			},
		},
		{
			name: "a set with no layer in the prime writes and commits the board file", module: "loom", prime: true,
			setFlags: []string{"review.max_bounces=2"}, seedBoard: loomTemplate(), wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.ConfigFile(fx.board, "loom"))
				if err != nil || !strings.Contains(string(data), "max_bounces: 2") {
					t.Errorf("board loom.yaml = %q, %v; want review.max_bounces: 2", data, err)
				}
				assertFile(t, configengine.ConfigFile(fx.worktree, "loom"), "", true)
			},
		},
		{
			name: "a set with no layer in the prime refuses a per-task value the beam load rejects and leaves the board file as it was", module: "beam", prime: true,
			setFlags: []string{"autonomy=maybe"}, seedBoard: "max_runs: 3\n", wantCode: 1, wantErr: `config key "beam.autonomy"`, wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.ConfigFile(fx.board, "beam"), "max_runs: 3\n", false)
			},
		},
		{
			name: "worktree layer in the prime is refused naming the default layer and writes nothing", module: "loom", layer: "worktree", prime: true,
			setFlags: []string{"review.max_bounces=2"}, seedBoard: loomTemplate(), wantCode: 1, wantErr: "--layer default",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.ConfigFile(fx.worktree, "loom"), "", true)
			},
		},
		{
			name: "print reads the selected layer's file", module: "loom", layer: "local", printOnly: true,
			seedLocal: "review:\n  max_bounces: 5\n",
			check: func(t *testing.T, fx hubFixture, out string) {
				if out != "review:\n  max_bounces: 5\n" {
					t.Errorf("print output = %q; want the local file", out)
				}
			},
		},
		{
			// The refusal is before layer dispatch, so one row stands for every layer.
			// The failing guard pins that it also precedes the hub-write guard.
			name: "no terminal refuses the editor and writes nothing", module: "loom", layer: "default", noTerminal: true,
			seedBoard: loomTemplate(), seedLocal: "review:\n  max_bounces: 5\n", wantCode: 1, wantErr: "--print",
			guard: func(hubFixture) func(string) (string, error) {
				return func(string) (string, error) {
					t.Error("the hub-write guard ran before the no-terminal refusal")
					return "", nil
				}
			},
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, "--set")
				if data, _ := os.ReadFile(configengine.ConfigFile(fx.board, "loom")); string(data) != loomTemplate() {
					t.Errorf("board loom.yaml = %q; want it unchanged", data)
				}
				if data, _ := os.ReadFile(configengine.LocalFile(fx.worktree, "loom")); string(data) != "review:\n  max_bounces: 5\n" {
					t.Errorf("local loom.yaml = %q; want it unchanged", data)
				}
				if _, err := os.Stat(configengine.ConfigFile(fx.worktree, "loom")); !os.IsNotExist(err) {
					t.Errorf("worktree loom.yaml exists after a refused editor path; stat err = %v", err)
				}
			},
		},
		{
			name: "no terminal still prints", module: "loom", layer: "default", noTerminal: true, printOnly: true,
			seedBoard: loomTemplate(),
			check: func(t *testing.T, fx hubFixture, out string) {
				if out != loomTemplate() {
					t.Errorf("print output = %q; want the seeded bytes", out)
				}
			},
		},
		{
			name: "default layer writes a darn tree under tree_scope and commits once", module: "darn", layer: "default",
			setFlags: []string{"tree_scope.tools=./tools/..."}, seedBoard: darnengine.ConfigTemplate(), wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				cfg, err := darnengine.LoadConfig(configengine.Dirs{Board: fx.board}, "darn")
				if err != nil || !reflect.DeepEqual(cfg.TreeScope, map[string]string{"tools": "./tools/..."}) {
					t.Errorf("LoadConfig().TreeScope = %v, %v; want only tools: ./tools/...", cfg.TreeScope, err)
				}
			},
		},
		{
			name: "default layer refuses a tree written twice with the set way forward and leaves the file", module: "darn", layer: "default",
			setFlags: []string{"tree_scope.tools/=x"}, seedBoard: darnWithTreeScope("\n  tools: ./tools/..."), wantCode: 1, wantCommits: 1,
			wantErr: `"tools" and "tools/"`,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, loadWayForward)
				if data, _ := os.ReadFile(configengine.ConfigFile(fx.board, "darn")); string(data) != darnWithTreeScope("\n  tools: ./tools/...") {
					t.Errorf("board darn.yaml = %q; want it unchanged", data)
				}
			},
		},
		{
			name: "default layer writes a lens and a fan the board's stack resolves and commits once", module: "lenses", layer: "default",
			setFlags: []string{"lenses.mine=my prose", "fans.mine=[mine]"}, seedBoard: lensesTemplate(), wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				cfg, err := lenses.Load(configengine.Dirs{Board: fx.board})
				if err != nil {
					t.Fatalf("lenses.Load() error = %v; want nil", err)
				}
				resolved, err := lenses.ResolveFan(cfg, "mine")
				if err != nil || len(resolved) != 1 || resolved[0].Text != "my prose" {
					t.Errorf("ResolveFan(mine) = %+v, %v; want the one lens with the prose set", resolved, err)
				}
			},
		},
		{
			name: "default layer refuses an emptied fan through the load check and leaves the board file as it was", module: "lenses", layer: "default",
			setFlags: []string{"fans.standard=[]"}, seedBoard: lensesTemplate(), wantCode: 1, wantErr: `fan "standard" is empty`, wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, _ := os.ReadFile(configengine.ConfigFile(fx.board, "lenses"))
				if string(data) != lensesTemplate() {
					t.Errorf("board lenses.yaml changed by a refused value")
				}
			},
		},
		{
			name: "machine layer writes a machine key uncommitted from the prime", module: "gate", layer: "machine",
			setFlags: []string{"tier_parallel.tier0=8"}, seedBoard: gateTemplate(),
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "tier_parallel:\n    tier0: \"8\"\n", false)
			},
		},
		{
			name: "machine layer writes a per-worktree module's machine key uncommitted from the prime", module: "codex", layer: "machine",
			setFlags: []string{"sandbox_mode=danger-full-access"},
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "codex"), "sandbox_mode: danger-full-access\n", false)
			},
		},
		{
			name: "machine layer set is refused by a refusing guard and leaves no file", module: "gate", layer: "machine",
			setFlags: []string{"tier_parallel.tier0=8"}, seedBoard: gateTemplate(), wantCode: 1, wantErr: refused, guard: refusingGuard,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "", true)
			},
		},
		{
			name: "machine layer set is refused from a slug-named session and leaves no file", module: "gate", layer: "machine",
			setFlags: []string{"tier_parallel.tier0=8"}, seedBoard: gateTemplate(), wantCode: 1, wantErr: taskSession,
			guard: taskSessionGuard(false),
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "", true)
			},
		},
		{
			name: "machine layer editor edit is refused by a refusing guard before the editor opens", module: "gate", layer: "machine",
			seedBoard: gateTemplate(), wantCode: 1, wantErr: refused, guard: refusingGuard,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "", true)
			},
		},
		{
			name: "machine layer refuses a value the loader rejects naming the key and leaves the file", module: "gate", layer: "machine",
			setFlags: []string{"tier_parallel.tier0=0"}, seedBoard: gateTemplate(), seedMachine: "tier_parallel:\n  tier0: 8\n", wantCode: 1, wantErr: "tier_parallel.tier0",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, loadWayForward)
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "tier_parallel:\n  tier0: 8\n", false)
			},
		},
		{
			name: "machine layer refuses a key the layer closes naming it and leaves no file", module: "gate", layer: "machine",
			setFlags: []string{"busy_quit_sec=9"}, seedBoard: gateTemplate(), wantCode: 1, wantErr: "busy_quit_sec",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "", true)
			},
		},
		{
			name: "machine layer editor save the loader rejects keeps the seeded bytes", module: "gate", layer: "machine",
			seedBoard: gateTemplate(), seedMachine: "tier_parallel:\n  tier0: 8\n", editor: fakeEditor("tier_parallel:\n  tier0: 0\n", nil), wantCode: 1, wantErr: "tier_parallel.tier0",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, loadWayForward)
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "tier_parallel:\n  tier0: 8\n", false)
			},
		},
		{
			name: "machine layer editor save the loader rejects leaves no file when there was none", module: "gate", layer: "machine",
			seedBoard: gateTemplate(), editor: fakeEditor("tier_parallel:\n  tier0: 0\n", nil), wantCode: 1, wantErr: loadWayForward,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "", true)
			},
		},
		{
			name: "machine layer editor save of a closed key is refused naming it and keeps the seeded bytes", module: "gate", layer: "machine",
			seedBoard: gateTemplate(), seedMachine: "tier_parallel:\n  tier0: 8\n", editor: fakeEditor("busy_quit_sec: 9\n", nil), wantCode: 1, wantErr: "busy_quit_sec",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "tier_parallel:\n  tier0: 8\n", false)
			},
		},
		{
			name: "machine layer editor failure aborts and keeps the seeded bytes", module: "gate", layer: "machine",
			seedBoard: gateTemplate(), seedMachine: "tier_parallel:\n  tier0: 8\n", editor: fakeEditor("", errors.New("editor failed")), wantCode: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				path := configengine.MachineFile(fx.board, "gate")
				assertJSONErrContains(t, out, "aborted: "+path+" unchanged")
				assertFile(t, path, "tier_parallel:\n  tier0: 8\n", false)
			},
		},
		{
			name: "machine layer editor save writes a machine key uncommitted", module: "gate", layer: "machine",
			seedBoard: gateTemplate(), editor: fakeEditor("slots: 1\n", nil),
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "slots: 1\n", false)
			},
		},
		{
			name: "print of the machine layer reads the seeded file", module: "gate", layer: "machine", printOnly: true,
			seedBoard: gateTemplate(), seedMachine: "tier_parallel:\n  tier0: 8\n",
			check: func(t *testing.T, fx hubFixture, out string) {
				if out != "tier_parallel:\n  tier0: 8\n" {
					t.Errorf("print output = %q; want the machine file", out)
				}
			},
		},
		{
			name: "print of an absent machine file names its path", module: "gate", layer: "machine", printOnly: true,
			seedBoard: gateTemplate(), wantCode: 1, wantErr: "not configured",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, configengine.MachineFile(fx.board, "gate"))
			},
		},
		{
			name: "machine layer of a per-worktree module with no machine key is refused naming the local layer", module: "loom", layer: "machine",
			setFlags: []string{"review.max_bounces=2"}, seedBoard: loomTemplate(), wantCode: 1, wantErr: "--layer local",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "loom"), "", true)
			},
		},
		{
			name: "machine layer of a hub-wide module with no machine key is refused naming its hub file verb", module: "slack", layer: "machine",
			setFlags: []string{"remind_after_min=5"}, wantCode: 1, wantErr: "lym config slack",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "slack"), "", true)
			},
		},
		{
			// The refusal is before layer dispatch, so the way forward must carry the layer,
			// or it would send the caller to the hub file's write.
			name: "no terminal refuses the machine layer's editor naming that layer", module: "gate", layer: "machine", noTerminal: true,
			seedBoard: gateTemplate(), wantCode: 1, wantErr: "--layer machine --set",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.MachineFile(fx.board, "gate"), "", true)
			},
		},
		{
			name: "default layer set the loader rejects ignores a machine file and names neither it nor its layer", module: "gate",
			setFlags: []string{"tier_parallel.tier0=0"}, seedBoard: gateTemplate(), seedMachine: "tier_parallel:\n  tier0: 8\n", wantCode: 1, wantErr: "tier_parallel.tier0", wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.ConfigFile(fx.board, "gate"), gateTemplate(), false)
				for _, unwanted := range []string{configengine.MachineFile(fx.board, "gate"), "--layer machine"} {
					if strings.Contains(out, unwanted) {
						t.Errorf("error output holds %q; want a hub-file refusal that names neither; got %q", unwanted, out)
					}
				}
			},
		},
		{
			name: "default layer editor save the loader rejects ignores a machine file and leaves the hub file", module: "gate",
			seedBoard: gateTemplate(), seedMachine: "tier_parallel:\n  tier0: 8\n", editor: fakeEditor("tier_parallel:\n  tier0: 0\n", nil), wantCode: 1, wantErr: "tier_parallel.tier0", wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.ConfigFile(fx.board, "gate"), gateTemplate(), false)
			},
		},
		{
			name: "default layer sets one gate and every other gate keeps the template key", module: "gate", layer: "default",
			setFlags: []string{"gates.finalize={tiers: [0, 1], scope: all}"}, seedBoard: gateTemplate(), wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				cfg, err := gateslot.LoadConfig(configengine.Dirs{Anchor: fx.worktree, Board: fx.board})
				if err != nil {
					t.Fatalf("gateslot.LoadConfig() error = %v; want the hub file read", err)
				}
				if got, want := cfg.Gates["finalize"].Tiers, []int{0, 1}; !slices.Equal(got, want) {
					t.Errorf("Gates[finalize].Tiers = %v; want %v", got, want)
				}
				if got, want := cfg.Gates["card"].Tiers, []int{0}; !slices.Equal(got, want) {
					t.Errorf("Gates[card].Tiers = %v; want the template tiers %v", got, want)
				}
			},
		},
		{
			name: "a standalone worktree's gate set writes its own gate.yaml and runs no sync", module: "gate", noBoard: true,
			setFlags: []string{"slots=6"},
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONOkContains(t, out, map[string]any{"module": "gate", "message": "edited _lym/config/gate.yaml"})
				cfg, err := gateslot.LoadConfig(configengine.Dirs{Anchor: fx.worktree})
				if err != nil || cfg.Slots != 6 {
					t.Errorf("gateslot.LoadConfig() = (%+v, %v); want the worktree's own file read with slots 6", cfg, err)
				}
			},
		},
		{
			name: "a standalone worktree's gate edit through the editor writes its own gate.yaml and runs no sync", module: "gate", noBoard: true,
			editor: fakeEditor("slots: 3\nbusy_quit_sec: 120\n", nil),
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONOkContains(t, out, map[string]any{"module": "gate", "message": "edited _lym/config/gate.yaml"})
				cfg, err := gateslot.LoadConfig(configengine.Dirs{Anchor: fx.worktree})
				if err != nil || cfg.Slots != 3 {
					t.Errorf("gateslot.LoadConfig() = (%+v, %v); want the worktree's own file read with slots 3", cfg, err)
				}
			},
		},
		{
			name: "a standalone worktree's lens_set list picks each layer it names for its own load", module: "lenses", noBoard: true,
			setFlags: []string{"lens_set=[csharp, python]"},
			check: func(t *testing.T, fx hubFixture, out string) {
				got, err := lenses.Load(configengine.Dirs{Anchor: fx.worktree})
				if err != nil {
					t.Fatalf("lenses.Load() error = %v; want the worktree file read", err)
				}
				scratch := t.TempDir()
				seedModuleConfig(t, scratch, "lenses", "lens_set:\n  - csharp\n  - python\n")
				want, err := lenses.Load(configengine.Dirs{Anchor: scratch})
				if err != nil {
					t.Fatalf("lenses.Load(lens_set: csharp and python) error = %v", err)
				}
				neutral, err := lenses.Load(configengine.Dirs{Anchor: t.TempDir()})
				if err != nil {
					t.Fatalf("lenses.Load(no lenses.yaml) error = %v", err)
				}
				for _, name := range []string{"error-handling", "test-gaps", "performance", "api-design", "concurrency"} {
					if got.Lenses[name] != want.Lenses[name] {
						t.Errorf("lens %q = %q; want the csharp and python layers' %q", name, got.Lenses[name], want.Lenses[name])
					}
					if got.Lenses[name] == neutral.Lenses[name] {
						t.Errorf("lens %q equals the neutral base's prose; want the layers applied", name)
					}
				}
			},
		},
		{
			name: "a hub worktree's lens_set is refused toward the default layer", module: "lenses",
			setFlags: []string{"lens_set=csharp"}, wantCode: 1, wantErr: "--layer default",
			check: func(t *testing.T, fx hubFixture, out string) {
				for _, unwanted := range []string{"way forward: --set the key", "delete the lens_set line"} {
					if strings.Contains(out, unwanted) {
						t.Errorf("error holds %q; want only the default-layer way forward: %s", unwanted, out)
					}
				}
				assertFile(t, configengine.ConfigFile(fx.worktree, "lenses"), "", true)
			},
		},
		{
			name: "default layer refuses an unknown lens_set naming the shipped layers and leaves the board file as it was", module: "lenses", layer: "default",
			setFlags: []string{"lens_set=xyz"}, seedBoard: lensesTemplate(), wantCode: 1, wantErr: "names no shipped layer", wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertJSONErrContains(t, out, "csharp, go, python")
				assertFile(t, configengine.ConfigFile(fx.board, "lenses"), lensesTemplate(), false)
			},
		},
		{
			name: "no terminal still sets", module: "loom", noTerminal: true,
			setFlags: []string{"friction.timeout_min=60"}, wantSyncs: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				data, err := os.ReadFile(configengine.ConfigFile(fx.worktree, "loom"))
				if err != nil || string(data) != "friction:\n    timeout_min: 60\n" {
					t.Errorf("worktree loom.yaml = %q, %v; want the value written", data, err)
				}
			},
		},
		{
			name: "default layer takes a new model alias set key by key", module: "models", layer: "default",
			setFlags:  []string{"opus48.engine=claude", "opus48.model=claude-opus-4-8", "opus48.defaults.version=4.8"},
			seedBoard: "mine:\n    engine: claude\n    model: opus # pinned\n", wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.ConfigFile(fx.board, "models"), "mine:\n    engine: claude\n    model: opus # pinned\n"+
					"opus48:\n    engine: claude\n    model: claude-opus-4-8\n    defaults:\n        version: \"4.8\"\n", false)
			},
		},
		{
			name: "default layer refuses a half-written model alias and leaves the board file as it was", module: "models", layer: "default",
			setFlags: []string{"opus48.engine=claude"}, seedBoard: "mine: {engine: claude, model: opus}\n", wantCode: 1, wantErr: `alias "opus48" has no model`, wantCommits: 1,
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.ConfigFile(fx.board, "models"), "mine: {engine: claude, model: opus}\n", false)
			},
		},
		{
			name: "a local key inside a model alias of the board file keeps the alias's other keys", module: "models", layer: "local",
			setFlags: []string{"mine.defaults.effort=high"}, seedBoard: "mine:\n    engine: claude\n    model: older\n",
			check: func(t *testing.T, fx hubFixture, out string) {
				assertFile(t, configengine.LocalFile(fx.worktree, "models"), "mine:\n    engine: claude\n    model: older\n    defaults:\n        effort: high\n", false)
			},
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			fx := newHubFixture(t)
			if row.noBoard {
				if err := os.RemoveAll(fx.board); err != nil {
					t.Fatalf("remove the board dir: %v", err)
				}
			}
			if row.prime {
				// A `.git` directory marks the main worktree.
				// HEAD, objects and refs make it a repository whose worktrees can be listed.
				gitDir := filepath.Join(fx.layout.WorktreePath(), ".git")
				for _, dir := range []string{"objects", "refs"} {
					if err := os.MkdirAll(filepath.Join(gitDir, dir), 0o755); err != nil {
						t.Fatalf("mark the worktree as the prime: %v", err)
					}
				}
				if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
					t.Fatalf("mark the worktree as the prime: %v", err)
				}
			}
			if row.seedBoard != "" {
				seedModuleConfig(t, fx.board, row.module, row.seedBoard)
			}
			if row.seedLoomBoard != "" {
				seedModuleConfig(t, fx.board, "loom", row.seedLoomBoard)
			}
			if row.seedLocal != "" {
				if err := os.MkdirAll(filepath.Dir(configengine.LocalFile(fx.worktree, row.module)), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(configengine.LocalFile(fx.worktree, row.module), []byte(row.seedLocal), 0o644); err != nil {
					t.Fatalf("write local file: %v", err)
				}
			}
			if row.seedMachine != "" {
				if err := os.MkdirAll(filepath.Dir(configengine.MachineFile(fx.board, row.module)), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(configengine.MachineFile(fx.board, row.module), []byte(row.seedMachine), 0o644); err != nil {
					t.Fatalf("write machine file: %v", err)
				}
			}
			var guard func(string) (string, error)
			if row.guard != nil {
				guard = row.guard(fx)
			}
			editor := row.editor
			if editor == nil {
				editor = makeNeverCalledEditor(t)
			}
			commit := &fakeHubCommit{}
			syncs := 0
			sync := func(io.Writer) int { syncs++; return 0 }
			var out bytes.Buffer

			code := dispatch(fx.layout, &out, []string{row.module}, editor, sync, commit.commitFunc(), row.printOnly, row.setFlags, nil, row.layer, guard, !row.noTerminal, "")

			if code != row.wantCode {
				t.Errorf("dispatch = %d; want %d; output: %q", code, row.wantCode, out.String())
			}
			if row.wantErr != "" {
				assertJSONErrContains(t, out.String(), row.wantErr)
			}
			if commit.calls != row.wantCommits {
				t.Errorf("hub commit ran %d times; want %d", commit.calls, row.wantCommits)
			}
			if syncs != row.wantSyncs {
				t.Errorf("fabric sync ran %d times; want %d", syncs, row.wantSyncs)
			}
			if row.check != nil {
				row.check(t, fx, out.String())
			}
		})
	}
}

func TestPrintResolved(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	loomTemplate, _ := configreg.Template("loom")

	t.Run("annotates each unit with its layer", func(t *testing.T) {
		t.Parallel()
		fx := newHubFixture(t)
		seedModuleConfig(t, fx.board, "loom", loomTemplate())
		seedModuleConfig(t, fx.worktree, "loom", "review:\n  max_bounces: 2\n")
		localFile := configengine.LocalFile(fx.worktree, "loom")
		if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
			t.Fatalf("mkdir local dir: %v", err)
		}
		if err := os.WriteFile(localFile, []byte("friction: {timeout_min: 7}\n"), 0o644); err != nil {
			t.Fatalf("write local file: %v", err)
		}

		var out bytes.Buffer
		if code := printResolved(configDirs{worktree: fx.worktree, board: fx.board}, &out, "loom"); code != 0 {
			t.Fatalf("printResolved = %d; output: %s", code, out.String())
		}
		for _, want := range []string{"max_bounces: 2 # worktree", "timeout_min: 7 # local", "step_idle_timeout_min:"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("output missing %q; output:\n%s", want, out.String())
			}
		}
		if !strings.Contains(out.String(), "# default") {
			t.Errorf("output holds no default-layer unit; output:\n%s", out.String())
		}

		tapestryTemplate, _ := configreg.Template("arras")
		seedModuleConfig(t, fx.board, "arras", tapestryTemplate())
		out.Reset()
		if code := printResolved(configDirs{worktree: fx.worktree, board: fx.board}, &out, "arras"); code != 0 {
			t.Fatalf("printResolved(arras) = %d; output: %s", code, out.String())
		}
		if !strings.Contains(out.String(), "chair_timeout_min:") {
			t.Errorf("arras listing missing parts.chair_timeout_min; output:\n%s", out.String())
		}
	})

	failures := []struct {
		name    string
		module  string
		wantErr string
	}{
		{name: "unknown module", module: "bogus", wantErr: "unknown config module"},
		{name: "absent base layer", module: "loom", wantErr: "not found"},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newHubFixture(t)
			var out bytes.Buffer
			if code := printResolved(configDirs{worktree: fx.worktree, board: fx.board}, &out, tt.module); code != 1 {
				t.Fatalf("printResolved = %d; want 1; output: %s", code, out.String())
			}
			assertJSONErrContains(t, out.String(), tt.wantErr)
		})
	}

	refusals := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "beside --set", args: []string{"loom", "--resolved", "--set", "review.max_bounces=2"}, wantErr: "--resolved and --set are mutually exclusive"},
		{name: "beside --unset", args: []string{"loom", "--resolved", "--unset", "review.max_bounces"}, wantErr: "--resolved and --unset are mutually exclusive"},
		{name: "beside --print", args: []string{"loom", "--resolved", "--print"}, wantErr: "--resolved and --print are mutually exclusive"},
		{name: "beside --layer", args: []string{"loom", "--resolved", "--layer", "local"}, wantErr: "--resolved and --layer are mutually exclusive"},
		{name: "without a module", args: []string{"--resolved"}, wantErr: "module required with --resolved"},
	}
	for _, tt := range refusals {
		t.Run("refused "+tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if code := clihelp.Execute(Command(), &out, tt.args); code != 1 {
				t.Fatalf("Execute(%v) = %d; want 1; output: %s", tt.args, code, out.String())
			}
			assertJSONErrContains(t, out.String(), tt.wantErr)
		})
	}
}

func TestRestoreBoardConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	board := t.TempDir()
	changed := configengine.ConfigFile(board, "changed")
	untouched := configengine.ConfigFile(board, "untouched")
	removed := configengine.ConfigFile(board, "removed")
	// A registry module's file, which the snapshot records as absent.
	created := configengine.ConfigFile(board, "loom")
	for path, content := range map[string]string{changed: "a: 1\n", untouched: "b: 1\n", removed: "c: 1\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create the config dir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("seed %s: %v", path, err)
		}
	}

	prior, err := snapshotBoardConfig(board)
	if err != nil {
		t.Fatalf("snapshotBoardConfig() = %v; want nil", err)
	}
	if err := os.WriteFile(changed, []byte("a: 2\n"), 0o644); err != nil {
		t.Fatalf("change %s: %v", changed, err)
	}
	if err := os.Remove(removed); err != nil {
		t.Fatalf("remove %s: %v", removed, err)
	}
	if err := os.WriteFile(created, []byte("d: 1\n"), 0o644); err != nil {
		t.Fatalf("create %s: %v", created, err)
	}

	cause := errors.New("apply failed")
	if got := restoreBoardConfig(prior, cause); got != cause {
		t.Errorf("restoreBoardConfig() = %v; want the cause alone", got)
	}
	for path, want := range map[string]string{changed: "a: 1\n", untouched: "b: 1\n", removed: "c: 1\n"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v after the restore; want %q", path, got, err, want)
		}
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Errorf("%s exists after the restore; stat err = %v; want it removed", created, err)
	}
}
