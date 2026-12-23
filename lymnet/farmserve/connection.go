// connection.go serves the leases and runs that travel over one held connection.

package farmserve

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/watch"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// defaultPolicyRecheck is a connection's first wait before it rereads the policy when the options name no interval.
const defaultPolicyRecheck = 5 * time.Second

// minPolicyRecheck is the shortest wait between two rereads of the policy.
const minPolicyRecheck = time.Second

// maxPolicyRecheck is the longest wait an idle connection's rereads back off to, unless the first wait is longer.
const maxPolicyRecheck = time.Minute

// connection is one held connection and the runs its caller asked for.
type connection struct {
	dialer *dialer
	conn   *farmwire.Conn
	mux    *farmwire.Mux
	// caller names this connection to the scheduler,
	// so the run ids of an earlier connection, whose runs may still be ending, never meet this one's.
	caller string
	// ctx ends with the connection.
	ctx context.Context
	// serverCtx ends with the server; an install runs under it, so a lost connection never cuts one short.
	serverCtx context.Context
	// reported is closed once the first queue report was sent, before which no lease answer goes out.
	// A nil channel never holds an answer back.
	reported chan struct{}

	// provisioned is closed once the caller's Provision is met or has failed and no lease waits for it any more;
	// down then says why it failed.
	provisioned chan struct{}
	down        string
	// provisionSeen and toolchainSpools belong to the goroutine that reads the frames:
	// whether the caller's Provision arrived, and the spools its toolchain distributions' streams fill, in order.
	// A spool leaves the list once its stream's end frame arrives.
	provisionSeen   bool
	toolchainSpools []*spool
	// updateSeen and incoming belong to the goroutine that reads the frames too:
	// whether the caller asked for an update, and the update it sends, nil while it sends none.
	updateSeen bool
	incoming   *incomingUpdate
	// pushSeen and release are that goroutine's as well:
	// whether the caller pushed a release, and that release while its plugin tar arrives, nil otherwise.
	pushSeen bool
	release  *incomingRelease
	// pinFailure belongs to that goroutine too: why the farm could not pin the caller's release key, nil when it could.
	pinFailure error

	// mu guards held, offered, runs, waiting, mismatch, keyRefused, keptOffRefused and the fields of each run.
	mu sync.Mutex
	// held is the caller's last report of the release its machine holds, nil before the first.
	held *farmwire.ReleaseHeld
	// offered is the serial of the release last offered to the caller, 0 before the first offer.
	offered uint64
	runs    map[uint32]*callerRun
	// waiting are the lease requests that arrived before provisioned closed and are not yet queued, in arrival order.
	waiting []waitingLease
	// mismatch says why the farm grants no run of the caller, whose build or release it does not take; empty while it may.
	mismatch string
	// keyRefused is set once the caller was refused runs for a release key other than the farm's pin.
	keyRefused bool
	// keptOffRefused is set once the caller's Provision was answered down for a kept-off row or a pairing that names none.
	// It holds until the connection ends, so a reread of the policy closes the connection once neither verdict stands.
	keptOffRefused bool
}

// waitingLease is a lease request that waits for the caller's Provision to end, and the run it makes.
type waitingLease struct {
	request farmwire.LeaseRequest
	run     *callerRun
}

// callerRun is one lease of a connection and the runs under it, from its lease request until what it holds is released.
type callerRun struct {
	// dir is the lease's run directory, zero until the lease is granted.
	dir runDir
	// cancel ends the session of the run under way, nil while no run is under way.
	cancel context.CancelFunc
	// over is set once the caller cancelled the lease during a run, whose end then releases what the lease holds.
	over bool
	// dependencies are the dependencies the lease request names.
	dependencies []farmwire.Dependency
}

