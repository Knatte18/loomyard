// main_test.go — the wiring tests of the lym cobra root (main.go), driven without a real git repository.
//
// The rows cover module routing from an uninitialized repo and the root pre-run:
// what it mints, logs and installs, and what it reads off the hidden flags and command paths.
// They also cover the tenter mount, the exit-code and error-envelope contract, the --json help schema and the shortcuts.
// The tests that seed a real git repo by running `git init` live in main_integration_test.go.
// That placement follows the Test Tier Purity Invariant.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shortcutcli"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRootWiring covers the root's wiring over its command tree, one row per behaviour.
// The rows set environment variables and change the working directory.
// They also swap the global logger and rewrite the package-global flag state of newRoot.
// Neither the test nor its rows therefore run in parallel.
//
//testtiming:keep pins the root hook's suppressed trace id and sink under test, exit 0 with no envelope on help paths, the unknown-command envelope on stdout alone, a handler failure's whole envelope, the JSON help schema fields, the shortcut rows against the root, and no Info or Warn log ahead of seedStencils
func TestRootWiring(t *testing.T) {
	tiergate.Require(t, 0)
	rows := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"dispatch from an uninitialized repo fails", checkUninitializedRepoDispatch},
		{"root hook mints nothing under test", checkRootHookSuppressed},
		{"root hook keeps the init log level", checkRootHookKeepsLevel},
		{"root hook reads the pause slug", checkPauseSlugOverride},
		{"root hook reads the detached child", checkDetachedChild},
		{"only a run's own verbs are marked", checkRunCommandMarks},
		{"tenter mounts under lym's name", checkTenterMount},
		{"help paths exit zero", checkHelpPaths},
		{"unknown command envelope", checkUnknownCommand},
		{"handler failure envelope", checkHandlerFailure},
		{"json help schema", checkJSONHelpSchema},
		{"commands with their own json flag", checkOwnJSONFlags},
		{"shortcut file and listing", checkShortcuts},
		{"pre-run logs nothing before seeding stencils", checkNoLoggingAheadOfSeedStencils},
		{"pre-run installs the seams", checkPreRunSeams},
	}
	for _, row := range rows {
		t.Run(row.name, row.check)
	}
}

// checkUninitializedRepoDispatch asserts modules that need a lym tree exit 1 from a directory with no _lym/.
func checkUninitializedRepoDispatch(t *testing.T) {
	for _, args := range [][]string{{"ide", "spawn", "test"}, {"config", "--print"}} {
		t.Run(args[0], func(t *testing.T) {
			t.Chdir(t.TempDir())

			var out bytes.Buffer
			code := run(args, &out, &out)
			if code != 1 {
				t.Fatalf("expected exit 1 for %v in uninitialized repo, got %d; output: %s", args, code, out.String())
			}
			if !strings.Contains(out.String(), `"ok":false`) {
				t.Fatalf("expected error JSON on out, got %q", out.String())
			}
		})
	}
}

// checkRootHookSuppressed asserts the root hook mints no trace id and opens no durable sink under testing.Testing().
func checkRootHookSuppressed(t *testing.T) {
	t.Setenv("LYM_TRACE_ID", "")
	before := os.Getenv("LYM_TRACE_ID")

	sinkDir := t.TempDir()
	logger.SetDurableSinkDir(sinkDir)
	t.Cleanup(func() { logger.SetDurableSinkDir("") })

	root := newRoot()
	root.SetContext(t.Context())
	if root.PersistentPreRunE == nil {
		t.Fatal("newRoot() root command has no PersistentPreRunE")
	}
	if err := root.PersistentPreRunE(root, nil); err != nil {
		t.Fatalf("PersistentPreRunE(root, nil) returned error: %v", err)
	}

	if after := os.Getenv("LYM_TRACE_ID"); after != before {
		t.Errorf("LYM_TRACE_ID = %q after running the root hook under testing.Testing(); want unchanged %q", after, before)
	}

	entries, err := os.ReadDir(sinkDir)
	if err != nil {
		t.Fatalf("ReadDir(%q) after root hook: %v", sinkDir, err)
	}
	if len(entries) != 0 {
		t.Errorf("durable sink dir has %d entries after root hook under testing.Testing(); want 0 — the sink must never open", len(entries))
	}

	if !testing.Testing() {
		t.Fatalf("testing.Testing() = false inside a test binary; the root hook's suppression wiring relies on it being true here")
	}
}

