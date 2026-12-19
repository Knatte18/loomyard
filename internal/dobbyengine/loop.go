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

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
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

// TickInput carries what one tick tells the per-tick work about the loop's state.
type TickInput struct {
	// Now is the tick's wall time.
	Now time.Time
	// ProbeDue reports whether a probe interval has passed since the last probe tick, so this tick is a probe tick.
	ProbeDue bool
	// OwesAll reports whether every run the dobby drives is owed a full pass, and it stays set until a tick returns nil.
	// The dobby owes one after it started, saw a machine sleep, or found its state record without a pid.
	OwesAll bool
}

// WatchChanges is what the file watch saw change since the loop last asked.
type WatchChanges struct {
	// All reports a change that may touch every run.
	// That is a change of `board.json`, the pause records, the hibernate request or the runs directory.
	All bool
	// Slugs names the runs whose own status files changed, batten's or the child's.
	Slugs []string
}

// Deps holds every seam the loop reads, as the hub wiring supplies them.
type Deps struct {
	// Now is the wall clock.
	Now func() time.Time
	// Awake is a clock that stops while the machine sleeps, `pauserecord.MonotonicAwake()` in production.
	Awake func() time.Duration
	// Sleep waits d, or returns early when ctx is cancelled.
	Sleep func(ctx context.Context, d time.Duration)
	// Watch opens the file watch over the prime's batten runs and status directories.
	// It also watches `board.json`, the pause records and the hibernate request.
	// Its channel delivers one value per change, changed takes what changed since its last call, and closeWatch releases it.
	// A nil changed reads every change as one that may touch every run.
	// A nil Watch, or one that returns an error, leaves the timer alone to drive the loop.
	Watch func() (events <-chan struct{}, changed func() WatchChanges, closeWatch func(), err error)
	// Owner returns the machine recorded as this beam's owner, the prime owner for the prime, empty when none is recorded.
	// It also returns whether that owner reads as a machine other than this one, which the hub wiring judges.
	Owner func() (owner string, elsewhere bool, err error)
	// UnderAdopt reports whether a hold this machine wrote in Bolt covers the subject of this dobby's worktree.
	// The hold stands until the adopt's check is green.
	// It is asked only on a probe tick that reads the beam owned by another machine; a nil UnderAdopt covers nothing.
	UnderAdopt func() bool
	// PullBolt pulls the hub's Bolt from origin, so an idle machine learns a new owner; a nil PullBolt pulls nothing.
	PullBolt func() error
	// ArchiveOwner archives every local tip under this dobby's worktree that origin lacks, for the machine that owns it now:
	// the code and records tips of the worktree's own pair and of each run whose parent it is.
	// A nil ArchiveOwner archives nothing.
	ArchiveOwner func() error
	// CatchUp is the seams of the catch-up from origin the dobby runs after every absence it sees.
	// A CatchUp whose PullBolt is nil means no catch-up, as a nil PullBolt pulls nothing.
	// Its Launcher also names the hub's desktop launcher the dobby's start adds.
	CatchUp CatchUpDeps
	// SyncBoltHold brings the bolt-hold entries of the runs in scope in line with the hold, held being the slugs it holds.
	// A nil SyncBoltHold syncs nothing.
	SyncBoltHold func(ctx context.Context, scope, held []string) error
	// EndSubject ends the processes this machine runs for the beam another machine now owns.
	// It runs once the catch-up handed the beam's runs over.
	// A nil EndSubject ends nothing.
	EndSubject func() error
	// CheckBinary re-execs onto a changed lym binary and returns when the binary is unchanged.
	// It calls beforeExec right before an exec and failed with the error of an exec that failed.
	CheckBinary func(beforeExec func(), failed func(error))
	// BinaryReplaced reports whether the lym binary on disk differs from the one the dobby runs, on two calls in a row.
	// While it does, no pass starts, so the passes in flight end before the re-exec that waits for them; nil holds none.
	BinaryReplaced func() bool
	// Reexec re-execs onto the lym binary, changed or not, and returns only when the exec failed.
	// It calls beforeExec right before the exec and failed with the error of an exec that failed.
	// The dobby calls it after a pass panicked, once no pass is in flight,
	// so the end of the process image frees the file locks that pass held.
	// A nil Reexec re-execs nothing, and a panicked pass then holds no pass.
	Reexec func(beforeExec func(), failed func(error))
	// StartTicks returns the start time `proc.StartTime` reads, empty when unreadable; nil reads this process's pid.
	StartTicks func() string
	// PrimeTidyShuttle stops the board-tidy, describer and friction reflection agents of a beam with no worktree.
	// It runs at the prime's location; nil stops nothing.
	PrimeTidyShuttle AgentShuttle
	// ReexecLockWait is how long a re-exec waits for the dobby lock; zero means ten seconds.
	ReexecLockWait time.Duration
	// Locked runs once the lock is held, before the state record is written; nil does nothing.
	// An error from it ends the dobby.
	Locked func() error
	// Confine moves this process into a scope of its own whose memory is capped at limit bytes, 0 for no cap.
	// It runs once Locked has, and returns the cgroup the process runs in afterwards.
	// A process already in its own scope, as after a re-exec, stays there.
	// A move that fails returns its error beside the cgroup the process stayed in, "" when that does not read.
	// A nil Confine moves nothing, and the state record then names no cgroup.
	Confine func(limit int64) (cgroup string, err error)
	// OOMKills reads the processes the kernel journal records as OOM-killed in cgroup, oldest first.
	// A fresh start reads it for the cgroup the dobby before it recorded; a nil OOMKills reads nothing.
	OOMKills func(cgroup string) ([]proc.OOMKill, error)
	// ProbeInterval is batten's `notice_probe_s`; a value below one second is floored to it with one Warn.
	ProbeInterval time.Duration
	// TickStarts runs first in each tick, so a seam can drop what it read for the last tick; nil does nothing.
	TickStarts func()
	// Tick is an extra per-tick hook that runs after the scheduling steps.
	// It reports whether anything it drives is in flight for the loop's backoff; a nil Tick does nothing.
	Tick func(ctx context.Context, in TickInput) (inFlight bool, err error)
	// Runs lists the batten runs whose parent is this dobby's worktree, read from the prime's status files, not the board.
	// A run's parent is named by its pair's origin record, the prime for none; a run whose task Land pruned stays listed.
	Runs func() ([]RunView, error)
	// RunsOf lists the runs among slugs as Runs lists them, leaving out a slug that names no run of this dobby's worktree.
	// A nil RunsOf has every tick list every run.
	RunsOf func(slugs []string) ([]RunView, error)
	// ClearDoneRun removes the records, scratch and task branch of slug's run from the prime.
	// It does so when the run's batten status reads done.
	// It reports false with no error when the run's lock is held or the run no longer reads done.
	// A nil ClearDoneRun clears nothing.
	ClearDoneRun func(slug string) (cleared bool, err error)
	// SpawnPass runs `lym batten run <slug>` with the hidden continue and no-reopen flags as asked.
	// It runs the pass in this process on a goroutine of its own, as the verb runs in the prime's anchor, logged at Info.
	// The pass registers itself in `internal/runproc`, so dobby registers nothing; the channel delivers the exit once.
	// A panic of the pass, or of a goroutine it started, ends that pass alone with PassExitPanicked.
	SpawnPass func(slug string, continuePass, noReopen bool) (<-chan PassExit, error)
	// ResumePass starts the resume pass of the parked run slug.
	// That is a full pass that reopens the run's window, with the hidden flag that sets the park aside.
	// It runs and delivers its exit as SpawnPass does.
	// A nil ResumePass resumes no parked run.
	ResumePass func(slug string) (<-chan PassExit, error)
	// ParkResumeCap caps the resumes of a parked run whose park mark stays committed.
	// At the cap the dobby leaves the run to the orch.
	ParkResumeCap int
	// CloseParked ends the processes, the reed session and with it the terminal window of the parked run slug.
	// It acts only on a run whose committed park mark it reads; a nil CloseParked closes nothing.
	CloseParked func(ctx context.Context, slug string) error
	// TearDownLeftovers starts the teardown of the leftover pairs, each by the kind that decides how it goes.
	// The channel delivers once, mapping each slug to nil when its pair was removed and to the reason otherwise.
	// A nil TearDownLeftovers tears nothing down.
	TearDownLeftovers func(pairs []LeftoverPair) <-chan map[string]error
	// Orphans lists the hub's orphan pairs, the pairs neither a board entry nor a batten record names.
	// The hub wiring gives it to the prime's dobby only; a nil Orphans or an empty OrphanRecord notices no orphan.
	Orphans func() ([]OrphanView, error)
	// OrphanRecord is the path of the machine-local first-sight record of the orphan pairs.
	OrphanRecord string
	// Notice carries one line for the nearest live orch.
	// The hub wiring hands the line to the dobby's run relay, which sends it on to that orch.
	Notice func(ctx context.Context, line string) error
	// PushSummary are the reads of the push summary, which the hub wiring gives to the prime's dobby only.
	PushSummary PushSummaryDeps
	// ReleaseParentLock releases the parent lock record that names the run's child, which a run another machine owns needs.
	ReleaseParentLock func(ctx context.Context, slug string) error
	// SlugOwner returns the effective owner of slug on the local Bolt, with no pull; empty means no other machine owns it.
	SlugOwner func(slug string) (string, error)
	// AdoptSubject returns the beam or `root` that `lym adopt` moves slug to; nil or an error names the slug.
	AdoptSubject func(slug string) (string, error)
	// Tasks reads the local board as TaskViews, each with its parent worktree (`hubgeom.ParentOf`) and effective owner.
	// The views come in the board's release-queue order, oldest release first, which the dobby starts tasks in.
	Tasks func() ([]TaskView, error)
	// ForeignWaits rereads the other hubs' entries this dobby's open entries wait on; a nil ForeignWaits reads none.
	ForeignWaits func() ([]ForeignWait, error)
	// LoadConfig loads beam.yaml over the dobby's worktree layer stack.
	LoadConfig func() (Config, error)
	// HubSlots reads beam.hub_max_runs from the prime's stack and the runs in flight the hub's other dobbies drive here.
	// It is read only when a start or a parked run's resume is about to go ahead;
	// a nil HubSlots caps nothing beyond beam.max_runs.
	HubSlots func() (HubSlots, error)
	// AdmitStart asks the account capability to admit and reserve one session for the run of the task slug.
	// The session is on the account the task resolves to.
	// It is asked once every other hold has let the task's start through, and a refusal leaves the task waiting.
	// A nil AdmitStart admits every start.
	AdmitStart func(slug string) (StartAdmission, error)
	// TaskLimit reads the cgroup task limit the dobby sits under, `proc.ReadTaskLimit` in production;
	// found is false where none reads; a nil TaskLimit holds no start.
	TaskLimit func() (limit proc.TaskLimit, found bool)
	// StatusExists reports whether a first pass left batten's status file for slug.
	StatusExists func(slug string) (bool, error)
	// SyncBoard starts the board sync that carries a board commit whose push a held board lock deferred.
	// The dobby runs it before it starts again a task whose first pass exited PassExitBoardPushDeferred.
	// A nil SyncBoard syncs nothing, and such an exit is then a refused start.
	SyncBoard func() error
	// PauseCovers reports whether a live pause entry covers the hub or slug.
	PauseCovers func(slug string) (bool, error)
	// Landings returns the slugs of this dobby's runs that hold a Land Done naming this machine, whatever their state.
	// A nil Landings, or a nil TidyShuttle, leaves the board tidy off.
	Landings func() ([]string, error)
	// MachineLandings returns the slugs of every run that holds a Land Done naming this machine, under any parent.
	// It feeds the build cache trim's landing mark alone; a nil MachineLandings never marks one.
	MachineLandings func() ([]string, error)
	// TidyShuttle starts and stops the board-tidy agent.
	TidyShuttle AgentShuttle
	// TidyModel is the model the board-tidy agent runs on, resolved by the hub wiring.
	TidyModel shuttleengine.ModelChoice
	// UpkeepCall renders the gate call of the upkeep checks the board-tidy agent runs before its report.
	// The hub wiring sets it on the prime's dobby alone, whose worktree is on the main branch.
	// Nil, and an empty call with no error, run no upkeep.
	UpkeepCall func() (string, error)
	// FrictionReflect are the seams of the friction reflection step over the hub friction directory;
	// a nil FrictionReflect.Shuttle runs none.
	FrictionReflect FrictionReflectDeps
	// StencilsDir is the hub's stencils directory, where the agents' stencils are read at call time.
	StencilsDir string
	// NearestOrch returns the nearest live orch the parent directive of dobby's agents names; empty means none.
	NearestOrch func() (string, error)
	// RecordEvents appends hub events for the dobby's acts and readings; a nil RecordEvents records nothing.
	RecordEvents EventRecorder
	// RunNotices are the seams the run notices of the runs this dobby drives read; a nil RunNotices.ReadChild sends none.
	RunNotices RunNoticeDeps
	// Report are the seams of the batched report: the run level a delivery is asked at and the report mail's post.
	Report ReportDeps
	// RunWatch are the seams of the run watch; a nil RunWatch.Level or RunWatch.Post watches nothing.
	// The child it reads comes through RunNotices.ReadChild.
	RunWatch RunWatchDeps
	// GateHolds are the seams of the gate-hold notice; a nil GateHolds.Holders or GateHolds.Post checks nothing.
	GateHolds GateHoldDeps
	// WaitReminders are the seams the reminders of a child waiting on the operator read; nil WaitReminders.Post sends none.
	// They also remind of each knock-off post the state record holds open.
	WaitReminders WaitReminderDeps
	// KnockOff are the seams of the knock-off posts, the stall chase and the Slack reach warning;
	// a nil KnockOff.Slack or KnockOff.Orch runs none.
	KnockOff KnockOffDeps
	// Piecer are the seams of the piecer, which takes a run notice or an operational chase in place of the orch.
	// A nil Piecer.Shuttle starts none.
	Piecer PiecerDeps
	// CanLand reads whether the beam slug is flagged ready with nothing working under it, and who owns its parent.
	// It also reads whether the landing waits at the beam's pull request for the operator's review.
	// It is asked for the dobby's own beam, none for the prime, and for each beam DrivenBeams lists.
	// A nil CanLand takes no landing step.
	CanLand func(slug string) (LandReading, error)
	// Land asks the pawl run of the beam slug to land the beam by writing its land request.
	// It returns the refusal that kept it from writing one; it is set whenever CanLand is.
	Land func(slug string) error
	// DrivenBeams lists the open root-driven beams whose tasks this dobby drives, each landed as the own beam is.
	// A nil DrivenBeams lists none.
	DrivenBeams func() ([]string, error)
	// BeamReady reads whether the beam of this dobby is flagged ready to land, from the beam's ready record.
	// While it reports true the dobby starts no task and notices each open member once; an error changes nothing.
	// A nil BeamReady, as on the prime, holds nothing.
	BeamReady func() (bool, error)
	// PullRequestRecorded reads whether the beam's landing record holds a pull request.
	// While it does, a member landing gets the beam's description rewritten.
	// A nil PullRequestRecorded, as on the prime, reads none.
	PullRequestRecorded func() (bool, error)
	// BeamDescribe are the seams of the beam's description rewrite after a member landing; a nil Record rewrites nothing.
	BeamDescribe BeamDescribeDeps
	// DrivenDescribe returns the seams of the description rewrite of the root-driven beam slug, one DrivenBeams lists.
	// A nil DrivenDescribe rewrites no driven beam's description.
	DrivenDescribe func(slug string) (DrivenDescribeDeps, error)
	// RunParent returns the slug of the worktree the run slug was forked from and lands into, "" for the prime.
	// The description rewrite describes the landings into the dobby's own beam and into each beam DrivenBeams lists.
	// A nil RunParent rewrites nothing.
	RunParent func(slug string) (string, error)
	// LandNotice reports whether beam.land_notice is on for the run slug.
	// It reads through the per-task lookup up the board's project chain from the run's entry.
	// A nil LandNotice reads every run as off.
	LandNotice func(slug string) (bool, error)
	// SettleFronts settles the front tasks of this dobby's worktree, running the land action of each one that landed.
	// It runs each tick before the start step, so an unrecorded front entry is recorded before it starts; nil does nothing.
	SettleFronts func() error
	// Log writes one line to the dobby's log file at path; rotate is set for the dobby's own lines while it holds its lock.
	// A nil Log logs nothing.
	Log func(path, line string, rotate bool)
	// Intake are the seams of the issue intake, which the hub wiring gives to the prime's dobby alone.
	// A nil Intake.Level runs none.
	Intake IntakeDeps
	// Module are the seams of the autonomy module, which the dobby hands the lines a module row covers while it runs.
	Module ModuleDeps
	// FileRecurring has the board file the task each recurring note owes the period at now, and returns the tasks filed.
	// The hub wiring gives it to the prime's dobby alone; a nil FileRecurring files none.
	FileRecurring func(now time.Time) (filed []string, err error)
	// Triage are the seams of the covered-note triage, which the hub wiring gives to every dobby.
	// A nil Triage.Notes runs none.
	Triage TriageDeps
	// TrimBuildCache removes the build cache entries no build used for a day, and returns a line naming what it removed.
	// The hub wiring gives it to the prime's dobby alone; a nil TrimBuildCache trims nothing.
	TrimBuildCache func(ctx context.Context, now time.Time) (string, error)
	// TenterPolicy watches the hub's tenter policy and posts the operator's approval once it changed.
	// The hub wiring gives it to the prime's dobby alone; a nil TenterPolicy.Fingerprint watches nothing.
	TenterPolicy TenterPolicyDeps
	// TenterBudget reads tenter's events file and alerts the orch and Slack on each budget event.
	// The hub wiring gives it to the prime's dobby alone; a nil TenterBudget.EventsPath alerts on nothing.
	TenterBudget TenterBudgetDeps
	// Logins renews the hub's logins that run out soon and reads when each account needs a new login.
	// The hub wiring gives it to the prime's dobby alone; a nil Logins.Accounts keeps nothing.
	Logins LoginDeps
	// BoltSquash squashes the board branch's history daily behind the hub's squash switch.
	// The hub wiring gives it to the prime's dobby alone; a nil BoltSquash.Squash runs no job.
	BoltSquash BoltSquashDeps
	// ArchiveTagExpiry expires the records store's archive tags on origin daily past the hub-wide retention.
	// The hub wiring gives it to the prime's dobby alone; a nil ArchiveTagExpiry.Expire runs no job.
	ArchiveTagExpiry ArchiveTagExpiryDeps
}

