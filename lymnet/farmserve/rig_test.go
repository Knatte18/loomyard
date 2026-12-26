// rig_test.go holds the options, pairings and policies of a server under test.
// It also holds the helpers that join a connection to a caller over an in-memory pipe.

package farmserve

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

var (
	tokenOne = bytes.Repeat([]byte{1}, 32)
	tokenTwo = bytes.Repeat([]byte{2}, 32)
)

// dpkgRecording is Neve's dpkg status, cut to gcc, git and tmux installed and one package with config files alone.
const dpkgRecording = "testdata/dpkg/neve-status"

// pairingOf returns the pairing of hub under token, from the kit's peer and origin.
func pairingOf(hub string, token []byte) farmwire.Pairing {
	pairing := farmkit.Pairing(token)
	pairing.Hub = hub
	return pairing
}

// options returns the options of a run over installDir whose clock never advances.
// The run is in the test-only mode, which stands in for the disk mounts of a farm machine.
// Its toolchain parent is installDir, which holds no toolchain directory, and no git or tmux runs on its machine.
// Its policy file covers the kit's peer for the kit's origin and carries the release key of netkit.Signer(1).
func options(t *testing.T, installDir string) Options {
	t.Helper()
	policy := peerengine.Policy{Slots: 3, Peers: []peerengine.PolicyPeer{{
		Name: farmkit.Peer, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}},
	}}}
	temp := t.TempDir()
	return Options{
		InstallDir: installDir, StatusDir: farmkit.StatusDir(farmkit.ShortDir(t)),
		StandIns: true, PolicyFile: farmkit.PolicyFile(t, policy),
		ToolchainParent: installDir,
		ToolLines:       func() (string, string) { return "", "" },
		Floors:          ToolFloors{Git: "2.43.0", Tmux: "3.4"},
		TempDir:         func() (string, error) { return temp, nil },
		BuildID:         "build-1", Machine: "septim",
		Timing: farmwire.DefaultTiming(),
		Now:    func() time.Time { return time.Unix(0, 0) },
	}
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
// Its scheduler's pool is resized to its policy's at each admission, so a test sets the pool through the policy.
func connectionOn(farmEnd *farmwire.Conn, m *machine) *connection {
	return &connection{
		served: &servedHub{
			opts: Options{Machine: "septim", Now: time.Now, CPUs: noCPUs}, hub: "hub", machine: m,
			sched: newScheduler(1, &fakeRoot{free: 1 << 20}, time.Now),
		},
		conn: farmEnd, ctx: context.Background(), serverCtx: context.Background(),
		caller: "hub#1", provisioned: make(chan struct{}), runs: map[uint32]*callerRun{},
	}
}

// kitPolicy returns a policy of a pool of slots that covers the kit's peer for the hubs of origins.
func kitPolicy(slots int, origins ...string) peerengine.Policy {
	var hubs []peerengine.AcceptedHub
	for _, origin := range origins {
		hubs = append(hubs, peerengine.AcceptedHub{Origin: origin})
	}
	return peerengine.Policy{Slots: slots, Peers: []peerengine.PolicyPeer{{Name: farmkit.Peer, Hubs: hubs}}}
}

// keptOffPolicy returns a policy that covers the kit's peer and origin and keeps the entries off.
func keptOffPolicy(entries ...string) peerengine.Policy {
	policy := kitPolicy(2, farmkit.Origin)
	policy.KeptOff = entries
	return policy
}

// admitKitPeer makes c's pairing the kit's peer and origin, and points c at a policy file covering them.
func admitKitPeer(t *testing.T, c *connection) {
	t.Helper()
	c.served.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin}
	c.served.opts.PolicyFile = farmkit.PolicyFile(t, kitPolicy(1, farmkit.Origin))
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
// Its machine trusts the release key of netkit.Signer(1).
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
		TempDir:    func() (string, error) { return temp, nil },
		PolicyFile: farmkit.PolicyFile(t, kitPolicy(1, farmkit.Origin)),
	}
	return &updater{
		opts:     opts,
		releases: newReleaseStore(opts),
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