// checkRootHookKeepsLevel asserts a run with no -v leaves the logger level unchanged, so a Debug record reaches stderr.
// SetVerbosity(2) stands in for LYM_LOG_LEVEL=debug, which the logger reads only at package init.
func checkRootHookKeepsLevel(t *testing.T) {
	buf := logcapture.Capture(t)
	logger.SetVerbosity(2)

	root := newRoot()
	root.SetContext(t.Context())
	if err := root.PersistentPreRunE(root, nil); err != nil {
		t.Fatalf("PersistentPreRunE(root, nil) returned error: %v", err)
	}
	logger.Debug("debug after the root hook")

	if !strings.Contains(buf.String(), "debug after the root hook") {
		t.Errorf("stderr output = %q after the root hook with no -v; want the Debug record", buf.String())
	}
}

// checkPauseSlugOverride asserts the pause slug the root hook hands the network gate:
// a set flag's value, empty included, and nil for an unset or undeclared flag.
func checkPauseSlugOverride(t *testing.T) {
	tests := []struct {
		name     string
		declared bool
		args     []string
		want     *string
	}{
		{"SetToSlug", true, []string{"--pause-slug", "child"}, ptr("child")},
		{"SetToEmpty", true, []string{"--pause-slug="}, ptr("")},
		{"DeclaredButUnset", true, nil, nil},
		{"NotDeclared", false, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: "push"}
			if tt.declared {
				cmd.Flags().String(fabriclayout.PauseSlugFlag, "", "")
			}
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatalf("ParseFlags(%q): %v", tt.args, err)
			}
			got := pauseSlugOverride(cmd)
			switch {
			case got == nil && tt.want == nil:
			case got == nil || tt.want == nil:
				t.Errorf("pauseSlugOverride = %v; want %v", got, tt.want)
			case *got != *tt.want:
				t.Errorf("pauseSlugOverride = %q; want %q", *got, *tt.want)
			}
		})
	}
}

