// connection.go serves the leases and runs that travel over one held connection.

package farmserve

import (
	"cmp"
	"context"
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
	"github.com/Knatte18/lymnet/filewatch"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// defaultPolicyRecheck is a connection's first wait before it rereads the policy when the options name no interval.
const defaultPolicyRecheck = 5 * time.Second

// minPolicyRecheck is the least time from the last reread of the policy to one a change of its file schedules,
// unless the options name a shorter first wait.
const minPolicyRecheck = time.Second

// maxPolicyRecheck is the longest wait an idle connection's rereads back off to, unless the first wait is longer.
const maxPolicyRecheck = time.Minute

// connection is one held connection and the runs its caller asked for.
type connection struct {
	// served is the hub whose connection this is.
	served *servedHub
	conn   *farmwire.Conn
	mux    *farmwire.Mux
	// caller names this connection to the scheduler,
	// so the run ids of an earlier connection, whose runs may still be ending, never meet this one's.
	caller string
	// ctx ends with the connection.
	ctx context.Context
	// serverCtx ends with the server;
	// an install runs under it, so a lost connection never cuts one short.
	serverCtx context.Context
	// reported is closed once the first queue report was sent, before which no lease answer goes out.
	// A nil channel never holds an answer back.
	reported chan struct{}
	// told are the toolchains the connection's Hello named as held.
	told []farmwire.Toolchain

	// provisioned is closed once the caller's Provision is met or has failed and no lease waits for it any more;
	// down then says why it failed.
	provisioned chan struct{}
	down        string
	// provisionSeen, toolchains and toolchainSpools belong to the goroutine that reads the frames:
	// whether the caller's Provision arrived, the toolchains it names with their digests,
	// and the spools its toolchain distributions' streams fill, in order.
	// A spool leaves the list once its stream's end frame arrives.
	// That goroutine sets toolchains under mu, so any other reads it under mu.
	provisionSeen   bool
	toolchains      []farmwire.Toolchain
	toolchainSpools []*spool
	// incoming belongs to the goroutine that reads the frames too:
	// the update the caller sends, nil while it sends none.
	incoming *incomingUpdate
	// pushSeen and release are that goroutine's as well:
	// whether the caller pushed a release, and that release while its plugin tar arrives, nil otherwise.
	pushSeen bool
	release  *incomingRelease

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
	// keyRefused is set once the caller was refused runs for a release key other than the one the farm's machine trusts.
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
	// stores are the hub's in the root dir lies in, nil until the lease is granted.
	stores *hubStores
	// cancel ends the session of the run under way, nil while no run is under way.
	cancel context.CancelFunc
	// over is set once the caller cancelled the lease during a run, whose end then releases what the lease holds.
	over bool
	// landing says the lease is for a landing that holds a parent lock, so its runs never yield the CPUs.
	landing bool
	// dependencies are the dependencies the lease request names.
	dependencies []farmwire.Dependency
	// data are the data directories the lease request lists.
	data []farmwire.DataDir
}

// serveRuns answers the caller's leases and runs its runs until the connection ends, and returns why it did.
// A lease waits until the caller's Provision is met, and is refused when it failed.
// It then cancels every run and queued request of the connection, without waiting for the runs to end.
// It sends the queue report at once, before any lease answer.
// It sends it again whenever the farm's holders or queue change.
// It also sends it again when the policy's verdict changes.
// A connection whose Provision was refused for a kept-off row ends once the policy no longer keeps the row off.
// A release the farm stores meanwhile has a caller that reported what it holds judged anew.
// told are the toolchains the caller was told the farm holds.
func (h *servedHub) serveRuns(ctx context.Context, conn *farmwire.Conn, told []farmwire.Toolchain) error {
	h.connections++
	serverCtx := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &connection{
		served: h, conn: conn, mux: farmwire.NewMux(conn), ctx: ctx, serverCtx: serverCtx,
		caller:      connectionCaller(h.key, h.connections),
		reported:    make(chan struct{}),
		told:        told,
		provisioned: make(chan struct{}),
		runs:        map[uint32]*callerRun{},
	}
	h.setLive(c)
	defer h.setLive(nil)
	changed, unwatch := h.sched.watch()
	defer unwatch()
	stored, unwatchStored := h.updates.releases.watch()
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
	h.updates.leave(c)
	return err
}

// reportQueue sends the queue report at once and again each time changed signals, until the connection ends.
// It also sends it when the policy's refusal or the slots reported change.
// It closes a connection whose Provision was refused for a kept-off row once the policy no longer keeps the row off,
// so the caller connects again and its Provision is judged anew.
func (c *connection) reportQueue(changed <-chan struct{}) {
	recheck := cmp.Or(c.served.opts.PolicyRecheck, defaultPolicyRecheck)
	shortest := min(recheck, minPolicyRecheck)
	wait := recheck
	timer := time.NewTimer(wait)
	defer timer.Stop()

	var watcher *filewatch.Watcher
	var events <-chan filewatch.Event
	// watch opens the policy file's watch once its directory exists;
	// the timer covers the time before.
	watch := func() {
		path := c.served.opts.PolicyFile
		if watcher != nil || path == "" {
			return
		}
		opened, err := filewatch.Watch(filepath.Dir(path), filepath.Base(path))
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
			timer.Reset(time.Until(read.Add(shortest)))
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
// The caller then connects again,
// and its Provision is judged anew, since a connection judges one Provision only.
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

// judgeAgain holds the caller's last release report against the farm's trusted key and release as they are now.
// A caller whose key now differs from the trusted one is refused runs.
// A caller refused for its key that now matches is closed, so it connects again.
// Any other is offered the farm's release.
func (c *connection) judgeAgain() {
	c.mu.Lock()
	held, keyRefused, mismatch := c.held, c.keyRefused, c.mismatch
	c.mu.Unlock()
	if held == nil {
		return
	}
	refusal, err := c.served.updates.releases.keyRefusal(*held)
	switch judgeReport(judgeFacts{takeFailed: err != nil, refusal: refusal, keyRefused: keyRefused, mismatch: mismatch}) {
	case judgeWarn:
		netlog.Warn("farmserve: the caller's release key is not judged", "hub", c.served.key, "err", err)
	case judgeClose:
		c.conn.Close()
	case judgeRefuseKey:
		c.refuseForKey(refusal)
	case judgeOffer:
		c.offerRelease(*held)
	}
}

// refuseForKey makes the farm grant no run of the caller, whose release key differs from the trusted one, for cause.
// It closes the connection after a wait, so the caller connects again and is judged anew.
func (c *connection) refuseForKey(cause string) {
	netlog.Warn("farmserve: a caller of another release key is refused runs", "hub", c.served.key, "cause", cause)
	c.mu.Lock()
	c.keyRefused = true
	c.mu.Unlock()
	c.refuseRunsAside(cause)
	// Nothing tells the farm when its machine trusts another key.
	c.closeAt(c.served.opts.Now().Add(updateRetryAfter))
}

// control takes a frame that belongs to no run's receiver.
// It runs on the goroutine that reads every run's frames, so it never waits on a run or sends.
func (c *connection) control(frame farmwire.Frame) {
	switch frame.Type {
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
	case farmwire.FrameUpdateChunk:
		if c.incoming != nil {
			c.served.updates.receive(c.incoming, frame.Body)
		}
	case farmwire.FrameReleaseHeld:
		c.takeReleaseHeld(frame.Body)
	case farmwire.FrameReleasePush:
		c.takeReleasePush(frame.Body)
	case farmwire.FrameReleasePushChunk:
		c.receivePlugin(frame.Body)
	case farmwire.FrameReleaseFetch:
		c.sendRelease(frame.Body)
	}
}

// takeReleaseHeld takes the caller's report of the release its machine holds, named in body.
// A caller whose release key differs from the one the farm's machine trusts is granted no run from then on.
// A caller whose release the farm's is newer than is offered the farm's.
func (c *connection) takeReleaseHeld(body []byte) {
	var held farmwire.ReleaseHeld
	err := json.Unmarshal(body, &held)
	if err == nil && held.PublicKey != "" {
		_, err = releaseKey(held.PublicKey)
	}
	if err != nil {
		netlog.Warn("farmserve: ignored a release report", "hub", c.served.key, "err", err)
		return
	}
	// Recorded ahead of the judgment, so a release stored meanwhile is judged against this report.
	c.mu.Lock()
	c.held = &held
	c.mu.Unlock()
	refusal, err := c.served.updates.releases.keyRefusal(held)
	if err != nil {
		netlog.Warn("farmserve: the caller's release key is not judged", "hub", c.served.key, "err", err)
		return
	}
	if refusal != "" {
		c.refuseForKey(refusal)
	}
	c.offerRelease(held)
}

// refuseRunsAside makes the farm grant no run of the caller from now on, for cause.
// It tells the caller why without waiting for the send, since a send can block on the peer.
func (c *connection) refuseRunsAside(cause string) {
	c.mu.Lock()
	c.mismatch = cause
	c.mu.Unlock()
	c.served.running.Go(func() { c.refuseRuns(cause) })
}

// refuseRuns makes the farm grant no run of the caller from now on, for cause, and tells the caller why.
// It sends, so it never runs on the goroutine that reads the frames.
func (c *connection) refuseRuns(cause string) {
	c.mu.Lock()
	c.mismatch = cause
	c.mu.Unlock()
	c.send(farmwire.FrameProvisionState, 0, farmwire.ProvisionState{Down: cause})
}

// closeAt closes the connection at until, so the caller connects again then;
// a connection that ended first is left alone.
func (c *connection) closeAt(until time.Time) {
	wait := until.Sub(c.served.opts.Now())
	c.served.running.Go(func() {
		select {
		case <-c.served.opts.After(wait):
			c.conn.Close()
		case <-c.ctx.Done():
		}
	})
}

// beginProvision starts meeting the caller's Provision in body;
// a later one on the connection is ignored.
// A hub whose every row this machine keeps off is answered with that refusal as the down cause, with nothing provisioned.
// It does not wait for the Provision to end, since it runs on the goroutine that reads every frame.
func (c *connection) beginProvision(body []byte) {
	if c.provisionSeen {
		return
	}
	c.provisionSeen = true
	var facts provisionStartFacts
	facts.admission, facts.admissionRefusal, _ = c.admitHub()
	if down, keptOff := provisionStartRefusal(facts); keptOff {
		c.mu.Lock()
		c.keptOffRefused = true
		c.mu.Unlock()
		c.served.running.Go(func() { c.finishProvision(down) })
		return
	}
	var request farmwire.Provision
	facts.decodeErr = json.Unmarshal(body, &request)
	if down, _ := provisionStartRefusal(facts); down != "" {
		c.served.running.Go(func() { c.finishProvision(down) })
		return
	}
	c.served.rememberPackages(provisionPackages(request))
	c.mu.Lock()
	c.toolchains = append([]farmwire.Toolchain{request.Toolchain}, request.ExtraToolchains...)
	c.mu.Unlock()
	var sent []farmwire.Toolchain
	if request.SendsToolchain {
		sent = append(sent, request.Toolchain)
	}
	sent = append(sent, request.SendsExtraToolchains...)
	var streams []toolchainStream
	for _, toolchain := range sent {
		staging, spool, err := c.served.machine.openToolchainStream(toolchain)
		if err != nil {
			discardToolchainStreams(streams)
			c.toolchainSpools = nil
			facts.streamErr = err
			down, _ := provisionStartRefusal(facts)
			c.served.running.Go(func() { c.finishProvision(c.settleDistributions(down, true)) })
			return
		}
		streams = append(streams, toolchainStream{toolchain: toolchain, spool: spool, staging: staging})
		c.toolchainSpools = append(c.toolchainSpools, spool)
	}
	c.served.running.Go(func() {
		// A read of a stream waits for frames, which a lost connection never sends.
		stop := context.AfterFunc(c.ctx, func() {
			for _, stream := range streams {
				_ = stream.spool.Close()
			}
		})
		defer stop()
		down, refused := c.served.machine.provision(c.serverCtx, request, streams)
		c.finishProvision(c.settleDistributions(down, refused))
	})
}

// settleDistributions returns the down cause of a Provision that ended with down, empty for one that was met.
// refused says a toolchain distribution the caller sent was not kept.
// The connection then closes after a wait that grows with each refusal in a row, and the cause names that time.
// The caller so connects again and sends the distribution anew.
func (c *connection) settleDistributions(down string, refused bool) string {
	if !refused {
		c.served.forgetRefusedDistributions()
		return down
	}
	if c.ctx.Err() != nil {
		// The connection ended mid-stream, which says nothing of the distribution.
		return down
	}
	at := c.served.opts.Now().Add(c.served.nextDistributionWait())
	c.closeAt(at)
	return fmt.Sprintf("%s; way forward: the farm closes this caller's connection at %s, and its next connection sends the distribution again",
		down, at.UTC().Format(time.RFC3339))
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
		netlog.Warn("farmserve: the farm takes no run of a caller", "hub", c.served.key, "cause", down)
	}
	c.send(farmwire.FrameProvisionState, 0, farmwire.ProvisionState{Ready: down == "", Down: down})
}

// requestLease queues the lease request in body once the caller's Provision has ended.
// A request that arrives while earlier ones still wait joins them, so requests are queued in arrival order.
// A caller the farm refused runs is refused at once.
// The refusal follows a release key other than the trusted one or a refused push.
// It also follows the policy: serving off, a peer it does not cover, a hub the peer has not named or a row kept off.
func (c *connection) requestLease(body []byte) {
	var request farmwire.LeaseRequest
	if err := json.Unmarshal(body, &request); err != nil {
		netlog.Warn("farmserve: ignored a lease request that does not decode", "hub", c.served.key, "err", err)
		return
	}
	run := &callerRun{
		landing: request.Priority >= farmwire.LockHolderPriority, dependencies: request.Dependencies, data: request.Data,
	}
	refusal := c.admitLease(request)
	c.mu.Lock()
	if cause := cmp.Or(c.mismatch, refusal); cause != "" {
		answer := farmwire.LeaseAnswer{RunID: request.RunID, Machine: c.served.opts.Machine, Refusal: cause}
		c.mu.Unlock()
		// Sent aside, since a send can block on the peer.
		c.served.running.Go(func() { c.sendLeaseAnswer(request.RunID, answer) })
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

// queueLease hands run's request to the scheduler.
// It refuses the request when the farm takes no run of this caller or the policy no longer admits it.
// A run cancelled before the scheduler took its request has what it was granted released.
func (c *connection) queueLease(request farmwire.LeaseRequest, run *callerRun) {
	// The request's own row is judged first, since the down cause of a hub with every row kept off is its first row's.
	cause := cmp.Or(c.admitLease(request), c.down)
	if cause != "" {
		c.mu.Lock()
		current := c.runs[request.RunID] == run
		if current {
			delete(c.runs, request.RunID)
		}
		c.mu.Unlock()
		if current {
			refusal := farmwire.LeaseAnswer{RunID: request.RunID, Machine: c.served.opts.Machine, Refusal: cause}
			// Sent aside, since a send can block on the peer.
			c.served.running.Go(func() { c.sendLeaseAnswer(request.RunID, refusal) })
		}
		return
	}
	if request.Storage == "" {
		netlog.Info("farmserve: the caller's build names no storage, so its files lie in the RAM root",
			"peer", c.served.current().Peer, "hub", c.served.key)
	}
	request.Storage = c.served.storageFor(request.Storage)
	c.served.sched.request(c.caller, request, func(answer farmwire.LeaseAnswer) {
		c.mu.Lock()
		defer c.mu.Unlock()
		// A cancelled request is gone from the runs,
		// and its cancel releases what was granted.
		if c.runs[request.RunID] == run {
			c.served.running.Go(func() { c.answerLease(run, request, answer) })
		}
	})
	c.mu.Lock()
	cancelled := c.runs[request.RunID] != run
	c.mu.Unlock()
	if cancelled {
		c.served.sched.cancel(c.caller, request.RunID)
	}
}

// answerLease sends the caller the answer to run's request.
// A grant the policy no longer admits, as after a block, a forget or a dropped farm role while the request waited,
// is released and answered with the refusal.
// A grant on disk that the machine no longer allows is released too, and the request queues again, for the RAM root.
// A grant comes with a new run directory, the dependencies of the request that the peer's cache of its language lacks,
// and the trees the farm holds for the hub.
// For a request that lists data directories it says that the farm keeps their files, and which it lacks.
// It also names the CPUs the farm's runs may use now, and where the run's files lie.
func (c *connection) answerLease(run *callerRun, request farmwire.LeaseRequest, answer farmwire.LeaseAnswer) {
	answer.Machine = c.served.opts.Machine
	if answer.Granted {
		if refusal := c.admitLease(request); refusal != "" {
			c.served.sched.release(c.caller, answer.RunID)
			answer.Granted, answer.Slots, answer.Alone, answer.Refusal = false, 0, false, refusal
		}
	}
	if answer.Granted && c.served.storageFor(request.Storage) != request.Storage {
		// The machine stopped allowing disk while the request waited, so it queues again for the RAM root.
		c.served.sched.release(c.caller, answer.RunID)
		c.queueLease(request, run)
		return
	}
	var dir runDir
	stores := c.served.storesIn(request.Storage)
	if answer.Granted {
		created, err := c.newRun(stores)
		if err == nil {
			answer.MissingDependencies, err = stores.root.useDependencies(created.peer, request.Language, request.Dependencies)
			if err == nil {
				answer.MissingData, err = stores.useData(request.Data)
			}
			if err != nil {
				err = errors.Join(err, created.remove())
				created = runDir{}
			}
		}
		if err != nil {
			netlog.Warn("farmserve: a granted run got no directory", "hub", c.served.key, "err", err)
			c.served.sched.release(c.caller, answer.RunID)
			answer.Granted, answer.Slots, answer.Alone, answer.Refusal = false, 0, false, err.Error()
		} else {
			answer.Trees = stores.joinLease()
			answer.CPUs, answer.Storage = c.served.opts.CPUs(), request.Storage
			answer.MemoryRoomMB = c.served.opts.MemoryRoomMB()
			answer.KeepsData = len(request.Data) > 0
		}
		dir = created
	}

	c.mu.Lock()
	cancelled := c.runs[answer.RunID] != run
	switch {
	case cancelled:
	case answer.Granted:
		run.dir, run.stores = dir, stores
		// The caller names its commands' directories by this path, so it is the one the run's processes see.
		answer.Tree = filepath.Join(dir.view, netdirs.FarmRunTreeName)
	default:
		delete(c.runs, answer.RunID)
	}
	c.mu.Unlock()
	if cancelled {
		c.endLease(dir, stores)
		return
	}
	c.sendLeaseAnswer(answer.RunID, answer)
}

// newRun creates a run directory among those of this connection's peer in the root of stores.
// It notes in the disk root whether the hub's files lie there now.
// A run on disk has its temporary files in the RAM root when that has room for them.
func (c *connection) newRun(stores *hubStores) (runDir, error) {
	pairing := c.served.current()
	peer, err := stores.root.peer(pairing.Peer)
	if err != nil {
		return runDir{}, err
	}
	onDisk := false
	if disk := c.served.diskRoot; disk != nil {
		if onDisk = stores == c.served.disk; onDisk {
			if err := disk.holdHub(pairing.Peer, hubDirName(pairing)); err != nil {
				return runDir{}, err
			}
		} else {
			disk.leaveHub(pairing.Peer, hubDirName(pairing))
		}
	}
	run, err := peer.newRun()
	if err == nil && onDisk {
		run.temp = c.served.makeTemp(pairing.Peer)
	}
	return run, err
}

// startRun starts a session of the granted lease runID, whose tree the run's data frames then carry.
// A lease whose earlier run ended starts a follow-up run in the same directory.
// A start of a lease the farm no longer holds ends that run with no result, so the caller never waits on it.
// A start of a lease that holds no grant, or of one whose run is under way, is ignored.
func (c *connection) startRun(runID uint32, body []byte) {
	var request farmwire.RunRequest
	if err := json.Unmarshal(body, &request); err != nil {
		netlog.Warn("farmserve: a run request does not decode", "hub", c.served.key, "run", runID, "err", err)
		c.cancelRun(runID)
		// Sent aside, since a send can block on the peer.
		c.served.running.Go(func() { c.sendRunEnd(runID, farmwire.RunResult{}, false) })
		return
	}
	// A run names its toolchains by version, and uses the distributions its own caller was provisioned with.
	request.Toolchain = asProvisioned(c.toolchains, request.Toolchain)
	for i, extra := range request.ExtraToolchains {
		request.ExtraToolchains[i] = asProvisioned(c.toolchains, extra)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.runs[runID]
	if run == nil {
		// Sent aside, since a send can block on the peer.
		c.served.running.Go(func() { c.sendRunEnd(runID, farmwire.RunResult{}, false) })
		return
	}
	if run.dir.path == "" || run.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	run.cancel = cancel
	tree := newSpool(filepath.Join(run.dir.path, netdirs.FarmRunTmpName, spoolName))
	// Registered before the next frame is read, so the run's first data frame finds its receiver.
	c.mux.Register(runID, tree.receive)
	dir, root := run.dir, run.stores.root
	session := &runSession{
		dir: dir,
		launch: launch{
			binary: c.served.opts.RunnerBinary, toolchains: c.served.opts.ToolchainParent,
			standIns: c.served.opts.StandIns, steps: c.served.opts.Steps, log: run.stores.root.log, as: run.dir.peer.as,
		},
		output:       farmwire.NewRunWriter(c.conn, runID),
		dependencies: run.dependencies,
		stores:       run.dir.peer.stores,
		freeMB:       func() (int64, error) { return dir.freeMB(root) },
		after:        c.served.opts.After,
		cpus:         c.served.opts.CPUs,
		busyShare:    c.served.opts.BusyShare,
		joinShares:   func(runner int) func() float64 { return c.served.shares.join(runner, run.landing) },
		trees:        run.stores.trees,
		builds:       run.stores.builds,
		dataFiles:    run.stores.data,
		data:         run.data,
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
	c.served.running.Go(func() {
		defer cancel()
		defer tree.Close()
		c.served.machine.markToolchainsUsed(append([]farmwire.Toolchain{request.Toolchain}, request.ExtraToolchains...))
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
		c.endLease(run.dir, run.stores)
		c.served.sched.release(c.caller, runID)
	}
}

// cancelRun ends the lease runID.
// A run under way is ended,
// and its end releases what the lease holds;
// otherwise the lease's directory and slots are released at once.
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
	c.endLease(run.dir, run.stores)
	c.served.sched.cancel(c.caller, runID)
}

// endLease removes the run directory of a lease that ended and takes the lease off the hub's tree store in stores.
// A zero dir is a lease that was never granted, which holds neither.
func (c *connection) endLease(dir runDir, stores *hubStores) {
	if dir.path == "" {
		return
	}
	if err := dir.remove(); err != nil {
		netlog.Warn("farmserve: a run directory is left behind", "dir", dir.path, "err", err)
	}
	stores.trees.leaveLease()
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

// sendFrame sends frame.
// A failed send is only logged, since it leaves the caller nothing to be told.
func (c *connection) sendFrame(frame farmwire.Frame) {
	if err := c.conn.Send(frame); err != nil {
		netlog.Debug("farmserve: a frame was not sent", "hub", c.served.key, "type", frame.Type, "run", frame.RunID, "err", err)
	}
}
