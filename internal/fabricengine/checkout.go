// checkout.go implements the coordinated switch of the warp and weft worktrees to another branch.
// The core's checkout flow decides what is read and run; this file reads it and runs each action.
// The switch is all-or-nothing: a failure on either side rolls both sides back, so the pair is never left half-switched.

package fabricengine

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Checkout switches the warp worktree to branch and its weft sibling to RecordsBranchName(branch), all or nothing.
// Before anything is switched, it refuses when the weft worktree has uncommitted changes or a move record.
// It refuses an empty anchor marker, a half-merged pair, or a target weft branch anchored elsewhere than the worktree.
// The anchor refusal wraps ErrAnchorChange.
// It forks a missing weft branch from its parent, re-points the junctions, and refreshes the correspondence index.
// A failure after the first switch rolls both sides back to their original branches.
func (t *Topology) Checkout(l *lymcwd.Location, branch string) (res fabriclayout.CheckoutResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	if _, err := t.runCheckout(rec, l, branch); err != nil {
		return fabriclayout.CheckoutResult{}, err
	}
	return fabriclayout.CheckoutResult{
		Branch:          branch,
		RecordsWorktree: RecordsWorktree(l),
	}, nil
}

// runCheckout runs the checkout of branch and returns the snapshot the flow ended on, recording its mutations in rec.
// A failed switch returns the error of the first step that failed, whatever the rollback after it met.
func (t *Topology) runCheckout(rec *Mutations, l *lymcwd.Location, branch string) (fabriccore.Snapshot, error) {
	steps := &checkoutSteps{rec: rec, l: l, facts: fabriccore.CheckoutFacts{
		Branch: branch,
		Read:   map[fabriccore.Field]bool{},
	}}
	start := fabriccore.CheckoutRule(fabriccore.Snapshot{Checkout: steps.facts})
	snapshot, err := runRule(fabriccore.CheckoutRule, start, steps.reader(), nil, steps.runners(), nil)
	if regenerate, _ := fabriccore.CheckoutVerdict(snapshot); regenerate {
		regenerateAfterVerb(rec, l, "checkout")
	}
	return snapshot, steps.verdictError(snapshot, err)
}

// refuseTargetAnchorChange refuses a checkout of branch when its weft branch carries another anchor than the worktree.
// The target's tip is read from the local branch, or else from origin.
// An origin tip is fetched into its remote-tracking ref, so no local branch is created.
// A target that exists nowhere is forked from the current weft branch and inherits its marker, so it is never refused.
// An unreachable origin is the error the switch itself would hit, raised before anything is switched.
// The refusal wraps ErrAnchorChange and names the commands that settle it, with the cost of each.
// The anchor change commits the new marker on the branch being left, which every machine that checks it out shares.
// An anchor directory the current warp checkout does not track is first brought in by a code commit on that same branch.
func refuseTargetAnchorChange(reader *snapshotReader, l *lymcwd.Location, branch string) error {
	weftBranch := fabriclayout.RecordsBranchName(branch)
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return fmt.Errorf("resolve the weft repo to read %q: %w", weftBranch, err)
	}

	tip, err := targetWeftTip(reader, weftRepoRoot, weftBranch)
	if err != nil || tip == "" {
		return err
	}
	names, err := RepoWiredNames(l)
	if err != nil {
		return fmt.Errorf("load fabric config to compare anchors: %w", err)
	}
	targetAnchor, err := treeAnchor(weftRepoRoot, tip, names, l.AnchorRel)
	if err != nil {
		return err
	}
	if targetAnchor == l.AnchorRel {
		return nil
	}

	tracked := targetAnchor == "."
	if !tracked {
		tracked, err = reader.repo(l.WorktreePath()).TreeHasDir("HEAD", filepath.ToSlash(targetAnchor))
		if err != nil {
			return fmt.Errorf("check whether the warp checkout tracks %q: %w", targetAnchor, err)
		}
	}
	steps := fmt.Sprintf("run `lym fabric anchor --set %s`, which commits the new marker on the weft branch being left, shared by every machine that checks it out, so their pulls and pushes then stop until each integrates it; then run the checkout again", targetAnchor)
	if !tracked {
		steps = fmt.Sprintf("first update this warp checkout by hand to a commit that tracks %s, such as merging the target warp branch %s into the current one or committing the %s directory on it, which is a code commit on the branch being left, shared by every machine that checks it out; then %s",
			targetAnchor, branch, targetAnchor, steps)
	}
	return fmt.Errorf("%w: checkout of %q refused, since its weft branch %s is anchored at %q and this worktree at %q; %s",
		ErrAnchorChange, branch, weftBranch, targetAnchor, l.AnchorRel, steps)
}

