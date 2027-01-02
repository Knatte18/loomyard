// holder_test.go covers the socket holder over a manual clock, scripted sockets and dials,
// and the temp directories of two hubs.

package slackengine_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// eventsEnvelope returns an `events_api` envelope for a message in the channel.
func eventsEnvelope(id, channel, ts string) slackengine.Envelope {
	return slackengine.Envelope{Type: "events_api", EnvelopeID: id, Channel: channel, TS: ts}
}

// hintWriter stands in for the holder's hint writer, and can fail or block the writes for one hub.
type hintWriter struct {
	mu         sync.Mutex
	failures   map[string]error
	block      chan struct{}
	blockedHub string
}

// write writes name as a hint into the hub's inbox, or returns the error set for that hub.
// When the hub is blocked, write returns only after the block is released, with its hint in the inbox before that.
func (w *hintWriter) write(geom slackengine.Geometry, name string) error {
	w.mu.Lock()
	failure, block, blockedHub := w.failures[geom.HubPath], w.block, w.blockedHub
	w.mu.Unlock()
	if failure != nil {
		return failure
	}
	err := slackengine.WriteHint(geom, name)
	if block != nil && geom.HubPath == blockedHub {
		<-block
	}
	return err
}

// failFor makes the writes into the hub's inbox fail with err.
// A nil err makes them stand again.
func (w *hintWriter) failFor(geom slackengine.Geometry, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failures == nil {
		w.failures = map[string]error{}
	}
	w.failures[geom.HubPath] = err
}

// blockFor makes the writes into the hub's inbox return only once the returned release runs.
// The release also runs when the test ends.
func (w *hintWriter) blockFor(t *testing.T, geom slackengine.Geometry) (release func()) {
	t.Helper()
	block := make(chan struct{})
	w.mu.Lock()
	w.block, w.blockedHub = block, geom.HubPath
	w.mu.Unlock()
	var once sync.Once
	release = func() { once.Do(func() { close(block) }) }
	t.Cleanup(release)
	return release
}

// runningHolder is a holder running in a goroutine of the test.
type runningHolder struct {
	t      *testing.T
	cancel context.CancelFunc
	done   chan struct{}
}

// stop ends the holder and waits for it to stop.
func (r *runningHolder) stop() {
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(awaitTimeout):
		r.t.Errorf("the holder's Run did not return")
	}
}

// holderRig is two live hubs that share one socket lock, with their seams.
type holderRig struct {
	t       *testing.T
	a, b    slackengine.Geometry
	clock   *manualClock
	mailbox *fakeMailbox
	slack   *fakeSlack
	live    *fakeLive
}

// newHolderRig returns a rig whose hubs each hold one prime channel in their channel map: CA for hub a and CB for hub b.
func newHolderRig(t *testing.T) *holderRig {
	t.Helper()
	a, b := newGeometry(t), newGeometry(t)
	b.SocketLockPath = a.SocketLockPath
	r := &holderRig{
		t: t, a: a, b: b,
		clock:   newManualClock(),
		mailbox: &fakeMailbox{},
		slack:   newFakeSlack(),
		live:    &fakeLive{hubs: []slackengine.Geometry{a, b}},
	}
	r.mapPrimeChannel(a, "CA")
	r.mapPrimeChannel(b, "CB")
	return r
}

// mapPrimeChannel records an open prime channel with the id in the hub's channel map.
func (r *holderRig) mapPrimeChannel(geom slackengine.Geometry, id string) {
	r.t.Helper()
	err := slackengine.UpdateChannelMap(geom.ChannelMapPath, func(channelMap *slackengine.ChannelMap) error {
		channelMap.Channels["ly:orch"] = slackengine.ChannelEntry{ID: id, Name: "ly-neve-prime"}
		return nil
	})
	if err != nil {
		r.t.Fatalf("UpdateChannelMap = %v", err)
	}
}

// holder builds a holder for the hub over the dialer.
// A nil write keeps the holder's own hint writer.
func (r *holderRig) holder(geom slackengine.Geometry, dialer *fakeDialer, writer *hintWriter) *slackengine.SocketHolder {
	var write func(slackengine.Geometry, string) error
	if writer != nil {
		write = writer.write
	}
	return slackengine.NewSocketHolder(geom, dialer.dial, r.live.list, r.mailbox, r.slack, r.clock, write)
}

