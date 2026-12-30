// parent.go is the parent step of the pusher, for a target whose branch runs land on.
// It records a landing the ledger lost, settles each landing origin's parent holds and drops one origin holds otherwise.
// It holds back what another machine owns and pushes the rest.

package runpusher

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pushledger"
)

var (
	// errParentRefused ends a pass whose parent push is held back; the refusal is already recorded.
	errParentRefused = errors.New("runpusher: the parent push is held back")
	// errParentOwed is wrapped by a parent step that could not finish and is retried, such as over an unreachable origin.
	errParentOwed = errors.New("runpusher: the parent step is owed")
)

// ParentDeps holds the seams of the parent step.
// They are the git, board, ledger and failed-push work on one branch runs land on.
// An owner answers "" when no other machine holds it.
type ParentDeps struct {
	// Branch names the parent branch.
	Branch func() (string, error)
	// Refresh brings the owner records up from origin; an error leaves the pass owed.
	Refresh func() error
	// Fetch fetches the parent branch.
	Fetch func() error
	// OriginHolds reports whether origin's parent branch, as last fetched, holds the commit tip.
	OriginHolds func(tip string) (bool, error)
	// PushTip pushes the parent branch up to tip. Nil runs no parent step in a pass.
	PushTip func(tip string) error
	// ParentOwner names the other machine that owns the parent.
	ParentOwner func() (string, error)
	// RunOwner names the other machine that owns the run, and what `lym adopt` takes to move it here.
	RunOwner func(run string) (owner, subject string, err error)
	// WorkUnderOtherCommit reports whether origin's parent holds the run's work under a commit other than its landing.
	WorkUnderOtherCommit func(run string) (bool, error)
	// LandingCommits maps each run to its landing commit on the parent past origin.
	LandingCommits func() (map[string]string, error)
	// RunDone reports whether the run of a landing commit LandingCommits lists is marked done on the board.
	RunDone func(run string) (bool, error)
	// RunPastFinalize reports whether the run is done in its task worktree, or its pair is gone from this machine.
	RunPastFinalize func(run string) (bool, error)
	// RunLanding reports whether the run is still landing: its status reads running and its driver holds its lock.
	// Such a run records its landing commit itself.
	RunLanding func(run string) (bool, error)
	// Carries reports whether the first commit holds the second; an empty first commit reads the parent's head.
	Carries func(tip, commit string) (bool, error)
	// AheadByOnly reports whether the parent is ahead of origin by none but tips.
	// head is the parent's head as read before that judgement.
	AheadByOnly func(tips []string) (head string, alone bool, err error)
	// UnpushedRecords returns the run's oldest records commit origin lacks, "" when none or its pair is gone.
	UnpushedRecords func(run string) (string, error)
	// ResetToOrigin moves the parent branch back to origin's tip.
	ResetToOrigin func(head string) error
	// HoldPair keeps records, a records commit of the run, held back for as long as its pair stands.
	HoldPair func(run, records string) error
	// HandOver hands the run over to the machine that owns it.
	HandOver func(run, owner string) error
	// DoneWrite marks the run's board entry done and pushes the board; an entry the board no longer holds counts as done.
	DoneWrite func(run string) error
	// WakePair asks the run's pair target to push now.
	WakePair func(run string) error
	// RecordRefusal records the parent branch's held-back push.
	RecordRefusal func(reason, wayForward string) error
	// ClearRefusal removes the parent branch's refused-push record.
	ClearRefusal func() error
	// RefusalReason returns the reason of the standing held-back record, "" when none stands.
	RefusalReason func() (string, error)
	// PushStep names the command that pushes the parent branch, with its directory.
	PushStep string
}

// refusal gathers what holds a parent push back, one reason and one way forward per cause.
// awaited lists the causes that clear with no hand, each a landing commit whose run is still landing;
// they hold the push back with no refusal recorded.
type refusal struct {
	reasons, waysForward, awaited []string
}

