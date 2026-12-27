// runs.go defines HubRun, one run of a hub as the panels show it, with the facts of its halt, asks, notices and sessions.

package hubview

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// inFlightStates are the run states of a run in flight: started and neither landed nor cancelled.
var inFlightStates = []runfsm.State{
	runfsm.Starting, runfsm.Running, runfsm.Halted, runfsm.Paused, runfsm.Parked, runfsm.Landing, runfsm.Cancelling,
}

// HubRun is one run of a hub, read from this machine's records.
// A run another machine owns is read from its pushed records, as this machine last fetched them.
// An entry with no slug is no run: it holds only the asking sessions of the hub's prime.
type HubRun struct {
	Slug string
	// Handle and Title are those of the run's board entry, empty for a run with none.
	Handle string
	Title  string
	State  runfsm.State
	// Row is the run's current row.
	Row string
	// RowSince is when the run reached its current row, zero when its records name no time.
	RowSince time.Time
	// OwnedElsewhere reports that another machine owns the run.
	OwnedElsewhere bool
	// Owner is the machine the board names as the run's effective owner.
	Owner string
	// AdoptSubject is the subject `lym adopt` takes to bring the run to this machine.
	AdoptSubject string
	// PushedAt is when the records of a run another machine owns were last pushed.
	// It is zero when unknown and for any other run.
	PushedAt time.Time
	// Halt is the halt of a halted run, nil for any other run.
	Halt *Halt
	// Asks are the run's parent asks that wait for an answer.
	Asks []ParentAsk
	// Notices are the dobby's notices whose episode still lasts.
	Notices []Notice
	// PullRequest is the run's pull request while it waits for the operator's word, nil otherwise.
	PullRequest *PullRequest
	// Asking are the run's sessions that wait on a dialog.
	Asking []AskingSession
	// Recipe is the recipe of the run's task worktree, and Rows its rows in recipe order.
	// Both are empty when the task worktree does not stand on this machine.
	Recipe string
	Rows   []string
	// Beam is the slug of the beam whose queue the run belongs to, the root subject for the hub's prime.
	Beam string
	// History is the history of the run's current step, oldest first: its task worktree's run, or batten's before it.
	History []shedengine.HistoryEntry
	// ResumeRefusal is why the act rule refuses a resume of the run, empty when it lets one act.
	ResumeRefusal string
	// PauseRefusal, GotoRefusal and DecisionRefusal are why the run's state refuses each verb, empty when it acts.
	PauseRefusal    string
	GotoRefusal     string
	DecisionRefusal string
	// WorktreeHere reports, for a run this machine owns, that its task worktree stands here.
	WorktreeHere bool
	// Running reports that the status History belongs to reads running, whatever State derives to.
	Running bool
	// LiveSession reports that a session of the run still lives, so its cost is not yet recorded.
	// Running does not say it, since it also holds while a row runs no session, such as a gate.
	LiveSession bool
}

// Halt is what a halted run's records say about its halt.
type Halt struct {
	// Class is the halt's stop class, empty for a halt that records none, such as a wait by design.
	Class stopclass.Class
	// HaltsAtRow is the halt count at the halt's row, the halt itself among them.
	HaltsAtRow int
	// StuckCause is the cause the halt's row named, empty when it named none.
	StuckCause string
	// Since is when the run halted.
	Since time.Time
	// ChaseAfter is how long a halt another settler holds waits before it is chased.
	ChaseAfter time.Duration
	// Awaiting reports that the run stands awaiting, so a halt of it that records no class is a wait by design.
	Awaiting bool
	// Circling names the circling actions open for the halt.
	Circling []string
}

// ParentAsk is one ask of a run to its parent that waits for an answer.
type ParentAsk struct {
	// Number is the ask's number within the run, and Round the review round it belongs to.
	Number   int
	Round    int
	AskedAt  time.Time
	Deadline time.Time
	// Latest reports that the ask is the run's latest one.
	Latest bool
}

// Notice is one notice the dobby sent for a live run, such as driver-dead or quiet.
type Notice struct {
	Condition string
	Since     time.Time
}

// PullRequest is a run's pull request that waits for the operator's word.
type PullRequest struct {
	Number int
	URL    string
}

// AskingSession is a session of a run, or of the hub's prime, that waits on a dialog no one answers.
type AskingSession struct {
	Strand string
	Since  time.Time
}

// InFlight reports whether the run has started and has neither landed nor been cancelled.
func (r HubRun) InFlight() bool {
	return slices.Contains(inFlightStates, r.State)
}

// StateLabel returns the text that shows the run's state.
// A running run with a session that waits on a dialog reads as waiting on it, and any other run as its State.
func (r HubRun) StateLabel() string {
	if r.State == runfsm.Running && len(r.Asking) > 0 {
		return "waits on a dialog"
	}
	return string(r.State)
}

// Name returns the run's handle when its board entry has one, and its slug otherwise.
func (r HubRun) Name() string {
	if r.Handle != "" {
		return r.Handle
	}
	return r.Slug
}
