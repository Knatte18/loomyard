// merge.go holds the merge's rules.
// They cover its record, the pick of the source commit and the class of a side against its upstream.
// They also cover the conclude checks and the mapping of conflicted paths.

package fabriccore

import (
	"path"
	"sort"
	"strings"
	"time"
)

// MergeRecord is the record a merge writes before it mutates anything.
// It is read back to resume or abort a crashed or conflicted merge.
//
// WarpSource is the resolved commit the attempt merges.
// It is recorded beside the caller's branch name in Source, since only the commit is usable as evidence later.
// A branch name can be re-pointed between a crash and the resume.
// The commit handed to `git merge` is what a genuine conclude commit carries as its second parent.
//
// The weft is not a merge participant, so WeftCommitted stays empty.
// WeftOutcome is written as already up to date before the merge starts.
// A resume refuses on an empty one.
type MergeRecord struct {
	// Verb is "merge-in" or "merge".
	Verb string `json:"verb"`
	// Source is the branch the caller named.
	Source  string `json:"source"`
	Squash  bool   `json:"squash"`
	Message string `json:"message"`
	// WarpStart is the HEAD commit before the merge.
	WarpStart  string `json:"warp_start"`
	WarpSource string `json:"warp_source"`
	// WarpOutcome and WeftOutcome hold a MergeOutcome string, empty until the merge reached the side.
	WarpOutcome string `json:"warp_outcome"`
	WeftOutcome string `json:"weft_outcome"`
	// WarpCommitted and WeftCommitted are the conclude commits, set as each lands.
	WarpCommitted string    `json:"warp_committed"`
	WeftCommitted string    `json:"weft_committed"`
	StartedAt     time.Time `json:"started_at"`
}

// The outcome strings a MergeRecord holds for a side.
const (
	MergeOutcomeStaged          = "staged"
	MergeOutcomeConflicted      = "conflicted"
	MergeOutcomeFastForwarded   = "fast_forwarded"
	MergeOutcomeAlreadyUpToDate = "up_to_date"
)

// LandedConcludeCommit reports whether the pair carries a conclude commit of this merge on either side.
// A merge that only fast-forwarded fabricates no commit and reports false,
// and a resumed merge whose commits landed on an earlier call reports true.
func (r MergeRecord) LandedConcludeCommit() bool {
	return r.WarpCommitted != "" || r.WeftCommitted != ""
}

// BothSidesAlreadyUpToDate reports whether the attempt found both sides already carrying the resolved source.
// It is a no-op, so the loser of a race for the same merge reports what a sequential run would.
func (r MergeRecord) BothSidesAlreadyUpToDate() bool {
	return r.WarpOutcome == MergeOutcomeAlreadyUpToDate && r.WeftOutcome == MergeOutcomeAlreadyUpToDate
}

// CodeSide returns read with what the record says of the code side laid over it.
func (r MergeRecord) CodeSide(read ConcludeSideFacts) ConcludeSideFacts {
	read.Committed, read.Outcome, read.Start = r.WarpCommitted, r.WarpOutcome, r.WarpStart
	read.Source, read.Squash = r.WarpSource, r.Squash
	return read
}

// MergeAttemptIncomplete reports whether the attempt never reached one of the sides.
// A crash can leave an attempt so.
// There is nothing to conclude on such a side, so a resume must refuse before it lands anything.
func MergeAttemptIncomplete(record MergeRecord) bool {
	return record.WarpOutcome == "" || record.WeftOutcome == ""
}

// MergeAsk names the one read a stepped merge check needs before it can answer.
type MergeAsk string

// The reads a stepped merge check asks for.
const (
	// MergeAskNone says the check has answered.
	MergeAskNone MergeAsk = ""
	// MergeAskLocalInRemote asks whether the local source tip is an ancestor of the remote-tracking one.
	MergeAskLocalInRemote   MergeAsk = "local-in-remote"
	MergeAskHead            MergeAsk = "head"
	MergeAskUpstreamInHead  MergeAsk = "upstream-in-head"
	MergeAskHeadInUpstream  MergeAsk = "head-in-upstream"
	MergeAskMergeHeads      MergeAsk = "merge-heads"
	MergeAskMergeHeadExists MergeAsk = "merge-head-exists"
	MergeAskSourceInHead    MergeAsk = "source-in-head"
	MergeAskTrackedDirty    MergeAsk = "tracked-dirty"
	MergeAskHeadParents     MergeAsk = "head-parents"
)