// add adds the cause of reason and wayForward, unless a cause of that reason is held already.
func (r *refusal) add(reason, wayForward string) {
	if !slices.Contains(r.reasons, reason) {
		r.reasons = append(r.reasons, reason)
		r.waysForward = append(r.waysForward, wayForward)
	}
}

// await adds the awaited cause of reason, unless that cause is held already.
func (r *refusal) await(reason string) {
	if !slices.Contains(r.awaited, reason) {
		r.awaited = append(r.awaited, reason)
	}
}

// hold adds the cause of b: awaited when its run is still landing, a reason and a way forward otherwise.
func (r *refusal) hold(b blocker) {
	if b.landing {
		r.await(b.reason)
		return
	}
	r.add(b.reason, b.wayForward)
}

// merge adds every cause of other.
func (r *refusal) merge(other refusal) {
	for i, reason := range other.reasons {
		r.add(reason, other.waysForward[i])
	}
	for _, reason := range other.awaited {
		r.await(reason)
	}
}

// standing reports whether a cause holds the push back with a refusal to record.
func (r *refusal) standing() bool { return len(r.reasons) > 0 }

// record records the reasons and ways forward as the parent branch's held-back push.
func (r *refusal) record(p ParentDeps) error {
	return p.RecordRefusal(strings.Join(r.reasons, reasonSeparator), strings.Join(r.waysForward, "; and "))
}

// reasonSeparator joins the reasons of one held-back record.
const reasonSeparator = "; also "

// unrecordedReasonFormat is the reason of a landing commit no landing records;
// a standing record's reason is read back by this wording.
const unrecordedReasonFormat = "unrecorded landing commit %s of run %s"

var unrecordedReason = regexp.MustCompile(`^unrecorded landing commit ([0-9a-f]+) of run \S+$`)

// owed returns err marked as that of a parent step to retry.
func owed(err error) error { return fmt.Errorf("%w: %w", errParentOwed, err) }

// parentEntry reads the parent target's ledger entry.
func parentEntry(deps Deps) (pushledger.Entry, error) {
	entry, _, err := pushledger.Read(deps.HubPath, deps.Key)
	return entry, err
}

// orderedLandings returns the standing landings with each one before every landing whose tip carries its tip.
func orderedLandings(deps Deps) ([]pushledger.Landing, error) {
	entry, err := parentEntry(deps)
	if err != nil {
		return nil, err
	}
	var ordered []pushledger.Landing
	for _, landing := range entry.Landings {
		at := len(ordered)
		for i, other := range ordered {
			newer, err := deps.Parent.Carries(other.Tip, landing.Tip)
			if err != nil {
				return nil, err
			}
			if newer && other.Tip != landing.Tip {
				at = i
				break
			}
		}
		ordered = slices.Insert(ordered, at, landing)
	}
	return ordered, nil
}

// sameLanding reports whether a and b are one landing: the same run under the same tip.
func sameLanding(a, b pushledger.Landing) bool { return a.Run == b.Run && a.Tip == b.Tip }

// takeLanding removes landing from entry and reports whether its run has no landing left there.
// A landing of the run recorded since under another tip stays, and the run's steps are that landing's.
func takeLanding(entry *pushledger.Entry, landing pushledger.Landing) bool {
	entry.Landings = slices.DeleteFunc(entry.Landings, func(l pushledger.Landing) bool { return sameLanding(l, landing) })
	return !slices.ContainsFunc(entry.Landings, func(l pushledger.Landing) bool { return l.Run == landing.Run })
}

// removeLanding removes landing from the parent target's ledger entry.
func removeLanding(t Target, deps Deps, landing pushledger.Landing) error {
	return updateEntry(t, deps, func(entry *pushledger.Entry) { takeLanding(entry, landing) })
}

// carriesDropped reports whether the parent's head still holds the commit of a dropped landing.
func carriesDropped(deps Deps) (bool, error) {
	entry, err := parentEntry(deps)
	if err != nil {
		return false, err
	}
	for _, commit := range entry.Dropped {
		carried, err := deps.Parent.Carries("", commit)
		if err != nil || carried {
			return carried, err
		}
	}
	return false, nil
}

