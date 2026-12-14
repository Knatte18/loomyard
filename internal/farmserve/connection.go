// connection.go serves the leases and runs that travel over one held connection.

package farmserve

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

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

	// mu guards runs, waiting, mismatch and the fields of each run.
	mu   sync.Mutex
	runs map[uint32]*callerRun
	// waiting are the lease requests that arrived before provisioned closed and are not yet queued, in arrival order.
	waiting []waitingLease
	// mismatch says why the farm grants no run of the caller, whose build differs from the farm's; empty while it may.
	mismatch string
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
// It sends the queue report at once and again whenever the scheduler's holders or queue change.
func (d *dialer) serveRuns(ctx context.Context, conn *farmwire.Conn) error {
	d.connections++
	serverCtx := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &connection{
		dialer: d, conn: conn, mux: farmwire.NewMux(conn), ctx: ctx, serverCtx: serverCtx,
		caller:      fmt.Sprintf("%s#%d", d.hub, d.connections),
		provisioned: make(chan struct{}),
		runs:        map[uint32]*callerRun{},
	}
	changed, unwatch := d.sched.watch()
	defer unwatch()
	var reporting sync.WaitGroup
	reporting.Go(func() {
		for {
			c.send(farmwire.FrameQueueReport, 0, d.sched.report())
			select {
			case <-ctx.Done():
				return
			case <-changed:
			}
		}
	})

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
	d.updates.leave(c)
	return err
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
	}
}

