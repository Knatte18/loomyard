// passes.go decides which batten passes dobby runs for the runs of its worktree.
// It spawns those passes and reads how each one exited.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

const (
	// runStateRunning is the batten status state of a run that has not halted, paused, failed or finished.
	runStateRunning = "running"
	// runStatePaused is the batten status state of a run that a pause request, a pause condition or a cancelled pass left paused.
	runStatePaused = "paused"
	// runStateDone is the batten status state of a run that finished, which dobby drives no further.
	runStateDone = "done"
	// runStateCancelled is the batten status state of a run whose cancel finished.
	// Dobby drives it no further, whether or not the cancel kept its pair.
	runStateCancelled = "cancelled"
	// runStateAwaiting is the batten status state of a run that handed off and waits on an answer.
	runStateAwaiting = "awaiting"
	// runStateFailed and runStateBlocked are the batten status states of a run a failure or a block halted.
	runStateFailed  = "failed"
	runStateBlocked = "blocked"
	// producerRunShed is the batten producer that waits on the child run, the only row a continue pass may re-enter.
	producerRunShed = "Run-Shed"
	// producerWorktreeCreate is the batten producer a start names when it claims its task's board entry.
	producerWorktreeCreate = "Worktree-Create"
	// failingPassNoticeAfter is the count of consecutive failures with one text that posts the notice.
	failingPassNoticeAfter = 3
)