// clearUnlessDropped clears the parent's refused-push record unless a dropped landing's commit still stands on it.
func clearUnlessDropped(deps Deps) error {
	carried, err := carriesDropped(deps)
	if err != nil || carried {
		return err
	}
	return deps.Parent.ClearRefusal()
}

// prepareParent brings the owners up from origin and records again every landing the ledger lost:
// a landing commit past origin of a run past its Finalize, neither recorded, dropped nor done.
func prepareParent(t Target, deps Deps) error {
	p := deps.Parent
	if p.Refresh != nil {
		if err := p.Refresh(); err != nil {
			return owed(err)
		}
	}
	commits, err := p.LandingCommits()
	if err != nil {
		return err
	}
	entry, err := parentEntry(deps)
	if err != nil {
		return err
	}
	for _, run := range slices.Sorted(maps.Keys(commits)) {
		if landingAccounted(entry, run) {
			continue
		}
		done, err := p.RunDone(run)
		if err != nil {
			return err
		}
		if done {
			continue
		}
		past, err := p.RunPastFinalize(run)
		if err != nil {
			return err
		}
		if !past {
			continue
		}
		records, err := p.UnpushedRecords(run)
		if err != nil {
			return err
		}
		branch, err := p.Branch()
		if err != nil {
			return err
		}
		landing := pushledger.Landing{Run: run, Tip: commits[run], RecordsCommit: records, ParentBranch: branch, At: deps.Now()}
		if err := RecordLanding(t, landing); err != nil {
			return err
		}
	}
	return nil
}

// landingAccounted reports whether entry already accounts for the landing commit of run.
// A standing landing and a dropped one each account for it.
func landingAccounted(entry pushledger.Entry, run string) bool {
	recorded := slices.ContainsFunc(entry.Landings, func(landing pushledger.Landing) bool { return landing.Run == run })
	return recorded || entry.Dropped[run] != ""
}

// refreshTips re-reads each landing's tip after a rebase of the parent.
// A landing recorded while the parent is read keeps its tip.
// It also forgets each dropped landing whose commit is gone from the parent.
func refreshTips(t Target, deps Deps) error {
	before, found, err := pushledger.Read(deps.HubPath, deps.Key)
	if err != nil || !found {
		return err
	}
	commits, err := deps.Parent.LandingCommits()
	if err != nil {
		return err
	}
	forgot := false
	err = updateEntry(t, deps, func(entry *pushledger.Entry) {
		for i, landing := range entry.Landings {
			stoodBefore := slices.ContainsFunc(before.Landings, func(l pushledger.Landing) bool { return sameLanding(l, landing) })
			if commit := commits[landing.Run]; commit != "" && stoodBefore {
				entry.Landings[i].Tip = commit
			}
		}
		for run := range entry.Dropped {
			if commit := commits[run]; commit != "" {
				entry.Dropped[run] = commit
				continue
			}
			delete(entry.Dropped, run)
			forgot = true
		}
	})
	if err != nil || !forgot {
		return err
	}
	return clearUnlessDropped(deps)
}

// settleOnOrigin settles, oldest first, every landing whose tip origin's parent holds:
// a run of this machine is marked done, and any other is left owing its hand-over with its records held.
// unsettled joins the failed owner reads and done writes of the landings left for a later pass.
func settleOnOrigin(t Target, deps Deps) (unsettled, err error) {
	p := deps.Parent
	landings, err := orderedLandings(deps)
	if err != nil {
		return nil, err
	}
	var pending []error
	for _, landing := range landings {
		holds, err := p.OriginHolds(landing.Tip)
		if err != nil {
			return nil, err
		}
		if !holds {
			continue
		}
		owner, _, err := p.RunOwner(landing.Run)
		if err != nil {
			pending = append(pending, err)
			continue
		}
		if owner != "" {
			if err := p.HoldPair(landing.Run, landing.RecordsCommit); err != nil {
				return nil, err
			}
			err := updateEntry(t, deps, func(entry *pushledger.Entry) { settleLandingOwedElsewhere(entry, landing, owner) })
			if err != nil {
				return nil, err
			}
			// The landing is settled however it reached origin; a later pass records again any cause that still stands.
			if err := clearUnlessDropped(deps); err != nil {
				return nil, err
			}
			continue
		}
		if err := p.DoneWrite(landing.Run); err != nil {
			pending = append(pending, fmt.Errorf("mark run %s done: %w", landing.Run, err))
			continue
		}
		if err := removeLanding(t, deps, landing); err != nil {
			return nil, err
		}
		if err := p.WakePair(landing.Run); err != nil {
			return nil, err
		}
		if err := clearUnlessDropped(deps); err != nil {
			return nil, err
		}
	}
	return errors.Join(pending...), nil
}