// serveRuns answers the caller's leases and runs its runs until the connection ends, and returns why it did.
// A lease waits until the caller's Provision is met, and is refused when it failed.
// It then cancels every run and queued request of the connection, without waiting for the runs to end.
// It sends the queue report at once, before any lease answer.
// It sends it again whenever the scheduler's holders or queue change.
// It also sends it again when a recheck of the policy finds its verdict changed.
// A connection whose Provision was refused for a kept-off row ends once a recheck finds the row no longer kept off.
// A release the farm stores and a pin it replaces meanwhile have a caller that reported what it holds judged anew.
func (d *dialer) serveRuns(ctx context.Context, conn *farmwire.Conn) error {
	d.connections++
	serverCtx := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &connection{
		dialer: d, conn: conn, mux: farmwire.NewMux(conn), ctx: ctx, serverCtx: serverCtx,
		caller:      connectionCaller(d.key, d.connections),
		reported:    make(chan struct{}),
		provisioned: make(chan struct{}),
		runs:        map[uint32]*callerRun{},
	}
	changed, unwatch := d.sched.watch()
	defer unwatch()
	stored, unwatchStored := d.updates.releases.watch()
	defer unwatchStored()
	var reporting sync.WaitGroup
	reporting.Go(func() { c.followRecords(stored) })
	reporting.Go(func() { c.reportQueue(changed) })

	// Serve returns only once the connection failed and closed, which also ends a report that is being sent.
	err := c.mux.Serve(c.control)
	cancel()
	reporting.Wait()
	c.mu.Lock()
	ids := slices.Collect(maps.Keys(c.runs))
	c.mu.Unlock()
	for _, id := range ids {
		c.cancelRun(id)
	}
	c.dropRelease()
	d.updates.leave(c)
	return err
}

// reportQueue sends the queue report at once and again each time changed signals, until the connection ends.
// It also rereads the policy when the policy file changes and on a timer.
// Such a reread sends a report only when the refusal or the slots reported changed.
// A reread that no longer finds the row kept off closes a connection whose Provision was refused for it.
// The caller then connects again, and its Provision is judged anew.
// The timer starts at the recheck interval and doubles while neither changes, up to maxPolicyRecheck.
func (c *connection) reportQueue(changed <-chan struct{}) {
	recheck := max(cmp.Or(c.dialer.opts.PolicyRecheck, defaultPolicyRecheck), minPolicyRecheck)
	wait := recheck
	timer := time.NewTimer(wait)
	defer timer.Stop()

	var watcher *watch.Watcher
	var events <-chan watch.Event
	// watch opens the policy file's watch once its directory exists; the timer covers the time before.
	watch := func() {
		path := c.dialer.opts.PolicyFile
		if watcher != nil || path == "" {
			return
		}
		opened, err := watch.Watch(filepath.Dir(path), filepath.Base(path))
		if err != nil {
			netlog.Debug("farmserve: the policy file is not watched", "path", path, "err", err)
			return
		}
		watcher, events = opened, opened.Events()
	}
	defer func() {
		if watcher != nil {
			_ = watcher.Close()
		}
	}()
	watch()

	sent, _ := c.queueReport()
	read := time.Now()
	c.send(farmwire.FrameQueueReport, 0, sent)
	close(c.reported)
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-changed:
			var admission farmcore.Admission
			sent, admission = c.queueReport()
			read = time.Now()
			if c.closeOnceKeptOffEnds(admission) {
				return
			}
		case _, open := <-events:
			if !open {
				events = nil
				continue
			}
			wait = recheck
			timer.Reset(time.Until(read.Add(minPolicyRecheck)))
			continue
		case <-timer.C:
			watch()
			report, admission := c.queueReport()
			read = time.Now()
			if c.closeOnceKeptOffEnds(admission) {
				return
			}
			if sameAdmission(report, sent) {
				wait = min(2*wait, max(maxPolicyRecheck, recheck))
				timer.Reset(wait)
				continue
			}
			sent, wait = report, recheck
			timer.Reset(wait)
		}
		c.send(farmwire.FrameQueueReport, 0, sent)
	}
}