// targetWeftTip returns a ref naming the tip of weftBranch as a checkout would switch to it.
// It returns "" when the branch exists nowhere, since a checkout would fork it.
// A local branch is that ref.
// Otherwise a branch on origin is fetched into its remote-tracking ref, which is returned,
// and no local branch is created.
// A repo with no origin remote has no such branch.
func targetWeftTip(reader *snapshotReader, weftRepoRoot, weftBranch string) (string, error) {
	local, err := reader.branchExists(weftRepoRoot, weftBranch)
	if err != nil {
		return "", fmt.Errorf("check whether weft branch %q exists: %w", weftBranch, err)
	}
	if local {
		return "refs/heads/" + weftBranch, nil
	}
	if _, urlErr := reader.repo(weftRepoRoot).RemoteURL(originRemoteName); urlErr != nil {
		return "", nil
	}
	tip, err := remoteHeadTip(weftRepoRoot, weftBranch)
	if err != nil || tip == "" {
		return "", err
	}
	ns, err := originNamespaceAt(weftRepoRoot)
	if err != nil {
		return "", err
	}
	tracking := "refs/remotes/" + originRemoteName + "/" + weftBranch
	if _, err := reader.repo(weftRepoRoot).FetchWithArgs("--no-tags", originRemoteName, ns.Branch(weftBranch)+":"+tracking); err != nil {
		return "", fmt.Errorf("fetch weft branch %q from %q: %w", weftBranch, originRemoteName, err)
	}
	return tracking, nil
}

// checkoutSteps reads what the checkout flow asks for and runs its actions.
type checkoutSteps struct {
	rec *Mutations
	l   *lymcwd.Location
	// facts are copied into the snapshot after every read and action list.
	facts fabriccore.CheckoutFacts
	// failure is the error of the first action that failed.
	// Every switch run once it is set is a switch back.
	failure error
}

// reader returns the reader of the checkout's fields.
// Each read keeps its error in the facts, and the facts are copied into the snapshot after every read.
func (s *checkoutSteps) reader() *snapshotReader {
	reader := newSnapshotReader(s.l.HubPath, nil)
	reads := map[fabriccore.Field]func(){
		fabriccore.FieldCheckoutGuards:   s.readGuards,
		fabriccore.FieldCheckoutTarget:   func() { s.readTarget(reader) },
		fabriccore.FieldCheckoutBranches: func() { s.readBranches(reader) },
	}
	for field, read := range reads {
		reader.field(field, func(*fabriccore.Snapshot) error {
			read()
			s.facts.Read[field] = true
			return nil
		})
	}
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Checkout = s.facts })
	return reader
}