// MergeSourceFacts is what was read of one side's source branch.
type MergeSourceFacts struct {
	LocalSHA    string
	LocalFound  bool
	RemoteSHA   string
	RemoteFound bool
	// LocalInRemote is nil until the ancestry is read.
	LocalInRemote *bool
	// AncestryFailed says the ancestry read failed.
	AncestryFailed bool
}

// PickMergeSource picks the commit a side merges, the freshest of the local branch and its remote-tracking ref:
// the remote one when the local branch is absent or a proper ancestor of it, otherwise the local one.
// A failed ancestry read picks the local tip.
// found is false only when neither ref resolved.
// It asks for the ancestry only when both resolved and differ, and the answer holds only with no ask.
func PickMergeSource(facts MergeSourceFacts) (sha string, found bool, ask MergeAsk) {
	switch {
	case !facts.LocalFound && !facts.RemoteFound:
		return "", false, MergeAskNone
	case !facts.LocalFound:
		return facts.RemoteSHA, true, MergeAskNone
	case !facts.RemoteFound, facts.LocalSHA == facts.RemoteSHA, facts.AncestryFailed:
		return facts.LocalSHA, true, MergeAskNone
	case facts.LocalInRemote == nil:
		return "", false, MergeAskLocalInRemote
	case *facts.LocalInRemote:
		return facts.RemoteSHA, true, MergeAskNone
	}
	return facts.LocalSHA, true, MergeAskNone
}

// SyncFacts is what was read of a side against its upstream.
type SyncFacts struct {
	// Fetched says the read follows a fetch.
	Fetched     bool
	HasUpstream bool
	Upstream    string
	// Head is empty until read.
	Head string
	// UpstreamInHead and HeadInUpstream are nil until read.
	UpstreamInHead *bool
	HeadInUpstream *bool
}

// SyncClass is where a side's head stands against its upstream.
type SyncClass string

// The classes of a side against its upstream.
const (
	SyncNoUpstream SyncClass = "no-upstream"
	SyncEqual      SyncClass = "equal"
	SyncBehind     SyncClass = "behind"
	SyncAhead      SyncClass = "ahead"
	SyncDiverged   SyncClass = "diverged"
)

// JudgeSync classes a side against its upstream; class holds only with no ask.
// For a read before a fetch it asks first whether the upstream is in the head,
// and for a read after a fetch it asks first whether the head is in the upstream.
func JudgeSync(facts SyncFacts) (class SyncClass, ask MergeAsk) {
	switch {
	case !facts.HasUpstream:
		return SyncNoUpstream, MergeAskNone
	case facts.Head == "":
		return "", MergeAskHead
	case facts.Head == facts.Upstream:
		return SyncEqual, MergeAskNone
	}

	ahead := func() (SyncClass, MergeAsk, bool) {
		if facts.UpstreamInHead == nil {
			return "", MergeAskUpstreamInHead, true
		}
		return SyncAhead, MergeAskNone, *facts.UpstreamInHead
	}
	behind := func() (SyncClass, MergeAsk, bool) {
		if facts.HeadInUpstream == nil {
			return "", MergeAskHeadInUpstream, true
		}
		return SyncBehind, MergeAskNone, *facts.HeadInUpstream
	}
	checks := []func() (SyncClass, MergeAsk, bool){ahead, behind}
	if facts.Fetched {
		checks = []func() (SyncClass, MergeAsk, bool){behind, ahead}
	}
	for _, check := range checks {
		if class, ask, decided := check(); decided {
			return class, ask
		}
	}
	return SyncDiverged, MergeAskNone
}