// RunView is what dobby reads of one batten run it drives.
type RunView struct {
	Slug string
	// Unread is why a record of the run does not read, naming its file, and empty for a run that reads.
	// The other fields of an unread run hold only what was read before that record, and what its driver locks read as.
	Unread string `json:",omitempty"`
	// SetAside is why no pass may act on the run this tick though it is at work, and empty for any other run.
	// The run could not be judged, and Run and Verdict are then empty, or its code tip did not settle.
	SetAside string `json:",omitempty"`
	// State is batten's status state and Producer its current producer.
	State    string
	Producer string
	// HistoryLen is the length of batten's status history.
	// LastRepeats is the folded repeats of its last entry, zero for an empty history.
	HistoryLen  int
	LastRepeats int
	// Error is batten's status reason.
	Error string
	// StatusModified is the modification time of batten's own status file and ChildStatusModified that of the child's status file.
	// ChildStatusModified is zero for no file in the task worktree.
	// The file held that time while Run was derived, so a read of it at that time shows the child Run was derived from.
	StatusModified      time.Time
	ChildStatusModified time.Time
	// CancelMarker reports whether a cancel of the slug is under way:
	// an unfinished cancel intent in the batten record, or a cancel lock another process holds.
	CancelMarker bool
	// Run is the run's state derived from its tracked records.
	Run runfsm.State
	// Verdict is the act rule's answer for the run, with nothing set aside.
	Verdict runfsm.Verdict
	// DriverLockHeld reports whether the run's driver lock is held, which a pass in flight does.
	DriverLockHeld bool
	// DriverLockUnread reports whether that lock did not read; DriverLockHeld is then false.
	DriverLockUnread bool `json:",omitempty"`
	// LoopLockHeld reports whether the liveness lock of the run's detached shed loop is held.
	// Such a loop outlives the pass that started it and writes batten's status file at each step.
	LoopLockHeld bool
	// ChildDriverLockHeld reports whether the driver lock of the run's child in its task worktree is held.
	// It is read for a parked run only.
	ChildDriverLockHeld bool
	// ChildDriverLockUnread reports whether that lock did not read; ChildDriverLockHeld is then false.
	ChildDriverLockUnread bool `json:",omitempty"`
	// ChildDriving reports whether the child of a running run is driving:
	// its status reads running, and its Go driver lock or its run lock is held or its loop waiter's beat is live.
	// No parent lock record names its run, and the run's batten-watched marker is as a pass would leave it.
	// The beat is live while a loop waiter runs, and for the stale window after.
	ChildDriving bool
	// ChildHaltQuiet reports whether the child of a halted run has nothing for a pass to do yet:
	// it is blocked or failed, and a pass saw the halt and sent its notices.
	// Its binary re-step is off or not yet due, and it owes no resume re-step that is due.
	// No parent lock record names its run, and the run's batten-watched marker is as a pass would leave it.
	ChildHaltQuiet bool
	// DependencyPending reports whether the board lists a pending dependency in the run entry's current depends_on.
	DependencyPending bool
	// AheadMarked reports whether the run's board entry carries a plan-ahead mark:
	// the run plans or parks ahead of a dependency.
	AheadMarked bool
	// Waiting reports whether a live driver of the run, the child's or batten's own, is waiting out a network failure.
	// WaitDied reports whether such a driver died while it waited; the run is then stopped.
	Waiting  bool
	WaitDied bool
	// WaitProducer, WaitClass and WaitSince are the row, the failure class and the start of that wait.
	// WaitSince is zero for a wait whose record is not yet written.
	WaitProducer string
	WaitClass    string
	WaitSince    time.Time
	// Covered reports whether a pause entry covers the hub or the slug.
	Covered bool
	// PausedSince is the pause time of the oldest live entry covering the run, zero when none covers it.
	PausedSince time.Time
	// PauseHold reports whether a live entry covering the run carries a hold reason: the orch holds the run.
	PauseHold bool
	// Pause is who asked for the pause batten's own record holds.
	Pause PauseOrigin
	// HoldLiftedAt is when a hold covering the run was last lifted, zero when the pause record keeps none.
	HoldLiftedAt time.Time
	// StoppedAt is when batten recorded its newest history entry, zero for an empty history.
	StoppedAt time.Time
	// PauseRefusal reports whether batten marked its status as a pause refusal: a stop a covering pause caused.
	PauseRefusal bool
	// Held reports whether a live pause entry of the run's own scope is a bolt-hold entry.
	// The dobby lifts such an entry itself when it has no hold reason.
	// One carrying a hold reason becomes a hold instead.
	Held bool
	// WaitsOnOthers reports whether the run stands at a row where it only waits on other entries:
	// a pawl run whose landing hold does not stand, or a run at Finalize whose landing an action holds.
	// Its JSON key is the one a saved listing of another build may carry for such a run.
	WaitsOnOthers bool `json:"NoSlot"`
	// Review reports whether the run's board entry names a branch on origin that the run reviews.
	Review bool
	// EntryEnded reports whether the run's board entry is done or gone from the board, whatever batten's state says.
	// Such a run takes no slot under beam.max_runs.
	EntryEnded bool
	// PairPresent reports whether the run's task worktree is still on disk.
	PairPresent bool
	// PairKept reports whether the run is cancelled by a cancel that kept its pair, and KeptSince when that cancel finished.
	// KeptSince is zero when the record does not say.
	PairKept  bool
	KeptSince time.Time
	// OwnedElsewhere reports whether the machine registry reads the run's owner as another machine.
	OwnedElsewhere bool
	// BoltHeld reports whether an adopt hold in Bolt holds the run.
	BoltHeld bool
	// HandOverMarked reports whether this machine's hand-over mark names the run and still holds.
	HandOverMarked bool
	// PastLand reports whether the run is past its Land row, and Landed whether it landed there rather than ending without landing.
	PastLand bool
	Landed   bool
	// LandingCommit is the commit the run's landing put on its parent branch, empty when none is recorded.
	LandingCommit string
	// EmptyLanding reports whether the run's landing changed no code path on its parent branch;
	// then none of its work reached it.
	EmptyLanding bool
	// ChangeDescription is the path in the run's records of its committed change description.
	// It is set for an empty landing and empty otherwise.
	ChangeDescription string
	// Motif reports whether the run's child ran the motif recipe, whose landing leaves its entry a Sketch.
	Motif bool
	// Dossier reports whether the run's board entry is a dossier, the note a study run leaves in place of a landing.
	Dossier bool
	// ReachedParent reports whether the run's work already reached its parent branch.
	// Then only its Land and Worktree-Teardown rows are left.
	// It is read for a paused run only.
	ReachedParent bool
}

