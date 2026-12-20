// serve_test.go covers the serve mode's flows with a hub, its lock, pairing store, dial loop and slot count.
// Its callers answer over in-memory pipes.

package farmserve

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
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

// hubSession is a hub's end of one connection to a server, past the server's Hello.
type hubSession struct {
	conn  *farmwire.Conn
	hello farmwire.Hello
	// frames yields every later frame of the server and closes once the connection ends.
	frames <-chan farmwire.Frame
}

// sessionCaller answers a dial as a hub with token, which hands its session to sessions once it has read the Hello.
func sessionCaller(token []byte, sessions chan<- *hubSession) answer {
	return func(callerEnd net.Conn) {
		conn, err := farmwire.Handshake(context.Background(), callerEnd, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		defer conn.Close()
		first, err := conn.Receive()
		var hello farmwire.Hello
		if err != nil || first.Type != farmwire.FrameHello || json.Unmarshal(first.Body, &hello) != nil {
			return
		}
		// Wide enough for every frame a flow leaves unread, so the server's sends never block.
		frames := make(chan farmwire.Frame, 64)
		defer close(frames)
		sessions <- &hubSession{conn: conn, hello: hello, frames: frames}
		for {
			frame, err := conn.Receive()
			if err != nil {
				return
			}
			frames <- frame
		}
	}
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

// runInBackground runs a server over opts and returns the channel that closes once it ended.
// The test's end stops the server and fails the test when it ended with an error.
func runInBackground(t *testing.T, opts Options) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	var runErr error
	go func() {
		defer close(ended)
		runErr = Run(ctx, opts)
	}()
	t.Cleanup(func() {
		cancel()
		<-ended
		if runErr != nil {
			t.Errorf("Run() error = %v", runErr)
		}
	})
	return ended
}

func TestRun(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	own, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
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
		// row is the language row the hub's pairing names, empty for none.
		row   string
		drive func(t *testing.T, hub *hubSession, policyFile string)
	}{
		{
			name: "AnApprovedPeerIsAdmittedAndAnsweredItsShare", policy: kitPolicy(2, farmkit.Origin),
			drive: func(t *testing.T, hub *hubSession, _ string) {
				report := bodyOf[farmwire.QueueReport](t, hub.receive(t, farmwire.FrameQueueReport)[farmwire.FrameQueueReport])
				hub.send(t, farmwire.FrameProvision, 0, farmwire.Provision{})
				state := bodyOf[farmwire.ProvisionState](t, hub.receive(t, farmwire.FrameProvisionState)[farmwire.FrameProvisionState])
				if hub.hello.Slots != 2 || report.Slots != 2 || !state.Ready {
					t.Errorf("pool %d, peer's slots %d, provision %+v; want 2 of 2 and it ready", hub.hello.Slots, report.Slots, state)
				}
			},
		},
		{
			name: "AKeptOffHubIsRefusedAtItsProvisionAndClosedOnceTheKeepOffIsRemoved", policy: keptOffPolicy("go"), row: "go",
			drive: func(t *testing.T, hub *hubSession, policyFile string) {
				hub.send(t, farmwire.FrameProvision, 0, farmwire.Provision{})
				state := bodyOf[farmwire.ProvisionState](t, hub.receive(t, farmwire.FrameProvisionState)[farmwire.FrameProvisionState])
				if state.Ready || !strings.Contains(state.Down, "keeps the go language row off itself") {
					t.Errorf("provision state = %+v; want it down for the kept-off row", state)
				}
				farmkit.WritePolicy(t, policyFile, kitPolicy(2, farmkit.Origin))
				hub.closed(t)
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
			name: "ALeaseIsRefusedAsThePolicyReadsOnceServingIsOff", policy: kitPolicy(2, farmkit.Origin),
			drive: func(t *testing.T, hub *hubSession, policyFile string) {
				servingOff := kitPolicy(2, farmkit.Origin)
				servingOff.ServingOff = true
				farmkit.WritePolicy(t, policyFile, servingOff)
				hub.send(t, farmwire.FrameLeaseRequest, 0, lease)
				refusedLease(t, hub.receive(t, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer], "serving is off")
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
		{
			name: "ACallerOfAnotherBuildIsGrantedNoRun", policy: kitPolicy(2, farmkit.Origin),
			drive: func(t *testing.T, hub *hubSession, _ string) {
				hub.send(t, farmwire.FrameUpdateRequest, 0, farmwire.UpdateRequest{SHA256: other})
				state := bodyOf[farmwire.ProvisionState](t, hub.receive(t, farmwire.FrameProvisionState)[farmwire.FrameProvisionState])
				if state.Ready || !strings.Contains(state.Down, "release signed by the key it pins") {
					t.Errorf("provision state = %+v; want it down with the release way forward", state)
				}
				hub.send(t, farmwire.FrameLeaseRequest, 0, lease)
				refusedLease(t, hub.receive(t, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer], "lym build")
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pairing, err := json.Marshal(farmwire.Pairing{
				Hub: "hub", Token: hex.EncodeToString(tokenOne), SHA256: own, HandshakeVersion: 1,
				InstallDir: "/var/lib/lymfarm", Candidates: []string{"a:1"}, Peer: farmkit.Peer, Origin: farmkit.Origin, Row: tt.row,
			})
			mustDo(t, err)
			sessions := make(chan *hubSession, 1)
			opts := options(t, t.TempDir(), strings.NewReader(string(pairing)))
			opts.BuildID, opts.DpkgStatus, opts.PolicyRecheck = own, dpkgRecording, time.Second
			opts.PolicyFile = farmkit.PolicyFile(t, tt.policy)
			opts.Dial = pipeDial(map[string][]answer{"a:1": {sessionCaller(tokenOne, sessions)}})
			runInBackground(t, opts)

			tt.drive(t, awaited(t, sessions, "connection"), opts.PolicyFile)
		})
	}

	// releasing returns the options of a run over dir whose own build is the stored release of serial 20 under a pinned key.
	signer := netkit.Signer(1)
	releasing := func(t *testing.T, dir string, pairing io.Reader) Options {
		t.Helper()
		pinRelease(t, dir, signer)
		opts := options(t, dir, pairing)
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
		dir := t.TempDir()
		mustDo(t, storeOnly(t, dir, pairingJSON(t, "one", tokenOne, 1, "one:1")))
		ones, twos := make(chan *hubSession, 1), make(chan *hubSession, 1)
		opts := releasing(t, dir, pairingJSON(t, "two", tokenTwo, 1, "two:1"))
		opts.Dial = pipeDial(map[string][]answer{
			"one:1": {sessionCaller(tokenOne, ones)},
			"two:1": {sessionCaller(tokenTwo, twos)},
		})
		runInBackground(t, opts)
		one, two := awaited(t, ones, "connection of hub one"), awaited(t, twos, "connection of hub two")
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
		sessions := make(chan *hubSession, 1)
		opts := releasing(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.Dial = pipeDial(map[string][]answer{"a:1": {sessionCaller(tokenOne, sessions)}})
		runInBackground(t, opts)
		hub := awaited(t, sessions, "connection")
		_, otherTar := netkit.Plugin(t, "another plugin")

		push(t, hub, otherTar)

		hub.closed(t)
		if got := storedSerial(t, releaseDirs(dir).ReleaseDir()); got != 20 {
			t.Errorf("stored serial = %d; want the running release's 20", got)
		}
	})

	t.Run("AStartOfAnotherHandshakeVersionDrainsTheRunningServer", func(t *testing.T) {
		t.Parallel()
		// Short, since the handoff socket's path lies in it.
		dir := farmkit.ShortDir(t)
		sessions := make(chan *hubSession, 1)
		opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.Dial = pipeDial(map[string][]answer{"a:1": {sessionCaller(tokenOne, sessions)}})
		ended := runInBackground(t, opts)
		hub := awaited(t, sessions, "connection")
		var notices strings.Builder
		ready := make(chan struct{})
		next := options(t, dir, pairingJSON(t, "hub", tokenOne, 2, "a:1"))
		next.HandshakeVersion, next.Notices = 2, &notices
		next.Ready = func() { close(ready) }
		next.Dial = pipeDial(map[string][]answer{})
		// The running server's socket opens after its first dial, so the tries are spaced out to outlast that.
		next.After = func(time.Duration) <-chan time.Time { return time.After(50 * time.Millisecond) }

		runInBackground(t, next)

		hub.closed(t)
		awaited(t, ended, "end of the drained server")
		awaited(t, ready, "start of the server that waited")
		if got := notices.String(); !strings.Contains(got, "so it drains") {
			t.Errorf("notices = %q; want them to say the running server drains", got)
		}
	})

	t.Run("AStartIsRefusedWhileTheServerDrainsOrHasEnded", func(t *testing.T) {
		t.Parallel()
		for state, s := range map[string]*server{"draining": {draining: true}, "ended": {closed: true}} {
			if err := s.join(farmwire.Pairing{}); err == nil || !strings.Contains(err.Error(), "the farm server is ending") {
				t.Errorf("join() of a server that is %s = %v; want the ending refusal", state, err)
			}
		}
	})

	for _, tt := range []struct {
		name    string
		pid     string
		wantErr []string
	}{
		{"AHeldLockWhoseHandoffSocketNeverAnswersNamesTheHolder", "4242\n", []string{"pid 4242", "`kill 4242` as the farm user"}},
		{"AHeldLockWithNoPidFileNamesTheLock", "", []string{netdirs.FarmServerLockName, "`kill <pid>` as the farm user"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			held, err := filelock.Acquire(filepath.Join(dir, netdirs.FarmServerLockName))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { held.Release() })
			if tt.pid != "" {
				if err := os.WriteFile(filepath.Join(dir, netdirs.FarmServerPidName), []byte(tt.pid), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			probed := false
			opts.Probe = func() error {
				probed = true
				return nil
			}
			// Every try at the handoff socket follows the last at once.
			opts.After = func(time.Duration) <-chan time.Time {
				ready := make(chan time.Time, 1)
				ready <- time.Time{}
				return ready
			}

			err = Run(context.Background(), opts)

			if !errors.Is(err, ErrRunning) {
				t.Fatalf("Run() error = %v; want ErrRunning", err)
			}
			for _, want := range append(tt.wantErr, "handoff socket answered no try") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run() error = %q; want it to name %q", err, want)
				}
			}
			if probed {
				t.Error("Run() ran the start probe while another server held the lock; want none")
			}
			if _, err := os.Stat(filepath.Join(dir, netdirs.FarmPairingsDirName)); !os.IsNotExist(err) {
				t.Errorf("pairings directory stat error = %v; want nothing stored beside the running server", err)
			}
		})
	}

	for _, tt := range []struct {
		name    string
		hub     string
		token   []byte
		version int
		// peer is the pairing's peer; empty means the kit's.
		peer    string
		wantErr string
	}{
		{"AShortToken", "hub", []byte{1}, 1, "", "field token"},
		{"AHubNameThatIsAPath", "../hub", tokenOne, 1, "", "field hub"},
		{"APeerNameThatIsAPath", "hub", tokenOne, 1, "..", "field peer"},
		{"AnotherHandshakeVersion", "hub", tokenOne, 2, "", "field handshake_version"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()

			err := storeOnly(t, dir, pairingJSONFromPeer(t, cmp.Or(tt.peer, farmkit.Peer), tt.hub, tt.token, tt.version, "a:1"))

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Run() error = %v; want a refusal naming %q", err, tt.wantErr)
			}
			if _, err := os.Stat(filepath.Join(dir, netdirs.FarmPairingsDirName)); !os.IsNotExist(err) {
				t.Errorf("pairings directory stat error = %v; want nothing stored", err)
			}
		})
	}

	t.Run("APairingIsStoredPrivatelyAndReplacedByItsHubsNext", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, netdirs.FarmPairingsDirName, farmkit.Peer, "hub.json")

		for _, address := range []string{"first:1", "second:2"} {
			if err := storeOnly(t, dir, pairingJSON(t, "hub", tokenOne, 1, address)); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
		}

		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("stored pairing mode = %v; want 0600", info.Mode().Perm())
		}
		stored, err := farmwire.DecodePairing(file)
		if err != nil || !slices.Equal(stored.Candidates, []string{"second:2"}) {
			t.Errorf("stored pairing = %+v, %v; want the second pairing", stored, err)
		}
	})

	t.Run("EveryStoredPairingIsDialledAndGreeted", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := storeOnly(t, dir, pairingJSON(t, "one", tokenOne, 1, "one:1")); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hellosOne, hellosTwo := make(chan farmwire.Hello, 1), make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "two", tokenTwo, 1, "two:1"))
		opts.Dial = pipeDial(map[string][]answer{
			"one:1": {caller(tokenOne, hellosOne, true)},
			"two:1": {caller(tokenTwo, hellosTwo, true)},
		})
		done := make(chan error, 1)
		go func() { done <- Run(ctx, opts) }()

		want := farmwire.Hello{
			BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: 3, Machine: "septim",
			GoVersions: []string{}, Toolchains: []farmwire.Toolchain{}, Packages: []string{},
			Releases: true,
		}
		for hub, hellos := range map[string]chan farmwire.Hello{"one": hellosOne, "two": hellosTwo} {
			if got := awaitHello(t, hellos, done); !reflect.DeepEqual(got, want) {
				t.Errorf("hub %s read Hello %+v; want %+v", hub, got, want)
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() error = %v; want none once its context ends", err)
		}
	})

	t.Run("AnEndedContextEndsTheWaitForThePairing", func(t *testing.T) {
		t.Parallel()
		silent, writer := io.Pipe()
		t.Cleanup(func() { writer.Close() })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := Run(ctx, options(t, t.TempDir(), silent))

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v; want context.Canceled", err)
		}
	})

	for _, tt := range []struct {
		name string
		body string
		want []string
	}{
		{"AReceivedCandidateListIsStored", `{"addresses":["new:1","new:2"]}`, []string{"new:1", "new:2"}},
		{"AnEmptyCandidateListIsIgnored", `{"addresses":[]}`, []string{"a:1"}},
		{"AMalformedCandidateListIsIgnored", `{`, []string{"a:1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			opts.Dial = pipeDial(map[string][]answer{"a:1": {sendsCandidates(tokenOne, tt.body)}})
			// The first wait is the redial floor after the connection ends.
			opts.After = (&waitRecorder{last: 1, cancel: cancel}).after

			if err := Run(ctx, opts); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			file, err := os.Open(filepath.Join(dir, netdirs.FarmPairingsDirName, farmkit.Peer, "hub.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			stored, err := farmwire.DecodePairing(file)
			if err != nil || !slices.Equal(stored.Candidates, tt.want) {
				t.Errorf("stored pairing = %+v, %v; want candidates %q", stored, err, tt.want)
			}
		})
	}

	t.Run("APairingAnEarlierBuildStoredIsRemovedWhileAPairingOfAPeerIsServed", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		pairings := filepath.Join(dir, netdirs.FarmPairingsDirName)
		if err := os.MkdirAll(pairings, 0o700); err != nil {
			t.Fatal(err)
		}
		earlier, err := json.Marshal(farmwire.Pairing{
			Hub: "old", Token: hex.EncodeToString(tokenTwo), SHA256: strings.Repeat("a", 64), HandshakeVersion: 1,
			InstallDir: "/var/lib/lymfarm", Candidates: []string{"old:1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		earlierPath := filepath.Join(pairings, "old.json")
		if err := os.WriteFile(earlierPath, earlier, 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		greeted := make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.Dial = pipeDial(map[string][]answer{"a:1": {caller(tokenOne, greeted, true)}})
		done := make(chan error, 1)
		go func() { done <- Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		cancel()

		if err := <-done; err != nil {
			t.Errorf("Run() error = %v", err)
		}
		if _, err := os.Stat(earlierPath); !os.IsNotExist(err) {
			t.Errorf("earlier build's pairing stat error = %v; want it removed", err)
		}
		if _, err := os.Stat(filepath.Join(pairings, farmkit.Peer, "hub.json")); err != nil {
			t.Errorf("stat of the pairing of the peer = %v; want it stored", err)
		}
	})

	t.Run("AStoredPairingThatCannotBeDecodedLeavesTheOthersServed", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		pairings := filepath.Join(dir, netdirs.FarmPairingsDirName, farmkit.Peer)
		if err := os.MkdirAll(pairings, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pairings, "broken.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		greeted := make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.Dial = pipeDial(map[string][]answer{"a:1": {caller(tokenOne, greeted, true)}})
		done := make(chan error, 1)
		go func() { done <- Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		liveLock := filepath.Join(dir, netdirs.FarmToolchainLiveLockName)
		if sole, ok, err := filelock.TryAcquire(liveLock); err != nil || ok {
			t.Errorf("TryAcquireWriteLock() while serving = ok %v, %v; want the serving Run to hold the live lock shared", ok, err)
			if ok {
				_ = sole.Release()
			}
		}
		cancel()

		if err := <-done; err != nil {
			t.Errorf("Run() error = %v", err)
		}
		sole, ok, err := filelock.TryAcquire(liveLock)
		if err != nil || !ok {
			t.Fatalf("TryAcquireWriteLock() after Run = ok %v, %v; want the live lock released", ok, err)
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
		{"AGoStagingDirectoryAnEarlierServerLeftIsRemoved", farmwire.LanguageGo, "go1.99.0", false},
		{"ADotnetStagingDirectoryAnEarlierServerLeftIsRemoved", farmwire.Language("dotnet"), "8.0.100", false},
		{"AStagingDirectoryStaysWhileAnotherLiveServerSharesTheToolchainParent", farmwire.LanguageGo, "go1.99.0", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.liveServer {
				live, err := filelock.AcquireShared(filepath.Join(dir, netdirs.FarmToolchainLiveLockName))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = live.Release() })
			}
			toolchains := filepath.Join(dir, netdirs.FarmToolchainDirName(string(tt.language)))
			staging, kept := filepath.Join(toolchains, ".incoming-x"), filepath.Join(toolchains, tt.version)
			for _, made := range []string{staging, kept} {
				if err := os.MkdirAll(made, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(staging, "toolchain.tar"), []byte("partial"), 0o600); err != nil {
				t.Fatal(err)
			}

			if err := storeOnly(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1")); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if _, err := os.Stat(staging); os.IsNotExist(err) != !tt.liveServer {
				t.Errorf("staging directory stat error = %v; want it removed only with no other live server", err)
			}
			if _, err := os.Stat(kept); err != nil {
				t.Errorf("kept version stat error = %v; want it kept", err)
			}
		})
	}

	t.Run("AnUpdateFileAnEarlierServerLeftIsRemoved", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		leftover := filepath.Join(dir, netdirs.FarmUpdatePrefix+"x")
		if err := os.WriteFile(leftover, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := storeOnly(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1")); err != nil {
			t.Fatalf("Run() error = %v", err)
		}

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
			if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		second := make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.DpkgStatus = dpkgRecording
		opts.Dial = pipeDial(map[string][]answer{"a:1": {
			provisions(tokenOne, farmwire.Provision{Packages: []string{"gcc", "jq"}}, nil),
			caller(tokenOne, second, false),
		}})
		// Each connection's end waits out the redial floor; the run ends at the second.
		opts.After = (&waitRecorder{last: 2, cancel: cancel}).after

		if err := Run(ctx, opts); err != nil {
			t.Fatalf("Run() error = %v", err)
		}

		got := awaitHello(t, second, nil)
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
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			states := make(chan farmwire.ProvisionState, 1)
			opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			// The recorded dpkg status lacks jq, which the server never installs.
			opts.DpkgStatus = dpkgRecording
			opts.ToolLines = func() (string, string) { return tt.gitLine, "" }
			opts.Dial = pipeDial(map[string][]answer{"a:1": {
				provisions(tokenOne, farmwire.Provision{Packages: []string{"jq"}}, states),
			}})
			// The connection's end waits out the redial floor, where the run ends.
			opts.After = (&waitRecorder{last: 1, cancel: cancel}).after

			if err := Run(ctx, opts); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			select {
			case got := <-states:
				if got.Ready != tt.wantReady || !strings.Contains(got.Down, tt.wantDown) || (tt.wantDown == "") != (got.Down == "") {
					t.Errorf("provision state = %+v; want ready %v with a refusal naming %q", got, tt.wantReady, tt.wantDown)
				}
			default:
				t.Error("the caller read no provision state; want one")
			}
		})
	}

	hellos := make(chan farmwire.Hello, 8)
	for _, tt := range []struct {
		name    string
		answers []answer
		// step is how far the clock advances each time it is read.
		step time.Duration
		want []time.Duration
	}{
		{
			"RefusedPassesBackOff", nil, 0,
			[]time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second},
		},
		{
			"ACompletedHandshakeResetsTheBackoff",
			[]answer{nil, caller(otherToken, nil, false), caller(tokenOne, hellos, false)}, 0,
			[]time.Duration{time.Second, 2 * time.Second, time.Second, time.Second},
		},
		{"AStreamEndingInTheHandshakeFailsThePass", []answer{closes, closes}, 0, []time.Duration{time.Second, 2 * time.Second}},
		{"ALostConnectionWaitsOutTheRedialFloor", []answer{caller(tokenOne, nil, false)}, 0, []time.Duration{time.Second}},
		// Both waits are the backoff of refused passes, so no floor wait came before them.
		{"AConnectionLostPastTheFloorIsRedialledAtOnce", []answer{caller(tokenOne, nil, false)}, 2 * time.Second, []time.Duration{time.Second, 2 * time.Second}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			recorder := &waitRecorder{last: len(tt.want), cancel: cancel}
			opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			opts.Dial = pipeDial(map[string][]answer{"a:1": tt.answers})
			opts.After = recorder.after
			// One dial loop reads the clock, so it needs no lock.
			now := time.Unix(0, 0)
			opts.Now = func() time.Time {
				now = now.Add(tt.step)
				return now
			}

			if err := Run(ctx, opts); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if got := recorder.recorded(); !slices.Equal(got, tt.want) {
				t.Errorf("waits = %v; want %v", got, tt.want)
			}
		})
	}

	t.Run("AFailedCandidateGivesWayToTheNextInTheSamePass", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		recorder := &waitRecorder{last: 1, cancel: cancel}
		greeted := make(chan farmwire.Hello, 1)
		opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "a:1", "b:1"))
		opts.Dial = pipeDial(map[string][]answer{
			"a:1": {caller(otherToken, nil, false)},
			"b:1": {caller(tokenOne, greeted, true)},
		})
		opts.After = recorder.after
		done := make(chan error, 1)
		go func() { done <- Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		cancel()

		if err := <-done; err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := recorder.recorded(); len(got) != 0 {
			t.Errorf("waits = %v; want none", got)
		}
	})

	t.Run("ALoopbackCandidateIsDialledOnlyAtThePinnedPort", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		// What the listener reads from the connection the farm opened to it: the length before it ended.
		received := make(chan int, 1)
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			n, _ := io.Copy(io.Discard, conn)
			received <- int(n)
		}()

		pinned := "127.0.0.1:" + strconv.Itoa(netdirs.PeerPortFirst)
		other := "127.0.0.1:" + strconv.Itoa(netdirs.PeerPortFirst+1)
		named := "localhost:" + strconv.Itoa(netdirs.PeerPortFirst+2)
		resolving := "resolves-to-loopback.test:1"
		greeted := make(chan farmwire.Hello, 1)
		piped := pipeDial(map[string][]answer{pinned: {caller(tokenOne, greeted, true)}})
		var mu sync.Mutex
		var dialled []string
		opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, other, named, resolving, pinned))
		opts.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			dialled = append(dialled, address)
			mu.Unlock()
			if address == resolving {
				return net.Dial("tcp", listener.Addr().String())
			}
			return piped(ctx, network, address)
		}
		opts.After = (&waitRecorder{last: 1, cancel: cancel}).after
		done := make(chan error, 1)
		go func() { done <- Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		cancel()

		if err := <-done; err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if want := []string{resolving, pinned}; !slices.Equal(dialled, want) {
			t.Errorf("dialled = %v; want %v", dialled, want)
		}
		if got := <-received; got != 0 {
			t.Errorf("the resolved loopback connection received %d bytes; want it closed before any", got)
		}
	})

	t.Run("TheDefaultDialNeverConnectsToAnUnpinnedLoopbackPort", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		connected := make(chan struct{})
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			close(connected)
			_, _ = io.Copy(io.Discard, conn)
		}()

		// The trailing dot keeps the name from being a loopback name before the dial, and it resolves to the loopback.
		if _, err := net.DefaultResolver.LookupHost(ctx, "localhost."); err != nil {
			t.Skipf("localhost. does not resolve on this machine: %v", err)
		}
		_, port, err := net.SplitHostPort(listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "localhost.:"+port))
		opts.After = (&waitRecorder{last: 1, cancel: cancel}).after

		if err := Run(ctx, opts); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		listener.Close()
		<-finished
		select {
		case <-connected:
			t.Error("the listener accepted a connection; want the default dial to refuse the loopback port before it connects")
		default:
		}
	})
}

func TestDefaultSlots(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct{ threads, want int }{{1, 1}, {8, 1}, {16, 2}, {24, 3}, {32, 4}} {
		if got := DefaultSlots(tt.threads); got != tt.want {
			t.Errorf("DefaultSlots(%d) = %d; want %d", tt.threads, got, tt.want)
		}
	}
}
