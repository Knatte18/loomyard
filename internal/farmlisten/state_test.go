// state_test.go covers why a listener's state record says its farm takes no run.
// It also covers why the record keeps a run on the caller's machine when the farm lacks the worktree's toolchain.

package farmlisten_test

import (
	"strconv"
	"strings"
	"testing"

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
	updating := []farmlisten.Farm{{Machine: "septim", Protocol: 1, Down: "the farm runs lymfarm build aaaa"}}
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
		{"Draining", farmlisten.State{Farms: connected, Draining: true, DrainCause: "a new binary"}, true,
			"draining: a new binary; way forward: once it has ended, a later `lym gate test` call starts a new listener"},
		{"SocketCause", farmlisten.State{Farms: connected, SocketCause: "no socket"}, true, "no socket"},
		{"AnotherProtocol", farmlisten.State{Farms: otherProtocol}, true, "the farm on septim speaks protocol 1 and this lym protocol " + strconv.Itoa(farmwire.ProtocolVersion)},
		{"AFailedInstall", farmlisten.State{Farms: down}, true, "the farm on septim takes no run of this hub: the farm could not install jq"},
		{"AnUpdateOfAFarmOfAnotherProtocol", farmlisten.State{Farms: updating}, true, "takes no run of this hub: the farm runs lymfarm build aaaa"},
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
		{"AnAnchorWithNoReadableToolchainNamesWhatItLacks", unreadAnchor, python,
			[]string{"3.12.7+uv0.13.9", "read no python toolchain in the hub's anchor worktree", ".venv"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.record.ToolchainCause(langtable.Shipped(), tt.worktree)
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
