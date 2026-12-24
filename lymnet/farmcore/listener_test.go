// listener_test.go covers when a gate call starts the farm listener.
// It also covers when the listen verb serves, when a running listener drains and what a replacing start does.

package farmcore_test

import (
	"testing"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestMayStartListener(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	paired := farmcore.ListenerFacts{InHub: true, FarmEnabled: true, Paired: true}
	tests := []struct {
		name   string
		change func(*farmcore.ListenerFacts)
		want   bool
	}{
		{"ACallInAPairedHubMayStartIt", func(*farmcore.ListenerFacts) {}, true},
		{"ACallInAnUnpairedHubStartsNone", func(f *farmcore.ListenerFacts) { f.Paired = false }, false},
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

func TestListenRefusal(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	paired := farmcore.ListenFacts{InHub: true, FarmEnabled: true, Token: farmcore.TokenValid}
	tests := []struct {
		name   string
		change func(*farmcore.ListenFacts)
		want   farmcore.ListenBar
	}{
		{"APairedHubServes", func(*farmcore.ListenFacts) {}, farmcore.ListenServes},
		{"ADirectoryOutsideAHub", func(f *farmcore.ListenFacts) { *f = farmcore.ListenFacts{} }, farmcore.ListenOutsideHub},
		{"AnEmptyConfigFileOfAHubWithTheFarmOn", func(f *farmcore.ListenFacts) { f.ConfigEmpty = true }, farmcore.ListenConfigEmpty},
		{"TheFarmOff", func(f *farmcore.ListenFacts) { f.FarmEnabled = false }, farmcore.ListenFarmOff},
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
		{"AnotherConfigWithAnActiveRun", func(f *farmcore.ReplaceFacts) { f.ServesConfig, f.ActiveRuns = false, 1 }, farmcore.ReplaceLeave},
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
		FarmEnabled: true, BoundTokenDigest: "a", TokenDigest: "a", Provisioned: current,
	}
	tests := []struct {
		name   string
		change func(*farmcore.DrainFacts)
		want   farmcore.Drain
	}{
		{"NothingChanged", func(*farmcore.DrainFacts) {}, farmcore.DrainNone},
		{"AReplacedBinary", func(f *farmcore.DrainFacts) { f.Replaced = true }, farmcore.DrainReplaced},
		{"TheFarmTurnedOff", func(f *farmcore.DrainFacts) { f.FarmEnabled = false }, farmcore.DrainFarmOff},
		{"TheSameLivePeer", func(f *farmcore.DrainFacts) {
			f.Peers, f.BoundPeers = []string{"farm-a"}, []string{"farm-a"}
		}, farmcore.DrainNone},
		{"AnotherLivePeer", func(f *farmcore.DrainFacts) {
			f.Peers, f.BoundPeers = []string{"farm-b"}, []string{"farm-a"}
		}, farmcore.DrainPeerMoved},
		{"AFurtherLivePeer", func(f *farmcore.DrainFacts) {
			f.Peers, f.BoundPeers = []string{"farm-a", "farm-b"}, []string{"farm-a"}
		}, farmcore.DrainPeerMoved},
		{"TheLivePeersInAnotherOrder", func(f *farmcore.DrainFacts) {
			f.Peers, f.BoundPeers = []string{"farm-b", "farm-a"}, []string{"farm-a", "farm-b"}
		}, farmcore.DrainPeerMoved},
		{"NoLivePeerNow", func(f *farmcore.DrainFacts) { f.BoundPeers = []string{"farm-a"} }, farmcore.DrainNone},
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