// checkDetachedChild asserts the gate behaviour the root hook reads off the hidden flags:
// a set pause-slug or deferrable flag defers;
// a set deferrable flag also holds the hub scope;
// a set parent-locked flag is read beside a pause slug.
func checkDetachedChild(t *testing.T) {
	tests := []struct {
		name     string
		declared []string
		args     []string
		want     tendercli.DetachedChild
	}{
		{"PauseSlugSet", []string{fabriclayout.PauseSlugFlag}, []string{"--pause-slug", "child"}, tendercli.DetachedChild{Deferrable: true}},
		{"DeferrableSet", []string{boardengine.DeferrableSyncFlag}, []string{"--deferrable"}, tendercli.DetachedChild{Deferrable: true, HubScope: true}},
		{"BoardPusherSet", []string{fabriclayout.PusherBoardFlag}, []string{"--board"}, tendercli.DetachedChild{Deferrable: true, HubScope: true}},
		{"ParentLockedBesidePauseSlug", []string{fabriclayout.PauseSlugFlag, fabriclayout.ParentLockedFlag}, []string{"--pause-slug=child", "--parent-locked"}, tendercli.DetachedChild{Deferrable: true, ParentLocked: true}},
		{"DeclaredButUnset", []string{fabriclayout.PauseSlugFlag, boardengine.DeferrableSyncFlag, fabriclayout.ParentLockedFlag}, nil, tendercli.DetachedChild{}},
		{"NotDeclared", nil, nil, tendercli.DetachedChild{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: "push"}
			for _, name := range tt.declared {
				if name == fabriclayout.PauseSlugFlag {
					cmd.Flags().String(name, "", "")
				} else {
					cmd.Flags().Bool(name, false, "")
				}
			}
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatalf("ParseFlags(%q): %v", tt.args, err)
			}
			if got := detachedChild(cmd); got != tt.want {
				t.Errorf("detachedChild = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// checkRunCommandMarks pins which commands the root marks as a run's own process, which a pause holds.
// The operator verbs a pause must not hold read false, among them the three steps of the lym s shortcut.
func checkRunCommandMarks(t *testing.T) {
	root := newRoot()
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"board", "get"}, false},
		{[]string{"board", "list"}, false},
		{[]string{"machine", "name"}, false},
		{[]string{"selfreport", "create"}, false},
		{[]string{"adopt"}, false},
		{[]string{"beam", "start"}, false},
		{[]string{"reed", "attach"}, false},
		{[]string{"batten", "run"}, true},
		{[]string{"batten", "step"}, true},
		{[]string{"loom", "run"}, true},
		{[]string{"shed", "run"}, true},
		{[]string{"beam", "dobby"}, true},
	}
	for _, tt := range tests {
		path := "lym " + strings.Join(tt.args, " ")
		cmd, _, err := root.Find(tt.args)
		if err != nil || cmd.CommandPath() != path {
			t.Fatalf("Find(%q) = %v, %v; want the command %q", tt.args, cmd, err, path)
		}
		if got := runCommand(cmd); got != tt.want {
			t.Errorf("runCommand(%s) = %v; want %v", path, got, tt.want)
		}
	}
}

// checkTenterMount pins that `lym tenter` runs tenter's own command, mounted under lym's name.
// tenter opens its lines with that command path, which a check start reads,
// and the processes it starts of this binary reach it again through it.
// A run that names no program is a usage error, so the command starts nothing.
func checkTenterMount(t *testing.T) {
	var stderr bytes.Buffer
	status := runTenter([]string{"tenter", "run"}, &stderr)
	want := "lym tenter: no program given; usage: lym tenter run [--set <name>=<value>]... [--label <text>] [--] [<program> [<args>]]\n"
	if status != 125 || stderr.String() != want {
		t.Errorf("runTenter(tenter run) = %d, stderr %q; want 125, %q", status, stderr.String(), want)
	}
}

// checkHelpPaths asserts help paths exit 0 and never emit a JSON error envelope,
// and that each help listing names the modules or text it must carry.
func checkHelpPaths(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// wantInOutput is a substring the help output must carry; empty asserts only non-empty output.
		wantInOutput string
	}{
		{"bare lym", nil, "board"},
		{"lym board (no subcommand)", []string{"board"}, ""},
		{"lym --help", []string{"--help"}, ""},
		{"bare lym help names the modules", []string{"help"}, "board"},
		{"lym help board names a board verb", []string{"help", "board"}, "upsert"},
		{"lym config --help lists the reconcile verb", []string{"config", "--help"}, "reconcile"},
		{"lym beam start --help names the beam's start", []string{"beam", "start", "--help"}, "start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			code := run(tt.args, &out, &out)
			if code != 0 {
				t.Errorf("run(%v) = %d; want 0. output:\n%s", tt.args, code, out.String())
			}

			got := out.String()
			if got == "" {
				t.Errorf("run(%v) printed no help output", tt.args)
			}
			if !strings.Contains(got, tt.wantInOutput) {
				t.Errorf("help output of %v does not name %q; got:\n%s", tt.args, tt.wantInOutput, got)
			}
			if strings.Contains(got, `"ok":false`) {
				t.Errorf("help path %v emitted error envelope; output:\n%s", tt.args, got)
			}
		})
	}
}

// checkUnknownCommand asserts that unknown modules, including "update", exit 1 with "unknown command" in the envelope.
// So does a positional word on reed attach, which would otherwise hand the terminal to tmux.
// Each row runs outside any repository, so an attach that accepts the word still reaches no session.
func checkUnknownCommand(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"bare unknown module", []string{"bogus"}},
		{"unknown module with a verb", []string{"bogus", "list"}},
		{"update was folded into config reconcile", []string{"update"}},
		{"reed attach takes no positional word", []string{"reed", "attach", "--", "--help"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var out bytes.Buffer
			code := run(tt.args, &out, &out)
			if code != 1 {
				t.Fatalf("run(%v) = %d; want 1. output:\n%s", tt.args, code, out.String())
			}

			envelope.RequireErr(t, out.String(), "unknown command")
		})
	}

	t.Run("envelope goes to stdout alone", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"bogus"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("run([bogus]) = %d; want 1. stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
		}

		envelope.RequireErr(t, stdout.String(), "unknown command")
		if strings.Contains(stderr.String(), `"ok":false`) {
			t.Errorf("run([bogus]) wrote the JSON error envelope to stderr; want it on stdout alone. stderr:\n%s", stderr.String())
		}
	})
}

