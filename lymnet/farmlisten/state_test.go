// state_test.go covers why a listener's state record says its farm takes no run.

package farmlisten_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestDownReason(t *testing.T) {
	tiercheck.Require(t, 0)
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
			Queue:        &farmwire.QueueReport{Refusal: "septim has no farm role; way forward: the operator runs `lym peer join --farm-for neve`"},
			RefusedSince: time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)}, true,
			"the farm on septim takes no run of this hub since 2026-12-15T10:30:00Z: septim has no farm role; " +
				"way forward: the operator runs `lym peer join --farm-for neve`"},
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
	tiercheck.Require(t, 0)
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