// drivable reports whether batten's state lets dobby give run a pass: running.
func drivable(run RunView) bool {
	return run.State == runStateRunning
}

// drivenNoFurther reports whether batten's state ends run for dobby: done, or cancelled whether or not its pair was kept.
// Such a run is owed no pass and takes no slot under beam.max_runs.
func drivenNoFurther(run RunView) bool {
	return run.State == runStateDone || run.State == runStateCancelled
}

// PassExit is how a `lym batten run` pass ended: its exit code and its last error text.
type PassExit struct {
	Code  int
	Error string
}

// passKind is the kind of pass dobby gives a run.
type passKind int

const (
	// passNone is no pass.
	passNone passKind = iota
	// passContinue is a continue pass, which re-enters the run at Run-Shed.
	passContinue
	// passFull is a full pass.
	passFull
)

// passTrigger is what woke the planner for one run.
type passTrigger struct {
	// ProbeTick is a probe tick, once per probe interval.
	ProbeTick bool
	// ChildWrite is a write of the child's status file.
	ChildWrite bool
	// Start is the dobby's start, or a machine sleep.
	Start bool
	// Lift is the lift of a pause entry that covered the run.
	Lift bool
	// InFlight reports whether a pass of the run this dobby spawned has not exited.
	InFlight bool
	// Advanced is the exit, read and not yet planned, of a pass that moved the run on or refused to continue it.
	Advanced bool
}

// planPass decides, for one run and trigger, none, a continue pass or a full pass.
// There is none unless batten's state is running and the act rule's verdict is act.
// There is also none while a cancel is under way: an unfinished cancel intent or a cancel lock another process holds.
// Nor is there one while a pass is in flight; a held driver lock reads as in flight.
// A write of batten's own status file triggers only when it is later than the run's last pass exit,
// so a pass's own writes never trigger the next.
// The exit of a pass that moved the run on triggers instead, so the run's next row starts at once.
// The lift of a pause that covered the run gives the full pass, and an owed full pass is given with it.
// A continue pass needs the run at Run-Shed, with no full pass owed and no lift to answer.
// Every other pass is full.
// A probe tick alone gives no continue pass to a run whose child is driving or whose child's halt is quiet:
// that pass would only find the child still at work, or its halt with nothing to do, at the cost of a chain of processes.
// A run recorded owned elsewhere gets a full pass at the lift and on each probe tick; no other trigger gives it one.
func planPass(run RunView, rs RunState, trigger passTrigger) passKind {
	if !drivable(run) || run.CancelMarker || trigger.InFlight || run.DriverLockHeld {
		return passNone
	}
	if run.Verdict.Answer != runfsm.AnswerAct {
		return passNone
	}
	if rs.OwnedElsewhere {
		if trigger.Lift || trigger.ProbeTick {
			return passFull
		}
		return passNone
	}
	battenWrite := run.StatusModified.After(rs.LastPassExit)
	changed := trigger.ChildWrite || trigger.Start || trigger.Lift || trigger.Advanced || battenWrite
	if !trigger.ProbeTick && !changed {
		return passNone
	}
	if rs.FullPassOwed || run.Producer != producerRunShed || trigger.Lift {
		return passFull
	}
	if (run.ChildDriving || run.ChildHaltQuiet) && !changed {
		return passNone
	}
	return passContinue
}

