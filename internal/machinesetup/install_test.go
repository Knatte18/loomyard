// install_test.go covers the install after the report: the terminal and the answer that gate it.
// It also covers the apt route, the install commands with their PATH, and the check after it.

package machinesetup_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/machinesetup"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The apt route's commands as the operator reads them.
const (
	aptUpdate  = "sudo apt-get update -o DPkg::Lock::Timeout=120"
	aptInstall = "sudo apt-get install -y --no-install-recommends -o DPkg::Lock::Timeout=120"
	aptPolicy  = "LC_ALL=C apt-cache policy"
)

// installedBy are the files each install command of the setup table puts in its bin_dir.
var installedBy = map[string]string{
	"get-gamma":                   home + "/.gamma/bin/gamma-tool",
	"get-up":                      home + "/.up/bin/omega-up",
	"up add fmt":                  home + "/.up/bin/omega-fmt",
	"up-cargo install omega-test": home + "/.up/bin/omega-test",
}

// callLine returns one call as the fake records it: the added environment, the program and its arguments.
func callLine(env []string, program string, args []string) string {
	return strings.Join(slices.Concat(env, []string{program}, args), " ")
}

// aptPolicy answers `apt-cache policy` for the packages args name, as apt-cache prints it.
func (f *fakeMachine) aptPolicy(env, args []string) string {
	f.calls = append(f.calls, callLine(env, "apt-cache", args))
	var policy strings.Builder
	for _, pkg := range args[1:] {
		if candidate, known := f.candidates[pkg]; known {
			fmt.Fprintf(&policy, "%s:\n  Installed: (none)\n  Candidate: %s\n  Version table:\n", pkg, candidate)
		}
	}
	return strings.TrimSpace(policy.String())
}

// install runs one install step on the fake machine.
// An apt install puts each package's program on PATH, git at its floor;
// an install command puts its program in its bin_dir, where its probe passes.
func (f *fakeMachine) install(env []string, program string, args ...string) (string, error) {
	f.calls = append(f.calls, callLine(env, program, args))
	step := strings.Join(args[:2], " ")
	if program == "bash" {
		step = args[len(args)-1]
	}
	if slices.Contains(f.failSteps, step) {
		return "curl: (6) Could not resolve host", errors.New("exit status 1")
	}
	if slices.Contains(f.noEffect, step) {
		return "installed to /opt/elsewhere", nil
	}
	switch {
	case program == "bash":
		installed := installedBy[step]
		f.executables = append(f.executables, installed)
		f.probeFails = slices.DeleteFunc(f.probeFails, func(p string) bool { return p == installed })
	case step == "apt-get install":
		for _, pkg := range strings.Fields(strings.TrimPrefix(callLine(nil, program, args), aptInstall)) {
			if pkg == "git" {
				f.gitLine = "git version 2.43.0"
				continue
			}
			f.onPath = append(f.onPath, pkg)
		}
	}
	return "done", nil
}

// wantProblem is what a case asserts of one install problem.
type wantProblem struct {
	item      string
	command   string
	docs      string
	detailHas []string
}

