// loop.go implements dobby's daemon loop, which holds the lock for one dobby per beam worktree.
// It also handles the owner exit, the sleep watch, and the binary check between ticks.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

const (
	// wakeFloor is the shortest gap between two wakes of the loop, ticks coalescing events and timers alike to it.
	wakeFloor = time.Second
	// idleCeiling is the longest the timer waits while no run is in flight.
	idleCeiling = time.Minute
	// heartbeatInterval is the gap after which the next tick writes a heartbeat line, so a dead dobby shows in its log.
	heartbeatInterval = 10 * time.Minute
)

// ErrDobbyRunning is returned when another dobby holds this worktree's lock.
var ErrDobbyRunning = errors.New("dobby: another dobby holds this worktree's lock")

// TickInput carries what one tick tells the per-tick work.
type TickInput struct {
	// Now is the tick's wall time.
	Now time.Time
	// Listed reports whether ListedRuns names every run the dobby has.
	// It is false for a tick that did not schedule, and for one whose listing left out a run the last one held.
	Listed bool
	// ListedRuns holds the slugs of the listed runs, those that do not read or are set aside included.
	// It is empty while Listed is false.
	ListedRuns []string
}

// WatchChanges is what the file watch saw change since it was last asked.
type WatchChanges struct {
	// All reports whether anything changed that may touch every run.
	// That is a change of `board.json`, the pause records, the hibernate request or the runs directory.
	All bool
	// Slugs names the runs whose own status files changed, batten's or the child's.
	Slugs []string
}

// reexecLockWait is how long a re-exec waits for the dobby lock, which the process it replaced releases as it execs.
const reexecLockWait = 10 * time.Second

// stoppedWayForward ends the log line and the notice of a dobby that stopped on an error.
const stoppedWayForward = "; way forward: fix the cause, then run lym beam start"

