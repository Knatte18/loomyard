// rig_test.go holds the helpers that connect a server or a connection to a caller and lease from it.
// Its callers answer over in-memory pipes.

package farmserve

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

var (
	tokenOne   = bytes.Repeat([]byte{1}, 32)
	tokenTwo   = bytes.Repeat([]byte{2}, 32)
	otherToken = bytes.Repeat([]byte{9}, 32)
)

// dpkgRecording is Neve's dpkg status, cut to gcc, git and tmux installed and one package with config files alone.
const dpkgRecording = "testdata/dpkg/neve-status"

// pairingJSON renders a pairing of hub from the kit's peer and origin as a start hands it over.
func pairingJSON(t *testing.T, hub string, token []byte, version int, candidates ...string) io.Reader {
	t.Helper()
	return pairingJSONFromPeer(t, farmkit.Peer, hub, token, version, candidates...)
}

// pairingJSONFromPeer renders a pairing of hub from peer and the kit's origin as a start hands it over.
func pairingJSONFromPeer(t *testing.T, peer, hub string, token []byte, version int, candidates ...string) io.Reader {
	t.Helper()
	data, err := json.Marshal(farmwire.Pairing{
		Hub: hub, Token: hex.EncodeToString(token), SHA256: strings.Repeat("a", 64), HandshakeVersion: version,
		InstallDir: "/var/lib/lymfarm", Candidates: candidates, Peer: peer, Origin: farmkit.Origin,
	})
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(data)
}

// answer is what a dial yields: nil refuses it.
type answer func(callerEnd net.Conn)

// pipeDial returns a dial function that answers the dials of each address with that address's answers in order.
// It refuses every dial past them.
// An answer's reads and writes fail a minute after its dial,
// so a farm that never sends a frame, or stops reading, loses the connection.
// Without that bound the farm's heartbeats would keep the read waiting and hang the run.
func pipeDial(answers map[string][]answer) func(context.Context, string, string) (net.Conn, error) {
	var mu sync.Mutex
	return func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		queue := answers[address]
		if len(queue) == 0 || queue[0] == nil {
			answers[address] = queue[min(1, len(queue)):]
			return nil, errors.New("refused")
		}
		answers[address] = queue[1:]
		farmEnd, callerEnd := net.Pipe()
		if err := callerEnd.SetDeadline(time.Now().Add(time.Minute)); err != nil {
			return nil, err
		}
		go queue[0](callerEnd)
		return farmEnd, nil
	}
}

// awaitHello returns the Hello a caller hands to hellos.
// It fails the test when the run whose end done yields ends first, or when no Hello comes within a minute.
func awaitHello(t *testing.T, hellos <-chan farmwire.Hello, done <-chan error) farmwire.Hello {
	t.Helper()
	select {
	case hello := <-hellos:
		return hello
	case err := <-done:
		t.Fatalf("Run() ended with %v before the caller read a Hello", err)
	case <-time.After(time.Minute):
		t.Fatal("the caller read no Hello within a minute")
	}
	return farmwire.Hello{}
}

// closes ends the connection before the handshake completes.
func closes(callerEnd net.Conn) { callerEnd.Close() }

