// listener_test.go covers when a gate call starts the farm listener or the farm's server.
// It also covers when the listen verb serves and when a running listener drains.

package farmcore_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMayStartListener(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	paired := farmcore.ListenerFacts{InHub: true, FarmEnabled: true, ListenSet: true}
	tests := []struct {
		name   string
		change func(*farmcore.ListenerFacts)
		want   bool
	}{
		{"ACallInAPairedHubMayStartIt", func(*farmcore.ListenerFacts) {}, true},
		{"ACallWithNoListenAddressStartsNone", func(f *farmcore.ListenerFacts) { f.ListenSet = false }, false},
		{"ACallWithTheFarmOffStartsNone", func(f *farmcore.ListenerFacts) { f.FarmEnabled = false }, false},
		{"ACallInAPlainWorktreeStartsNone", func(f *farmcore.ListenerFacts) { f.Plain = true }, false},
		{"ACallOutsideAHubStartsNone", func(f *farmcore.ListenerFacts) { f.InHub = false }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := paired
			tt.change(&facts)

			if got := farmcore.MayStartListener(facts); got != tt.want {
				t.Errorf("MayStartListener(%+v) = %v; want %v", facts, got, tt.want)
			}
		})
	}
}

func TestStartDue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A live listener with no farm whose server was never started by a gate call: the longest possible span back.
	waiting := farmcore.StartFacts{Live: true, SinceLastStart: time.Duration(1<<63 - 1)}
	tests := []struct {
		name   string
		change func(*farmcore.StartFacts)
		want   bool
	}{
		{"NoFarmAndNoEarlierStart", func(*farmcore.StartFacts) {}, true},
		{"NoFarmAndAStartARetryAgo", func(f *farmcore.StartFacts) { f.SinceLastStart = farmcore.StartRetry }, true},
		{"NoFarmAndARecentStart", func(f *farmcore.StartFacts) { f.SinceLastStart = time.Second }, false},
		{"AConnectedFarm", func(f *farmcore.StartFacts) { f.FarmConnected = true }, false},
		{"AListenerThatIsNotLive", func(f *farmcore.StartFacts) { f.Live = false }, false},
		{"ADrainingListener", func(f *farmcore.StartFacts) { f.Draining = true }, false},
		{"ALostFarmThatRedials", func(f *farmcore.StartFacts) { f.Redialing = true }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := waiting
			tt.change(&facts)

			if got := farmcore.StartDue(facts); got != tt.want {
				t.Errorf("StartDue(%+v) = %v; want %v", facts, got, tt.want)
			}
		})
	}
}

func TestListenRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	paired := farmcore.ListenFacts{InHub: true, FarmEnabled: true, ListenSet: true, Token: farmcore.TokenValid}
	tests := []struct {
		name   string
		change func(*farmcore.ListenFacts)
		want   farmcore.ListenBar
	}{
		{"APairedHubServes", func(*farmcore.ListenFacts) {}, farmcore.ListenServes},
		{"ADirectoryOutsideAHub", func(f *farmcore.ListenFacts) { *f = farmcore.ListenFacts{} }, farmcore.ListenOutsideHub},
		{"AnEmptyConfigFileOfAHubWithTheFarmOn", func(f *farmcore.ListenFacts) { f.ConfigEmpty = true }, farmcore.ListenConfigEmpty},
		{"TheFarmOff", func(f *farmcore.ListenFacts) { f.FarmEnabled, f.ListenSet = false, false }, farmcore.ListenFarmOff},
		{"NoListenAddress", func(f *farmcore.ListenFacts) { f.ListenSet = false }, farmcore.ListenUnpaired},
		{"NoListenAddressAndNoToken", func(f *farmcore.ListenFacts) { f.ListenSet, f.Token = false, farmcore.TokenUnreadable }, farmcore.ListenUnpaired},
		{"AnSSHTransportWithNoDestination", func(f *farmcore.ListenFacts) { f.ForwardUnset = true }, farmcore.ListenForwardUnset},
		{"AnUnreadableToken", func(f *farmcore.ListenFacts) { f.Token = farmcore.TokenUnreadable }, farmcore.ListenTokenUnreadable},
		{"ATruncatedOrNonHexToken", func(f *farmcore.ListenFacts) { f.Token = farmcore.TokenInvalid }, farmcore.ListenTokenInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := paired
			tt.change(&facts)

			if got := farmcore.ListenRefusal(facts); got != tt.want {
				t.Errorf("ListenRefusal(%+v) = %d; want %d", facts, got, tt.want)
			}
		})
	}
}

func TestListenerDrain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	current := farmcore.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}
	serving := farmcore.DrainFacts{
		FarmEnabled: true, Listen: "0.0.0.0:7", Bound: "0.0.0.0:7", BoundTokenDigest: "a", TokenDigest: "a", Provisioned: current,
	}
	tests := []struct {
		name   string
		change func(*farmcore.DrainFacts)
		want   farmcore.Drain
	}{
		{"NothingChanged", func(*farmcore.DrainFacts) {}, farmcore.DrainNone},
		{"AReplacedBinary", func(f *farmcore.DrainFacts) { f.Replaced = true }, farmcore.DrainReplaced},
		{"TheFarmTurnedOff", func(f *farmcore.DrainFacts) { f.FarmEnabled = false }, farmcore.DrainFarmOff},
		{"AnotherListenAddress", func(f *farmcore.DrainFacts) { f.Listen = "0.0.0.0:8" }, farmcore.DrainListenMoved},
		{"TheSSHTransportTurnedOn", func(f *farmcore.DrainFacts) { f.Forward = "ssh://lymfarm@farm.lan:2222" }, farmcore.DrainForwardMoved},
		{"AnotherSSHDestination", func(f *farmcore.DrainFacts) {
			f.Forward, f.BoundForward = "ssh://lymfarm@farm.lan:2222", "ssh://lymfarm@100.64.0.9:2222"
		}, farmcore.DrainForwardMoved},
		{"TheSameSSHDestination", func(f *farmcore.DrainFacts) {
			f.Forward, f.BoundForward = "ssh://lymfarm@farm.lan:2222", "ssh://lymfarm@farm.lan:2222"
		}, farmcore.DrainNone},
		{"AnotherToken", func(f *farmcore.DrainFacts) { f.TokenDigest = "b" }, farmcore.DrainTokenChanged},
		{"TheProvisionedAnchorToolchain", func(f *farmcore.DrainFacts) { f.Anchor = current }, farmcore.DrainNone},
		{"ARebuiltAnchorToolchain", func(f *farmcore.DrainFacts) {
			f.Anchor = farmcore.Toolchain{Language: "python", Version: "3.13.1+uv0.13.9"}
		}, farmcore.DrainToolchainMoved},
		{"AnAnchorToolchainTheListenerDidNotReadAtStart", func(f *farmcore.DrainFacts) {
			f.Provisioned, f.Anchor = farmcore.Toolchain{}, current
		}, farmcore.DrainToolchainUnread},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := serving
			tt.change(&facts)

			if got := farmcore.ListenerDrain(facts); got != tt.want {
				t.Errorf("ListenerDrain(%+v) = %d; want %d", facts, got, tt.want)
			}
		})
	}
}
