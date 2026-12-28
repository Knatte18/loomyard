// remotewarp.go holds the rules of sweeping leftover task branches on the code store's origin:
// the reason each branch is kept and the steps of one candidate under its teardown lock.

package fabriccore

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// FieldRemoteWarp is what a sweep of origin's task branches reads of the candidate it is asked about.
// Its first read is the checkouts,
// and the one after the owed tag pushes is the landed verdict.
const FieldRemoteWarp Field = "remote_warp"

// SeamOwedTagPushes names the seam call that pushes a slug's archive tags that origin lacks.
const SeamOwedTagPushes = "owed_tag_pushes"

// RemoteWarpFacts is what is read for sweeping the task branches on the code store's origin.
type RemoteWarpFacts struct {
	Apply        bool
	OriginRemote string
	// OriginError is why the code store has no origin, empty when it has one.
	OriginError string
	// Tips maps each of origin's code branches to its tip.
	Tips          map[string]string
	DefaultBranch string
	// RecordsBranches and ArchiveTagRefs are origin's records branches and archive tag refs.
	RecordsBranches map[string]string
	ArchiveTagRefs  []string
	CheckedOut      map[string]bool
	// OpenPRHeads are the head branches of the open pull requests, meaningful only when OpenPRsKnown is set.
	OpenPRHeads  map[string]bool
	OpenPRsKnown bool
	// Slugs and PairBranches hold each branch's slug and the branch names a pair of that slug may stand on.
	Slugs        map[string]string
	PairBranches map[string][]string
	// Unlanded is why each branch's work has not landed, read only of a branch no other condition keeps.
	Unlanded map[string]string
	// MergedPRs is the number of the merged pull request whose head commit is the branch's tip, absent for none.
	// It is read only of a branch whose landed check failed,
	// and it lands the branch whatever that check says:
	// a squash merge leaves the commits in no other ref, and later work on the default branch hides their changes.
	MergedPRs map[string]int
	// Candidates holds what each candidate's steps read and did.
	Candidates map[string]RemoteWarpCandidate
	// Current is the candidate whose steps are asked for.
	Current string
}

// RemoteWarpCandidate is what is read and done of one candidate under the teardown lock of its slug.
// The zero value is a candidate whose lock is held and of which nothing else is known yet.
type RemoteWarpCandidate struct {
	// LockBusyReason is why a busy lock keeps the candidate, and LockError any other failure to take the lock.
	LockBusyReason string
	LockError      string
	// CheckoutError is why the checkouts could not be read again, and CheckedOut that the branch is now checked out.
	CheckoutError string
	CheckedOut    bool
	// PushError is the failure of the owed tag pushes.
	PushError string
	// LandedRead reports that Unlanded, the landed verdict with local branches left out, was read.
	LandedRead bool
	Unlanded   string
	// Outcomes are the outcomes of the candidate's steps, kept once they ran.
	Outcomes []Outcome
}

// RemoteWarpSkippedReason returns why no sweep runs, empty when the code store has an origin.
func RemoteWarpSkippedReason(facts RemoteWarpFacts) string {
	if facts.OriginError == "" {
		return ""
	}
	return fmt.Sprintf("no remote sweep attempted: the warp repo has no %q remote configured: %s", facts.OriginRemote, facts.OriginError)
}

// RemoteWarpEntries returns the entry of each branch on origin, sorted by branch and never nil.
// A branch no condition keeps is a candidate, and its facts say what its steps did.
// A branch is fabric-managed when the records origin holds its records branch or an archive tag of its slug.
// The tag counts only when the branch is the slug itself or the configured branch prefix and the slug.
func RemoteWarpEntries(facts RemoteWarpFacts) []fabriclayout.RemoteWarpBranchEntry {
	entries := []fabriclayout.RemoteWarpBranchEntry{}
	for _, branch := range slices.Sorted(maps.Keys(facts.Tips)) {
		entry := fabriclayout.RemoteWarpBranchEntry{Branch: branch, Reason: remoteWarpKeptReason(facts, branch)}
		if entry.Reason == "" {
			entry.Candidate = true
			describeRemoteCandidate(&entry, facts)
		}
		entries = append(entries, entry)
	}
	return entries
}

// remoteWarpKeptReason returns the first condition that keeps branch, empty for a candidate.
func remoteWarpKeptReason(facts RemoteWarpFacts, branch string) string {
	slug := facts.Slugs[branch]
	switch {
	case branch == facts.DefaultBranch:
		return "origin's default branch"
	case slug == "":
		return "not fabric-managed: empty slug"
	case !hasRecordsEvidence(facts, branch):
		return "not fabric-managed: the weft origin holds neither a weft branch nor an archive tag for it"
	case facts.CheckedOut[branch]:
		return "checked out in a hub worktree"
	case !facts.OpenPRsKnown:
		return "open pull requests unknown; nothing is deleted"
	case facts.OpenPRHeads[branch]:
		return "head of an open pull request"
	case facts.MergedPRs[branch] != 0:
		return ""
	}
	return facts.Unlanded[branch]
}

