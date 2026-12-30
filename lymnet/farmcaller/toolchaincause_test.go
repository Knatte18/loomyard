// toolchaincause_test.go covers why a toolchain keeps a run on the caller's machine:
// the farm lacks the worktree's, or this machine's cannot be read.

package farmcaller_test

import (
	"cmp"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestToolchainCauseNamesWhyARunStaysLocal(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	goToolchain := func(version string) farmwire.Toolchain {
		return farmwire.Toolchain{Language: farmwire.LanguageGo, Version: version}
	}
	python := farmwire.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}
	provisionsGo := farmlisten.State{Provisioned: []farmwire.Toolchain{goToolchain("go1.26.1")}, Held: []farmwire.Toolchain{goToolchain("go1.25.4")}}
	unreadAnchor := farmlisten.State{Provisioned: []farmwire.Toolchain{{Language: "python"}}}
	tests := []struct {
		name     string
		record   farmlisten.State
		worktree farmwire.Toolchain
		// want are what the cause names;
		// none means the run may go to the farm.
		want []string
		// place is where the toolchain resolves; empty means the worktree.
		place string
	}{
		{"TheProvisionedToolchainGoes", provisionsGo, goToolchain("go1.26.1"), nil, ""},
		{"AToolchainTheFarmHoldsGoes", provisionsGo, goToolchain("go1.25.4"), nil, ""},
		{"AnotherToolchainStaysNamingBothVersionsAndTheWayForward", provisionsGo, goToolchain("go1.24.0"),
			[]string{"go1.24.0", "go1.26.1", "way forward: make the worktree resolve the anchor's go1.26.1"}, ""},
		{"AnotherToolchainOfAFolderStaysNamingTheFolder", provisionsGo, goToolchain("go1.24.0"),
			[]string{"the go toolchain go1.24.0 of the folder backend", "make the folder backend resolve"}, "the folder backend"},
		{"ARecordWithNoProvisionedToolchainsLeavesTheToolchainToTheFarm", farmlisten.State{}, python, nil, ""},
		{"AnAnchorWithNoReadableToolchainNamesWhatItLacksAndTheBuildStep", unreadAnchor, python,
			[]string{"3.12.7+uv0.13.9", "read no python toolchain in the hub's anchor worktree",
				"install a CPython with `uv python install`, then make the .venv of the hub's anchor worktree by running the hub's build step there: `uv venv .venv`"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := farmcaller.ToolchainCause(tt.record, netkit.ShippedFarmLanguages(), cmp.Or(tt.place, "the worktree"), tt.worktree, "uv venv .venv")
			if (len(tt.want) == 0) != (got == "") {
				t.Fatalf("ToolchainCause(%+v) = %q; want a cause naming %q", tt.worktree, got, tt.want)
			}
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("ToolchainCause(%+v) = %q; want it to name %q", tt.worktree, got, want)
				}
			}
		})
	}
}

func TestUnreadToolchainCauseNamesTheWayForward(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	const read = "toolchain cannot be read in the worktree /w: no interpreter; way forward: "
	tests := []struct {
		name      string
		languages farmlang.Table
		language  farmwire.Language
		build     string
		want      string
	}{
		{"GoOnPath", netkit.ShippedFarmLanguages(), "go", "", "this machine's go " + read + "put go on the PATH the hub's gate calls run with"},
		{"DotnetWithTheWorktreesSDK", netkit.ShippedFarmLanguages(), "dotnet", "", "this machine's dotnet " + read +
			"put dotnet on the PATH the hub's gate calls run with, with the SDK the global.json of the worktree /w names"},
		{"PythonThroughTheBuildStep", netkit.ShippedFarmLanguages(), "python", "uv venv .venv", "this machine's python " + read +
			"install a CPython with `uv python install`, then make the .venv of the worktree /w by running the hub's build step there: `uv venv .venv`"},
		{"PythonWithNoBuildStep", netkit.ShippedFarmLanguages(), "python", "", "this machine's python " + read +
			"install a CPython with `uv python install`, then make the .venv of the worktree /w with `uv venv`"},
		{"NodeFromAnOfficialTarball", netkit.NodeFarmLanguage(), "typescript", "", "this machine's typescript " + read +
			"put on the PATH the hub's gate calls run with the bin directory of an official Node tarball from nodejs.org, or the node that nvm or fnm installs from one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := farmcaller.UnreadToolchainCause(tt.languages, tt.language, "the worktree /w", tt.build, errors.New("no interpreter"))
			if got != tt.want {
				t.Errorf("UnreadToolchainCause(%s, build %q) = %q; want %q", tt.language, tt.build, got, tt.want)
			}
		})
	}
}
