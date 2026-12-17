// farm_test.go covers the parts of `lym gate farm` that need no hub and spawn nothing.

package gatecli

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf16"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/peerengine"
)

// TestFarmStartRepinRefuses pins the refusals of a start asked to repin, which come before any hub is resolved.
// A tented start is refused before anything else is read, repin or not.
// It sets the process's environment through t.Setenv, so it does not run in parallel.
func TestFarmStartRepinRefuses(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		tentEnv string
		want    []string
	}{
		{"InsideATent", "1", []string{"inside a tent", "host shell"}},
		{"OnAMachineThatTrustsNoKey", "", []string{"lym machine release key", "lym machine release trust"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tenting.InsideEnv, tt.tentEnv)
			t.Setenv(standalonestate.StateHomeEnv, t.TempDir())
			var out bytes.Buffer

			code := runFarmStart(context.Background(), &out, true)

			if code == 0 {
				t.Errorf("runFarmStart(repin) = 0; want a refusal, output %q", out.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("runFarmStart(repin) output = %q; want it to name %q", out.String(), want)
				}
			}
		})
	}
}

func TestEnsureFarmToken(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "farm", "token")
	want := bytes.Repeat([]byte{0xab}, 32)

	got, err := ensureFarmToken(path, bytes.NewReader(want))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("ensureFarmToken() = %x, %v; want %x", got, err, want)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != strings.Repeat("ab", 32) {
		t.Errorf("token file = %q, %v; want 64 hex digits of ab", data, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 && filepath.Separator == '/' {
		t.Errorf("token file mode = %o; want 600", mode)
	}

	again, err := ensureFarmToken(path, iotest.ErrReader(errors.New("a second token was drawn")))
	if err != nil || !bytes.Equal(again, want) {
		t.Errorf("second ensureFarmToken() = %x, %v; want %x", again, err, want)
	}

	if err := os.WriteFile(path, []byte("abab"), 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := ensureFarmToken(path, iotest.ErrReader(errors.New("a token was drawn over a corrupt file")))
	if corrupt != nil || err == nil || !strings.Contains(err.Error(), path+" holds no farm token; way forward: remove that file") {
		t.Errorf("ensureFarmToken() of a corrupt file = %x, %v; want a refusal naming the file to remove", corrupt, err)
	}
}

// A record naming a running process is not enough: the listener holds its lock while it runs.
// The listener here runs in the test's process, which goes on after the listener ends.
func TestFarmStatusReadsALiveListenerByItsLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// below are directories under the hub, which can push the socket path past its limit.
		below string
		// socketCause is what the socket cause names; empty means the socket listens.
		socketCause string
		// reason is what the reason of the running listener names.
		reason string
	}{
		{"ASocketThatListens", "h", "", "no farm is connected"},
		{"ASocketPathPastTheLimit", strings.Repeat("d", 108), "hub path", "hub path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := lymtemp.MkdirTemp("h")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove the hub directory: %v", err)
				}
			})
			location := &lymcwd.Location{HubPath: filepath.Join(dir, tt.below)}
			var opts farmlisten.Options
			var stop func()
			// status is the farm object, with up, reason and socket_cause checked and taken out.
			status := func(reason string) map[string]any {
				t.Helper()
				got, err := farmStatus(location)
				if err != nil {
					t.Fatalf("farmStatus() error = %v", err)
				}
				gotReason, _ := got["reason"].(string)
				cause, _ := got["socket_cause"].(string)
				if got["up"] != false || !strings.Contains(gotReason, reason) || !strings.Contains(cause, tt.socketCause) || (tt.socketCause == "" && cause != "") {
					t.Errorf("farmStatus() = %v; want it down for %q with a socket cause naming %q", got, reason, tt.socketCause)
				}
				delete(got, "up")
				delete(got, "reason")
				delete(got, "socket_cause")
				return got
			}
			opts, stop = farmkit.StartOnFreePort(t, farmPaths(location))
			want := map[string]any{"address": opts.Addr, "live": true, "farms": []map[string]any{}}
			if got := status(tt.reason); !reflect.DeepEqual(got, want) {
				t.Errorf("farmStatus() of a running listener = %v; want %v", got, want)
			}

			stop()

			want["live"] = false
			if got := status("next `lym gate test` call"); !reflect.DeepEqual(got, want) {
				t.Errorf("farmStatus() of an ended listener = %v; want %v", got, want)
			}
		})
	}
}

func TestFarmStatusNamesTheHoldOfTheFarmsQueue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		hold string
	}{
		{"AQueueReportWithAHold", "trim: the caches hold 9000 MB, over their bound of 8192 MB"},
		{"AQueueReportWithNoHold", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := lymtemp.MkdirTemp("h")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove the hub directory: %v", err)
				}
			})
			location := &lymcwd.Location{HubPath: filepath.Join(dir, "h")}
			paths := farmPaths(location)
			farmkit.StartOnFreePort(t, paths)
			record, found, err := farmlisten.ReadState(paths)
			if err != nil || !found {
				t.Fatalf("ReadState() = %v, %v; want the listener's record", found, err)
			}
			// The listener rewrites its record only when a farm connects or its queue changes, which no farm does here.
			record.Farms = []farmlisten.Farm{{Machine: "farm-one", Protocol: farmwire.ProtocolVersion, Slots: 2}}
			record.Queue = &farmwire.QueueReport{Slots: 2, Hold: tt.hold}
			if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
				t.Fatal(err)
			}

			got, err := farmStatus(location)

			if err != nil || got["up"] != true {
				t.Fatalf("farmStatus() = %v, %v; want a farm that is up", got, err)
			}
			hold, present := got["hold"]
			if present != (tt.hold != "") || (present && hold != tt.hold) {
				t.Errorf("farmStatus() hold = %v, present %v; want %q, present only when the queue report holds one", hold, present, tt.hold)
			}
		})
	}
}