// flight is a pass dobby spawned whose exit no tick has read yet.
type flight struct {
	exit <-chan PassExit
	full bool
	// first marks the first pass of a task dobby started from the board, which has no run yet.
	// fingerprint is the board entry dobby read for it.
	first       bool
	fingerprint string
	// planAhead marks a first pass that starts its task ahead of a pending dependency.
	planAhead bool
	// review marks a first pass of a task that reviews a branch, which takes no slot.
	review bool
	// historyLen and producer are the run's history length and producer when the pass was spawned, zero for a first pass.
	historyLen int
	producer   string
	// ended reports whether the loop's wait received the pass's exit, which result then holds.
	ended  bool
	result PassExit
	// counted reports whether the time in flight is counted yet.
	// countedFrom is the awake clock's reading it is counted from.
	counted     bool
	countedFrom time.Duration
}

// passEnd is a pass exit a tick read, with the run's history length and producer when the pass was spawned.
type passEnd struct {
	code       int
	historyLen int
	producer   string
}

// drivePasses reads exited passes, owes full passes, and spawns the pass each listed run's trigger calls for.
// It records the listing it read in the listing record.
// A run that does not read is planned no pass, keeps its state entry and is noticed once per episode.
// A run the listing sets aside is treated the same way, with no notice.
// A run a panicked or given-up pass halts is planned no pass, and leaves d.busy alone.
// A run batten does not read running gets the full pass its lifted pause episode owes.
// A listed run whose verdict hands it over while its pair is here owes the catch-up from origin.
// The bolt-hold entries of the runs the catch-up covers are synced with the hold.
// A done or cancelled run is driven no further.
// Unless a pass of it is in flight, it takes no slot, is planned no pass, and its state entry is dropped.
// It leaves d.busy set while any run is in flight or could be given a pass on the next probe tick.
// A run whose child drives, or whose child's halt is quiet, sets it too.
func (d *daemon) drivePasses(ctx context.Context, now time.Time) error {
	d.tickCtx = ctx
	d.collectExits(now)
	runs, err := d.listRuns()
	if err != nil {
		return fmt.Errorf("list the runs: %w", err)
	}
	d.logRunChanges(now, runs)
	d.recordListing(now, runs)
	runs = d.setAsideUnread(runs)
	d.listedRuns = slices.Clone(runs)
	d.oweHandOverCatchUp(d.listedRuns)
	d.syncBoltHold(ctx)
	runs = slices.DeleteFunc(runs, func(run RunView) bool {
		_, inFlight := d.flights[run.Slug]
		return drivenNoFurther(run) && !inFlight
	})
	d.runs = runs
	if err := d.recordOwed(runs, d.unreadRuns); err != nil {
		return err
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	d.noticeUnreadRuns(ctx, now, runs, current)
	d.panicHalted, err = d.settlePanicHalts(now, runs, current)
	if err != nil {
		return err
	}

	d.busy = false
	for _, run := range runs {
		rs := current.Runs[run.Slug]
		trigger := d.triggerFor(run)
		kind := passNone
		if !d.panicHalted[run.Slug] {
			kind = planPass(run, rs, trigger)
			if kind == passNone {
				kind = planLiftPass(run, rs, trigger)
			}
		}
		if kind == passNone {
			delete(d.heldExits, run.Slug)
		}
		if !trigger.InFlight && (!drivable(run) || run.CancelMarker || run.Verdict.Answer != runfsm.AnswerAct) {
			// No pass answers the lift while the run cannot be given one, and a later pass must not inherit it.
			delete(d.liftPending, run.Slug)
		}
		probe := passTrigger{ProbeTick: true}
		switch {
		case trigger.InFlight:
			d.busy = true
		case kind != passNone:
			d.busy = true
			d.spawn(run, kind, now)
		case d.panicHalted[run.Slug]:
		case planPass(run, rs, probe) != passNone || planLiftPass(run, rs, probe) != passNone || drivable(run) && (run.ChildDriving || run.ChildHaltQuiet):
			// A run whose child drives or whose child's halt is quiet gets no pass from a probe tick.
			// Its notices and stall watch still run on one, and a later probe tick reads whether its halt turned due.
			d.busy = true
		}
	}
	// An unread run is planned nothing this tick, so its exit is kept for the tick that reads it again.
	for _, run := range d.unreadRuns {
		d.holdExit(run.Slug)
	}
	// Cleared only once planned, so a tick that fails before this keeps the exits for the next one.
	d.exitsRead = nil
	listed := make(map[string]bool, len(runs))
	for _, run := range slices.Concat(runs, d.unreadRuns) {
		listed[run.Slug] = true
	}
	for slug := range d.liftPending {
		if !listed[slug] {
			delete(d.liftPending, slug)
		}
	}
	for slug := range d.heldExits {
		if !listed[slug] {
			delete(d.heldExits, slug)
		}
	}
	return nil
}

// listRuns lists the runs the tick plans for.
// A probe tick lists every run.
// So does a tick that owes every run a full pass.
// So does one whose last tick left no listing to build on, or listed a run that does not read or is set aside.
// So does one after a watch change that may touch every run.
// Any other tick reads again only the runs a watch change or a pass exit named.
// It keeps the last listing's view of every other run, so a change of one run does not judge every run again.
// A failed listing leaves none to build on, and neither does a read that leaves out a run the last listing held:
// that run has left or failed to read for a moment, and a listing of every run tells which.
// A tick that lists every run drops the kept readings, and any other may use those its named runs cannot have touched.
func (d *daemon) listRuns() ([]RunView, error) {
	d.listingShort = false
	changes := WatchChanges{All: true}
	if d.changed != nil {
		changes = d.changed()
	}
	if d.deps.RunsOf == nil || d.probeDue || d.owesAll || !d.listingKept || changes.All {
		d.kept = keptReadings{}
		runs, err := d.deps.Runs()
		d.listingKept = err == nil
		return runs, err
	}
	named := slices.Clone(changes.Slugs)
	for slug := range d.exitsRead {
		named = append(named, slug)
	}
	slices.Sort(named)
	named = slices.Compact(named)
	d.reuseReadings(named)
	if len(named) == 0 {
		return slices.Clone(d.listedRuns), nil
	}
	fresh, err := d.deps.RunsOf(named)
	if err != nil {
		d.listingKept = false
		return nil, err
	}
	if dropsHeldRun(d.listedRuns, named, fresh) {
		d.listingKept, d.listingShort = false, true
	}
	if changesLandings(d.listedRuns, named, fresh) {
		d.kept.landingsRead = false
	}
	return mergeListing(d.listedRuns, named, fresh), nil
}

// dropsHeldRun reports whether a run of kept that named names is missing from fresh.
func dropsHeldRun(kept []RunView, named []string, fresh []RunView) bool {
	return slices.ContainsFunc(kept, func(run RunView) bool {
		return slices.Contains(named, run.Slug) && !slices.ContainsFunc(fresh, func(read RunView) bool { return read.Slug == run.Slug })
	})
}

// mergeListing returns kept with each run of fresh in place of its kept view.
// It leaves out each run of named that fresh lacks.
// A run of fresh that kept lacks goes at the end.
func mergeListing(kept []RunView, named []string, fresh []RunView) []RunView {
	unplaced := make(map[string]RunView, len(fresh))
	for _, run := range fresh {
		unplaced[run.Slug] = run
	}
	merged := make([]RunView, 0, len(kept)+len(fresh))
	for _, run := range kept {
		if view, read := unplaced[run.Slug]; read {
			merged = append(merged, view)
			delete(unplaced, run.Slug)
			continue
		}
		if !slices.Contains(named, run.Slug) {
			merged = append(merged, run)
		}
	}
	for _, run := range fresh {
		if _, left := unplaced[run.Slug]; left {
			merged = append(merged, run)
		}
	}
	return merged
}

// runLabel returns the state a run's log lines name: the run's FSM state.
// A state other than running and landed also names the producer.
func runLabel(run RunView) string {
	if run.Run == runfsm.Running || run.Run == runfsm.Landed {
		return string(run.Run)
	}
	return string(run.Run) + " at " + run.Producer
}

// logRunChanges logs each listed run whose label differs from the one last logged.
// It forgets the runs that are not listed, and passes over one listed without a judged state.
// A run first seen logs its label alone.
// The memory is in process only, so a re-exec logs no change it did not see.
// The call after a start heartbeat that could not read the runs records the labels without logging.
func (d *daemon) logRunChanges(now time.Time, runs []RunView) {
	if d.primeOwed {
		d.primeOwed = false
		d.primeLoggedRuns(runs)
		return
	}
	if d.loggedRuns == nil {
		d.loggedRuns = map[string]string{}
	}
	listed := make(map[string]bool, len(runs))
	for _, run := range runs {
		listed[run.Slug] = true
		if leftAlone(run) && run.Run == "" {
			continue
		}
		label := runLabel(run)
		old, known := d.loggedRuns[run.Slug]
		switch {
		case !known:
			d.logLine(now, "run "+run.Slug+": "+label)
		case old != label:
			d.logLine(now, "run "+run.Slug+": "+old+" -> "+label)
		}
		d.loggedRuns[run.Slug] = label
	}
	for slug := range d.loggedRuns {
		if !listed[slug] {
			delete(d.loggedRuns, slug)
		}
	}
}

// primeLoggedRuns records the label of every listed run with a judged state as logged, without logging a line.
func (d *daemon) primeLoggedRuns(runs []RunView) {
	d.loggedRuns = make(map[string]string, len(runs))
	for _, run := range runs {
		if leftAlone(run) && run.Run == "" {
			continue
		}
		d.loggedRuns[run.Slug] = runLabel(run)
	}
}

// heartbeat logs one line naming every run still driven with its FSM state and producer, or that there are none.
// It records now as the last heartbeat.
// It reads the runs itself when runs is nil, and a failed read is logged in the line's place.
// The first heartbeat that reads the runs also records every listed run's label as logged,
// so a re-exec logs no change for a run that did not change.
func (d *daemon) heartbeat(now time.Time, runs []RunView) {
	d.lastHeartbeat = now
	if runs == nil {
		listed, err := d.deps.Runs()
		if err != nil {
			d.logLine(now, logOpenHeartbeat+heartbeatUnreadableOpen+oneLine(err.Error()))
			d.primeOwed = d.loggedRuns == nil
			return
		}
		runs = listed
	}
	if d.loggedRuns == nil {
		d.primeOwed = false
		d.primeLoggedRuns(runs)
	}
	var items []string
	for _, run := range runs {
		if _, inFlight := d.flights[run.Slug]; drivenNoFurther(run) && !inFlight {
			continue
		}
		state := string(run.Run)
		if leftAlone(run) && state == "" {
			state = heartbeatUnjudged
		}
		items = append(items, run.Slug+" "+state+" "+run.Producer)
	}
	if len(items) == 0 {
		d.logLine(now, logOpenHeartbeat+heartbeatNoRuns)
		return
	}
	d.logLine(now, logOpenHeartbeat+strings.Join(items, heartbeatSeparator))
}

// oneLine folds text onto a single line, so a multi-line error stays one log line.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// recordOwed owes every listed run a full pass while the dobby owes all, and drops the records of runs no longer listed.
// It also records the next pause episode of each run of runs.
// unread holds the listed runs that do not read, which runs lacks.
func (d *daemon) recordOwed(runs, unread []RunView) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		recordPauseEpisodes(s, runs)
		listed := make(map[string]bool, len(runs)+len(unread))
		for _, run := range slices.Concat(runs, unread) {
			listed[run.Slug] = true
			if d.owesAll {
				rs := s.Runs[run.Slug]
				rs.FullPassOwed = true
				if s.Runs == nil {
					s.Runs = map[string]RunState{}
				}
				s.Runs[run.Slug] = rs
			}
		}
		for slug := range s.Runs {
			if !listed[slug] {
				delete(s.Runs, slug)
			}
		}
		return nil
	})
}

