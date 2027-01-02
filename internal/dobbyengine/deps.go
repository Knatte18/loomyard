// deps.go declares the seams dobby's daemon loop reads.

package dobbyengine

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Deps holds every seam the loop reads.
type Deps struct {
	// Now is the wall clock.
	Now func() time.Time
	// Build is the revision of the lym build this process runs, which its start line in the log names.
	// It is empty for a build that carries none.
	Build string
	// BuildModified marks a Build whose binary differs from that revision.
	BuildModified bool
	// Awake is a clock that stops while the machine sleeps, `pauserecord.MonotonicAwake()` in production.
	Awake func() time.Duration
	// Sleep waits d, or returns early when ctx is cancelled.
	Sleep func(ctx context.Context, d time.Duration)
	// Watch opens the file watch over the prime's batten runs and status directories.
	// It also watches `board.json`, the pause records and the hibernate request.
	// Its channel delivers one value per change.
	// changed takes what changed since its last call, and closeWatch releases it.
	// A nil changed reads every change as one that may touch every run.
	// A nil Watch, or one that returns an error, leaves the timer alone to drive the loop.
	Watch func() (events <-chan struct{}, changed func() WatchChanges, closeWatch func(), err error)
	// Owner returns the machine recorded as this beam's owner, the prime owner for the prime, empty when none is recorded.
	// It also returns whether that owner reads as a machine other than this one.
	Owner func() (owner string, elsewhere bool, err error)
	// UnderAdopt reports whether a hold this machine wrote in Bolt covers the subject of this dobby's worktree.
	// The hold stands until the adopt's check is green.
	// It is asked only on a probe tick that reads the beam owned by another machine; a nil UnderAdopt covers nothing.
	UnderAdopt func() bool
	// PullBolt pulls the hub's Bolt from origin, so an idle machine learns a new owner; a nil PullBolt pulls nothing.
	// It must give up within a bound, since the loop waits for it.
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
	// While it does, no pass starts for a bounded time, so the passes in flight end before the re-exec that waits for them.
	// A nil BinaryReplaced holds none.
	BinaryReplaced func() bool
	// Reexec re-execs onto the lym binary, changed or not, and returns only when the exec failed.
	// It calls beforeExec right before the exec and failed with the error of an exec that failed.
	// It runs after a pass panicked or was given up, or a leftover teardown was given up, once no other pass is in flight,
	// so the end of the process image frees the file locks they held.
	// A nil Reexec re-execs nothing, and neither then holds a pass.
	Reexec func(beforeExec func(), failed func(error))
	// StartTicks returns the start time `proc.StartTime` reads, empty when unreadable; nil reads this process's pid.
	StartTicks func() string
	// EndGoneSession ends the session of this beam's worktree once the worktree is gone, with every agent in it.
	// It reports whether a session still stood; nil ends nothing.
	EndGoneSession func() (ended bool, err error)
	// ReexecLockWait is how long a re-exec waits for the dobby lock; zero means ten seconds.
	ReexecLockWait time.Duration
	// FreshLockWait is how long a fresh start waits for the dobby lock; zero means lock.ProbeGrace.
	FreshLockWait time.Duration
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
	// CreelAnswers reports whether the hub's creel daemon answers.
	// It is set on every dobby, and StartCreel with it.
	// A nil CreelAnswers looks after no daemon.
	CreelAnswers func() (bool, error)
	// StartCreel starts the hub's creel daemon without waiting for it.
	StartCreel func() error
	// KeepCamp, while a tent switch is on, starts the hub's tent camp when it is down and renews it when it has to be.
	// It may take minutes, so it runs beside the ticks.
	// A nil KeepCamp looks after no camp.
	KeepCamp func(ctx context.Context) error
	// Tick is an extra per-tick hook that runs after the scheduling steps.
	// It reports whether anything it drives is in flight for the loop's backoff; a nil Tick does nothing.
	Tick func(ctx context.Context, in TickInput) (inFlight bool, err error)
	// Runs lists the batten runs whose parent is this dobby's worktree, read from the prime's status files, not the board.
	// A run's parent is named by its pair's origin record, the prime for none;
	// a run whose task Land pruned stays listed.
	// A run with a record that does not read may be listed with RunView.Unread set.
	// One that no pass may act on this tick is listed with RunView.SetAside set, so it still takes its slot.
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
	// The channel delivers the exit once.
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
	// It acts only on a run whose committed park mark it reads;
	// a nil CloseParked closes nothing.
	CloseParked func(ctx context.Context, slug string) error
	// RestorePaused gives the paused run slug its session back, with a window that shows the pause, and starts no agent.
	// It reports whether it restored anything.
	// It reports false for a session it leaves as it is, one with a live agent or an open paused window.
	// A nil RestorePaused restores nothing.
	RestorePaused func(ctx context.Context, slug string) (restored bool, err error)
	// TearDownLeftovers starts the teardown of the leftover pairs, each by the kind that decides how it goes.
	// The channel delivers once, mapping each slug to nil when its pair was removed and to the reason otherwise.
	// A nil TearDownLeftovers tears nothing down.
	TearDownLeftovers func(pairs []LeftoverPair) <-chan map[string]error
	// Orphans lists the hub's orphan pairs, the pairs neither a board entry nor a batten record names.
	// It is set on the prime's dobby alone.
	// A nil Orphans or an empty OrphanRecord notices no orphan.
	Orphans func() ([]OrphanView, error)
	// OrphanRecord is the path of the machine-local record of the orphan pairs' sights and notices.
	OrphanRecord string
	// Notice carries one notice, mostly a single line, for the nearest live orch.
	Notice func(ctx context.Context, line string) error
	// TurnAutoAndAwayOff turns auto and the operator's away off for the dobby's own beam, as values of its own.
	// It records why, and is nil on the prime's dobby.
	TurnAutoAndAwayOff func(why string) error
	// PushSummary are the reads of the push summary, set on the prime's dobby alone.
	PushSummary PushSummaryDeps
	// ReleaseParentLock releases the parent lock record that names the run's child, which a run another machine owns needs.
	ReleaseParentLock func(ctx context.Context, slug string) error
	// SlugOwner returns the effective owner of slug on the local Bolt, with no pull; empty means no other machine owns it.
	SlugOwner func(slug string) (string, error)
	// AdoptSubject returns the beam or `root` that `lym adopt` moves slug to; nil or an error names the slug.
	AdoptSubject func(slug string) (string, error)
	// Tasks reads the local board as TaskViews, each with its parent worktree (`hubgeom.ParentOf`) and effective owner.
	// The views come in the order tasks start in:
	// those whose start died first, then the board's release-queue order, oldest release first.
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
	// It runs before a task whose first pass exited PassExitBoardPushDeferred is started again.
	// A nil SyncBoard syncs nothing, and such an exit is then a refused start.
	SyncBoard func() error
	// PauseCovers reports whether a live pause entry covers the hub or slug.
	PauseCovers func(slug string) (bool, error)
	// RunWaits reports whether the run slug waits out a network failure now; it is read once the last listing is old.
	// A nil RunWaits goes by the last listing.
	RunWaits func(slug string) bool
	// Landings returns the slugs of this dobby's runs that hold a Land Done naming this machine, whatever their state.
	// A nil Landings, or a nil TidyShuttle, leaves the board tidy off.
	Landings func() ([]string, error)
	// MachineLandings returns the slugs of every run that holds a Land Done naming this machine, under any parent.
	// It feeds the build cache trim's landing mark alone; a nil MachineLandings never marks one.
	MachineLandings func() ([]string, error)
	// TidyShuttle starts and stops the board-tidy agent.
	TidyShuttle AgentShuttle
	// TidyModel is the model the board-tidy agent runs on.
	TidyModel shuttleengine.ModelChoice
	// TidyWaits lists the waits between tasks the board-tidy agent may drop; a nil TidyWaits lists none.
	TidyWaits func() ([]boardengine.CandidateWait, error)
	// UpkeepCall renders the gate call of the upkeep checks the board-tidy agent runs before its report.
	// It is set on the prime's dobby alone, whose worktree is on the main branch.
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
	// LiftLandedHold lifts the hold of the run slug while it waits for the board entry landed, and reports whether it did.
	// It is asked only for an entry the board reads as done.
	// A nil LiftLandedHold lifts no hold and sends no hold reminder.
	LiftLandedHold func(slug, landed string) (lifted bool, err error)
	// KnockOff are the seams of the knock-off posts, the stall chase and the Slack reach warning;
	// a nil KnockOff.Slack or KnockOff.Orch runs none.
	KnockOff KnockOffDeps
	// Piecer are the seams of the piecer, which takes a run notice or an operational chase in place of the orch.
	// A nil Piecer.Shuttle starts none.
	Piecer PiecerDeps
	// CanLand reads whether the beam slug can land with nothing working under it, and who owns its parent.
	// A beam can land once it is flagged ready, or once its pull request is merged into its parent with every beam commit.
	// It also reads whether the landing waits at the beam's pull request for the operator's review.
	// It is asked for the dobby's own beam, none for the prime, and for each beam DrivenBeams lists.
	// A nil CanLand takes no landing step.
	CanLand func(slug string) (LandReading, error)
	// Land asks the pawl run of the beam slug to land the beam by writing its land request.
	// It first flags a beam that can land on its merged pull request alone.
	// It returns the refusal that kept it from writing one;
	// it is set whenever CanLand is.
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
	// Intake are the seams of the issue intake, set on the prime's dobby alone.
	// A nil Intake.Level runs none.
	Intake IntakeDeps
	// CutOffStarts finds and ends the sessions of cold agents whose start was cut off.
	// It looks in the dobby's own worktree and in that of each beam DrivenBeams lists.
	// A nil CutOffStarts looks for none.
	CutOffStarts CutOffStartShuttle
	// Module are the seams of the autonomy module, which takes the lines a module row covers while it runs.
	Module ModuleDeps
	// FileRecurring has the board file the task each recurring note owes at now.
	// It returns the tasks filed and the filings that failed.
	// A note's own filing time is read in now's location.
	// It is set on the prime's dobby alone.
	// A nil FileRecurring files none.
	FileRecurring func(now time.Time) (filed []string, refused []boardengine.RefusedFiling, err error)
	// Reminders are the seams of the reminders chores send by mail, set beside FileRecurring.
	Reminders ReminderDeps
	// Goals are the seams of the approved goals, set on every dobby.
	Goals GoalDeps
	// Triage are the seams of the covered-note triage, set on every dobby.
	// A nil Triage.Notes runs none.
	Triage TriageDeps
	// TrimBuildCache removes the build cache entries no build used for a day, and returns a line naming what it removed.
	// It is set on the prime's dobby alone.
	// A nil TrimBuildCache trims nothing.
	TrimBuildCache func(ctx context.Context, now time.Time) (string, error)
	// Logins reads when each of the hub's accounts needs a new login.
	// It is set on the prime's dobby alone.
	// A nil Logins.Accounts keeps nothing.
	Logins LoginDeps
	// EngineVersions reads the version of each engine's program that the hub's sessions last moved onto, keyed by engine.
	// It is set on the prime's dobby alone.
	// A nil EngineVersions watches none.
	EngineVersions func() (map[string]string, error)
	// FarmThreads reads the farms' gate runs, set on the prime's dobby alone; an empty FarmThreads.RunLogDir watches none.
	FarmThreads FarmThreadDeps
	// LockDir is the directory whose held locks are watched, set on the prime's dobby alone; empty watches none.
	LockDir string
	// BoltSquash squashes the board branch's history daily behind the hub's squash switch.
	// It is set on the prime's dobby alone.
	// A nil BoltSquash.Squash runs no job.
	BoltSquash BoltSquashDeps
	// ArchiveTagExpiry expires the records store's archive tags on origin daily past the hub-wide retention.
	// It is set on the prime's dobby alone.
	// A nil ArchiveTagExpiry.Expire runs no job.
	ArchiveTagExpiry ArchiveTagExpiryDeps
	// Actions settle and start the board's actions, on the prime's dobby alone;
	// a nil SettleRunning does neither.
	Actions ActionDeps
}