// settleLandingOwedElsewhere removes landing, which origin holds, and owes its run's hand-over to owner.
// A run with a newer landing owes none yet.
func settleLandingOwedElsewhere(entry *pushledger.Entry, landing pushledger.Landing, owner string) {
	if takeLanding(entry, landing) {
		oweHandOver(entry, landing.Run, owner)
	}
}

// dropLanding removes landing from the entry and records its tip as dropped.
// A run owned elsewhere, owner not empty, is left owing its hand-over.
// A run with a newer landing gets neither record.
func dropLanding(entry *pushledger.Entry, landing pushledger.Landing, owner string) {
	if !takeLanding(entry, landing) {
		return
	}
	if entry.Dropped == nil {
		entry.Dropped = map[string]string{}
	}
	entry.Dropped[landing.Run] = landing.Tip
	if owner != "" {
		oweHandOver(entry, landing.Run, owner)
	}
}

// oweHandOver records in entry that the hand-over of run to owner is owed.
func oweHandOver(entry *pushledger.Entry, run, owner string) {
	if entry.HandOvers == nil {
		entry.HandOvers = map[string]string{}
	}
	entry.HandOvers[run] = owner
}

// dropLandedElsewhere drops, newest first, every landing whose work origin's parent holds under another commit.
// A dropped run owned elsewhere is left owing its hand-over.
func dropLandedElsewhere(t Target, deps Deps) error {
	p := deps.Parent
	landings, err := orderedLandings(deps)
	if err != nil {
		return err
	}
	for _, landing := range slices.Backward(landings) {
		// A landing whose tip origin holds waits on its settle, and its work under that tip is no other commit's.
		onOrigin, err := p.OriginHolds(landing.Tip)
		if err != nil {
			return err
		}
		if onOrigin {
			continue
		}
		under, err := p.WorkUnderOtherCommit(landing.Run)
		if err != nil {
			return err
		}
		if !under {
			continue
		}
		owner, _, err := p.RunOwner(landing.Run)
		if err != nil {
			return owed(err)
		}
		if err := p.HoldPair(landing.Run, landing.RecordsCommit); err != nil {
			return err
		}
		err = updateEntry(t, deps, func(entry *pushledger.Entry) { dropLanding(entry, landing, owner) })
		if err != nil {
			return err
		}
		if err := p.ClearRefusal(); err != nil {
			return err
		}
	}
	return nil
}