// A listener's record is read as the listener wrote it, at a clock the row sets, with a start stamp where a row says so.
func TestListenerLeaserFarm_ACallThatAsksForTheFarmAwaitsAnExpectedDial(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		asksForFarm bool
		// chosen says the leaser asks the hub's chosen peer, whose server a gate call starts over SSH.
		chosen bool
		// readAfter is how long after the listener started the reading is taken.
		readAfter time.Duration
		// startAgo is how long before the reading a gate call started the farm's server over SSH; 0 means none did.
		startAgo time.Duration
		// want is what the error holds, and wantExpected says it wraps errFarmExpected.
		want         string
		wantExpected bool
	}{
		{"AFreshListenerAwaitsItsFirstDialOfAnyPeer", true, false, 0, 0, "the farm listener started at", true},
		{"ACallThatDoesNotAskForTheFarmFindsNoFarm", false, true, 0, time.Second, "no farm is connected", false},
		{"ARecentStartOverSSHIsAwaitedByTheChosenPeer", true, true, farmlisten.FirstDialGrace, time.Second, "a start of the farm's server over SSH began at", true},
		{"ARecentStartOverSSHIsNotAwaitedByAPeerItNeverStarted", true, false, farmlisten.FirstDialGrace, time.Second, "no farm is connected", false},
		{"AStartARetryAgoIsNotAwaited", true, true, farmlisten.FirstDialGrace, farmcore.StartRetry, "no farm is connected", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := lymtemp.MkdirTemp("h")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove the hub directory: %v", err)
				}
			})
			location := &lymcwd.Location{HubPath: filepath.Join(dir, "h")}
			paths := farmPaths(location)
			farmkit.StartOnFreePort(t, paths)
			readAt := time.Now().Add(tt.readAfter)
			if tt.startAgo != 0 {
				stamp := farmStartStamp(paths)
				if err := os.WriteFile(stamp, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				at := readAt.Add(-tt.startAgo)
				if err := os.Chtimes(stamp, at, at); err != nil {
					t.Fatal(err)
				}
			}

			leaser := listenerLeaser{location: location, asksForFarm: tt.asksForFarm, chosen: tt.chosen, now: func() time.Time { return readAt }}
			_, err = leaser.Farm()

			if err == nil || !strings.Contains(err.Error(), tt.want) || errors.Is(err, errFarmExpected) != tt.wantExpected {
				t.Errorf("Farm() error = %v; want one holding %q that wraps errFarmExpected: %v", err, tt.want, tt.wantExpected)
			}
		})
	}
}

func TestListenerLeaserFarm_ADrainingOrAbsentListenerIsPending(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// draining starts a listener and marks its record draining; otherwise no listener runs.
		draining bool
	}{
		{"AListenerThatDrains", true},
		{"NoListenerAtAll", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := lymtemp.MkdirTemp("h")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Errorf("remove the hub directory: %v", err)
				}
			})
			location := &lymcwd.Location{HubPath: filepath.Join(dir, "h")}
			paths := farmPaths(location)
			if tt.draining {
				farmkit.StartOnFreePort(t, paths)
				record, found, err := farmlisten.ReadState(paths)
				if err != nil || !found {
					t.Fatalf("ReadState() = %v, %v; want the listener's record", found, err)
				}
				record.Draining, record.DrainCause = true, "the live peers changed"
				if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
					t.Fatal(err)
				}
			}

			_, err = listenerLeaser{location: location, now: time.Now}.Farm()

			if !errors.Is(err, errListenerPending) {
				t.Errorf("Farm() error = %v; want one wrapping errListenerPending", err)
			}
		})
	}
}

func TestFarmStatusOfARecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	connected := []farmlisten.Farm{{Machine: "farm-one", Protocol: farmwire.ProtocolVersion, Slots: 2}}
	refused := &farmlisten.RefusedFarm{Machine: "farm-two", At: at}
	queue := &farmwire.QueueReport{
		Slots:   2,
		Holders: []farmwire.QueueHolder{{Worktree: "/hub/prime", Tier: "tier0", Since: at, ExpectedSeconds: 100}},
		Queued:  []farmwire.QueueHolder{{Worktree: "/hub/other", Tier: "tier1"}},
	}
	tests := []struct {
		name   string
		record farmlisten.State
		live   bool
		// reason is what the down reason holds; empty means the farm is up.
		reason      string
		wantFarms   int
		wantRefused bool
		// wantQueue is the queued count of a farm that is up.
		wantQueue int
	}{
		{"ALiveListenerWithTheFarmsQueue", farmlisten.State{Farms: connected, Queue: queue, Refused: refused}, true, "", 1, true, 1},
		{"ADrainingListenerIsDownForItsCause", farmlisten.State{Farms: connected, Draining: true, DrainCause: "the farm key is off", Refused: refused}, true,
			"the farm listener is draining: the farm key is off", 1, true, 0},
		{"AListenerThatIsNotLiveShowsNoFarmAndNoRefusal", farmlisten.State{Farms: connected, Refused: refused}, false,
			"next `lym gate test` call", 0, false, 0},
		{"ALiveListenerWithNoFarm", farmlisten.State{Refused: refused}, true, "no farm is connected", 0, true, 0},
		{"ABindFailureNamesItsCause", farmlisten.State{BindCause: "cannot listen on 0.0.0.0:7"}, true, "cannot listen on 0.0.0.0:7", 0, false, 0},
		{"AnSSHForwardWhoseSessionEndedNamesItsCause",
			farmlisten.State{Forward: &farmlisten.ForwardState{Destination: "farm.lan", Cause: "the SSH session to farm.lan ended"}}, true,
			"the SSH session to farm.lan ended", 0, false, 0},
		{"AFurtherPeerThatIsDownAddsItsEntry", farmlisten.State{Farms: connected, Queue: queue, Refused: refused, Peer: "farm-a",
			Others: []farmlisten.Link{{Peer: "farm-b"}}}, true, "", 1, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := farmStatusOf(tt.record, tt.live)
			reason, _ := got["reason"].(string)
			if up := got["up"] == true; up != (tt.reason == "") || !strings.Contains(reason, tt.reason) {
				t.Errorf("farmStatusOf() up = %v, reason %q; want a reason holding %q", got["up"], reason, tt.reason)
			}
			if farms := got["farms"].([]map[string]any); len(farms) != tt.wantFarms {
				t.Errorf("farmStatusOf() farms = %v; want %d", farms, tt.wantFarms)
			}
			shown, _ := got["refused"].(map[string]any)
			if (shown != nil) != tt.wantRefused || (shown != nil && shown["way_forward"] != "stop the farm server on that machine, or end the connected one") {
				t.Errorf("farmStatusOf() refused = %v; want shown %v with its way forward", shown, tt.wantRefused)
			}
			forward, _ := got["forward"].(map[string]any)
			cause, _ := forward["cause"].(string)
			if want := tt.record.Forward; (forward != nil) != (want != nil) ||
				(want != nil && (forward["destination"] != want.Destination || forward["up"] != want.Up || cause != want.Cause)) {
				t.Errorf("farmStatusOf() forward = %v; want the record's forward %+v", forward, want)
			}
			others, _ := got["others"].([]map[string]any)
			if len(others) != len(tt.record.Others) {
				t.Errorf("farmStatusOf() others = %v; want one per further peer of %+v", others, tt.record.Others)
			}
			for _, other := range others {
				why, _ := other["reason"].(string)
				if other["peer"] != "farm-b" || other["up"] != false || !strings.Contains(why, "no farm is connected") {
					t.Errorf("farmStatusOf() others entry = %v; want farm-b down with no farm connected", other)
				}
			}
			if tt.reason != "" {
				return
			}
			holders := got["holders"].([]map[string]any)
			if got["queue"] != tt.wantQueue || got["slots"] != 2 || len(holders) != 1 ||
				holders[0]["host"] != "farm-one" || holders[0]["worktree"] != "/hub/prime" || holders[0]["tier"] != "tier0" ||
				holders[0]["expected_seconds"] != 100 || holders[0]["started"] != at.Format(time.RFC3339) {
				t.Errorf("farmStatusOf() = %v; want its slots, the one holder on farm-one and %d queued", got, tt.wantQueue)
			}
		})
	}
}

func TestRereadListenerConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	last := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: "0.0.0.0:7"}}
	template := gateslot.FarmConfig{
		Enabled: false, Listen: "", Transport: gateslot.FarmTransportDirect, Packages: []string{"gcc", "git", "tmux", "jq"}, Toolchains: []string{}, TierParallel: map[string]map[string]int{}, Peers: []string{},
	}
	tests := []struct {
		name    string
		hubFile string
		// machineFile is the machine layer's file; empty leaves it absent.
		machineFile string
		want        gateslot.FarmConfig
	}{
		{"AReadableFileIsRead", gateslot.ConfigTemplate(), "", template},
		{"AnEmptyFileKeepsTheLast", "", "", last.Farm},
		{"AWhitespaceFileKeepsTheLast", "\n  \n", "", last.Farm},
		{"AnUnparseableFileKeepsTheLast", "farm: [\n", "", last.Farm},
		{"AnEmptyMachineFileKeepsTheLast", gateslot.ConfigTemplate(), "\n", last.Farm},
		{"ACommentOnlyMachineFileIsRead", gateslot.ConfigTemplate(), "# no key\n", template},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
			hubFile := configengine.ConfigFile(dirs.Board, configModule)
			if err := os.MkdirAll(filepath.Dir(hubFile), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hubFile, []byte(tt.hubFile), 0o644); err != nil {
				t.Fatal(err)
			}
			if tt.machineFile != "" {
				machineFile := configengine.MachineFile(dirs.Board, configModule)
				if err := os.MkdirAll(filepath.Dir(machineFile), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(machineFile, []byte(tt.machineFile), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if got := rereadListenerConfig(dirs, last).Farm; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rereadListenerConfig().Farm = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestListenerDrainCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const bound = "0.0.0.0:7"
	paired := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: bound, SSH: "ssh://lymfarm@farm.lan:2222", Transport: gateslot.FarmTransportDirect}}
	disabled, moved := paired, paired
	disabled.Farm.Enabled = false
	moved.Farm.Listen = "0.0.0.0:8"
	current := farmwire.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}
	unread := farmwire.Toolchain{}
	tests := []struct {
		name     string
		replaced bool
		cfg      gateslot.Config
		digest   string
		// provisioned is the toolchain the listener read as it started; one of no language was not read.
		provisioned farmwire.Toolchain
		// anchor is the toolchain the anchor worktree resolves to now; one of no language is not read yet.
		anchor farmwire.Toolchain
		// want is what the cause names; empty means no drain.
		want string
	}{
		{"AReplacedBinary", true, paired, "a", current, unread, "binary was replaced"},
		{"TheFarmTurnedOff", false, disabled, "a", current, unread, "gate.farm.enabled"},
		{"AnotherListenAddress", false, moved, "a", current, unread, "gate.farm.listen"},
		{"AnotherToken", false, paired, "b", current, unread, filepath.Join(".lym", "farm", "token")},
		{"ARebuiltAnchorToolchain", false, paired, "a", current, farmwire.Toolchain{Language: "python", Version: "3.13.1+uv0.13.9"},
			`resolves its python toolchain to 3.13.1+uv0.13.9, not to the "3.12.7+uv0.13.9" the listener provisions`},
		{"TheProvisionedAnchorToolchain", false, paired, "a", current, current, ""},
		{"NothingChanged", false, paired, "a", current, unread, ""},
		{"AnAnchorToolchainTheListenerDidNotReadAtStart", false, paired, "a", unread, current,
			"the hub's anchor worktree now resolves its python toolchain to 3.12.7+uv0.13.9, which the listener did not read as it started"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			drains, cause := listenerDrainCause(tt.replaced, tt.cfg, bound, nil, nil, "a", tt.digest, tt.provisioned, tt.anchor)
			if drains != (tt.want != "") || !strings.Contains(cause, tt.want) || (tt.want == "" && cause != "") {
				t.Errorf("listenerDrainCause() = %v, %q; want a cause naming %q", drains, cause, tt.want)
			}
		})
	}
	dialing := farmcore.PeerLink{Peer: "farm-a"}
	overSSH := farmcore.PeerLink{Peer: "farm-a", Destination: "ssh://lymfarm@farm.lan:2222"}
	linkTests := []struct {
		name       string
		links      []farmcore.PeerLink
		boundLinks []farmcore.PeerLink
		// want is what the cause names; empty means no drain.
		want string
	}{
		{"AnotherLivePeer", []farmcore.PeerLink{{Peer: "farm-b"}}, []farmcore.PeerLink{dialing}, "live peers are now farm-b"},
		{"AFurtherLivePeer", []farmcore.PeerLink{dialing, {Peer: "farm-b"}}, []farmcore.PeerLink{dialing}, "live peers are now farm-a, farm-b"},
		{"AnotherSSHSession", []farmcore.PeerLink{overSSH}, []farmcore.PeerLink{dialing}, "another SSH session"},
		{"NoLivePeerNow", nil, []farmcore.PeerLink{dialing}, ""},
	}
	for _, tt := range linkTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			drains, cause := listenerDrainCause(false, paired, bound, tt.boundLinks, tt.links, "a", "a", current, unread)
			if drains != (tt.want != "") || !strings.Contains(cause, tt.want) || (tt.want == "" && cause != "") {
				t.Errorf("listenerDrainCause() = %v, %q; want a cause naming %q", drains, cause, tt.want)
			}
		})
	}
}

