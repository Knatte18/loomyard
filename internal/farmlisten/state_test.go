// state_test.go covers why a listener's state record says its farm takes no run.

package farmlisten_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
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
		{"NoFarm", farmlisten.State{}, true, "no farm is connected; way forward: it connects once the farm machine's shortcut"},
		{"Draining", farmlisten.State{Farms: connected, Draining: true, DrainCause: "a new binary"}, true,
			"draining: a new binary; way forward: once it has ended, a later `lym gate test` call starts a new listener"},
		{"SocketCause", farmlisten.State{Farms: connected, SocketCause: "no socket"}, true, "no socket"},
		{"AnotherProtocol", farmlisten.State{Farms: otherProtocol}, true, "the farm on septim speaks protocol 1 and this lym protocol 5"},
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
