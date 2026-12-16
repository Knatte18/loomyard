// state_test.go covers why a listener's state record says its farm takes no run.
// It also covers why the record keeps a run on the caller's machine when the farm lacks the worktree's toolchain.

package farmlisten_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDownReason(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	connected := []farmlisten.Farm{{Machine: "septim", Protocol: farmwire.ProtocolVersion}}
	otherProtocol := []farmlisten.Farm{{Machine: "septim", Protocol: 1}}
	down := []farmlisten.Farm{{Machine: "septim", Protocol: farmwire.ProtocolVersion, Down: "the farm could not install jq"}}
	updating := []farmlisten.Farm{{Machine: "septim", Protocol: 1, Down: "the farm runs lym build aaaa"}}
	releaseDown := []farmlisten.Farm{{Machine: "septim", Protocol: farmwire.ProtocolVersion, ReleaseDown: "this lym is a dev build"}}
	buildDown := []farmlisten.Farm{{Machine: "septim", Protocol: farmwire.ProtocolVersion, BuildDown: "another build", Down: "no jq"}}
	bothDown := []farmlisten.Farm{{Machine: "septim", Protocol: farmwire.ProtocolVersion, ReleaseDown: "another key", BuildDown: "another build"}}
	tests := []struct {
		name   string
		record farmlisten.State
		live   bool
		// want is what the reason names; empty means the farm is up.
		want string
	}{
		{"NotLive", farmlisten.State{Farms: connected, SocketCause: "no socket"}, false, "next `lym gate test` call"},
		{"BindCause", farmlisten.State{BindCause: "cannot listen"}, false, "cannot listen"},
		{"NoFarm", farmlisten.State{}, true, "no farm is connected; way forward: it connects once `lym gate farm start`"},
		{"AnSSHForwardThatHoldsWithNoFarm", farmlisten.State{Forward: &farmlisten.ForwardState{Destination: "farm.lan", Up: true}}, true,
			"no farm is connected; way forward: it connects once `lym gate farm start`"},
		{"AnSSHForwardNotHeldYet", farmlisten.State{Forward: &farmlisten.ForwardState{Destination: "farm.lan"}}, true,
			"the SSH session to farm.lan that carries the farm's connection holds no forward yet"},
		{"AnSSHForwardWhoseSessionEnded", farmlisten.State{Forward: &farmlisten.ForwardState{Destination: "farm.lan", Cause: "the SSH session to farm.lan ended"}}, true,
			"the SSH session to farm.lan ended"},
		{"Draining", farmlisten.State{Farms: connected, Draining: true, DrainCause: "a new binary"}, true,
			"draining: a new binary; way forward: once it has ended, a later `lym gate test` call starts a new listener"},
		{"SocketCause", farmlisten.State{Farms: connected, SocketCause: "no socket"}, true, "no socket"},
		{"AnotherProtocol", farmlisten.State{Farms: otherProtocol}, true, "the farm on septim speaks protocol 1 and this lym protocol " + strconv.Itoa(farmwire.ProtocolVersion)},
		{"AFailedInstall", farmlisten.State{Farms: down}, true, "the farm on septim takes no run of this hub: the farm could not install jq"},
		{"AnUpdateOfAFarmOfAnotherProtocol", farmlisten.State{Farms: updating}, true, "takes no run of this hub: the farm runs lym build aaaa"},
		{"AReleaseCause", farmlisten.State{Farms: releaseDown}, true, "the farm on septim takes no run of this hub: this lym is a dev build"},
		{"ABuildCauseGoesAheadOfDown", farmlisten.State{Farms: buildDown}, true, "takes no run of this hub: another build"},
		{"AReleaseCauseGoesAheadOfABuildCause", farmlisten.State{Farms: bothDown}, true, "takes no run of this hub: another key"},
		{"ARefusalTheFarmReportsNamesItsTime", farmlisten.State{Farms: connected,
			Queue:        &farmwire.QueueReport{Refusal: "serving is off; way forward: the operator runs `lym peer serve on`"},
			RefusedSince: time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)}, true,
			"the farm on septim takes no run of this hub since 2026-12-15T10:30:00Z: serving is off; way forward: the operator runs `lym peer serve on`"},
		{"Up", farmlisten.State{Farms: connected}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.record.DownReason(tt.live)
			if !strings.Contains(got, tt.want) || (tt.want == "" && got != "") {
				t.Errorf("DownReason(%v) = %q; want a reason naming %q", tt.live, got, tt.want)
			}
		})
	}
}