// setupBoardConfig creates a minimal board.yaml in a temp directory and changes cwd.
func setupBoardConfig(t *testing.T) {
	t.Helper()
	cwd := t.TempDir()

	lymDir := filepath.Join(cwd, lymdirs.LymDirName)
	if err := os.MkdirAll(lymDir, 0o755); err != nil {
		t.Fatalf("setupBoardConfig: MkdirAll _lym: %v", err)
	}
	configDir := configengine.ConfigDir(cwd)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("setupBoardConfig: MkdirAll _lym/config: %v", err)
	}
	configPath := configengine.ConfigFile(cwd, "board")
	boardConfig := "path: board\nreadme: Home.md\ndesign_prefix: proposal-\n"
	if err := os.WriteFile(configPath, []byte(boardConfig), 0o644); err != nil {
		t.Fatalf("setupBoardConfig: write board.yaml: %v", err)
	}
	t.Chdir(cwd)
}

// checkHandlerFailure asserts a handler failure exits 1 with a JSON {"ok":false} envelope that decodes whole.
func checkHandlerFailure(t *testing.T) {
	t.Setenv("BOARD_SKIP_GIT", "1")
	setupBoardConfig(t)

	var out bytes.Buffer
	code := run([]string{"board", "upsert"}, &out, &out)
	if code != 1 {
		t.Fatalf("run([board upsert]) = %d; want 1. output:\n%s", code, out.String())
	}

	got := out.String()
	if !strings.Contains(got, `"ok":false`) {
		t.Fatalf("expected JSON error envelope; got:\n%s", got)
	}

	envelope.Decode(t, got)
}

// helpJSON is one command's --json help output, decoded.
// It holds the command's name, short and long help, subcommands, and flags.
type helpJSON struct {
	Name     string         `json:"name"`
	Short    string         `json:"short"`
	Long     string         `json:"long"`
	Commands []helpJSONCmd  `json:"commands"`
	Flags    []helpJSONFlag `json:"flags"`
}

type helpJSONCmd struct {
	Name  string `json:"name"`
	Short string `json:"short"`
	Usage string `json:"usage"`
}

type helpJSONFlag struct {
	Name      string `json:"name"`
	Shorthand string `json:"shorthand"`
	Usage     string `json:"usage"`
	Default   string `json:"default"`
	Type      string `json:"type"`
}

// decodeHelpJSON decodes the --json help output in buf and fails the test when it is not valid JSON.
func decodeHelpJSON(t *testing.T, buf *bytes.Buffer) helpJSON {
	t.Helper()
	var h helpJSON
	if err := json.Unmarshal(buf.Bytes(), &h); err != nil {
		t.Fatalf("output is not valid JSON: %v\nraw output:\n%s", err, buf.String())
	}
	return h
}

func flagNames(flags []helpJSONFlag) map[string]bool {
	names := make(map[string]bool, len(flags))
	for _, f := range flags {
		names[f.Name] = true
	}
	return names
}

func commandNames(cmds []helpJSONCmd) map[string]bool {
	names := make(map[string]bool, len(cmds))
	for _, c := range cmds {
		names[c.Name] = true
	}
	return names
}

