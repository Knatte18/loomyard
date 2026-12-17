// transient.go declares the transient mark: the class a producer boundary attaches to an error,
// so a caller can tell an infrastructure failure that one re-step may clear from every other stop.
// The mark imports only the standard library (Shed Producer-Seam Invariant);
// the classifier that decides which failure gets which class is handed to Shed and never imported here.

package shedengine

import "errors"

// TransientClass names one kind of transient infrastructure failure.
// The set is closed at the constants below, and the empty class means "not transient".
// A failure qualifies only when the same step, run again unchanged, can plausibly succeed;
// a rejected credential, a merge conflict, a missing branch or any verdict never does.
type TransientClass string

const (
	// TransientGitTransport is a git transport failure: the remote was unreachable or the connection dropped mid-operation.
	// A non-fast-forward rejection or an auth failure never qualifies.
	TransientGitTransport TransientClass = "git-transport"
	// TransientGitHubAPI is a GitHub API failure that a retry can clear: a network error, a 5xx, or a timeout.
	// A 4xx and a rate limit never qualify: a retry of either fails the same way.
	TransientGitHubAPI TransientClass = "github-api"
	// TransientAgentStart is an agent session that never became ready or never took its first input.
	// An agent that started and then died or timed out never qualifies here.
	TransientAgentStart TransientClass = "agent-start"
	// TransientHostResources is a process start the host refused for a temporary resource shortage:
	// EAGAIN from fork or exec, or an agent dying soon after such a refusal; any other death or a timeout never qualifies.
	TransientHostResources TransientClass = "host-resources"
	// TransientBoardClaim is a board claim committed locally whose push origin refused over a moved ref.
	// A sync of the board and a re-step can clear it; an entry another machine owns never qualifies.
	TransientBoardClaim TransientClass = "board-claim"
	// TransientBoardPush is a board write committed locally whose push a held board lock deferred past its retries.
	// The lock passes by itself, and a re-step's next board write pushes the commit that stands.
	TransientBoardPush TransientClass = "board-push"
	// TransientStrandLost is an agent whose strand can take no keys: reed does not track it or its pane is gone.
	TransientStrandLost TransientClass = "strand-lost"
	// TransientFixerFork is a fixer the run's agent asked for whose spawn failed.
	TransientFixerFork TransientClass = "fixer-fork"
	// TransientAgentAPIError is an agent session that started and stalled on an error from its provider's API.
	// The session then died, or its run was ended on that stall.
	// A death after any other stall, or after none, never qualifies.
	TransientAgentAPIError TransientClass = "agent-api-error"
)

// DriverBounded reports whether the Go driver's rule table settles a failure of class c itself, within its bound.
// Such a failure of a Go-driven run takes no other automatic retry, so that the bound counts every fresh start.
func (c TransientClass) DriverBounded() bool {
	switch c {
	case TransientAgentStart, TransientBoardClaim, TransientStrandLost, TransientFixerFork:
		return true
	}
	return false
}

// transientError carries a class beside the error it wraps.
// Error and Unwrap pass the wrapped error through untouched,
// so the status file's error text and every errors.Is match come from the wrapped error alone.
type transientError struct {
	class TransientClass
	err   error
}

func (e *transientError) Error() string { return e.err.Error() }

func (e *transientError) Unwrap() error { return e.err }

// MarkTransient returns err marked with class.
// An empty class or a nil err returns err unchanged.
func MarkTransient(class TransientClass, err error) error {
	if class == "" || err == nil {
		return err
	}
	return &transientError{class: class, err: err}
}

// TransientOf returns the class of the mark found anywhere in err's chain, or the empty class when there is none.
func TransientOf(err error) TransientClass {
	var te *transientError
	if errors.As(err, &te) {
		return te.class
	}
	return ""
}
