// rig_test.go builds what the package's external tests run over:
// a store over a fake delivery, one hub's daemon rig over a real socket, and a pair of such hubs.

package creelengine_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
)

// env is a store over a fake delivery with its strands and a fake clock.
type env struct {
	store *creelengine.Store
	del   *creelfake.Delivery
	clock *creelfake.Clock
	geom  creelengine.Geometry
	// scheduler is the scheduler start last launched, nil before one.
	scheduler *creelengine.Scheduler
}

// envSetup is what a caller asks of the store beyond the default.
type envSetup struct {
	flagged bool
	seed    []string
}

// envOption changes what a caller asks of the store.
type envOption func(*envSetup)

// withFlagDir gives the store a flag directory, reconciled once before the env is returned.
// seed names flag files that stand in the directory before the store opens.
func withFlagDir(seed ...string) envOption {
	return func(s *envSetup) { s.flagged, s.seed = true, seed }
}

// newEnv returns an env whose store is open over a fake delivery with live strands and a fake clock.
// The store keeps its state in a temporary directory and closes when the test ends.
// A flag directory from the options is reconciled before the env is returned.
func newEnv(t *testing.T, opts ...envOption) *env {
	t.Helper()
	var setup envSetup
	for _, opt := range opts {
		opt(&setup)
	}
	root := t.TempDir()
	geom := creelengine.Geometry{
		HubPath: filepath.Join(root, "hub"), Shortname: "ly", StateDir: filepath.Join(root, "state"),
		JournalDir: filepath.Join(root, "state", "journal"),
	}
	if setup.flagged {
		geom.FlagDir = filepath.Join(root, "state", "flags")
		if err := os.MkdirAll(geom.FlagDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range setup.seed {
			if err := os.WriteFile(filepath.Join(geom.FlagDir, name), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	del := creelfake.NewDelivery()
	del.SetStrands(creelfake.LiveStrand(alpha), creelfake.LiveStrand(beta), creelfake.LiveStrand(orch), creelfake.LiveStrand(orch2))
	clock := creelfake.NewClock(epoch)
	store, err := creelengine.OpenStore(geom, del, clock)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if setup.flagged {
		if err := store.ReconcileFlags(); err != nil {
			t.Fatalf("ReconcileFlags: %v", err)
		}
	}
	return &env{store: store, del: del, clock: clock, geom: geom}
}

// zzHub is the path of the other hub, which the fake directory knows under the shortname zz.
const zzHub = "/hubs/zz"

// withHubs tells the env's store a fake directory that knows the hub zz, and returns it.
// The platform is linux.
func (e *env) withHubs() *creelfake.Hubs {
	hubs := creelfake.NewHubs()
	hubs.Add("zz", creelengine.Geometry{HubPath: zzHub, Shortname: "zz"})
	e.store.SetHubs(hubs, "linux")
	return hubs
}

// withBridge tells the env's store the fake bridge to another machine, and returns the env.
func (e *env) withBridge(bridge *creelfake.Bridge) *env {
	e.store.SetMachineBridge(bridge)
	return e
}

// withJournal writes lines as the journal of the epoch's day and replaces the env's store with one that reads them.
// The store is reopened on the same geometry, delivery and clock.
func (e *env) withJournal(t *testing.T, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(e.geom.JournalDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(journal): %v", err)
	}
	if err := os.WriteFile(filepath.Join(e.geom.JournalDir, "2026-10-01.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(journal): %v", err)
	}
	store, err := creelengine.OpenStore(e.geom, e.del, e.clock)
	if err != nil {
		t.Fatalf("OpenStore over the journal: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	e.store = store
}

// appendForwarded appends the line an older binary wrote when by forwarded message id to the strand to.
// The line goes to the epoch's day file in journalDir, which must exist and which no open store may write.
func appendForwarded(t *testing.T, journalDir string, id int64, by, to string) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(journalDir, "2026-10-01.jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open the journal: %v", err)
	}
	_, err = fmt.Fprintf(file, `{"event":"forwarded","at":"2026-10-01T12:00:00Z","id":%d,"by":%q,"to":%q}`+"\n", id, by, to)
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatalf("append to the journal: %v", err)
	}
}

// reopenForwarded replaces the env's store with one whose journal says that by forwarded message id to the strand to.
// The new store has no scheduler, waiter, hub directory or bridge.
func (e *env) reopenForwarded(t *testing.T, id int64, by, to string) {
	t.Helper()
	if err := e.store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	appendForwarded(t, e.geom.JournalDir, id, by, to)
	store, err := creelengine.OpenStore(e.geom, e.del, e.clock)
	if err != nil {
		t.Fatalf("OpenStore over the forwarded message: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	e.store = store
}

// rig is one hub's geometry, a fake delivery and fake daemon clocks.
type rig struct {
	t     *testing.T
	geom  creelengine.Geometry
	del   *creelfake.Delivery
	clock *creelfake.Clock
	// pollClock times the daemon's poll apart from the delivery's waits on clock.
	pollClock *creelfake.Clock
	replaced  atomic.Bool
	started   atomic.Int32
	spawns    atomic.Int32
	// serving is closed when the first daemon of the rig listens.
	serving     chan struct{}
	servingOnce sync.Once
	// beforeOutcomeWait, when set before start, runs in the daemon for each verb that waits,
	// after its pending response and before it waits for the outcome.
	beforeOutcomeWait func(outcomeQueued, clientLeft func() bool)
	// hubs, when set before start, is the daemon's seam to the other hubs;
	// nil leaves a daemon that serves no other hub.
	hubs *creelfake.Hubs
	// goos, when set before start, is the platform the daemon runs on in place of the host's.
	goos string
}

// newRig returns a rig over a socket in a temporary directory.
// With asStrand the test process is the pane process of alpha, so its calls resolve to that strand.
// Otherwise no strand's pane holds it,
// and its calls are EXTERNAL.
func newRig(t *testing.T, asStrand bool) *rig {
	t.Helper()
	dir, err := lymtemp.MkdirTemp("c")
	if err != nil {
		t.Fatalf("lymtemp.MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	state := filepath.Join(dir, "state")
	r := &rig{
		t: t,
		geom: creelengine.Geometry{
			HubPath: filepath.Join(dir, "hub"), Shortname: "ly", StateDir: state,
			JournalDir: filepath.Join(state, "journal"), LockPath: filepath.Join(state, "daemon.lock"),
			SocketPath: filepath.Join(dir, "s.sock"), DaemonLogPath: filepath.Join(state, "daemon.log"),
		},
		del:       creelfake.NewDelivery(),
		clock:     creelfake.NewClock(epoch),
		pollClock: creelfake.NewClock(epoch),
		serving:   make(chan struct{}),
	}
	alphaStrand := creelfake.LiveStrand(alpha)
	if asStrand {
		alphaStrand.PanePID = os.Getpid()
	}
	r.del.SetStrands(alphaStrand, creelfake.LiveStrand(beta), creelfake.LiveStrand(orch), creelfake.LiveStrand(orch2))
	return r
}

// options returns the daemon options over the rig's geometry, delivery and fake clocks.
// ready, when not nil, runs as the daemon listens.
// The options also carry the rig's replaced flag and, when set, its hubs, goos and beforeOutcomeWait.
func (r *rig) options(ready func()) creelengine.Options {
	opts := creelengine.Options{
		Geometry: r.geom, Delivery: r.del, Clock: r.clock, PollClock: r.pollClock, ParentPID: proc.ParentPID, GOOS: runtime.GOOS,
		Replaced: r.replaced.Load,
		Ready: func() {
			r.started.Add(1)
			r.servingOnce.Do(func() { close(r.serving) })
			if ready != nil {
				ready()
			}
		},
	}
	if r.beforeOutcomeWait != nil {
		opts = creelengine.WithBeforeOutcomeWait(opts, r.beforeOutcomeWait)
	}
	if r.hubs != nil {
		opts.Hubs = r.hubs
	}
	if r.goos != "" {
		opts.GOOS = r.goos
	}
	return opts
}

// optionsOn returns the rig's options with the socket at socket and the lock wait set to wait.
// Replaced is nil in the returned options, so a daemon over it outlives the rig's own replaced flag.
func (r *rig) optionsOn(socket string, wait time.Duration, ready func()) creelengine.Options {
	opts := r.options(ready)
	opts.Geometry.SocketPath = socket
	opts.LockWait = wait
	opts.Replaced = nil
	return opts
}

// start runs a daemon over the rig on fresh clocks and returns once it listens.
// Fresh clocks keep the waits of a stopped daemon out of the count of the next.
func (r *rig) start() *running {
	r.t.Helper()
	r.clock, r.pollClock = creelfake.NewClock(epoch), creelfake.NewClock(epoch)
	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	daemon := &running{cancel: cancel, done: make(chan error, 1)}
	go func() { daemon.done <- creelengine.Run(ctx, r.options(func() { close(ready) })) }()
	select {
	case <-ready:
	case err := <-daemon.done:
		r.t.Fatalf("the daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		r.t.Fatal("the daemon did not listen")
	}
	r.t.Cleanup(func() { _ = daemon.stop() })
	return daemon
}

// spawn starts a daemon in the background and returns once one daemon of the rig serves.
func (r *rig) spawn() error {
	r.spawns.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- creelengine.Run(ctx, r.options(nil)) }()
	r.t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-r.serving:
		return nil
	case <-time.After(10 * time.Second):
		return errors.New("no daemon came up")
	}
}

// client returns a client over the rig whose spawn, when set, answers pid 0 with no exit signal.
func (r *rig) client(claim creelengine.Claim, spawn func() error, clock creelengine.Clock) *creelengine.Client {
	var adapted func() (creelengine.Spawn, error)
	if spawn != nil {
		adapted = func() (creelengine.Spawn, error) { return creelengine.Spawn{}, spawn() }
	}
	return creelengine.NewClient(r.geom, claim, adapted, clock)
}

// writeJournal writes a day file of raw lines into the rig's journal directory.
func (r *rig) writeJournal(day string, lines ...string) {
	r.t.Helper()
	if err := os.MkdirAll(r.geom.JournalDir, 0o755); err != nil {
		r.t.Fatalf("create the journal directory: %v", err)
	}
	path := filepath.Join(r.geom.JournalDir, day+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		r.t.Fatalf("write %s: %v", path, err)
	}
}

// rawExchange sends one raw line on a fresh connection and returns the response line.
func (r *rig) rawExchange(line string) creelengine.Response {
	r.t.Helper()
	conn, err := net.Dial("unix", r.geom.SocketPath)
	if err != nil {
		r.t.Fatalf("dial %s: %v", r.geom.SocketPath, err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(line + "\n")); err != nil {
		r.t.Fatalf("write: %v", err)
	}
	answer, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		r.t.Fatalf("read the answer: %v", err)
	}
	var resp creelengine.Response
	if err := json.Unmarshal(answer, &resp); err != nil {
		r.t.Fatalf("decode %q: %v", answer, err)
	}
	return resp
}

// openRawRequest sends req on a new connection, which stays open until the test ends, and returns its responses.
// The real-time read deadline only bounds a failing test.
func (r *rig) openRawRequest(req creelengine.Request) *rawResponses {
	r.t.Helper()
	conn, err := net.Dial("unix", r.geom.SocketPath)
	if err != nil {
		r.t.Fatalf("dial %s: %v", r.geom.SocketPath, err)
	}
	r.t.Cleanup(func() { _ = conn.Close() })
	line, err := json.Marshal(req)
	if err != nil {
		r.t.Fatalf("encode %+v: %v", req, err)
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		r.t.Fatalf("write: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		r.t.Fatalf("set the read deadline: %v", err)
	}
	return &rawResponses{t: r.t, conn: conn, reader: bufio.NewReader(conn)}
}

// sweepStep moves the daemon clock by the sweep's current wait and waits until it rearmed.
func (r *rig) sweepStep() {
	waits := r.clock.AwaitWaitsWhere(1, isSweepWait)
	r.clock.Advance(waits[len(waits)-1])
	r.clock.AwaitWaitsWhere(len(waits)+1, isSweepWait)
}

// sweepLast moves the daemon clock by the sweep's current wait for the sweep that ends the work.
func (r *rig) sweepLast() {
	waits := r.clock.AwaitWaitsWhere(1, isSweepWait)
	r.clock.Advance(waits[len(waits)-1])
}

// hubPair is two hubs with their daemons not yet started.
// The sending hub is ly, in whose strand alpha the test process sits.
// The receiving hub is lyt, in whose strand rcvAlpha the test process sits.
// Each rig's hub directory knows both hubs.
type hubPair struct {
	t                        *testing.T
	sending, receiving       *rig
	sendingRun, receivingRun *running
}

// newHubPair returns two hubs with no daemon started.
// The sending rig's hub directory reports an error for the receiving hub, so outbound sends to it wait to retry.
// A row's hand-sent delivery then never races those sends, and `unpark` clears the error.
func newHubPair(t *testing.T) *hubPair {
	t.Helper()
	sending, receiving := newRig(t, true), newRig(t, false)
	receiving.geom.Shortname = "lyt"
	receivingAlpha := creelfake.LiveStrand(rcvAlpha)
	receivingAlpha.PanePID = os.Getpid()
	receiving.del.SetStrands(receivingAlpha, creelfake.LiveStrand(rcvBeta), creelfake.LiveStrand(rcvOrch), creelfake.LiveStrand("lyt:orch-2"))
	pair := &hubPair{t: t, sending: sending, receiving: receiving}
	pair.recordHubs()
	sending.hubs.SetGeometryError(receiving.geom.HubPath, errors.New("the receiving hub's daemon is parked"))
	return pair
}

// recordHubs gives each rig a new hub directory that knows both hubs as they now stand.
func (p *hubPair) recordHubs() {
	for _, r := range []*rig{p.sending, p.receiving} {
		hubs := creelfake.NewHubs()
		hubs.Add("ly", p.sending.geom)
		hubs.Add("lyt", p.receiving.geom)
		r.hubs, r.goos = hubs, "linux"
	}
}

// move gives the rig's hub another path while both daemons are down, and starts them again.
// Both daemons must run.
// Afterwards each hub reaches the other.
func (p *hubPair) move(r *rig) {
	p.t.Helper()
	must(p.t, p.sendingRun.stop())
	must(p.t, p.receivingRun.stop())
	r.geom.HubPath += "-moved"
	p.recordHubs()
	p.startReceiving()
	p.startSending()
}
