// server_test.go pins the daemon over a real socket:
// the protocol, identity from the peer, the single-instance lifecycle and the waiting verbs across a restart.

package creelengine_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// rig is one hub's geometry, a fake delivery and a fake daemon clock; a test starts daemons over it.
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
	// beforeOutcomeWait, when set before start, runs in the daemon ahead of each waiting verb's select.
	beforeOutcomeWait func(outcomeQueued, clientLeft func() bool)
	// hubs, when set before start, is the daemon's seam to the other hubs; nil leaves a daemon that serves no other hub.
	hubs *creelfake.Hubs
	// goos, when set before start, is the platform the daemon runs on in place of the host's.
	goos string
	// otherArea, when set before start, is the daemon's answer to whether a peer is inside another hub's area.
	otherArea func(pid int) (bool, error)
	// tenting, when set before start, is the daemon's seam to the hub's tenting; nil judges every launch untented.
	tenting creelengine.Tenting
	// broker, when set before start, is the daemon's seam to the strand broker; nil leaves a daemon that carries none.
	broker creelengine.Broker
}

// recordingBroker keeps what its one call was handed and answers fixed bytes it never interprets.
type recordingBroker struct {
	mu      sync.Mutex
	calls   int
	verb    string
	request json.RawMessage
	peer    creelengine.BrokerPeer
	// gone is what the peer's Gone poll answered during the call.
	gone    bool
	goneErr error
}

func (b *recordingBroker) Serve(verb string, peer creelengine.BrokerPeer, request json.RawMessage) (json.RawMessage, error) {
	gone, goneErr := peer.Gone()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	b.verb, b.request, b.peer, b.gone, b.goneErr = verb, request, peer, gone, goneErr
	return json.RawMessage(`{"answered":true}`), nil
}

// newRig returns a rig over a socket in the process run directory.
// With asStrand the test process is the pane process of alpha, so its calls resolve to that strand;
// otherwise no strand's pane holds it and its calls are EXTERNAL.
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
	if r.otherArea != nil {
		opts.OtherArea = r.otherArea
	}
	if r.tenting != nil {
		opts.Tenting = r.tenting
	}
	if r.broker != nil {
		opts.Broker = r.broker
	}
	return opts
}

// lockWaitBound is a LockWait only a failing test reaches.
const lockWaitBound = time.Minute

// optionsOn returns the rig's options with the socket at socket and the lock wait set to wait.
// Its poll never reports the binary replaced, so a daemon over it outlives the rig's own replaced flag.
func (r *rig) optionsOn(socket string, wait time.Duration, ready func()) creelengine.Options {
	opts := r.options(ready)
	opts.Geometry.SocketPath = socket
	opts.LockWait = wait
	opts.Replaced = nil
	return opts
}

// runInBackground runs a daemon over opts and ends it at cleanup; the caller reaches it through ended or stop.
func runInBackground(t *testing.T, opts creelengine.Options) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	daemon := &running{cancel: cancel, done: make(chan error, 1)}
	go func() { daemon.done <- creelengine.Run(ctx, opts) }()
	t.Cleanup(func() { _ = daemon.stop() })
	return daemon
}

// ended waits for the daemon's Run to return on its own and returns what it returned.
// The real-time deadline only bounds a failing test.
func (d *running) ended(t *testing.T) error {
	t.Helper()
	select {
	case err := <-d.done:
		d.err = err
		d.once.Do(func() {})
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
		return nil
	}
}

// running is one daemon started by a rig.
type running struct {
	cancel context.CancelFunc
	done   chan error
	once   sync.Once
	err    error
}