// checkJSONHelpSchema asserts that "--json" help exits 0 and prints valid JSON with the expected schema fields.
// Hidden and meta flags must be absent from the flags.
// The cases cover the root, a verb module, a module with one verb and a leaf verb, with or without --help.
func checkJSONHelpSchema(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// wantNameContains is a substring of the JSON name; empty asserts only a non-empty name.
		wantNameContains string
		wantCommands     []string
		// wantNoCommands asserts a leaf: the commands array is empty.
		wantNoCommands bool
		wantFlags      []string
		absentFlags    []string
	}{
		{
			name:         "root lists every module",
			args:         []string{"--json"},
			wantCommands: []string{"board", "config", "help", "ide", "reed", "selfreport"},
			absentFlags:  []string{"--json", "--help"},
		},
		{
			name:         "help lists its index child",
			args:         []string{"help", "--help", "--json"},
			wantCommands: []string{"index"},
		},
		{
			name:             "verb module names its subcommands and hides --board-path",
			args:             []string{"board", "--json"},
			wantNameContains: "board",
			wantCommands:     []string{"upsert", "list", "remove", "sync"},
			absentFlags:      []string{"--board-path"},
		},
		{
			name:         "selfreport names its subcommand",
			args:         []string{"selfreport", "--json"},
			wantCommands: []string{"create"},
		},
		{
			name:           "leaf verb lists its flags and no commands",
			args:           []string{"selfreport", "create", "--help", "--json"},
			wantNoCommands: true,
			wantFlags:      []string{"--body", "--label"},
			absentFlags:    []string{"--json", "--help"},
		},
		{
			// selfreport create would refuse its missing title and exit non-zero if it ran.
			name:           "leaf verb under --json alone prints its help and never runs",
			args:           []string{"selfreport", "create", "--json"},
			wantNoCommands: true,
			wantFlags:      []string{"--body", "--label"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			code := run(tt.args, &out, &out)
			if code != 0 {
				t.Fatalf("run(%v) = %d; want 0. output:\n%s", tt.args, code, out.String())
			}

			h := decodeHelpJSON(t, &out)

			if h.Short == "" {
				t.Errorf("%v JSON: short is empty", tt.args)
			}
			if tt.wantNameContains == "" && h.Name == "" {
				t.Errorf("%v JSON: name is empty", tt.args)
			}
			if !strings.Contains(h.Name, tt.wantNameContains) {
				t.Errorf("%v JSON name %q does not contain %q", tt.args, h.Name, tt.wantNameContains)
			}

			cmds := commandNames(h.Commands)
			for _, want := range tt.wantCommands {
				if !cmds[want] {
					t.Errorf("%v JSON commands missing %q; commands: %v", tt.args, want, h.Commands)
				}
			}
			if tt.wantNoCommands && len(h.Commands) != 0 {
				t.Errorf("%v JSON commands: want empty, got %v", tt.args, h.Commands)
			}

			flags := flagNames(h.Flags)
			for _, want := range tt.wantFlags {
				if !flags[want] {
					t.Errorf("%v JSON flags missing %q; flags: %v", tt.args, want, h.Flags)
				}
			}
			for _, absent := range tt.absentFlags {
				if flags[absent] {
					t.Errorf("%v JSON flags must not include %q", tt.args, absent)
				}
			}
		})
	}
}

// checkOwnJSONFlags pins the commands below the root that declare their own `--json`, local or persistent on a group.
// Such a command shadows the global `--json`, which elsewhere raises help before the command runs.
// A trailing `--json` is read as a help form of a `lym` segment; that does not hold for these commands,
// so a new entry is a reviewed change against that rule.
// The pinned verbs are the generic shed `status` verb under each recipe mount, which only reads.
func checkOwnJSONFlags(t *testing.T) {
	root := newRoot()
	var got []string
	walkCommands(root, func(cmd *cobra.Command) {
		if cmd != root && cmd.LocalFlags().Lookup("json") != nil {
			got = append(got, strings.TrimPrefix(cmd.CommandPath(), root.Name()+" "))
		}
	})
	sort.Strings(got)

	want := []string{"batten status", "loom status", "shed status"}
	if !slices.Equal(got, want) {
		t.Errorf("commands declaring their own --json = %q; want %q", got, want)
	}
}