// ConcludeSideFacts is what a conclude check knows of one side: the record's fields, then what was read.
type ConcludeSideFacts struct {
	Committed string
	Outcome   string
	Start     string
	Source    string
	Squash    bool

	// Head is empty until read.
	Head           string
	MergeHeadsRead bool
	MergeHeads     []string
	// MergeHeadPresent, SourceInHead and TrackedDirty are nil until read.
	MergeHeadPresent *bool
	SourceInHead     *bool
	TrackedDirty     *bool
	HeadParentsRead  bool
	HeadParents      []string
}

// awaitsConclude reports whether outcome is one a conclude commits.
func awaitsConclude(outcome string) bool {
	return outcome == MergeOutcomeStaged || outcome == MergeOutcomeConflicted
}

// MergeAbortClass is what an abort finds on the side it would reset.
type MergeAbortClass string

// The classes of a side an abort finds.
const (
	// MergeAbortReset is a side that a reset to its pre-merge start takes no later commit from.
	MergeAbortReset MergeAbortClass = "reset"
	// MergeAbortLanded is a side that may already carry the merge's conclude commit.
	MergeAbortLanded MergeAbortClass = "landed"
	// MergeAbortMoved is a side whose head is a commit the merge did not make.
	MergeAbortMoved MergeAbortClass = "moved"
)

// JudgeMergeAbort classes a side for an abort; class holds only with no ask.
// A side with a recorded conclude commit is landed.
// The record learns of that commit only after it has landed.
// Git's parentage therefore decides a staged or conflicted side whose head has left its start.
// Such a side is landed when the head is this merge's conclude, and moved otherwise.
// A squash conclude leaves no such evidence, so such a squash side is always landed.
// On a side that awaits no conclude the merge itself can have moved the head only to its source, by a fast-forward.
// The record may lack that outcome, since it learns of a fast-forward only afterwards.
func JudgeMergeAbort(facts ConcludeSideFacts) (class MergeAbortClass, ask MergeAsk) {
	fastForwards := facts.Outcome == "" || facts.Outcome == MergeOutcomeFastForwarded
	switch {
	case facts.Committed != "":
		return MergeAbortLanded, MergeAskNone
	case facts.Head == "":
		return "", MergeAskHead
	case facts.Head == facts.Start:
		return MergeAbortReset, MergeAskNone
	case awaitsConclude(facts.Outcome):
		if facts.Squash {
			return MergeAbortLanded, MergeAskNone
		}
		_, adopt, ask := JudgeConcludeAdoption(facts)
		switch {
		case ask != MergeAskNone:
			return "", ask
		case adopt:
			return MergeAbortLanded, MergeAskNone
		}
		return MergeAbortMoved, MergeAskNone
	case fastForwards && facts.Head == facts.Source:
		return MergeAbortReset, MergeAskNone
	}
	return MergeAbortMoved, MergeAskNone
}

// JudgeRecordedMergeGone reports whether a side about to be concluded has lost the merge its record names,
// so that a commit would land something else under this merge's name.
// Only a staged or conflicted non-squash side with no conclude commit is judged; a squash leaves no evidence.
//
// The source must be the only merge head, since an uncommitted octopus would land its other heads too.
// A source already in the head counts as landed however the checkout has moved since.
// Otherwise another live merge has replaced the recorded one.
// With no live merge only tracked changes would let a commit succeed, so a clean checkout is not refused.
// gone holds only with no ask.
func JudgeRecordedMergeGone(facts ConcludeSideFacts) (gone bool, ask MergeAsk) {
	switch {
	case facts.Committed != "", !awaitsConclude(facts.Outcome), facts.Squash:
		return false, MergeAskNone
	case !facts.MergeHeadsRead:
		return false, MergeAskMergeHeads
	case len(facts.MergeHeads) == 1 && facts.MergeHeads[0] == facts.Source:
		return false, MergeAskNone
	case facts.Head == "":
		return false, MergeAskHead
	case facts.SourceInHead == nil:
		return false, MergeAskSourceInHead
	case *facts.SourceInHead:
		return false, MergeAskNone
	case len(facts.MergeHeads) > 0:
		return true, MergeAskNone
	case facts.TrackedDirty == nil:
		return false, MergeAskTrackedDirty
	}
	return *facts.TrackedDirty, MergeAskNone
}

