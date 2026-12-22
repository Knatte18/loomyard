// removeverdict.go holds the rules of removing a pair by the verdict on its run's entry:
// the read of an origin remote, the verdict, the removal it asks for and the settling of a pair already gone.

package fabriccore

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// RemoveRequestStep is one read or action of a removal by name.
type RemoveRequestStep int

// The steps of a removal by name.
const (
	// RemoveRequestStart is the state with only the task worktree's presence read.
	RemoveRequestStart RemoveRequestStep = iota
	// RemoveRequestReconcile reconciles the slug's run against origin.
	RemoveRequestReconcile
	// RemoveRequestLocalReading reads the local board, which judges what origin cannot.
	RemoveRequestLocalReading
	// RemoveRequestVerdict takes the verdict on the slug's entry.
	RemoveRequestVerdict
	// RemoveRequestTeardown removes the pair.
	RemoveRequestTeardown
	// RemoveRequestSettle settles the unfinished teardown of a pair of which nothing remains.
	RemoveRequestSettle
	// RemoveRequestSettled reports the settling as the removal's result.
	RemoveRequestSettled
	// RemoveRequestReturn returns what the removal itself answered.
	RemoveRequestReturn
)

// RemoveRequestFacts is what a removal by name has read.
// A field is read only once Last has reached the step that reads it.
type RemoveRequestFacts struct {
	// Last is the latest step made.
	Last RemoveRequestStep
	Slug string
	// Remote says the removal was asked to delete on origin too.
	Remote bool
	// QuietWait is how long an ordinary removal waits for the pair to go quiet.
	QuietWait time.Duration
	// Gone says the task worktree is gone.
	Gone bool
	// Unreachable says the reconcile could not judge against origin.
	Unreachable bool
	// ReadErr is the failure of the last step, nil when it succeeded.
	ReadErr error
	// Verdict is the verdict on the slug's entry, empty for the ordinary removal.
	Verdict fabriclayout.EntryState
	// PairNotFound says the removal refused because nothing of the pair remains.
	PairNotFound bool
	// Settled says a pending-teardown record was settled.
	Settled bool
}

// RemoveRequestChoice is the next step of a removal by name, with what that step is asked with.
type RemoveRequestChoice struct {
	Step RemoveRequestStep
	// Refusal stops the removal and wraps the failed step's error.
	Refusal error
	// Local asks a removal of this machine's side only, under Verdict.
	Local   bool
	Verdict fabriclayout.EntryState
	// Remote, QuietWait, RefuseWhenBusy and QuietAtQuestion are the teardown request's fields.
	Remote          bool
	QuietWait       time.Duration
	RefuseWhenBusy  bool
	QuietAtQuestion bool
	// RemoteSkippedReason is the notice of a dropped --remote.
	RemoteSkippedReason string
	// Rerun is the command a failed settling names.
	Rerun string
}

// RemoveRequest answers the step of a removal by name due after f.Last.
func RemoveRequest(f RemoveRequestFacts) RemoveRequestChoice {
	rerun := "lym fabric remove " + f.Slug + " --remote"
	switch f.Last {
	case RemoveRequestStart:
		if f.Gone {
			return RemoveRequestChoice{Step: RemoveRequestLocalReading}
		}
		return RemoveRequestChoice{Step: RemoveRequestReconcile}
	case RemoveRequestReconcile:
		if f.ReadErr != nil {
			return RemoveRequestChoice{Refusal: fmt.Errorf("origin reconcile of %q failed: %w; fix the cause it names, then run lym fabric remove %s again", f.Slug, f.ReadErr, f.Slug)}
		}
		if f.Unreachable {
			return RemoveRequestChoice{Step: RemoveRequestLocalReading}
		}
		return RemoveRequestChoice{Step: RemoveRequestVerdict}
	case RemoveRequestLocalReading:
		if f.ReadErr != nil {
			return RemoveRequestChoice{Refusal: fmt.Errorf("read the local board for %q: %w; fix the cause it names, then run lym fabric remove %s again", f.Slug, f.ReadErr, f.Slug)}
		}
		return RemoveRequestChoice{Step: RemoveRequestVerdict}
	case RemoveRequestVerdict:
		if f.Verdict != fabriclayout.EntryEnded && f.Verdict != fabriclayout.EntryOwnedElsewhere {
			return RemoveRequestChoice{Step: RemoveRequestTeardown, Remote: f.Remote, QuietWait: f.QuietWait, RefuseWhenBusy: true, QuietAtQuestion: true}
		}
		choice := RemoveRequestChoice{Step: RemoveRequestTeardown, Local: true, Verdict: f.Verdict, RefuseWhenBusy: true}
		if f.Remote {
			choice.RemoteSkippedReason = fmt.Sprintf("the origin reconcile read the entry %s, so the removal was local and --remote was dropped", f.Verdict)
		}
		return choice
	case RemoveRequestTeardown:
		if f.Remote && f.PairNotFound {
			return RemoveRequestChoice{Step: RemoveRequestSettle, Rerun: rerun}
		}
	case RemoveRequestSettle:
		if f.ReadErr != nil {
			return RemoveRequestChoice{Refusal: fmt.Errorf("settle the unfinished teardown of %q: %w; fix the cause it names, then run %s again", f.Slug, f.ReadErr, rerun)}
		}
		if f.Settled {
			return RemoveRequestChoice{Step: RemoveRequestSettled}
		}
	}
	return RemoveRequestChoice{Step: RemoveRequestReturn}
}