// readGuards reads what refuses a switch of the records worktree, each only once the one before it passed.
func (s *checkoutSteps) readGuards() {
	weftWorktree := RecordsWorktree(s.l)

	// The empty marker is read first: it would otherwise trip the dirtiness check,
	// and its refusal names its own way forward.
	if stop := emptyMarkerStop(weftWorktree); stop != nil {
		s.facts.EmptyMarker = fmt.Errorf("%w: %s", stop, stop.WayForward)
		return
	}

	// A standing move record's re-run recovers against the branch the record was written on,
	// and a switch would leave that branch behind.
	moveStop, err := moveRecordStop(weftWorktree)
	if err != nil {
		s.facts.MoveRecordErr = err
		return
	}
	if moveStop != nil {
		s.facts.MoveRecord = fmt.Errorf("%w: %s", moveStop, moveStop.WayForward)
		return
	}

	// The foreign-state disposition of a half-merged pair belongs to Commit alone, so this check stays record-only.
	s.facts.MergeBlocked, s.facts.MergeErr = mergeBlocksMutation(s.l.WorktreePath(), weftWorktree)
	if s.facts.MergeErr != nil || s.facts.MergeBlocked {
		return
	}

	s.facts.RecordsDirty, _, err = worktreeDirty(scopeTracked, weftWorktree)
	if err != nil {
		s.facts.DirtyErr = fmt.Errorf("check weft status: %w", err)
	}
}

// readTarget compares the anchor of the target weft branch with the worktree's, reading through reader.
func (s *checkoutSteps) readTarget(reader *snapshotReader) {
	err := refuseTargetAnchorChange(reader, s.l, s.facts.Branch)
	if errors.Is(err, ErrAnchorChange) {
		s.facts.AnchorRefusal = err
		return
	}
	s.facts.TargetErr = err
}

// readBranches reads, through reader, the two branches a failed switch returns to.
func (s *checkoutSteps) readBranches(reader *snapshotReader) {
	branch, err := readBranchFrom(reader, s.l.WorktreePath())
	if err != nil {
		s.facts.CodeBranchErr = fmt.Errorf("capture warp branch: %w", err)
		return
	}
	s.facts.CodeBranch = branch

	// The weft read is best-effort.
	// A detached weft HEAD, which readBranch reports as "HEAD", has no branch to switch back to.
	if weftBranch, err := readBranchFrom(reader, RecordsWorktree(s.l)); err == nil && weftBranch != "HEAD" {
		s.facts.RecordsBranch = weftBranch
	}
}

// runners returns the runner of every action kind a checkout lists, each keeping the first failure.
func (s *checkoutSteps) runners() map[fabriccore.ActionKind]actionRunner {
	runners := map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionCodeSwitch:    s.switchCode,
		fabriccore.ActionRecordsSwitch: s.switchRecords,
		fabriccore.ActionJunctionWire:  s.wireJunctions,
		fabriccore.ActionCorrespondenceRefresh: func(fabriccore.Action) error {
			return refreshCorrIndexAfterSwitch(s.l.WorktreePath(), RecordsWorktree(s.l))
		},
		fabriccore.ActionRefDelete: s.deleteRecordsBranch,
	}
	return keepingFirstError(&s.failure, runners)
}

// switchTo switches the checkout at dir to the existing branch and records the switch.
func (s *checkoutSteps) switchTo(dir, branch string) error {
	// git's own stderr is carried in the error: the actionable half of a failure is invariably in it.
	if _, err := gitexec.Run([]string{"switch", branch}, dir); err != nil {
		return err
	}
	s.rec.Append(fabriclayout.KindWorktreeSwitched, dir, branch)
	return nil
}

// switchCode switches the warp worktree.
// The junctions need no rewiring on a switch back, since the worktree's path does not change.
func (s *checkoutSteps) switchCode(action fabriccore.Action) error {
	err := s.switchTo(s.l.WorktreePath(), action.Ref)
	if err != nil && s.failure == nil {
		return fmt.Errorf("warp switch to branch %q failed: %w", action.Ref, err)
	}
	return err
}