// stop ends the daemon and returns the error its run returned.
func (d *running) stop() error {
	d.once.Do(func() {
		d.cancel()
		d.err = <-d.done
	})
	return d.err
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

func externalClaim() creelengine.Claim {
	return creelengine.Claim{Terminal: "pts/4", ParentProcess: "bash", WorkingDir: "/home/me/x"}
}

func strandClaim(name string) creelengine.Claim { return creelengine.Claim{StrandName: name} }

func programClaim(name string) creelengine.Claim { return creelengine.Claim{Program: name} }

type callResult struct {
	resp creelengine.Response
	err  error
}

func callAsync(c *creelengine.Client, req creelengine.Request, timeout time.Duration) <-chan callResult {
	results := make(chan callResult, 1)
	go func() {
		resp, err := c.Call(req, timeout, nil)
		results <- callResult{resp, err}
	}()
	return results
}

// result waits for an async call; the real-time deadline only bounds a failing test.
func result(t *testing.T, results <-chan callResult) callResult {
	t.Helper()
	select {
	case got := <-results:
		return got
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not return")
		return callResult{}
	}
}

// nextProgress waits for the next progress response of a watching call;
// the real-time deadline only bounds a failing test.
func nextProgress(t *testing.T, progress <-chan creelengine.Response) creelengine.Response {
	t.Helper()
	select {
	case note := <-progress:
		return note
	case <-time.After(10 * time.Second):
		t.Fatal("no progress response arrived")
		return creelengine.Response{}
	}
}

// expiredLine returns the journal line of the first expired event.
func expiredLine(t *testing.T, geom creelengine.Geometry) string {
	t.Helper()
	for _, line := range strings.Split(journalText(t, geom), "\n") {
		if strings.Contains(line, `"event":"expired"`) {
			return line
		}
	}
	return ""
}

func mustCall(t *testing.T, c *creelengine.Client, req creelengine.Request) creelengine.Response {
	t.Helper()
	got := result(t, callAsync(c, req, 0))
	if got.err != nil {
		t.Fatalf("%s: %v", req.Verb, got.err)
	}
	return got.resp
}

// dialHookWait re-scripts alpha as a hook strand with the test process's pane.
// The rig's default strand is a pane-mail strand, which never rings.
// It starts the daemon and sends alpha's raw hook-wait request with extraKeys, a JSON fragment of further keys.
// It returns the connection with a reader of the daemon's responses.
func dialHookWait(t *testing.T, r *rig, extraKeys string) (net.Conn, func() creelengine.Response) {
	t.Helper()
	hook := creelfake.HookStrand(alpha)
	hook.PanePID = os.Getpid()
	r.del.SetStrands(hook, creelfake.LiveStrand(beta))
	r.start()
	return sendHookWait(t, r, extraKeys)
}

// sendHookWait sends alpha's raw hook-wait request with extraKeys on a new connection to the running daemon;
// it returns the connection with a reader of its responses.
func sendHookWait(t *testing.T, r *rig, extraKeys string) (net.Conn, func() creelengine.Response) {
	t.Helper()
	conn, err := net.Dial("unix", r.geom.SocketPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	if _, err := conn.Write([]byte(`{"verb":"hook-wait","claim":{"strand_name":"` + alpha + `"},"wait":true` + extraKeys + `}` + "\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	reader := bufio.NewReader(conn)
	next := func() creelengine.Response {
		t.Helper()
		line, err := reader.ReadBytes('\n')
		var resp creelengine.Response
		if err != nil || json.Unmarshal(line, &resp) != nil {
			t.Fatalf("read %q: %v", line, err)
		}
		return resp
	}
	return conn, next
}

func journalText(t *testing.T, geom creelengine.Geometry) string {
	t.Helper()
	entries, err := os.ReadDir(geom.JournalDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read the journal directory: %v", err)
	}
	var text strings.Builder
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(geom.JournalDir, entry.Name()))
		if err != nil {
			t.Fatalf("read the journal file: %v", err)
		}
		text.Write(data)
	}
	return text.String()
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

// rawResponses reads the responses a daemon sends to one request on a connection of its own.
type rawResponses struct {
	t      *testing.T
	reader *bufio.Reader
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
	return &rawResponses{t: r.t, reader: bufio.NewReader(conn)}
}

// next reads the next response of the request.
func (c *rawResponses) next() creelengine.Response {
	c.t.Helper()
	answer, err := c.reader.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("read the response: %v", err)
	}
	var resp creelengine.Response
	if err := json.Unmarshal(answer, &resp); err != nil {
		c.t.Fatalf("decode %q: %v", answer, err)
	}
	return resp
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

func TestDaemon_Protocol(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		asStrand bool
		run      func(t *testing.T, r *rig)
	}{
		{"PostIsAcknowledgedWithItsIdAfterItsLineIsInTheJournal", false, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			resp := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: beta, Text: "hello"})
			if resp.ID == 0 || !strings.Contains(journalText(t, r.geom), `"event":"posted","at":`) {
				t.Errorf("post answered id %d with the journal %q", resp.ID, journalText(t, r.geom))
			}
			if !strings.Contains(journalText(t, r.geom), `"body":"hello"`) {
				t.Errorf("the journal lacks the posted line: %q", journalText(t, r.geom))
			}
		}},
		{"PostWithExpectReplyIsMarkedInTheLogAndAPlainPostIsNot", false, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			marked := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: beta, Text: "question", ExpectReply: true})
			plain := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: beta, Text: "fyi"})
			for _, tt := range []struct {
				id   int64
				want bool
			}{{marked.ID, true}, {plain.ID, false}} {
				entries := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbLog, ID: tt.id}).Log
				if len(entries) == 0 || entries[0].Event != "posted" || entries[0].ExpectReply != tt.want {
					t.Errorf("log of #%d = %+v; want a posted entry first with ExpectReply %v", tt.id, entries, tt.want)
				}
			}
		}},
		{"ReadAckMarksReadAndAClientDyingBeforeTheAckLeavesMessagesUnread", true, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "note to self"})
			conn, err := net.Dial("unix", r.geom.SocketPath)
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			if _, err := conn.Write([]byte(`{"verb":"read","claim":{"strand_name":"` + alpha + `"}}` + "\n")); err != nil {
				t.Fatalf("write: %v", err)
			}
			answer, err := bufio.NewReader(conn).ReadBytes('\n')
			var handed creelengine.Response
			if err != nil || json.Unmarshal(answer, &handed) != nil || len(handed.Messages) != 1 || !handed.AckRequired {
				t.Fatalf("raw read answered %q, %v; want one message awaiting its ack", answer, err)
			}
			_ = conn.Close()
			got := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbRead, Wait: true})
			if len(got.Messages) != 1 {
				t.Fatalf("read --wait after the dying client = %d messages; want the message back", len(got.Messages))
			}
			if again := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbRead}); len(again.Messages) != 0 {
				t.Errorf("a read after the acked one = %d messages; want none", len(again.Messages))
			}
		}},
		{"HookWaitIsPendingAtOnceAndAPostToTheIdleStrandRingsIt", true, func(t *testing.T, r *rig) {
			conn, next := dialHookWait(t, r, "")
			defer conn.Close()
			if pending := next(); !pending.OK || !pending.Pending {
				t.Fatalf("hook-wait answered %+v; want a pending response", pending)
			}
			mustCall(t, r.client(externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "wake up"})
			if rung := next(); !rung.OK || rung.Outcome != creelengine.OutcomeRing || len(rung.Messages) != 0 || rung.AckRequired {
				t.Errorf("hook-wait after a post answered %+v; want the ring with no messages and no ack_required", rung)
			}
		}},
		{"AMarkedHookWaitIsRungWithTheMailAndItsAckJournalsTheRead", true, func(t *testing.T, r *rig) {
			conn, next := dialHookWait(t, r, `,"takes_mail":true`)
			defer conn.Close()
			if pending := next(); !pending.OK || !pending.Pending {
				t.Fatalf("hook-wait answered %+v; want a pending response", pending)
			}
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "wake up"})
			rung := next()
			if !rung.OK || rung.Outcome != creelengine.OutcomeRing || len(rung.Messages) != 1 || rung.Messages[0].Body != "wake up" || !rung.AckRequired {
				t.Fatalf("marked hook-wait after a post answered %+v; want the ring with the message and ack_required", rung)
			}
			if _, err := conn.Write([]byte(`{"ack":true}` + "\n")); err != nil {
				t.Fatalf("write the ack: %v", err)
			}
			if confirmed := next(); !confirmed.OK {
				t.Fatalf("the ack was answered %+v; want ok", confirmed)
			}
			var events []string
			for _, entry := range mustCall(t, c, creelengine.Request{Verb: creelengine.VerbLog, Receiver: alpha}).Log {
				events = append(events, entry.Event)
			}
			if !slices.Equal(events, []string{"posted", "read"}) {
				t.Errorf("log to alpha events = %v; want the post and its read", events)
			}
		}},
		{"AMarkedHookWaitWhoseClientLeavesBeforeTheAckLeavesTheMailUnread", true, func(t *testing.T, r *rig) {
			conn, next := dialHookWait(t, r, `,"takes_mail":true`)
			if pending := next(); !pending.OK || !pending.Pending {
				t.Fatalf("hook-wait answered %+v; want a pending response", pending)
			}
			mustCall(t, r.client(externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "wake up"})
			if rung := next(); len(rung.Messages) != 1 || !rung.AckRequired {
				t.Fatalf("marked hook-wait after a post answered %+v; want the ring with the message and ack_required", rung)
			}
			_ = conn.Close()
			c := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			got := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbRead, Wait: true})
			if len(got.Messages) != 1 || got.Messages[0].Body != "wake up" {
				t.Errorf("read --wait after the leaving client = %+v; want the message back", got.Messages)
			}
		}},
		{"AMarkedHookWaitWhoseClientLeavesAfterTheRingWasQueuedLeavesTheMailUnread", true, func(t *testing.T, r *rig) {
			// The daemon holds each wait until the ring stands in the waiter's channel and its close watch saw the client leave;
			// so the select sees both ready and picks at random.
			// Rounds repeat so a missing release on either pick fails the row.
			const rounds = 8
			clientConn := make(chan net.Conn, 1)
			ordered := make(chan struct{})
			r.beforeOutcomeWait = func(outcomeQueued, clientLeft func() bool) {
				conn := <-clientConn
				deadline := time.Now().Add(10 * time.Second)
				for !outcomeQueued() && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				_ = conn.Close()
				for !clientLeft() && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				ordered <- struct{}{}
			}
			hook := creelfake.HookStrand(alpha)
			hook.PanePID = os.Getpid()
			r.del.SetStrands(hook, creelfake.LiveStrand(beta))
			r.start()
			poster := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			reader := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			for round := 1; round <= rounds; round++ {
				conn, next := sendHookWait(t, r, `,"takes_mail":true`)
				clientConn <- conn
				if pending := next(); !pending.OK || !pending.Pending {
					t.Fatalf("round %d: hook-wait answered %+v; want a pending response", round, pending)
				}
				mustCall(t, poster, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "wake up"})
				select {
				case <-ordered:
				case <-time.After(10 * time.Second):
					t.Fatalf("round %d: the daemon never reached the wait", round)
				}
				got := mustCall(t, reader, creelengine.Request{Verb: creelengine.VerbRead, Wait: true})
				if len(got.Messages) != 1 || got.Messages[0].Body != "wake up" {
					t.Fatalf("round %d: read --wait after the ring was queued and the client left = %+v; want the message back", round, got.Messages)
				}
			}
		}},
		{"ClaimHandsOutTheStrandsMailAndItsFlagFollowsTheMail", true, func(t *testing.T, r *rig) {
			r.geom.FlagDir = filepath.Join(r.geom.StateDir, "flags")
			flag := filepath.Join(r.geom.FlagDir, agentname.FileName(alpha))
			r.start()
			c := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "at the boundary"})
			if _, err := os.Stat(flag); err != nil {
				t.Fatalf("alpha's flag after the post: %v; want it standing", err)
			}
			var handed []creelengine.Message
			_, err := c.Call(creelengine.Request{Verb: creelengine.VerbClaim}, 0, func(resp creelengine.Response) error {
				handed = resp.Messages
				return nil
			})
			if err != nil || len(handed) != 1 || handed[0].Body != "at the boundary" {
				t.Fatalf("claim handed out %+v, %v; want the one message", handed, err)
			}
			if _, err := os.Stat(flag); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("alpha's flag after the acked claim: %v; want it gone", err)
			}
			if again := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbClaim}); len(again.Messages) != 0 {
				t.Errorf("a claim after the acked one = %d messages; want none", len(again.Messages))
			}
		}},
		{"ReadHandsOutEveryUnreadMessageFromEverySender", false, func(t *testing.T, r *rig) {
			r.start()
			batten := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			mustCall(t, batten, creelengine.Request{Verb: creelengine.VerbRead})
			external := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			mustCall(t, external, creelengine.Request{Verb: creelengine.VerbPost, Receiver: "ly:BATTEN", Text: "from the external"})
			carter := r.client(programClaim("ly:CARTER"), nil, creelfake.NewClock(epoch))
			mustCall(t, carter, creelengine.Request{Verb: creelengine.VerbPost, Receiver: "ly:BATTEN", Text: "from carter"})
			got := mustCall(t, batten, creelengine.Request{Verb: creelengine.VerbRead})
			var bodies []string
			for _, msg := range got.Messages {
				bodies = append(bodies, msg.Body)
			}
			if want := []string{"from the external", "from carter"}; !slices.Equal(bodies, want) {
				t.Errorf("read = %q; want %q", bodies, want)
			}
		}},
		{"ReadWaitReturnsOnceAPostArrives", true, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			waiting := callAsync(c, creelengine.Request{Verb: creelengine.VerbRead, Wait: true}, 0)
			mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "wake up"})
			got := result(t, waiting)
			if got.err != nil || len(got.resp.Messages) != 1 || got.resp.Messages[0].Body != "wake up" {
				t.Errorf("read --wait = %+v, %v; want the posted message", got.resp.Messages, got.err)
			}
		}},
		{"WaitingCallsReturnErrWaitTimeoutOnTheClientClock", true, func(t *testing.T, r *rig) {
			r.start()
			r.del.SetIdle(alpha, false)
			requests := []creelengine.Request{
				{Verb: creelengine.VerbRead, Wait: true},
				{Verb: creelengine.VerbPost, Receiver: beta, Text: "anyone?", Wait: true},
				{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", Wait: true},
			}
			for _, req := range requests {
				clock := creelfake.NewClock(epoch)
				waiting := callAsync(r.client(strandClaim(alpha), nil, clock), req, 5*time.Minute)
				clock.AwaitWaits(1)
				clock.Advance(5 * time.Minute)
				if got := result(t, waiting); !errors.Is(got.err, creelengine.ErrWaitTimeout) {
					t.Errorf("%s --wait = %v; want ErrWaitTimeout", req.Verb, got.err)
				}
			}
		}},
		{"ReplyReachesAWaitingExternalPost", false, func(t *testing.T, r *rig) {
			r.start()
			program := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			mustCall(t, program, creelengine.Request{Verb: creelengine.VerbRead})
			external := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			waiting := callAsync(external, creelengine.Request{Verb: creelengine.VerbPost, Receiver: "ly:BATTEN", Text: "question", Wait: true}, 0)
			mail := mustCall(t, program, creelengine.Request{Verb: creelengine.VerbRead, Wait: true})
			if len(mail.Messages) != 1 {
				t.Fatalf("the program read %d messages; want the external question", len(mail.Messages))
			}
			mustCall(t, program, creelengine.Request{Verb: creelengine.VerbReply, ID: mail.Messages[0].ID, Text: "answer"})
			got := result(t, waiting)
			if got.err != nil || got.resp.Outcome != creelengine.OutcomeReply || got.resp.Message == nil || got.resp.Message.Body != "answer" {
				t.Errorf("post --wait-reply = %+v, %v; want the reply handed over", got.resp, got.err)
			}
		}},
		{"InjectWaitReportsInjected", false, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			resp := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", Wait: true})
			if resp.Outcome != creelengine.OutcomeInjected {
				t.Errorf("inject --wait = %v; want injected", resp.Outcome)
			}
		}},
		{"InjectWaitReportsUnconfirmed", false, func(t *testing.T, r *rig) {
			r.start()
			r.del.SetSendError(creelengine.ErrNotLanded)
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			resp := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", Wait: true})
			if resp.Outcome != creelengine.OutcomeUnconfirmed {
				t.Errorf("inject --wait = %v; want unconfirmed", resp.Outcome)
			}
		}},
		{"InjectWaitReportsExpired", false, func(t *testing.T, r *rig) {
			r.start()
			r.del.SetIdle(alpha, false)
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			waiting := callAsync(c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", TTLSeconds: 60, Wait: true}, 0)
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			r.clock.Advance(61 * time.Second)
			if got := result(t, waiting); got.err != nil || got.resp.Outcome != creelengine.OutcomeExpired || got.resp.Stall != "" {
				t.Errorf("inject --wait = %+v, %v; want expired with no stall", got.resp, got.err)
			}
		}},
		{"InjectWaitHearsEachStallChangeAndExpiresWithTheLastOne", false, func(t *testing.T, r *rig) {
			r.start()
			r.del.SetStall(alpha, creelengine.StallDraft)
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			progress := make(chan creelengine.Response, 8)
			done := make(chan callResult, 1)
			returned := make(chan struct{})
			go func() {
				resp, err := c.CallWatching(creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", TTLSeconds: 60, Wait: true}, 0, nil,
					func(note creelengine.Response) { progress <- note })
				done <- callResult{resp, err}
				close(returned)
			}()
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			r.clock.Advance(time.Second)
			if note := nextProgress(t, progress); !note.Progress || note.Stall != creelengine.StallDraft || note.StallAt.IsZero() {
				t.Errorf("first progress = %+v; want the draft stall with its time", note)
			}
			r.del.SetStall(alpha, creelengine.StallTooShort)
			r.clock.AwaitWaitsWhere(2, isProbeWait)
			r.clock.Advance(2 * time.Second)
			if note := nextProgress(t, progress); note.Stall != creelengine.StallTooShort {
				t.Errorf("second progress = %+v; want the too-short stall", note)
			}
			r.clock.AdvanceByWaitsWhere(isProbeWait, returned)
			got := result(t, done)
			if got.err != nil || got.resp.Outcome != creelengine.OutcomeExpired || got.resp.Stall != creelengine.StallTooShort || got.resp.StallAt.IsZero() {
				t.Errorf("inject --wait = %+v, %v; want expired carrying the too-short stall", got.resp, got.err)
			}
			if len(progress) != 0 {
				t.Errorf("%d further progress responses; want exactly the two changes", len(progress))
			}
			if !strings.Contains(expiredLine(t, r.geom), `"reason":"too-short"`) {
				t.Errorf("the expired line = %q; want it to carry reason too-short", expiredLine(t, r.geom))
			}
		}},
		{"ProgramCommandInjectIsAnsweredWithItsIdAndLoggedWithItsCommand", false, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			queued := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: orch, Command: creelengine.CommandCompact, Argument: "keep the plan"})
			if queued.ID == 0 {
				t.Fatalf("command inject answered %+v; want its id", queued)
			}
			logged := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbLog, ID: queued.ID})
			if len(logged.Log) == 0 {
				t.Fatalf("log of inject %d is empty", queued.ID)
			}
			for _, entry := range logged.Log {
				if entry.Command != creelengine.CommandCompact || entry.Argument != "keep the plan" {
					t.Errorf("log entry %+v lacks the command and argument", entry)
				}
			}
		}},
		{"CommandInjectWithWaitOrInterruptIsRefused", false, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			for _, req := range []creelengine.Request{
				{Verb: creelengine.VerbInject, Receiver: orch, Command: creelengine.CommandClear, Wait: true},
				{Verb: creelengine.VerbInject, Receiver: orch, Command: creelengine.CommandClear, Interrupt: true},
			} {
				got := result(t, callAsync(c, req, 0))
				if got.err == nil || !strings.Contains(got.err.Error(), "neither wait nor interrupt") {
					t.Errorf("%+v answered %v; want the refusal naming wait and interrupt", req, got.err)
				}
			}
		}},
		{"ResumedInjectWaitHearsTheStandingStallAtOnce", false, func(t *testing.T, r *rig) {
			r.start()
			r.del.SetStall(alpha, creelengine.StallDraft)
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			queued := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", TTLSeconds: 60})
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			r.clock.Advance(time.Second)
			r.clock.AwaitWaitsWhere(2, isProbeWait)
			progress := make(chan creelengine.Response, 8)
			done := make(chan callResult, 1)
			returned := make(chan struct{})
			go func() {
				resp, err := c.CallWatching(creelengine.Request{Verb: creelengine.VerbWaitInject, ID: queued.ID, Wait: true}, 0, nil,
					func(note creelengine.Response) { progress <- note })
				done <- callResult{resp, err}
				close(returned)
			}()
			if note := nextProgress(t, progress); note.ID != queued.ID || note.Stall != creelengine.StallDraft {
				t.Errorf("resumed wait progress = %+v; want the standing draft stall for inject %d", note, queued.ID)
			}
			r.clock.AdvanceByWaitsWhere(isProbeWait, returned)
			if got := result(t, done); got.err != nil || got.resp.Outcome != creelengine.OutcomeExpired || got.resp.Stall != creelengine.StallDraft {
				t.Errorf("wait-inject = %+v, %v; want expired carrying the draft stall", got.resp, got.err)
			}
		}},
		{"PostAnswersWhetherItsReceiverIsLiveAndAWaitingPostHearsTheWarningAtOnce", false, func(t *testing.T, r *rig) {
			r.del.SetStrands(creelfake.LiveStrand(alpha), creelfake.DormantStrand(beta))
			r.start()
			clientClock := creelfake.NewClock(epoch)
			c := r.client(externalClaim(), nil, clientClock)
			live := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "hello"})
			if live.ReceiverLive == nil || !*live.ReceiverLive || live.Warning != "" {
				t.Errorf("post to a live strand = %+v; want receiver_live true and no warning", live)
			}
			dormant := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: beta, Text: "hello"})
			if dormant.ReceiverLive == nil || *dormant.ReceiverLive || !strings.HasPrefix(dormant.Warning, beta+" is not live") {
				t.Errorf("post to a dormant strand = %+v; want receiver_live false and the warning naming %s", dormant, beta)
			}
			progress := make(chan creelengine.Response, 8)
			done := make(chan callResult, 1)
			go func() {
				resp, err := c.CallWatching(creelengine.Request{Verb: creelengine.VerbPost, Receiver: beta, Text: "anyone?", Wait: true}, time.Minute, nil,
					func(note creelengine.Response) { progress <- note })
				done <- callResult{resp, err}
			}()
			if note := nextProgress(t, progress); !note.Progress || note.Warning != dormant.Warning {
				t.Errorf("waiting post progress = %+v; want the warning %q", note, dormant.Warning)
			}
			clientClock.Advance(time.Minute)
			if got := result(t, done); !errors.Is(got.err, creelengine.ErrWaitTimeout) {
				t.Errorf("waiting post to a dormant strand = %+v, %v; want the client's timeout", got.resp, got.err)
			}
		}},
		{"WaitingPostAnswersReceiverLiveOnItsPendingAndFinalResponsesAndWarnsOnlyOfAReceiverThatIsNotLive", false, func(t *testing.T, r *rig) {
			liveAlpha := creelfake.LiveStrand(alpha)
			liveAlpha.PanePID = os.Getpid()
			r.del.SetStrands(liveAlpha, creelfake.DormantStrand(beta))
			// Busy, so the EXTERNAL mail is not carried into the pane and marked read before alpha reads it.
			r.del.SetIdle(alpha, false)
			r.start()
			toDormant := r.openRawRequest(creelengine.Request{Claim: externalClaim(), Verb: creelengine.VerbPost, Receiver: beta, Text: "anyone?", Wait: true})
			if pending := toDormant.next(); !pending.Pending || pending.ReceiverLive == nil || *pending.ReceiverLive {
				t.Errorf("pending response of a waiting post to a dormant strand = %+v; want receiver_live false", pending)
			}
			if note := toDormant.next(); !note.Progress || !strings.HasPrefix(note.Warning, beta+" is not live") {
				t.Errorf("progress response of a waiting post to a dormant strand = %+v; want the warning naming %s", note, beta)
			}

			toLive := r.openRawRequest(creelengine.Request{Claim: externalClaim(), Verb: creelengine.VerbPost, Receiver: alpha, Text: "question", Wait: true})
			if pending := toLive.next(); !pending.Pending || pending.ReceiverLive == nil || !*pending.ReceiverLive {
				t.Errorf("pending response of a waiting post to a live strand = %+v; want receiver_live true", pending)
			}
			reader := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			mail := mustCall(t, reader, creelengine.Request{Verb: creelengine.VerbRead, Wait: true})
			if len(mail.Messages) != 1 {
				t.Fatalf("alpha read %d messages; want the question", len(mail.Messages))
			}
			mustCall(t, reader, creelengine.Request{Verb: creelengine.VerbReply, ID: mail.Messages[0].ID, Text: "answer"})
			// Any warning would come between the pending response and this one.
			if final := toLive.next(); final.Pending || final.Progress || final.Outcome != creelengine.OutcomeReply || final.ReceiverLive == nil || !*final.ReceiverLive {
				t.Errorf("final response of a waiting post to a live strand = %+v; want the reply outcome with receiver_live true and no warning before it", final)
			}
		}},
		{"PostWaitReplyIsAnsweredWhenTheMessageReturnsUndelivered", false, func(t *testing.T, r *rig) {
			// Busy, so the EXTERNAL mail is not carried into the pane and marked read before alpha goes.
			r.del.SetIdle(alpha, false)
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			waiting := callAsync(c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "anyone?", Wait: true}, 0)
			r.clock.AwaitWaitsWhere(1, isSweepWait)
			r.del.SetStrands(creelfake.LiveStrand(beta))
			r.sweepStep()
			r.sweepLast()
			got := result(t, waiting)
			if got.err != nil || got.resp.Outcome != creelengine.OutcomeReturned {
				t.Errorf("post --wait-reply = %+v, %v; want returned undelivered", got.resp, got.err)
			}
		}},
		{"ClientRefusesADaemonAnsweringForAnotherHub", false, func(t *testing.T, r *rig) {
			r.start()
			other := r.geom
			other.HubPath += "-other"
			c := creelengine.NewClient(other, externalClaim(), nil, creelfake.NewClock(epoch))
			_, err := c.Call(creelengine.Request{Verb: creelengine.VerbLog}, 0, nil)
			if err == nil || !strings.Contains(err.Error(), "answers for the hub") {
				t.Errorf("Call = %v; want a refusal of the daemon answering for another hub", err)
			}
		}},
		{"MalformedLineAndUnknownVerbAreAnsweredWithAnErrorAndLeaveNoJournalLine", false, func(t *testing.T, r *rig) {
			r.start()
			if resp := r.rawExchange("this is not json"); resp.OK || !strings.Contains(resp.Error, "not valid JSON") {
				t.Errorf("malformed line answered %+v; want an error naming the fault", resp)
			}
			if resp := r.rawExchange(`{"verb":"frobnicate"}`); resp.OK || !strings.Contains(resp.Error, "unknown verb") {
				t.Errorf("unknown verb answered %+v; want an error naming the verb", resp)
			}
			if text := journalText(t, r.geom); text != "" {
				t.Errorf("the journal holds %q after two refused requests", text)
			}
		}},
		{"SenderIsResolvedFromThePeer", true, func(t *testing.T, r *rig) {
			r.start()
			c := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			resp := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: beta, Text: "signed"})
			if resp.Sender != alpha {
				t.Errorf("post resolved the sender %q; want %q", resp.Sender, alpha)
			}
			if runtime.GOOS != "linux" {
				t.Log("the disagreeing-name refusal rests on D4's Linux-only ancestry check")
				return
			}
			liar := r.client(strandClaim(beta), nil, creelfake.NewClock(epoch))
			if _, err := liar.Call(creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "forged"}, 0, nil); err == nil || !strings.Contains(err.Error(), "runs in the pane of") {
				t.Errorf("a claim naming another strand: %v; want it refused", err)
			}
		}},
		{"WithdrawByAProgramClientIsAnsweredWithTheResult", false, func(t *testing.T, r *rig) {
			r.del.SetIdle(alpha, false)
			r.start()
			c := r.client(programClaim(batten), nil, creelfake.NewClock(epoch))
			inject := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear"})
			mail := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "note\nmore"})
			resp := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbWithdraw, Receiver: alpha})
			want := &creelengine.WithdrawResult{Injects: []int64{inject.ID}, Messages: []creelengine.WithdrawnMessage{{ID: mail.ID, Subject: "note"}}}
			if !reflect.DeepEqual(resp.Withdrawn, want) {
				t.Errorf("withdraw answered %+v; want %+v", resp.Withdrawn, want)
			}
		}},
		{"StrandClaimFromOutsideEveryPaneCarriesTheRefusalCode", false, linuxOnly(func(t *testing.T, r *rig) {
			// The outside-pane refusal rests on the Linux-only ancestry check.
			r.start()
			c := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
			_, err := c.Call(creelengine.Request{Verb: creelengine.VerbLog}, 0, nil)
			if !errors.Is(err, creelengine.ErrStrandClaimOutsidePane) || !strings.Contains(err.Error(), "runs in no strand pane") {
				t.Errorf("a strand claim from outside every pane: %v; want an error matching ErrStrandClaimOutsidePane with the daemon's message", err)
			}
			if resp := r.rawExchange(`{"verb":"log","claim":{"strand_name":"` + alpha + `"}}`); resp.OK || resp.Code != creelengine.CodeStrandClaimOutsidePane {
				t.Errorf("raw refusal = %+v; want the code %q", resp, creelengine.CodeStrandClaimOutsidePane)
			}
			if resp := r.rawExchange(`{"verb":"frobnicate"}`); resp.OK || resp.Code != "" {
				t.Errorf("an unrelated refusal = %+v; want no code", resp)
			}
		})},
		{"SettleUnansweredIsServedToTheHoldingProgram", false, func(t *testing.T, r *rig) {
			r.start()
			holder := r.client(programClaim(autonomyProgram), nil, creelfake.NewClock(epoch))
			mustCall(t, holder, creelengine.Request{Verb: creelengine.VerbRead})
			asker := r.client(programClaim(batten), nil, creelfake.NewClock(epoch))
			question := mustCall(t, asker, creelengine.Request{
				Verb: creelengine.VerbPost, Receiver: autonomyProgram, Text: "which schema?", ExpectReply: true, Fallback: orch,
			})
			mustCall(t, holder, creelengine.Request{Verb: creelengine.VerbSettleUnanswered, ID: question.ID})
		}},
		{"MarkHeldIsServedToAProgram", false, func(t *testing.T, r *rig) {
			r.start()
			holder := r.client(programClaim(autonomyProgram), nil, creelfake.NewClock(epoch))
			mustCall(t, holder, creelengine.Request{Verb: creelengine.VerbRead})
			asker := r.client(programClaim(batten), nil, creelfake.NewClock(epoch))
			question := mustCall(t, asker, creelengine.Request{
				Verb: creelengine.VerbPost, Receiver: autonomyProgram, Text: "which schema?", ExpectReply: true, Fallback: orch,
			})
			mustCall(t, holder, creelengine.Request{Verb: creelengine.VerbMarkHeld, IDs: []int64{question.ID, 999}})
		}},
		{"MachineVerbsAreServedToTheBridgeProgramAndEveryRefusalMatchesIsDaemonRefusal", false, func(t *testing.T, r *rig) {
			r.start()
			relay := r.client(programClaim("ly:SLACK"), nil, creelfake.NewClock(epoch))
			if resp := mustCall(t, relay, creelengine.Request{Verb: creelengine.VerbMachineTake}); len(resp.MachineOutbound) != 0 {
				t.Errorf("take answered %+v; want nothing pending", resp.MachineOutbound)
			}
			for _, req := range []creelengine.Request{
				{Verb: creelengine.VerbMachineReport, ID: 9, Reason: "peer-unapproved"},
				{Verb: creelengine.VerbMachineSettle, ID: 9, Delivered: true, SlackTS: "1.1"},
				{Verb: creelengine.VerbMachineSettle, ID: 9, Reason: "channel_not_found"},
			} {
				_, err := relay.Call(req, 0, nil)
				if !creelengine.IsDaemonRefusal(err) || !strings.Contains(err.Error(), "#9") {
					t.Errorf("%s of an unknown id: %v; want a daemon refusal naming #9", req.Verb, err)
				}
			}
			other := r.client(programClaim(batten), nil, creelfake.NewClock(epoch))
			_, err := other.Call(creelengine.Request{Verb: creelengine.VerbMachineTake}, 0, nil)
			if !creelengine.IsDaemonRefusal(err) || !strings.Contains(err.Error(), "lym creel post") {
				t.Errorf("take by another program: %v; want a daemon refusal naming lym creel post", err)
			}
			lostGeom := r.geom
			lostGeom.SocketPath += ".none"
			lost := creelengine.NewClient(lostGeom, programClaim("ly:SLACK"), nil, creelfake.NewClock(epoch))
			if _, err := lost.Call(creelengine.Request{Verb: creelengine.VerbMachineTake}, 0, nil); err == nil || creelengine.IsDaemonRefusal(err) {
				t.Errorf("take with no daemon: %v; want a lost-connection error that is no daemon refusal", err)
			}
		}},
		{"NonWaitingCallToAListenerThatNeverAnswersTimesOut", false, func(t *testing.T, r *rig) {
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: r.geom.SocketPath, Net: "unix"})
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			var held []net.Conn
			var heldMu sync.Mutex
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					heldMu.Lock()
					held = append(held, conn)
					heldMu.Unlock()
				}
			}()
			t.Cleanup(func() {
				_ = listener.Close()
				heldMu.Lock()
				defer heldMu.Unlock()
				for _, conn := range held {
					_ = conn.Close()
				}
			})
			clientClock := creelfake.NewClock(epoch)
			calling := callAsync(r.client(externalClaim(), nil, clientClock), creelengine.Request{Verb: creelengine.VerbLog}, 5*time.Second)
			clientClock.AwaitWaits(1)
			clientClock.Advance(5 * time.Second)
			if got := result(t, calling); !errors.Is(got.err, creelengine.ErrWaitTimeout) {
				t.Errorf("non-waiting call = %+v, %v; want ErrWaitTimeout at the timeout", got.resp, got.err)
			}
		}},
		{"APeerInsideTheAreaOfAnotherHubIsRefusedEveryVerbButDeliverAndConfirmAndNothingIsJournaled", false, linuxOnly(func(t *testing.T, r *rig) {
			// Only Linux tells the daemon the peer's process.
			r.otherArea = func(int) (bool, error) { return true, nil }
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			for _, req := range []creelengine.Request{
				{Verb: creelengine.VerbLog},
				{Verb: creelengine.VerbInbox},
				{Verb: creelengine.VerbPost, Receiver: beta, Text: "refused"},
			} {
				got := result(t, callAsync(c, req, 0))
				if got.err == nil || !strings.Contains(got.err.Error(), "inside the area of another hub") {
					t.Errorf("Call(%s) = %+v, %v; want a refusal naming the area of another hub", req.Verb, got.resp, got.err)
				}
			}
			if text := journalText(t, r.geom); strings.Contains(text, `"event":"posted"`) {
				t.Errorf("the journal holds %q; want no post from a refused peer", text)
			}
		})},
		{"APeerWhoseProcessCannotBeReadIsRefused", false, linuxOnly(func(t *testing.T, r *rig) {
			// Only Linux tells the daemon the peer's process.
			r.otherArea = func(int) (bool, error) { return false, errors.New("no such process") }
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			got := result(t, callAsync(c, creelengine.Request{Verb: creelengine.VerbLog}, 0))
			if got.err == nil || !strings.Contains(got.err.Error(), "cannot be read") || !strings.Contains(got.err.Error(), "no such process") {
				t.Errorf("Call(log) = %+v, %v; want a refusal that the process cannot be read, with the cause", got.resp, got.err)
			}
		})},
		{"APeerInsideTheAreaOfAnotherHubStillGetsItsOwnAnswerToDeliverAndConfirm", false, func(t *testing.T, r *rig) {
			r.otherArea = func(int) (bool, error) { return true, nil }
			r.start()
			for _, verb := range []string{creelengine.VerbDeliver, creelengine.VerbConfirm} {
				line, err := json.Marshal(creelengine.Request{Verb: verb, Mail: &creelengine.HubMail{SendingID: 1, Sender: "lyt:orch", Receiver: beta, Posted: epoch, Body: "hi"}})
				if err != nil {
					t.Fatalf("marshal the %s: %v", verb, err)
				}
				resp := r.rawExchange(string(line))
				if resp.OK || !strings.Contains(resp.Error, "serves no other hub") || strings.Contains(resp.Error, "inside the area") {
					t.Errorf("%s from a peer inside another hub's area answered %+v; want the answer of a daemon with no hub directory", verb, resp)
				}
			}
		}},
		{"ABrokerVerbReachesTheBrokerWithItsBytesAndPeerAndItsAnswerReturns", false, linuxOnly(func(t *testing.T, r *rig) {
			broker := &recordingBroker{}
			r.broker = broker
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			resp := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbBrokerList, Broker: json.RawMessage(`{"scope":"mine"}`)})
			if string(resp.Broker) != `{"answered":true}` {
				t.Errorf("broker-list answered %q; want the broker's bytes", resp.Broker)
			}
			if resp.Sender != "" {
				t.Errorf("broker-list answered sender %q; want none", resp.Sender)
			}
			broker.mu.Lock()
			defer broker.mu.Unlock()
			if broker.calls != 1 || broker.verb != creelengine.VerbBrokerList || string(broker.request) != `{"scope":"mine"}` {
				t.Errorf("broker got %d calls, verb %q, request %q; want one broker-list with its bytes unchanged", broker.calls, broker.verb, broker.request)
			}
			if broker.peer.PID != os.Getpid() || broker.peer.GOOS != runtime.GOOS || broker.gone || broker.goneErr != nil {
				t.Errorf("broker peer = %+v, gone %v, %v; want this process, the host platform and a live peer", broker.peer, broker.gone, broker.goneErr)
			}
		})},
		{"ABrokerVerbFromAPeerInsideTheAreaOfAnotherHubIsRefusedBeforeTheBroker", false, linuxOnly(func(t *testing.T, r *rig) {
			broker := &recordingBroker{}
			r.broker = broker
			r.otherArea = func(int) (bool, error) { return true, nil }
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			got := result(t, callAsync(c, creelengine.Request{Verb: creelengine.VerbBrokerList}, 0))
			if got.err == nil || !strings.Contains(got.err.Error(), "inside the area of another hub") {
				t.Errorf("Call(broker-list) = %+v, %v; want a refusal naming the area of another hub", got.resp, got.err)
			}
			broker.mu.Lock()
			defer broker.mu.Unlock()
			if broker.calls != 0 {
				t.Errorf("the broker was called %d times; want none", broker.calls)
			}
		})},
		{"ABrokerVerbIsServedWhileTheDeliveryCannotListStrandsAndCarriesTheProgramClaim", false, linuxOnly(func(t *testing.T, r *rig) {
			broker := &recordingBroker{}
			r.broker = broker
			r.del.SetStrandsError(errors.New("reed.json is unreadable"))
			r.start()
			c := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			mustCall(t, c, creelengine.Request{Verb: creelengine.VerbBrokerList})
			broker.mu.Lock()
			defer broker.mu.Unlock()
			if broker.calls != 1 || broker.peer.Program != "ly:BATTEN" {
				t.Errorf("broker got %d calls with program %q; want one call carrying ly:BATTEN", broker.calls, broker.peer.Program)
			}
		})},
	}
	for _, tt := range tests {
		if tt.run == nil {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, newRig(t, tt.asStrand))
		})
	}
}