// JudgeMergeDropped reports whether git has dropped the merge a side's record names and left nothing to commit,
// so that a conclude can never succeed and only an abort ends the merge.
// The side must not carry an unrecorded conclude commit of this merge.
//
// Only a staged or conflicted side with no recorded conclude commit is judged.
// A squash side whose head has left its start is not reported, since an abort refuses it.
// dropped holds only with no ask.
func JudgeMergeDropped(facts ConcludeSideFacts) (dropped bool, ask MergeAsk) {
	switch {
	case facts.Committed != "", !awaitsConclude(facts.Outcome):
		return false, MergeAskNone
	case !facts.MergeHeadsRead:
		return false, MergeAskMergeHeads
	case len(facts.MergeHeads) > 0:
		return false, MergeAskNone
	case facts.Head == "":
		return false, MergeAskHead
	case facts.Squash && facts.Head != facts.Start:
		return false, MergeAskNone
	case facts.TrackedDirty == nil:
		return false, MergeAskTrackedDirty
	}
	return !*facts.TrackedDirty, MergeAskNone
}

// JudgeConcludeAdoption reports whether a side's head is an unrecorded conclude commit of this merge.
// It returns that commit for adoption.
// The side must be staged or conflicted with no recorded conclude commit.
//
// Adoption claims success, so the evidence is git's own parentage.
// The head must have left its start, with no merge live.
// It must have exactly two parents: the start first and the source second.
// A squash is never adopted, since its conclude is an ordinary commit.
// The answer holds only with no ask.
func JudgeConcludeAdoption(facts ConcludeSideFacts) (sha string, adopt bool, ask MergeAsk) {
	switch {
	case facts.Head == "":
		return "", false, MergeAskHead
	case facts.Head == facts.Start:
		return "", false, MergeAskNone
	case facts.MergeHeadPresent == nil:
		return "", false, MergeAskMergeHeadExists
	case *facts.MergeHeadPresent, facts.Squash:
		return "", false, MergeAskNone
	case !facts.HeadParentsRead:
		return "", false, MergeAskHeadParents
	case len(facts.HeadParents) != 2 || facts.HeadParents[0] != facts.Start || facts.HeadParents[1] != facts.Source:
		return "", false, MergeAskNone
	}
	return facts.Head, true, MergeAskNone
}

// ConflictPathVisible reports whether conflictPath lies under <anchorRel>/<name>/ for one of names.
// conflictPath is a slash-separated path of the records side.
// Such a path shows in the one worktree under the same path.
// separator is the one anchorRel is spelled with, and only it is converted to a slash.
// A '/' platform allows a backslash inside a directory name.
func ConflictPathVisible(conflictPath, anchorRel string, names []string, separator rune) bool {
	slashAnchorRel := anchorRel
	if separator != '/' {
		slashAnchorRel = strings.ReplaceAll(anchorRel, string(separator), "/")
	}
	for _, name := range names {
		prefix := name + "/"
		if slashAnchorRel != "." {
			prefix = path.Join(slashAnchorRel, name) + "/"
		}
		if strings.HasPrefix(conflictPath, prefix) {
			return true
		}
	}
	return false
}

// UnifyConflictPaths maps the conflicted paths of both sides onto one sorted, never-nil worktree-relative list.
// A code path passes through.
// A records path maps by identity when it lies under <anchorRel>/<name>/ for one of names,
// where separator is the one anchorRel is spelled with.
// Any other records path, or one both sides list, sets unmappable.
func UnifyConflictPaths(code, records []string, anchorRel string, names []string, separator rune) (unified []string, unmappable bool) {
	seen := make(map[string]bool, len(code)+len(records))
	result := make([]string, 0, len(code)+len(records))

	for _, p := range code {
		if seen[p] {
			continue
		}
		seen[p] = true
		result = append(result, p)
	}

	for _, p := range records {
		if !ConflictPathVisible(p, anchorRel, names, separator) || seen[p] {
			unmappable = true
			continue
		}
		seen[p] = true
		result = append(result, p)
	}

	sort.Strings(result)
	return result, unmappable
}