// closeOnceKeptOffEnds closes the connection when its Provision was refused for a kept-off row.
// It does so once admission, the policy's verdict as just read, no longer says so, and reports whether it closed.
// The caller then connects again, and its Provision is judged anew, since a connection judges one Provision only.
func (c *connection) closeOnceKeptOffEnds(admission farmcore.Admission) bool {
	c.mu.Lock()
	refused := c.keptOffRefused
	c.mu.Unlock()
	if !keptOffEnded(keptOffFacts{refused: refused, admission: admission}) {
		return false
	}
	c.conn.Close()
	return true
}

// sendLeaseAnswer sends a lease answer once the first queue report has gone out,
// so the caller weighs the farm by its peer's slots before it reads any answer.
// An answer of a connection that ended meanwhile is dropped.
func (c *connection) sendLeaseAnswer(runID uint32, answer farmwire.LeaseAnswer) {
	if c.reported != nil {
		select {
		case <-c.reported:
		case <-c.ctx.Done():
			return
		}
	}
	c.send(farmwire.FrameLeaseAnswer, runID, answer)
}

// followRecords judges the caller's last release report anew each time changed signals, until the connection ends.
func (c *connection) followRecords(changed <-chan struct{}) {
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-changed:
		}
		c.judgeAgain()
	}
}

// judgeAgain holds the caller's last release report against the farm's pin and release as they are now.
// A caller whose key now differs from the pin is refused runs.
// A caller refused for its key that now matches is closed, so it connects again.
// Any other is offered the farm's release.
func (c *connection) judgeAgain() {
	c.mu.Lock()
	held, keyRefused, mismatch := c.held, c.keyRefused, c.mismatch
	c.mu.Unlock()
	if held == nil {
		return
	}
	refusal, err := c.dialer.updates.releases.take(*held)
	switch judgeReport(judgeFacts{takeFailed: err != nil, refusal: refusal, keyRefused: keyRefused, mismatch: mismatch}) {
	case judgeWarn:
		netlog.Warn("farmserve: the caller's release key is not judged", "hub", c.dialer.hub, "err", err)
	case judgeClose:
		c.conn.Close()
	case judgeRefuseKey:
		c.refuseForKey(refusal)
	case judgeOffer:
		c.offerRelease(*held)
	}
}

// refuseForKey makes the farm grant no run of the caller, whose release key differs from the pin, for cause.
func (c *connection) refuseForKey(cause string) {
	netlog.Warn("farmserve: a caller of another release key is refused runs", "hub", c.dialer.hub, "cause", cause)
	c.mu.Lock()
	c.keyRefused = true
	c.mu.Unlock()
	c.refuseRunsAside(cause)
	// An own-user farm hears of no change of the key its machine trusts, so the caller connects again to be judged anew.
	if c.dialer.updates.opts.OwnUser != nil {
		c.closeAt(c.dialer.opts.Now().Add(updateRetryAfter))
	}
}

// control takes a frame that belongs to no run's receiver.
// It runs on the goroutine that reads every run's frames, so it never waits on a run or sends.
func (c *connection) control(frame farmwire.Frame) {
	switch frame.Type {
	case farmwire.FrameCandidates:
		c.dialer.replaceCandidates(frame.Body)
	case farmwire.FrameLeaseRequest:
		c.requestLease(frame.Body)
	case farmwire.FrameRunStart:
		c.startRun(frame.RunID, frame.Body)
	case farmwire.FrameRunCancel:
		c.cancelRun(frame.RunID)
	case farmwire.FrameProvision:
		c.beginProvision(frame.Body)
	case farmwire.FrameToolchainData, farmwire.FrameToolchainEnd:
		if len(c.toolchainSpools) > 0 {
			c.toolchainSpools[0].receive(frame)
			if frame.Type == farmwire.FrameToolchainEnd {
				c.toolchainSpools = c.toolchainSpools[1:]
			}
		}
	case farmwire.FrameUpdateRequest:
		c.requestUpdate(frame.Body)
	case farmwire.FrameUpdateChunk:
		if c.incoming != nil {
			c.dialer.updates.receive(c.incoming, frame.Body)
		}
	case farmwire.FrameReleaseHeld:
		c.takeReleaseHeld(frame.Body)
	case farmwire.FrameReleasePush:
		c.takeReleasePush(frame.Body)
	case farmwire.FrameReleasePushChunk:
		c.receivePlugin(frame.Body)
	case farmwire.FrameReleaseFetch:
		c.sendRelease(frame.Body)
	case farmwire.FrameRepin:
		c.takeRepin(frame.Body)
	}
}