func TestServesLinks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const destination = "ssh://lymfarm@farm.lan:2222"
	direct := gateslot.Config{Farm: gateslot.FarmConfig{Transport: gateslot.FarmTransportDirect}}
	overSSH := gateslot.Config{Farm: gateslot.FarmConfig{Transport: gateslot.FarmTransportSSH}}
	farmUser := farmcore.PeerEntry{Name: "farm-a", Destination: destination}
	ownUser := farmcore.PeerEntry{Name: "own", OwnUser: true}
	tests := []struct {
		name   string
		record farmlisten.State
		cfg    gateslot.Config
		peer   farmcore.PeerChoice
		want   bool
	}{
		{"AHubWithNoLivePeerIsServedByAnyListener", farmlisten.State{Peer: "farm-b"}, overSSH, farmcore.PeerChoice{}, true},
		{"AFarmUserPeerAndItsForward", farmlisten.State{Peer: "farm-a", Forward: &farmlisten.ForwardState{Destination: destination}}, overSSH,
			farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser}}, true},
		{"AFarmUserPeerUnderTheDirectTransportHasNoForward", farmlisten.State{Peer: "farm-a"}, direct,
			farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser}}, true},
		{"AFarmUserPeerWhoseForwardMoved", farmlisten.State{Peer: "farm-a", Forward: &farmlisten.ForwardState{Destination: "ssh://lymfarm@other:2222"}}, overSSH,
			farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser}}, false},
		{"AnOwnUserPeerHasNoForward", farmlisten.State{Peer: "own"}, overSSH, farmcore.PeerChoice{Live: []farmcore.PeerEntry{ownUser}}, true},
		{"AFurtherPeerAfterTheFirst", farmlisten.State{Peer: "farm-a", Forward: &farmlisten.ForwardState{Destination: destination}, Others: []farmlisten.Link{{Peer: "own"}}}, overSSH,
			farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser, ownUser}}, true},
		{"AFurtherPeerTheListenerDoesNotHold", farmlisten.State{Peer: "farm-a", Forward: &farmlisten.ForwardState{Destination: destination}}, overSSH,
			farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser, ownUser}}, false},
		{"AListenerThatHoldsAnyFarm", farmlisten.State{}, overSSH, farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := servesLinks(tt.record, tt.cfg, tt.peer); got != tt.want {
				t.Errorf("servesLinks() = %v; want %v", got, tt.want)
			}
		})
	}
}

// listenPort opens a wildcard listener and returns it with its address.
func listenPort(t *testing.T) (net.Listener, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener, net.JoinHostPort("0.0.0.0", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
}

func TestPickListenAddress(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bind := func(address string) (net.Listener, error) { return net.Listen("tcp", address) }
	noBind := func(address string) (net.Listener, error) {
		return nil, errors.New("a held address was bound: " + address)
	}
	freeListener, free := listenPort(t)
	freeListener.Close()
	_, taken := listenPort(t)
	_, takenPort, err := net.SplitHostPort(taken)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		written string
		asked   string
		// fallback is the host taken when neither written nor asked names one.
		fallback    string
		held        bool
		bind        func(string) (net.Listener, error)
		wantChanged bool
		// wantHost is the host of a changed address.
		wantHost string
	}{
		{"Empty", "", "", "0.0.0.0", false, bind, true, "0.0.0.0"},
		{"EmptyTakesTheFallbackHost", "", "", "127.0.0.1", false, bind, true, "127.0.0.1"},
		{"FreePortKept", free, "", "127.0.0.1", false, bind, false, ""},
		{"HeldByTheListenerKept", taken, "", "0.0.0.0", true, noBind, false, ""},
		{"PortTakenByAnother", taken, "", "127.0.0.1", false, bind, true, "0.0.0.0"},
		{"PortTakenOnOneHostKeepsTheHost", net.JoinHostPort("127.0.0.1", takenPort), "", "0.0.0.0", false, bind, true, "127.0.0.1"},
		{"AskedHostReplacesTheWrittenOne", free, "127.0.0.1", "0.0.0.0", true, bind, true, "127.0.0.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			address, changed, err := pickListenAddress(tt.written, tt.asked, tt.fallback, tt.held, tt.bind)
			if err != nil || changed != tt.wantChanged {
				t.Fatalf("pickListenAddress(%q, %q) = %q, %v, %v; want changed %v", tt.written, tt.asked, address, changed, err, tt.wantChanged)
			}
			if !tt.wantChanged {
				if address != tt.written {
					t.Errorf("pickListenAddress(%q, %q) = %q; want it kept", tt.written, tt.asked, address)
				}
				return
			}
			host, port, err := net.SplitHostPort(address)
			if err != nil || host != tt.wantHost || port == "0" || address == tt.written {
				t.Errorf("pickListenAddress(%q, %q) = %q; want %s with a new port", tt.written, tt.asked, address, tt.wantHost)
			}
		})
	}
}

