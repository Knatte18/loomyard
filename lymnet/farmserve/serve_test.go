// serve_test.go covers the serve mode's flows with a hub, its lock, its farm connections and what a start removes.
// The test holds the hub's end of each connection to the server's socket.

package farmserve

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// startServer runs a server over opts and returns once it takes farm connections.
// The returned stop ends it, waits for it and fails the test when it ended with an error;
// cleanup calls it too.
func startServer(t *testing.T, opts Options) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready, ended := make(chan struct{}), make(chan struct{})
	opts.Ready = func() { close(ready) }
	var runErr error
	go func() {
		defer close(ended)
		runErr = Run(ctx, opts)
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		<-ended
		if runErr != nil {
			t.Errorf("Run() error = %v", runErr)
		}
	})
	t.Cleanup(stop)
	select {
	case <-ready:
	case <-ended:
		t.Fatalf("Run() ended with %v before it took farm connections", runErr)
	case <-time.After(time.Minute):
		t.Fatal("the server took no farm connection within a minute")
	}
	return stop
}

// hubSession is a hub's end of one connection to a server, past the server's Hello.
type hubSession struct {
	conn  *farmwire.Conn
	hello farmwire.Hello
	// frames yields every later frame of the server and closes once the connection ends.
	frames <-chan farmwire.Frame
}

// connectHub connects pairing's hub to the server that runs over opts, and returns once the hub has read its Hello.
// The connection is closed when the test ends.
func connectHub(t *testing.T, opts Options, pairing farmwire.Pairing) *hubSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	raw, err := FarmServer{StatusDirs: []string{opts.StatusDir}}.ConnectFarm(ctx, pairing)
	mustDo(t, err)
	t.Cleanup(func() { raw.Close() })
	token, err := hex.DecodeString(pairing.Token)
	mustDo(t, err)
	conn, err := farmwire.Handshake(ctx, raw, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
	mustDo(t, err)
	first, err := farmkit.Receive(t, conn)
	mustDo(t, err)
	if first.Type != farmwire.FrameHello {
		t.Fatalf("first frame = %+v; want the server's Hello", first)
	}
	// Wide enough for every frame a flow leaves unread, so the server's sends never block.
	frames := make(chan farmwire.Frame, 64)
	go func() {
		defer close(frames)
		for {
			frame, err := conn.Receive()
			if err != nil {
				return
			}
			frames <- frame
		}
	}()
	return &hubSession{conn: conn, hello: bodyOf[farmwire.Hello](t, first), frames: frames}
}

// send sends message to the server as a frame of frameType for the run runID.
func (h *hubSession) send(t *testing.T, frameType farmwire.FrameType, runID uint32, message any) {
	t.Helper()
	body, err := json.Marshal(message)
	mustDo(t, err)
	mustDo(t, h.conn.Send(farmwire.Frame{Type: frameType, RunID: runID, Body: body}))
}

// receive reads frames until it has one of each of types, and returns them by type.
func (h *hubSession) receive(t *testing.T, types ...farmwire.FrameType) map[farmwire.FrameType]farmwire.Frame {
	t.Helper()
	got := map[farmwire.FrameType]farmwire.Frame{}
	for len(got) < len(types) {
		frame, open := h.next(t)
		if !open {
			t.Fatalf("the connection ended; want a frame of each of %v, got %v", types, got)
		}
		if slices.Contains(types, frame.Type) {
			got[frame.Type] = frame
		}
	}
	return got
}

// provision sends request as the hub's Provision and returns the server's answer.
func (h *hubSession) provision(t *testing.T, request farmwire.Provision) farmwire.ProvisionState {
	t.Helper()
	h.send(t, farmwire.FrameProvision, 0, request)
	return bodyOf[farmwire.ProvisionState](t, h.receive(t, farmwire.FrameProvisionState)[farmwire.FrameProvisionState])
}

// closed reads frames until the server ends the connection.
func (h *hubSession) closed(t *testing.T) {
	t.Helper()
	for open := true; open; {
		_, open = h.next(t)
	}
}