// takeReleaseHeld takes the caller's report of the release its machine holds, named in body.
// A caller whose release key differs from the farm's pin is granted no run from then on.
// A caller whose release the farm's is newer than is offered the farm's.
func (c *connection) takeReleaseHeld(body []byte) {
	var held farmwire.ReleaseHeld
	err := json.Unmarshal(body, &held)
	if err == nil && held.PublicKey != "" {
		_, err = releaseKey(held.PublicKey)
	}
	if err != nil {
		netlog.Warn("farmserve: ignored a release report", "hub", c.dialer.hub, "err", err)
		return
	}
	// Recorded ahead of the judgment, so a pin replaced meanwhile is judged against this report.
	c.mu.Lock()
	c.held = &held
	c.mu.Unlock()
	refusal, err := c.dialer.updates.releases.take(held)
	if err != nil {
		c.mu.Lock()
		c.held = nil
		c.mu.Unlock()
		c.pinFailure = err
		netlog.Warn("farmserve: the caller's release key is not pinned", "hub", c.dialer.hub, "err", err)
		return
	}
	if refusal != "" {
		c.refuseForKey(refusal)
	}
	c.offerRelease(held)
}

// takeRepin replaces the farm's pin with the key body names.
// When the pin changed, it gives up a pending update of the old key whose swap has not begun.
// It then closes the connection, so the caller connects again and is told the new pin.
func (c *connection) takeRepin(body []byte) {
	var repin farmwire.Repin
	var key ed25519.PublicKey
	err := json.Unmarshal(body, &repin)
	if err == nil {
		key, err = releaseKey(repin.PublicKey)
	}
	if err != nil {
		netlog.Warn("farmserve: ignored a repin", "hub", c.dialer.hub, "err", err)
		return
	}
	if c.dialer.updates.opts.OwnUser != nil {
		netlog.Warn("farmserve: ignored a repin, since an own-user farm trusts the key its machine does; "+
			"way forward: the operator runs `lym machine release trust` on that machine", "hub", c.dialer.hub, "machine", repin.Machine)
		return
	}
	changed, err := c.dialer.updates.releases.repin(repin)
	if err != nil {
		netlog.Warn("farmserve: the release pin is not replaced", "hub", c.dialer.hub, "err", err)
		return
	}
	if changed {
		c.dialer.updates.dropUnpinned(key)
		c.conn.Close()
	}
}

// requestUpdate takes the caller's request to update the farm to the build its body names; a later one is ignored.
// A request of another build than the farm's is refused, since the farm changes its binary only by a pushed release.
// Its caller is granted no run from then on, and is told why.
func (c *connection) requestUpdate(body []byte) {
	if c.updateSeen {
		return
	}
	c.updateSeen = true
	var request farmwire.UpdateRequest
	if err := json.Unmarshal(body, &request); err != nil || !farmwire.IsHex256(request.SHA256) {
		netlog.Warn("farmserve: ignored an update request that names no SHA-256", "hub", c.dialer.hub, "err", err)
		return
	}
	own := c.dialer.opts.BuildID
	if request.SHA256 == own {
		return
	}
	refusal := fmt.Sprintf("the farm runs lym build %s and the caller's is build %s, "+
		"and it takes a new lym only as a release signed by the key it pins and newer than the one it runs, "+
		"so it grants the caller no run; way forward: deploy a signed lym, after which the farm takes this hub's gate runs",
		shortBuild(own), shortBuild(request.SHA256))
	netlog.Warn("farmserve: a caller of another build is refused its update", "hub", c.dialer.hub, "cause", refusal)
	c.refuseRunsAside(refusal)
}