// ReadsAsReexec reports whether the state record at statePath names pid as the dobby that last recorded itself.
// The record matches when its start ticks equal startTicks, or it holds none.
// A record with none, as an older binary writes it, matches on pid alone:
// the first start onto a binary that writes start ticks reads as a re-exec,
// and so does a fresh dobby that reused such a record's pid after a reboot.
// A directory that does not exist, or a record that is absent, reads as false, and nothing is created.
func ReadsAsReexec(statePath string, pid int, startTicks string) (bool, error) {
	if _, err := os.Stat(filepath.Dir(statePath)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	record, found, err := ReadState(statePath)
	if err != nil {
		return false, err
	}
	return found && record.PID == pid && (record.StartTicks == "" || record.StartTicks == startTicks), nil
}

// Run drives one dobby for geom until ctx ends, its worktree is gone or another machine owns the beam.
// A start that reads as a re-exec waits Deps.ReexecLockWait for geom.LockPath.
// Any other start is fresh and waits Deps.FreshLockWait.
// Run returns ErrDobbyRunning when another dobby still holds the lock.
// It reads the beam's owner at start and on every probe tick.
// While an adopt in flight on this machine covers a beam another machine owns, the dobby stays up and schedules nothing.
// Otherwise it hands such a beam over, and returns nil, logging why, once the hand-over's archive succeeds.
// A start that does not read as a re-exec owes every run a full pass; a re-exec owes none.
// Every start but a dev build's, a re-exec's included, adds the hub's desktop launcher when this machine owns the beam.
// A tick that fails is logged once per episode and the loop goes on; a cancelled context ends it after the tick in flight.
// Every way the dobby ends leaves a line in the log,
// and an error after a re-exec posts a notice.
func Run(ctx context.Context, geom Geometry, deps Deps) error {
	return newDaemon(geom, deps).serve(ctx)
}

// newDaemon returns a dobby over geom and deps that has not started, its start time read from deps.
func newDaemon(geom Geometry, deps Deps) *daemon {
	return &daemon{
		geom: geom, deps: deps, probe: deps.ProbeInterval, started: deps.Now(),
		flights: map[string]flight{}, childSeen: map[string]time.Time{}, wasCovered: map[string]bool{}, liftPending: map[string]bool{},
		handedOver: map[string]bool{}, pausedSettled: map[string]bool{},
	}
}

// serve runs the dobby until it ends and releases its lock.
// An error it ends on is logged, and noticed after a re-exec.
func (d *daemon) serve(ctx context.Context) error {
	geom, deps := d.geom, d.deps
	defer d.releaseLock()
	if d.probe < wakeFloor {
		logger.Warn("dobbyengine: the probe interval is below the floor and is floored", "key", "notice_probe_s", "floor", wakeFloor, "configured", d.probe)
		d.probe = wakeFloor
	}
	d.startTicks = deps.ownStartTicks()
	reexec, err := ReadsAsReexec(geom.StatePath, os.Getpid(), d.startTicks)
	if err != nil {
		d.logOwn(deps.Now(), "dobby: stopped on error: "+err.Error()+stoppedWayForward)
		return err
	}
	d.keptNoticeOwed = !reexec
	err = d.run(ctx, reexec)
	if err != nil && !errors.Is(err, ErrDobbyRunning) {
		d.logOwn(deps.Now(), "dobby: stopped on error: "+err.Error()+stoppedWayForward)
		if reexec {
			d.post(ctx, fmt.Sprintf("%s: the dobby stopped on an error after a re-exec: %v%s", geom.WorktreeName, err, stoppedWayForward))
		}
	}
	return err
}

// run takes the lock, records the start and drives the loop;
// reexec tells whether the start reads as a re-exec.
func (d *daemon) run(ctx context.Context, reexec bool) error {
	wait := lockWait(reexec, d.deps.FreshLockWait, d.deps.ReexecLockWait)
	if err := os.MkdirAll(filepath.Dir(d.geom.LockPath), 0o755); err != nil {
		return err
	}
	held, acquired, err := lock.AcquireWriteLockWithin(d.geom.LockPath, wait)
	if err != nil {
		return err
	}
	if !acquired {
		d.logOwn(d.deps.Now(), "dobby: start refused: another dobby holds the lock")
		if reexec {
			d.postRefusedReexec(ctx)
		}
		return ErrDobbyRunning
	}
	held.MarkLasting()
	d.held = held

	if d.deps.Locked != nil {
		if err := d.deps.Locked(); err != nil {
			return err
		}
	}
	d.confine(d.deps.Now())
	if err := d.recordStart(); err != nil {
		return err
	}
	d.logOwn(d.deps.Now(), StartLine(reexec, os.Getpid(), d.deps.Build, d.deps.BuildModified))
	d.addLauncher()
	release := gitexec.HoldHostWaitsUnslept()
	d.heartbeat(d.deps.Now(), nil)
	release()

	var events <-chan struct{}
	if d.deps.Watch != nil {
		watched, changed, closeWatch, err := d.deps.Watch()
		if err != nil {
			logger.Warn("dobbyengine: the file watch did not open; the timer alone drives the loop", "error", err)
		} else {
			events, d.changed = watched, changed
			defer closeWatch()
		}
	}
	return d.loop(ctx, events)
}

// daemon is one running dobby: its geometry and seams, and what the loop remembers between ticks.
type daemon struct {
	goalMemory
	tidyMemory
	agentLines
	geom Geometry
	deps Deps
	// probe is the floored probe interval.
	probe time.Duration
	// startTicks is this process's start time, written beside every pid the dobby records.
	startTicks string
	// cgroup is the cgroup Deps.Confine left this process in, "" when it named none.
	cgroup string
	// started is when this process started; a report mark made fresh lists the events stamped from it.
	started time.Time
	// reportFailures guards the batched report's reads, posts and mark writes by step.
	reportFailures logger.EpisodeSet
	// piecerFailures guards the piecer's state reads, starts and record writes by step.
	piecerFailures logger.EpisodeSet
	// held is the dobby lock once taken, nil before.
	held *lock.FileLock
	// loggedRuns holds the label last logged for each listed run, by slug, in memory only.
	loggedRuns map[string]string
	// primeOwed reports that a heartbeat failed to read the runs, so the next listing records labels silently.
	primeOwed bool
	// lastHeartbeat is when the last heartbeat line was written.
	lastHeartbeat time.Time
	// tickFailLogged and ownerUnreadable report whether the standing failure episode of the ticks or the owner read has logged its line.
	tickFailLogged  bool
	ownerUnreadable bool
	// taskLimitHeld reports whether the cgroup task limit held the last start the start step tried.
	taskLimitHeld bool
	// hubCapHeld reports whether beam.hub_max_runs held the last start or parked run's resume the dobby tried.
	hubCapHeld bool
	// hubRead is the failure episode of the read of the hub's runs in flight.
	// The start step and the resume of parked runs share it.
	hubRead logger.Episode
	// adoptHolds reports whether the last probe tick read the beam owned elsewhere under an adopt in flight here.
	adoptHolds bool
	// lastBoltPull is when the probe last pulled Bolt, and boltPull is the failure episode of those pulls.
	lastBoltPull time.Time
	boltPull     logger.Episode
	// archiveFailures is the failure episode of the hand-over's archive; archiveFailing reports whether its line was logged.
	archiveFailures logger.Episode
	archiveFailing  bool
	// catchUpOwed reports whether the catch-up from origin is owed, which holds every scheduling step until it succeeds.
	catchUpOwed bool
	// catchUpNext is the earliest time of the next try of an owed catch-up, and catchUpDelay the delay that try followed.
	catchUpNext  time.Time
	catchUpDelay time.Duration
	// catchUpReason is the failure class whose line the log last carried, empty when the catch-up stands clear.
	catchUpReason string
	// catchUpNoticed holds the failure classes whose notice went out this episode.
	catchUpNoticed map[string]bool
	// catchUpDetached holds the slugs whose detached code worktree the last successful catch-up reported.
	catchUpDetached map[string]bool
	// catchUpSuccesses counts the catch-ups from origin that succeeded in this process.
	catchUpSuccesses int
	// originStops holds, by slug, the last first pass the catch-up was owed for, in memory only.
	originStops map[string]originStop
	// handedOver holds the slugs whose hand-over verdict already owed the catch-up, until they stop answering hand over.
	handedOver map[string]bool
	// syncFailures is the failure episode of the bolt-hold sync; syncFailing reports whether its line was logged.
	syncFailures logger.Episode
	syncFailing  bool

	sleepWatch pauserecord.SleepWatch
	owesAll    bool
	inFlight   bool
	probeDue   bool
	lastProbe  time.Time
	lastTick   time.Time
	failures   logger.Episode
	ownerRead  logger.Episode
	moveStands logger.Episode
	// frontFailures is the failure episode of the front settle step;
	// frontNoticed reports whether its notice went out.
	frontFailures logger.Episode
	frontNoticed  bool
	// landRead and landPost are the failure episodes of each beam's landing reading and landing notice, keyed by beam.
	landRead logger.EpisodeSet
	landPost logger.EpisodeSet
	// drivenRead is the failure episode of the list of the root-driven beams this dobby lands.
	drivenRead logger.Episode
	// readyRead and readyPost are the failure episodes of the ready record's read and of the member notices a beam owes.
	readyRead logger.Episode
	readyPost logger.Episode
	// lanePost is the failure episode of the notices of dry fast-lane projects.
	lanePost logger.Episode
	// describePullRequest is the failure episode of the description rewrite's read of a beam's landing record.
	// It is keyed by beam.
	describePullRequest logger.EpisodeSet
	// drivenDescribeRead is the failure episode of the description rewrite's list of the root-driven beams this dobby drives.
	drivenDescribeRead logger.Episode
	// drivenDescribeSeams is the failure episode of each root-driven beam's rewrite seams, keyed by beam.
	drivenDescribeSeams logger.EpisodeSet
	// drivenDescribers holds, by strand, each describer agent of a driven beam that this process knows and has not stopped.
	drivenDescribers map[string]drivenDescriber
	// describeFailures is the failure episode of the description step, whose error never holds the steps after it.
	describeFailures logger.Episode
	// tidyFailures is the failure episode of the board-tidy step, whose error never holds the steps after it.
	tidyFailures logger.Episode
	// reflectFailures is the failure episode of the friction reflection step, whose error never holds the steps after it.
	reflectFailures logger.Episode
	// landNoticeLookup guards each run's beam.land_notice lookup by its slug.
	landNoticeLookup logger.EpisodeSet
	// landNoticePosts guards each owed landing notice's post by its slug.
	landNoticePosts logger.EpisodeSet
	// watchRecordFailed reports that the tick's run watch step could not read or write the state record.
	watchRecordFailed bool
	// watchLevelReads guards each run's beam.run_watch lookup by its slug, and watchPosts each owed watch line's post.
	watchLevelReads logger.EpisodeSet
	watchPosts      logger.EpisodeSet
	// gateHoldReads guards each read of the gate-hold check, and gateHoldPosts each run's notice and its record.
	gateHoldReads logger.EpisodeSet
	gateHoldPosts logger.EpisodeSet
	// listedRuns is the run listing of the tick's pass step, done runs included.
	listedRuns []RunView
	// unreadRuns holds the runs the pass step listed that do not read or are set aside, which listedRuns and runs lack.
	unreadRuns []RunView
	// listingKept reports whether listedRuns holds the listing of the last tick, which then scheduled,
	// so the next tick may read again only the runs that changed.
	listingKept bool
	// listingShort reports whether the tick's listing left out a run the last one held, so it may not be whole.
	listingShort bool
	// kept holds the other readings made since every run was last listed.
	kept keptReadings
	// writtenListing is the listing the listing record last received, and listingWritten whether that write succeeded.
	writtenListing []RunView
	listingWritten bool
	// listingWrite is the failure episode of the listing record's writes.
	listingWrite logger.Episode
	// changed takes what the file watch saw change since its last call; nil while no watch is open.
	changed func() WatchChanges
	// landed is the slugs whose landing the tick's landing count read, nil while Deps.Landings is nil.
	landed []string
	// doneRunClears guards each failing clear of a done run by its slug.
	doneRunClears logger.EpisodeSet
	// parkCloses guards each failing close of a parked run by its slug.
	parkCloses logger.EpisodeSet
	// parkCapNotices guards each failing post or record of a parked run's resume-cap notice by its slug.
	parkCapNotices logger.EpisodeSet
	// parkRemovedNotices guards each failing post of a parked run's removed-project notice by its slug.
	parkRemovedNotices logger.EpisodeSet

	// tickCtx is the context of the tick in flight, for the seams a pass exit reaches.
	tickCtx context.Context
	// busy reports whether any run is in flight, could be given a pass on the next probe tick, or has its child driving.
	busy bool
	// flights holds the passes spawned that have not exited, by slug.
	flights map[string]flight
	// exitsRead holds the pass exits read and not yet planned, by slug.
	exitsRead map[string]passEnd
	// childSeen holds the last child status modification time read, by slug.
	childSeen map[string]time.Time
	// wasCovered holds whether a pause covered the run at the last tick, by slug.
	wasCovered map[string]bool
	// liftPending holds the runs whose covering pause lifted and which have not been given a pass since.
	liftPending map[string]bool
	// runs is the listing of the tick in flight.
	runs []RunView
	// deliveries holds the attempts to post each run notice not yet posted, by slug and episode key, in memory only.
	deliveries map[string]*noticeDelivery
	// noticeFailures guards each run notice read by its slug and seam: Warn at the first failure, Debug while it repeats, Info at recovery.
	noticeFailures logger.EpisodeSet
	// lastWaitCheck is when the waits were last checked.
	lastWaitCheck time.Time
	// lastReminders holds when each wait was last reminded of, by slug, in memory only.
	lastReminders map[string]time.Time
	// lastPostReminders holds when each open knock-off post was last reminded of, by slug and key, in memory only.
	lastPostReminders map[string]time.Time
	// knockOffFailures guards the knock-off posts' reads and orch sends by slug and seam, or by a `|`-prefixed name.
	knockOffFailures logger.EpisodeSet
	// quietRuns holds, by slug, the newest agent activity of each run the run notices found quiet on this probe tick.
	quietRuns map[string]time.Time
	// atWorkRuns holds the slugs the run notices found at work on this probe tick:
	// a verify or gate process of the run live, or an agent mid-turn.
	atWorkRuns map[string]bool
	// unjudgedWork holds the slugs whose driver read dead on this probe tick, so their work was not read.
	unjudgedWork map[string]bool
	// unreadQuiet holds the slugs whose quiet finding could not be judged on this probe tick, since a read it needs failed.
	unreadQuiet map[string]bool
	// rowAgents holds, by slug, the agent the run notices read with the newest activity on this probe tick:
	// the one holding the row, which the dobby's nudge goes to.
	rowAgents map[string]string
	// medians are the timing medians this process computed, nil before it computed any.
	// mediansTried is when it last tried to compute them.
	medians      *TimingMediansState
	mediansTried time.Time
	// waitFailures guards the wait reads by slug or `|`-prefixed name: Warn first, Debug while it repeats, Info on recovery.
	waitFailures logger.EpisodeSet
	// lastHoldCheck is when the holds were last checked.
	lastHoldCheck time.Time
	// holdFailures guards the hold reminders' reads, writes and lifts by slug and step, or by a `|`-prefixed name.
	holdFailures logger.EpisodeSet
	// teardown is the teardown of leftover pairs in flight, nil when none is.
	teardown *leftoverTeardown
	// leftoverRetries holds, by slug, when each leftover pair's teardown may start next, in memory only.
	leftoverRetries map[string]leftoverRetry
	// keptNoticeOwed reports whether this fresh start still owes its one notice of the kept pairs.
	keptNoticeOwed bool
	// pausedSettled holds the slugs of the paused runs whose restore succeeded in this process.
	// pausedRestores guards each failing restore by its slug.
	pausedSettled  map[string]bool
	pausedRestores logger.EpisodeSet
	// orphansRead reports whether a probe tick of this process read the orphan pairs, and orphansDue the due ones it found.
	orphansRead bool
	orphansDue  []string
	// orphanFailures is the failure episode of the orphan read, the orphan notice and the record of orphan pairs.
	orphanFailures logger.Episode
	// pushSummaryFailures is the failure episode of the push summary's reads and posts.
	pushSummaryFailures logger.Episode
	// intakeReads, concludeFailures and triageFailures are the intake and triage steps' failure episodes:
	// intakeReads covers the intake step's reads and writes, triageFailures the triage step's reads, writes and line.
	// concludeFailures covers the intake conclusion, and triageAgentFailures the triage agent's.
	// moduleFailures covers the module's tick, and triageDrops the lines whose agent's start left out every note.
	intakeReads              logger.Episode
	concludeFailures         logger.Episode
	moduleFailures           logger.Episode
	triageDrops              logger.Episode
	triageFailures           logger.Episode
	triageAgentFailures      logger.Episode
	triageHandOnPostedStrand string
	// intakeMarkReads is the failure episode of the triage step's read of the intake record.
	intakeMarkReads logger.Episode
	// cacheTrim delivers the outcome of the build cache trim in flight, nil when none is; cacheTrimFailures guards its step.
	cacheTrim         <-chan cacheTrimOutcome
	cacheTrimFailures logger.Episode
	// The times are when the hub's logins were last kept and the engine versions and the farms' runs last read;
	// the episodes guard those steps.
	lastLoginKeep         time.Time
	loginKeepFailures     logger.Episode
	lastVersionRead       time.Time
	engineVersionFailures logger.Episode
	lastFarmThreadRead    time.Time
	farmThreadFailures    logger.Episode
	// heldLockFailures is the failure episode of the watch of the hub's held locks.
	heldLockFailures logger.Episode
	// lastReportRemoval is when the old agent reports were last removed, and reportRemovalFailures guards that step.
	lastReportRemoval     time.Time
	reportRemovalFailures logger.Episode
	// lastRecurCheck is when the recurring filing last ran, and recurFailures guards that step.
	lastRecurCheck time.Time
	recurFailures  logger.Episode
	// actionSettleFailures, actionReportFailures and actionStartFailures guard the parts of the action step.
	actionSettleFailures, actionReportFailures, actionStartFailures logger.Episode
	// boltSquash delivers the outcome of the board squash in flight, nil when none is; boltSquashFailures guards its step.
	boltSquash         <-chan dailyJobResult
	boltSquashFailures logger.Episode
	// archiveTagExpiry delivers the outcome of the expiry in flight, nil when none is; the failures field guards its step.
	archiveTagExpiry         <-chan dailyJobResult
	archiveTagExpiryFailures logger.Episode
	// passesHeld reports that the tick starts no pass, since a re-exec waits for the passes in flight:
	// a replaced binary's, or the one a panicked or given-up pass owes.
	// reexecFailed reports that the binary check's re-exec failed.
	// A replaced binary then holds no pass in this process.
	// reexecFailedSinceAction reports that a binary check's re-exec failed since the last action started.
	// reexecHeldSince is when a replaced binary's hold on the passes started, zero while the binary reads unchanged.
	// reexecHoldLifted reports that this hold reached its bound and its line was logged.
	passesHeld              bool
	reexecFailed            bool
	reexecFailedSinceAction bool
	reexecHeldSince         time.Time
	reexecHoldLifted        bool
	// panicRecovery is what the dobby keeps of the passes that panicked or were given up.
	panicRecovery
	cutOffStartMemory
	creel creelKeep
	camp  campKeep
	// heldExits holds, by slug, the exit of a pass whose run's next pass a hold refused, until that run is given a pass.
	// It holds too the exit read on a tick whose run does not read or is set aside, until a tick plans that run.
	heldExits map[string]passEnd
}

// releaseLock releases the dobby lock when it is held.
func (d *daemon) releaseLock() {
	if d.held != nil {
		_ = d.held.Release()
		d.held = nil
	}
}

// logOwn writes one line to the dobby's log, stamped with at, rotating the file only while this dobby holds its lock.
func (d *daemon) logOwn(at time.Time, text string) {
	if d.deps.Log != nil {
		d.deps.Log(d.geom.LogPath, at.UTC().Format(time.RFC3339)+" "+text, d.held != nil)
	}
}

// post sends one line through the Notice seam and reports whether it went out;
// a failed post is logged at Warn.
func (d *daemon) post(ctx context.Context, line string) bool {
	if d.deps.Notice == nil {
		return false
	}
	if err := d.deps.Notice(ctx, line); err != nil {
		logger.Warn("dobbyengine: a dobby notice was not posted", "worktree", d.geom.WorktreeName, "error", err)
		return false
	}
	return true
}

// recordStart reads the state record under the held lock and records this process as the dobby.
// A start under the recorded pid and start ticks owes nothing, one under the recorded pid with no ticks a full pass,
// and any other the catch-up from origin and a full pass.
// A re-exec follows no absence, so it owes the catch-up only while the record holds a wait, which only a success clears.
// A fresh start keeps a front fault or failed catch-up wait only if told; any other counts from its own failure.
// It also records that no task is starting, since the first passes of the process before it ended with that process.
func (d *daemon) recordStart() error {
	record, found, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	// A recorded wait is a catch-up that has not succeeded,
	// and a re-exec forgets that it is owed.
	if record.CatchUp != nil {
		d.oweRecordedCatchUp(record.CatchUp)
	}
	own := found && record.PID == os.Getpid()
	if own && record.StartTicks == d.startTicks {
		return d.recordCgroup(record)
	}
	d.owesAll = true
	if own && record.StartTicks == "" {
		return UpdateState(d.geom.StatePath, func(s *State) error {
			s.StartTicks = d.startTicks
			if d.cgroup != "" {
				s.Cgroup = d.cgroup
			}
			return nil
		})
	}
	now := d.deps.Now()
	if found {
		d.logPreviousEnd(now, record)
	}
	d.oweCatchUp()
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.PID, s.StartTime, s.StartTicks, s.Cgroup = os.Getpid(), now.UTC().Format(time.RFC3339), d.startTicks, d.cgroup
		s.CatchUp, s.FrontFault = toldCatchUpFailure(s.CatchUp), toldFrontFault(s.FrontFault)
		for slug, start := range s.Starts {
			start.Starting = false
			s.Starts[slug] = start
		}
		return nil
	})
}