// shortcutProblems returns one problem per defect of shortcuts against root.
// A name must not equal a root command outside the shortcut group, and no name may repeat.
// An argv must be non-empty.
// It must resolve, through root.Find, to an invocable command that is neither the root nor a shortcut.
// An argv that resolves to `reed attach` must be the shortcut's last.
// Attach replaces the process on Unix, so nothing may run after it.
func shortcutProblems(root *cobra.Command, shortcuts []shortcutcli.Shortcut) []string {
	var problems []string
	seen := map[string]bool{}
	for _, shortcut := range shortcuts {
		for _, child := range root.Commands() {
			if child.GroupID != shortcutcli.GroupID && child.Name() == shortcut.Name {
				problems = append(problems, fmt.Sprintf("shortcut %q is also a root command", shortcut.Name))
			}
		}
		if seen[shortcut.Name] {
			problems = append(problems, fmt.Sprintf("shortcut %q is declared twice", shortcut.Name))
		}
		seen[shortcut.Name] = true

		for position, argv := range shortcut.Argvs {
			if len(argv) == 0 {
				problems = append(problems, fmt.Sprintf("shortcut %q has an empty argv", shortcut.Name))
				continue
			}
			target, _, err := root.Find(argv)
			switch {
			case err != nil:
				problems = append(problems, fmt.Sprintf("shortcut %q argv %v does not resolve: %v", shortcut.Name, argv, err))
			case target == root:
				problems = append(problems, fmt.Sprintf("shortcut %q argv %v resolves to the root", shortcut.Name, argv))
			case !target.Runnable() || !clihelp.Invocable(target):
				problems = append(problems, fmt.Sprintf("shortcut %q argv %v resolves to %q, which is not an invocable command", shortcut.Name, argv, target.CommandPath()))
			case target.GroupID == shortcutcli.GroupID:
				problems = append(problems, fmt.Sprintf("shortcut %q argv %v resolves to the shortcut %q", shortcut.Name, argv, target.CommandPath()))
			}
			if err == nil && target.CommandPath() == "lym reed attach" && position < len(shortcut.Argvs)-1 {
				problems = append(problems, fmt.Sprintf("shortcut %q runs %v after reed attach, which never returns", shortcut.Name, shortcut.Argvs[position+1:]))
			}
		}
	}
	return problems
}