// payOwedSteps makes the resets and hand-overs that dropped and settled landings still owe.
// It returns what holds the parent back.
// A step that failed is made again on every call.
func payOwedSteps(t Target, deps Deps) (held refusal, err error) {
	p := deps.Parent
	entry, err := parentEntry(deps)
	if err != nil {
		return held, err
	}
	for _, run := range slices.Sorted(maps.Keys(entry.Dropped)) {
		commit := entry.Dropped[run]
		carried, err := p.Carries("", commit)
		if err != nil {
			return held, err
		}
		if !carried {
			continue
		}
		head, alone, err := p.AheadByOnly([]string{commit})
		if err != nil {
			return held, err
		}
		if !alone {
			held.add(droppedRefusal(p.PushStep, run, commit))
			continue
		}
		if err := p.ResetToOrigin(head); err != nil {
			held.add(fmt.Sprintf("the parent was not reset past dropped landing commit %s of run %s: %v", commit, run, err),
				fmt.Sprintf("commit or discard any uncommitted changes in the parent's worktree that the reset past %s would overwrite, "+
					"and let a run holding or awaiting the parent lock finish; the next pass or dobby tick judges the reset again", commit))
			continue
		}
		if err := clearUnlessDropped(deps); err != nil {
			return held, err
		}
	}
	for _, run := range slices.Sorted(maps.Keys(entry.HandOvers)) {
		owner, _, err := p.RunOwner(run)
		if err != nil {
			return held, owed(err)
		}
		// A run this machine owns again is handed to no one.
		if owner != "" {
			if err := p.HandOver(run, owner); err != nil {
				held.add(fmt.Sprintf("the run %s was not handed over to machine %q: %v", run, owner, err),
					fmt.Sprintf("fix what the hand-over of %s names; the next pass or dobby tick hands it over again", run))
				continue
			}
		}
		if err := updateEntry(t, deps, func(entry *pushledger.Entry) { delete(entry.HandOvers, run) }); err != nil {
			return held, err
		}
		if err := clearUnlessDropped(deps); err != nil {
			return held, err
		}
	}
	return held, nil
}

// droppedRefusal returns the refusal of a parent push whose parent holds the dropped landing commit of run
// among other local commits.
// The way forward drops commit and runs pushStep.
func droppedRefusal(pushStep, run, commit string) (reason, wayForward string) {
	return fmt.Sprintf("dropped landing commit %s of run %s stands on the parent among other local commits, and origin holds its work already", commit, run),
		fmt.Sprintf("rebase the parent's worktree to drop %s, then run %s", commit, pushStep)
}

// settleLandings fetches the parent and then settles and drops the landings origin already answers.
// It also makes the steps those still owe.
// unsettled joins the failures of the landings origin holds that are left for a later pass; they hold back no push.
func settleLandings(t Target, deps Deps) (held refusal, unsettled, err error) {
	if err := deps.Parent.Fetch(); err != nil {
		return refusal{}, nil, owed(err)
	}
	if err := refreshTips(t, deps); err != nil {
		return refusal{}, nil, err
	}
	unsettled, err = settleOnOrigin(t, deps)
	if err != nil {
		return refusal{}, nil, err
	}
	if err := dropLandedElsewhere(t, deps); err != nil {
		return refusal{}, nil, err
	}
	held, err = payOwedSteps(t, deps)
	return held, unsettled, err
}

// blocker is a commit no parent push may carry, with why and the way forward.
type blocker struct {
	commit, reason, wayForward string
	// elsewhere is set when another machine owns the run whose landing this is.
	elsewhere bool
	// landing is set when the run of this unrecorded landing commit is still landing and records the commit itself.
	landing bool
}

// unrecordedBlockers returns the landing commits of runs still at their Finalize that no landing records.
// One whose run is still landing is marked so, since that run's own record clears it.
func unrecordedBlockers(deps Deps, entry pushledger.Entry) ([]blocker, error) {
	p := deps.Parent
	commits, err := p.LandingCommits()
	if err != nil {
		return nil, err
	}
	var blockers []blocker
	for _, run := range slices.Sorted(maps.Keys(commits)) {
		if landingAccounted(entry, run) {
			continue
		}
		done, err := p.RunDone(run)
		if err != nil {
			return nil, err
		}
		if done {
			continue
		}
		past, err := p.RunPastFinalize(run)
		if err != nil {
			return nil, err
		}
		if past {
			continue
		}
		landing, err := p.RunLanding(run)
		if err != nil {
			return nil, err
		}
		if !landing {
			// A run can finish after the first read, and one past its Finalize is no blocker.
			past, err = p.RunPastFinalize(run)
			if err != nil {
				return nil, err
			}
			if past {
				continue
			}
		}
		blockers = append(blockers, blocker{
			commit: commits[run],
			reason: fmt.Sprintf(unrecordedReasonFormat, commits[run], run),
			wayForward: fmt.Sprintf("run `lym loom resume` in the task worktree of %s, which records its landing, "+
				"or rebase the parent's worktree to drop %s, then run %s", run, commits[run], p.PushStep),
			landing: landing,
		})
	}
	return blockers, nil
}

