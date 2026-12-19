// listener_test.go covers when a gate call starts the farm listener or the farm's server, or pairs its hub.
// It also covers when the listen verb serves, when a running listener drains and what a replacing start does.

package farmcore_test

import (
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestMayStartListenerOrJoinFarm(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	paired := farmcore.ListenerFacts{InHub: true, FarmEnabled: true, ListenSet: true}
	tests := []struct {
		name      string
		change    func(*farmcore.ListenerFacts)
		wantStart bool
		wantJoin  bool
	}{
		{"ACallInAPairedHubMayStartIt", func(*farmcore.ListenerFacts) {}, true, false},
		{"ACallWithNoListenAddressMayPairTheHub", func(f *farmcore.ListenerFacts) { f.ListenSet = false }, false, true},
		{"ACallWithTheFarmOffStartsNone", func(f *farmcore.ListenerFacts) { f.FarmEnabled = false }, false, false},
		{"ACallWithTheFarmOffAndNoListenAddressPairsNone", func(f *farmcore.ListenerFacts) { f.FarmEnabled, f.ListenSet = false, false }, false, false},
		{"ACallInAPlainWorktreeStartsNone", func(f *farmcore.ListenerFacts) { f.Plain = true }, false, false},
		{"ACallInAPlainWorktreeWithNoListenAddressPairsNone", func(f *farmcore.ListenerFacts) { f.Plain, f.ListenSet = true, false }, false, false},
		{"ACallOutsideAHubStartsNone", func(f *farmcore.ListenerFacts) { f.InHub = false }, false, false},
		{"ACallOutsideAHubWithNoListenAddressPairsNone", func(f *farmcore.ListenerFacts) { f.InHub, f.ListenSet = false, false }, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := paired
			tt.change(&facts)

			if got := farmcore.MayStartListener(facts); got != tt.wantStart {
				t.Errorf("MayStartListener(%+v) = %v; want %v", facts, got, tt.wantStart)
			}
			if got := farmcore.MayJoinFarm(facts); got != tt.wantJoin {
				t.Errorf("MayJoinFarm(%+v) = %v; want %v", facts, got, tt.wantJoin)
			}
		})
	}
}

func TestJoinDue(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	// A paired machine and a hub no gate call ever paired: the longest possible span back.
	waiting := farmcore.JoinFacts{MachinePaired: true, SinceLastJoin: time.Duration(1<<63 - 1)}
	tests := []struct {
		name   string
		change func(*farmcore.JoinFacts)
		want   bool
	}{
		{"APairedMachineAndNoEarlierPairing", func(*farmcore.JoinFacts) {}, true},
		{"APairedMachineAndAPairingARetryAgo", func(f *farmcore.JoinFacts) { f.SinceLastJoin = farmcore.JoinRetry }, true},
		{"APairedMachineAndARecentPairing", func(f *farmcore.JoinFacts) { f.SinceLastJoin = time.Minute }, false},
		{"NoPairedFarmMachine", func(f *farmcore.JoinFacts) { f.MachinePaired = false }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := waiting
			tt.change(&facts)

			if got := farmcore.JoinDue(facts); got != tt.want {
				t.Errorf("JoinDue(%+v) = %v; want %v", facts, got, tt.want)
			}
		})
	}
}