func TestWriteMachineKey(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
	hubFile := configengine.ConfigFile(dirs.Board, configModule)
	if err := os.MkdirAll(filepath.Dir(hubFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hubFile, []byte(gateslot.ConfigTemplate()), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeMachineKey(dirs, gateslot.FarmListenKey, "0.0.0.0:41234"); err != nil {
		t.Fatalf("writeMachineKey() error = %v", err)
	}

	cfg, err := gateslot.LoadConfig(dirs)
	if err != nil || cfg.Farm.Listen != "0.0.0.0:41234" {
		t.Errorf("LoadConfig().Farm.Listen = %q, %v; want 0.0.0.0:41234", cfg.Farm.Listen, err)
	}
	machineFile, _ := configengine.LayerFile(dirs, gateslot.ConfigSpec(), configengine.LayerMachine)
	data, err := os.ReadFile(machineFile)
	if err != nil || !strings.Contains(string(data), "0.0.0.0:41234") {
		t.Errorf("machine file = %q, %v; want it to hold the address", data, err)
	}
}

func TestNewFarmPairing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	want := farmwire.Pairing{
		Hub: "ab", Token: "0a0b", SHA256: "feed", HandshakeVersion: farmwire.HandshakeVersion,
		InstallDir: lymdirs.FarmInstallDir, Candidates: []string{"neve:41000", "192.168.1.5:41000"},
		Peer: "osl46", Origin: "https://example.com/hub.git", Row: "go",
	}

	got := newFarmPairing("ab", "osl46", "https://example.com/hub.git", "go", []byte{0x0a, 0x0b}, "feed", []string{"neve:41000", "192.168.1.5:41000"})

	if !reflect.DeepEqual(got, want) {
		t.Errorf("newFarmPairing() = %+v; want %+v", got, want)
	}
}

// writeSenderRecord makes the peer record of the machine whose state home is stateHome approve peers and no other.
func writeSenderRecord(t *testing.T, stateHome string, peers ...peerengine.Peer) {
	t.Helper()
	farmkit.WriteSenderRecord(t, filepath.Join(stateHome, "lym"), peers...)
}

func TestListenerLeaserFarm_AFarmOfAnotherPeerThanTheChosenOneIsRefused(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir, err := lymtemp.MkdirTemp("h")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove the hub directory: %v", err)
		}
	})
	location := &lymcwd.Location{HubPath: filepath.Join(dir, "h")}
	paths := farmPaths(location)
	farmkit.StartOnFreePort(t, paths)
	record, found, err := farmlisten.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("ReadState() = %v, %v; want the listener's record", found, err)
	}
	// The listener rewrites its record only when a farm connects or its queue changes, which no farm does here.
	record.Farms = []farmlisten.Farm{{Machine: "farm-one", Peer: "farm-a", Slots: 2}}
	if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
		t.Fatal(err)
	}

	_, err = listenerLeaser{location: location, peer: "farm-b", now: time.Now}.Farm()

	if err == nil || !strings.Contains(err.Error(), `started as peer "farm-a", and the run asks the peer farm-b`) {
		t.Errorf("Farm() error = %v; want one naming the connected peer and the chosen one", err)
	}

	record.Farms[0].Peer = ""
	if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
		t.Fatal(err)
	}
	_, err = listenerLeaser{location: location, peer: "farm-b", now: time.Now}.Farm()
	if err == nil || !strings.Contains(err.Error(), "names no peer") || !strings.Contains(err.Error(), "lym gate farm start") {
		t.Errorf("Farm() error of a farm that names no peer = %v; want it refused naming the start", err)
	}
}

func TestLocalPickLineOfAFarmWithNoSlotNamesNoWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	line := localPickLine(tierRun{}, &gateslot.ChoiceRecord{FarmHost: "septim", FarmWaitSec: gateslot.NoSlotWait.Seconds()})
	if !strings.Contains(line, "septim has no slot") || strings.Contains(line, "8760h") {
		t.Errorf("localPickLine() = %q; want it to say the farm has no slot and name no wait", line)
	}
}

// TestChoosePeerFarm sets the process's environment through t.Setenv, so it does not run in parallel.
func TestChoosePeerFarm(t *testing.T) {
	tiergate.Require(t, 0)
	const septim = "ssh://lymfarm@septim:2222"
	const other = "ssh://lymfarm@other:2222"
	approved := []peerengine.Peer{{Name: "test-peer", SSH: septim, Mode: peerengine.ModeFarmUser}}
	tests := []struct {
		name string
		// peers are the record's approved peers, nil for no record; unreadable then takes the record's permissions.
		unreadable bool
		peers      []peerengine.Peer
		farm       gateslot.FarmConfig
		// wantSSH is the destination the farm paths start at.
		wantSSH string
		wantBar farmcore.PeerBar
		// wantRecordError says the choice names why the record could not be read.
		wantRecordError bool
	}{
		{"AnApprovedPeerNamedByGateFarmPeersReplacesAnEmptySSH", false, approved, gateslot.FarmConfig{Peers: []string{"test-peer"}}, septim, farmcore.PeerChosen, false},
		{"AnApprovedPeerAtGateFarmSSHKeepsIt", false, approved, gateslot.FarmConfig{SSH: septim}, septim, farmcore.PeerChosen, false},
		{"NoApprovedPeerLeavesTheSSHDestination", false, nil, gateslot.FarmConfig{SSH: other, Peers: []string{"test-peer"}}, other, farmcore.PeerNoneApproved, false},
		{"AnUnreadableRecordReadsAsNoApprovedPeer", true, approved, gateslot.FarmConfig{SSH: other}, other, farmcore.PeerNoneApproved, true},
		{"AnOwnUserPeerLeavesTheSSHDestinationEmpty", false, []peerengine.Peer{{Name: "test-peer", SSH: septim, Mode: peerengine.ModeOwnUser}},
			gateslot.FarmConfig{SSH: septim, Peers: []string{"test-peer"}}, "", farmcore.PeerChosen, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateHome := t.TempDir()
			t.Setenv(standalonestate.StateHomeEnv, stateHome)
			if tt.peers != nil {
				writeSenderRecord(t, stateHome, tt.peers...)
			}
			if tt.unreadable {
				permkit.Chmod(t, peerengine.Dirs{State: filepath.Join(stateHome, "lym")}.RecordPath(), 0)
			}

			got, choice := choosePeerFarm(gateslot.Config{Farm: tt.farm})

			if got.Farm.SSH != tt.wantSSH || choice.Bar != tt.wantBar || (choice.RecordError != "") != tt.wantRecordError {
				t.Errorf("choosePeerFarm() = SSH %q, bar %d, record error %q; want SSH %q, bar %d, record error named: %t",
					got.Farm.SSH, choice.Bar, choice.RecordError, tt.wantSSH, tt.wantBar, tt.wantRecordError)
			}
		})
	}
}

