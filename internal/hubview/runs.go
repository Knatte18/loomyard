// runs.go defines HubRun, one run of a hub as the panels show it, with the facts of its halt, asks, notices and sessions.

package hubview

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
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
	// Rows are the rows of a halted run's recipe, empty when its task worktree does not stand on this machine.
	Rows []string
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
	// Level is the autonomy level of the run's own beam.
	Level stopclass.Level
	// ChaseAfter is how long a halt another settler holds waits before the operator is told of it.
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

// Name returns the run's handle when its board entry has one, and its slug otherwise.
func (r HubRun) Name() string {
	if r.Handle != "" {
		return r.Handle
	}
	return r.Slug
}