// checkShortcuts checks the embedded shortcut file against the real root.
// It also pins how the mounted shortcuts are listed in help and in the command index.
func checkShortcuts(t *testing.T) {
	root := newRoot()
	shortcuts, err := shortcutcli.Load()
	if err != nil {
		t.Fatalf("shortcutcli.Load() = %v", err)
	}
	if problems := shortcutProblems(root, shortcuts); len(problems) > 0 {
		t.Errorf("the shortcut file has problems against the root: %s", strings.Join(problems, "; "))
	}

	var mounted, declared []string
	for _, child := range root.Commands() {
		if child.GroupID == shortcutcli.GroupID {
			mounted = append(mounted, child.Name())
		}
	}
	for _, shortcut := range shortcuts {
		declared = append(declared, shortcut.Name)
	}
	slices.Sort(mounted)
	slices.Sort(declared)
	if !slices.Equal(mounted, declared) {
		t.Errorf("root children in group %q = %v, want the file's shortcuts %v", shortcutcli.GroupID, mounted, declared)
	}

	synthetic := []struct {
		name      string
		shortcuts []shortcutcli.Shortcut
		want      string
	}{
		{"a name equal to a module", []shortcutcli.Shortcut{{Name: "reed", Argvs: [][]string{{"reed", "attach"}}}}, "is also a root command"},
		{"a name used twice", []shortcutcli.Shortcut{{Name: "go-to", Argvs: [][]string{{"reed", "attach"}}}, {Name: "go-to", Argvs: [][]string{{"reed", "attach"}}}}, "is declared twice"},
		{"an empty argv", []shortcutcli.Shortcut{{Name: "go-to", Argvs: [][]string{{}}}}, "has an empty argv"},
		{"a bare group", []shortcutcli.Shortcut{{Name: "go-to", Argvs: [][]string{{"reed"}}}}, "not an invocable command"},
		{"an unknown command", []shortcutcli.Shortcut{{Name: "go-to", Argvs: [][]string{{"nosuch", "verb"}}}}, "does not resolve"},
		{"a flag alone", []shortcutcli.Shortcut{{Name: "go-to", Argvs: [][]string{{"--verbose"}}}}, "resolves to the root"},
		{"another shortcut", []shortcutcli.Shortcut{{Name: "go-to", Argvs: [][]string{{"s"}}}}, "resolves to the shortcut"},
		{"an argv after reed attach", []shortcutcli.Shortcut{{Name: "go-to", Argvs: [][]string{{"reed", "attach"}, {"beam", "start"}}}}, "after reed attach, which never returns"},
	}
	for _, tt := range synthetic {
		t.Run(tt.name, func(t *testing.T) {
			problems := shortcutProblems(root, tt.shortcuts)
			if !slices.ContainsFunc(problems, func(problem string) bool { return strings.Contains(problem, tt.want) }) {
				t.Errorf("shortcutProblems = %q, want a problem containing %q", problems, tt.want)
			}
		})
	}

	var help strings.Builder
	if code := run([]string{"--help"}, &help, &help); code != 0 {
		t.Fatalf("run(--help) = %d, output:\n%s", code, help.String())
	}
	heading, attach, start, additional := strings.Index(help.String(), "Shortcuts:"), strings.Index(help.String(), "\n  a "), strings.Index(help.String(), "\n  s "), strings.Index(help.String(), "Additional Commands:")
	if heading < 0 || attach < heading || start < attach || additional < start {
		t.Errorf("lym --help lacks the Shortcuts: heading with a and s before Additional Commands:\n%s", help.String())
	}

	var index strings.Builder
	if code := run([]string{"help", "index"}, &index, &index); code != 0 {
		t.Fatalf("run(help index) = %d, output:\n%s", code, index.String())
	}
	for _, line := range []string{
		"- `s [<args>...]`: shortcut: lym adopt --here --no-orch, then lym beam start, then lym reed attach",
		"- `a [<args>...]`: shortcut: lym reed attach",
		"- `p [<args>...]`: shortcut: lym tender pause",
		"- `r [<args>...]`: shortcut: lym tender resume",
	} {
		if !strings.Contains(index.String(), line) {
			t.Errorf("the operator index lacks the line %q:\n%s", line, index.String())
		}
	}
}

// parseRootPreRun parses cmd/lym/main.go and returns the function literal of root's PersistentPreRunE.
func parseRootPreRun(t *testing.T) *ast.FuncLit {
	t.Helper()
	mainGoPath := filepath.Join(scankit.Root(t), "cmd", "lym", "main.go")
	astFile, err := parser.ParseFile(token.NewFileSet(), mainGoPath, nil, 0)
	if err != nil {
		t.Fatalf("failed to parse %s: %v", mainGoPath, err)
	}
	preRun := findPersistentPreRunELit(astFile)
	if preRun == nil {
		t.Fatal("root's PersistentPreRunE function literal not found in cmd/lym/main.go's newRoot -- this guard's own target moved or was renamed")
	}
	return preRun
}

// checkNoLoggingAheadOfSeedStencils guards the statements ahead of seedStencils(cmd) in root's PersistentPreRunE.
// It fails if one of them calls logger.Info or logger.Warn.
// The durable trace sink arms on the first Info-or-above record in the process.
// A module's own pre-run, which runs after root's, can redirect the sink only while it is unarmed.
// Debug sits below the arming threshold.
// The check reads the source because seedStencils returns under testing.Testing() before it resolves anything.
func checkNoLoggingAheadOfSeedStencils(t *testing.T) {
	preRun := parseRootPreRun(t)

	foundSeedCall := false
	for _, stmt := range preRun.Body.List {
		if stmtCallsFunction(stmt, "seedStencils") {
			foundSeedCall = true
			break
		}
		if name, ok := stmtCallsLoggerInfoOrWarn(stmt); ok {
			t.Fatalf("root's PersistentPreRunE calls logger.%s before seedStencils(cmd): "+
				"cobra.EnableTraverseRunHooks runs every module's own PersistentPreRunE (including "+
				"webstercli's and burlercli's standalone sink redirect, owned by "+
				"internal/cliwire.ResolveStandalone) AFTER root's, so any Info-or-above "+
				"record logged here arms the durable sink at the wrong (non-standalone) directory before "+
				"the redirect ever runs", name)
		}
	}
	if !foundSeedCall {
		t.Fatal("root's PersistentPreRunE never calls seedStencils(cmd) -- this guard's ordering assumption no longer holds")
	}
}