func TestSetup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	table, err := langtable.Parse([]byte(setupTable))
	if err != nil {
		t.Fatalf("Parse(setupTable) error = %v; want nil", err)
	}
	withoutOnPath := func(f *fakeMachine, programs ...string) {
		f.onPath = slices.DeleteFunc(f.onPath, func(p string) bool { return slices.Contains(programs, p) })
	}
	tests := []struct {
		name      string
		machine   func(f *fakeMachine)
		languages []string
		// wantCommands are the commands the result lists, unchecked when nil.
		wantCommands []string
		wantCalls    []string
		wantSkipped  string
		wantProblems []wantProblem
		// wantStates are item states after the run, and wantLineHas text an item's line holds.
		wantStates    map[string]string
		wantLineHas   map[string]string
		wantInstalled bool
		wantComplete  bool
	}{
		{
			name:         "NoTerminalListsTheCommandsAndInstallsNothing",
			machine:      func(f *fakeMachine) { withoutOnPath(f, "tmux"); f.answer = "y" },
			languages:    []string{"gamma"},
			wantCommands: []string{aptUpdate, aptInstall + " tmux", "get-gamma"},
			wantSkipped:  "stdin or stdout is not a terminal",
			wantStates:   map[string]string{"tmux": machinesetup.StateMissing, "gamma-tool": machinesetup.StateMissing},
		},
		{
			name:        "AnswerNoInstallsNothing",
			machine:     func(f *fakeMachine) { withoutOnPath(f, "tmux"); f.terminal, f.answer = true, "n\n" },
			wantSkipped: "the answer was not yes",
		},
		{
			name:        "AnEmptyAnswerInstallsNothing",
			machine:     func(f *fakeMachine) { withoutOnPath(f, "tmux"); f.terminal = true },
			wantSkipped: "the answer was not yes",
		},
		{
			name: "YesRunsAptThenTheCommandsAndChecksAgain",
			machine: func(f *fakeMachine) {
				withoutOnPath(f, "tmux")
				f.gitLine, f.terminal, f.answer = "git version 2.40.1", true, " Yes\n"
			},
			languages:    []string{"gamma"},
			wantCommands: []string{aptUpdate, aptInstall + " git tmux", "get-gamma"},
			wantCalls: []string{
				aptUpdate, aptPolicy + " git tmux", aptInstall + " git tmux",
				"PATH=/usr/bin bash -o pipefail -c get-gamma",
			},
			wantStates: map[string]string{
				"git": machinesetup.StatePresent, "tmux": machinesetup.StatePresent, "gamma-tool": machinesetup.StatePresent,
			},
			wantLineHas:   map[string]string{"gamma-tool": "fix: open a new shell, or add /home/op/.gamma/bin to PATH"},
			wantInstalled: true,
			wantComplete:  true,
		},
		{
			name: "APackageWithoutACandidateIsLeftOut",
			machine: func(f *fakeMachine) {
				withoutOnPath(f, "tmux", "gh")
				delete(f.candidates, "gh")
				f.terminal, f.answer = true, "y"
			},
			wantCalls: []string{aptUpdate, aptPolicy + " tmux gh", aptInstall + " tmux"},
			wantProblems: []wantProblem{{item: "gh", docs: "https://cli.github.com",
				detailHas: []string{"apt has no install candidate for the package gh"}}},
			wantStates:    map[string]string{"tmux": machinesetup.StatePresent, "gh": machinesetup.StateMissing},
			wantInstalled: true,
		},
		{
			name: "GitBelowAFloorAptCannotMeetIsLeftOutWithItsFloor",
			machine: func(f *fakeMachine) {
				f.gitLine, f.candidates["git"] = "git version 2.40.1", "1:2.40.1-1ubuntu1"
				f.terminal, f.answer = true, "y"
			},
			wantCalls: []string{aptUpdate, aptPolicy + " git"},
			wantProblems: []wantProblem{{item: "git", docs: "https://git-scm.com/download/linux",
				detailHas: []string{"1:2.40.1-1ubuntu1", "below lym's minimum 2.43.0"}}},
			wantStates:    map[string]string{"git": machinesetup.StateBelowFloor},
			wantInstalled: true,
		},
		{
			name: "AFailedAptStepStillRunsTheCommands",
			machine: func(f *fakeMachine) {
				withoutOnPath(f, "tmux")
				f.failSteps, f.terminal, f.answer = []string{"apt-get update"}, true, "y"
			},
			languages: []string{"gamma"},
			wantCalls: []string{aptUpdate, "PATH=/usr/bin bash -o pipefail -c get-gamma"},
			wantProblems: []wantProblem{{item: "tmux", command: aptUpdate, docs: "https://github.com/tmux/tmux/wiki/Installing",
				detailHas: []string{"exit status 1"}}},
			wantStates:    map[string]string{"tmux": machinesetup.StateMissing, "gamma-tool": machinesetup.StatePresent},
			wantInstalled: true,
		},
		{
			name:      "AFailedDownloadNamesItsCommandAndDocs",
			machine:   func(f *fakeMachine) { f.failSteps, f.terminal, f.answer = []string{"get-gamma"}, true, "y" },
			languages: []string{"gamma"},
			wantCalls: []string{"PATH=/usr/bin bash -o pipefail -c get-gamma"},
			wantProblems: []wantProblem{{item: "gamma-tool", command: "get-gamma", docs: "https://gamma.example",
				detailHas: []string{"exit status 1", "Could not resolve host"}}},
			wantStates:    map[string]string{"gamma-tool": machinesetup.StateMissing},
			wantInstalled: true,
		},
		{
			name: "AProgramStillMissingAfterExitZeroShowsItsOutputAndTheDirectoryVariables",
			machine: func(f *fakeMachine) {
				f.noEffect, f.terminal, f.answer = []string{"get-gamma"}, true, "y"
				f.env["XDG_BIN_HOME"] = "/opt/bin"
			},
			languages: []string{"gamma"},
			wantCalls: []string{"PATH=/usr/bin bash -o pipefail -c get-gamma"},
			wantProblems: []wantProblem{{item: "gamma-tool", command: "get-gamma", docs: "https://gamma.example",
				detailHas: []string{"still missing after its install command exited 0", "XDG_BIN_HOME=/opt/bin", "installed to /opt/elsewhere"}}},
			wantStates:    map[string]string{"gamma-tool": machinesetup.StateMissing},
			wantInstalled: true,
		},
		{
			name: "AnUpFoundOnlyInItsBinDirIsKeptAndLeadsTheLaterCommand",
			machine: func(f *fakeMachine) {
				f.executables = []string{home + "/.up/bin/omega-up", home + "/.up/bin/omega-fmt"}
				f.terminal, f.answer = true, "y"
			},
			languages:     []string{"omega"},
			wantCalls:     []string{"PATH=/home/op/.up/bin:/usr/bin bash -o pipefail -c up-cargo install omega-test"},
			wantStates:    map[string]string{"omega-up": machinesetup.StatePresent, "omega-test": machinesetup.StatePresent},
			wantInstalled: true,
			wantComplete:  true,
		},
		{
			name: "ASystemCargoAndNoUpRunsTheUpInstallFirst",
			machine: func(f *fakeMachine) {
				f.onPath = append(f.onPath, "cargo")
				f.terminal, f.answer = true, "y"
			},
			languages: []string{"omega"},
			wantCalls: []string{
				"PATH=/usr/bin bash -o pipefail -c get-up",
				"PATH=/home/op/.up/bin:/usr/bin bash -o pipefail -c up add fmt",
				"PATH=/home/op/.up/bin:/usr/bin bash -o pipefail -c up-cargo install omega-test",
			},
			wantInstalled: true,
			wantComplete:  true,
		},
		{
			name: "AFmtInItsBinDirWhoseProbeFailsIsInstalled",
			machine: func(f *fakeMachine) {
				f.executables = []string{home + "/.up/bin/omega-up", home + "/.up/bin/omega-fmt", home + "/.up/bin/omega-test"}
				f.probeFails = []string{home + "/.up/bin/omega-fmt"}
				f.terminal, f.answer = true, "y"
			},
			languages:     []string{"omega"},
			wantCalls:     []string{"PATH=/home/op/.up/bin:/usr/bin bash -o pipefail -c up add fmt"},
			wantStates:    map[string]string{"omega-fmt": machinesetup.StatePresent},
			wantInstalled: true,
			wantComplete:  true,
		},
		{
			name:    "NoAptGetReportsTheAptItemsOnly",
			machine: func(f *fakeMachine) { withoutOnPath(f, "apt-get", "tmux"); f.terminal, f.answer = true, "y" },
			wantProblems: []wantProblem{{item: "tmux", docs: "https://github.com/tmux/tmux/wiki/Installing",
				detailHas: []string{"this machine has no apt-get, so the package tmux was not installed"}}},
			wantStates: map[string]string{"tmux": machinesetup.StateMissing},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			machine := healthyMachine()
			tt.machine(machine)
			result, err := machinesetup.Setup(machine.deps(), machinesetup.Request{Table: table, Languages: tt.languages})
			if err != nil {
				t.Fatalf("Setup() error = %v; want nil", err)
			}
			if tt.wantCommands != nil {
				if diff := cmp.Diff(tt.wantCommands, result.InstallCommands); diff != "" {
					t.Errorf("Setup() install commands mismatch (-want +got):\n%s", diff)
				}
			}
			if diff := cmp.Diff(tt.wantCalls, machine.calls); diff != "" {
				t.Errorf("Setup() calls mismatch (-want +got):\n%s", diff)
			}
			if !strings.Contains(result.InstallSkipped, tt.wantSkipped) || (tt.wantSkipped == "") != (result.InstallSkipped == "") {
				t.Errorf("Setup() install skipped = %q; want one holding %q", result.InstallSkipped, tt.wantSkipped)
			}
			if result.Installed != tt.wantInstalled {
				t.Errorf("Setup() installed = %t; want %t", result.Installed, tt.wantInstalled)
			}
			if len(result.InstallProblems) != len(tt.wantProblems) {
				t.Errorf("Setup() install problems = %+v; want %d", result.InstallProblems, len(tt.wantProblems))
			}
			for i, want := range tt.wantProblems[:min(len(tt.wantProblems), len(result.InstallProblems))] {
				got := result.InstallProblems[i]
				if got.Item != want.item || got.Command != want.command || got.Docs != want.docs {
					t.Errorf("Setup() install problem %d = %+v; want item %q, command %q, docs %q", i, got, want.item, want.command, want.docs)
				}
				for _, text := range want.detailHas {
					if !strings.Contains(got.Detail, text) {
						t.Errorf("Setup() install problem %d detail = %q; want it to hold %q", i, got.Detail, text)
					}
				}
			}
			byName := map[string]machinesetup.Item{}
			for _, item := range result.Items {
				byName[item.Name] = item
			}
			for name, want := range tt.wantStates {
				if got := byName[name].State; got != want {
					t.Errorf("item %q state = %q; want %q (line %q)", name, got, want, byName[name].Line)
				}
			}
			for name, text := range tt.wantLineHas {
				if !strings.Contains(byName[name].Line, text) {
					t.Errorf("item %q line = %q; want it to hold %q", name, byName[name].Line, text)
				}
			}
			if got := result.Complete(); got != tt.wantComplete {
				t.Errorf("Setup().Complete() = %t; want %t (items %+v)", got, tt.wantComplete, result.Items)
			}
		})
	}
}