// refuseRunsAside makes the farm grant no run of the caller from now on, for cause.
// It tells the caller why on another goroutine, since a send can block on the peer.
func (c *connection) refuseRunsAside(cause string) {
	c.mu.Lock()
	c.mismatch = cause
	c.mu.Unlock()
	c.dialer.running.Go(func() { c.refuseRuns(cause) })
}

// refuseRuns makes the farm grant no run of the caller from now on, for cause, and tells the caller why.
// It sends, so it never runs on the goroutine that reads the frames.
func (c *connection) refuseRuns(cause string) {
	c.mu.Lock()
	c.mismatch = cause
	c.mu.Unlock()
	c.send(farmwire.FrameProvisionState, 0, farmwire.ProvisionState{Down: cause})
}

// closeAt closes the connection at until, so the caller connects again then; a connection that ended first is left alone.
func (c *connection) closeAt(until time.Time) {
	wait := until.Sub(c.dialer.opts.Now())
	c.dialer.running.Go(func() {
		select {
		case <-c.dialer.opts.After(wait):
			c.conn.Close()
		case <-c.ctx.Done():
		}
	})
}

// beginProvision starts meeting the caller's Provision in body; a later one on the connection is ignored.
// A hub whose row this machine keeps off is answered with that refusal as the down cause, with nothing provisioned.
// The work runs aside, since this runs on the goroutine that reads every frame.
func (c *connection) beginProvision(body []byte) {
	if c.provisionSeen {
		return
	}
	c.provisionSeen = true
	var facts provisionStartFacts
	_, facts.admission, facts.admissionRefusal = c.admit()
	if down, keptOff := provisionStartRefusal(facts); keptOff {
		c.mu.Lock()
		c.keptOffRefused = true
		c.mu.Unlock()
		c.dialer.running.Go(func() { c.finishProvision(down) })
		return
	}
	var request farmwire.Provision
	facts.decodeErr = json.Unmarshal(body, &request)
	if down, _ := provisionStartRefusal(facts); down != "" {
		c.dialer.running.Go(func() { c.finishProvision(down) })
		return
	}
	c.dialer.rememberPackages(provisionPackages(request))
	var sent []farmwire.Toolchain
	if request.SendsToolchain {
		sent = append(sent, request.Toolchain)
	}
	sent = append(sent, request.SendsExtraToolchains...)
	var streams []toolchainStream
	for _, toolchain := range sent {
		staging, spool, err := c.dialer.machine.openToolchainStream(toolchain)
		if err != nil {
			discardToolchainStreams(streams)
			c.toolchainSpools = nil
			facts.streamErr = err
			down, _ := provisionStartRefusal(facts)
			c.dialer.running.Go(func() { c.finishProvision(down) })
			return
		}
		streams = append(streams, toolchainStream{toolchain: toolchain, spool: spool, staging: staging})
		c.toolchainSpools = append(c.toolchainSpools, spool)
	}
	c.dialer.running.Go(func() {
		// A read of a stream waits for frames, which a lost connection never sends.
		stop := context.AfterFunc(c.ctx, func() {
			for _, stream := range streams {
				_ = stream.spool.Close()
			}
		})
		defer stop()
		c.finishProvision(c.dialer.machine.provision(c.serverCtx, request, streams))
	})
}

// finishProvision records how the caller's Provision ended, queues the leases that wait for it and tells the caller.
// down is empty for a Provision that was met.
func (c *connection) finishProvision(down string) {
	c.down = down
	// provisioned closes only once no lease waits, so a lease that arrives meanwhile queues behind the earlier ones.
	for {
		c.mu.Lock()
		waiting := c.waiting
		c.waiting = nil
		if len(waiting) == 0 {
			close(c.provisioned)
			c.mu.Unlock()
			break
		}
		c.mu.Unlock()
		for _, lease := range waiting {
			c.queueLease(lease.request, lease.run)
		}
	}
	if down != "" {
		netlog.Warn("farmserve: the farm takes no run of a caller", "hub", c.dialer.hub, "cause", down)
	}
	c.send(farmwire.FrameProvisionState, 0, farmwire.ProvisionState{Ready: down == "", Down: down})
}