// serveEachRequest listens on socketPath and reads one request line from each connection, counting it.
// It then hands the connection to answer, which closes it afterwards.
// The listener ends at cleanup.
func serveEachRequest(t *testing.T, socketPath string, answer func(conn net.Conn)) *atomic.Int64 {
	t.Helper()
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen on %s: %v", socketPath, err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var requests atomic.Int64
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				if _, err := bufio.NewReader(conn).ReadBytes('\n'); err != nil {
					return
				}
				requests.Add(1)
				answer(conn)
			}()
		}
	}()
	return &requests
}

// unknownVerbListener answers every request line on socketPath with refusal, for the hub at hubPath.
// It refuses the way a daemon on an older binary refuses a verb it does not know, and counts the requests it read.
func unknownVerbListener(t *testing.T, socketPath, hubPath, refusal string) *atomic.Int64 {
	t.Helper()
	return serveEachRequest(t, socketPath, func(conn net.Conn) {
		line, err := json.Marshal(creelengine.Response{OK: false, Error: refusal, HubPath: hubPath})
		if err != nil {
			t.Errorf("encode the refusal: %v", err)
			return
		}
		_, _ = conn.Write(append(line, '\n'))
	})
}

const (
	oldInject =`{"event":"posted","at":"2026-10-01T11:00:00Z","id":1,"from":"ly:BATTEN","to":"ly:alpha:driver","kind":"inject","body":"/clear","ttl_s":600}`
)

