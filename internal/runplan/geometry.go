// geometry.go declares Geometry, the paths, Git and code index the shared batch machinery is told by its implementer.
// It also declares Git, the questions the machinery asks a worktree's repository, and Clock, the time it is told.

package runplan

import (
	"errors"
	"time"

	"github.com/Knatte18/loomyard/internal/planindex"
)

// errNoIndex is returned by a call that needs the code index when Geometry.Index was never wired.
var errNoIndex = errors.New("runplan: the geometry carries no code index; the implementer's CLI layer must set Geometry.Index")

// Geometry is the set of paths an implementer tells the shared batch machinery.
// It also carries the Git and code index the machinery reads through.
// No method validates or recomputes a field: the caller populates every path field with a usable absolute path.
type Geometry struct {
	// WorktreeRoot is the git worktree's root; every git call opens the repository here.
	WorktreeRoot string
	// PlanDir is the plan directory the run builds.
	PlanDir string
	// RunDir is the implementer's durable run directory, which holds its state file and the plan baseline store.
	RunDir string
	// Git is the git surface every worktree read goes through; the caller always sets it.
	Git Git
	// Index is the code index the dispatch re-resolution and the post-batch checks call.
	// A call that reaches a nil Index returns an error naming the missing wiring.
	Index planindex.Index
}

// index returns the geometry's code index, or errNoIndex when none was wired.
func (g Geometry) index() (planindex.Index, error) {
	if g.Index == nil {
		return nil, errNoIndex
	}
	return g.Index, nil
}

// Git is every question the shared batch machinery puts to a worktree's git repository.
// Each method takes the worktree to ask about, so one Git serves a run and its linked worktrees alike.
type Git interface {
	// CommitLog returns, oldest first, the non-merge commits on head's first-parent line after base, both full SHAs.
	// A base that is not on that line, or a SHA the repository does not hold, is an error.
	CommitLog(worktree, base, head string) ([]CommitLogEntry, error)
}

// CommitLogEntry is one commit in a commit log, with the departures its message declares.
type CommitLogEntry struct {
	SHA     string
	Subject string
	// Departures holds the value of each `Pattern-Departure:` trailer line of the commit message, in order and verbatim.
	Departures []string
}

// DepartureLines renders each departure as "<subject>: <value>", in order.
func (e CommitLogEntry) DepartureLines() []string {
	lines := make([]string, 0, len(e.Departures))
	for _, departure := range e.Departures {
		lines = append(lines, e.Subject+": "+departure)
	}
	return lines
}

// Clock abstracts time.Now, so a test controls the times a run stamps.
type Clock interface {
	Now() time.Time
}