// requestLease queues the lease request in body once the caller's Provision has ended.
// A request that arrives while earlier ones still wait joins them, so requests are queued in arrival order.
// A caller the farm refused runs is refused at once.
// The refusal follows an update request of another build, a release key other than the pin or a refused push.
// It also follows the policy: serving off, a peer it does not approve or a hub the peer is not accepted for.
func (c *connection) requestLease(body []byte) {
	var request farmwire.LeaseRequest
	if err := json.Unmarshal(body, &request); err != nil {
		netlog.Warn("farmserve: ignored a lease request that does not decode", "hub", c.dialer.hub, "err", err)
		return
	}
	run := &callerRun{dependencies: request.Dependencies}
	_, _, refusal := c.admit()
	c.mu.Lock()
	if cause := cmp.Or(c.mismatch, refusal); cause != "" {
		answer := farmwire.LeaseAnswer{RunID: request.RunID, Machine: c.dialer.opts.Machine, Refusal: cause}
		c.mu.Unlock()
		// Sent aside, since a send can block on the peer.
		c.dialer.running.Go(func() { c.sendLeaseAnswer(request.RunID, answer) })
		return
	}
	if _, known := c.runs[request.RunID]; known {
		c.mu.Unlock()
		return
	}
	c.runs[request.RunID] = run
	provisioned := false
	select {
	case <-c.provisioned:
		provisioned = true
	default:
		c.waiting = append(c.waiting, waitingLease{request: request, run: run})
	}
	c.mu.Unlock()
	if provisioned {
		c.queueLease(request, run)
	}
}

// queueLease hands run's request to the scheduler with its peer's share.
// It refuses the request when the farm takes no run of this caller or the policy no longer admits it.
// A run cancelled before the scheduler took its request has what it was granted released.
func (c *connection) queueLease(request farmwire.LeaseRequest, run *callerRun) {
	cause := c.down
	var share peerShare
	if cause == "" {
		share, _, cause = c.admit()
	}
	if cause != "" {
		c.mu.Lock()
		current := c.runs[request.RunID] == run
		if current {
			delete(c.runs, request.RunID)
		}
		c.mu.Unlock()
		if current {
			refusal := farmwire.LeaseAnswer{RunID: request.RunID, Machine: c.dialer.opts.Machine, Refusal: cause}
			// Sent aside, since a send can block on the peer.
			c.dialer.running.Go(func() { c.sendLeaseAnswer(request.RunID, refusal) })
		}
		return
	}
	c.dialer.sched.request(c.caller, share, request, func(answer farmwire.LeaseAnswer) {
		c.mu.Lock()
		defer c.mu.Unlock()
		// A cancelled request is gone from the runs, and its cancel releases what was granted.
		if c.runs[request.RunID] == run {
			c.dialer.running.Go(func() { c.answerLease(run, request, answer) })
		}
	})
	c.mu.Lock()
	cancelled := c.runs[request.RunID] != run
	c.mu.Unlock()
	if cancelled {
		c.dialer.sched.cancel(c.caller, request.RunID)
	}
}