// pushParent pushes the newest landing tip nothing holds back, and returns what holds the others back.
// A beam parent's one push carries every landing, so another machine's run holds it back whole.
func pushParent(t Target, deps Deps) (held refusal, pushed bool, err error) {
	p := deps.Parent
	entry, err := parentEntry(deps)
	if err != nil {
		return held, false, err
	}
	landings, err := orderedLandings(deps)
	if err != nil {
		return held, false, err
	}
	blockers, err := unrecordedBlockers(deps, entry)
	if err != nil || (len(landings) == 0 && len(blockers) == 0) {
		return held, false, err
	}

	parentOwner, err := p.ParentOwner()
	if err != nil {
		return held, false, owed(err)
	}
	owners := map[string][2]string{}
	for _, landing := range landings {
		owner, subject, err := p.RunOwner(landing.Run)
		if err != nil {
			return held, false, owed(err)
		}
		owners[landing.Run] = [2]string{owner, subject}
	}
	if whole, stop := holdWholeParentPush(t, parentOwner, p.PushStep, len(landings) > 0, blockers); stop {
		return whole, false, nil
	}

	for _, landing := range landings {
		if owner, subject := owners[landing.Run][0], owners[landing.Run][1]; owner != "" {
			blockers = append(blockers, ownerBlocker(landing, owner, subject, p.PushStep))
		}
	}
	for _, commit := range slices.Sorted(maps.Values(entry.Dropped)) {
		reason, wayForward := droppedRefusal(p.PushStep, droppedRun(entry, commit), commit)
		blockers = append(blockers, blocker{commit: commit, reason: reason, wayForward: wayForward})
	}

	candidates := make([]pushCandidate, 0, len(landings))
	for _, landing := range landings {
		candidate := pushCandidate{run: landing.Run, tip: landing.Tip}
		onOrigin, err := p.OriginHolds(landing.Tip)
		if err != nil {
			return held, false, err
		}
		candidate.onOrigin = onOrigin
		if !onOrigin {
			carried, err := p.Carries("", landing.Tip)
			if err != nil {
				return held, false, err
			}
			candidate.carried = carried
			if carried {
				for _, b := range blockers {
					carries, err := p.Carries(landing.Tip, b.commit)
					if err != nil {
						return held, false, err
					}
					if carries {
						candidate.blockedBy = append(candidate.blockedBy, b)
					}
				}
			}
		}
		candidates = append(candidates, candidate)
	}
	held, allowed := decideParentPush(t.Kind, p.PushStep, candidates)
	// A still-landing commit newer than every candidate is carried by none, yet its own push waits.
	for _, b := range blockers {
		if b.landing {
			held.await(b.reason)
		}
	}
	if allowed == "" {
		return held, false, nil
	}
	if err := p.PushTip(allowed); err != nil {
		return held, false, err
	}
	return held, true, nil
}

// pushCandidate is what the parent push knows of one standing landing when it decides what to push.
type pushCandidate struct {
	run, tip string
	// onOrigin is set when origin's parent already holds tip.
	// Such a landing waits on its settle alone, and a push of its tip behind origin's would be refused.
	onOrigin bool
	// carried is set when the parent's head still holds tip.
	carried bool
	// blockedBy lists the blockers whose commit tip carries.
	blockedBy []blocker
}

