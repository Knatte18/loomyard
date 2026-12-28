// serverkeeper.go keeps this machine's farm server running while the machine runs tier runs for a sender.
// It also puts in the shared release that a farm user's server did not take itself.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// releaseTakeBound is how long a server that holds no run has to take or refuse a newer release itself.
	releaseTakeBound = 10 * time.Minute
	// releaseHoldBound bounds the wait for a serving server to hold no run before a release is put in under it.
	releaseHoldBound = 30 * time.Second
	// serverTryFirst is the wait after a first failed step, which doubles to serverTryCeiling while steps fail.
	serverTryFirst   = time.Minute
	serverTryCeiling = 15 * time.Minute
)

// serverFacts is what the next step of the farm server is decided by.
type serverFacts struct {
	// farms says the machine's role runs tier runs for a sender.
	farms bool
	// serving says a server serves, and settling that one holds its socket and has written no record of itself.
	serving, settling bool
	// runs is how many runs hold the server's slots,
	// and updating says it takes an update.
	runs     int
	updating bool
	// holdsDisk says the serving server's disk root holds files of a peer.
	holdsDisk bool
	// running is the serial of the release the server runs, or ran last, 0 for none known.
	running uint64
	// refused are the releases the server refused for good.
	refused []farmwire.ReleaseRefusal
	// offered is the serial of the release the machine shares with the server, 0 for none.
	offered uint64
	// putIn is the serial of the release last put in, and failed that of the recorded failed release; 0 for none.
	putIn, failed uint64
	// waited is how long the server has held no run while it neither took nor refused the offered release.
	waited time.Duration
}

// serverStep is what is done about the farm server next.
type serverStep int

const (
	// stepLeave does nothing.
	stepLeave serverStep = iota
	// stepStop ends the server.
	stepStop
	// stepStart starts a server of the installed lym.
	stepStart
	// stepPutIn puts the offered release in and then starts the server.
	stepPutIn
)

// lacksOffered reports whether the offered release is one the server is still to get.
func (f serverFacts) lacksOffered() bool {
	return f.offered > max(f.running, f.putIn, f.failed) &&
		!slices.ContainsFunc(f.refused, func(refused farmwire.ReleaseRefusal) bool { return refused.Serial == f.offered })
}

// decideServerStep returns the next step.
// A server that holds a run is never ended.
// With no farm role, neither is one whose disk root holds files of a peer.
// A failed release keeps the farm down until a newer one is offered or its record is lifted.
func decideServerStep(facts serverFacts) serverStep {
	idle := facts.runs == 0 && !facts.updating
	switch {
	case facts.settling:
		return stepLeave
	case !facts.farms:
		if facts.serving && idle && !facts.holdsDisk {
			return stepStop
		}
		return stepLeave
	case facts.serving:
		if facts.lacksOffered() && idle && facts.waited >= releaseTakeBound {
			return stepPutIn
		}
		return stepLeave
	case facts.lacksOffered():
		return stepPutIn
	case facts.failed != 0:
		return stepLeave
	}
	return stepStart
}

// serverKeeper keeps the farm server as the peer record wants it.
// Only its look and retry methods are safe for concurrent use.
type serverKeeper struct {
	steps ServerSteps
	now   func() time.Time
	// wakes holds one pending look,
	// and fresh says that look follows a change of the peer record.
	wakes chan struct{}
	fresh atomic.Bool

	// putIn is the serial of the release last put in,
	// and unproven says no server has served it yet.
	putIn    uint64
	unproven bool
	// waitsFor is the offered release an idle server has not taken since waitsSince, 0 for none.
	waitsFor   uint64
	waitsSince time.Time
	// failures counts the failed steps in a row,
	// and next is when the next one may run.
	failures int
	next     time.Time
}

// newServerKeeper returns a keeper that acts through steps.
func newServerKeeper(steps ServerSteps) *serverKeeper {
	return &serverKeeper{steps: steps, now: time.Now, wakes: make(chan struct{}, 1)}
}

// look has the keeper look at the server once more.
func (k *serverKeeper) look() {
	select {
	case k.wakes <- struct{}{}:
	default:
	}
}

// retry has the next look act at once, whatever failed before.
func (k *serverKeeper) retry() {
	k.fresh.Store(true)
}

// keep looks at the server at each wake until ctx ends.
// A failed step is warned about once per episode.
func (k *serverKeeper) keep(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-k.wakes:
		}
		if k.fresh.Swap(false) {
			k.failures, k.next = 0, time.Time{}
		}
		if k.now().Before(k.next) {
			continue
		}
		err := k.act(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			k.failures = 0
			continue
		case k.failures == 0:
			netlog.Warn("farmserve: this machine's farm server is not as its role wants it; the peer service tries again", "err", err)
		default:
			netlog.Debug("farmserve: this machine's farm server is still not as its role wants it", "err", err)
		}
		k.next = k.now().Add(min(serverTryFirst<<min(k.failures, 10), serverTryCeiling))
		k.failures++
	}
}