func TestStartDue(t *testing.T) {
	tiercheck.Require(t, 0)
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
	tiercheck.Require(t, 0)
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

func TestReplaceListener(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	current := farmcore.ReplaceFacts{FarmOn: true, Live: true, ServesConfig: true, RecordedBinary: "new", InstalledBinary: "new"}
	tests := []struct {
		name   string
		change func(*farmcore.ReplaceFacts)
		want   farmcore.Replace
	}{
		{"TheFarmOff", func(f *farmcore.ReplaceFacts) { f.FarmOn, f.RecordedBinary = false, "old" }, farmcore.ReplaceNothing},
		{"NoLiveListener", func(f *farmcore.ReplaceFacts) { f.Live, f.RecordedBinary = false, "old" }, farmcore.ReplaceStart},
		{"TheInstalledBinaryOnTheConfig", func(f *farmcore.ReplaceFacts) { f.ActiveRuns = 1 }, farmcore.ReplaceStart},
		{"TheOldBinaryWithNoActiveRun", func(f *farmcore.ReplaceFacts) { f.RecordedBinary = "old" }, farmcore.ReplaceEndAndStart},
		{"ARecordWithNoBinaryDigest", func(f *farmcore.ReplaceFacts) { f.RecordedBinary = "" }, farmcore.ReplaceEndAndStart},
		{"AnotherConfigWithNoActiveRun", func(f *farmcore.ReplaceFacts) { f.ServesConfig = false }, farmcore.ReplaceEndAndStart},
		{"TheOldBinaryWithAnActiveRun", func(f *farmcore.ReplaceFacts) { f.RecordedBinary, f.ActiveRuns = "old", 1 }, farmcore.ReplaceLeave},
		{"AnotherAddressWithAnActiveRun", func(f *farmcore.ReplaceFacts) { f.ServesConfig, f.ActiveRuns = false, 1 }, farmcore.ReplaceLeave},
		{"AFarmAwaitingTheReleaseWithNoActiveRun", func(f *farmcore.ReplaceFacts) { f.AwaitsOwnRelease = true }, farmcore.ReplaceEndAndStart},
		{"AFarmAwaitingTheReleaseWithAnActiveRun", func(f *farmcore.ReplaceFacts) { f.AwaitsOwnRelease, f.ActiveRuns = true, 1 }, farmcore.ReplaceLeave},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := current
			tt.change(&facts)

			if got := farmcore.ReplaceListener(facts); got != tt.want {
				t.Errorf("ReplaceListener(%+v) = %d; want %d", facts, got, tt.want)
			}
		})
	}
}

func TestListenerDrain(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	current := farmcore.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}
	serving := farmcore.DrainFacts{
		FarmEnabled: true, Listen: "0.0.0.0:7", Bound: "0.0.0.0:7", BoundTokenDigest: "a", TokenDigest: "a", Provisioned: current,
	}
	dialing := farmcore.PeerLink{Peer: "farm-a"}
	overSSH := farmcore.PeerLink{Peer: "farm-a", Destination: "ssh://lymfarm@farm.lan:2222"}
	movedSSH := farmcore.PeerLink{Peer: "farm-a", Destination: "ssh://lymfarm@100.64.0.9:2222"}
	tests := []struct {
		name   string
		change func(*farmcore.DrainFacts)
		want   farmcore.Drain
	}{
		{"NothingChanged", func(*farmcore.DrainFacts) {}, farmcore.DrainNone},
		{"AReplacedBinary", func(f *farmcore.DrainFacts) { f.Replaced = true }, farmcore.DrainReplaced},
		{"TheFarmTurnedOff", func(f *farmcore.DrainFacts) { f.FarmEnabled = false }, farmcore.DrainFarmOff},
		{"AnotherListenAddress", func(f *farmcore.DrainFacts) { f.Listen = "0.0.0.0:8" }, farmcore.DrainListenMoved},
		{"TheSSHTransportTurnedOn", func(f *farmcore.DrainFacts) {
			f.Links, f.BoundLinks = []farmcore.PeerLink{overSSH}, []farmcore.PeerLink{dialing}
		}, farmcore.DrainForwardMoved},
		{"AnotherSSHDestination", func(f *farmcore.DrainFacts) {
			f.Links, f.BoundLinks = []farmcore.PeerLink{overSSH}, []farmcore.PeerLink{movedSSH}
		}, farmcore.DrainForwardMoved},
		{"TheSameSSHDestination", func(f *farmcore.DrainFacts) {
			f.Links, f.BoundLinks = []farmcore.PeerLink{overSSH}, []farmcore.PeerLink{overSSH}
		}, farmcore.DrainNone},
		{"AnotherLivePeer", func(f *farmcore.DrainFacts) {
			f.Links, f.BoundLinks = []farmcore.PeerLink{{Peer: "farm-b"}}, []farmcore.PeerLink{dialing}
		}, farmcore.DrainPeerMoved},
		{"AFurtherLivePeer", func(f *farmcore.DrainFacts) {
			f.Links, f.BoundLinks = []farmcore.PeerLink{dialing, {Peer: "farm-b"}}, []farmcore.PeerLink{dialing}
		}, farmcore.DrainPeerMoved},
		{"TheLivePeersInAnotherOrder", func(f *farmcore.DrainFacts) {
			f.Links, f.BoundLinks = []farmcore.PeerLink{{Peer: "farm-b"}, dialing}, []farmcore.PeerLink{dialing, {Peer: "farm-b"}}
		}, farmcore.DrainPeerMoved},
		{"NoLivePeerNow", func(f *farmcore.DrainFacts) { f.BoundLinks = []farmcore.PeerLink{dialing} }, farmcore.DrainNone},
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
