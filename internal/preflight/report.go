// report.go defines the CheckID, Failure and Report types for a determined verdict: which precondition failed, and why.
// They are distinct from the error return, which signals an undetermined infra failure.

package preflight

// CheckID names one of a closed set of preconditions.
type CheckID string

// The tier-1 and tier-2 checks this package can report a failure against.
// Geometry is tier 1: a resolvable worktree with a main worktree.
// Worktree-clean, fabric-ready, fabric-sync and junction are tier 2.
// There is no at-the-anchor check:
// a resolved Location already guarantees that cwd is at the anchor,
// so a repo anchored at a subpath is legal geometry, not a misinvocation.
const (
	// CheckGeometry fails when the cwd is not inside a git repository,
	// or the resolved Location has no main worktree.
	CheckGeometry CheckID = "geometry"
	// CheckWorktreeClean fails when the worktree has any dirty (tracked or untracked) paths.
	CheckWorktreeClean CheckID = "worktree-clean"
	// CheckFabricReady fails when fabric is not usable in this worktree.
	CheckFabricReady CheckID = "fabric-ready"
	// CheckFabricSync fails when fabric is out of sync with its expected branch.
	CheckFabricSync CheckID = "fabric-sync"
	// CheckJunction fails when a wired junction is missing or points somewhere other than its correct target.
	CheckJunction CheckID = "junction"
)

// Failure is one determined precondition violation: which check failed and why.
type Failure struct {
	Check  CheckID
	Reason string
	// Detached reports that a CheckFabricSync failure comes from a code worktree on a detached HEAD.
	Detached bool
	// Branch is the branch a detached code worktree belongs on, empty when it is not known.
	Branch string
}

// Report is a determined verdict:
// OK reports whether every precondition passed, and Failures lists every violation found.
// The invariant OK == (len(Failures) == 0) always holds for a Report returned with a nil error.
type Report struct {
	OK       bool
	Failures []Failure
}

// AddFailure appends a Failure of check and reason to r.Failures and keeps r.OK consistent with the Failures list.
func (r *Report) AddFailure(check CheckID, reason string) {
	r.Add(Failure{Check: check, Reason: reason})
}

// Add appends failure to r.Failures and keeps r.OK consistent with the Failures list.
func (r *Report) Add(failure Failure) {
	r.Failures = append(r.Failures, failure)
	r.OK = false
}