// triggerFor returns what woke the planner for run and updates the memory the next tick compares against.
// A child write that arrives while a pass is in flight is kept for the tick after the pass exits.
// A pass that exited 0 moved the run on when the run's producer or history length differs from when it was spawned;
// one that yielded where the run stood did not, so a run waiting at a row is not given a pass on every wake.
func (d *daemon) triggerFor(run RunView) passTrigger {
	_, inFlight := d.flights[run.Slug]
	trigger := passTrigger{ProbeTick: d.probeDue, Start: d.owesAll, InFlight: inFlight}
	end, exited := d.exitsRead[run.Slug]
	if !exited {
		end, exited = d.heldExits[run.Slug]
	}
	if exited {
		moved := run.HistoryLen != end.historyLen || run.Producer != end.producer
		trigger.Advanced = end.code == PassExitContinueRefused || end.code == 0 && moved
	}
	if !inFlight {
		seen, known := d.childSeen[run.Slug]
		trigger.ChildWrite = known && run.ChildStatusModified.After(seen)
		d.childSeen[run.Slug] = run.ChildStatusModified
	}
	if d.wasCovered[run.Slug] && !run.Covered {
		d.liftPending[run.Slug] = true
	}
	d.wasCovered[run.Slug] = run.Covered
	trigger.Lift = d.liftPending[run.Slug]
	return trigger
}