// answerLease sends the scheduler's answer to run's request.
// A grant is admitted again first.
// One the policy no longer admits is released and answered with the refusal.
// This happens after a revoke or `serve off` while the request waited.
// A grant that takes the peer past its cap, which was lowered while the request waited, is released and queued again.
// A grant comes with a new run directory, the dependencies of the request that the peer's cache of its language lacks,
// and the trees the hub's tree store holds.
func (c *connection) answerLease(run *callerRun, request farmwire.LeaseRequest, answer farmwire.LeaseAnswer) {
	answer.Machine = c.dialer.opts.Machine
	if answer.Granted {
		share, _, refusal := c.admit()
		switch {
		case refusal != "":
			c.dialer.sched.release(c.caller, answer.RunID)
			answer.Granted, answer.Slots, answer.Refusal = false, 0, refusal
		// The scheduler granted under the cap the request queued with, so the peer's holdings are held against this one.
		case c.dialer.sched.peerSlots(share.name) > share.slots:
			c.dialer.sched.release(c.caller, answer.RunID)
			c.queueLease(request, run)
			return
		}
	}
	var dir runDir
	if answer.Granted {
		created, err := c.newRun()
		if err == nil {
			peer := created.peer
			err = peer.as.act(func() error {
				answer.MissingDependencies = missingDependencies(request.Language, peer.stores, request.Dependencies)
				markHeldDependenciesUsed(request.Language, peer.stores, request.Dependencies, answer.MissingDependencies)
				return nil
			})
			if err != nil {
				err = errors.Join(err, created.remove())
				created = runDir{}
			}
		}
		if err != nil {
			netlog.Warn("farmserve: a granted run got no directory", "hub", c.dialer.hub, "err", err)
			c.dialer.sched.release(c.caller, answer.RunID)
			answer.Granted, answer.Slots, answer.Refusal = false, 0, err.Error()
		} else {
			answer.Trees = c.dialer.trees.joinLease()
		}
		dir = created
	}

	c.mu.Lock()
	cancelled := c.runs[answer.RunID] != run
	switch {
	case cancelled:
	case answer.Granted:
		run.dir = dir
		// The caller names its commands' directories by this path, so it is the one the run's processes see.
		answer.Tree = filepath.Join(dir.view, netdirs.FarmRunTreeName)
	default:
		delete(c.runs, answer.RunID)
	}
	c.mu.Unlock()
	if cancelled {
		c.endLease(dir)
		return
	}
	c.sendLeaseAnswer(answer.RunID, answer)
}

// newRun creates a run directory among those of this connection's peer.
func (c *connection) newRun() (runDir, error) {
	pairing, _ := c.dialer.current()
	peer, err := c.dialer.root.peer(pairing.Peer)
	if err != nil {
		return runDir{}, err
	}
	return peer.newRun()
}

