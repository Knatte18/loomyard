// cleanup.go holds the rules of sweeping orphan records branches.
// They name the primary branch no sweep takes, class each listed branch and order one orphan's steps under its lock.

package fabriccore

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// FieldCleanup is what a sweep of orphan records branches reads of the orphan it is asked about.
const FieldCleanup Field = "cleanup"

// CleanupFacts is what is read for sweeping the orphan records branches.
type CleanupFacts struct {
	Apply  bool
	Remote bool
	// RecordsRootError and OriginURLError are why no delete on origin is possible; both are read only when Remote is set.
	RecordsRootError string
	OriginURLError   string
	OriginRemote     string
	// Worktree is the code worktree the sweep runs from.
	Worktree         string
	LiveWarpBranches map[string]bool
	// Branches are the listed records branches, in listing order.
	Branches      []CleanupBranchFacts
	PrimaryBranch string
	// BranchPrefix is the configured branch prefix the candidates' slugs were read under.
	BranchPrefix string
	// Current is the index in Branches of the orphan whose steps are asked for.
	Current int
}

// CleanupBranchFacts is one listed records branch.
type CleanupBranchFacts struct {
	Name string
	// WorktreePath is the worktree that has the branch checked out, empty for none.
	WorktreePath string
	Orphan       CleanupOrphanFacts
}

// CleanupOrphanFacts is what is read and done of one orphan under the teardown lock of its slug.
// The zero value is an orphan whose lock is held and of which nothing else is known yet.
type CleanupOrphanFacts struct {
	Slug string
	// LockBusyReason is why a busy lock skips the orphan, and LockError any other failure to take the lock.
	LockBusyReason string
	LockError      string
	// LiveReadError is why the live branches could not be read again, and Live that the pair is now live.
	LiveReadError string
	Live          bool
	// NoOrigin reports a records store with no origin, and OriginError why it has none.
	NoOrigin    bool
	OriginError string
	// Tip is the local branch's tip, empty when there is no local branch.
	Tip string
	// ArchiveError is the failure to read the tip or the branch's origin record.
	ArchiveError string
	// SetAsideTag is the local tag that keeps the tip of a review pair's records branch, empty for any other branch.
	// Such a branch carries another author's name, so its sweep takes no step on origin.
	SetAsideTag string
	// Outcomes are the outcomes of the orphan's steps, kept once they ran.
	Outcomes []Outcome
}

// PrimaryWeftFacts is what is read to name the records branch paired with the repository's primary code branch.
// The reads run in field order and stop at the first failure.
type PrimaryWeftFacts struct {
	// RootError is why the records store could not be resolved.
	RootError  string
	RecordsDir string
	// StoreError is why the records store could not be read.
	StoreError string
	// OneRepository reports a records store that reads the one-repository ref namespace.
	OneRepository bool
	// PrimeRecordsBranch is the value of the store's prime records branch key, and BranchExists that it is held.
	PrimeRecordsBranch string
	BranchExists       bool
	// BoardDir and BoardBranch are the board checkout and its branch, read of a two-repository hub.
	BoardDir    string
	BoardBranch string
	BoardError  string
}