// caller handshakes as the caller with token, hands the farm's Hello to hellos and then closes unless it holds.
// A nil hellos closes right after the handshake.
func caller(token []byte, hellos chan<- farmwire.Hello, holds bool) answer {
	return func(callerEnd net.Conn) {
		conn, err := farmwire.Handshake(context.Background(), callerEnd, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		if hellos == nil {
			conn.Close()
			return
		}
		frame, err := conn.Receive()
		var hello farmwire.Hello
		if err == nil && frame.Type == farmwire.FrameHello && json.Unmarshal(frame.Body, &hello) == nil {
			hellos <- hello
		}
		for holds && err == nil {
			_, err = conn.Receive()
		}
		conn.Close()
	}
}

// sendsCandidates answers a dial as a caller with token that sends a candidates frame holding body.
// It reads the farm's Hello before that frame and closes after it.
func sendsCandidates(token []byte, body string) answer {
	return func(callerEnd net.Conn) {
		conn, err := farmwire.Handshake(context.Background(), callerEnd, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := conn.Receive(); err != nil {
			return
		}
		_ = conn.Send(farmwire.Frame{Type: farmwire.FrameCandidates, Body: []byte(body)})
	}
}

// provisions answers a dial as a caller with token that sends request as its Provision once it has read the farm's Hello.
// It then waits for the farm's answer to the Provision, hands it to states unless states is nil, and closes.
func provisions(token []byte, request farmwire.Provision, states chan<- farmwire.ProvisionState) answer {
	return func(callerEnd net.Conn) {
		conn, err := farmwire.Handshake(context.Background(), callerEnd, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := conn.Receive(); err != nil {
			return
		}
		body, err := json.Marshal(request)
		if err != nil {
			return
		}
		if err := conn.Send(farmwire.Frame{Type: farmwire.FrameProvision, Body: body}); err != nil {
			return
		}
		for {
			frame, err := conn.Receive()
			if err != nil {
				return
			}
			if frame.Type != farmwire.FrameProvisionState {
				continue
			}
			var state farmwire.ProvisionState
			if states != nil && json.Unmarshal(frame.Body, &state) == nil {
				states <- state
			}
			return
		}
	}
}

// waitRecorder is an After that records each wait, ends it at once and cancels the run at the wait numbered last.
type waitRecorder struct {
	mu     sync.Mutex
	waits  []time.Duration
	last   int
	cancel context.CancelFunc
}

func (r *waitRecorder) after(d time.Duration) <-chan time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waits = append(r.waits, d)
	if len(r.waits) >= r.last {
		r.cancel()
		return nil
	}
	ready := make(chan time.Time, 1)
	ready <- time.Time{}
	return ready
}

func (r *waitRecorder) recorded() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.waits)
}

// options returns the options of a run over installDir whose clock never advances.
// The run is in the test-only mode, which stands in for the disk mounts of a farm machine.
// Its toolchain parent is installDir, which holds no toolchain directory, and no git or tmux runs on its machine.
// Its policy file approves the kit's peer for the kit's origin.
func options(t *testing.T, installDir string, pairing io.Reader) Options {
	t.Helper()
	policy := peerengine.Policy{Peers: []peerengine.PolicyPeer{{
		Name: farmkit.Peer, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}}, Slots: 3,
	}}}
	temp := t.TempDir()
	return Options{
		InstallDir: installDir, Pairing: pairing, StandIns: true, PolicyFile: farmkit.PolicyFile(t, policy),
		ToolchainParent: installDir,
		ToolLines:       func() (string, string) { return "", "" },
		Floors:          ToolFloors{Git: "2.43.0", Tmux: "3.4"},
		TempDir:         func() (string, error) { return temp, nil },
		BuildID:         "build-1", Machine: "septim",
		Timing: farmwire.DefaultTiming(), Backoff: DefaultBackoff(),
		Now: func() time.Time { return time.Unix(0, 0) },
	}
}

// storeOnly runs a server that dials nothing and ends at its first wait, so only its pairing store changes.
func storeOnly(t *testing.T, installDir string, pairing io.Reader) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := options(t, installDir, pairing)
	opts.Dial = pipeDial(map[string][]answer{})
	opts.After = (&waitRecorder{last: 1, cancel: cancel}).after
	return Run(ctx, opts)
}