// requestUpdate takes the caller's request to update the farm to the build its body names; a later one is ignored.
// A caller of another build than the farm's is granted no run from then on.
// The farm takes its binary when it can, and otherwise tells the caller why it takes no run of it.
func (c *connection) requestUpdate(body []byte) {
	if c.updateSeen {
		return
	}
	c.updateSeen = true
	var request farmwire.UpdateRequest
	if err := json.Unmarshal(body, &request); err != nil || !farmwire.IsHex256(request.SHA256) {
		logger.Warn("farmserve: ignored an update request that names no SHA-256", "hub", c.dialer.hub, "err", err)
		return
	}
	own := c.dialer.opts.BuildID
	if request.SHA256 == own {
		return
	}
	c.mu.Lock()
	c.mismatch = fmt.Sprintf("the farm runs lymfarm build %s and the caller's is build %s, so it grants the caller no run; "+
		"way forward: the farm takes the caller's build once its active runs end", shortBuild(own), shortBuild(request.SHA256))
	c.mu.Unlock()
	incoming, refusal := c.dialer.updates.begin(c, request.SHA256)
	if refusal != "" {
		logger.Warn("farmserve: a caller of another build is refused its update", "hub", c.dialer.hub, "cause", refusal)
		// Sent aside, since a send can block on the peer.
		c.dialer.running.Go(func() { c.refuseRuns(refusal) })
		return
	}
	c.incoming = incoming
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
// The work runs aside, since this runs on the goroutine that reads every frame.
func (c *connection) beginProvision(body []byte) {
	if c.provisionSeen {
		return
	}
	c.provisionSeen = true
	var request farmwire.Provision
	if err := json.Unmarshal(body, &request); err != nil {
		c.dialer.running.Go(func() {
			c.finishProvision(fmt.Sprintf("the caller's provision request does not decode: %v; "+
				"way forward: run `lym gate farm pair` on the hub's machine, which hands the farm a fresh pairing over SSH", err))
		})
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
			c.dialer.running.Go(func() {
				c.finishProvision(fmt.Sprintf("the farm takes no toolchain distribution from the caller: %v", err))
			})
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
		logger.Warn("farmserve: the farm takes no run of a caller", "hub", c.dialer.hub, "cause", down)
	}
	c.send(farmwire.FrameProvisionState, 0, farmwire.ProvisionState{Ready: down == "", Down: down})
}

// requestLease queues the lease request in body once the caller's Provision has ended.
// A request that arrives while earlier ones still wait joins them, so requests are queued in arrival order.
// A caller of another build than the farm's is refused at once.
func (c *connection) requestLease(body []byte) {
	var request farmwire.LeaseRequest
	if err := json.Unmarshal(body, &request); err != nil {
		logger.Warn("farmserve: ignored a lease request that does not decode", "hub", c.dialer.hub, "err", err)
		return
	}
	run := &callerRun{dependencies: request.Dependencies}
	c.mu.Lock()
	if c.mismatch != "" {
		refusal := farmwire.LeaseAnswer{RunID: request.RunID, Machine: c.dialer.opts.Machine, Refusal: c.mismatch}
		c.mu.Unlock()
		// Sent aside, since a send can block on the peer.
		c.dialer.running.Go(func() { c.send(farmwire.FrameLeaseAnswer, request.RunID, refusal) })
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

// queueLease hands run's request to the scheduler, or refuses it when the farm takes no run of this caller.
// A run cancelled before the scheduler took its request has what it was granted released.
func (c *connection) queueLease(request farmwire.LeaseRequest, run *callerRun) {
	if c.down != "" {
		c.mu.Lock()
		current := c.runs[request.RunID] == run
		if current {
			delete(c.runs, request.RunID)
		}
		c.mu.Unlock()
		if current {
			refusal := farmwire.LeaseAnswer{RunID: request.RunID, Machine: c.dialer.opts.Machine, Refusal: c.down}
			// Sent aside, since a send can block on the peer.
			c.dialer.running.Go(func() { c.send(farmwire.FrameLeaseAnswer, request.RunID, refusal) })
		}
		return
	}
	c.dialer.sched.request(c.caller, request, func(answer farmwire.LeaseAnswer) {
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
// A grant comes with a new run directory, the dependencies of the request that the root's cache of its language lacks,
// and the trees the hub's tree store holds.
func (c *connection) answerLease(run *callerRun, request farmwire.LeaseRequest, answer farmwire.LeaseAnswer) {
	answer.Machine = c.dialer.opts.Machine
	var dir runDir
	if answer.Granted {
		created, err := c.dialer.root.newRun()
		if err != nil {
			logger.Warn("farmserve: a granted run got no directory", "hub", c.dialer.hub, "err", err)
			c.dialer.sched.release(c.caller, answer.RunID)
			answer.Granted, answer.Slots, answer.Refusal = false, 0, err.Error()
		} else {
			answer.MissingDependencies = missingDependencies(request.Language, c.dialer.root.dir, request.Dependencies)
			markHeldDependenciesUsed(request.Language, c.dialer.root.dir, request.Dependencies, answer.MissingDependencies)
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
		answer.Tree = filepath.Join(dir.path, lymdirs.FarmRunTreeName)
	default:
		delete(c.runs, answer.RunID)
	}
	c.mu.Unlock()
	if cancelled {
		c.endLease(dir)
		return
	}
	c.send(farmwire.FrameLeaseAnswer, answer.RunID, answer)
}

// startRun starts a session of the granted lease runID, whose tree the run's data frames then carry.
// A lease whose earlier run ended starts a follow-up run in the same directory.
// A start of a lease the farm no longer holds ends that run with no result, so the caller never waits on it.
// A start of a lease that holds no grant, or of one whose run is under way, is ignored.
func (c *connection) startRun(runID uint32, body []byte) {
	var request farmwire.RunRequest
	if err := json.Unmarshal(body, &request); err != nil {
		logger.Warn("farmserve: a run request does not decode", "hub", c.dialer.hub, "run", runID, "err", err)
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
	tree := newSpool(filepath.Join(run.dir.path, lymdirs.FarmRunTmpName, spoolName))
	// Registered before control returns, so the run's first data frame finds its receiver.
	c.mux.Register(runID, tree.receive)
	session := &runSession{
		dir: run.dir,
		launch: launch{
			binary: c.dialer.opts.RunnerBinary, toolchains: c.dialer.opts.ToolchainParent,
			standIns: c.dialer.opts.StandIns, steps: c.dialer.opts.Steps, log: c.dialer.root.log,
		},
		output:       farmwire.NewRunWriter(c.conn, runID),
		dependencies: run.dependencies,
		root:         c.dialer.root.dir,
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
		logger.Warn("farmserve: a run directory is left behind", "dir", dir.path, "err", err)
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
			logger.Warn("farmserve: a run's result does not fit a frame and is dropped", "run", runID, "bytes", len(encoded))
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
		logger.Debug("farmserve: a frame was not sent", "hub", c.dialer.hub, "type", frame.Type, "run", frame.RunID, "err", err)
	}
}