// PrimaryWeftBranch returns the records branch no sweep may take, or why none can be named.
// A two-repository hub's is paired with the board checkout's branch.
// A one-repository hub's board is on a fixed branch, so its records store's key names it instead.
// Every unreadable or unusable source refuses, since a branch delete cannot be undone.
func PrimaryWeftBranch(facts PrimaryWeftFacts) (string, *Refusal) {
	const refusing = "refusing to enumerate orphan weft branches"
	refuse := func(format string, args ...any) (string, *Refusal) {
		return "", &Refusal{Reason: fmt.Sprintf(format, args...) + "; " + refusing}
	}
	switch {
	case facts.RootError != "":
		return refuse("cannot resolve the records store to determine the repo's primary weft branch (%s)", facts.RootError)
	case facts.StoreError != "":
		return refuse("cannot read the records store at %s (%s)", facts.RecordsDir, facts.StoreError)
	}
	if facts.OneRepository {
		wayForward := fmt.Sprintf("way forward: set it with `git -C %s config %s %s`, naming the prime pair's own records branch: "+
			"the one of the code branch this hub was cloned on, never of the branch the prime pair is on now; "+
			"fabric cannot tell a wrong records branch from the right one, and a wrong one leaves the right one open to the sweep",
			facts.RecordsDir, fabriclayout.PrimeRecordsBranchKey, fabriclayout.RecordsBranchName("<clone-time-code-branch>"))
		refuseKey := func(format string, args ...any) (string, *Refusal) {
			_, refusal := refuse(format, args...)
			refusal.WayForward = wayForward
			return "", refusal
		}
		key := facts.PrimeRecordsBranch
		if key == "" {
			return refuseKey("the records store at %s has no %s", facts.RecordsDir, fabriclayout.PrimeRecordsBranchKey)
		}
		if !facts.BranchExists {
			return refuseKey("the records store at %s names %q in %s, but holds no branch of that name", facts.RecordsDir, key, fabriclayout.PrimeRecordsBranchKey)
		}
		if _, isRecordsBranch := fabriclayout.WeftWarpSlug(key); !isRecordsBranch {
			return refuseKey("the records store at %s names %q in %s, which is not a records branch name", facts.RecordsDir, key, fabriclayout.PrimeRecordsBranchKey)
		}
		return key, nil
	}

	switch {
	case facts.BoardError != "":
		return refuse("cannot determine the repo's primary weft branch from the %s worktree at %s (%s)", fabriclayout.BoltDirName, facts.BoardDir, facts.BoardError)
	case facts.BoardBranch == "" || facts.BoardBranch == "HEAD":
		return refuse("the %s worktree at %s is not on a named branch", fabriclayout.BoltDirName, facts.BoardDir)
	}
	return fabriclayout.RecordsBranchName(facts.BoardBranch), nil
}

// CleanupEntries returns the entry of each listed records branch, in listing order.
// A live pair's branch gets none, and so does an orphan found live under its lock.
// Under apply, an entry that is not protected is a candidate, and its facts say what its steps did.
func CleanupEntries(facts CleanupFacts) []fabriclayout.CleanupBranchEntry {
	var entries []fabriclayout.CleanupBranchEntry
	for _, branch := range facts.Branches {
		entry := fabriclayout.CleanupBranchEntry{Branch: branch.Name}
		warpBranch, managed := fabriclayout.WeftWarpSlug(branch.Name)
		switch {
		case !managed:
			entry.Protected = true
		case facts.LiveWarpBranches[warpBranch]:
			continue
		case branch.Name == facts.PrimaryBranch || branch.WorktreePath != "":
			entry.Protected = true
		case !facts.Apply:
		case branch.Orphan.Live:
			continue
		default:
			describeOrphan(&entry, branch.Orphan)
		}
		entries = append(entries, entry)
	}
	return entries
}

// describeOrphan fills a candidate's entry from what its steps read and did.
func describeOrphan(entry *fabriclayout.CleanupBranchEntry, orphan CleanupOrphanFacts) {
	archiveFailed := func(reason string) string {
		return fmt.Sprintf("archive weft branch %q failed: %s", entry.Branch, reason)
	}
	switch {
	case orphan.LockBusyReason != "":
		entry.Skipped, entry.SkippedReason = true, orphan.LockBusyReason
		return
	case orphan.LockError != "":
		entry.Error = fmt.Sprintf("take the teardown lock of weft branch %q failed: %s", entry.Branch, orphan.LockError)
		return
	case orphan.LiveReadError != "":
		entry.Error = fmt.Sprintf("re-read the warp worktrees of weft branch %q failed: %s", entry.Branch, orphan.LiveReadError)
		return
	case orphan.ArchiveError != "":
		entry.Error = archiveFailed(orphan.ArchiveError)
		return
	}
	var tag, remove, handover Outcome
	for _, outcome := range orphan.Outcomes {
		switch outcome.Action.Kind {
		case ActionTag:
			tag = outcome
		case ActionRefDelete:
			remove = outcome
		case ActionSeamCall:
			handover = outcome
		}
	}
	if tag.Class == OutcomeFailed {
		entry.Error = archiveFailed(tag.Detail)
		return
	}
	switch {
	case orphan.SetAsideTag != "":
		entry.ArchiveTag = orphan.SetAsideTag
	case !orphan.NoOrigin && orphan.Tip != "":
		entry.ArchiveTag = fabriclayout.ArchiveTagName(orphan.Slug, orphan.Tip)
	}
	entry.Deleted = remove.Class == OutcomeDone
	if remove.Class == OutcomeFailed {
		entry.Error = remove.Detail
	}
	remote := handover.Produced
	switch {
	case !remote.RemoteRan:
	case remote.RemoteErr != nil:
		entry.Error = archiveFailed(remote.RemoteErr.Error())
	default:
		entry.ArchiveTag, entry.OriginArchiveTag = remote.Remote.LocalTag, remote.Remote.OriginTag
		entry.RemoteDeleted, entry.RemoteError, entry.RemoteKeptReason = remote.Remote.WeftRemoteDeleted, remote.Remote.WeftRemoteError, remote.Remote.WeftRemoteKeptReason
	}
}