func TestDaemon_Lifecycle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		run  func(t *testing.T, r *rig)
	}{
		{"TwoDaemonsStartedAtOnceOneServesAndTheOtherReturnsErrDaemonRunning", func(t *testing.T, r *rig) {
			results := make(chan error, 2)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			for range 2 {
				go func() { results <- creelengine.Run(ctx, r.options(nil)) }()
			}
			select {
			case err := <-results:
				if !errors.Is(err, creelengine.ErrDaemonRunning) {
					t.Fatalf("the first daemon to end returned %v; want ErrDaemonRunning", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("neither daemon ended")
			}
			<-r.serving
			mustCall(t, r.client(externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbLog})
			if got := r.started.Load(); got != 1 {
				t.Errorf("%d daemons listened; want one", got)
			}
			cancel()
			if err := <-results; err != nil {
				t.Errorf("the serving daemon returned %v on cancel", err)
			}
		}},
		{"StartRecordsTheHubOnceAfterTheLockAndADaemonThatLostTheLockRecordsNothing", func(t *testing.T, r *rig) {
			r.hubs = creelfake.NewHubs()
			r.start()
			if got := r.hubs.Records(); got != 1 {
				t.Errorf("records after the start = %d; want 1", got)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := creelengine.Run(ctx, r.options(nil)); !errors.Is(err, creelengine.ErrDaemonRunning) {
				t.Errorf("a second Run = %v; want ErrDaemonRunning", err)
			}
			if got := r.hubs.Records(); got != 1 {
				t.Errorf("records after a daemon lost the lock = %d; want still 1", got)
			}
		}},
		{"AFailedRecordStillServesAndTheNextVerbRecordsAgainWhileASuccessfulOneWaitsOutTheInterval", func(t *testing.T, r *rig) {
			r.hubs = creelfake.NewHubs()
			r.hubs.SetRecordError(errors.New("disk full"))
			r.start()
			c := r.client(externalClaim(), nil, creelfake.NewClock(epoch))
			verb := creelengine.Request{Verb: creelengine.VerbLog}
			steps := []struct {
				name    string
				before  func()
				records int
			}{
				{"AVerbAfterAFailedRecordRecordsAgainWithTheClockUnmoved", func() {}, 2},
				{"TheRecordThatSucceedsIsMadeAtTheNextVerbToo", func() { r.hubs.SetRecordError(nil) }, 3},
				{"AVerbInsideTheIntervalRecordsNothing", func() {}, 3},
				{"AVerbJustShortOfTheIntervalRecordsNothing", func() { r.clock.Advance(59 * time.Second) }, 3},
				{"AVerbPastTheIntervalRecords", func() { r.clock.Advance(2 * time.Second) }, 4},
			}
			if got := r.hubs.Records(); got != 1 {
				t.Fatalf("records after the start = %d; want 1, the failed one", got)
			}
			for _, step := range steps {
				step.before()
				mustCall(t, c, verb)
				if got := r.hubs.Records(); got != step.records {
					t.Errorf("%s: records = %d; want %d", step.name, got, step.records)
				}
			}
		}},
		{"TwoConcurrentFirstCallsEndWithOneDaemonAndBothAnswered", func(t *testing.T, r *rig) {
			var wg sync.WaitGroup
			errs := make([]error, 2)
			for i := range errs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					c := r.client(externalClaim(), r.spawn, creelfake.NewClock(epoch))
					_, errs[i] = c.Call(creelengine.Request{Verb: creelengine.VerbLog}, 0, nil)
				}()
			}
			wg.Wait()
			if errs[0] != nil || errs[1] != nil {
				t.Fatalf("calls returned %v and %v; want both answered", errs[0], errs[1])
			}
			if got := r.started.Load(); got != 1 {
				t.Errorf("%d daemons listened; want one", got)
			}
		}},
		{"ClientWithNoListenerSpawnsOnceAndGivesUpNamingTheSocketAndQuotingTheDaemonLog", func(t *testing.T, _ *rig) {
			const header4242 = "creel daemon start pid=4242 at=2026-10-01T12:00:00Z"
			logTests := []struct {
				name    string
				content string
				// absent leaves the file uncreated.
				absent bool
				mode   os.FileMode
				// lostRace has the spawn fire a lost-race exit at once.
				lostRace bool
				// modeDenies marks a row that needs the file mode to deny access; Windows does not generate it, and root skips it.
				modeDenies bool
				want       []string
				notWant    []string
			}{
				{
					name: "OwnLinesAndAPanicLineAfterItsHeaderAreQuoted",
					content: "creel daemon start pid=77 at=2026-10-01T11:00:00Z\npid=77 seventy-seven warning\nstray before the header\n" +
						header4242 + "\npid=4242 own warning\npanic: boom\n",
					mode:    0o644,
					want:    []string{"pid=4242 own warning", "panic: boom", header4242},
					notWant: []string{"pid=77", "stray before the header", "creel daemon start pid=77"},
				},
				{
					name:    "AnotherHeaderAfterItQuotesOnlyTaggedLinesAndSaysSo",
					content: header4242 + "\npid=4242 own warning\nan unattributed line\ncreel daemon start pid=88 at=2026-10-01T12:01:00Z\npid=88 other\n",
					mode:    0o644,
					want:    []string{"pid=4242 own warning", "cannot attribute"},
					notWant: []string{"an unattributed line", "pid=88"},
				},
				{
					name:     "ALostRaceExitKeepsTheBackoffAndTheSameError",
					content:  header4242 + "\npid=4242 own warning\n",
					mode:     0o644,
					lostRace: true,
					want:     []string{"pid=4242 own warning", header4242},
				},
				{
					name:    "TaggedLinesWithNoHeaderSurviveATruncation",
					content: "pid=4242 late warning\n",
					mode:    0o644,
					want:    []string{"pid=4242 late warning"},
				},
				{
					name:    "OnlyAnotherPidsLinesSayNoLineFromThatStart",
					content: "creel daemon start pid=77 at=2026-10-01T11:00:00Z\npid=77 seventy-seven warning\n",
					mode:    0o644,
					want:    []string{"holds no line from that start"},
					notWant: []string{"seventy-seven"},
				},
				{
					name:       "ALogThatCannotBeAppendedToCouldNotBeOpened",
					content:    "pid=4242 hidden\n",
					mode:       0o444,
					modeDenies: true,
					want:       []string{"could not be opened"},
					notWant:    []string{"hidden"},
				},
				{
					name:       "ALogThatCannotBeReadCouldNotBeOpened",
					content:    "pid=4242 hidden\n",
					mode:       0o200,
					modeDenies: true,
					want:       []string{"could not be opened"},
					notWant:    []string{"hidden"},
				},
				{
					name:   "AnAbsentLogCouldNotBeOpened",
					absent: true,
					want:   []string{"could not be opened"},
				},
			}
			for _, tt := range logTests {
				if tt.modeDenies && runtime.GOOS == "windows" {
					continue
				}
				t.Run(tt.name, func(t *testing.T) {
					t.Parallel()
					if tt.modeDenies && os.Geteuid() == 0 {
						t.Skip("the file mode denies nothing to root")
					}
					r := newRig(t, false)
					if !tt.absent {
						if err := os.MkdirAll(r.geom.StateDir, 0o755); err != nil {
							t.Fatalf("mkdir: %v", err)
						}
						if err := os.WriteFile(r.geom.DaemonLogPath, []byte(tt.content), 0o644); err != nil {
							t.Fatalf("write the daemon log: %v", err)
						}
						if err := os.Chmod(r.geom.DaemonLogPath, tt.mode); err != nil {
							t.Fatalf("chmod the daemon log: %v", err)
						}
					}
					clock := creelfake.NewClock(epoch)
					done := make(chan struct{})
					go clock.AutoAdvance(done)
					defer close(done)
					var spawns int
					c := creelengine.NewClient(r.geom, externalClaim(), func() (creelengine.Spawn, error) {
						spawns++
						spawned := creelengine.Spawn{PID: 4242}
						if tt.lostRace {
							exited := make(chan creelengine.SpawnExit, 1)
							exited <- creelengine.SpawnExit{LostRace: true}
							spawned.Exited = exited
						}
						return spawned, nil
					}, clock)
					_, err := c.Call(creelengine.Request{Verb: creelengine.VerbLog}, 0, nil)
					if err == nil || !strings.Contains(err.Error(), r.geom.SocketPath) || !strings.Contains(err.Error(), r.geom.DaemonLogPath) {
						t.Fatalf("Call = %v; want an error naming the socket and the daemon log", err)
					}
					for _, want := range tt.want {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("Call error = %q; want it to contain %q", err, want)
						}
					}
					for _, notWant := range tt.notWant {
						if strings.Contains(err.Error(), notWant) {
							t.Errorf("Call error = %q; want it to omit %q", err, notWant)
						}
					}
					if spawns != 1 {
						t.Errorf("spawn called %d times; want once", spawns)
					}
					if waits := clock.Waits(); len(waits) != creelengine.ConnectAttempts-1 || waits[0] != time.Second {
						t.Errorf("sleeps = %v; want %d, from one second", waits, creelengine.ConnectAttempts-1)
					}
				})
			}
		}},
		{"ClientWhoseSpawnedDaemonExitsAtOnceReturnsTheLogErrorWithoutTheBackoff", func(t *testing.T, r *rig) {
			exited := make(chan creelengine.SpawnExit, 1)
			exited <- creelengine.SpawnExit{}
			clock := creelfake.NewClock(epoch)
			c := creelengine.NewClient(r.geom, externalClaim(), func() (creelengine.Spawn, error) {
				return creelengine.Spawn{PID: 4242, Exited: exited}, nil
			}, clock)
			got := result(t, callAsync(c, creelengine.Request{Verb: creelengine.VerbLog}, 0))
			if got.err == nil || !strings.Contains(got.err.Error(), r.geom.SocketPath) || !strings.Contains(got.err.Error(), r.geom.DaemonLogPath) {
				t.Errorf("Call = %v; want an error naming the socket and the daemon log", got.err)
			}
			if !clock.Now().Equal(epoch) {
				t.Errorf("the client clock reads %v; want it never advanced from %v", clock.Now(), epoch)
			}
		}},
		{"ClientWhoseSpawnedDaemonExitsMidWaitConnectsOnceMoreToADaemonThatServes", func(t *testing.T, r *rig) {
			exited := make(chan creelengine.SpawnExit, 1)
			clock := creelfake.NewClock(epoch)
			c := creelengine.NewClient(r.geom, externalClaim(), func() (creelengine.Spawn, error) {
				return creelengine.Spawn{PID: 4242, Exited: exited}, nil
			}, clock)
			waiting := callAsync(c, creelengine.Request{Verb: creelengine.VerbLog}, 0)
			clock.AwaitWaits(1)
			r.start()
			exited <- creelengine.SpawnExit{}
			if got := result(t, waiting); got.err != nil {
				t.Errorf("Call = %v; want it to connect to the daemon that serves once the spawn exited", got.err)
			}
		}},
		{"ClientWhoseSpawnLostTheStartRaceKeepsTheBackoffAndConnects", func(t *testing.T, r *rig) {
			exited := make(chan creelengine.SpawnExit, 1)
			exited <- creelengine.SpawnExit{LostRace: true}
			clock := creelfake.NewClock(epoch)
			c := creelengine.NewClient(r.geom, externalClaim(), func() (creelengine.Spawn, error) {
				return creelengine.Spawn{PID: 4242, Exited: exited}, nil
			}, clock)
			waiting := callAsync(c, creelengine.Request{Verb: creelengine.VerbLog}, 0)
			clock.AwaitWaits(1)
			select {
			case got := <-waiting:
				t.Fatalf("Call returned %+v, %v before the backoff passed; want it to keep waiting after a lost race", got.resp, got.err)
			default:
			}
			r.start()
			clock.Advance(time.Second)
			if got := result(t, waiting); got.err != nil {
				t.Errorf("Call = %v; want it to connect after the backoff", got.err)
			}
		}},
		{"WaitingCallThatReconnectsWaitsOnlyOnItsOwnSpawnsSignal", func(t *testing.T, r *rig) {
			r.del.SetIdle(alpha, false)
			firstExited := make(chan creelengine.SpawnExit, 1)
			secondExited := make(chan creelengine.SpawnExit, 1)
			var stopFirst func()
			var spawns atomic.Int32
			clientClock := creelfake.NewClock(epoch)
			c := creelengine.NewClient(r.geom, externalClaim(), func() (creelengine.Spawn, error) {
				if spawns.Add(1) > 1 {
					return creelengine.Spawn{PID: 4243, Exited: secondExited}, nil
				}
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- creelengine.Run(ctx, r.options(nil)) }()
				stopFirst = sync.OnceFunc(func() {
					cancel()
					<-done
				})
				t.Cleanup(stopFirst)
				<-r.serving
				return creelengine.Spawn{PID: 4242, Exited: firstExited}, nil
			}, clientClock)
			waiting := callAsync(c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", Wait: true}, 0)
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			stopFirst()
			firstExited <- creelengine.SpawnExit{}
			clientClock.AwaitWaits(1)
			clientClock.Advance(time.Second)
			clientClock.AwaitWaits(2)
			select {
			case got := <-waiting:
				t.Fatalf("Call returned %+v, %v on the first spawn's exit; want it to wait on its own spawn's signal", got.resp, got.err)
			default:
			}
			r.del.SetIdle(alpha, true)
			r.start()
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			clientClock.Advance(time.Second)
			if got := result(t, waiting); got.err != nil || got.resp.Outcome != creelengine.OutcomeInjected {
				t.Errorf("inject --wait = %+v, %v; want injected", got.resp, got.err)
			}
		}},
		{"BrokerCallRetriesAbsentOrOldDaemonUnderItsCapAndFailsAtOnceOnAnythingElse", func(t *testing.T, r *rig) {
				const brokerCap = 15 * time.Second
				wantWaits := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
				body := json.RawMessage(`{"spec":1}`)
				brokerCall := func() ([]time.Duration, error) {
					clock := creelfake.NewClock(epoch)
					done := make(chan struct{})
					go clock.AutoAdvance(done)
					defer close(done)
					_, err := r.client(externalClaim(), nil, clock).Broker(creelengine.VerbBrokerStart, body, brokerCap)
					return clock.Waits(), err
				}
				t.Run("NoDaemonRetriesToTheCapNamingTheDobbyAndTheHostShellStart", func(t *testing.T) {
					waits, err := brokerCall()
					if !errors.Is(err, creelengine.ErrBrokerUnreachable) || !strings.Contains(err.Error(), "dobby") || !strings.Contains(err.Error(), "lym creel inbox") {
						t.Errorf("Broker = %v; want ErrBrokerUnreachable naming the dobby and lym creel inbox", err)
					}
					if !slices.Equal(waits, wantWaits) {
						t.Errorf("sleeps = %v; want %v", waits, wantWaits)
					}
				})
				t.Run("AnOldDaemonRetriesToTheCapNamingTheOlderBinaryAndTheDobbyRestart", func(t *testing.T) {
					requests := unknownVerbListener(t, r.geom.SocketPath, r.geom.HubPath, `creel: unknown verb "broker-start"`)
					waits, err := brokerCall()
					if !errors.Is(err, creelengine.ErrBrokerUnreachable) || !strings.Contains(err.Error(), "older lym binary") || !strings.Contains(err.Error(), "dobby") {
						t.Errorf("Broker = %v; want ErrBrokerUnreachable naming the older binary and the dobby's restart", err)
					}
					if !slices.Equal(waits, wantWaits) {
						t.Errorf("sleeps = %v; want %v", waits, wantWaits)
					}
					if got, want := requests.Load(), int64(len(wantWaits)+1); got != want {
						t.Errorf("the daemon read %d requests; want %d, one per try", got, want)
					}
				})
				t.Run("AnyOtherRefusalFailsAtOnceAfterOneRequest", func(t *testing.T) {
					requests := unknownVerbListener(t, r.geom.SocketPath, r.geom.HubPath, "creel: the hub's shuttle.tenting is off")
					waits, err := brokerCall()
					if !errors.Is(err, creelengine.ErrDaemonRefusal) || errors.Is(err, creelengine.ErrBrokerUnreachable) {
						t.Errorf("Broker = %v; want a plain daemon refusal", err)
					}
					if len(waits) != 0 || requests.Load() != 1 {
						t.Errorf("sleeps = %v after %d requests; want none after one", waits, requests.Load())
					}
				})
				t.Run("ADropAfterTheWriteFailsAtOnceNamingThePossiblyServedRequest", func(t *testing.T) {
					requests := serveEachRequest(t, r.geom.SocketPath, func(net.Conn) {})
					waits, err := brokerCall()
					if err == nil || errors.Is(err, creelengine.ErrBrokerUnreachable) || !strings.Contains(err.Error(), "may have served") || !strings.Contains(err.Error(), "lym shuttle join") {
						t.Errorf("Broker = %v; want a failure naming the possibly served request and lym shuttle join", err)
					}
					if len(waits) != 0 || requests.Load() != 1 {
						t.Errorf("sleeps = %v after %d requests; want none after one", waits, requests.Load())
					}
				})
			}},
			{"StaleSocketFileIsRemovedAndRebound", func(t *testing.T, r *rig) {
			stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: r.geom.SocketPath, Net: "unix"})
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			stale.SetUnlinkOnClose(false)
			_ = stale.Close()
			if _, err := os.Lstat(r.geom.SocketPath); err != nil {
				t.Fatalf("the stale socket file is missing: %v", err)
			}
			r.start()
			mustCall(t, r.client(externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbLog})
		}},
		{"JournalOfAKilledDaemonRebuildsTheQueuedInjectWithItsConsumedTTL", func(t *testing.T, r *rig) {
			r.writeJournal("2026-10-01", oldInject, `{"event":"aged","at":"2026-10-01T11:59:00Z","id":1,"consumed_s":540}`)
			r.del.SetIdle(alpha, false)
			r.start()
			c := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			waiting := callAsync(c, creelengine.Request{Verb: creelengine.VerbWaitInject, ID: 1}, 0)
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			r.clock.Advance(time.Second)
			r.clock.AwaitWaitsWhere(2, isProbeWait)
			r.clock.Advance(30 * time.Second)
			r.clock.AwaitWaitsWhere(3, isProbeWait)
			select {
			case got := <-waiting:
				t.Fatalf("the inject ended %+v, %v after 31 seconds; it had 60 left", got.resp, got.err)
			default:
			}
			r.clock.Advance(30 * time.Second)
			if got := result(t, waiting); got.err != nil || got.resp.Outcome != creelengine.OutcomeExpired {
				t.Errorf("wait-inject = %+v, %v; want expired once the consumed TTL ran out", got.resp, got.err)
			}
		}},
		{"OrchMailInTheJournalFoldsAndTheStartedDaemonReminds", func(t *testing.T, r *rig) {
			r.writeJournal("2026-10-01",
				`{"event":"posted","at":"2026-10-01T11:00:00Z","id":1,"from":"`+alpha+`","to":"`+orch+`","kind":"mail","body":"hello"}`)
			r.start()
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			want := []creelfake.Send{{Strand: orch, Text: "[creel] 1 unread: #1 from \"" + alpha + "\" — run lym creel read"}}
			if got := r.del.Sends(); !slices.Equal(got, want) {
				t.Errorf("typed %v; want the reminder of the stage 1 mail %v", got, want)
			}
		}},
		{"StartReconcilesAStaleFlagAndAMissingOne", func(t *testing.T, r *rig) {
			r.geom.FlagDir = filepath.Join(r.geom.StateDir, "flags")
			staleFlag := filepath.Join(r.geom.FlagDir, agentname.FileName(alpha))
			missingFlag := filepath.Join(r.geom.FlagDir, agentname.FileName(beta))
			if err := os.MkdirAll(r.geom.FlagDir, 0o755); err != nil {
				t.Fatalf("create the flag directory: %v", err)
			}
			if err := os.WriteFile(staleFlag, nil, 0o644); err != nil {
				t.Fatalf("write the stale flag: %v", err)
			}
			r.writeJournal("2026-10-01",
				`{"event":"posted","at":"2026-10-01T11:00:00Z","id":1,"from":"`+alpha+`","to":"`+beta+`","kind":"mail","body":"unread"}`)
			r.start()
			if _, err := os.Stat(missingFlag); err != nil {
				t.Errorf("beta's flag after the start: %v; want it standing for the unread mail", err)
			}
			if _, err := os.Stat(staleFlag); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("alpha's flag after the start: %v; want the stale one removed", err)
			}
		}},
		{"SendingWithoutAnOutcomeIsUnconfirmedAndNeverTypedAgain", func(t *testing.T, r *rig) {
			r.writeJournal("2026-10-01", oldInject, `{"event":"sending","at":"2026-10-01T11:59:00Z","id":1}`)
			r.start()
			c := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			resp := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbWaitInject, ID: 1})
			if resp.Outcome != creelengine.OutcomeUnconfirmed {
				t.Errorf("wait-inject = %v; want unconfirmed", resp.Outcome)
			}
			r.clock.Advance(time.Hour)
			if sends := r.del.Sends(); len(sends) != 0 {
				t.Errorf("typed %v after a restart over a send with no outcome", sends)
			}
		}},
		{"HookWaitReconnectsAcrossARestartAndAPostToTheNewDaemonRingsIt", func(t *testing.T, r *rig) {
			hook := creelfake.HookStrand(alpha)
			hook.PanePID = os.Getpid()
			r.del.SetStrands(hook, creelfake.LiveStrand(beta))
			// A running turn keeps the ring back while the waiters register with mail standing.
			r.del.SetTurn(alpha, true, time.Time{})
			first := r.start()
			mustCall(t, r.client(externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "one"})
			// Two waiters of one strand: whichever registers second supersedes the other,
			// so the superseded answer proves the survivor is registered with the first daemon before it stops.
			// The waiters spawn nothing,
			// so a waiter that connected late would fail instead of starting a daemon that takes the hub from the restart.
			clientClock := creelfake.NewClock(epoch)
			hookWait := func() <-chan callResult {
				return callAsync(r.client(strandClaim(alpha), nil, clientClock), creelengine.Request{Verb: creelengine.VerbHookWait, Wait: true}, 0)
			}
			one, other := hookWait(), hookWait()
			var superseded callResult
			var waiting <-chan callResult
			select {
			case superseded = <-one:
				waiting = other
			case superseded = <-other:
				waiting = one
			case <-time.After(10 * time.Second):
				t.Fatal("neither hook-wait was superseded")
			}
			if superseded.err != nil || superseded.resp.Outcome != creelengine.OutcomeSuperseded {
				t.Fatalf("the first hook-wait to end = %+v, %v; want superseded by the second", superseded.resp, superseded.err)
			}
			if err := first.stop(); err != nil {
				t.Fatalf("stop: %v", err)
			}
			clientClock.AwaitWaits(1)
			r.start()
			clientClock.Advance(time.Second)
			r.del.SetTurn(alpha, false, time.Time{})
			mustCall(t, r.client(externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "two"})
			if got := result(t, waiting); got.err != nil || got.resp.Outcome != creelengine.OutcomeRing {
				t.Errorf("hook-wait across a restart = %+v, %v; want the ring a post to the new daemon caused", got.resp, got.err)
			}
		}},
		{"WaiterReconnectsAcrossARestartAndReceivesTheInjectedOutcome", func(t *testing.T, r *rig) {
			r.del.SetIdle(alpha, false)
			first := r.start()
			clientClock := creelfake.NewClock(epoch)
			waiting := callAsync(r.client(externalClaim(), r.spawn, clientClock), creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear", Wait: true}, 0)
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			if err := first.stop(); err != nil {
				t.Fatalf("stop: %v", err)
			}
			clientClock.AwaitWaits(1)
			r.del.SetIdle(alpha, true)
			r.start()
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			clientClock.Advance(time.Second)
			if got := result(t, waiting); got.err != nil || got.resp.Outcome != creelengine.OutcomeInjected {
				t.Errorf("inject --wait across a restart = %+v, %v; want injected, which happened while it was away", got.resp, got.err)
			}
		}},
		{"WaiterReconnectsAcrossARestartAndReceivesAMessageReturnedUndelivered", func(t *testing.T, r *rig) {
			// Alpha is busy, so the EXTERNAL mail is not carried into its pane and marked read before alpha goes.
			r.del.SetIdle(alpha, false)
			first := r.start()
			clientClock := creelfake.NewClock(epoch)
			waiting := callAsync(r.client(externalClaim(), r.spawn, clientClock), creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "anyone?", Wait: true}, 0)
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			if err := first.stop(); err != nil {
				t.Fatalf("stop: %v", err)
			}
			clientClock.AwaitWaits(1)
			r.del.SetStrands(creelfake.LiveStrand(beta))
			r.start()
			r.sweepStep()
			r.sweepLast()
			clientClock.Advance(time.Second)
			if got := result(t, waiting); got.err != nil || got.resp.Outcome != creelengine.OutcomeReturned {
				t.Errorf("post --wait-reply across a restart = %+v, %v; want returned undelivered, which happened while it was away", got.resp, got.err)
			}
		}},
		{"ReplyJournaledWhileTheWaiterWasAwayReachesItAtOnceAndIsJournaledDelivered", func(t *testing.T, r *rig) {
			first := r.start()
			program := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			mustCall(t, program, creelengine.Request{Verb: creelengine.VerbRead})
			clientClock := creelfake.NewClock(epoch)
			waiting := callAsync(r.client(externalClaim(), r.spawn, clientClock), creelengine.Request{Verb: creelengine.VerbPost, Receiver: "ly:BATTEN", Text: "question", Wait: true}, 0)
			mail := mustCall(t, program, creelengine.Request{Verb: creelengine.VerbRead, Wait: true})
			if len(mail.Messages) != 1 {
				t.Fatalf("the program read %d messages; want the question", len(mail.Messages))
			}
			if err := first.stop(); err != nil {
				t.Fatalf("stop: %v", err)
			}
			clientClock.AwaitWaits(1)
			r.start()
			reply := mustCall(t, program, creelengine.Request{Verb: creelengine.VerbReply, ID: mail.Messages[0].ID, Text: "answer"})
			clientClock.Advance(time.Second)
			got := result(t, waiting)
			if got.err != nil || got.resp.Outcome != creelengine.OutcomeReply || got.resp.Message == nil || got.resp.Message.Body != "answer" {
				t.Fatalf("post --wait-reply after the restart = %+v, %v; want the reply at once", got.resp, got.err)
			}
			events := mustCall(t, program, creelengine.Request{Verb: creelengine.VerbLog, ID: reply.ID}).Log
			var names []string
			for _, entry := range events {
				names = append(names, entry.Event)
			}
			if !slices.Equal(names, []string{"posted", "undelivered", "delivered"}) {
				t.Errorf("events of the reply = %v; want posted, undelivered, delivered", names)
			}
		}},
		{"WaiterWhoseDaemonNeverReturnsGivesUpNamingTheSocket", func(t *testing.T, r *rig) {
			first := r.start()
			clientClock := creelfake.NewClock(epoch)
			var spawns atomic.Int32
			waiting := callAsync(r.client(externalClaim(), func() error { spawns.Add(1); return nil }, clientClock), creelengine.Request{Verb: creelengine.VerbPost, Receiver: alpha, Text: "anyone?", Wait: true}, 0)
			r.clock.AwaitWaitsWhere(1, isProbeWait)
			if err := first.stop(); err != nil {
				t.Fatalf("stop: %v", err)
			}
			done := make(chan struct{})
			go clientClock.AutoAdvance(done)
			defer close(done)
			got := result(t, waiting)
			if got.err == nil || !strings.Contains(got.err.Error(), r.geom.SocketPath) || !strings.Contains(got.err.Error(), "gave up after") {
				t.Errorf("Call = %v; want it to give up naming the socket", got.err)
			}
			if spawns.Load() == 0 {
				t.Error("the client never tried to start the daemon")
			}
		}},
		{"DayChangeRunsRetentionFromThePoll", func(t *testing.T, r *rig) {
			r.writeJournal("2026-09-21", `{"event":"posted","at":"2026-09-21T12:00:00Z","id":1,"from":"ly:alpha:driver","to":"ly:BATTEN","body":"old mail"}`)
			r.start()
			r.pollClock.AwaitWaits(1)
			r.clock.Advance(25 * time.Hour)
			r.pollClock.Advance(time.Second)
			r.pollClock.AwaitWaits(2)
			entries, err := os.ReadDir(r.geom.JournalDir)
			if err != nil {
				t.Fatalf("read the journal directory: %v", err)
			}
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if !slices.Equal(names, []string{"2026-10-02.jsonl"}) {
				t.Fatalf("journal files = %v; want only the new day's", names)
			}
			if text := journalText(t, r.geom); !strings.Contains(text, `"event":"carried"`) || !strings.Contains(text, "old mail") {
				t.Errorf("the new day file lacks the carried unread message: %q", text)
			}
			var carried int
			for _, entry := range mustCall(t, r.client(externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbLog, ID: 1}).Log {
				if entry.Event == "carried" && entry.Kind == "mail" {
					carried++
				}
			}
			if carried != 1 {
				t.Errorf("log --id 1 lists %d carried mail entries after the poll; want 1", carried)
			}
		}},
		{"ReplacedBinaryLetsTheInFlightSendFinishThenRunReturnsAndTheLockIsFree", func(t *testing.T, r *rig) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once, releaseOnce sync.Once
			r.del.SetSendFunc(func(string, string) error {
				once.Do(func() { close(entered) })
				<-release
				return nil
			})
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			daemon := r.start()
			c := r.client(programClaim("ly:BATTEN"), nil, creelfake.NewClock(epoch))
			injected := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbInject, Receiver: alpha, Text: "/clear"})
			<-entered
			r.replaced.Store(true)
			r.pollClock.Advance(time.Second)
			releaseOnce.Do(func() { close(release) })
			select {
			case err := <-daemon.done:
				daemon.err = err
				daemon.once.Do(func() {})
				if err != nil {
					t.Fatalf("Run returned %v; want nil on a replaced binary", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Run did not return after the binary was replaced")
			}
			held, acquired, err := lock.TryAcquireWriteLock(r.geom.LockPath)
			if err != nil || !acquired {
				t.Fatalf("the lock is not free after Run returned: %v, %v", acquired, err)
			}
			_ = held.Release()
			rebuilt, err := creelengine.OpenStore(r.geom, r.del, r.clock)
			if err != nil {
				t.Fatalf("OpenStore: %v", err)
			}
			defer func() { _ = rebuilt.Close() }()
			var events []string
			for _, entry := range rebuilt.Log(creelengine.LogFilter{ID: injected.ID}) {
				events = append(events, entry.Event)
			}
			if !slices.Equal(events, []string{"posted", "sending", "injected"}) {
				t.Errorf("events of the in-flight inject = %v; want its outcome journaled", events)
			}
		}},
		{"AHookWaitWhoseConfirmationIsLostAfterItsRingReachedTheHandlerIsNotResumed", func(t *testing.T, r *rig) {
			fake := listenRingingFake(t, r)
			fake.serve(func(conn net.Conn, reader *bufio.Reader) {
				_, _ = reader.ReadString('\n')
				_ = conn.Close()
			})
			clock := creelfake.NewClock(epoch)
			results := make(chan callResult, 1)
			go func() {
				resp, err := r.client(strandClaim(alpha), nil, clock).Call(creelengine.Request{Verb: creelengine.VerbHookWait, Wait: true, TakesMail: true}, 0, func(creelengine.Response) error { return nil })
				results <- callResult{resp, err}
			}()
			got := result(t, results)
			if got.err == nil || errors.Is(got.err, creelengine.ErrAckUnsent) {
				t.Errorf("Call error = %v; want the lost confirmation, which is not ErrAckUnsent", got.err)
			}
			if accepted := fake.accepted.Load(); accepted != 1 {
				t.Errorf("the fake accepted %d connections; want 1, the wait never resumed", accepted)
			}
		}},
		{"AHookWaitWhoseAckCannotBeSentReturnsErrAckUnsent", func(t *testing.T, r *rig) {
			fake := listenRingingFake(t, r)
			closed := make(chan struct{})
			fake.serve(func(conn net.Conn, _ *bufio.Reader) {
				_ = conn.Close()
				close(closed)
			})
			clock := creelfake.NewClock(epoch)
			results := make(chan callResult, 1)
			go func() {
				resp, err := r.client(strandClaim(alpha), nil, clock).Call(creelengine.Request{Verb: creelengine.VerbHookWait, Wait: true, TakesMail: true}, 0, func(creelengine.Response) error {
					<-closed
					return nil
				})
				results <- callResult{resp, err}
			}()
			got := result(t, results)
			if !errors.Is(got.err, creelengine.ErrAckUnsent) {
				t.Errorf("Call error = %v; want ErrAckUnsent", got.err)
			}
			if accepted := fake.accepted.Load(); accepted != 1 {
				t.Errorf("the fake accepted %d connections; want 1, the wait never resumed", accepted)
			}
		}},
		{"ADaemonOfANewPlacementWaitsForTheOldDaemonsLockThenListensOnTheNewSocketAlone", func(t *testing.T, r *rig) {
			old := r.start()
			newSocket := filepath.Join(filepath.Dir(r.geom.SocketPath), "new.sock")
			ready := make(chan struct{})
			runInBackground(t, r.optionsOn(newSocket, lockWaitBound, func() { close(ready) }))
			select {
			case <-ready:
				t.Fatal("the new daemon listened while the old one held the lock")
			default:
			}
			r.replaced.Store(true)
			r.pollClock.Advance(time.Second)
			if err := old.stop(); err != nil {
				t.Fatalf("the old daemon returned %v; want nil on a replaced binary", err)
			}
			select {
			case <-ready:
			case <-time.After(10 * time.Second):
				t.Fatal("the new daemon did not listen once the old one ended")
			}
			moved := r.geom
			moved.SocketPath = newSocket
			answer := mustCall(t, creelengine.NewClient(moved, externalClaim(), nil, creelfake.NewClock(epoch)), creelengine.Request{Verb: creelengine.VerbLog})
			if !answer.OK {
				t.Errorf("Call(log) on the new socket = %+v; want an answer", answer)
			}
			if conn, err := net.Dial("unix", r.geom.SocketPath); err == nil {
				_ = conn.Close()
				t.Errorf("a dial on the old socket %s connected; want it refused", r.geom.SocketPath)
			}
		}},
		{"ADaemonOfANewPlacementWithNoLockWaitReturnsErrDaemonRunningAtOnce", func(t *testing.T, r *rig) {
			r.start()
			second := runInBackground(t, r.optionsOn(filepath.Join(filepath.Dir(r.geom.SocketPath), "new.sock"), 0, nil))
			if err := second.ended(t); !errors.Is(err, creelengine.ErrDaemonRunning) {
				t.Errorf("Run = %v; want ErrDaemonRunning with no lock wait", err)
			}
		}},
		{"ADaemonAnsweringOnTheSocketItselfReturnsErrDaemonRunningWithoutWaitingForTheLock", func(t *testing.T, r *rig) {
			r.start()
			second := runInBackground(t, r.optionsOn(r.geom.SocketPath, lockWaitBound, nil))
			if err := second.ended(t); !errors.Is(err, creelengine.ErrDaemonRunning) {
				t.Errorf("Run = %v; want ErrDaemonRunning at once, since a daemon answers on its socket", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, newRig(t, false))
		})
	}
}

