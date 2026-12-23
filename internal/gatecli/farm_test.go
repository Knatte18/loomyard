// farm_test.go covers the parts of `lym gate farm` that need no hub and spawn nothing.

package gatecli

import (
	"bytes"
	"context"
	"encoding/hex"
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

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// TestFarmStartRepinRefuses pins the refusals of a start asked to repin, which come before any hub is resolved.
// It sets the process's environment through t.Setenv, so it does not run in parallel.
func TestFarmStartRepinRefuses(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		want []string
	}{
		{"OnAMachineThatTrustsNoKey", []string{"lym machine release key", "lym machine release trust"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
// A row sets the fields of the one call it makes.
func TestListener(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		callFarm   = "listenerLeaser.Farm"
		callReread = "rereadListenerConfig"
		callDrain  = "listenerDrainCause"
	)
	const bound = "0.0.0.0:7"
	last := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: bound}}
	template := gateslot.FarmConfig{
		Enabled: false, Listen: "", Transport: gateslot.FarmTransportDirect, Packages: []string{"gcc", "git", "tmux", "jq"}, Toolchains: []string{}, TierParallel: map[string]map[string]int{}, Peers: []string{},
	}
	paired := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: bound, SSH: "ssh://lymfarm@farm.lan:2222", Transport: gateslot.FarmTransportDirect}}
	disabled, moved := paired, paired
	disabled.Farm.Enabled = false
	moved.Farm.Listen = "0.0.0.0:8"
	current := farmwire.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}
	unread := farmwire.Toolchain{}
	dialing := farmcore.PeerLink{Peer: "farm-a"}
	overSSH := farmcore.PeerLink{Peer: "farm-a", Destination: "ssh://lymfarm@farm.lan:2222"}

	tests := []struct {
		name string
		call string

		// noListener starts no listener, draining marks its record draining, and connected is the farm its record holds.
		noListener, draining bool
		connected            *farmlisten.Farm
		asksForFarm          bool
		// chosen says the leaser asks the hub's chosen peer, whose server a gate call starts over SSH, and peer names that peer.
		chosen bool
		peer   string
		// readAfter is how long after the listener started the reading is taken.
		readAfter time.Duration
		// startAgo is how long before the reading a gate call started the farm's server over SSH; 0 means none did.
		startAgo time.Duration
		// wantErr is what the error holds.
		// wantPending says it wraps errListenerPending, and otherwise wantExpected says it wraps errFarmExpected.
		wantErr                   []string
		wantExpected, wantPending bool

		// hubFile is the hub layer's file, and machineFile the machine layer's; an empty machineFile leaves it absent.
		hubFile, machineFile string
		wantFarm             gateslot.FarmConfig

		replaced bool
		cfg      gateslot.Config
		digest   string
		// provisioned is the toolchain the listener read as it started; one of no language was not read.
		provisioned farmwire.Toolchain
		// anchor is the toolchain the anchor worktree resolves to now; one of no language is not read yet.
		anchor            farmwire.Toolchain
		links, boundLinks []farmcore.PeerLink
		// wantCause is what the drain cause names; empty means no drain.
		wantCause string
	}{
		{name: "AFreshListenerAwaitsItsFirstDialOfAnyPeer", call: callFarm, asksForFarm: true,
			wantErr: []string{"the farm listener started at"}, wantExpected: true},
		{name: "ACallThatDoesNotAskForTheFarmFindsNoFarm", call: callFarm, chosen: true, startAgo: time.Second,
			wantErr: []string{"no farm is connected"}},
		{name: "ARecentStartOverSSHIsAwaitedByTheChosenPeer", call: callFarm, asksForFarm: true, chosen: true,
			readAfter: farmlisten.FirstDialGrace, startAgo: time.Second,
			wantErr: []string{"a start of the farm's server over SSH began at"}, wantExpected: true},
		{name: "ARecentStartOverSSHIsNotAwaitedByAPeerItNeverStarted", call: callFarm, asksForFarm: true,
			readAfter: farmlisten.FirstDialGrace, startAgo: time.Second, wantErr: []string{"no farm is connected"}},
		{name: "AStartARetryAgoIsNotAwaited", call: callFarm, asksForFarm: true, chosen: true,
			readAfter: farmlisten.FirstDialGrace, startAgo: farmcore.StartRetry, wantErr: []string{"no farm is connected"}},
		{name: "AListenerThatDrains", call: callFarm, draining: true, wantPending: true},
		{name: "NoListenerAtAll", call: callFarm, noListener: true, wantPending: true},
		{name: "AFarmOfAnotherPeerThanTheChosenOneIsRefused", call: callFarm, peer: "farm-b",
			connected: &farmlisten.Farm{Machine: "farm-one", Peer: "farm-a", Slots: 2},
			wantErr:   []string{`started as peer "farm-a", and the run asks the peer farm-b`}},
		{name: "AFarmThatNamesNoPeerIsRefusedNamingTheStart", call: callFarm, peer: "farm-b",
			connected: &farmlisten.Farm{Machine: "farm-one", Slots: 2},
			wantErr:   []string{"names no peer", "lym gate farm start"}},

		{name: "AReadableFileIsRead", call: callReread, hubFile: gateslot.ConfigTemplate(), wantFarm: template},
		{name: "AnEmptyFileKeepsTheLast", call: callReread, wantFarm: last.Farm},
		{name: "AWhitespaceFileKeepsTheLast", call: callReread, hubFile: "\n  \n", wantFarm: last.Farm},
		{name: "AnUnparseableFileKeepsTheLast", call: callReread, hubFile: "farm: [\n", wantFarm: last.Farm},
		{name: "AnEmptyMachineFileKeepsTheLast", call: callReread, hubFile: gateslot.ConfigTemplate(), machineFile: "\n", wantFarm: last.Farm},
		{name: "ACommentOnlyMachineFileIsRead", call: callReread, hubFile: gateslot.ConfigTemplate(), machineFile: "# no key\n", wantFarm: template},

		{name: "AReplacedBinary", call: callDrain, replaced: true, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			wantCause: "binary was replaced"},
		{name: "TheFarmTurnedOff", call: callDrain, cfg: disabled, digest: "a", provisioned: current, anchor: unread,
			wantCause: "gate.farm.enabled"},
		{name: "AnotherListenAddress", call: callDrain, cfg: moved, digest: "a", provisioned: current, anchor: unread,
			wantCause: "gate.farm.listen"},
		{name: "AnotherToken", call: callDrain, cfg: paired, digest: "b", provisioned: current, anchor: unread,
			wantCause: filepath.Join(".lym", "farm", "token")},
		{name: "ARebuiltAnchorToolchain", call: callDrain, cfg: paired, digest: "a", provisioned: current,
			anchor:    farmwire.Toolchain{Language: "python", Version: "3.13.1+uv0.13.9"},
			wantCause: `resolves its python toolchain to 3.13.1+uv0.13.9, not to the "3.12.7+uv0.13.9" the listener provisions`},
		{name: "TheProvisionedAnchorToolchain", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: current},
		{name: "NothingChanged", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread},
		{name: "AnAnchorToolchainTheListenerDidNotReadAtStart", call: callDrain, cfg: paired, digest: "a", provisioned: unread, anchor: current,
			wantCause: "the hub's anchor worktree now resolves its python toolchain to 3.12.7+uv0.13.9, which the listener did not read as it started"},
		{name: "AnotherLivePeer", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			links: []farmcore.PeerLink{{Peer: "farm-b"}}, boundLinks: []farmcore.PeerLink{dialing}, wantCause: "live peers are now farm-b"},
		{name: "AFurtherLivePeer", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			links: []farmcore.PeerLink{dialing, {Peer: "farm-b"}}, boundLinks: []farmcore.PeerLink{dialing}, wantCause: "live peers are now farm-a, farm-b"},
		{name: "AnotherSSHSession", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			links: []farmcore.PeerLink{overSSH}, boundLinks: []farmcore.PeerLink{dialing}, wantCause: "another SSH session"},
		{name: "NoLivePeerNow", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			boundLinks: []farmcore.PeerLink{dialing}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			switch tt.call {
			case callFarm:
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
				if !tt.noListener {
					farmkit.StartOnFreePort(t, paths)
				}
				if tt.draining || tt.connected != nil {
					record, found, err := farmlisten.ReadState(paths)
					if err != nil || !found {
						t.Fatalf("ReadState() = %v, %v; want the listener's record", found, err)
					}
					if tt.draining {
						record.Draining, record.DrainCause = true, "the live peers changed"
					}
					// The listener rewrites its record only when a farm connects or its queue changes, which no farm does here.
					if tt.connected != nil {
						record.Farms = []farmlisten.Farm{*tt.connected}
					}
					if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
						t.Fatal(err)
					}
				}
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

				leaser := listenerLeaser{location: location, asksForFarm: tt.asksForFarm, chosen: tt.chosen, peer: tt.peer,
					now: func() time.Time { return readAt }}
				_, err = leaser.Farm()

				if err == nil {
					t.Fatal("Farm() error = nil; want one")
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Farm() error = %v; want it to hold %q", err, want)
					}
				}
				if tt.wantPending && !errors.Is(err, errListenerPending) {
					t.Errorf("Farm() error = %v; want one wrapping errListenerPending", err)
				}
				if !tt.wantPending && errors.Is(err, errFarmExpected) != tt.wantExpected {
					t.Errorf("Farm() error = %v; want it to wrap errFarmExpected: %v", err, tt.wantExpected)
				}
			case callReread:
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

				if got := rereadListenerConfig(dirs, last).Farm; !reflect.DeepEqual(got, tt.wantFarm) {
					t.Errorf("rereadListenerConfig().Farm = %+v; want %+v", got, tt.wantFarm)
				}
			case callDrain:
				drains, cause := listenerDrainCause(tt.replaced, tt.cfg, bound, tt.boundLinks, tt.links, "a", tt.digest, tt.provisioned, tt.anchor)
				if drains != (tt.wantCause != "") || !strings.Contains(cause, tt.wantCause) || (tt.wantCause == "" && cause != "") {
					t.Errorf("listenerDrainCause() = %v, %q; want a cause naming %q", drains, cause, tt.wantCause)
				}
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
	queueWithRoot := *queue
	queueWithRoot.RAMRootMB, queueWithRoot.RAMRootFreeMB = 32768, 9000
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
		{"ALiveListenerWithTheFarmsQueue", farmlisten.State{Farms: connected, Queue: &queueWithRoot, Refused: refused}, true, "", 1, true, 1},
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
			var wantRoot any
			if tt.record.Queue.RAMRootMB != 0 {
				wantRoot = map[string]any{"size_mb": int64(32768), "free_mb": int64(9000)}
			}
			if !reflect.DeepEqual(got["ram_root"], wantRoot) {
				t.Errorf("farmStatusOf() ram_root = %v; want %v", got["ram_root"], wantRoot)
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

// writeSenderRecord makes the peer record of the machine whose state home is stateHome hold peers and no other.
func writeSenderRecord(t *testing.T, stateHome string, peers ...peerengine.Peer) {
	t.Helper()
	farmkit.WriteSenderRecord(t, filepath.Join(stateHome, "lym"), peers...)
}

// stopSending has the joined machine whose state home is stateHome send no tier run.
func stopSending(t *testing.T, stateHome string) {
	t.Helper()
	send := false
	dirs := peerengine.Dirs{State: filepath.Join(stateHome, "lym")}
	if _, err := peerengine.Join(dirs, peerengine.JoinRequest{Send: &send}); err != nil {
		t.Fatal(err)
	}
}

// stopFarmingForUs has the one linked peer of the machine whose state home is stateHome say it runs no tier run for it.
func stopFarmingForUs(t *testing.T, stateHome string) {
	t.Helper()
	dirs := peerengine.Dirs{State: filepath.Join(stateHome, "lym"), AuthorizedKeys: filepath.Join(t.TempDir(), "authorized_keys")}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil || len(record.Peers) != 1 {
		t.Fatalf("ReadRecord() = %+v, %v; want one linked peer", record, err)
	}
	peer := record.Peers[0]
	farmkit.LinkPeer(t, dirs, false, peerengine.Offer{Machine: peer.Name, PublicKey: peer.PublicKey, SSH: peer.SSH, Mode: peer.Mode, Send: true})
}

// blockUs records that the one linked peer of the machine whose state home is stateHome blocks it.
func blockUs(t *testing.T, stateHome string) {
	t.Helper()
	dirs := peerengine.Dirs{State: filepath.Join(stateHome, "lym")}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil || len(record.Peers) != 1 {
		t.Fatalf("ReadRecord() = %+v, %v; want one linked peer", record, err)
	}
	if err := peerengine.RecordBlockedBy(dirs, record.Peers[0].Name); err != nil {
		t.Fatal(err)
	}
}

func TestAConnectedFarmThatTakesNoRun(t *testing.T) {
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
	// A farm-first run waits out a cause set lately on an old connection, and an update's cause for longer than any other.
	e := &execution{placeOn: beamsetting.GateHostFarmFirst}
	for _, down := range []struct {
		age      time.Duration
		updating bool
	}{{0, false}, {2 * farmlisten.RedialGrace, true}} {
		record.Farms = []farmlisten.Farm{{Machine: "farm-one", Peer: "farm-b", Slots: 2, Since: time.Now().Add(-time.Hour),
			Down: "the farm takes a release", DownSince: time.Now().Add(-down.age), Updating: down.updating}}
		if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
			t.Fatal(err)
		}
		_, err = listenerLeaser{location: location, peer: "farm-b", now: time.Now}.Farm()
		if got := e.decideRoute([]peerFarm{{peer: "farm-b", err: err}}, map[string]string{}, "", 0); got.Route != farmcore.RouteWait {
			t.Errorf("decideRoute() of a farm-first run, cause %v old and updating %v = route %d over %v; want it to wait",
				down.age, down.updating, got.Route, err)
		}
	}

	// A farm-host call of the release gate runs here while its peer lacks only the release of this machine's lym.
	// A farm-host call of any other key waits for that release while a deploy here installs and signs.
	// It fails past that bound or with no deploy installing and signing.
	// It also waits out the farm's update to the signed release for longer than a farm-first run does.
	deployLock := filepath.Join(dir, "deploy", "running.lock")
	lacking := farmlisten.Farm{BuildDown: "the farm runs another build", AwaitsOwnRelease: true}
	for _, lack := range []struct {
		down      farmlisten.Farm
		age       time.Duration
		deploying bool
		want      map[string]farmcore.Route
	}{
		{lacking, 2 * farmlisten.RedialGrace, true,
			map[string]farmcore.Route{gateslot.ReleaseGateKey: farmcore.RouteHere, "verify": farmcore.RouteWait}},
		{lacking, time.Hour, true, map[string]farmcore.Route{gateslot.ReleaseGateKey: farmcore.RouteHere, "verify": farmcore.RouteFail}},
		{lacking, 2 * farmlisten.RedialGrace, false,
			map[string]farmcore.Route{gateslot.ReleaseGateKey: farmcore.RouteHere, "verify": farmcore.RouteFail}},
		{farmlisten.Farm{Down: "the farm takes a release", Updating: true}, 2 * farmcore.FarmFirstWait, false,
			map[string]farmcore.Route{"verify": farmcore.RouteWait}},
	} {
		record.Farms[0] = lack.down
		record.Farms[0].Machine, record.Farms[0].Peer, record.Farms[0].Slots = "farm-one", "farm-b", 2
		record.Farms[0].Since, record.Farms[0].DownSince = time.Now().Add(-time.Hour), time.Now().Add(-lack.age)
		if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
			t.Fatal(err)
		}
		release := func() error { return nil }
		if lack.deploying {
			held, err := netstate.HoldDeployLock(deployLock)
			if err != nil {
				t.Fatal(err)
			}
			release = held.Release
		}
		_, err = listenerLeaser{location: location, peer: "farm-b", deployLock: deployLock, now: time.Now}.Farm()
		if releaseErr := release(); releaseErr != nil {
			t.Fatal(releaseErr)
		}
		for gate, want := range lack.want {
			e := &execution{placeOn: beamsetting.GateHostFarm, request: testRequest{gate: gate}}
			if got := e.decideRoute([]peerFarm{{peer: "farm-b", err: err}}, map[string]string{}, "", 0); got.Route != want {
				t.Errorf("decideRoute() of a farm-host call of the %q key, down for %v with the deploy lock held %v, = route %d over %v; want %d",
					gate, lack.age, lack.deploying, got.Route, err, want)
			}
		}
	}

	// A replacing start ends a listener of the installed build while a further peer's farm awaits that build's release.
	token := make([]byte, farmTokenBytes)
	if err := os.WriteFile(farmTokenPath(location), []byte(hex.EncodeToString(token)), 0o600); err != nil {
		t.Fatal(err)
	}
	lym := filepath.Join(dir, "lym")
	if err := os.WriteFile(lym, []byte("the installed lym"), 0o700); err != nil {
		t.Fatal(err)
	}
	record.TokenSHA256 = farmlisten.TokenDigest(token)
	if record.BinarySHA256, err = lymrelease.FileSHA256(lym); err != nil {
		t.Fatal(err)
	}
	cfg := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: record.Address}}
	for _, further := range []struct {
		awaits bool
		want   farmcore.Replace
	}{{true, farmcore.ReplaceEndAndStart}, {false, farmcore.ReplaceStart}} {
		record.Farms[0].AwaitsOwnRelease = false
		record.Others = []farmlisten.Link{{Peer: "farm-c", Farms: []farmlisten.Farm{{Machine: "farm-two", AwaitsOwnRelease: further.awaits}}}}
		if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
			t.Fatal(err)
		}
		got, err := decideListenerReplace(location, cfg, farmcore.PeerChoice{}, func() (string, error) { return lym, nil })
		if err != nil || got != further.want {
			t.Errorf("decideListenerReplace() with a further farm awaiting the release %v = %d, %v; want %d", further.awaits, got, err, further.want)
		}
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
	linked := []peerengine.Peer{{Name: "test-peer", SSH: septim, Mode: peerengine.ModeFarmUser}}
	tests := []struct {
		name string
		// peers are the record's linked peers, nil for no record; unreadable then takes the record's permissions.
		unreadable bool
		peers      []peerengine.Peer
		farm       gateslot.FarmConfig
		// wantSSH is the destination the farm paths start at.
		wantSSH string
		wantBar farmcore.PeerBar
		// wantRecordError says the choice names why the record could not be read.
		wantRecordError bool
		// then changes the written record before the choice; nil leaves it.
		then func(t *testing.T, stateHome string)
	}{
		{"ALinkedPeerNamedByGateFarmPeersReplacesAnEmptySSH", false, linked, gateslot.FarmConfig{Peers: []string{"test-peer"}}, septim, farmcore.PeerChosen, false, nil},
		{"ALinkedPeerAtGateFarmSSHKeepsIt", false, linked, gateslot.FarmConfig{SSH: septim}, septim, farmcore.PeerChosen, false, nil},
		{"NoLinkedPeerLeavesTheSSHDestination", false, []peerengine.Peer{}, gateslot.FarmConfig{SSH: other, Peers: []string{"test-peer"}}, other, farmcore.PeerNoneLinked, false, nil},
		{"AnUnreadableRecordReadsAsNoLinkedPeer", true, linked, gateslot.FarmConfig{SSH: other}, other, farmcore.PeerNoneLinked, true, nil},
		{"AnOwnUserPeerLeavesTheSSHDestinationEmpty", false, []peerengine.Peer{{Name: "test-peer", SSH: septim, Mode: peerengine.ModeOwnUser}},
			gateslot.FarmConfig{SSH: septim, Peers: []string{"test-peer"}}, "", farmcore.PeerChosen, false, nil},
		{"AMachineThatHasNotJoinedLeavesTheSSHDestination", false, nil, gateslot.FarmConfig{SSH: other}, other, farmcore.PeerNotJoined, false, nil},
		{"AMachineThatMayNotSendLeavesTheSSHDestination", false, linked, gateslot.FarmConfig{SSH: septim}, septim, farmcore.PeerNotSending, false, stopSending},
		{"APeerThatDoesNotFarmForThisMachineLeavesTheSSHDestination", false, linked, gateslot.FarmConfig{SSH: septim}, septim, farmcore.PeerNotFarming, false, stopFarmingForUs},
		{"APeerThatBlocksThisMachineLeavesTheSSHDestination", false, linked, gateslot.FarmConfig{SSH: septim}, septim, farmcore.PeerBlocksUs, false, blockUs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateHome := t.TempDir()
			t.Setenv(standalonestate.StateHomeEnv, stateHome)
			if tt.peers != nil {
				writeSenderRecord(t, stateHome, tt.peers...)
			}
			if tt.then != nil {
				tt.then(t, stateHome)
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
	write := func(hub string, packages ...string) {
		t.Helper()
		if err := writeFarmMachineSetup(stateDir, hub, target, destination, packages); err != nil {
			t.Fatalf("writeFarmMachineSetup(%s) error = %v", hub, err)
		}
	}
	recordPath := filepath.Join(farmMachineDir(stateDir, target), lymdirs.FarmMachineRecordName)
	recorded := func() map[string][]string {
		t.Helper()
		machine, _, err := state.ReadJSON[farmMachine](recordPath, recordPath+".lock")
		if err != nil {
			t.Fatalf("read the farm machine's record: %v", err)
		}
		return machine.Packages
	}

	if _, err := pairedFarmDestination(stateDir); err == nil || !strings.Contains(err.Error(), "no farm machine this machine is paired with records its SSH destination") {
		t.Errorf("pairedFarmDestination() with no farm machine = %v; want a refusal that none records a destination", err)
	}

	write(hubA, "git", "tmux", "jq")
	write(hubB, "git", "tmux", "libunwind8")

	if want := map[string][]string{hubA: {"git", "tmux", "jq"}, hubB: {"git", "tmux", "libunwind8"}}; !reflect.DeepEqual(recorded(), want) {
		t.Errorf("record after two hubs paired = %q; want %q", recorded(), want)
	}
	if machineDir := filepath.Dir(recordPath); filepath.Base(machineDir) != "fe80__1-2222" {
		t.Errorf("farm machine directory = %s; want one named fe80__1-2222", machineDir)
	}
	if scripts, err := filepath.Glob(filepath.Join(filepath.Dir(recordPath), "*.cmd")); err != nil || len(scripts) != 0 {
		t.Errorf("batch scripts in the farm machine's directory = %q, %v; want none", scripts, err)
	}
	// The pairing is this machine's, so every hub on it takes the farm machine's destination from the record.
	if got, err := pairedFarmDestination(stateDir); err != nil || got != destination {
		t.Errorf("pairedFarmDestination() = %q, %v; want %s", got, err, destination)
	}

	// A hub's later pairing replaces its own packages and keeps the other hub's.
	write(hubA, "git", "tmux")
	if want := map[string][]string{hubA: {"git", "tmux"}, hubB: {"git", "tmux", "libunwind8"}}; !reflect.DeepEqual(recorded(), want) {
		t.Errorf("record after hub a paired again = %q; want hub a's new packages and hub b's kept", recorded())
	}

	if err := os.Remove(hubB); err != nil {
		t.Fatal(err)
	}
	write(hubA, "git", "tmux")
	if want := map[string][]string{hubA: {"git", "tmux"}}; !reflect.DeepEqual(recorded(), want) {
		t.Errorf("record after hub b was removed = %q; want hub a alone", recorded())
	}

	// A hub that pairs with another farm machine stays in the first one's record.
	other := sshTarget{user: "lymfarm", host: "septim", port: "2223"}
	if err := writeFarmMachineSetup(stateDir, hubA, other, otherDestination, []string{"git", "tmux"}); err != nil {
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

	if err := os.WriteFile(recordPath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFarmMachineSetup(stateDir, hubA, target, destination, []string{"git", "tmux"}); err == nil || !strings.Contains(err.Error(), "way forward: remove "+recordPath) {
		t.Errorf("writeFarmMachineSetup() over an unreadable record = %v; want a refusal naming %s", err, recordPath)
	}
}

func TestFarmLackingWarning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const lackingLine = "gate test: the farm machine at ssh://lymfarm@farm.lan:2222 lacks tmux, libicu-dev, which this hub's runs need; " +
		"way forward: run `lym peer start` on the farm machine, which prints the peer setup script that installs them; " +
		"a package the hub added reaches the farm machine over the peer link, so have `lym peer start` running on both machines; " +
		"then run `lym gate farm pair`, which clears this warning"
	lacking := farmLackingNotice{SSH: "ssh://lymfarm@farm.lan:2222", Packages: []string{"tmux", "libicu-dev"}}
	tests := []struct {
		name     string
		recorded []farmLackingNotice
		// current is the SSH destination the hub is paired with now.
		current string
		want    string
	}{
		{"NoNoticeWarnsOfNothing", nil, lacking.SSH, ""},
		{"ANoticeNamingPackagesWarnsOfThemAndTheInstallStep", []farmLackingNotice{lacking}, lacking.SSH, lackingLine},
		{"APairingThatFindsNothingLackingClearsTheWarning", []farmLackingNotice{lacking, {SSH: lacking.SSH}}, lacking.SSH, ""},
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
	t.Run("ANoticeAnEarlierBuildWroteStillWarns", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), lymdirs.FarmLackingName)
		earlier := `{"ssh":"ssh://lymfarm@farm.lan:2222","setup_script":"/state/lymfarm-setup.cmd","packages":["tmux","libicu-dev"]}`
		if err := os.WriteFile(path, []byte(earlier), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := farmLackingWarning(path, lacking.SSH); got != lackingLine {
			t.Errorf("farmLackingWarning() of an earlier build's notice = %q; want %q", got, lackingLine)
		}
	})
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