// startRun starts a session of the granted lease runID, whose tree the run's data frames then carry.
// A lease whose earlier run ended starts a follow-up run in the same directory.
// A start of a lease the farm no longer holds ends that run with no result, so the caller never waits on it.
// A start of a lease that holds no grant, or of one whose run is under way, is ignored.
func (c *connection) startRun(runID uint32, body []byte) {
	var request farmwire.RunRequest
	if err := json.Unmarshal(body, &request); err != nil {
		netlog.Warn("farmserve: a run request does not decode", "hub", c.dialer.hub, "run", runID, "err", err)
		c.cancelRun(runID)
		// Sent aside, since a send can block on the peer.
		c.dialer.running.Go(func() { c.sendRunEnd(runID, farmwire.RunResult{}, false) })
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.runs[runID]
	if run == nil {
		// Sent aside, since a send can block on the peer.
		c.dialer.running.Go(func() { c.sendRunEnd(runID, farmwire.RunResult{}, false) })
		return
	}
	if run.dir.path == "" || run.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	run.cancel = cancel
	tree := newSpool(filepath.Join(run.dir.path, netdirs.FarmRunTmpName, spoolName))
	// Registered before control returns, so the run's first data frame finds its receiver.
	c.mux.Register(runID, tree.receive)
	session := &runSession{
		dir: run.dir,
		launch: launch{
			binary: c.dialer.opts.RunnerBinary, toolchains: c.dialer.opts.ToolchainParent,
			standIns: c.dialer.opts.StandIns, steps: c.dialer.opts.Steps, log: c.dialer.root.log, as: run.dir.peer.as,
		},
		output:       farmwire.NewRunWriter(c.conn, runID),
		dependencies: run.dependencies,
		stores:       run.dir.peer.stores,
		freeMB:       c.dialer.sched.freeMB,
		after:        c.dialer.opts.After,
		trees:        c.dialer.trees,
		builds:       c.dialer.builds,
		release:      func(emptied bool) { c.endRun(runID, run, emptied) },
		sendResults: func(chunks []farmwire.ResultsChunk) {
			for _, chunk := range chunks {
				c.send(farmwire.FrameResultsChunk, runID, chunk)
			}
		},
		sendWritten: func(chunks []farmwire.WrittenChunk) {
			for _, chunk := range chunks {
				c.send(farmwire.FrameWrittenChunk, runID, chunk)
			}
		},
	}
	c.dialer.running.Go(func() {
		defer cancel()
		defer tree.Close()
		result, ok := session.run(ctx, request, tree)
		c.sendRunEnd(runID, result, ok)
	})
}

// endRun takes back the lease runID once the session of its run has ended.
// emptied says whether the session emptied the run directory.
// A lease the caller cancelled meanwhile has its directory and slots released.
// So does one whose connection ended, or whose directory was not emptied.
// Any other keeps them for a follow-up run.
func (c *connection) endRun(runID uint32, run *callerRun, emptied bool) {
	c.mux.Unregister(runID)
	c.mu.Lock()
	over := run.over || c.ctx.Err() != nil || !emptied
	if over {
		delete(c.runs, runID)
	} else {
		run.cancel = nil
	}
	c.mu.Unlock()
	if over {
		c.endLease(run.dir)
		c.dialer.sched.release(c.caller, runID)
	}
}

// cancelRun ends the lease runID.
// A run under way is ended, and its end releases what the lease holds;
// otherwise the lease's directory and slots are released here.
func (c *connection) cancelRun(runID uint32) {
	c.mu.Lock()
	run := c.runs[runID]
	if run == nil {
		c.mu.Unlock()
		return
	}
	if cancel := run.cancel; cancel != nil {
		run.over = true
		c.mu.Unlock()
		cancel()
		return
	}
	delete(c.runs, runID)
	c.mu.Unlock()
	c.endLease(run.dir)
	c.dialer.sched.cancel(c.caller, runID)
}

// endLease removes the run directory of a lease that ended and takes the lease off the hub's tree store.
// A zero dir is a lease that was never granted, which holds neither.
func (c *connection) endLease(dir runDir) {
	if dir.path == "" {
		return
	}
	if err := dir.remove(); err != nil {
		netlog.Warn("farmserve: a run directory is left behind", "dir", dir.path, "err", err)
	}
	c.dialer.trees.leaveLease()
}

// sendRunEnd ends the run for the caller, with result as its body, or with an empty one for a run that has none.
func (c *connection) sendRunEnd(runID uint32, result farmwire.RunResult, ok bool) {
	var body []byte
	if ok {
		encoded, err := json.Marshal(result)
		if err != nil {
			panic(err)
		}
		if len(encoded) <= farmwire.MaxFrameBytes {
			body = encoded
		} else {
			netlog.Warn("farmserve: a run's result does not fit a frame and is dropped", "run", runID, "bytes", len(encoded))
		}
	}
	c.sendFrame(farmwire.Frame{Type: farmwire.FrameRunEnd, RunID: runID, Body: body})
}

// send sends message as the JSON body of a frame.
func (c *connection) send(frameType farmwire.FrameType, runID uint32, message any) {
	body, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	c.sendFrame(farmwire.Frame{Type: frameType, RunID: runID, Body: body})
}

// sendFrame sends frame. A failed send is only logged, since it leaves the caller nothing to be told.
func (c *connection) sendFrame(frame farmwire.Frame) {
	if err := c.conn.Send(frame); err != nil {
		netlog.Debug("farmserve: a frame was not sent", "hub", c.dialer.hub, "type", frame.Type, "run", frame.RunID, "err", err)
	}
}
