// Package statuscommit is the shared core of a shed module's per-transition status commit.
// It commits the run's status file onto the fabric sibling.
// It then starts the worktree's pusher, which brings the commit to origin in the background.
// No transition waits for a push, a fetch or the network.
//
// It offers the status commit as a closure, with a commit-message prefix and a log prefix that the caller chooses.
// It also reads the transition back from such a commit's message.
//
// The package derives no path.
package statuscommit

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Deps carries the calls the seam drives.
type Deps struct {
	// MergeActive reports whether the fabric sibling worktree that carries the status file is mid-merge at the git level.
	MergeActive func() (bool, error)
	// Commit commits the module's own status file with msg and reports whether it made a commit.
	Commit func(msg string) (committed bool, err error)
	// StartPush starts the pusher of the worktree the commit was made in and reports whether a pusher started.
	// It logs its own failure.
	// It is required.
	StartPush func() bool
}

// Message renders the commit message for a per-transition status commit as "<prefix>: <producer> -> <state>".
// It names the transition: identical messages would make the log unreadable to an operator resuming a run.
func Message(prefix, producer, state string) string {
	return fmt.Sprintf("%s: %s -> %s", prefix, producer, state)
}

// ParseMessage reads the producer and the state from the first line of a per-transition status commit's message.
// ok is false when that line is no such message.
func ParseMessage(message string) (producer, state string, ok bool) {
	subject, _, _ := strings.Cut(message, "\n")
	_, transition, prefixed := strings.Cut(subject, ": ")
	producer, state, parted := strings.Cut(transition, " -> ")
	if !prefixed || !parted {
		return "", "", false
	}
	return producer, state, true
}

// New builds the status commit closure from deps.
// commitPrefix heads every commit message and logPrefix heads every log line.
// afterCommit, when non-nil, runs after a successful commit call and before the pusher starts.
//
// The closure skips both Commit and StartPush, with a warn log, while MergeActive reports true.
// A non-nil error from MergeActive counts as true, because git state cannot then be trusted.
// A Commit failure returns an error, which halts the run:
// a git fault on the run's own bookkeeping is infrastructure breakage.
// A failure explained by a merge that started after MergeActive answered false is skipped the same way.
// StartPush runs only after a Commit that made a commit, and its result is not waited on.
// The closure takes no network-gate admission, pushes nothing and fetches nothing.
func New(deps Deps, commitPrefix, logPrefix string, afterCommit func(producer, state string)) func(producer, state string) error {
	if deps.StartPush == nil {
		panic("statuscommit: New needs a StartPush")
	}

	return func(producer, state string) error {
		active, err := deps.MergeActive()
		if err != nil {
			logger.Warn(logPrefix+": skip status commit, merge-state probe failed", "producer", producer, "state", state, "error", err)
			return nil
		}
		if active {
			logger.Warn(logPrefix+": skip status commit, fabric sibling is mid-merge", "producer", producer, "state", state)
			return nil
		}

		committed, err := deps.Commit(Message(commitPrefix, producer, state))
		if err != nil {
			return failureDisposition(deps, logPrefix, producer, state, err)
		}

		if afterCommit != nil {
			afterCommit(producer, state)
		}

		if committed {
			deps.StartPush()
		}
		return nil
	}
}

// failureDisposition returns nil when a live merge explains commitErr, a failed status Commit,
// and returns commitErr otherwise.
// A merge-state check that errors counts as a live merge, because git state cannot then be trusted:
// such I/O failures cluster while foreign merge machinery is touching the repo.
//
// A merge can start between MergeActive answering false and the commit running:
// nothing fabric can hold serialises against an operator running plain git in the fabric sibling worktree,
// which the Fabric Git Invariant's carve-out permits.
// The commit then fails with git's "cannot do a partial commit during a merge",
// since a path-scoped commit is a partial commit by definition.
// The run continues, and the next transition retries once the operator is done.
//
// A commit that loses this race has already staged the status file into the foreign merge's index,
// and the operator's own conclude carries it.
func failureDisposition(deps Deps, logPrefix, producer, state string, commitErr error) error {
	active, probeErr := deps.MergeActive()
	if probeErr != nil {
		logger.Warn(logPrefix+": status commit failed and the merge-state re-probe failed too; continuing",
			"producer", producer, "state", state, "commit_error", commitErr, "probe_error", probeErr)
		return nil
	}
	if active {
		logger.Warn(logPrefix+": status commit failed because the fabric sibling went mid-merge after the probe; skipping this transition",
			"producer", producer, "state", state, "error", commitErr)
		return nil
	}
	return commitErr
}