// ringingFake is a stand-in daemon on the rig's socket.
// It answers every request line with a pending line and a ring line of one message asking an acknowledgement.
type ringingFake struct {
	t        *testing.T
	r        *rig
	listener net.Listener
	accepted atomic.Int32
}

// listenRingingFake listens on the rig's socket path and closes the listener when the test ends.
func listenRingingFake(t *testing.T, r *rig) *ringingFake {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(r.geom.SocketPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	listener, err := net.Listen("unix", r.geom.SocketPath)
	if err != nil {
		t.Fatalf("listen on %s: %v", r.geom.SocketPath, err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return &ringingFake{t: t, r: r, listener: listener}
}

// serve answers each accepted connection with the pending and ring lines, then hands it to after, which closes it.
func (f *ringingFake) serve(after func(conn net.Conn, reader *bufio.Reader)) {
	go func() {
		for {
			conn, err := f.listener.Accept()
			if err != nil {
				return
			}
			f.accepted.Add(1)
			go func() {
				reader := bufio.NewReader(conn)
				if _, err := reader.ReadString('\n'); err != nil {
					_ = conn.Close()
					return
				}
				lines := []creelengine.Response{
					{OK: true, HubPath: f.r.geom.HubPath, Pending: true},
					{OK: true, HubPath: f.r.geom.HubPath, Outcome: creelengine.OutcomeRing, Messages: []creelengine.Message{{ID: 1, From: beta, Holder: alpha, Body: "mail"}}, AckRequired: true},
				}
				for _, line := range lines {
					data, _ := json.Marshal(line)
					if _, err := conn.Write(append(data, '\n')); err != nil {
						_ = conn.Close()
						return
					}
				}
				after(conn, reader)
			}()
		}
	}()
}

// linuxOnly returns run on Linux and nil elsewhere.
// A table loop that passes over a nil run generates no subtest for the row off Linux.
func linuxOnly(run func(*testing.T, *rig)) func(*testing.T, *rig) {
	if runtime.GOOS != "linux" {
		return nil
	}
	return run
}