func TestHubDownReason(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	connected := []farmlisten.Farm{{Machine: "septim", Protocol: farmwire.ProtocolVersion}}
	tests := []struct {
		name   string
		record farmlisten.State
		// want is what the reason names; empty means a peer's farm is up.
		want string
	}{
		{"AFirstPeerThatIsUp", farmlisten.State{Peer: "septim", Farms: connected, Others: []farmlisten.Link{{Peer: "osl46"}}}, ""},
		{"AFurtherPeerThatIsUpWhileTheFirstIsDown", farmlisten.State{Peer: "septim",
			Others: []farmlisten.Link{{Peer: "osl46", Farms: connected}}}, ""},
		{"EveryPeerDownNamesTheFirstPeersReason", farmlisten.State{Peer: "septim", Others: []farmlisten.Link{{Peer: "osl46"}}},
			"no farm is connected"},
		{"AFirstPeerAloneThatIsDown", farmlisten.State{Peer: "septim"}, "no farm is connected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.record.HubDownReason(true)
			if !strings.Contains(got, tt.want) || (tt.want == "" && got != "") {
				t.Errorf("HubDownReason() = %q; want a reason naming %q", got, tt.want)
			}
		})
	}
}

func TestToolchainCause(t *testing.T) {
	tiergate.Require(t, 0)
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
		// want are what the cause names; none means the run may go to the farm.
		want []string
	}{
		{"TheProvisionedToolchainGoes", provisionsGo, goToolchain("go1.26.1"), nil},
		{"AToolchainTheFarmHoldsGoes", provisionsGo, goToolchain("go1.25.4"), nil},
		{"AnotherToolchainStaysNamingBothVersionsAndTheWayForward", provisionsGo, goToolchain("go1.24.0"),
			[]string{"go1.24.0", "go1.26.1", "way forward: remake the worktree's toolchain as the anchor's go1.26.1"}},
		{"ARecordWithNoProvisionedToolchainsLeavesTheToolchainToTheFarm", farmlisten.State{}, python, nil},
		{"AnAnchorWithNoReadableToolchainNamesWhatItLacksAndTheBuildStep", unreadAnchor, python,
			[]string{"3.12.7+uv0.13.9", "read no python toolchain in the hub's anchor worktree",
				"install a CPython with `uv python install`, then make the .venv of the hub's anchor worktree by running the hub's build step there: `uv venv .venv`"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.record.ToolchainCause(langtable.Shipped(), tt.worktree, "uv venv .venv")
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

func TestUnreadToolchainCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	nodeLanguages, err := langtable.Parse([]byte(nodeTable))
	if err != nil {
		t.Fatalf("Parse(nodeTable) error = %v; want nil", err)
	}
	const read = "toolchain cannot be read in the worktree /w: no interpreter; way forward: "
	tests := []struct {
		name      string
		languages langtable.Table
		language  farmwire.Language
		build     string
		want      string
	}{
		{"GoOnPath", langtable.Shipped(), "go", "", "this machine's go " + read + "put go on the PATH the hub's gate calls run with"},
		{"DotnetWithTheWorktreesSDK", langtable.Shipped(), "dotnet", "", "this machine's dotnet " + read +
			"put dotnet on the PATH the hub's gate calls run with, with the SDK the global.json of the worktree /w names"},
		{"PythonThroughTheBuildStep", langtable.Shipped(), "python", "uv venv .venv", "this machine's python " + read +
			"install a CPython with `uv python install`, then make the .venv of the worktree /w by running the hub's build step there: `uv venv .venv`"},
		{"PythonWithNoBuildStep", langtable.Shipped(), "python", "", "this machine's python " + read +
			"install a CPython with `uv python install`, then make the .venv of the worktree /w with `uv venv`"},
		{"NodeFromAnOfficialTarball", nodeLanguages, "node", "", "this machine's node " + read +
			"put on the PATH the hub's gate calls run with the bin directory of an official Node tarball from nodejs.org, or the node that nvm or fnm installs from one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := farmlisten.UnreadToolchainCause(tt.languages, tt.language, "the worktree /w", tt.build, errors.New("no interpreter"))
			if got != tt.want {
				t.Errorf("UnreadToolchainCause(%s, build %q) = %q; want %q", tt.language, tt.build, got, tt.want)
			}
		})
	}
}