// next returns the server's next frame, and false once the connection ended.
func (h *hubSession) next(t *testing.T) (farmwire.Frame, bool) {
	t.Helper()
	select {
	case frame, open := <-h.frames:
		return frame, open
	case <-time.After(awaitDeadline):
		t.Fatalf("no frame and no end of the connection within %v", awaitDeadline)
		return farmwire.Frame{}, false
	}
}

// bodyOf returns the message frame carries.
func bodyOf[T any](t *testing.T, frame farmwire.Frame) T {
	t.Helper()
	var message T
	mustDo(t, json.Unmarshal(frame.Body, &message))
	return message
}

func TestRun(t *testing.T) {
	tiercheck.Require(t, 0)
	if runtime.GOOS != "linux" {
		t.Skip("a farm server takes connections on Linux alone")
	}
	t.Parallel()

	own := strings.Repeat("a", 64)
	lease := farmwire.LeaseRequest{RunID: 7, Slots: 1, Tier: "tier1"}
	// refusedLease reads the answer to lease and fails the test unless it refuses it for a cause naming want.
	refusedLease := func(t *testing.T, frame farmwire.Frame, want string) {
		t.Helper()
		got := bodyOf[farmwire.LeaseAnswer](t, frame)
		if got.RunID != lease.RunID || got.Granted || !strings.Contains(got.Refusal, want) {
			t.Errorf("lease answer = %+v; want run %d refused for a cause naming %q", got, lease.RunID, want)
		}
	}

	for _, tt := range []struct {
		name   string
		policy peerengine.Policy
		// row is the language row the hub's pairing names, empty for none, and otherRows are the further ones.
		row       string
		otherRows []string
		drive     func(t *testing.T, hub *hubSession, policyFile string)
	}{
		{
			name: "ACoveredPeerIsAdmittedAndAnsweredItsShare", policy: kitPolicy(2, farmkit.Origin),
			drive: func(t *testing.T, hub *hubSession, _ string) {
				report := bodyOf[farmwire.QueueReport](t, hub.receive(t, farmwire.FrameQueueReport)[farmwire.FrameQueueReport])
				state := hub.provision(t, farmwire.Provision{})
				if hub.hello.Slots != 2 || report.Slots != 2 || !state.Ready {
					t.Errorf("pool %d, peer's slots %d, provision %+v; want 2 of 2 and it ready", hub.hello.Slots, report.Slots, state)
				}
			},
		},
		{
			name: "AKeptOffHubIsRefusedAtItsProvisionAndClosedOnceTheKeepOffIsRemoved", policy: keptOffPolicy("go"), row: "go",
			drive: func(t *testing.T, hub *hubSession, policyFile string) {
				state := hub.provision(t, farmwire.Provision{})
				if state.Ready || !strings.Contains(state.Down, "keeps the go language row off itself") {
					t.Errorf("provision state = %+v; want it down for the kept-off row", state)
				}
				farmkit.WritePolicy(t, policyFile, kitPolicy(2, farmkit.Origin))
				hub.closed(t)
			},
		},
		{
			// The admitted row's lease gets as far as the RAM root, which this server has none of.
			// A lease that names no row, as one of an earlier build does, is one of the pairing's own row.
			name:   "AHubWithOneOfItsRowsKeptOffIsRefusedTheLeasesOfThatRowAlone",
			policy: keptOffPolicy("go"), row: "go", otherRows: []string{"python", "rust"},
			drive: func(t *testing.T, hub *hubSession, _ string) {
				report := bodyOf[farmwire.QueueReport](t, hub.receive(t, farmwire.FrameQueueReport)[farmwire.FrameQueueReport])
				if report.Refusal != "" || len(report.RowRefusals) != 1 || !strings.Contains(report.RowRefusals["go"], "keeps the go language row off itself") {
					t.Errorf("queue report refuses %q and the rows %q; want the go row alone refused", report.Refusal, report.RowRefusals)
				}
				if state := hub.provision(t, farmwire.Provision{}); !state.Ready {
					t.Errorf("provision state = %+v; want it ready for the rows that are not kept off", state)
				}
				for _, asked := range []struct{ row, wantRefusal string }{
					{"go", "keeps the go language row off itself"}, {"", "keeps the go language row off itself"},
					{"python", "no usable RAM root"}, {"rust", "no usable RAM root"},
				} {
					request := lease
					request.Row = asked.row
					hub.send(t, farmwire.FrameLeaseRequest, 0, request)
					refusedLease(t, hub.receive(t, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer], asked.wantRefusal)
				}
			},
		},
		{
			name: "ALeaseThatWaitedForItsProvisionIsRefusedWithoutARAMRoot", policy: kitPolicy(2, farmkit.Origin),
			drive: func(t *testing.T, hub *hubSession, _ string) {
				hub.send(t, farmwire.FrameLeaseRequest, 0, lease)
				hub.send(t, farmwire.FrameProvision, 0, farmwire.Provision{})
				refusedLease(t, hub.receive(t, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer], "no usable RAM root")
			},
		},
		{
			name: "ALeaseIsRefusedAsThePolicyReadsOnceTheFarmRoleIsDropped", policy: kitPolicy(2, farmkit.Origin),
			drive: func(t *testing.T, hub *hubSession, policyFile string) {
				servingOff := kitPolicy(2, farmkit.Origin)
				servingOff.ServingOff = true
				farmkit.WritePolicy(t, policyFile, servingOff)
				hub.send(t, farmwire.FrameLeaseRequest, 0, lease)
				refusedLease(t, hub.receive(t, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer], "has no farm role")
			},
		},
		{
			name: "ARunStartOfALeaseTheFarmDoesNotHoldEndsWithNoResult", policy: kitPolicy(2, farmkit.Origin),
			drive: func(t *testing.T, hub *hubSession, _ string) {
				hub.send(t, farmwire.FrameRunStart, 7, farmwire.RunRequest{})
				got := hub.receive(t, farmwire.FrameRunEnd)[farmwire.FrameRunEnd]
				if got.RunID != 7 || len(got.Body) != 0 {
					t.Errorf("run end = run %d with body %q; want run 7 with an empty body", got.RunID, got.Body)
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := options(t, t.TempDir())
			opts.BuildID, opts.DpkgStatus, opts.PolicyRecheck = own, dpkgRecording, time.Second
			opts.PolicyFile = farmkit.PolicyFile(t, tt.policy)
			startServer(t, opts)
			pairing := pairingOf("hub", tokenOne)
			pairing.Row, pairing.OtherRows = tt.row, tt.otherRows

			tt.drive(t, connectHub(t, opts, pairing), opts.PolicyFile)
		})
	}

	// releasing returns the options of a run over dir whose own build is the stored release of serial 20.
	signer := netkit.Signer(1)
	releasing := func(t *testing.T, dir string) Options {
		t.Helper()
		opts := options(t, dir)
		opts.BuildID = storeRelease(t, releaseDirs(dir).ReleaseDir(), signer, 20, "own lym")
		return opts
	}
	// push sends hub a release of serial 30 and then plugin as its plugin tar, or the release's own tar when plugin is nil.
	push := func(t *testing.T, hub *hubSession, plugin []byte) {
		t.Helper()
		lym := filepath.Join(t.TempDir(), "lym")
		mustDo(t, os.WriteFile(lym, []byte("pushed lym"), 0o600))
		ref, tar := netkit.Plugin(t, "plugin")
		signed := netkit.Release(t, signer, 30, "commit", lym, ref, tar)
		if plugin == nil {
			plugin = tar
		}
		hub.send(t, farmwire.FrameReleasePush, 0, farmwire.ReleasePush{Manifest: signed.Manifest, Signature: signed.Signature})
		hub.send(t, farmwire.FrameReleasePushChunk, 0,
			farmwire.ReleaseChunk{Part: farmwire.ReleasePartPlugin, Data: plugin, Last: true})
	}

	t.Run("AReleaseTakenFromOneHubIsRefusedToTheNextWhoseConnectionClosesOnceThatUpdateEnds", func(t *testing.T) {
		t.Parallel()
		opts := releasing(t, t.TempDir())
		startServer(t, opts)
		one, two := connectHub(t, opts, pairingOf("one", tokenOne)), connectHub(t, opts, pairingOf("two", tokenTwo))
		push(t, one, nil)
		// The answer to a later frame tells that the server has taken the pushed frames.
		one.send(t, farmwire.FrameRunStart, 7, farmwire.RunRequest{})
		one.receive(t, farmwire.FrameRunEnd)

		push(t, two, nil)

		state := bodyOf[farmwire.ProvisionState](t, two.receive(t, farmwire.FrameProvisionState)[farmwire.FrameProvisionState])
		if state.Ready || !strings.Contains(state.Down, "from another caller") {
			t.Errorf("provision state = %+v; want it down while the other hub's update is taken", state)
		}
		mustDo(t, one.conn.Close())
		two.closed(t)
	})

	t.Run("AReleaseWhosePluginTarDoesNotMatchItsTreeHashIsGivenUp", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		opts := releasing(t, dir)
		startServer(t, opts)
		hub := connectHub(t, opts, pairingOf("hub", tokenOne))
		_, otherTar := netkit.Plugin(t, "another plugin")

		push(t, hub, otherTar)

		hub.closed(t)
		if got := storedSerial(t, releaseDirs(dir).ReleaseDir()); got != 20 {
			t.Errorf("stored serial = %d; want the running release's 20", got)
		}
	})

	for _, tt := range []struct {
		name    string
		pid     string
		wantErr []string
	}{
		{"AHeldLockWhoseHolderTakesNoConnectionNamesTheHolder", "4242\n", []string{"pid 4242", "`kill 4242` as the farm user"}},
		{"AHeldLockWithNoPidFileNamesTheLock", "", []string{netdirs.FarmServerLockName, "`kill <pid>` as the farm user"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			held, err := filelock.Acquire(filepath.Join(dir, netdirs.FarmServerLockName))
			mustDo(t, err)
			t.Cleanup(func() { held.Release() })
			if tt.pid != "" {
				mustDo(t, os.WriteFile(filepath.Join(dir, netdirs.FarmServerPidName), []byte(tt.pid), 0o600))
			}
			opts := options(t, dir)
			probed := false
			opts.Probe = func() error {
				probed = true
				return nil
			}
			// Every try at the lock follows the last at once.
			opts.After = func(time.Duration) <-chan time.Time {
				ready := make(chan time.Time, 1)
				ready <- time.Time{}
				return ready
			}

			err = Run(context.Background(), opts)

			if !errors.Is(err, ErrRunning) {
				t.Fatalf("Run() error = %v; want ErrRunning", err)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run() error = %q; want it to name %q", err, want)
				}
			}
			if probed {
				t.Error("Run() ran the start probe while another server held the lock; want none")
			}
		})
	}

	for _, tt := range []struct {
		name    string
		hub     string
		token   []byte
		version int
		// peer is the pairing's peer;
		// empty means the kit's.
		peer    string
		wantErr string
	}{
		{"AShortToken", "hub", []byte{1}, farmwire.HandshakeVersion, "", "field token"},
		{"AHubNameThatIsAPath", "../hub", tokenOne, farmwire.HandshakeVersion, "", "field hub"},
		{"APeerNameThatIsAPath", "hub", tokenOne, farmwire.HandshakeVersion, "..", "field peer"},
		{"AnotherHandshakeVersion", "hub", tokenOne, farmwire.HandshakeVersion + 1, "", "field handshake_version"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := options(t, t.TempDir())
			startServer(t, opts)
			pairing := pairingOf(tt.hub, tt.token)
			pairing.Peer, pairing.HandshakeVersion = cmp.Or(tt.peer, farmkit.Peer), tt.version

			conn, err := FarmServer{StatusDirs: []string{opts.StatusDir}}.ConnectFarm(context.Background(), pairing)

			if err == nil {
				conn.Close()
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ConnectFarm() error = %v; want the server's refusal naming %q", err, tt.wantErr)
			}
		})
	}

	t.Run("EachHubIsGreetedAndItsNextConnectionEndsItsEarlierOneAlone", func(t *testing.T) {
		t.Parallel()
		opts := options(t, t.TempDir())
		const otherOrigin = "https://example.invalid/other/hub.git"
		opts.PolicyFile = farmkit.PolicyFile(t, kitPolicy(3, farmkit.Origin, otherOrigin))
		startServer(t, opts)
		one, two := connectHub(t, opts, pairingOf("one", tokenOne)), connectHub(t, opts, pairingOf("two", tokenTwo))
		namesakePairing := pairingOf("one", tokenTwo)
		namesakePairing.Origin = otherOrigin
		namesake := connectHub(t, opts, namesakePairing)
		want := farmwire.Hello{
			BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: 3, Machine: "septim", PeerName: farmkit.FarmPeer,
			GoVersions: []string{}, Toolchains: []farmwire.Toolchain{}, Packages: []string{},
			ReleasePin: encodedKey(signer), ReleasePinMachine: "septim",
			Languages: []farmwire.Language{"go", "dotnet", "python", "typescript", "rust"},
		}
		for hub, got := range map[string]farmwire.Hello{"one": one.hello, "two": two.hello} {
			if !reflect.DeepEqual(got, want) {
				t.Errorf("hub %s read Hello %+v; want %+v", hub, got, want)
			}
		}
		if state := one.provision(t, farmwire.Provision{}); !state.Ready {
			t.Errorf("provision state of hub one beside its namesake of another origin = %+v; want it served", state)
		}

		again := connectHub(t, opts, pairingOf("one", tokenOne))

		one.closed(t)
		for hub, session := range map[string]*hubSession{"one": again, "two": two, "one of another origin": namesake} {
			if state := session.provision(t, farmwire.Provision{}); !state.Ready {
				t.Errorf("provision state of hub %s = %+v; want its connection served", hub, state)
			}
		}
	})

	t.Run("ALeaseUnderAHoldOnTheServerIsAnsweredOnlyOnceTheHoldEnds", func(t *testing.T) {
		t.Parallel()
		opts := options(t, t.TempDir())
		startServer(t, opts)
		hub := connectHub(t, opts, pairingOf("hub", tokenOne))
		hub.provision(t, farmwire.Provision{})
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()

		resume, err := FarmServer{StatusDirs: []string{opts.StatusDir}}.HoldRuns(ctx)

		mustDo(t, err)
		hub.send(t, farmwire.FrameLeaseRequest, 0, lease)
		for held := false; !held; {
			frame, open := hub.next(t)
			if !open || frame.Type == farmwire.FrameLeaseAnswer {
				t.Fatalf("frame under the hold = %+v, open %v; want the lease queued", frame, open)
			}
			if frame.Type == farmwire.FrameQueueReport {
				report := bodyOf[farmwire.QueueReport](t, frame)
				held = report.Hold == holdReason && len(report.Queued) == 1
			}
		}
		resume()
		refusedLease(t, hub.receive(t, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer], "no usable RAM root")
	})

	t.Run("ARefusedDistributionIsAskedForAgainAfterAWaitThatGrowsUntilOneIsKept", func(t *testing.T) {
		t.Parallel()
		opts := options(t, t.TempDir())
		lifted, waits := make(chan time.Time), make(chan time.Duration, 8)
		opts.After = func(wait time.Duration) <-chan time.Time {
			waits <- wait
			return lifted
		}
		startServer(t, opts)
		sent := tarStream(t, map[string]string{"dotnet": "host"}, "dotnet")
		digest, err := farmwire.DistributionDigest(bytes.NewReader(sent))
		mustDo(t, err)
		other := strings.Repeat("0", 64)

		for i, step := range []struct {
			// named is the digest the hub names for the distribution it sends.
			named string
			// wantWait is the wait before the farm closes the connection, 0 for a distribution that is kept.
			wantWait time.Duration
		}{{other, time.Minute}, {other, 4 * time.Minute}, {digest, 0}, {other, time.Minute}} {
			hub := connectHub(t, opts, pairingOf("hub", tokenOne))
			hub.send(t, farmwire.FrameProvision, 0, farmwire.Provision{
				Toolchain: farmwire.Toolchain{Language: "dotnet", Version: "8.0.100", Digest: step.named}, SendsToolchain: true,
			})
			mustDo(t, hub.conn.Send(farmwire.Frame{Type: farmwire.FrameToolchainData, Body: sent}))
			mustDo(t, hub.conn.Send(farmwire.Frame{Type: farmwire.FrameToolchainEnd}))
			state := bodyOf[farmwire.ProvisionState](t, hub.receive(t, farmwire.FrameProvisionState)[farmwire.FrameProvisionState])
			if state.Ready != (step.wantWait == 0) {
				t.Fatalf("send %d: provision state = %+v; want ready %v", i, state, step.wantWait == 0)
			}
			if state.Ready {
				continue
			}
			if wait := farmkit.OutcomeOf(t, waits); wait != step.wantWait {
				t.Errorf("send %d: wait before the connection closes = %v; want %v", i, wait, step.wantWait)
			}
			lifted <- time.Time{}
			hub.closed(t)
		}
	})

	t.Run("AStartRemovesThePairingsAnEarlierBuildStored", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		pairings := filepath.Join(dir, netdirs.FarmPairingsDirName)
		mustDo(t, os.MkdirAll(filepath.Join(pairings, farmkit.Peer), 0o700))
		for _, path := range []string{"old.json", filepath.Join(farmkit.Peer, "hub.json")} {
			mustDo(t, os.WriteFile(filepath.Join(pairings, path), []byte(`{"hub":"hub","candidates":["old:1"]}`), 0o600))
		}

		startServer(t, options(t, dir))

		if _, err := os.Stat(pairings); !os.IsNotExist(err) {
			t.Errorf("stat of the earlier build's pairings = %v; want them removed", err)
		}
	})

	t.Run("TheToolchainParentsLiveLockIsHeldSharedWhileTheServerRuns", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		liveLock := filepath.Join(dir, netdirs.FarmToolchainLiveLockName)
		stop := startServer(t, options(t, dir))
		if sole, ok, err := filelock.TryAcquire(liveLock); err != nil || ok {
			t.Errorf("TryAcquire() while serving = ok %v, %v; want the serving Run to hold the live lock shared", ok, err)
			if ok {
				_ = sole.Release()
			}
		}

		stop()

		sole, ok, err := filelock.TryAcquire(liveLock)
		if err != nil || !ok {
			t.Fatalf("TryAcquire() after Run = ok %v, %v; want the live lock released", ok, err)
		}
		_ = sole.Release()
	})

	for _, tt := range []struct {
		name     string
		language farmwire.Language
		version  string
		// liveServer has another live server share the toolchain parent.
		liveServer bool
	}{
		{"AStartRemovesTheStagingDirectoriesAndUnusedDistributionsOfGo", farmwire.LanguageGo, "go1.99.0", false},
		{"AStartRemovesTheStagingDirectoriesAndUnusedDistributionsOfDotnet", farmwire.Language("dotnet"), "8.0.100", false},
		{"AStartBesideAnotherLiveServerOfTheToolchainParentRemovesNeither", farmwire.LanguageGo, "go1.99.0", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.liveServer {
				live, err := filelock.AcquireShared(filepath.Join(dir, netdirs.FarmToolchainLiveLockName))
				mustDo(t, err)
				t.Cleanup(func() { _ = live.Release() })
			}
			toolchains := filepath.Join(dir, netdirs.FarmToolchainDirName(string(tt.language)))
			staging, kept := filepath.Join(toolchains, ".incoming-x"), filepath.Join(toolchains, tt.version+"@"+strings.Repeat("a", 64))
			// One lies under the name an earlier build gave it, which holds no digest.
			unused := []string{filepath.Join(toolchains, tt.version), filepath.Join(toolchains, tt.version+"@"+strings.Repeat("b", 64))}
			for _, made := range append([]string{staging, kept}, unused...) {
				mustDo(t, os.MkdirAll(made, 0o755))
			}
			lastUse := time.Now().Add(-8 * 24 * time.Hour)
			for _, dir := range unused {
				mustDo(t, os.Chtimes(dir, lastUse, lastUse))
			}
			mustDo(t, os.WriteFile(filepath.Join(staging, "toolchain.tar"), []byte("partial"), 0o600))

			startServer(t, options(t, dir))

			if _, err := os.Stat(staging); os.IsNotExist(err) != !tt.liveServer {
				t.Errorf("staging directory stat error = %v; want it removed only with no other live server", err)
			}
			if _, err := os.Stat(kept); err != nil {
				t.Errorf("stat of the distribution used of late = %v; want it kept", err)
			}
			for _, dir := range unused {
				if _, err := os.Stat(dir); os.IsNotExist(err) != !tt.liveServer {
					t.Errorf("stat of %s, unused for eight days = %v; want it removed only with no other live server", filepath.Base(dir), err)
				}
			}
		})
	}

	t.Run("AnUpdateFileAnEarlierServerLeftIsRemoved", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		leftover := filepath.Join(dir, netdirs.FarmUpdatePrefix+"x")
		mustDo(t, os.WriteFile(leftover, []byte("partial"), 0o600))

		startServer(t, options(t, dir))

		if _, err := os.Stat(leftover); !os.IsNotExist(err) {
			t.Errorf("update file stat error = %v; want it removed", err)
		}
	})

	t.Run("AHelloListsTheKeptToolchainsAndThePackagesTheCallerNamedBefore", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		for _, binary := range []string{
			filepath.Join(dir, netdirs.FarmToolchainDirName("go"), "go1.99.0", "bin", "go"),
			filepath.Join(dir, netdirs.FarmToolchainDirName("dotnet"), "8.0.100", "dotnet"),
		} {
			mustDo(t, os.MkdirAll(filepath.Dir(binary), 0o755))
			mustDo(t, os.WriteFile(binary, []byte("binary"), 0o755))
		}
		opts := options(t, dir)
		opts.DpkgStatus = dpkgRecording
		startServer(t, opts)
		connectHub(t, opts, pairingOf("hub", tokenOne)).provision(t, farmwire.Provision{Packages: []string{"gcc", "jq"}})

		got := connectHub(t, opts, pairingOf("hub", tokenOne)).hello

		if want := []string{"go1.99.0"}; !slices.Equal(got.GoVersions, want) {
			t.Errorf("second Hello GoVersions = %q; want %q", got.GoVersions, want)
		}
		wantToolchains := []farmwire.Toolchain{
			{Language: farmwire.LanguageGo, Version: "go1.99.0"},
			{Language: farmwire.Language("dotnet"), Version: "8.0.100"},
		}
		if !slices.Equal(got.Toolchains, wantToolchains) {
			t.Errorf("second Hello Toolchains = %v; want %v", got.Toolchains, wantToolchains)
		}
		if want := []string{"gcc"}; !slices.Equal(got.Packages, want) {
			t.Errorf("second Hello Packages = %q; want %q", got.Packages, want)
		}
	})

	for _, tt := range []struct {
		name      string
		gitLine   string
		wantReady bool
		// wantDown is what a refusal names; empty for a provision that is met.
		wantDown string
	}{
		{"ALackingPackageIsServedWithout", "", true, ""},
		{"AGitBelowTheFloorRefusesTheProvision", "git version 2.40.1", false, "the farm's git fails lym's floor"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := options(t, t.TempDir())
			// The recorded dpkg status lacks jq, which the server never installs.
			opts.DpkgStatus = dpkgRecording
			opts.ToolLines = func() (string, string) { return tt.gitLine, "" }
			startServer(t, opts)

			got := connectHub(t, opts, pairingOf("hub", tokenOne)).provision(t, farmwire.Provision{Packages: []string{"jq"}})

			if got.Ready != tt.wantReady || !strings.Contains(got.Down, tt.wantDown) || (tt.wantDown == "") != (got.Down == "") {
				t.Errorf("provision state = %+v; want ready %v with a refusal naming %q", got, tt.wantReady, tt.wantDown)
			}
		})
	}
}