// spawn starts a pass of the given kind for run.
// A spawn that fails counts as a failed pass whose text is the spawn error.
// While a re-exec holds the passes, a replaced binary's or the one owed for a panic or a give-up, it starts none,
// and the run keeps the lift and the pass exit it may owe.
func (d *daemon) spawn(run RunView, kind passKind, now time.Time) {
	if d.passesHeld {
		d.holdExit(run.Slug)
		return
	}
	delete(d.heldExits, run.Slug)
	full := kind != passContinue
	exit, err := d.deps.SpawnPass(run.Slug, !full, false)
	delete(d.liftPending, run.Slug)
	if err != nil {
		d.passExited(run.Slug, full, 1, err.Error(), now)
		return
	}
	d.flights[run.Slug] = flight{exit: exit, full: full, historyLen: run.HistoryLen, producer: run.Producer}
}

// holdExit keeps the pass exit read for the run slug, if any, for a later tick to plan from.
func (d *daemon) holdExit(slug string) {
	end, exited := d.exitsRead[slug]
	if !exited {
		return
	}
	if d.heldExits == nil {
		d.heldExits = map[string]passEnd{}
	}
	d.heldExits[slug] = end
}

// logLine writes one line to the dobby's log, stamped with at.
func (d *daemon) logLine(at time.Time, text string) {
	if d.deps.Log != nil {
		d.deps.Log(d.geom.LogPath, at.UTC().Format(time.RFC3339)+" "+text, true)
	}
}