// findPersistentPreRunELit returns the function literal under a PersistentPreRunE key in file, or nil if there is none.
func findPersistentPreRunELit(file *ast.File) *ast.FuncLit {
	var found *ast.FuncLit
	ast.Inspect(file, func(n ast.Node) bool {
		if found != nil {
			return false
		}
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "PersistentPreRunE" {
			return true
		}
		lit, ok := kv.Value.(*ast.FuncLit)
		if !ok {
			return true
		}
		found = lit
		return false
	})
	return found
}

// stmtCallsFunction reports whether stmt contains a call to the function name, written as a bare identifier.
// A selector call such as pkg.name does not match; a same-package call such as `seedStencils(cmd)` does.
func stmtCallsFunction(stmt ast.Stmt, name string) bool {
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if ok && ident.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}

// stmtCallsLoggerInfoOrWarn reports whether stmt contains a call to logger.Info or logger.Warn.
// It matches a selector whose receiver is the bare identifier logger, the name main.go imports internal/logger under.
// It returns the matched method name ("Info" or "Warn") alongside the bool for the caller's failure message.
func stmtCallsLoggerInfoOrWarn(stmt ast.Stmt) (string, bool) {
	name := ""
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "logger" {
			return true
		}
		if sel.Sel.Name == "Info" || sel.Sel.Name == "Warn" {
			name = sel.Sel.Name
			found = true
			return false
		}
		return true
	})
	return name, found
}

// checkPreRunSeams checks what root's PersistentPreRunE wires up, and fails naming the missing call.
// It wants the installs of the worktree seam, fabric's required seams and the pair folder namer.
// It also wants those of the workspace builder and the passage reader.
// It wants one Bolt replayer registered each from boardengine, hubevents and heddleengine.
// The check reads the source because the installs are skipped under testing.Testing().
func checkPreRunSeams(t *testing.T) {
	preRun := parseRootPreRun(t)

	// calls maps each called function, a selector or this package's own, to the package qualifiers.
	// The qualifiers are those of the composite-literal types handed to the function.
	calls := map[string][]string{}
	ast.Inspect(preRun.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := selectorName(call.Fun)
		if ident, local := call.Fun.(*ast.Ident); local {
			name = ident.Name
		}
		if name == "" {
			return true
		}
		calls[name] = append(calls[name], "")
		for _, arg := range call.Args {
			if literal, ok := arg.(*ast.CompositeLit); ok {
				if qualifier := selectorName(literal.Type); qualifier != "" {
					calls[name] = append(calls[name], qualifier)
				}
			}
		}
		return true
	})

	for _, want := range []string{"fabricengine.InstallWorktreeSeam", "fabricengine.InstallPairFolderNamer", "fabricengine.SetWorkspaceBuilder", "shuttleengine.InstallPassageReader", "fabriccli.InstallRequiredSeams"} {
		if len(calls[want]) == 0 {
			t.Errorf("root's PersistentPreRunE never calls %s", want)
		}
	}
	for _, want := range []string{"boardengine.FabricReplay", "hubevents.Replayer", "heddleengine.Replayer"} {
		found := 0
		for _, qualifier := range calls["fabricengine.RegisterBoltReplayer"] {
			if qualifier == want {
				found++
			}
		}
		if found != 1 {
			t.Errorf("root's PersistentPreRunE calls fabricengine.RegisterBoltReplayer with a %s value %d times; want once", want, found)
		}
	}
}

// selectorName returns "pkg.Name" for a package-qualified selector expression, and "" for any other expression.
func selectorName(expr ast.Expr) string {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	pkg, ok := selector.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return pkg.Name + "." + selector.Sel.Name
}

// ptr returns a pointer to a copy of s.
func ptr(s string) *string {
	return &s
}
