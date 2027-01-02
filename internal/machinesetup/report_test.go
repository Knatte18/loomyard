// report_test.go covers the setup report over a hand-built machine.
// It reads the hubs' programs, lym's own items and the report-only items.

package machinesetup_test

import (
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/machinesetup"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// setupTable is the language table the report reads: alpha and beta share a program, and gamma installs one by command.
// omega installs three programs into one bin_dir, the first serving the commands of the other two.
const setupTable = `languages:
  - name: alpha
    files: {source_extensions: [.al]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
    machine:
      - {name: alpha-tool, docs: https://alpha.example, apt: alpha-tool}
      - {name: shared-tool, docs: https://shared.example, requires: the release the hub names}
  - name: beta
    files: {source_extensions: [.be]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
    machine:
      - {name: shared-tool, docs: https://shared.example, requires: the release the hub names}
      - {name: beta-tool, docs: https://beta.example, apt: beta-tool}
  - name: gamma
    files: {source_extensions: [.ga]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
    machine:
      - {name: gamma-tool, docs: https://gamma.example, install: get-gamma, bin_dir: .gamma/bin, probe: [--check], probe_env: [GAMMA_OFFLINE=1]}
  - name: omega
    files: {source_extensions: [.om]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
    machine:
      - {name: omega-up, docs: https://up.example, install: get-up, bin_dir: .up/bin}
      - {name: omega-fmt, docs: https://fmt.example, install: up add fmt, bin_dir: .up/bin, probe: [--version]}
      - {name: omega-test, docs: https://test.example, install: up-cargo install omega-test, bin_dir: .up/bin}
`

// home is the fake machine's home directory.
const home = "/home/op"

// fakeMachine is a machine the report reads through its seams.
type fakeMachine struct {
	hubs []machinesetup.Hub
	// needs are each hub's config facts by path; a hub in loadErrs does not load.
	needs    map[string]machinesetup.HubNeeds
	loadErrs map[string]error
	// onPath are the programs PATH holds, each at /usr/bin.
	onPath []string
	// executables are the paths of executable files outside PATH.
	executables []string
	// probeFails are the paths of programs whose probe exits non-zero.
	probeFails []string
	gitLine    string
	tmuxLine   string
	tokenErr   error
	accounts   []machinesetup.Account
	plugins    machinesetup.Plugins
	pluginsErr error
	// terminal and answer are what the install's question meets.
	terminal bool
	answer   string
	// candidates are apt's install candidates by package; a package absent is one apt does not know.
	candidates map[string]string
	// failSteps are the install steps that fail: `apt-get update`, `apt-get install` or an install command.
	failSteps []string
	// noEffect are the install commands that exit 0 and install nothing.
	noEffect []string
	// env is the process environment Getenv reads.
	env map[string]string
	// calls are the install steps and apt-cache queries the machine saw, each as one line.
	calls []string
}

// healthyMachine returns a machine that holds every item: hub ly runs alpha and hub pyt beta.
func healthyMachine() *fakeMachine {
	return &fakeMachine{
		hubs: []machinesetup.Hub{{Shortname: "ly", Path: "/hubs/ly"}, {Shortname: "pyt", Path: "/hubs/pyt"}},
		needs: map[string]machinesetup.HubNeeds{
			"/hubs/ly":  {Languages: []string{"alpha"}},
			"/hubs/pyt": {Languages: []string{"beta"}},
		},
		onPath:   []string{"git", "tmux", "cc", "gh", "curl", "claude", "alpha-tool", "beta-tool", "shared-tool", "apt-get"},
		gitLine:  "git version 2.43.0",
		tmuxLine: "tmux 3.4",
		accounts: []machinesetup.Account{{Number: 1, LoggedIn: true}},
		plugins: machinesetup.Plugins{
			Default:   []string{"ly@loomyard", "scribe@scribe"},
			ByAccount: map[int][]string{1: {"ly@loomyard", "scribe@scribe"}},
		},
		candidates: map[string]string{
			"git": "1:2.43.0-1ubuntu7.3", "tmux": "3.4-1ubuntu0.1", "gh": "2.45.0-1ubuntu0.3",
		},
		env: map[string]string{"PATH": "/usr/bin"},
	}
}

// deps returns the seams over the fake machine.
func (f *fakeMachine) deps() machinesetup.Deps {
	return machinesetup.Deps{
		LiveHubs: func() ([]machinesetup.Hub, error) { return f.hubs, nil },
		HubNeeds: func(hubPath string) (machinesetup.HubNeeds, error) {
			if err := f.loadErrs[hubPath]; err != nil {
				return machinesetup.HubNeeds{}, err
			}
			return f.needs[hubPath], nil
		},
		LookPath: func(program string) (string, error) {
			if slices.Contains(f.onPath, program) {
				return "/usr/bin/" + program, nil
			}
			return "", errors.New("not found")
		},
		Home:         func() (string, error) { return home, nil },
		IsExecutable: func(p string) bool { return slices.Contains(f.executables, p) },
		Run: func(env []string, program string, args ...string) (string, error) {
			if program == "apt-cache" {
				return f.aptPolicy(env, args), nil
			}
			if path.Base(program) == "gamma-tool" && !slices.Equal(env, []string{"GAMMA_OFFLINE=1"}) {
				return "", errors.New("probed without its probe_env")
			}
			if slices.Contains(f.probeFails, program) {
				return "", errors.New("exit status 1")
			}
			if path.Base(program) == "tmux" {
				return f.tmuxLine, nil
			}
			return "", nil
		},
		GitVersionLine: func() (string, error) { return f.gitLine, nil },
		CheckToken:     func() error { return f.tokenErr },
		Accounts:       func() ([]machinesetup.Account, error) { return f.accounts, nil },
		Plugins:        func() (machinesetup.Plugins, error) { return f.plugins, f.pluginsErr },
		Terminal:       func() bool { return f.terminal },
		Confirm:        func([]string) (string, error) { return f.answer, nil },
		Install:        f.install,
		Getenv:         func(name string) string { return f.env[name] },
	}
}

// wantItem is what a case asserts of one item: its state, who needs it, and text its line carries or must not.
type wantItem struct {
	state    string
	neededBy []string
	lineHas  []string
	// lineLacks is text the line must not hold, unchecked when empty.
	lineLacks string
}

func TestReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	table, err := langtable.Parse([]byte(setupTable))
	if err != nil {
		t.Fatalf("Parse(setupTable) error = %v; want nil", err)
	}
	tests := []struct {
		name      string
		machine   func(f *fakeMachine)
		languages []string
		// wantErr is a substring of the refusal; the other fields are then unchecked.
		wantErr string
		// wantNames are every item's name in report order, unchecked when nil.
		wantNames    []string
		wantItems    map[string]wantItem
		wantAbsent   []string
		wantWarnings []string
		wantComplete bool
	}{
		{
			name: "TwoHubsListASharedProgramOnceAndAHubNeedsEachOfItsLanguages",
			machine: func(f *fakeMachine) {
				f.needs["/hubs/pyt"] = machinesetup.HubNeeds{Languages: []string{"beta", "alpha"}}
			},
			wantNames: []string{
				"git", "tmux", "cc", "gh", "alpha-tool", "shared-tool", "beta-tool", "claude", "ly plugin", "scribe plugin", "github token", "claude account 1",
			},
			wantItems: map[string]wantItem{
				"shared-tool": {state: machinesetup.StatePresent, neededBy: []string{"ly", "pyt"},
					lineHas: []string{"requires: the release the hub names", "docs: https://shared.example"}},
				"alpha-tool": {state: machinesetup.StatePresent, neededBy: []string{"ly", "pyt"}},
				"git":        {state: machinesetup.StatePresent, neededBy: []string{"lym"}},
			},
			wantComplete: true,
		},
		{
			name: "AHubWhoseConfigDoesNotLoadIsReportedAndTheOtherGoesOn",
			machine: func(f *fakeMachine) {
				f.loadErrs = map[string]error{"/hubs/pyt": errors.New("gate.yaml does not parse")}
			},
			wantItems: map[string]wantItem{
				"shared-tool": {state: machinesetup.StatePresent, neededBy: []string{"ly"}},
				"alpha-tool":  {state: machinesetup.StatePresent, neededBy: []string{"ly"}},
			},
			wantAbsent:   []string{"beta-tool"},
			wantWarnings: []string{"hub pyt: its config does not load, so its programs went unchecked: gate.yaml does not parse"},
		},
		{
			name: "AFarmToolchainThatIsNoRowIsAWarning",
			machine: func(f *fakeMachine) {
				f.needs["/hubs/ly"] = machinesetup.HubNeeds{Languages: []string{"alpha"}, Toolchains: []string{"delta", "beta"}}
			},
			wantItems: map[string]wantItem{
				"beta-tool": {state: machinesetup.StatePresent, neededBy: []string{"ly", "pyt"}},
			},
			wantWarnings: []string{`hub ly: the farm toolchain "delta" is no row of the language table`},
			wantComplete: true,
		},
		{
			name:      "ALanguageFlagAddsItsProgramsAndCurl",
			machine:   func(f *fakeMachine) { f.executables = []string{home + "/.gamma/bin/gamma-tool"} },
			languages: []string{"gamma"},
			wantItems: map[string]wantItem{
				"gamma-tool": {state: machinesetup.StatePresent, neededBy: []string{"--language gamma"},
					lineHas: []string{"fix: open a new shell, or add /home/op/.gamma/bin to PATH"}},
				"curl": {state: machinesetup.StatePresent, neededBy: []string{"lym"}},
			},
			wantComplete: true,
		},
		{
			name: "AProgramWhoseProbeFailsIsMissing",
			machine: func(f *fakeMachine) {
				f.onPath, f.probeFails = append(f.onPath, "gamma-tool"), []string{"/usr/bin/gamma-tool"}
			},
			languages: []string{"gamma"},
			wantItems: map[string]wantItem{
				"gamma-tool": {state: machinesetup.StateMissing, neededBy: []string{"--language gamma"},
					lineHas: []string{"/usr/bin/gamma-tool --check fails", "fix: run `get-gamma`", "docs: https://gamma.example"}},
			},
		},
		{
			name:      "AnUnknownLanguageIsRefusedNamingTheRows",
			machine:   func(*fakeMachine) {},
			languages: []string{"zig"},
			wantErr:   "--language zig is no row of the language table; way forward: name one of alpha, beta, gamma, omega",
		},
		{
			name:    "GitBelowItsFloorShowsTheFloor",
			machine: func(f *fakeMachine) { f.gitLine = "git version 2.40.1" },
			wantItems: map[string]wantItem{
				"git": {state: machinesetup.StateBelowFloor, neededBy: []string{"lym"},
					lineHas: []string{"2.40.1", "2.43.0", "fix: install it with `sudo apt install git`"}},
			},
		},
		{
			name:    "TmuxBelowItsFloorShowsTheFloor",
			machine: func(f *fakeMachine) { f.tmuxLine = "tmux 3.3a" },
			wantItems: map[string]wantItem{
				"tmux": {state: machinesetup.StateBelowFloor, neededBy: []string{"lym"}, lineHas: []string{"3.3", "3.4"}},
			},
		},
		{
			name: "AMissingClaudeProgramShowsItsDocs",
			machine: func(f *fakeMachine) {
				f.onPath = slices.DeleteFunc(f.onPath, func(p string) bool { return p == "claude" })
			},
			wantItems: map[string]wantItem{
				"claude": {state: machinesetup.StateMissing, neededBy: []string{"lym"},
					lineHas: []string{"docs: https://code.claude.com/docs/en/setup"}},
			},
		},
		{
			name:    "PluginsMissingBeforeAnyAccountNameTheirInstall",
			machine: func(f *fakeMachine) { f.plugins = machinesetup.Plugins{} },
			wantItems: map[string]wantItem{
				"ly plugin": {state: machinesetup.StateMissing, neededBy: []string{"lym"},
					lineHas: []string{"`claude plugin marketplace add ./`", "`claude plugin install ly@loomyard`"}},
				"scribe plugin": {state: machinesetup.StateMissing, neededBy: []string{"lym"},
					lineHas: []string{"`claude plugin marketplace add Knatte18/scribe`", "`claude plugin install scribe@scribe`"}},
			},
		},
		{
			name:    "APluginAnAccountLacksNamesTheRegistrationThatSharesIt",
			machine: func(f *fakeMachine) { f.plugins.ByAccount[2] = []string{"ly@loomyard"} },
			wantItems: map[string]wantItem{
				"ly plugin": {state: machinesetup.StatePresent, neededBy: []string{"lym"}},
				"scribe plugin": {state: machinesetup.StateMissing, neededBy: []string{"lym"},
					lineHas: []string{"not for claude account 2", "`lym claude account register 2`"}, lineLacks: "claude plugin install"},
			},
		},
		{
			name:    "APluginRecordThatDoesNotReadIsRefused",
			machine: func(f *fakeMachine) { f.pluginsErr = errors.New("parse installed plugins /p.json") },
			wantItems: map[string]wantItem{
				"claude plugins": {state: machinesetup.StateRefused, neededBy: []string{"lym"}, lineHas: []string{"/p.json", "fix: repair the file"}},
			},
			wantAbsent: []string{"ly plugin", "scribe plugin"},
		},
		{
			name:    "AMissingTokenNamesTheLogin",
			machine: func(f *fakeMachine) { f.tokenErr = githubclient.ErrTokenUnresolvable },
			wantItems: map[string]wantItem{
				"github token": {state: machinesetup.StateMissing, neededBy: []string{"lym"},
					lineHas: []string{"no GitHub token available", "fix: run `gh auth login`, or set GH_TOKEN"}},
			},
		},
		{
			name: "ARefusedTokenCheckKeepsItsOwnWayForward",
			machine: func(f *fakeMachine) {
				f.tokenErr = errors.New("no token is resolved here; way forward: run the command from a host shell")
			},
			wantItems: map[string]wantItem{
				"github token": {state: machinesetup.StateRefused, neededBy: []string{"lym"},
					lineHas: []string{"way forward: run the command from a host shell"}, lineLacks: "gh auth login"},
			},
		},
		{
			name:    "AnAccountWithoutALoginNamesItsLogin",
			machine: func(f *fakeMachine) { f.accounts = append(f.accounts, machinesetup.Account{Number: 2}) },
			wantItems: map[string]wantItem{
				"claude account 1": {state: machinesetup.StatePresent, neededBy: []string{"lym"}},
				"claude account 2": {state: machinesetup.StateMissing, neededBy: []string{"lym"},
					lineHas: []string{"fix: run `lym claude login 2`"}},
			},
		},
		{
			name:    "AnEmptyAccountRegistryNamesTheRegistration",
			machine: func(f *fakeMachine) { f.accounts = nil },
			wantItems: map[string]wantItem{
				"claude accounts": {state: machinesetup.StateMissing, neededBy: []string{"lym"},
					lineHas: []string{"fix: run `lym claude account register 1`, then `lym claude login 1`"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			machine := healthyMachine()
			tt.machine(machine)
			result, err := machinesetup.Report(machine.deps(), machinesetup.Request{Table: table, Languages: tt.languages})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Report() error = %v; want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Report() error = %v; want nil", err)
			}
			byName := map[string]machinesetup.Item{}
			var names []string
			for _, item := range result.Items {
				if _, twice := byName[item.Name]; twice {
					t.Errorf("Report() lists the item %q twice; want each item once", item.Name)
				}
				byName[item.Name] = item
				names = append(names, item.Name)
			}
			if tt.wantNames != nil {
				if diff := cmp.Diff(tt.wantNames, names); diff != "" {
					t.Errorf("Report() item names mismatch (-want +got):\n%s", diff)
				}
			}
			for name, want := range tt.wantItems {
				item, ok := byName[name]
				if !ok {
					t.Errorf("Report() has no item %q; want one", name)
					continue
				}
				if item.State != want.state {
					t.Errorf("item %q state = %q; want %q (line %q)", name, item.State, want.state, item.Line)
				}
				if diff := cmp.Diff(want.neededBy, item.NeededBy); diff != "" {
					t.Errorf("item %q needed-by mismatch (-want +got):\n%s", name, diff)
				}
				for _, text := range want.lineHas {
					if !strings.Contains(item.Line, text) {
						t.Errorf("item %q line = %q; want it to hold %q", name, item.Line, text)
					}
				}
				if want.lineLacks != "" && strings.Contains(item.Line, want.lineLacks) {
					t.Errorf("item %q line = %q; want it not to hold %q", name, item.Line, want.lineLacks)
				}
			}
			for _, name := range tt.wantAbsent {
				if _, ok := byName[name]; ok {
					t.Errorf("Report() has the item %q; want none", name)
				}
			}
			for _, warning := range tt.wantWarnings {
				if !slices.ContainsFunc(result.Warnings, func(got string) bool { return strings.Contains(got, warning) }) {
					t.Errorf("Report() warnings = %q; want one holding %q", result.Warnings, warning)
				}
			}
			if got := result.Complete(); got != tt.wantComplete {
				t.Errorf("Report().Complete() = %t; want %t (items %+v, unchecked hubs %q)", got, tt.wantComplete, result.Items, result.UncheckedHubs)
			}
		})
	}
}