// start runs the holder and returns it as a runningHolder.
// The holder stops when the test ends.
func (r *holderRig) start(holder *slackengine.SocketHolder) *runningHolder {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	running := &runningHolder{t: r.t, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(running.done)
		holder.Run(ctx)
	}()
	r.t.Cleanup(running.stop)
	return running
}

// notices returns the bodies of the `[slack relay]` notices mailed to the hub's orch.
func (r *holderRig) notices() []string {
	var bodies []string
	for _, posted := range r.mailbox.accepted() {
		if posted.Receiver == "ly:orch" && strings.HasPrefix(posted.Body, "[slack relay]") {
			bodies = append(bodies, posted.Body)
		}
	}
	return bodies
}

// awaitNotices blocks until the hub's orch holds want notices, and returns them.
func (r *holderRig) awaitNotices(want int) []string {
	r.t.Helper()
	pollkit.WaitFor(r.t, awaitTimeout, awaitInterval, fmt.Sprintf("%d notices", want), func() bool { return len(r.notices()) >= want })
	return r.notices()
}

// awaitResyncHints blocks until both hubs' inboxes hold a resync hint.
func (r *holderRig) awaitResyncHints() {
	r.t.Helper()
	awaitHint(r.t, r.a, slackengine.ResyncHint)
	awaitHint(r.t, r.b, slackengine.ResyncHint)
}

// removeResyncHints removes the resync hint from both hubs' inboxes.
func (r *holderRig) removeResyncHints() {
	r.t.Helper()
	for _, geom := range []slackengine.Geometry{r.a, r.b} {
		if err := os.Remove(filepath.Join(geom.InboxDir, slackengine.ResyncHint)); err != nil {
			r.t.Fatalf("remove the resync hint of %s = %v", geom.InboxDir, err)
		}
	}
}

// awaitInterval is the interval of a poll for something a running loop does, bounded by awaitTimeout.
const awaitInterval = 2 * time.Millisecond

// awaitClosed blocks until the channel is closed.
func awaitClosed(t *testing.T, closed <-chan struct{}) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(awaitTimeout):
		t.Fatalf("the awaited dial did not happen")
	}
}

// hintSize returns the size of the hint in the hub's inbox, and reports whether it exists.
func hintSize(geom slackengine.Geometry, name string) (int64, bool) {
	info, err := os.Stat(filepath.Join(geom.InboxDir, name))
	if err != nil {
		return 0, false
	}
	return info.Size(), true
}

// awaitHint blocks until the hint exists in the hub's inbox.
func awaitHint(t *testing.T, geom slackengine.Geometry, name string) {
	t.Helper()
	pollkit.WaitFor(t, awaitTimeout, awaitInterval, "the hint "+name+" in "+geom.InboxDir, func() bool {
		_, found := hintSize(geom, name)
		return found
	})
}