// decideParentPush returns the newest tip nothing holds back, "" when none may be pushed, and what holds the rest back.
// candidates come oldest first.
// A beam parent's one push carries every landing, so another machine's run among the blockers holds the whole push back.
func decideParentPush(kind TargetKind, pushStep string, candidates []pushCandidate) (held refusal, tip string) {
	wholeHeld := false
	for _, candidate := range candidates {
		if candidate.onOrigin {
			continue
		}
		// A push by SHA would put a commit the parent no longer holds onto origin.
		if !candidate.carried {
			held.add(fmt.Sprintf("landing commit %s of run %s was removed from the parent", candidate.tip, candidate.run),
				fmt.Sprintf("run `git merge --no-ff %s` in the parent's worktree, then run %s", candidate.tip, pushStep))
			continue
		}
		for _, b := range candidate.blockedBy {
			held.hold(b)
			wholeHeld = wholeHeld || (kind != KindLanding && b.elsewhere)
		}
		if len(candidate.blockedBy) == 0 {
			tip = candidate.tip
		}
	}
	if wholeHeld {
		tip = ""
	}
	return held, tip
}

// holdWholeParentPush reports whether the parent push stops before any landing is judged, and what holds it back.
// A parent another machine owns, parentOwner not empty, stops it with that refusal alone.
// With no landing standing, it stops with the refusals of blockers.
func holdWholeParentPush(t Target, parentOwner, pushStep string, anyLanding bool, blockers []blocker) (held refusal, stop bool) {
	if parentOwner != "" {
		held.add(parentOwnedRefusal(t, parentOwner, pushStep))
		return held, true
	}
	if anyLanding {
		return held, false
	}
	for _, b := range blockers {
		held.hold(b)
	}
	return held, true
}

// parentOwnedRefusal returns the refusal of a parent push whose parent another machine owns.
// The way forward adopts the subject of t, the root for the landing target.
func parentOwnedRefusal(t Target, owner, pushStep string) (reason, wayForward string) {
	subject := t.Slug
	if t.Kind == KindLanding {
		subject = "root"
	}
	return fmt.Sprintf("the parent is owned by machine %q", owner),
		fmt.Sprintf("run `lym adopt %s` on this machine, then run %s", subject, pushStep)
}

// ownerBlocker returns the blocker of a landing whose run another machine owns.
// subject is what `lym adopt` takes to move the run here.
func ownerBlocker(landing pushledger.Landing, owner, subject, pushStep string) blocker {
	return blocker{
		commit:     landing.Tip,
		reason:     fmt.Sprintf("the landed run %s is owned by machine %q", landing.Run, owner),
		wayForward: fmt.Sprintf("run `lym adopt %s` on this machine, then run %s, or leave the run to its owner", subject, pushStep),
		elsewhere:  true,
	}
}

// droppedRun returns the run whose dropped landing commit is commit, "" when entry holds none.
func droppedRun(entry pushledger.Entry, commit string) string {
	for run, dropped := range entry.Dropped {
		if dropped == commit {
			return run
		}
	}
	return ""
}

// hasParentWork reports whether the parent target holds a landing, a dropped one or an owed hand-over,
// or its branch carries a landing commit past origin of a run not done that nothing records.
func hasParentWork(deps Deps) (bool, error) {
	entry, err := parentEntry(deps)
	if err != nil || len(entry.Landings) > 0 || len(entry.Dropped) > 0 || len(entry.HandOvers) > 0 {
		return err == nil, err
	}
	commits, err := deps.Parent.LandingCommits()
	if err != nil {
		return false, err
	}
	for run := range commits {
		done, err := deps.Parent.RunDone(run)
		if err != nil || !done {
			return err == nil, err
		}
	}
	return false, nil
}