// loop ticks and waits until ctx ends, the worktree is gone or another machine owns the beam.
func (d *daemon) loop(ctx context.Context, events <-chan struct{}) error {
	var wait time.Duration
	woke := true
	for ctx.Err() == nil {
		if d.wake(ctx) {
			return nil
		}
		if ctx.Err() != nil {
			break
		}
		wait = nextWait(wait, d.inFlight, woke)
		if wait == 0 {
			wait = d.probe
		}
		wait = max(wait, d.probe, wakeFloor)
		woke = d.sleep(ctx, wait, events)
	}
	d.logOwn(d.deps.Now(), "stop: the context ended")
	return nil
}

// wake does the work of one wake of the loop, from the probe to the binary check, and reports whether the dobby ended.
// Meanwhile every remote call of the process, one of a pass in flight included, refuses a standing host wait.
func (d *daemon) wake(ctx context.Context) (ended bool) {
	defer gitexec.HoldHostWaitsUnslept()()
	if d.worktreeGone() {
		d.exitWorktreeGone()
		return true
	}
	d.recallDrivenDescribers()
	now := d.deps.Now()
	d.probeDue = d.lastProbe.IsZero() || now.Sub(d.lastProbe) >= d.probe
	if d.probeDue {
		d.lastProbe = now
		d.pullBolt(now)
		if d.probeOwner(ctx, now) {
			return true
		}
	}

	d.noteTickOutcome(now, d.tick(ctx, now))
	d.lastTick = now
	if now.Sub(d.lastHeartbeat) >= heartbeatInterval {
		d.heartbeat(now, nil)
	}
	if ctx.Err() != nil {
		return false
	}

	if d.worktreeGone() {
		d.exitWorktreeGone()
		return true
	}

	d.reexecWhenIdle(ctx)
	return false
}