// reexecLockWait is how long a re-exec waits for the dobby lock, which the process it replaced releases as it execs.
const reexecLockWait = 10 * time.Second

// stoppedWayForward ends the log line and the notice of a dobby that stopped on an error.
const stoppedWayForward = "; way forward: fix the cause, then run lym beam start"

// ReadsAsReexec reports whether the state record at statePath names pid as the dobby that last recorded itself.
// The record matches when its start ticks equal startTicks, or it holds none.
// A record without start ticks was written before they existed;
// the first start onto a binary that writes them reads as a re-exec.
// A fresh dobby that reused such a record's pid after a reboot also reads as a re-exec.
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

// Run drives one dobby for geom until ctx ends or another machine owns the beam.
// A start that reads as a re-exec waits Deps.ReexecLockWait for geom.LockPath; any other start waits lock.ProbeGrace.
// Run returns ErrDobbyRunning when another dobby still holds the lock.
// It reads the beam's owner at start and on every probe tick, after the probe's Bolt pull.
// While an adopt in flight on this machine covers a beam another machine owns, the dobby stays up and schedules nothing.
// Otherwise it hands such a beam over, and returns nil, logging why, once the hand-over's archive succeeds.
// A start that does not read as a re-exec owes every run a full pass; a re-exec owes none.
// Every start, a re-exec's included, adds the hub's desktop launcher when this machine owns the beam.
// A tick that fails is logged once per episode and the loop goes on; a cancelled context ends it after the tick in flight.
// Every way the dobby ends leaves a line in the log,
// and an error after a re-exec posts a notice.
func Run(ctx context.Context, geom Geometry, deps Deps) error {
	d := &daemon{
		geom: geom, deps: deps, probe: deps.ProbeInterval, started: deps.Now(),
		flights: map[string]flight{}, childSeen: map[string]time.Time{}, wasCovered: map[string]bool{}, liftPending: map[string]bool{},
		handedOver: map[string]bool{},
	}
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

// ownStartTicks returns this process's start ticks through StartTicks, or from the process table when it is nil.
func (deps Deps) ownStartTicks() string {
	if deps.StartTicks != nil {
		return deps.StartTicks()
	}
	ticks, _ := proc.StartTime(os.Getpid())
	return ticks
}

// run takes the lock, records the start and drives the loop; reexec tells whether the start reads as a re-exec.
func (d *daemon) run(ctx context.Context, reexec bool) error {
	wait := lock.ProbeGrace
	if reexec {
		wait = d.deps.ReexecLockWait
		if wait == 0 {
			wait = reexecLockWait
		}
	}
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
	if reexec {
		d.logOwn(d.deps.Now(), fmt.Sprintf("start re-exec pid %d", os.Getpid()))
	} else {
		d.logOwn(d.deps.Now(), fmt.Sprintf("start fresh pid %d", os.Getpid()))
	}
	d.addLauncher()
	d.heartbeat(d.deps.Now(), nil)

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
	// keptTidy and keptDescribe are the tidy and describer agents in flight the state record last showed.
	// A beam dobby whose worktree is gone stops them.
	keptTidy     *TidyState
	keptDescribe *DescribeState
	// keptReflection is the strand of the friction reflection agent this dobby started and last saw in flight.
	keptReflection string
	stateRead      logger.Episode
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
	// frontFailures is the failure episode of the front settle step; frontNoticed reports whether its notice went out.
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
	// listingKept reports whether listedRuns holds the listing of the last tick, which then scheduled,
	// so the next tick may read again only the runs that changed.
	listingKept bool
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
	// teardown is the teardown of leftover pairs in flight, nil when none is.
	teardown *leftoverTeardown
	// leftoverRetries holds, by slug, when each leftover pair's teardown may start next, in memory only.
	leftoverRetries map[string]leftoverRetry
	// keptNoticeOwed reports whether this fresh start still owes its one notice of the kept pairs.
	keptNoticeOwed bool
	// orphansRead reports whether a probe tick of this process read the orphan pairs, and orphansDue the due ones it found.
	orphansRead bool
	orphansDue  []string
	// orphanFailures is the failure episode of the orphan read and of its first-sight record.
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
	// triageUndeliveredStrand is the triage agent first read idle with its line never started at triageUndeliveredSince.
	// A session holding a draft in its input box counts as idle.
	// triageLineRestarts counts the restarts of such agents since a line was last read as taken.
	// triageLineReads is the failure episode of that reading.
	// triageCapLoggedStrand is the strand whose line about standing past the restart cap was logged.
	triageCapLoggedStrand   string
	triageUndeliveredStrand string
	triageUndeliveredSince  time.Time
	triageLineRestarts      int
	triageLineReads         logger.Episode
	// intakeMarkReads is the failure episode of the triage step's read of the intake record.
	intakeMarkReads logger.Episode
	// cacheTrim delivers the outcome of the build cache trim in flight, nil when none is; cacheTrimFailures guards its step.
	cacheTrim         <-chan cacheTrimOutcome
	cacheTrimFailures logger.Episode
	// lastTenterPolicyRead is when the tenter policy was last read, and tenterPolicyFailures guards that step.
	lastTenterPolicyRead time.Time
	tenterPolicyFailures logger.Episode
	// lastTenterBudgetRead is when tenter's events file was last read, and tenterBudgetFailures guards that step.
	lastTenterBudgetRead time.Time
	tenterBudgetFailures logger.Episode
	// lastLoginKeep is when the hub's logins were last kept, and loginKeepFailures guards that step.
	lastLoginKeep     time.Time
	loginKeepFailures logger.Episode
	// lastRecurCheck is when the recurring filing last ran, and recurFailures guards that step.
	lastRecurCheck time.Time
	recurFailures  logger.Episode
	// boltSquash delivers the outcome of the board squash in flight, nil when none is; boltSquashFailures guards its step.
	boltSquash         <-chan boltSquashOutcome
	boltSquashFailures logger.Episode
	// archiveTagExpiry delivers the outcome of the expiry in flight, nil when none is; the failures field guards its step.
	archiveTagExpiry         <-chan archiveTagExpiryOutcome
	archiveTagExpiryFailures logger.Episode
	// passesHeld reports that the tick starts no pass, since a re-exec waits for the passes in flight:
	// a replaced binary's, or the one a panicked pass owes.
	// reexecFailed reports that a re-exec failed, after which a replaced binary holds no pass in this process.
	passesHeld   bool
	reexecFailed bool
	// reexecOwed reports that a pass panicked in this process image, so the dobby owes a re-exec once no pass is in flight.
	reexecOwed bool
	// panickedHere holds the slugs whose pass panicked in this process image, whose goroutines may still run.
	panickedHere map[string]bool
	// panicHalted holds the slugs a panicked pass halts, as the tick's pass step read them.
	panicHalted map[string]bool
	// heldExits holds, by slug, the exit of a pass whose run's next pass a hold refused, until that run is given a pass.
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

// post sends one line through the Notice seam and reports whether it went out; a failed post is logged at Warn.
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

// postRefusedReexec posts the notice for a re-exec that could not take its lock.
// It posts nothing when the state record no longer holds this pid, which means another dobby runs.
func (d *daemon) postRefusedReexec(ctx context.Context) {
	record, found, err := ReadState(d.geom.StatePath)
	if err != nil {
		logger.Warn("dobbyengine: the state record is unreadable after a refused re-exec; no notice is posted", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	if found && record.PID == os.Getpid() {
		d.post(ctx, d.geom.WorktreeName+": the dobby could not take its lock after a re-exec; way forward: run lym beam status, and once it shows the dobby not alive, run lym beam start")
	}
}

// recordStart reads the state record under the held lock and records this process as the dobby.
// A record with this pid and these start ticks owes nothing.
// One with this pid and no ticks owes a full pass and gains the ticks.
// Any other start owes the catch-up from origin and a full pass, and rewrites the pid, the start time and the ticks.
// It logs first whether the OOM killer ended the dobby the record named.
// Every start records the cgroup Deps.Confine left this process in,
// and a re-exec keeps the recorded one when it names none.
// A re-exec follows no absence, so it owes the catch-up only while the record holds a wait, which only a success clears.
// A fresh start drops the recorded wait, so a wait recorded after it counts from its own first failure.
func (d *daemon) recordStart() error {
	record, found, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	d.keptTidy, d.keptDescribe = record.Tidy, record.Describe
	// A recorded wait is a catch-up that has not succeeded, and a re-exec forgets that it is owed.
	if record.CatchUp != nil {
		d.oweCatchUp()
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
		s.CatchUp = nil
		return nil
	})
}

// loop ticks and waits until ctx ends or another machine owns the beam.
func (d *daemon) loop(ctx context.Context, events <-chan struct{}) error {
	var wait time.Duration
	woke := true
	for ctx.Err() == nil {
		if d.worktreeGone() {
			d.exitWorktreeGone()
			return nil
		}
		now := d.deps.Now()
		d.probeDue = d.lastProbe.IsZero() || now.Sub(d.lastProbe) >= d.probe
		if d.probeDue {
			d.lastProbe = now
			d.pullBolt(now)
			if d.probeOwner(ctx, now) {
				return nil
			}
		}

		if err := d.tick(ctx, now); err != nil {
			d.failures.Fail("dobbyengine: a tick failed; the loop goes on", "worktree", d.geom.WorktreeName, "error", err)
			if !d.tickFailLogged {
				d.tickFailLogged = true
				d.logLine(now, "tick failing: "+oneLine(err.Error()))
			}
		} else {
			d.failures.Recover("dobbyengine: ticks succeed again", "worktree", d.geom.WorktreeName)
			if d.tickFailLogged {
				d.tickFailLogged = false
				d.logLine(now, "ticks succeed again")
			}
		}
		d.lastTick = now
		if now.Sub(d.lastHeartbeat) >= heartbeatInterval {
			d.heartbeat(now, nil)
		}
		if ctx.Err() != nil {
			break
		}

		keptTidy, keptDescribe, readErr := d.readKeptAgents()
		if d.worktreeGone() {
			d.exitWorktreeGone()
			return nil
		}
		d.rememberKeptAgents(keptTidy, keptDescribe, readErr)

		d.reexecWhenIdle(ctx)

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

// reexecWhenIdle re-execs the dobby once nothing a re-exec would cut short is in flight:
// a teardown, a build cache trim, a board squash, an archive tag expiry or a pass.
// It re-execs at once when a panicked pass owes it; the goroutines of that pass count as no flight.
// Otherwise it re-execs only through the binary check onto a changed binary.
func (d *daemon) reexecWhenIdle(ctx context.Context) {
	if d.teardown != nil || d.cacheTrim != nil || d.boltSquash != nil || d.archiveTagExpiry != nil || len(d.flights) != 0 {
		return
	}
	if d.reexecOwed {
		d.reexecForPanic(ctx)
		return
	}
	d.deps.CheckBinary(
		func() { d.logOwn(d.deps.Now(), "re-exec onto the changed lym binary") },
		func(err error) {
			d.reexecFailed = true
			d.logOwn(d.deps.Now(), fmt.Sprintf("re-exec failed: %v; the dobby keeps running", err))
			d.post(ctx, fmt.Sprintf("%s: the dobby could not re-exec onto the changed lym binary: %v; it keeps running on the old binary; way forward: fix the binary, then run lym beam stop and lym beam start", d.geom.WorktreeName, err))
		},
	)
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
// A sleep the watch sees, and a record found without a pid, owe every run a full pass until a tick returns nil.
// An anchor-move record of the geometry holds the scheduling.
// While one exists, a tick spawns no pass, starts no task and runs no tidy, description or friction reflection step.
// It still owes what it owed before.
// That is logged once per episode,
// and the state record's upkeep and the landing count go on.
// The adopt hold holds the scheduling the same way, and the beam's landing step too.
// A tick that holds the scheduling asks no task for account room, so it clears every recorded account wait.
// An error of the description, tidy or friction reflection step is logged once per episode.
// It holds none of the steps after it.
// The intake step runs on every tick but under the adopt hold, and its error is logged once per episode too.
// The autonomy module's timers run on every probe tick, its intake timer only on one that schedules.
// So is the recurring filing's, which runs right before the start step on a tick that schedules.
// So is the build cache trim's, which runs after the landing count on every tick whatever hold stands,
// and a tick an earlier step failed skips it.
// The triage step runs at every dobby as a deferred call, so the tick it read is recorded at the tick's end.
// A sleep the watch sees owes the catch-up from origin, which runs first, before any scheduling.
// While it stands owed the tick holds the scheduling and the landing step as under an anchor change.
// The push summary runs whatever else is held, bar an anchor change, since an unreachable origin holds the catch-up.
// A replaced binary holds every pass, a task's first and a parked run's resume included, until the re-exec.
// So does a pass that panicked in this process image.
func (d *daemon) tick(ctx context.Context, now time.Time) error {
	if d.deps.TickStarts != nil {
		d.deps.TickStarts()
	}
	d.passesHeld = d.reexecOwed || d.deps.BinaryReplaced != nil && !d.reexecFailed && d.deps.BinaryReplaced()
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
		d.listingKept = false
	}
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
		d.landNotices(ctx, now, d.listedRuns)
		d.reportFlush(ctx, now)
		d.runWatch(ctx, now)
		d.gateHolds(ctx, now)
		d.settleFronts(ctx)
		if err := d.settleParkedRuns(ctx, now); err != nil {
			return err
		}
		if err := d.resumeParkedRuns(ctx, now); err != nil {
			return err
		}
		stepFailed(&d.recurFailures, d.geom.WorktreeName, "file the recurring tasks", d.fileRecurring(now))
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
	stepFailed(&d.tenterPolicyFailures, d.geom.WorktreeName, "watch the tenter policy", d.watchTenterPolicy(ctx, now))
	stepFailed(&d.tenterBudgetFailures, d.geom.WorktreeName, "alert on tenter's budget events", d.alertTenterBudgets(ctx, now))
	stepFailed(&d.loginKeepFailures, d.geom.WorktreeName, "keep the hub's logins", d.keepLogins(ctx, now))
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
		hookInFlight, err := d.deps.Tick(ctx, TickInput{Now: now, ProbeDue: d.probeDue, OwesAll: d.owesAll})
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