// CleanupSkippedReasons returns the two reasons a sweep reports once.
// remote says why no delete on origin was attempted, and archive says why no archive tag was pushed.
// Each is empty when it does not apply.
func CleanupSkippedReasons(facts CleanupFacts) (remote, archive string) {
	if facts.Remote {
		switch {
		case facts.RecordsRootError != "":
			remote = fmt.Sprintf("no remote deletion attempted: cannot resolve the weft repo root: %s", facts.RecordsRootError)
		case facts.OriginURLError != "":
			remote = fmt.Sprintf("no remote deletion attempted: the weft repo has no %q remote configured: %s", facts.OriginRemote, facts.OriginURLError)
		}
	}
	for _, branch := range facts.Branches {
		if branch.Orphan.NoOrigin {
			return remote, fmt.Sprintf("no archive tag pushed: the weft repo has no %q remote configured: %s", facts.OriginRemote, branch.Orphan.OriginError)
		}
	}
	return remote, ""
}

// CleanupOrphan is the rule of the current orphan, asked once its teardown lock was tried.
// A lock not taken, a failed or live re-read and a failed archive list nothing.
// Otherwise it tags the tip and deletes the local branch, and then hands the remote steps over.
// A records store with no origin gets no tag and no remote steps.
// A review pair's records branch is kept under its set-aside tag and gets no remote steps.
// A failed delete still hands them over, with no delete on origin.
func CleanupOrphan(snapshot Snapshot) Answer {
	if !slices.Contains(snapshot.Phases, PhaseUnderLock) {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldCleanup}}
	}
	facts := snapshot.Cleanup
	branch := facts.Branches[facts.Current]
	orphan := branch.Orphan
	if orphan.LockBusyReason != "" || orphan.LockError != "" || orphan.LiveReadError != "" || orphan.Live || orphan.ArchiveError != "" {
		return Answer{}
	}

	if len(snapshot.Outcomes) == 0 {
		var actions []Action
		if !orphan.NoOrigin && orphan.Tip != "" {
			tag := orphan.SetAsideTag
			if tag == "" {
				tag = fabriclayout.ArchiveTagName(orphan.Slug, orphan.Tip)
			}
			actions = append(actions, Action{Kind: ActionTag, Store: StoreRecords, Ref: tag, SHA: orphan.Tip})
		}
		actions = append(actions, Action{Kind: ActionRefDelete, Store: StoreRecords, Ref: branch.Name, Owner: OwnedManaged, Dirt: DirtyCheckedOut})
		return Answer{Actions: actions}
	}
	if snapshot.Outcomes[len(snapshot.Outcomes)-1].Action.Kind == ActionRefDelete && !orphan.NoOrigin && orphan.SetAsideTag == "" {
		job := CleanupJob(snapshot)
		return Answer{Actions: []Action{{Kind: ActionSeamCall, Seam: SeamTeardownChild, Job: &job}}}
	}
	return Answer{}
}

// CleanupJob returns the remote job of the current orphan.
// It deletes the records branch on origin only when the local branch was deleted and origin was asked for and exists.
func CleanupJob(snapshot Snapshot) TeardownJob {
	facts := snapshot.Cleanup
	branch := facts.Branches[facts.Current]
	deleted := slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
		return outcome.Action.Kind == ActionRefDelete && outcome.Class == OutcomeDone
	})
	return TeardownJob{
		Kind:               TeardownKindCleanup,
		Slug:               branch.Orphan.Slug,
		Worktree:           facts.Worktree,
		WeftBranch:         branch.Name,
		WeftTip:            branch.Orphan.Tip,
		DeleteWeftOnOrigin: deleted && facts.Remote && facts.RecordsRootError == "" && facts.OriginURLError == "",
	}
}