// noteTickOutcome logs the start and the end of an episode of failing ticks, given the error of the tick at now.
func (d *daemon) noteTickOutcome(now time.Time, err error) {
	if err != nil {
		d.failures.Fail("dobbyengine: a tick failed; the loop goes on", "worktree", d.geom.WorktreeName, "error", err)
		if !d.tickFailLogged {
			d.tickFailLogged = true
			d.logLine(now, "tick failing: "+oneLine(err.Error()))
		}
		return
	}
	d.failures.Recover("dobbyengine: ticks succeed again", "worktree", d.geom.WorktreeName)
	if d.tickFailLogged {
		d.tickFailLogged = false
		d.logLine(now, "ticks succeed again")
	}
}

// standingMove returns the path of the first anchor-move record of the geometry that exists, empty when none does.
func (d *daemon) standingMove() string {
	for _, path := range d.geom.MoveRecords {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// tick folds one awake reading into the sleep watch and runs the per-tick work, ending with the beam's landing step.
// It records the sleeps the watch saw and fills in the state record's pid when none is set.
// A sleep the watch sees, and a record found without a pid, owe every run a full pass
// until a tick that schedules returns nil.
// An anchor-move record of the geometry and the adopt hold each hold the scheduling, the adopt hold the landing step too.
// While held, a tick spawns no pass and starts no task, and it still owes what it owed before.
// It also clears every recorded account wait, since it asks no task for account room.
// An error of the description, tidy, friction reflection or intake step is logged once per episode
// and holds none of the steps after it.
// A sleep the watch sees owes the catch-up from origin;
// while it stands owed the tick holds the scheduling and the landing step.
// The push summary runs under every hold but an anchor change, since an unreachable origin holds the catch-up.
// A replaced binary holds every pass, a task's first and a parked run's resume included, until the re-exec or its bound.
// So does a given-up leftover teardown, and a pass that panicked or was given up, until the re-exec or the same bound.
// After that re-exec fails, neither holds a pass through the next probe tick, nor before the retry is due.
// The keeps of the creel daemon and the tent camp run under every hold, and also on a tick that then fails.
func (d *daemon) tick(ctx context.Context, now time.Time) error {
	if d.deps.TickStarts != nil {
		d.deps.TickStarts()
	}
	d.keepCreel(now)
	d.keepCamp(ctx, now)
	// Both holds are read on every tick: the binary hold's bound counts on while an owed re-exec holds the passes.
	binaryHolds := d.holdsPassesForReexec(now)
	d.passesHeld = d.panicHoldsPasses(now) || binaryHolds
	d.sleepWatch.Observe(now, d.deps.Awake())
	seen := d.sleepWatch.Sleeps()
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.PID == 0 {
			s.PID, s.StartTime, s.StartTicks, s.Cgroup = os.Getpid(), now.UTC().Format(time.RFC3339), d.startTicks, d.cgroup
			d.owesAll = true
		}
		for _, sleep := range seen {
			// Compared by instant: a record read back from JSON carries no time zone pointer of the one it was written with.
			if !slices.ContainsFunc(s.Sleeps, func(known pauserecord.Interval) bool {
				return known.Start.Equal(sleep.Start) && known.End.Equal(sleep.End)
			}) {
				s.Sleeps = append(s.Sleeps, sleep)
				d.owesAll = true
				d.oweCatchUp()
			}
		}
		cutoff := now.Add(-pauserecord.Retention)
		s.Sleeps = slices.DeleteFunc(s.Sleeps, func(sleep pauserecord.Interval) bool { return sleep.End.Before(cutoff) })
		return nil
	})
	if err != nil {
		return err
	}
	// Read ahead of the steps below, since one that takes a lock of the hub may wait for as long as the lock is held.
	stepFailed(&d.heldLockFailures, d.geom.WorktreeName, "watch the hub's held locks", d.watchHeldLocks(ctx, now))
	// An adopt hold hands nothing over, so the catch-up waits for it to lift.
	catchingUp := !d.adoptHolds && d.catchUp(ctx, now)
	moving := d.standingMove()
	if moving != "" {
		d.moveStands.Fail("dobbyengine: an anchor change stands; the dobby schedules nothing until it ends", "worktree", d.geom.WorktreeName, "record", moving)
	} else {
		d.moveStands.Recover("dobbyengine: the anchor change ended; the dobby schedules again", "worktree", d.geom.WorktreeName)
		d.pushSummary(ctx, now)
	}
	scheduling := moving == "" && !d.adoptHolds && !catchingUp
	if !scheduling {
		d.listingKept, d.kept = false, keptReadings{}
		d.collectHeldExits(ctx, now, moving)
	}
	settled := d.settleActionStep(ctx, now, moving)
	if scheduling {
		if err := d.drivePasses(ctx, now); err != nil {
			return err
		}
		if err := d.tearDownLeftovers(ctx, now); err != nil {
			return err
		}
		d.noticeKeptPairs(ctx)
		d.runNotices(ctx, now)
		d.knockOffs(ctx, now)
		d.piecerStep(ctx, now)
		d.waitReminders(ctx, now)
		d.holdReminders(ctx, now)
		d.landNotices(ctx, now, d.listedRuns)
		d.reportFlush(ctx, now)
		d.runWatch(ctx, now)
		d.gateHolds(ctx, now)
		d.settleFronts(ctx, now)
		if err := d.settleParkedRuns(ctx, now); err != nil {
			return err
		}
		d.restorePausedRuns(ctx, now)
		if err := d.resumeParkedRuns(ctx, now); err != nil {
			return err
		}
		stepFailed(&d.recurFailures, d.geom.WorktreeName, "file the recurring tasks", d.fileRecurring(ctx, now))
		d.startActionStep(now, settled)
		if err := d.startReady(ctx, now); err != nil {
			return err
		}
	} else if err := d.clearEveryAccountWait(); err != nil {
		return err
	}
	if err := d.countLandings(now); err != nil {
		return err
	}
	stepFailed(&d.cacheTrimFailures, d.geom.WorktreeName, "trim the build cache", d.trimBuildCache(ctx, now))
	stepFailed(&d.boltSquashFailures, d.geom.WorktreeName, "squash the board branch", d.squashBoard(ctx, now))
	stepFailed(&d.archiveTagExpiryFailures, d.geom.WorktreeName, "expire origin's archive tags", d.expireArchiveTags(ctx, now))
	stepFailed(&d.loginKeepFailures, d.geom.WorktreeName, "keep the hub's logins", d.keepLogins(ctx, now))
	stepFailed(&d.engineVersionFailures, d.geom.WorktreeName, "watch the engine versions", d.watchEngineVersions(ctx, now))
	stepFailed(&d.farmThreadFailures, d.geom.WorktreeName, "watch the farms' threads", d.watchFarmThreads(ctx, now))
	if scheduling {
		d.clearDoneRuns(now)
		if err := d.describeStep(ctx, now); err != nil {
			d.describeFailures.Fail("dobbyengine: the description step failed; the loop goes on", "worktree", d.geom.WorktreeName, "error", err)
		} else {
			d.describeFailures.Recover("dobbyengine: the description step succeeds again", "worktree", d.geom.WorktreeName)
		}
		if err := d.tidyStep(ctx, now); err != nil {
			d.tidyFailures.Fail("dobbyengine: the board-tidy step failed; the loop goes on", "worktree", d.geom.WorktreeName, "error", err)
		} else {
			d.tidyFailures.Recover("dobbyengine: the board-tidy step succeeds again", "worktree", d.geom.WorktreeName)
		}
		stepFailed(&d.reflectFailures, d.geom.WorktreeName, "run the friction reflection step", d.frictionReflectStep(now))
		stepFailed(&d.cutOffFailures, d.geom.WorktreeName, "end the cut-off starts", d.cutOffStartStep(ctx, now))
		stepFailed(&d.reportRemovalFailures, d.geom.WorktreeName, "remove the old agent reports", d.removeOldReports(now))
	}
	if d.deps.Intake.Level != nil && !d.adoptHolds {
		stepFailed(&d.intakeReads, d.geom.WorktreeName, "run the intake step", d.intakeStep(ctx, now))
	}
	d.moduleTick(ctx, now, scheduling)
	defer d.runTriage(ctx, now)
	if !d.adoptHolds && !catchingUp {
		if err := d.landBeams(ctx); err != nil {
			return err
		}
	}
	d.inFlight = d.busy
	if d.deps.Tick != nil {
		input := TickInput{Now: now, Listed: scheduling && !d.listingShort}
		if input.Listed {
			for _, run := range slices.Concat(d.listedRuns, d.unreadRuns) {
				input.ListedRuns = append(input.ListedRuns, run.Slug)
			}
		}
		hookInFlight, err := d.deps.Tick(ctx, input)
		d.inFlight = d.inFlight || hookInFlight
		if err != nil {
			return err
		}
	}
	if scheduling {
		d.owesAll = false
	}
	return nil
}