// collectExits reads the exit of every pass that has ended, without waiting for one that has not.
// That includes an exit the loop's wait already received.
// It adds the exits it read to d.exitsRead for the pass planning.
// A pass in flight past its limit is given up: it is read as exited with PassExitOverdue.
// A panicked or overdue exit, a first pass's included, owes the re-exec and holds every pass from this tick on.
func (d *daemon) collectExits(now time.Time) {
	if d.exitsRead == nil {
		d.exitsRead = map[string]passEnd{}
	}
	for slug, f := range d.flights {
		exit := f.result
		if !f.ended {
			select {
			case received, ok := <-f.exit:
				exit = readExit(received, ok)
			default:
				if !d.passOverdue(slug, f) {
					continue
				}
				exit = overdueExit(slug)
			}
		}
		delete(d.flights, slug)
		d.exitsRead[slug] = passEnd{code: exit.Code, historyLen: f.historyLen, producer: f.producer}
		if leavesPassBehind(exit.Code) {
			d.owePanicReexec(slug)
		}
		if f.first {
			d.firstPassExited(slug, f, exit, now)
			continue
		}
		d.passExited(slug, f.full, exit.Code, exit.Error, now)
	}
}

// readExit returns the exit a pass's channel delivered, or a failure for a channel closed without one.
// ok is the second result of the receive.
func readExit(exit PassExit, ok bool) PassExit {
	if !ok {
		return PassExit{Code: 1, Error: "the pass ended without reporting an exit"}
	}
	return exit
}