// settleParent runs one parent pass of t: it records what the ledger lost, settles and drops landings and pushes.
// pushed reports whether the parent branch was pushed.
// A held-back push records its refusal.
// A landing left unsettled holds back no push of the others.
// An unrecorded landing commit of a run still landing holds back every tip carrying it and records no refusal,
// so the push waits for the run's record with no notice.
// An ended ctx records no refusal.
func settleParent(ctx context.Context, t Target, deps Deps) (pushed bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := prepareParent(t, deps); err != nil {
		return false, err
	}
	held, unsettled, err := settleLandings(t, deps)
	if err != nil {
		return false, err
	}
	pushHeld, pushed, err := pushParent(t, deps)
	if err != nil {
		return false, err
	}
	if pushed {
		// The second settle reads every owed step again, so what the first one held or left unsettled is stale.
		held, unsettled, err = settleLandings(t, deps)
		if err != nil {
			return true, err
		}
	}
	held.merge(pushHeld)
	if held.standing() {
		if err := ctx.Err(); err != nil {
			return pushed, err
		}
		if err := held.record(deps.Parent); err != nil {
			return pushed, err
		}
		return pushed, errParentRefused
	}
	retry := unsettled
	if len(held.awaited) > 0 {
		retry = errors.Join(unsettled, fmt.Errorf("waiting for the landing record of a run still landing: %s", strings.Join(held.awaited, reasonSeparator)))
	}
	if retry != nil {
		return pushed, owed(retry)
	}
	return pushed, nil
}

// SettleRefused settles and drops the landings of a refused parent target and pushes nothing,
// so a way forward a hand ran clears the refusal.
// It also clears a refusal over unrecorded landing commits once each is recorded or gone.
// A target with no parent seams is left alone.
// An ended ctx records no refusal.
func SettleRefused(ctx context.Context, t Target, deps Deps) error {
	if deps.Parent.Fetch == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := prepareParent(t, deps); err != nil {
		return err
	}
	held, unsettled, err := settleLandings(t, deps)
	if err != nil {
		return err
	}
	if !held.standing() {
		return clearRecordedGap(deps)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := held.record(deps.Parent); err != nil || unsettled == nil {
		return err
	}
	return owed(unsettled)
}

// clearRecordedGap clears a held-back record whose every reason is a landing commit since recorded or removed.
func clearRecordedGap(deps Deps) error {
	reason, err := deps.Parent.RefusalReason()
	if err != nil || reason == "" {
		return err
	}
	commits, err := deps.Parent.LandingCommits()
	if err != nil {
		return err
	}
	entry, err := parentEntry(deps)
	if err != nil {
		return err
	}
	standing := slices.Collect(maps.Values(commits))
	for _, clause := range strings.Split(reason, reasonSeparator) {
		match := unrecordedReason.FindStringSubmatch(clause)
		if match == nil {
			return nil
		}
		recorded := slices.ContainsFunc(entry.Landings, func(landing pushledger.Landing) bool { return landing.Tip == match[1] })
		if !recorded && slices.Contains(standing, match[1]) {
			return nil
		}
	}
	return deps.Parent.ClearRefusal()
}

// RecordLanding adds landing to the entry of the parent target with the push-now mark, and starts or wakes its pusher.
// A landing of a run already recorded replaces it.
// A landing is settled and records nothing when origin's parent already holds its tip.
// That applies only to a run whose board entry is done or gone.
// A failed read of that is logged and the landing recorded.
// A pusher that does not start is only logged, since it is started later.
func RecordLanding(parent Target, landing pushledger.Landing) error {
	settled, err := landingSettled(parent, landing.Run, landing.Tip)
	if err != nil {
		logger.Warn("runpusher: could not tell whether the landing is settled already, so it is recorded",
			"run", landing.Run, "tip", landing.Tip, "error", err)
	}
	if settled {
		logger.Info("runpusher: the landing is settled already, so it is not recorded", "run", landing.Run, "tip", landing.Tip)
		return nil
	}
	err = pushledger.Update(parent.Location.HubPath, ledgerKey(parent), func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
		entry.Landings = slices.DeleteFunc(entry.Landings, func(l pushledger.Landing) bool { return l.Run == landing.Run })
		entry.Landings = append(entry.Landings, landing)
		delete(entry.Dropped, landing.Run)
		delete(entry.HandOvers, landing.Run)
		entry.PushNow = true
		entry.Worktree = parent.Location.WorktreePath()
		entry.Slug = parent.Slug
		return entry, true, nil
	})
	if err != nil {
		return fmt.Errorf("runpusher: record the landing of %s: %w", landing.Run, err)
	}
	RestartPusher(func() (bool, error) { return Start(parent) }, parent.Location.WorktreePath()+" parent")
	return nil
}