func TestRenderFarmSetupScript(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	script := renderFarmSetupScript("2222", []string{"git", "tmux", "libunwind8"})

	if strings.Contains(strings.ReplaceAll(script, "\r\n", ""), "\n") {
		t.Errorf("setup script holds a line feed with no carriage return before it; a batch script needs Windows line endings")
	}
	for _, placeholder := range []string{
		"{port}", "{title}", "{script}", "{user}", "{install}", "{toolchains}", "{ramroot}", "{ramsize}", "{packages}",
		"{watchtitle}", "{watch}", "{hubs}", "{hubkey}", "{point}", "{keeper}", "{hold}", "{log}",
	} {
		if strings.Contains(script, placeholder) {
			t.Errorf("setup script keeps the placeholder %s", placeholder)
		}
	}
	for _, want := range []string{
		"for p in git tmux libunwind8; do",
		"m=$m' openssh-server'",
		"echo tmpfs /srv/lf tmpfs size=",
		",mode=0700,uid=$(id -u lymfarm),gid=$(id -g lymfarm),nosuid,nodev 0 0 >>/etc/fstab",
		"/var/lib/lymfarm-toolchains",
		"$name=[regex]::Escape('lymfarm-setup.cmd')",
		"Unregister-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -Confirm:$false",
		"-Command \"$ErrorActionPreference='Stop'; $ip=([string](wsl -u root -e hostname -I))",
		// The task is registered before the earlier keeper is stopped, so a failed registration leaves it running.
		"-Force | Out-Null; Get-ScheduledTask -TaskName 'lymfarm SSH' | Stop-ScheduledTask; Get-CimInstance Win32_Process |",
		"($_.Name -eq 'cmd.exe' -and $_.CommandLine -match 'lymfarm SSH') -or ($_.Name -eq 'wsl.exe' -and $_.CommandLine -match '-u root -e sleep infinity')",
		"$trigger=New-ScheduledTaskTrigger -AtStartup;",
		"-LogonType S4U -RunLevel Highest;",
		"Register-ScheduledTask -TaskName 'lymfarm SSH' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force",
		"Start-ScheduledTask -TaskName 'lymfarm SSH';",
		"grep -qs hub_path /home/*/.local/state/lym/hubs/hubs.json",
		"if not defined hubs powershell",
		"/c title lymfarm watch & ",
		"wsl.exe -u lymfarm -e /var/lib/lymfarm/lym farm watch;",
		"$wait=5; do {",
		"Start-Sleep $wait; $wait=$wait*2; if ($wait -gt 60) { $wait=60 }",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("setup script lacks %q; want it to hold that step", want)
		}
	}
	if strings.Contains(script, "Start-Process cmd.exe -ArgumentList '/c title lymfarm SSH") {
		t.Errorf("setup script opens a keeper window; want the scheduled task to keep WSL running in its place")
	}
	// The keeper task's command travels base64-encoded as UTF-16LE.
	_, encodedFrom, found := strings.Cut(script, "-EncodedCommand ")
	encoded, _, _ := strings.Cut(encodedFrom, "'")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if !found || err != nil || len(raw)%2 != 0 {
		t.Fatalf("setup script's keeper command %q is no base64 of UTF-16LE text: found %t, err %v", encoded, found, err)
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	keeper := string(utf16.Decode(units))
	for _, want := range []string{
		"while ($true) { try { $ErrorActionPreference='Stop'; $ip=",
		"netsh interface portproxy add v4tov4 listenport=2222 listenaddress=0.0.0.0 connectport=2222 connectaddress=$ip;",
		"New-NetFirewallRule -DisplayName 'lymfarm SSH 2222' -Direction Inbound -Protocol TCP -LocalPort 2222 -Action Allow",
		"; wsl.exe -u root -e sleep infinity; if ($LASTEXITCODE -ne 0) { throw ('wsl.exe ended with exit code ' + $LASTEXITCODE) } }",
		"catch { $log=Join-Path $env:ProgramData 'lymfarm\\keeper.log';",
		"New-Item -ItemType Directory -Force -Path (Split-Path $log)",
		"Add-Content -Path $log -Value ((Get-Date -Format o) + ' ' + $_) -ErrorAction SilentlyContinue }; Start-Sleep 60 }",
	} {
		if !strings.Contains(keeper, want) {
			t.Errorf("keeper task's command %q lacks %q; want it to point the port and hold WSL up", keeper, want)
		}
	}
	for _, forbidden := range []string{"authorized_keys", "sshd_config", "PermitRootLogin", ">>/root/.ssh", ">>~root", ">> /root/.ssh", "-u root -e sh -c \"mkdir -p /root/.ssh"} {
		if strings.Contains(script, forbidden) {
			t.Errorf("setup script holds %q; want no SSH key and no sshd setting written by it", forbidden)
		}
	}
}