// hasRecordsEvidence reports whether the records origin holds branch's records branch or an archive tag of its slug.
// A tag counts only for a branch the configured prefix names:
// the slug of any other branch is a guess at where its prefix stops, so a tag of that slug proves nothing of it.
func hasRecordsEvidence(facts RemoteWarpFacts, branch string) bool {
	if _, held := facts.RecordsBranches[fabriclayout.RecordsBranchName(branch)]; held {
		return true
	}
	if !slices.Contains(facts.PairBranches[branch], branch) {
		return false
	}
	tagPrefix := "refs/tags/" + fabriclayout.ArchiveTagPrefix + facts.Slugs[branch] + "/"
	return slices.ContainsFunc(facts.ArchiveTagRefs, func(ref string) bool { return strings.HasPrefix(ref, tagPrefix) })
}

// describeRemoteCandidate fills a candidate's entry from what its steps read and did.
func describeRemoteCandidate(entry *fabriclayout.RemoteWarpBranchEntry, facts RemoteWarpFacts) {
	candidate := facts.Candidates[entry.Branch]
	var push, remove Outcome
	for _, outcome := range candidate.Outcomes {
		switch outcome.Action.Kind {
		case ActionSeamCall:
			push = outcome
		case ActionRefDelete:
			remove = outcome
		}
	}
	switch {
	case candidate.LockBusyReason != "":
		entry.Reason = candidate.LockBusyReason
	case candidate.LockError != "":
		entry.Error = fmt.Sprintf("take the teardown lock of the pair %q failed: %s", facts.Slugs[entry.Branch], candidate.LockError)
	case candidate.CheckoutError != "":
		entry.Error = candidate.CheckoutError
	case candidate.CheckedOut:
		entry.Reason = "kept: a hub worktree now has the branch checked out, so its pair is live"
	case push.Class != "" && push.Class != OutcomeDone:
		entry.Error = push.Detail
	case candidate.Unlanded != "" && facts.MergedPRs[entry.Branch] == 0:
		entry.Reason = "kept: with local branches left out, " + candidate.Unlanded
	case remove.Produced.Refusal != "":
		entry.Error = remove.Produced.Refusal
	case remove.Class != "" && remove.Class != OutcomeDone:
		entry.Error = fmt.Sprintf("delete leftover task branch %s on %s: %s", entry.Branch, facts.OriginRemote, remove.Detail)
	default:
		entry.Deleted = remove.Produced.Deleted
	}
}

// RemoteWarpDelete answers the next read or action of the current candidate, asked once its teardown lock was tried.
// A lock not taken, a failed re-read or a checkout found now lists nothing.
// A sweep without apply, or with the open pull requests unknown, lists nothing either.
// Otherwise it lists the push of the slug's owed archive tags, since one of them may be all that holds the tip's work.
// The landed verdict is then read again with local branches left out, since a local branch holds nothing on origin.
// A tip that passes, or that a merged pull request had as its head, is deleted on origin.
// The delete is leased to the tip the sweep enumerated.
func RemoteWarpDelete(snapshot Snapshot) Answer {
	if !slices.Contains(snapshot.Phases, PhaseUnderLock) {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldRemoteWarp}}
	}
	facts := snapshot.RemoteWarp
	candidate := facts.Candidates[facts.Current]
	if !facts.Apply || !facts.OpenPRsKnown ||
		candidate.LockBusyReason != "" || candidate.LockError != "" || candidate.CheckoutError != "" || candidate.CheckedOut {
		return Answer{}
	}

	if len(snapshot.Outcomes) == 0 {
		// A discard job with no tip of its own names the code store alone, and leaves no tag out.
		job := TeardownJob{Kind: TeardownKindDiscard, Slug: facts.Slugs[facts.Current]}
		return Answer{Actions: []Action{{Kind: ActionSeamCall, Seam: SeamOwedTagPushes, Job: &job}}}
	}
	last := snapshot.Outcomes[len(snapshot.Outcomes)-1]
	if last.Action.Kind != ActionSeamCall || last.Class != OutcomeDone {
		return Answer{}
	}
	if !candidate.LandedRead {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldRemoteWarp}}
	}
	tip, mergedHead := facts.Tips[facts.Current], ""
	if facts.MergedPRs[facts.Current] != 0 {
		mergedHead = tip
	}
	if candidate.Unlanded != "" && mergedHead == "" {
		return Answer{}
	}
	return Answer{Actions: []Action{{
		Kind: ActionRefDelete, Store: StoreCode, Origin: true, Ref: facts.Current, Expect: tip,
		Owner: OwnedPairCode, Parent: facts.DefaultBranch,
		Dirt: DirtyUnlandedRemoteTip, LandedOn: facts.OriginRemote + "/" + facts.DefaultBranch, MergedHead: mergedHead,
	}}}
}
