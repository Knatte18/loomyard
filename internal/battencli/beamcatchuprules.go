// beamcatchuprules.go holds the pure rules of what can block a beam's landing and of how a pass's catch-up fails.

package battencli

import "fmt"

// landEntry is what a board entry says about whether it can work under a beam.
type landEntry struct {
	slug string
	done bool
	// task and beamProject tell the entry's kind; a grouping project sets neither.
	task, beamProject bool
}

// landCandidate reports whether entry can be a member that blocks the landing of the beam,
// so that its parent is worth reading: an open task or beam project other than the beam itself.
func landCandidate(beam string, entry landEntry) bool {
	return entry.slug != beam && !entry.done && (entry.task || entry.beamProject)
}

// childPairCandidate reports whether the worktree name can be a pair forked from the beam,
// so that its origin record is worth reading.
// The main worktree, a prunable one and the beam's own are not.
func childPairCandidate(beam, name string, main, prunable bool) bool {
	return !main && !prunable && name != beam
}

// fetchFailure is the kind of a failed fetch of a run's branches.
type fetchFailure int

const (
	// fetchCancelled is a fetch a cancel ended.
	fetchCancelled fetchFailure = iota
	// fetchLayout is a fetch that cannot read the records layout.
	fetchLayout
	// fetchLocal is a fetch that failed in the local repository.
	fetchLocal
	// fetchOther is any other failed fetch.
	fetchOther
)

// fetchEnd reports whether a failed fetch of the kind reads as an unreachable origin.
// A fetch of any other kind returns its error as it is.
func fetchEnd(kind fetchFailure) (unreachable bool) {
	return kind == fetchOther
}

// catchUpFailureKind is the kind of a failed catch-up, as far as its refusal's wording differs.
type catchUpFailureKind int

const (
	// catchUpUnreachable is a catch-up that did not reach origin.
	catchUpUnreachable catchUpFailureKind = iota
	// catchUpRegistration is a catch-up whose machine registration was refused.
	catchUpRegistration
	// catchUpOther is any other failed catch-up.
	catchUpOther
)

// catchUpRefusalOf words the refusal of a pass of slug's run whose catch-up failed with cause.
// A registration refusal's cause already names its way forward and is passed through as it is.
func catchUpRefusalOf(kind catchUpFailureKind, slug, cause string) string {
	rerun := "lym batten run " + slug
	switch kind {
	case catchUpUnreachable:
		return fmt.Sprintf("batten run: origin is unreachable, so the catch-up acted on no run; way forward: run %s again once origin answers", rerun)
	case catchUpRegistration:
		return "batten run: " + cause
	default:
		return fmt.Sprintf("batten run: the catch-up failed: %s; way forward: fix the cause it names, then run %s again", cause, rerun)
	}
}