// act takes the one step the server needs now.
func (k *serverKeeper) act(ctx context.Context) error {
	record, err := peerengine.ReadRecord(k.steps.Dirs)
	if err != nil || record.Mode == "" {
		return err
	}
	facts, release, err := k.gather(ctx, record)
	if err != nil {
		return err
	}
	// A server can serve a release after its start was given up on and the release recorded as failed.
	if facts.serving && facts.failed != 0 && facts.running >= facts.failed {
		if err := peerengine.LiftFailedRelease(k.steps.Dirs); err != nil {
			return err
		}
		facts.failed = 0
	}
	step := decideServerStep(facts)
	if step == stepLeave {
		return nil
	}
	if err := k.steps.ready(ctx, record.Mode); err != nil {
		return err
	}
	switch step {
	case stepStop:
		netlog.Info("farmserve: stopping the farm server, since this machine runs tier runs for no sender")
		return k.steps.Stop(ctx, record.Mode)
	case stepPutIn:
		return k.replace(ctx, record.Mode, release, facts)
	}
	return k.start(ctx, record.Mode)
}

// gather returns the facts of the server of record's mode, and the release this machine offers it.
func (k *serverKeeper) gather(ctx context.Context, record peerengine.Record) (serverFacts, sharedRelease, error) {
	dir := k.steps.statusDir(record.Mode)
	status, live, err := readPeerRuns(dir)
	if err != nil {
		return serverFacts{}, sharedRelease{}, fmt.Errorf("%w; way forward: remove that file, which the farm server writes anew", err)
	}
	facts := serverFacts{
		farms: record.Farms(), serving: live, settling: !live && answers(ctx, dir),
		running: status.Release, refused: status.Refused, putIn: k.putIn,
	}
	if live {
		facts.runs, facts.updating, facts.holdsDisk = len(status.Runs), status.Updating, status.HoldsDisk
	}
	if record.Mode == peerengine.ModeOwnUser {
		// An own-user server follows its machine's installed release itself, and starts as the installed lym.
		return facts, sharedRelease{}, nil
	}
	failed, _, err := peerengine.ReadFailedRelease(k.steps.Dirs)
	if err != nil {
		return serverFacts{}, sharedRelease{}, err
	}
	release, err := k.steps.offered()
	if err != nil {
		return serverFacts{}, sharedRelease{}, err
	}
	facts.failed, facts.offered = failed.Serial, release.serial
	switch {
	case !live || !facts.lacksOffered() || facts.runs > 0 || facts.updating:
		k.waitsFor = 0
	case k.waitsFor != release.serial:
		k.waitsFor, k.waitsSince = release.serial, k.now()
	default:
		facts.waited = k.now().Sub(k.waitsSince)
	}
	return facts, release, nil
}

// replace puts release in for the farm user's server and starts it.
// A serving server first grants no more runs, and is left as it is when it still holds one.
// A release the login refuses leaves the farm on the lym it holds.
// That lym is then started unless its release is recorded as failed.
func (k *serverKeeper) replace(ctx context.Context, mode peerengine.Mode, release sharedRelease, facts serverFacts) error {
	if facts.serving {
		bounded, cancel := context.WithTimeout(ctx, releaseHoldBound)
		defer cancel()
		resume, err := FarmServer{StatusDirs: []string{k.steps.statusDir(mode)}}.HoldRuns(bounded)
		if err != nil {
			return fmt.Errorf("release %d is not put in under a serving farm server: %w", release.serial, err)
		}
		defer resume()
	}
	netlog.Info("farmserve: putting a release in for the farm user's server", "serial", release.serial, "serving", facts.serving)
	err := k.steps.putIn(ctx, release)
	if err != nil {
		refused := fmt.Errorf("release %d is not put in for the farm user: %w", release.serial, err)
		if errors.Is(err, errNoLogin) || facts.failed != 0 {
			return refused
		}
		return errors.Join(refused, k.start(ctx, mode))
	}
	k.putIn, k.unproven, k.waitsFor = release.serial, true, 0
	return k.start(ctx, mode)
}

// start starts the server.
// The first server of a release that was put in lifts any failed release once it serves.
// One that fails to start records its release as failed, unless a retry was asked for during the start.
func (k *serverKeeper) start(ctx context.Context, mode peerengine.Mode) error {
	before, err := peerengine.ReadLiftMark(k.steps.Dirs)
	if err != nil {
		return err
	}
	err = k.steps.Start(ctx, mode)
	switch {
	case err == nil && !k.unproven:
		return nil
	case err == nil:
		k.unproven = false
		return peerengine.LiftFailedRelease(k.steps.Dirs)
	case !k.unproven || errors.Is(err, errNoLogin) || ctx.Err() != nil:
		return err
	}
	failed := peerengine.FailedRelease{Serial: k.putIn, Cause: err.Error()}
	recorded, recordErr := peerengine.RecordFailedRelease(k.steps.Dirs, failed, before)
	if recordErr != nil {
		return errors.Join(err, recordErr)
	}
	// Once the record is lifted, the release counts as one the farm still lacks.
	k.putIn, k.unproven = 0, false
	if !recorded {
		return fmt.Errorf("the farm server of release %d did not start, and is tried again as asked for meanwhile: %w", failed.Serial, err)
	}
	return fmt.Errorf("the farm server of release %d did not start, and the farm stays down: %w", failed.Serial, err)
}