// switchRecords switches the weft worktree back to action.Ref once an action has failed.
// Before that, it switches to the weft branch of the code branch action.Ref.
// It uses the local branch when one exists.
// Otherwise it adopts the branch on origin as a local tracking branch.
// With neither, it forks the branch from the weft worktree's current branch, which keeps the merge-base.
// An adopted branch counts as created even when the switch after the adoption fails.
// An unreachable origin is an error and forks nothing.
func (s *checkoutSteps) switchRecords(action fabriccore.Action) error {
	weftWorktree := RecordsWorktree(s.l)
	if s.failure != nil {
		return s.switchTo(weftWorktree, action.Ref)
	}

	weftBranch := fabriclayout.RecordsBranchName(action.Ref)
	exists, fromOrigin, err := resolveWeftBranch(s.rec, s.l, weftBranch, true, readOriginOnce)
	if err != nil {
		return err
	}
	if exists {
		s.facts.RecordsBranchCreated = fromOrigin
		if err := s.switchTo(weftWorktree, weftBranch); err != nil {
			return fmt.Errorf("weft switch to branch %q failed: %w", weftBranch, err)
		}
		return nil
	}

	parentWeftBranch, err := readBranch(weftWorktree)
	if err != nil {
		return fmt.Errorf("capture parent weft branch: %w", err)
	}
	if _, err := gitexec.Run([]string{"switch", "-c", weftBranch, parentWeftBranch}, weftWorktree); err != nil {
		return fmt.Errorf("fork weft branch %q from %q failed: %w", weftBranch, parentWeftBranch, err)
	}
	s.facts.RecordsBranchCreated = true
	s.rec.Append(fabriclayout.KindWorktreeSwitched, weftWorktree, weftBranch)
	s.rec.AppendRef(fabriclayout.KindBranchCreated, weftBranch, refDetail("records", weftWorktree, ""))
	return nil
}

// wireJunctions re-points the worktree's junctions after the switch.
func (s *checkoutSteps) wireJunctions(fabriccore.Action) error {
	names, err := RepoWiredNames(s.l)
	if err != nil {
		return fmt.Errorf("re-point junctions: load fabric config: %w", err)
	}
	if err := WireJunctionsWith(s.rec, s.l, filepath.Base(s.l.WorktreePath()), names); err != nil {
		return fmt.Errorf("re-point junctions: %w", err)
	}
	return nil
}

// deleteRecordsBranch deletes, through the destructive gate, the local weft branch the checkout forked or adopted.
// Origin's copy of an adopted branch is left alone.
func (s *checkoutSteps) deleteRecordsBranch(action fabriccore.Action) error {
	err := deleteBranch(s.rec, branchRequest{
		what:      "delete forked weft branch",
		repoDir:   RecordsWorktree(s.l),
		branch:    action.Ref,
		ownership: ownedManagedBranch(s.l),
		dirtiness: dirtyCheckedOutBranch(),
		force:     false,
	})
	// The rollback's error is never returned to the caller, so the log is what makes a branch left behind visible.
	var refusal *destructiveRefusal
	if errors.As(err, &refusal) {
		logger.Warn("fabricengine: the checkout rollback's branch deletion was refused by the destructive gate", "branch", action.Ref, "check", string(refusal.Check))
	}
	return err
}

// verdictError maps how the checkout ended to the error it returns, nil for a completed switch.
// ruleErr is what driving the rule returned.
func (s *checkoutSteps) verdictError(snapshot fabriccore.Snapshot, ruleErr error) error {
	facts := s.facts
	var refusal *fabriccore.Refusal
	if errors.As(ruleErr, &refusal) {
		// A refusal the engine's own read built keeps that error's identity.
		switch {
		case facts.EmptyMarker != nil:
			return facts.EmptyMarker
		case facts.MoveRecord != nil:
			return facts.MoveRecord
		case facts.MergeBlocked:
			return &ErrMergeInProgress{}
		case facts.AnchorRefusal != nil:
			return facts.AnchorRefusal
		}
	}
	if err := cmp.Or(ruleErr, facts.MoveRecordErr, facts.MergeErr, facts.DirtyErr, facts.TargetErr, facts.CodeBranchErr); err != nil {
		return err
	}
	if _, refreshFailed := fabriccore.CheckoutVerdict(snapshot); refreshFailed {
		return fmt.Errorf("checkout to %q completed, but refreshing the correspondence index failed (re-run `lym fabric checkout` to retry): %w", facts.Branch, s.failure)
	}
	return s.failure
}