func TestSocketHolder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const pingInterval, pongTimeout, envelopeLimit = slackengine.PingInterval, slackengine.PongTimeout, slackengine.EnvelopeLimit

	t.Run("OnlyTheLockHolderDialsAndTheNextOneDialsOnceItEnds", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		socketA := newFakeSocket(t)
		dialerA, dialerB := &fakeDialer{}, &fakeDialer{}
		dialedA := dialerA.hand(socketA)
		dialedB := dialerB.hand(newFakeSocket(t))

		runA := r.start(r.holder(r.a, dialerA, nil))
		awaitClosed(t, dialedA)
		r.start(r.holder(r.b, dialerB, nil))
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(pingInterval)
		socketA.awaitPing()
		if got := dialerB.count(); got != 0 {
			t.Errorf("the second holder dialed %d times while the first held the lock; want 0", got)
		}

		runA.stop()
		awaitClosed(t, dialedB)
	})

	t.Run("AHolderEndedWhileBlockedOnTheLockReleasesItAtOnceWhenItGetsIt", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialerA, dialerB, dialerC := &fakeDialer{}, &fakeDialer{}, &fakeDialer{}
		dialedA := dialerA.hand(newFakeSocket(t))
		dialedC := dialerC.hand(newFakeSocket(t))

		runA := r.start(r.holder(r.a, dialerA, nil))
		awaitClosed(t, dialedA)
		runB := r.start(r.holder(r.b, dialerB, nil))
		runB.stop()
		runA.stop()

		r.start(r.holder(r.a, dialerC, nil))
		awaitClosed(t, dialedC)
		if got := dialerB.count(); got != 0 {
			t.Errorf("the holder ended while blocked dialed %d times; want 0", got)
		}
	})

	t.Run("AnEventWritesItsHintIntoTheOwningHubsInboxBeforeTheAck", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))
		r.awaitResyncHints()

		rows := []struct {
			name     string
			envelope slackengine.Envelope
			hub      slackengine.Geometry
			wantHint string
		}{
			{"TopLevelMessageWritesTheChannel", eventsEnvelope("e1", "CB", "10.1"), r.b, "CB"},
			{"ThreadReplyWritesTheChannelAndThread", slackengine.Envelope{Type: "events_api", EnvelopeID: "e2", Channel: "CB", TS: "11.1", ThreadTS: "10.1"}, r.b, "CB_10.1"},
			{"ThreadBroadcastWritesTheChannel", slackengine.Envelope{Type: "events_api", EnvelopeID: "e3", Channel: "CA", TS: "12.1", ThreadTS: "10.1", Subtype: "thread_broadcast"}, r.a, "CA"},
		}
		for _, row := range rows {
			if _, found := hintSize(row.hub, row.wantHint); found {
				t.Fatalf("%s: the hint %s exists before the event", row.name, row.wantHint)
			}
			socket.sendEventAndAwaitAck(row.envelope)
			if size, found := hintSize(row.hub, row.wantHint); !found || size != 0 {
				t.Errorf("%s: hint %s in %s = size %d, found %v at the ack; want an empty hint", row.name, row.wantHint, row.hub.InboxDir, size, found)
			}
		}
	})

	t.Run("AFailingHintWriteAcksOwesAResyncAndMailsOneNoticePerEpisode", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		writer := &hintWriter{}
		diskFull := errors.New("disk full")
		writer.failFor(r.b, diskFull)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, writer))

		awaitHint(t, r.a, slackengine.ResyncHint)
		notices := r.awaitNotices(1)
		if !strings.Contains(notices[0], r.b.InboxDir) || !strings.Contains(notices[0], diskFull.Error()) {
			t.Errorf("notice = %q; want it to name %s and %q", notices[0], r.b.InboxDir, diskFull)
		}
		socket.sendEventAndAwaitAck(eventsEnvelope("e1", "CB", "10.1"))
		socket.sendEventAndAwaitAck(eventsEnvelope("e2", "CB", "10.2"))
		socket.sendEventAndAwaitAck(eventsEnvelope("e3", "CA", "10.3"))
		if _, found := hintSize(r.a, "CA"); !found {
			t.Errorf("the event for hub A wrote no hint while hub B's writes failed")
		}
		if got := len(r.notices()); got != 1 {
			t.Errorf("notices across three failures = %d; want 1 for the episode", got)
		}

		// The write that ends the episode is in the inbox and has not returned when the next one fails.
		writer.failFor(r.b, nil)
		release := writer.blockFor(t, r.b)
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(pingInterval)
		awaitHint(t, r.b, slackengine.ResyncHint)

		writer.failFor(r.b, diskFull)
		socket.send(eventsEnvelope("e4", "CB", "10.4"))
		// A failing write that does not wait for the blocked one has its event acknowledged within this time.
		select {
		case <-socket.ackChannel("e4"):
		case <-time.After(200 * time.Millisecond):
		}
		release()
		r.awaitNotices(2)
	})

	t.Run("ABlockedHintWriterStallsNeitherTheAckNorThePing", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		writer := &hintWriter{}
		// The first resync write is still under way when the event below owes the next one.
		release := writer.blockFor(t, r.b)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, writer))
		// Cleanups run last first, and the holder cannot stop while a write is blocked.
		t.Cleanup(release)
		awaitHint(t, r.b, slackengine.ResyncHint)

		socket.send(eventsEnvelope("e1", "CB", "10.1"))
		r.clock.awaitWait(t, envelopeLimit)
		r.clock.Advance(envelopeLimit)
		socket.awaitAck("e1")

		if err := os.Remove(filepath.Join(r.b.InboxDir, slackengine.ResyncHint)); err != nil {
			t.Fatalf("remove the resync hint = %v", err)
		}
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(pingInterval)
		socket.awaitPing()
		pollkit.WaitFor(t, awaitTimeout, awaitInterval, "the pong to stamp the last-healthy time", func() bool {
			relayState, found, err := slackengine.ReadRelayState(r.a)
			return err == nil && found && relayState.LastSlackOK.Equal(r.clock.Now())
		})

		release()
		awaitHint(t, r.b, slackengine.ResyncHint)
	})

	t.Run("ABlockedLiveHubsReadOwesEveryHubOfTheLastReadAResync", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))
		r.awaitResyncHints()

		release := r.live.blockCalls(t)
		socket.send(eventsEnvelope("e1", "CB", "10.1"))
		r.clock.awaitWait(t, envelopeLimit)
		r.clock.Advance(envelopeLimit)
		socket.awaitAck("e1")
		release()
		awaitHint(t, r.b, "CB")

		r.removeResyncHints()
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(pingInterval)
		r.awaitResyncHints()
	})

	t.Run("UnmappedEventsAreAckedOnlyWhileEveryMapReads", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))
		r.awaitResyncHints()

		if err := os.WriteFile(r.b.ChannelMapPath, []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		socket.send(eventsEnvelope("e1", "CX", "10.1"))
		socket.sendEventAndAwaitAck(eventsEnvelope("e2", "CA", "10.2"))
		if socket.isAcked("e1") {
			t.Errorf("an unmapped event was acked while hub B's map could not be read")
		}
		if err := os.WriteFile(r.b.ChannelMapPath, []byte(`{"channels":{"ly:orch":{"id":"CB"}}}`), 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		socket.sendEventAndAwaitAck(eventsEnvelope("e3", "CX", "10.3"))
	})

	t.Run("AFailingLiveHubsReadLeavesEventsUnackedAndNoticesOncePerEpisode", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		var mailsAtFirstPost atomic.Int64
		mailsAtFirstPost.Store(-1)
		r.slack.onPost = func() { mailsAtFirstPost.CompareAndSwap(-1, int64(len(r.mailbox.accepted()))) }
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))
		r.awaitResyncHints()

		const hubsRecord = "/machine/hubs.json"
		r.live.setErr(fmt.Errorf("read the hubs record %s: boom", hubsRecord))
		socket.send(eventsEnvelope("e1", "CA", "10.1"))
		notices := r.awaitNotices(1)
		socket.send(eventsEnvelope("e2", "CA", "10.2"))
		if !strings.Contains(notices[0], hubsRecord) {
			t.Errorf("notice = %q; want it to carry the error naming %s", notices[0], hubsRecord)
		}
		pollkit.WaitFor(t, awaitTimeout, awaitInterval, "the notice to reach hub A's prime channel", func() bool { return mailsAtFirstPost.Load() >= 0 })
		if got := mailsAtFirstPost.Load(); got != 0 {
			t.Errorf("mails at the post to the prime channel = %d; want the post first", got)
		}
		for _, text := range r.slack.texts() {
			if !strings.Contains(text, hubsRecord) {
				t.Errorf("post to the prime channel = %q; want it to carry the error naming %s", text, hubsRecord)
			}
		}
		if socket.isAcked("e1") || socket.isAcked("e2") {
			t.Errorf("an event was acked while the live-hub read failed")
		}
		if got := len(r.notices()); got != 1 {
			t.Errorf("notices across two failed reads = %d; want 1 for the episode", got)
		}

		r.removeResyncHints()
		r.live.setErr(nil)
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(pingInterval)
		r.awaitResyncHints()

		c := newGeometry(t)
		r.live.setHubs(r.a, r.b, c)
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(pingInterval)
		awaitHint(t, c, slackengine.ResyncHint)
	})

	t.Run("EveryEndOfAConnectionLeadsToANewDialAndAResyncOnTheNewConnection", func(t *testing.T) {
		t.Parallel()
		rows := []struct {
			name string
			end  func(t *testing.T, r *holderRig, socket *fakeSocket)
		}{
			{"Disconnect", func(_ *testing.T, _ *holderRig, socket *fakeSocket) {
				socket.send(slackengine.Envelope{Type: "disconnect", Reason: "refresh_requested"})
			}},
			{"ReadError", func(_ *testing.T, _ *holderRig, socket *fakeSocket) {
				socket.fail(errors.New("connection reset"))
			}},
			{"FailedPing", func(t *testing.T, r *holderRig, socket *fakeSocket) {
				socket.scriptPings(errors.New("pong lost"))
				r.clock.awaitWait(t, pingInterval)
				r.clock.Advance(pingInterval)
			}},
			{"PingPastThePongTimeout", func(t *testing.T, r *holderRig, socket *fakeSocket) {
				socket.scriptPings(errPingBlocks)
				r.clock.awaitWait(t, pingInterval)
				r.clock.Advance(pingInterval)
				socket.awaitPing()
				r.clock.awaitWait(t, pongTimeout)
				r.clock.Advance(pongTimeout)
			}},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				r := newHolderRig(t)
				dialer, first := &fakeDialer{}, newFakeSocket(t)
				dialedFirst := dialer.hand(first)
				dialedSecond := dialer.hand(newFakeSocket(t))
				r.start(r.holder(r.a, dialer, nil))
				awaitClosed(t, dialedFirst)
				r.awaitResyncHints()
				r.removeResyncHints()

				row.end(t, r, first)
				r.clock.awaitWait(t, slackengine.ReconnectFloor)
				r.clock.Advance(slackengine.ReconnectFloor)
				awaitClosed(t, dialedSecond)
				r.awaitResyncHints()
			})
		}
	})

	t.Run("ReconnectWaitsDoubleToTheCeilingAndResetAfterAStableConnection", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		waits := []time.Duration{1, 2, 4, 8, 16, 32, 60}
		for range waits {
			dialer.fail(errors.New("dial refused"))
		}
		dialedSocket := dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))

		for _, seconds := range waits {
			r.clock.awaitWait(t, seconds*time.Second)
			r.clock.Advance(seconds * time.Second)
		}
		awaitClosed(t, dialedSocket)
		// The ping wait is pending only once the holder has stamped the connection's start,
		// so the clock is advanced after it and the connection reads as stable.
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(slackengine.StableConnection)
		socket.fail(errors.New("connection reset"))
		r.clock.awaitWait(t, slackengine.ReconnectFloor)
	})

	t.Run("ARefusedAppMailsOneNoticePerEpisode", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		refused := &slackengine.APIError{Method: "apps.connections.open", Code: "invalid_auth"}
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.fail(refused)
		dialer.fail(refused)
		dialer.fail(refused)
		dialedSocket := dialer.hand(socket)
		dialedRefusedAgain := dialer.fail(refused)
		r.start(r.holder(r.a, dialer, nil))

		r.clock.awaitWait(t, 1*time.Second)
		r.clock.Advance(1 * time.Second)
		r.clock.awaitWait(t, 2*time.Second)
		r.clock.Advance(2 * time.Second)
		r.clock.awaitWait(t, 4*time.Second)
		notices := r.notices()
		if len(notices) != 1 || !strings.Contains(notices[0], "lym slack login") || !strings.Contains(notices[0], "invalid_auth") {
			t.Fatalf("notices across three refusals = %q; want one naming lym slack login and invalid_auth", notices)
		}

		r.clock.Advance(4 * time.Second)
		awaitClosed(t, dialedSocket)
		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(slackengine.StableConnection)
		socket.fail(errors.New("connection reset"))
		r.clock.awaitWait(t, slackengine.ReconnectFloor)
		r.clock.Advance(slackengine.ReconnectFloor)
		awaitClosed(t, dialedRefusedAgain)
		r.awaitNotices(2)
	})

	t.Run("ADisconnectThatDisablesTheLinkMailsANotice", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))
		r.awaitResyncHints()

		socket.send(slackengine.Envelope{Type: "disconnect", Reason: "link_disabled"})
		notices := r.awaitNotices(1)
		if !strings.Contains(notices[0], "lym slack login") {
			t.Errorf("notice = %q; want it to name lym slack login", notices[0])
		}
	})

	t.Run("AnEventInABridgeChannelWritesItsHintIntoTheHubWhoseBridgeMapHoldsIt", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		err := slackengine.UpdateBridgeMap(r.b.BridgeMapPath, func(bridgeMap *slackengine.BridgeMap) error {
			bridgeMap.Channels["CBR"] = slackengine.BridgeEntry{Name: "bridge-x--y", LocalOrch: "ly:orch", Peer: "osl::ly:orch"}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateBridgeMap = %v", err)
		}
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))
		r.awaitResyncHints()

		rows := []struct {
			name     string
			envelope slackengine.Envelope
			wantHint string
		}{
			{"TopLevelMessageWritesTheChannel", eventsEnvelope("e1", "CBR", "10.1"), "CBR"},
			{"ThreadReplyWritesTheChannelAndThread", slackengine.Envelope{Type: "events_api", EnvelopeID: "e2", Channel: "CBR", TS: "11.1", ThreadTS: "10.1"}, "CBR_10.1"},
		}
		for _, row := range rows {
			socket.sendEventAndAwaitAck(row.envelope)
			if size, found := hintSize(r.b, row.wantHint); !found || size != 0 {
				t.Errorf("%s: hint %s in %s = size %d, found %v at the ack; want an empty hint", row.name, row.wantHint, r.b.InboxDir, size, found)
			}
			if _, found := hintSize(r.a, row.wantHint); found {
				t.Errorf("%s: the hint %s was also written into hub A's inbox", row.name, row.wantHint)
			}
			if _, found := hintSize(r.b, slackengine.BridgeResyncHint); found {
				t.Errorf("%s: a bridge resync hint was written for a mapped bridge channel", row.name)
			}
		}
	})

	t.Run("EventsInAnUnmappedChannelWriteOneBridgeResyncHintPerHubPerBaseIntervalAndNoOrchResync", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))
		r.awaitResyncHints()
		r.removeResyncHints()

		hubs := []slackengine.Geometry{r.a, r.b}
		requireBridgeResyncHints := func(want bool, when string) {
			t.Helper()
			for _, geom := range hubs {
				if _, found := hintSize(geom, slackengine.BridgeResyncHint); found != want {
					t.Errorf("%s: bridge resync hint in %s = %v; want %v", when, geom.InboxDir, found, want)
				}
				if _, found := hintSize(geom, slackengine.ResyncHint); found {
					t.Errorf("%s: an orch resync hint was written into %s; want none", when, geom.InboxDir)
				}
			}
		}
		removeBridgeResyncHints := func() {
			t.Helper()
			for _, geom := range hubs {
				if err := os.Remove(filepath.Join(geom.InboxDir, slackengine.BridgeResyncHint)); err != nil {
					t.Fatalf("remove the bridge resync hint of %s = %v", geom.InboxDir, err)
				}
			}
		}

		socket.sendEventAndAwaitAck(eventsEnvelope("e1", "CX", "10.1"))
		requireBridgeResyncHints(true, "after the first event")
		removeBridgeResyncHints()
		socket.sendEventAndAwaitAck(eventsEnvelope("e2", "CX", "10.2"))
		requireBridgeResyncHints(false, "within the base interval")
		r.clock.Advance(slackengine.BridgePollBase)
		socket.sendEventAndAwaitAck(eventsEnvelope("e3", "CX", "10.3"))
		requireBridgeResyncHints(true, "after the base interval")
	})

	t.Run("APongStampsTheLastHealthyTime", func(t *testing.T) {
		t.Parallel()
		r := newHolderRig(t)
		dialer, socket := &fakeDialer{}, newFakeSocket(t)
		dialer.hand(socket)
		r.start(r.holder(r.a, dialer, nil))

		r.clock.awaitWait(t, pingInterval)
		r.clock.Advance(pingInterval)
		socket.awaitPing()
		pollkit.WaitFor(t, awaitTimeout, awaitInterval, "the pong to stamp the last-healthy time", func() bool {
			relayState, found, err := slackengine.ReadRelayState(r.a)
			return err == nil && found && relayState.LastSlackOK.Equal(r.clock.Now())
		})
	})
}