// mustDo fails the test on err.
func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// callerPair returns the farm's end and the caller's end of one connection over an in-memory pipe.
// The farm's end is read in the background, so the caller's heartbeats never block.
func callerPair(t *testing.T) (farmEnd, callerEnd *farmwire.Conn) {
	t.Helper()
	token := bytes.Repeat([]byte{1}, 32)
	farmRaw, callerRaw := net.Pipe()
	type handshaken struct {
		conn *farmwire.Conn
		err  error
	}
	caller := make(chan handshaken, 1)
	go func() {
		conn, err := farmwire.Handshake(context.Background(), callerRaw, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		caller <- handshaken{conn, err}
	}()
	farmEnd, err := farmwire.Handshake(context.Background(), farmRaw, farmwire.RoleFarm, token, rand.Reader, farmwire.DefaultTiming())
	if err != nil {
		t.Fatal(err)
	}
	answered := <-caller
	if answered.err != nil {
		t.Fatal(answered.err)
	}
	t.Cleanup(func() {
		farmEnd.Close()
		answered.conn.Close()
	})
	go func() {
		for {
			if _, err := farmEnd.Receive(); err != nil {
				return
			}
		}
	}()
	return farmEnd, answered.conn
}

// connectionOn returns a connection over farmEnd whose caller's Provisions are met on m.
// Its scheduler's pool is resized to its policy's at each admission, so a test sets the pool through the policy's caps.
func connectionOn(farmEnd *farmwire.Conn, m *machine) *connection {
	return &connection{
		dialer: &dialer{
			opts: Options{Machine: "septim"}, hub: "hub", machine: m,
			sched: newScheduler(1, &fakeRoot{free: 1 << 20}, time.Now),
		},
		conn: farmEnd, ctx: context.Background(), serverCtx: context.Background(),
		caller: "hub#1", provisioned: make(chan struct{}), runs: map[uint32]*callerRun{},
	}
}

// kitPolicy returns a policy that approves the kit's peer with cap slots for the hubs of origins.
func kitPolicy(slots int, origins ...string) peerengine.Policy {
	var hubs []peerengine.AcceptedHub
	for _, origin := range origins {
		hubs = append(hubs, peerengine.AcceptedHub{Origin: origin})
	}
	return peerengine.Policy{Peers: []peerengine.PolicyPeer{{Name: farmkit.Peer, Hubs: hubs, Slots: slots}}}
}

// keptOffPolicy returns a policy that approves the kit's peer and origin and keeps the entries off.
func keptOffPolicy(entries ...string) peerengine.Policy {
	policy := kitPolicy(2, farmkit.Origin)
	policy.KeptOff = entries
	return policy
}

// admitKitPeer makes c's pairing the kit's peer and origin, and points c at a policy file approving them.
func admitKitPeer(t *testing.T, c *connection) {
	t.Helper()
	c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin}
	c.dialer.opts.PolicyFile = farmkit.PolicyFile(t, kitPolicy(1, farmkit.Origin))
}

// receiveEach reads frames from conn until it has one of each of types, and returns them by type.
func receiveEach(t *testing.T, conn *farmwire.Conn, types ...farmwire.FrameType) map[farmwire.FrameType]farmwire.Frame {
	t.Helper()
	got := map[farmwire.FrameType]farmwire.Frame{}
	for len(got) < len(types) {
		frame, err := farmkit.Receive(t, conn)
		if err != nil {
			t.Fatalf("Receive() error = %v; want a frame of each of %v, got %v", err, types, got)
		}
		for _, want := range types {
			if frame.Type == want {
				got[want] = frame
			}
		}
	}
	return got
}

// awaitDeadline bounds how long a test waits for what a server that works answers at once.
// It only ends a test of a broken server, which would otherwise wait forever.
const awaitDeadline = 10 * time.Second

// awaited returns what ch yields, and fails the test when it yields nothing within awaitDeadline.
func awaited[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(awaitDeadline):
		t.Fatalf("no %s within %v; want one", what, awaitDeadline)
		panic("unreachable")
	}
}

// closedBy returns a channel that closes once the caller's end reads its connection as closed.
// It reads every frame the farm sends meanwhile.
func closedBy(callerEnd *farmwire.Conn) <-chan struct{} {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, err := callerEnd.Receive(); err != nil {
				return
			}
		}
	}()
	return closed
}

// updaterIn returns an updater over installDir and a scheduler of one slot, whose server ends with the test.
// A restart fails the test, since no update here is put in place.
func updaterIn(t *testing.T, installDir string) *updater {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	goroutines := &sync.WaitGroup{}
	t.Cleanup(func() {
		cancel()
		goroutines.Wait()
	})
	temp := t.TempDir()
	opts := Options{
		InstallDir: installDir, Now: time.Now, After: time.After,
		TempDir: func() (string, error) { return temp, nil },
	}
	return &updater{
		opts:     opts,
		releases: newReleaseStore(opts.InstallDir, opts.BuildID),
		sched:    newScheduler(1, &fakeRoot{free: 8000}, time.Now),
		machine:  &machine{toolchains: t.TempDir()},
		ctx:      ctx,
		restart: func(binary string) {
			t.Errorf("restart(%q); want no restart", binary)
		},
		goroutines: goroutines,
	}
}

// updateRequestBody returns the body of a request to update the farm to build.
func updateRequestBody(t *testing.T, build string) []byte {
	t.Helper()
	body, err := json.Marshal(farmwire.UpdateRequest{SHA256: build})
	if err != nil {
		t.Fatal(err)
	}
	return body
}