// passExited reads how a pass of slug exited.
// Exit 0 clears the run's failing-pass count and noticed texts.
// It also clears the owed full pass when the pass was full.
// A refused continue pass owes a full pass.
// A covered pass, and one a live batten driver of the run refused, count as no failure.
// The owned-elsewhere, origin-wait, board-push-deferred and refused-catch-up exits are never a failing pass.
// Each of them owes the catch-up from origin.
// Any other exit counts a failure by its error text.
// Once the count reaches the notice threshold, one notice per error text goes to the nearest live orch.
// A panicked or overdue exit counts no failure: it marks the run halted, and its notice goes out at once.
func (d *daemon) passExited(slug string, full bool, code int, errText string, at time.Time) {
	noticeDue, failingStarted, succeedsAgain := false, false, false
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		rs := s.Runs[slug]
		rs.LastPassExit = at
		switch code {
		case 0:
			succeedsAgain = rs.FailingPassCount > 0
			rs.FailingPassError, rs.FailingPassCount, rs.Noticed = "", 0, nil
			if full {
				rs.FullPassOwed = false
				rs.OwnedElsewhere, rs.OwnerNoticeSent = false, false
			}
		case PassExitContinueRefused:
			rs.FullPassOwed = true
		case PassExitCovered, PassExitDriverLive, PassExitOwnedElsewhere, PassExitOriginWait, PassExitCatchUpRefused, PassExitBoardPushDeferred:
		case PassExitPanicked, PassExitOverdue:
			rs.PassPanic = &PassPanic{At: at, Error: errText}
		default:
			if errText == rs.FailingPassError {
				rs.FailingPassCount++
			} else {
				rs.FailingPassError, rs.FailingPassCount = errText, 1
			}
			failingStarted = rs.FailingPassCount == 1
			noticeDue = rs.FailingPassCount >= failingPassNoticeAfter && !slices.Contains(rs.Noticed, errText)
		}
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		s.Runs[slug] = rs
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the pass exit could not be recorded", "slug", slug, "error", err)
		if leavesPassBehind(code) {
			d.owePanicMark(slug, PassPanic{At: at, Error: errText})
			d.panickedPassHalted(slug, code, errText, at)
		}
		return
	}
	if failingStarted {
		d.logLine(at, "pass "+slug+" failing: "+oneLine(errText))
	}
	if succeedsAgain {
		d.logLine(at, "pass "+slug+" succeeds again")
	}
	if noticeDue {
		d.noticeFailingPass(slug, errText)
	}
	if leavesPassBehind(code) {
		d.panickedPassHalted(slug, code, errText, at)
	}
	if code == PassExitOriginWait || code == PassExitCatchUpRefused || code == PassExitBoardPushDeferred {
		d.oweCatchUp()
	}
	if code == PassExitOwnedElsewhere {
		d.ownedElsewhere(d.tickCtx, slug, at)
	}
}

// noticeFailingPass posts the failing-pass notice for slug and records the text as noticed once it went out.
func (d *daemon) noticeFailingPass(slug, errText string) {
	line := fmt.Sprintf("%s: batten pass keeps failing: %s; way forward: fix the cause the text names, then run lym batten run %s; lym batten status %s shows the run", slug, errText, slug, slug)
	if err := d.deps.Notice(d.tickCtx, line); err != nil {
		logger.Warn("dobbyengine: the failing-pass notice did not go out", "slug", slug, "error", err)
		return
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		rs := s.Runs[slug]
		rs.Noticed = append(rs.Noticed, errText)
		s.Runs[slug] = rs
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the noticed failing-pass text could not be recorded", "slug", slug, "error", err)
	}
}