// RemoveVerdictFacts is the reconcile report of a removal and the local board's reading of the slug.
type RemoveVerdictFacts struct {
	Slug   string
	Report fabriclayout.OriginReport
	// OwnedElsewhere says another machine owns the entry, and Done that its task is done.
	// Both are read only when the report's origin is unreachable.
	OwnedElsewhere, Done bool
}

// RemoveVerdict turns a reconcile report into the verdict on the slug's entry, or into a refusal.
// An ended or owned_elsewhere entry is its own verdict.
// The empty verdict asks the ordinary removal: an active entry, none, or a stopped one that no branch refuses.
// A stopped entry is refused with the way forward of the first branch that stops it, then the re-run of the removal.
// With an unreachable origin the local reading decides.
func RemoveVerdict(f RemoveVerdictFacts) (string, string) {
	if f.Report.Unreachable {
		switch {
		case f.OwnedElsewhere:
			return string(fabriclayout.EntryOwnedElsewhere), ""
		case f.Done:
			return string(fabriclayout.EntryEnded), ""
		}
		return "", ""
	}

	for _, entry := range f.Report.Entries {
		if entry.Slug != f.Slug {
			continue
		}
		switch entry.State {
		case fabriclayout.EntryEnded, fabriclayout.EntryOwnedElsewhere:
			return string(entry.State), ""
		case fabriclayout.EntryStopped:
			return "", stoppedRemoveRefusal(f.Slug, f.Report.Branches)
		}
		break
	}
	return "", ""
}

// stoppedRemoveRefusal words the refusal for a stopped entry from the first branch that stops it, or returns empty.
// The entry's own way forward is never used: it can hold the gone branch's text, which names the refused verb.
// A busy records branch of the slug and a busy shared branch stop nothing, as the reconcile judges them.
// A gone branch of the slug stops nothing either, since the removal clears it.
func stoppedRemoveRefusal(slug string, branches []fabriclayout.BranchOutcome) string {
	for _, branch := range branches {
		if !stopsRemoval(branch.State) {
			continue
		}
		own := branch.Slug == slug
		shared := branch.Repo == fabriclayout.RepoBolt || (branch.Repo == fabriclayout.RepoRecords && branch.Prime)
		if !own && !shared {
			continue
		}
		if branch.State == fabriclayout.BranchBusy && ((own && branch.Repo == fabriclayout.RepoRecords) || shared) {
			continue
		}
		if branch.State == fabriclayout.BranchGone && own {
			continue
		}
		return fmt.Sprintf("cannot remove %q: branch %s is %s against origin; %s; then run lym fabric remove %s again", slug, branch.Branch, branch.State, branch.WayForward, slug)
	}
	return ""
}

// stopsRemoval reports whether a branch in this state stops its entry.
func stopsRemoval(state fabriclayout.BranchState) bool {
	switch state {
	case fabriclayout.BranchRewound, fabriclayout.BranchRewritten, fabriclayout.BranchDiverged, fabriclayout.BranchGone,
		fabriclayout.BranchDirty, fabriclayout.BranchBusy, fabriclayout.BranchLive, fabriclayout.BranchAnchorStopped:
		return true
	}
	return false
}

// RemoveOriginFacts is what reading the origin remote of one repository of a hub gave the removal of Slug.
type RemoveOriginFacts struct {
	Slug     string
	RepoPath string
	// ReadErr is the read's error, nil for a repository with a readable origin.
	ReadErr error
	// NotConfigured is set when ReadErr says the repository has no origin remote.
	NotConfigured bool
}

// RemoveOrigin reports whether the read leaves origin unreachable to the removal, with the refusal of a failed read.
// A repository with no origin remote has nothing to judge against; any other failure is not one to remove past.
func RemoveOrigin(f RemoveOriginFacts) (unreachable bool, refusal error) {
	switch {
	case f.ReadErr == nil:
		return false, nil
	case f.NotConfigured:
		return true, nil
	}
	return false, fmt.Errorf("read the origin remote of %s to reconcile %s against origin: %w", f.RepoPath, f.Slug, f.ReadErr)
}