func TestFarmSetupPackages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		cfg  gateslot.Config
		want []string
		// wantErr is what the refusal names; empty means none.
		wantErr string
	}{
		{"TheToolsOfEveryRunAlone", gateslot.Config{Scoper: "go", Languages: langtable.Shipped()}, []string{"git", "tmux"}, ""},
		{
			"ConfiguredPackagesFollowTheToolsEachOnce",
			gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Packages: []string{"gcc", "git", "jq", "gcc"}}},
			[]string{"git", "tmux", "gcc", "jq"}, "",
		},
		{
			"DotnetAmongTheToolchainsAddsItsSystemPackages",
			gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Packages: []string{"jq"}, Toolchains: []string{"dotnet"}}},
			[]string{"git", "tmux", "jq", "libunwind8", "libicu-dev"}, "",
		},
		{
			"ADotnetHubListsItsSystemPackagesOnceWithItsToolchain",
			gateslot.Config{Scoper: "dotnet", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Toolchains: []string{"dotnet"}}},
			[]string{"git", "tmux", "libunwind8", "libicu-dev"}, "",
		},
		{
			"ANameThatIsNoDebianPackageNameIsRefused",
			gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Packages: []string{"jq", "gcc; rm -rf /"}}},
			nil, `names "gcc; rm -rf /"`,
		},
		{
			"ANameWithAnUppercaseLetterIsRefused",
			gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Packages: []string{"Jq"}}},
			nil, `names "Jq"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := farmSetupPackages(tt.cfg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || got != nil {
					t.Errorf("farmSetupPackages() = %q, %v; want a refusal naming %s", got, err, tt.wantErr)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("farmSetupPackages() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestWriteFarmMachineSetup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const destination, otherDestination = "ssh://lymfarm@[fe80::1]:2222", "ssh://lymfarm@septim:2223"
	stateDir, hubs := t.TempDir(), t.TempDir()
	hubA, hubB := filepath.Join(hubs, "a"), filepath.Join(hubs, "b")
	for _, hub := range []string{hubA, hubB} {
		if err := os.Mkdir(hub, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	target := sshTarget{user: "lymfarm", host: "fe80::1", port: "2222"}
	write := func(hub string, packages ...string) (string, []string) {
		t.Helper()
		script, installed, err := writeFarmMachineSetup(stateDir, hub, target, destination, packages)
		if err != nil {
			t.Fatalf("writeFarmMachineSetup(%s) error = %v", hub, err)
		}
		return script, installed
	}

	if _, err := pairedFarmDestination(stateDir); err == nil || !strings.Contains(err.Error(), "no farm machine this machine is paired with records its SSH destination") {
		t.Errorf("pairedFarmDestination() with no farm machine = %v; want a refusal that none records a destination", err)
	}

	write(hubA, "git", "tmux", "jq")
	script, installed := write(hubB, "git", "tmux", "libunwind8")

	wantScript := filepath.Join(stateDir, lymdirs.FarmMachinesDirName, "fe80__1-2222", lymdirs.FarmSetupScriptName)
	if want := []string{"git", "tmux", "jq", "libunwind8"}; script != wantScript || !slices.Equal(installed, want) {
		t.Errorf("writeFarmMachineSetup() = %s, %q; want %s, %q", script, installed, wantScript, want)
	}
	if data, err := os.ReadFile(script); err != nil || !strings.Contains(string(data), "for p in git tmux jq libunwind8; do") {
		t.Errorf("setup script = %q, %v; want it to install every paired hub's packages", data, err)
	}
	// The pairing is this machine's, so every hub on it takes the farm machine's destination from the record.
	if got, err := pairedFarmDestination(stateDir); err != nil || got != destination {
		t.Errorf("pairedFarmDestination() = %q, %v; want %s", got, err, destination)
	}

	// A hub's later pairing replaces its own packages and keeps the other hub's.
	if _, installed := write(hubA, "git", "tmux"); !slices.Equal(installed, []string{"git", "tmux", "libunwind8"}) {
		t.Errorf("writeFarmMachineSetup() after hub a paired again installs %q; want git, tmux and hub b's libunwind8", installed)
	}

	if err := os.Remove(hubB); err != nil {
		t.Fatal(err)
	}
	if _, installed := write(hubA, "git", "tmux"); !slices.Equal(installed, []string{"git", "tmux"}) {
		t.Errorf("writeFarmMachineSetup() after hub b was removed installs %q; want git and tmux alone", installed)
	}

	// A hub that pairs with another farm machine stays in the first one's record.
	other := sshTarget{user: "lymfarm", host: "septim", port: "2223"}
	if _, _, err := writeFarmMachineSetup(stateDir, hubA, other, otherDestination, []string{"git", "tmux"}); err != nil {
		t.Fatalf("writeFarmMachineSetup(%s) with another farm machine error = %v", hubA, err)
	}
	machines, err := listPairedFarmMachines(stateDir)
	paired := hubFarmMachines(machines, hubA)
	pairedNames := make([]string, len(paired))
	for i, machine := range paired {
		pairedNames[i] = machine.name
	}
	if wantNames := []string{"fe80__1-2222", "septim-2223"}; err != nil || !slices.Equal(pairedNames, wantNames) {
		t.Errorf("hubFarmMachines() after a re-pair = %q, %v; want %q", pairedNames, err, wantNames)
	}
	// Both records list the hub, so no one destination is the paired one; the refusal names both machines and the peers key.
	_, err = pairedFarmDestination(stateDir)
	for _, want := range []string{"2 farm machines are paired with this machine", destination, otherDestination, "gate.farm.peers"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pairedFarmDestination() after a hub paired with two farm machines = %v; want a refusal holding %q", err, want)
		}
	}
	if err := os.Mkdir(hubB, 0o700); err != nil {
		t.Fatal(err)
	}
	write(hubB, "git", "tmux")
	if _, err := pairedFarmDestination(stateDir); err == nil || !strings.Contains(err.Error(), "2 farm machines are paired with this machine") {
		t.Errorf("pairedFarmDestination() with two farm machines that list a hub = %v; want a refusal naming both", err)
	}

	// A hub whose directory is gone no longer keeps its farm machine's pairing.
	if err := os.Remove(hubA); err != nil {
		t.Fatal(err)
	}
	if got, err := pairedFarmDestination(stateDir); err != nil || got != destination {
		t.Errorf("pairedFarmDestination() after the only hub of the second farm machine was removed = %q, %v; want %s", got, err, destination)
	}

	// A record that cannot be read is named when it is the only one.
	brokenState := t.TempDir()
	brokenRecord := filepath.Join(farmMachineDir(brokenState, target), lymdirs.FarmMachineRecordName)
	if err := os.MkdirAll(filepath.Dir(brokenRecord), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brokenRecord, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pairedFarmDestination(brokenState); err == nil || !strings.Contains(err.Error(), brokenRecord+" cannot be read") {
		t.Errorf("pairedFarmDestination() over an unreadable record = %v; want a refusal naming %s", err, brokenRecord)
	}

	// A record written before the destination was kept names the one its directory name carries.
	// A name that replaced characters of the host names none.
	writeOlderRecord := func(stateDir, name string) {
		t.Helper()
		dir := filepath.Join(stateDir, lymdirs.FarmMachinesDirName, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, lymdirs.FarmMachineRecordName), fmt.Appendf(nil, `{"packages":{%q:["git"]}}`, hubs), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	olderState := t.TempDir()
	writeOlderRecord(olderState, "100.106.191.82-2222")
	if got, err := pairedFarmDestination(olderState); err != nil || got != "ssh://lymfarm@100.106.191.82:2222" {
		t.Errorf("pairedFarmDestination() over a record that keeps no destination = %q, %v; want ssh://lymfarm@100.106.191.82:2222", got, err)
	}
	olderIPv6State := t.TempDir()
	writeOlderRecord(olderIPv6State, "fe80__1-2222")
	if _, err := pairedFarmDestination(olderIPv6State); err == nil || !strings.Contains(err.Error(), "no farm machine this machine is paired with records its SSH destination") {
		t.Errorf("pairedFarmDestination() over an IPv6 record that keeps no destination = %v; want a refusal that none records a destination", err)
	}

	record := filepath.Join(filepath.Dir(script), lymdirs.FarmMachineRecordName)
	for _, tt := range []struct{ name, record, want string }{
		{"NoDebianPackageName", fmt.Sprintf(`{"packages":{%q:["gcc; rm -rf /"]}}`, hubs), `names "gcc; rm -rf /"`},
		{"NoRecord", "not json", "way forward: remove " + record},
	} {
		if err := os.WriteFile(record, []byte(tt.record), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := writeFarmMachineSetup(stateDir, hubA, target, destination, []string{"git", "tmux"}); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("writeFarmMachineSetup() over the record of %s = %v; want a refusal holding %q", tt.name, err, tt.want)
		}
	}
}

func TestFarmLackingWarning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const lackingLine = "gate test: the farm machine at ssh://lymfarm@farm.lan:2222 lacks tmux, libicu-dev, which this hub's runs need; " +
		"way forward: run /state/lymfarm-setup.cmd on it once more, which installs them, then run `lym gate farm pair`, which clears this warning"
	lacking := farmLackingNotice{SSH: "ssh://lymfarm@farm.lan:2222", SetupScript: "/state/lymfarm-setup.cmd", Packages: []string{"tmux", "libicu-dev"}}
	tests := []struct {
		name     string
		recorded []farmLackingNotice
		// current is the SSH destination the hub is paired with now.
		current string
		want    string
	}{
		{"NoNoticeWarnsOfNothing", nil, lacking.SSH, ""},
		{"ANoticeNamingPackagesWarnsOfThemAndTheSetupScript", []farmLackingNotice{lacking}, lacking.SSH, lackingLine},
		{"APairingThatFindsNothingLackingClearsTheWarning", []farmLackingNotice{lacking, {SSH: lacking.SSH, SetupScript: lacking.SetupScript}}, lacking.SSH, ""},
		{"ANoticeOfAFarmMachineTheHubNoLongerUsesWarnsOfNothing", []farmLackingNotice{lacking}, "ssh://lymfarm@other.lan:2222", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), lymdirs.FarmLackingName)
			for _, notice := range tt.recorded {
				if err := recordFarmLacking(path, notice); err != nil {
					t.Fatal(err)
				}
			}
			if got := farmLackingWarning(path, tt.current); got != tt.want {
				t.Errorf("farmLackingWarning() = %q; want %q", got, tt.want)
			}
		})
	}
	t.Run("AnUnreadableNoticeWarnsOfNothing", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), lymdirs.FarmLackingName)
		if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := farmLackingWarning(path, lacking.SSH); got != "" {
			t.Errorf("farmLackingWarning() of a malformed notice = %q; want \"\"", got)
		}
	})
}

func TestOffersSlots(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		farm  farmlisten.Farm
		slots int
		want  bool
	}{
		{"TheConfiguredCount", farmlisten.Farm{Slots: 3}, 3, true},
		{"FewerSlots", farmlisten.Farm{Slots: 2}, 3, false},
		{"MoreSlotsAnotherHubNamed", farmlisten.Farm{Slots: 4}, 3, true},
		{"NoConfiguredCount", farmlisten.Farm{Slots: 2}, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := offersSlots(tt.farm, tt.slots); got != tt.want {
				t.Errorf("offersSlots(%+v, %d) = %v; want %v", tt.farm, tt.slots, got, tt.want)
			}
		})
	}
}

// interfaceAddrs returns the interface addresses of the IP texts.
func interfaceAddrs(ips ...string) []net.Addr {
	addrs := make([]net.Addr, len(ips))
	for i, ip := range ips {
		addrs[i] = &net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(8, 32)}
	}
	return addrs
}

func TestFarmCandidates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	listFailure := errors.New("no interfaces")
	direct := func(listen string) gateslot.FarmConfig {
		return gateslot.FarmConfig{Listen: listen, Transport: gateslot.FarmTransportDirect}
	}
	tests := []struct {
		name    string
		farm    gateslot.FarmConfig
		addrs   []net.Addr
		listErr error
		want    []string
	}{
		{
			"LANAndLoopback", direct("0.0.0.0:41000"), interfaceAddrs("127.0.0.1", "192.168.1.5", "::1", "fd00::2"), nil,
			[]string{"neve:41000", "192.168.1.5:41000", "[fd00::2]:41000"},
		},
		{"LoopbackOnly", direct("0.0.0.0:41000"), interfaceAddrs("127.0.0.1", "127.0.1.1", "::1"), nil, []string{"neve:41000"}},
		{"ListingFails", direct("0.0.0.0:41000"), nil, listFailure, nil},
		{"OneHostBoundIsTheOneCandidate", direct("100.64.0.7:41000"), interfaceAddrs("192.168.1.5", "100.64.0.7"), nil, []string{"100.64.0.7:41000"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := farmCandidates(tt.farm,
				func() (string, error) { return "neve", nil },
				func() ([]net.Addr, error) { return tt.addrs, tt.listErr })
			if !errors.Is(err, tt.listErr) {
				t.Errorf("farmCandidates() error = %v; want %v", err, tt.listErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("farmCandidates() = %q; want %q", got, tt.want)
			}
		})
	}
}

// The command is only built, never started.
func TestFarmForwardCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		listen string
		// wantForward is the value of the command's -R option.
		wantForward string
	}{
		{"AWildcardListenerIsReachedAtThisMachinesLoopback", "0.0.0.0:41000", "42100:127.0.0.1:41000"},
		{"AnIPv6WildcardListenerIsReachedAtThisMachinesLoopback", "[::]:41000", "42100:127.0.0.1:41000"},
		{"AListenerOnOneHostIsReachedThere", "100.64.0.7:41000", "42100:100.64.0.7:41000"},
		{"AListenerOnOneIPv6HostIsReachedThereInBrackets", "[fd00::2]:41000", "42100:[fd00::2]:41000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := farmForwardCommand(t.Context(), "/keys/peer-farm-peer", "ssh://lymfarm@farm.lan:2222", tt.listen, 42100).Args

			option := slices.Index(args, "-R")
			if option < 0 || option+1 >= len(args) || args[option+1] != tt.wantForward {
				t.Errorf("farmForwardCommand(%q) args = %q; want -R %s", tt.listen, args, tt.wantForward)
			}
			key := slices.Index(args, "-i")
			if key < 0 || key+1 >= len(args) || args[key+1] != "/keys/peer-farm-peer" {
				t.Errorf("farmForwardCommand(%q) args = %q; want the peer's key after -i", tt.listen, args)
			}
			want := []string{"--", "ssh://lymfarm@farm.lan:2222", peerengine.EntryForward}
			if !slices.Equal(args[len(args)-len(want):], want) || !slices.Contains(args, "ExitOnForwardFailure=yes") {
				t.Errorf("farmForwardCommand(%q) args = %q; want ExitOnForwardFailure and to end in %q", tt.listen, args, want)
			}
		})
	}
}

func TestPruneFarmServersKeepsOnlyTheBuildsInUse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	current, connected, old := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	writing := farmServerKeepPrefix + "123"
	dir := t.TempDir()
	for _, name := range []string{current, connected, old, writing} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := pruneFarmServers(dir, []string{current, connected}); err != nil {
		t.Fatalf("pruneFarmServers() error = %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if want := []string{writing, current, connected}; !slices.Equal(left, want) {
		t.Errorf("kept builds after pruneFarmServers() = %q; want %q", left, want)
	}
}
