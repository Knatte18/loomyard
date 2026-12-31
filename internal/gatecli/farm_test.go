// farm_test.go covers the parts of `lym gate farm` that need no hub and spawn nothing.

package gatecli

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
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
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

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

func TestFarmStatusReadsALiveListenerByItsLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// longSocket pushes the path of the gate call socket past its limit.
		longSocket bool
		// socketCause is what the socket cause names;
		// empty means the socket listens.
		socketCause string
		// reason is what the reason of the running listener names.
		reason string
	}{
		{"ASocketThatListens", false, "", "no farm is connected"},
		{"ASocketPathPastTheLimit", true, "hub path", "hub path"},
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
			// status returns the farm object, with up, reason and socket_cause checked and taken out.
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
			_, stop := farmkit.Listen(t, farmPaths(location), func(opts *farmlisten.Options) {
				if tt.longSocket {
					opts.Paths.Socket = filepath.Join(filepath.Dir(opts.Paths.Socket), strings.Repeat("s", 108))
				}
			})
			want := map[string]any{"live": true, "farms": []map[string]any{}}
			if got := status(tt.reason); !reflect.DeepEqual(got, want) {
				t.Errorf("farmStatus() of a running listener = %v; want %v", got, want)
			}

			// A record naming a running process is not enough: the listener holds its lock while it runs.
			// The listener here runs in the test's process, which goes on after the listener ends.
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
			farmkit.Listen(t, paths)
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

// A listener's record is read as the listener wrote it, at a clock the row sets.
// A row sets the fields of the one call it makes.
func TestListener(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		callFarm   = "listenerLeaser.Farm"
		callReread = "rereadListenerConfig"
		callDrain  = "listenerDrainCause"
		callStart  = "mayStartListener"
		callToken  = "listenerToken"
	)
	// hubDirs returns a hub's config directories, whose hub layer's file holds text.
	hubDirs := func(t *testing.T, text string) configengine.Dirs {
		t.Helper()
		dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
		hubFile := configengine.ConfigFile(dirs.Board, configModule)
		if err := os.MkdirAll(filepath.Dir(hubFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hubFile, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return dirs
	}
	last := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true}}
	template := gateslot.FarmConfig{
		Enabled: false, Packages: []string{"gcc", "git", "tmux", "jq"}, Toolchains: []string{}, Storage: "disk", TierParallel: map[string]map[string]int{},
	}
	paired := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true}}
	disabled := paired
	disabled.Farm.Enabled = false
	current := []farmwire.Toolchain{{Language: "python", Version: "3.12.7+uv0.13.9"}}
	both := append([]farmwire.Toolchain{{Language: "go", Version: "go1.25.1"}}, current...)
	var unread []farmwire.Toolchain

	tests := []struct {
		name string
		call string

		// noListener starts no listener, draining marks its record draining,
		// and connected is the farm its record holds.
		noListener, draining bool
		connected            *farmlisten.Farm
		asksForFarm          bool
		// peer names the peer the leaser asks,
		// and relayAway is why no relay leads to it.
		peer, relayAway string
		// hubUnserved is why the peer service may open no farm connection for the hub.
		hubUnserved string
		// row is the language row the leaser asks for.
		row string
		// queue is the last queue report of the connected farm.
		queue *farmwire.QueueReport
		// readAfter is how long after the listener started the reading is taken.
		readAfter time.Duration
		// wantErr is what the error or the refusal holds, where {token} stands for the path of the token file.
		// wantPending says it wraps errListenerPending,
		// and otherwise wantExpected says it wraps errFarmExpected.
		wantErr                   []string
		wantExpected, wantPending bool

		// hubFile is the hub layer's file, and machineFile the machine layer's;
		// an empty machineFile leaves it absent.
		hubFile, machineFile string
		wantFarm             gateslot.FarmConfig

		replaced bool
		cfg      gateslot.Config
		digest   string
		// provisioned are the toolchains the listener read as it started.
		provisioned []farmwire.Toolchain
		// anchor are the toolchains the anchor worktree resolves to now;
		// a language with none is not read yet.
		anchor            []farmwire.Toolchain
		peers, boundPeers []string
		// wantCause is what the drain cause names;
		// empty means no drain.
		wantCause string

		// unpaired says the call's hub holds no farm token, or the call runs outside a hub.
		// plain says the call runs in a plain git worktree of the hub's repository.
		unpaired, plain bool
		wantStart       bool

		// tokenText is what the token file holds before the call, empty for no file.
		// tokenDir puts a directory at the token path.
		tokenText string
		tokenDir  bool
		// wantNoToken says no file stands at the token path after the call.
		wantNoToken bool
	}{
		{name: "ACallInAPairedHubMayStartTheListener", call: callStart, cfg: paired, wantStart: true},
		{name: "ACallInAnUnpairedHubStartsNone", call: callStart, cfg: paired, unpaired: true},
		{name: "ACallWithTheFarmOffStartsNone", call: callStart, cfg: disabled},
		{name: "ACallInAPlainWorktreeStartsNone", call: callStart, cfg: paired, plain: true},

		{name: "AHubWithTheFarmOnServes", call: callToken, hubFile: gateslot.ConfigTemplate(), cfg: paired},
		{name: "AnEmptyConfigFileRefusesToListen", call: callToken, cfg: paired, wantNoToken: true,
			wantErr: []string{"is empty, as while it is being written"}},
		{name: "TheFarmOffRefusesToListen", call: callToken, hubFile: gateslot.ConfigTemplate(), cfg: disabled, wantNoToken: true,
			wantErr: []string{"gate.farm.enabled is false"}},
		{name: "ATokenThatCannotBeReadRefusesToListen", call: callToken, hubFile: gateslot.ConfigTemplate(), cfg: paired, tokenDir: true,
			wantErr: []string{"cannot read or make the hub's farm token"}},
		{name: "AFileThatHoldsNoTokenRefusesToListen", call: callToken, hubFile: gateslot.ConfigTemplate(), cfg: paired, tokenText: "11",
			wantErr: []string{"gate farm listen: {token} holds no farm token"}},

		{name: "AFreshListenerAwaitsItsFirstDialOfAnyPeer", call: callFarm, asksForFarm: true,
			wantErr: []string{"the farm listener started at"}, wantExpected: true},
		{name: "ACallThatDoesNotAskForTheFarmFindsNoFarm", call: callFarm, wantErr: []string{"no farm is connected"}},
		{name: "APeerBehindARelayThatIsAwayNamesTheRelay", call: callFarm, relayAway: "farm-b is reached only through mid",
			wantErr: []string{"no farm is connected", "farm-b is reached only through mid"}},
		{name: "AHubThePeerServiceDoesNotKnowIsNamed", call: callFarm, hubUnserved: "the record of hubs does not list this hub",
			relayAway: "farm-b is reached only through mid",
			wantErr:   []string{"no farm is connected", "farm-b is reached only through mid", "the record of hubs does not list this hub"}},
		{name: "AListenerPastItsFirstDialGraceAwaitsNoFarm", call: callFarm, asksForFarm: true,
			readAfter: farmlisten.FirstDialGrace, wantErr: []string{"no farm is connected"}},
		{name: "AListenerThatDrains", call: callFarm, draining: true, wantPending: true},
		{name: "NoListenerAtAll", call: callFarm, noListener: true, wantPending: true},
		{name: "AFarmOfAnotherPeerThanTheChosenOneIsRefused", call: callFarm, peer: "farm-b",
			connected: &farmlisten.Farm{Machine: "farm-one", Peer: "farm-a", Slots: 2},
			wantErr:   []string{`started as peer "farm-a", and the run asks the peer farm-b`}},
		{name: "AFarmThatNamesNoPeerIsRefusedNamingTheNewerRelease", call: callFarm, peer: "farm-b",
			connected: &farmlisten.Farm{Machine: "farm-one", Slots: 2},
			wantErr:   []string{"names no peer", "a newer signed release reaches the farm machine"}},
		{name: "AFarmThatKeepsTheTiersRowOffItselfIsRefusedForThatRow", call: callFarm, peer: "farm-b", row: "python",
			connected: &farmlisten.Farm{Machine: "farm-one", Peer: "farm-b", Slots: 2, Down: "farm-one keeps the go language row off itself"},
			queue: &farmwire.QueueReport{Refusal: "farm-one keeps the go language row off itself",
				RowRefusals: map[string]string{"python": "farm-one keeps the python language row off itself"}},
			wantErr: []string{"farm-one keeps the python language row off itself"}},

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
		{name: "AnotherToken", call: callDrain, cfg: paired, digest: "b", provisioned: current, anchor: unread,
			wantCause: filepath.Join(".lym", "farm", "token")},
		{name: "ARebuiltAnchorToolchain", call: callDrain, cfg: paired, digest: "a", provisioned: current,
			anchor:    []farmwire.Toolchain{{Language: "python", Version: "3.13.1+uv0.13.9"}},
			wantCause: `resolves its python toolchain to 3.13.1+uv0.13.9, not to the "3.12.7+uv0.13.9" the listener provisions`},
		{name: "ARebuiltAnchorToolchainOfASecondLanguage", call: callDrain, cfg: paired, digest: "a", provisioned: both,
			anchor:    []farmwire.Toolchain{both[0], {Language: "python", Version: "3.13.1+uv0.13.9"}},
			wantCause: `resolves its python toolchain to 3.13.1+uv0.13.9, not to the "3.12.7+uv0.13.9" the listener provisions`},
		{name: "AnAnchorToolchainOfASecondLanguageTheListenerDidNotReadAtStart", call: callDrain, cfg: paired, digest: "a",
			provisioned: both[:1], anchor: both, wantCause: "its python toolchain to 3.12.7+uv0.13.9, which the listener did not read as it started"},
		{name: "ASecondLanguageNotReadAgainYet", call: callDrain, cfg: paired, digest: "a", provisioned: both, anchor: both[:1]},
		{name: "TheProvisionedAnchorToolchain", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: current},
		{name: "NothingChanged", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread},
		{name: "AnAnchorToolchainTheListenerDidNotReadAtStart", call: callDrain, cfg: paired, digest: "a", provisioned: unread, anchor: current,
			wantCause: "the hub's anchor worktree now resolves its python toolchain to 3.12.7+uv0.13.9, which the listener did not read as it started"},
		{name: "AnotherLivePeer", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			peers: []string{"farm-b"}, boundPeers: []string{"farm-a"}, wantCause: "live peers are now farm-b"},
		{name: "AFurtherLivePeer", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			peers: []string{"farm-a", "farm-b"}, boundPeers: []string{"farm-a"}, wantCause: "live peers are now farm-a, farm-b"},
		{name: "TheSameLivePeer", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			peers: []string{"farm-a"}, boundPeers: []string{"farm-a"}},
		{name: "TheLivePeersInAnotherOrder", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			peers: []string{"farm-b", "farm-a"}, boundPeers: []string{"farm-a", "farm-b"}, wantCause: "live peers are now farm-b, farm-a"},
		{name: "NoLivePeerNow", call: callDrain, cfg: paired, digest: "a", provisioned: current, anchor: unread,
			boundPeers: []string{"farm-a"}},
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
					farmkit.Listen(t, paths)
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
						record.Farms, record.Queue = []farmlisten.Farm{*tt.connected}, tt.queue
					}
					if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
						t.Fatal(err)
					}
				}
				readAt := time.Now().Add(tt.readAfter)

				leaser := listenerLeaser{location: location, asksForFarm: tt.asksForFarm, peer: tt.peer, row: tt.row,
					now: func() time.Time { return readAt }, relayAway: func(string) string { return tt.relayAway },
					hubUnserved: func(string) string { return tt.hubUnserved }}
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
				dirs := hubDirs(t, tt.hubFile)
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
				drains, cause := listenerDrainCause(tt.replaced, tt.cfg, tt.boundPeers, tt.peers, "a", tt.digest, tt.provisioned, tt.anchor)
				if drains != (tt.wantCause != "") || !strings.Contains(cause, tt.wantCause) || (tt.wantCause == "" && cause != "") {
					t.Errorf("listenerDrainCause() = %v, %q; want a cause naming %q", drains, cause, tt.wantCause)
				}
			case callStart:
				e := &execution{cfg: tt.cfg, paired: !tt.unpaired, plain: tt.plain}
				if got := e.mayStartListener(); got != tt.wantStart {
					t.Errorf("mayStartListener() = %v; want %v", got, tt.wantStart)
				}
			case callToken:
				tokenPath := filepath.Join(t.TempDir(), "token")
				if tt.tokenDir {
					if err := os.Mkdir(tokenPath, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if tt.tokenText != "" {
					if err := os.WriteFile(tokenPath, []byte(tt.tokenText), 0o600); err != nil {
						t.Fatal(err)
					}
				}

				token, refusal := listenerToken(hubDirs(t, tt.hubFile), tt.cfg, tokenPath)

				for _, want := range tt.wantErr {
					if want = strings.ReplaceAll(want, "{token}", tokenPath); !strings.Contains(refusal, want) {
						t.Errorf("listenerToken() refusal = %q; want it to hold %q", refusal, want)
					}
				}
				if tt.wantErr == nil {
					data, err := os.ReadFile(tokenPath)
					if refusal != "" || err != nil || len(token) != farmTokenBytes || hex.EncodeToString(token) != string(data) {
						t.Errorf("listenerToken() = %x, %q; want the token of the file, which holds %q, %v", token, refusal, data, err)
					}
				}
				if _, err := os.Stat(tokenPath); tt.wantNoToken && !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("stat of the token file = %v; want no file", err)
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
	queueWithRoot.RAMRootMB, queueWithRoot.RAMRootFreeMB, queueWithRoot.RAMRootBoundMB = 32768, 9000, 8192
	queueWithRoot.DiskRoot = &farmwire.DiskRoot{SizeMB: 1000000, FreeMB: 700000, BoundMB: 204800, HeldMB: 12000}
	queueWithRoot.Alone = &farmwire.AloneRun{Peer: "neve", Hub: "AB", Tier: "tier2", Since: at, ExpectedSeconds: 90}
	tests := []struct {
		name   string
		record farmlisten.State
		live   bool
		// reason is what the down reason holds;
		// empty means the farm is up.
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
		{"ABindFailureNamesItsCause", farmlisten.State{BindCause: "cannot listen on the socket farms.sock"}, true,
			"cannot listen on the socket farms.sock", 0, false, 0},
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
			var wantRAM, wantDisk, wantAlone any
			if tt.record.Queue.RAMRootMB != 0 {
				wantAlone = map[string]any{
					"peer": "neve", "hub": "AB", "tier": "tier2", "waiting": false,
					"since": "2026-12-03T12:00:00Z", "expected_seconds": 90, "expected_end": "2026-12-03T12:01:30Z",
				}
				wantRAM = map[string]any{"size_mb": int64(32768), "free_mb": int64(9000), "bound_mb": int64(8192)}
				wantDisk = map[string]any{
					"size_mb": int64(1000000), "free_mb": int64(700000), "bound_mb": int64(204800), "held_mb": int64(12000),
				}
			}
			if !reflect.DeepEqual(got["ram_root"], wantRAM) || !reflect.DeepEqual(got["disk_root"], wantDisk) {
				t.Errorf("farmStatusOf() roots = %v and %v; want %v and %v", got["ram_root"], got["disk_root"], wantRAM, wantDisk)
			}
			if !reflect.DeepEqual(got["alone"], wantAlone) {
				t.Errorf("farmStatusOf() alone = %v; want %v", got["alone"], wantAlone)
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

func TestServesPeers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farmUser := farmcore.PeerEntry{Name: "farm-a", Destination: "ssh://lymfarm@farm.lan:2222"}
	ownUser := farmcore.PeerEntry{Name: "own", OwnUser: true}
	tests := []struct {
		name   string
		record farmlisten.State
		peer   farmcore.PeerChoice
		want   bool
	}{
		{"AHubWithNoLivePeerIsServedByAnyListener", farmlisten.State{Peer: "farm-b"}, farmcore.PeerChoice{}, true},
		{"TheOneLivePeer", farmlisten.State{Peer: "farm-a"}, farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser}}, true},
		{"AFurtherPeerAfterTheFirst", farmlisten.State{Peer: "farm-a", Others: []farmlisten.Link{{Peer: "own"}}},
			farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser, ownUser}}, true},
		{"AFurtherPeerTheListenerDoesNotHold", farmlisten.State{Peer: "farm-a"},
			farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser, ownUser}}, false},
		{"AListenerThatHoldsAnyFarm", farmlisten.State{}, farmcore.PeerChoice{Live: []farmcore.PeerEntry{farmUser}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := servesPeers(tt.record, tt.peer); got != tt.want {
				t.Errorf("servesPeers() = %v; want %v", got, tt.want)
			}
		})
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
	farmkit.Listen(t, paths)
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
		if got := e.decideRoute(tierRun{}, []peerFarm{{peer: "farm-b", err: err}}, map[string]string{}, "", 0); got.Route != farmcore.RouteWait {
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
			if got := e.decideRoute(tierRun{}, []peerFarm{{peer: "farm-b", err: err}}, map[string]string{}, "", 0); got.Route != want {
				t.Errorf("decideRoute() of a farm-host call of the %q key, down for %v with the deploy lock held %v, = route %d over %v; want %d",
					gate, lack.age, lack.deploying, got.Route, err, want)
			}
		}
	}

	// A replacing start ends a listener of another build or config.
	// It also ends one of the installed build while a further peer's farm awaits that build's release.
	// It leaves such a listener while a run is active.
	token := make([]byte, farmTokenBytes)
	unlistened := &lymcwd.Location{HubPath: filepath.Join(dir, "unlistened")}
	if err := os.MkdirAll(filepath.Dir(farmTokenPath(unlistened)), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, hub := range []*lymcwd.Location{location, unlistened} {
		if err := os.WriteFile(farmTokenPath(hub), []byte(hex.EncodeToString(token)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lym := filepath.Join(dir, "lym")
	if err := os.WriteFile(lym, []byte("the installed lym"), 0o700); err != nil {
		t.Fatal(err)
	}
	record.TokenSHA256 = farmlisten.TokenDigest(token)
	if record.BinarySHA256, err = lymrelease.FileSHA256(lym); err != nil {
		t.Fatal(err)
	}
	installed, served := record.BinarySHA256, record.TokenSHA256
	const otherDigest = "another digest"
	for _, tt := range []struct {
		name           string
		hub            *lymcwd.Location
		farmOff        bool
		binary, served string
		awaits         bool
		activeRuns     int
		want           listenerReplace
	}{
		{"the farm off", location, true, otherDigest, served, false, 0, replaceNothing},
		{"no farm token", &lymcwd.Location{HubPath: filepath.Join(dir, "unpaired")}, false, otherDigest, served, false, 0, replaceNothing},
		{"no live listener", unlistened, false, "", "", false, 0, replaceStart},
		{"the installed build", location, false, installed, served, false, 0, replaceStart},
		{"the installed build and an active run", location, false, installed, served, false, 1, replaceStart},
		{"another build", location, false, otherDigest, served, false, 0, replaceEndAndStart},
		{"no build recorded", location, false, "", served, false, 0, replaceEndAndStart},
		{"another token", location, false, installed, otherDigest, false, 0, replaceEndAndStart},
		{"a further farm awaiting the release", location, false, installed, served, true, 0, replaceEndAndStart},
		{"another build and an active run", location, false, otherDigest, served, false, 1, replaceLeave},
		{"another token and an active run", location, false, installed, otherDigest, false, 1, replaceLeave},
		{"a further farm awaiting the release and an active run", location, false, installed, served, true, 1, replaceLeave},
	} {
		record.BinarySHA256, record.TokenSHA256, record.ActiveRuns = tt.binary, tt.served, tt.activeRuns
		record.Farms[0].AwaitsOwnRelease = false
		record.Others = []farmlisten.Link{{Peer: "farm-c", Farms: []farmlisten.Farm{{Machine: "farm-two", AwaitsOwnRelease: tt.awaits}}}}
		if err := state.WriteJSON(paths.State, paths.State+".lock", record); err != nil {
			t.Fatal(err)
		}
		cfg := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: !tt.farmOff}}
		got, err := decideListenerReplace(tt.hub, cfg, farmcore.PeerChoice{}, func() (string, error) { return lym, nil })
		if err != nil || got != tt.want {
			t.Errorf("decideListenerReplace() with %s = %d, %v; want %d", tt.name, got, err, tt.want)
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

func TestChoosePeerFarm(t *testing.T) {
	tiergate.Require(t, 0)
	// The test sets the process's environment through t.Setenv, so it does not run in parallel.
	const septim = "ssh://lymfarm@septim:2222"
	linked := []peerengine.Peer{{Name: "test-peer", SSH: septim, Mode: peerengine.ModeFarmUser}}
	tests := []struct {
		name string
		// peers are the record's linked peers, nil for no record;
		// unreadable then takes the record's permissions.
		unreadable bool
		peers      []peerengine.Peer
		// wantDestination is the SSH destination of the chosen peer.
		wantDestination string
		wantBar         farmcore.PeerBar
		// wantRecordError says the choice names why the record could not be read.
		wantRecordError bool
		// then changes the written record before the choice;
		// nil leaves it.
		then func(t *testing.T, stateHome string)
	}{
		{"ALinkedPeerIsChosen", false, linked, septim, farmcore.PeerChosen, false, nil},
		{"NoLinkedPeer", false, []peerengine.Peer{}, "", farmcore.PeerNoneLinked, false, nil},
		{"AnUnreadableRecordReadsAsNoLinkedPeer", true, linked, "", farmcore.PeerNoneLinked, true, nil},
		{"AnOwnUserPeerHasNoDestination", false, []peerengine.Peer{{Name: "test-peer", SSH: septim, Mode: peerengine.ModeOwnUser}},
			"", farmcore.PeerChosen, false, nil},
		{"AMachineThatHasNotJoined", false, nil, "", farmcore.PeerNotJoined, false, nil},
		{"AMachineThatMayNotSend", false, linked, "", farmcore.PeerNotSending, false, stopSending},
		{"APeerThatDoesNotFarmForThisMachine", false, linked, "", farmcore.PeerNotFarming, false, stopFarmingForUs},
		{"APeerThatBlocksThisMachine", false, linked, "", farmcore.PeerBlocksUs, false, blockUs},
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

			choice := choosePeerFarm()

			if choice.Destination != tt.wantDestination || choice.Bar != tt.wantBar || (choice.RecordError != "") != tt.wantRecordError {
				t.Errorf("choosePeerFarm() = destination %q, bar %d, record error %q; want destination %q, bar %d, record error named: %t",
					choice.Destination, choice.Bar, choice.RecordError, tt.wantDestination, tt.wantBar, tt.wantRecordError)
			}
		})
	}
}

func TestReadyHubForFarmRecordsANewHubAndSignalsItsListener(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	userState, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatal(err)
	}
	signal := filepath.Join(userState, netdirs.PeersDirName, netdirs.PeerFarmSignalName)
	if err := os.MkdirAll(filepath.Dir(signal), 0o700); err != nil {
		t.Fatal(err)
	}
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
	board := fabriclayout.BoltDir(location.HubPath)
	if err := os.MkdirAll(board, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fabricengine.WriteShortname(board, "zz"); err != nil {
		t.Fatal(err)
	}
	farmkit.Listen(t, farmPaths(location))
	var stderr bytes.Buffer
	readyHubForFarm(location, &stderr)
	entry, listed, err := hubregistry.Records{StateDir: userState}.Find(location.HubPath)
	if err != nil || !listed || entry.Shortname != "zz" || entry.SocketPath == "" {
		t.Errorf("Find() after a new hub's call = %+v, %v, %v; want it listed as zz with its socket, stderr %q", entry, listed, err, stderr.String())
	}
	if _, err := os.Stat(signal); err != nil {
		t.Errorf("stat of the peer service's farm signal = %v; want it written", err)
	}
}
