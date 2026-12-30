// view.go builds the View of one dobby from what a reader outside its process can read.
// It draws on the dobby's liveness, its state record, beam.yaml, the runs it drives and the board.

package dobbyengine

import (
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// View is one reading of a dobby: whether it is alive, its beam.max_runs and, when read, beam.hub_max_runs.
// It also lists the runs it drives and the released tasks with no run listed yet, those being started included.
type View struct {
	// RunsFrom names where Runs were listed, RunsFromSaved or RunsFromBuilt; empty when the builder did not say.
	RunsFrom string `json:"runs_from,omitempty"`
	// RunsListedAt is when the dobby wrote the saved listing Runs were drawn from;
	// zero for a built listing and for a record that carries no stamp.
	RunsListedAt time.Time `json:"runs_listed_at,omitzero"`
	// Alive reports whether the dobby's lock is held.
	Alive bool `json:"alive"`
	// MaxRuns is beam.max_runs, the cap on the runs in flight.
	MaxRuns int `json:"max_runs"`
	// HubMaxRuns is beam.hub_max_runs, the cap on the runs in flight across the hub; nil when the view read no hub cap.
	HubMaxRuns *int `json:"hub_max_runs,omitempty"`
	// Runs are the runs the dobby drives that are neither done nor cancelled, by slug.
	Runs []ViewRun `json:"runs"`
	// Waiting are the released tasks with no run listed yet, in the order of the tasks the view is built from.
	// Those being started are among them.
	Waiting []WaitingTask `json:"waiting"`
	// CatchUp is the catch-up from origin the dobby waits on, nil when it waits on none.
	CatchUp *CatchUpWait `json:"catch_up,omitempty"`
	// Kept are the pairs that cancels of the dobby's runs kept and that still stand, by slug.
	Kept []KeptPair `json:"kept,omitempty"`
}

// KeptPair is the pair of a cancelled run whose cancel kept it, still on disk.
type KeptPair struct {
	Slug string `json:"slug"`
	// Since is when the cancel finished; zero when the record does not say.
	Since time.Time `json:"since,omitzero"`
}

// ViewRun is one run a dobby drives.
type ViewRun struct {
	Slug     string `json:"slug"`
	State    string `json:"state"`
	Producer string `json:"producer"`
	// PassInFlight reports whether the run's driver lock is held, which means a pass is in flight.
	PassInFlight bool `json:"pass_in_flight,omitempty"`
	// LastPassExit is when the run's last pass exited; zero when the record holds none.
	LastPassExit     time.Time `json:"last_pass_exit,omitzero"`
	FullPassOwed     bool      `json:"full_pass_owed,omitempty"`
	OwnedElsewhere   bool      `json:"owned_elsewhere,omitempty"`
	FailingPassError string    `json:"failing_pass_error,omitempty"`
	FailingPassCount int       `json:"failing_pass_count,omitempty"`
	// LandNotice reports whether beam.land_notice read on for the run while the dobby saw it ahead of its Land row.
	LandNotice bool `json:"land_notice,omitempty"`
	// PushOwed reports whether the run's act rule waits on an owed push, and PushOwedError is that push's last error.
	PushOwed      bool   `json:"push_owed,omitempty"`
	PushOwedError string `json:"push_owed_error,omitempty"`
	// CodeTipOwed is the code tip origin lacks that the run's act rule waits on, empty when it waits on none.
	// CodeTipMachine is the machine that owes that tip, empty when the record does not say.
	CodeTipOwed    string `json:"code_tip_owed,omitempty"`
	CodeTipMachine string `json:"code_tip_machine,omitempty"`
}

// WaitingTask is one released task with no run yet, with everything that holds it back.
type WaitingTask struct {
	Slug string `json:"slug"`
	// Starting reports whether the dobby is starting the task; every other field but Slug is then empty.
	Starting bool `json:"starting,omitempty"`
	// Dependencies are its dependencies that are not met.
	// Each is a slug of this board, or `<hub shortname>:<slug>` for another hub's entry.
	Dependencies []string `json:"dependencies,omitempty"`
	// PlanAhead reports whether the task starts ahead of its Dependencies, which then hold nothing back.
	PlanAhead      bool `json:"plan_ahead,omitempty"`
	OwnedElsewhere bool `json:"owned_elsewhere,omitempty"`
	// Paused reports whether a pause entry covers the hub or the slug.
	Paused bool `json:"paused,omitempty"`
	// HeldBy is the machine of the adopt hold that holds the task, empty when none does.
	HeldBy string `json:"held_by,omitempty"`
	// BudgetReached names the limits reached by a budget that holds the task's start, empty when none does.
	BudgetReached string `json:"budget_reached,omitempty"`
	// OperatorSteps are the slugs of the user notes whose steps hold the task's start.
	OperatorSteps []string `json:"operator_steps,omitempty"`
	// StartRefusal is the refusal every start of the slug gets, such as one for a finished run record of the same slug;
	// while it stands, no pass is spawned.
	StartRefusal string `json:"start_refusal,omitempty"`
	// Refusal is the text of the last refused start of the entry, if that start was for the entry as it now reads.
	Refusal string `json:"refusal,omitempty"`
	// NextTry is when the backoff of the entry's last start runs out; zero once it has.
	NextTry time.Time `json:"next_try,omitzero"`
	// AtMaxRuns reports whether the runs in flight fill beam.max_runs before this task's turn.
	AtMaxRuns bool `json:"at_max_runs,omitempty"`
	// AtPlanAheadMax reports whether beam.max_runs is filled by runs ahead of dependencies before this task's turn.
	AtPlanAheadMax bool `json:"at_plan_ahead_max,omitempty"`
	// AtHubMaxRuns reports whether the runs in flight across the hub fill beam.hub_max_runs before this task's turn.
	AtHubMaxRuns bool `json:"at_hub_max_runs,omitempty"`
	// HubUnread reports whether the runs in flight across the hub did not read, which holds this task's turn back.
	HubUnread bool `json:"hub_unread,omitempty"`
	// FrontFirst is the slug of the worktree's open front task; while it stands, no other task starts.
	FrontFirst string `json:"front_first,omitempty"`
	// ReadyHold reports whether the beam is flagged ready, which holds every start of the worktree back.
	ReadyHold bool `json:"ready_hold,omitempty"`
	// AccountWait is the wait for account room that holds the task's start, nil when no account refuses it.
	// A task in that wait takes no slot.
	AccountWait *AccountWait `json:"account_wait,omitempty"`
}

// Ready reports whether nothing holds the task back, so the dobby starts it on its next tick.
func (w WaitingTask) Ready() bool {
	return !w.Starting && (len(w.Dependencies) == 0 || w.PlanAhead) && !w.OwnedElsewhere && !w.Paused && w.HeldBy == "" && w.BudgetReached == "" && len(w.OperatorSteps) == 0 && w.StartRefusal == "" && w.NextTry.IsZero() && !w.AtMaxRuns && !w.AtPlanAheadMax && !w.AtHubMaxRuns && !w.HubUnread && w.FrontFirst == "" && !w.ReadyHold && w.AccountWait == nil
}

// Where a View's runs were listed.
const (
	// RunsFromSaved is a live dobby's saved Listing record, drawn on without reading any run's files.
	RunsFromSaved = "saved"
	// RunsFromBuilt is a listing the reader built by reading and judging every run's files.
	RunsFromBuilt = "built"
)

// ViewInput is everything one view is built from.
type ViewInput struct {
	// RunsFrom and RunsListedAt say where Runs were listed; the View carries them as given.
	RunsFrom     string
	RunsListedAt time.Time
	// Worktree is the name of the dobby's worktree; for the prime's dobby, it is the prime's name.
	Worktree string
	// Project is the dobby's beam slug, empty for the prime's dobby; it names the front tasks that hold this dobby's starts.
	Project string
	Alive   bool
	Config  Config
	// Hub is the hub-wide cap and the runs the hub's other dobbies drive; nil reads no hub cap.
	Hub *HubSlots
	// HubUnread reports that the hub's slots were asked for and did not read; Hub is then nil.
	HubUnread bool
	Record    State
	Runs      []RunView
	Tasks     []TaskView
	// Covers reports whether a live pause entry covers the hub or slug.
	Covers func(slug string) bool
	Now    time.Time
}

// BuildView returns the View of the dobby in.
// A done run takes a slot only while its driver lock is held, and a cancelled one takes none, its pair kept or not.
// A task waits while it is released to the worktree and not started.
// A task a live dobby is starting is listed among them until its run is, and counts under every cap as that run will.
// The slots of beam.max_runs go to the waiting tasks in the order the dobby starts them.
// With a Hub, beam.hub_max_runs holds back the tasks past the slots the hub's other dobbies and this one leave free.
// With HubUnread, every task that would take a slot is held back.
// A task starting ahead of its pending dependencies is held back while the listed runs ahead of theirs,
// and the plan-ahead starts before it, fill beam.max_runs; such a held task takes no slot.
// A task held by beam.max_runs or the hub cap counts as no plan-ahead start.
// An open front task of the worktree holds every other waiting task back and takes no slot under either cap,
// but the plan-ahead bound still holds it.
// While the record carries the ready hold, every waiting task is held and none takes a slot.
// A task whose start record carries an account wait for the entry as it now reads is held and takes no slot either.
func BuildView(in ViewInput) View {
	view := View{
		RunsFrom: in.RunsFrom, RunsListedAt: in.RunsListedAt,
		Alive: in.Alive, MaxRuns: in.Config.MaxRuns, Runs: []ViewRun{}, Waiting: []WaitingTask{}, CatchUp: in.Record.CatchUp,
	}
	listed := slices.Clone(in.Runs)
	slices.SortFunc(listed, func(a, b RunView) int { return strings.Compare(a.Slug, b.Slug) })
	for _, run := range listed {
		if keptPair(run) {
			view.Kept = append(view.Kept, KeptPair{Slug: run.Slug, Since: run.KeptSince})
		}
	}
	runs := slices.DeleteFunc(listed, drivenNoFurther)
	for _, run := range runs {
		view.Runs = append(view.Runs, viewRunOf(run, in.Record))
	}

	starting := startingTasks(in)
	startingSlots, startingAhead := startingLoad(in, starting)
	// The driver locks the run views carry stand in for the dobby's own passes in flight, which no reader outside it sees.
	// Such a reader cannot tell the dobby's own pass from a hand-run driver, so the count is the closest a held lock gives.
	taken := slotsTaken(in.Runs, in.Record, func(string) bool { return false }) + startingSlots
	slots := in.Config.MaxRuns - taken
	hubSlots := 0
	if in.Hub != nil {
		view.HubMaxRuns = new(in.Hub.MaxRuns)
		hubSlots = in.Hub.MaxRuns - in.Hub.OtherRuns - taken
	}
	ahead := startingAhead
	for _, run := range in.Runs {
		if countsAhead(run, in.Record) {
			ahead++
		}
	}
	front, frontOpen := openFront(in.Tasks, in.Project)
	for _, task := range in.Tasks {
		if starting[task.Slug] {
			view.Waiting = append(view.Waiting, WaitingTask{Slug: task.Slug, Starting: true})
			continue
		}
		if !released(task, in.Worktree) {
			continue
		}
		covered := in.Covers(task.Slug)
		waiting := WaitingTask{Slug: task.Slug, Dependencies: task.PendingDependencies, PlanAhead: task.PlanAhead, OwnedElsewhere: task.OwnedElsewhere, Paused: covered, HeldBy: task.HeldBy, BudgetReached: boardengine.ReachedText(task.BudgetReached), StartRefusal: task.StartRefusal, ReadyHold: in.Record.ReadyHold != nil}
		if len(task.OperatorSteps) > 0 {
			waiting.OperatorSteps = boardengine.StepSlugs(task.OperatorSteps)
		}
		if frontOpen && task.Slug != front.Slug {
			waiting.FrontFirst = front.Slug
		}
		if attempt, found := in.Record.Starts[task.Slug]; found && attempt.EntryFingerprint == task.Fingerprint {
			waiting.Refusal = attempt.Refusal
			waiting.AccountWait = attempt.AccountWait
			if in.Now.Before(attempt.NextTry) {
				waiting.NextTry = attempt.NextTry
			}
		}
		isFront := frontOpen && task.Slug == front.Slug
		if !heldByEntry(task, covered) && waiting.NextTry.IsZero() && waiting.FrontFirst == "" && !isFront && !task.Review && !waiting.ReadyHold && waiting.AccountWait == nil {
			waiting.AtMaxRuns = slots <= 0
			waiting.AtPlanAheadMax = !waiting.AtMaxRuns && startsAhead(task) && ahead >= in.Config.MaxRuns
			if !waiting.AtPlanAheadMax {
				waiting.AtHubMaxRuns = in.Hub != nil && hubSlots <= 0
				waiting.HubUnread = in.HubUnread
				slots--
				hubSlots--
				if startsAhead(task) && !waiting.AtMaxRuns && !waiting.AtHubMaxRuns && !waiting.HubUnread {
					ahead++
				}
			}
		}
		// The open front task and a review start past the run caps, so only the plan-ahead bound can hold them.
		if (isFront || task.Review) && !heldByEntry(task, covered) && waiting.NextTry.IsZero() && !waiting.ReadyHold {
			waiting.AtPlanAheadMax = startsAhead(task) && ahead >= in.Config.MaxRuns
		}
		view.Waiting = append(view.Waiting, waiting)
	}
	return view
}

// viewRunOf returns the listed run as a view shows it, with what record says of it.
func viewRunOf(run RunView, record State) ViewRun {
	rs := record.Runs[run.Slug]
	viewRun := ViewRun{
		Slug: run.Slug, State: run.State, Producer: run.Producer,
		PassInFlight: run.DriverLockHeld, LastPassExit: rs.LastPassExit,
		FullPassOwed: rs.FullPassOwed, OwnedElsewhere: rs.OwnedElsewhere,
		FailingPassError: rs.FailingPassError, FailingPassCount: rs.FailingPassCount,
		LandNotice: record.LandNotices[run.Slug].Requested,
	}
	switch run.Verdict.Reason {
	case runfsm.ReasonPushOwed:
		viewRun.PushOwed, viewRun.PushOwedError = true, run.Verdict.PushOwedError
	case runfsm.ReasonCodeTip:
		viewRun.CodeTipOwed, viewRun.CodeTipMachine = run.Verdict.CodeTip, run.Verdict.CodeTipMachine
	}
	return viewRun
}

// startingTasks returns the slugs of the tasks the live dobby of in is starting and that have no run in progress yet.
// It is empty for a dobby that is not alive, whose record may still name the starts it died in.
func startingTasks(in ViewInput) map[string]bool {
	starting := map[string]bool{}
	if !in.Alive {
		return starting
	}
	for slug, start := range in.Record.Starts {
		started := slices.ContainsFunc(in.Runs, func(run RunView) bool { return run.Slug == slug && !drivenNoFurther(run) })
		if start.Starting && !started {
			starting[slug] = true
		}
	}
	return starting
}

// startingLoad returns how many slots the tasks of in named in starting take, and how many of them start ahead.
// A task with a listed run of an earlier start is left out, since that run is judged for its slot by itself.
func startingLoad(in ViewInput, starting map[string]bool) (slots, ahead int) {
	for _, task := range in.Tasks {
		if !starting[task.Slug] || slices.ContainsFunc(in.Runs, func(run RunView) bool { return run.Slug == task.Slug }) {
			continue
		}
		if !task.Review {
			slots++
		}
		if startsAhead(task) {
			ahead++
		}
	}
	return slots, ahead
}
