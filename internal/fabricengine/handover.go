// handover.go holds the git steps of handing a run over to the machine of a takeover entry.
// It moves the code tip the run's last transition names onto origin.
// It archives the local tips under owner archive tags.
// It resets a parent branch the run's own merge put ahead of its upstream, and writes this machine's hand-over mark.
// The caller ends the run's processes and removes the local pair, since fabric owns neither.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
)

// owedTipPushedHook is nil in production.
// When set, it runs right after the owed code tip's push, before the records branch is read again.
var owedTipPushedHook func()

// HandOverRequest names what a hand-over covers.
type HandOverRequest struct {
	// Slug is the run handed over.
	Slug string
	// Pair is the run's task pair, nil for a run that has none here.
	Pair *lymcwd.Location
	// Parent is the parent pair the run's parent-side merge went into, nil when there is none.
	// It matters only together with Pair.
	Parent *lymcwd.Location
	// Entry is the takeover entry the hand-over answers.
	Entry fabriclayout.TakeoverEntry
	// DroppedIntents names the pause or cancel intents that never reached origin, for the notice.
	DroppedIntents []string
	// PrimeRecords is the prime whose records hold the run's unpushed transitions, nil when there is none to archive.
	// A set one has its local records tip pushed under an owner archive tag named for the run.
	PrimeRecords *lymcwd.Location
	// Notifier posts the hand-over notice; nil posts through the process's installed push notifier.
	Notifier PushNotifier
}

// HandOverResult reports what a hand-over did.
type HandOverResult struct {
	// Tags lists the owner archive tags it pushed.
	Tags []string
	// TipPushed reports whether it pushed the owed code tip and the tip stands on origin.
	// A tip the run gave up between the push and the re-read is moved off origin again and reports false.
	// When the push created the branch, the branch is deleted instead.
	TipPushed bool
}

// HandOverTips hands the run req names over to the machine of req.Entry, under the slug's teardown lock.
// First it pushes the code tip the run's last transition on origin names.
// It does so when origin's code branch lags behind that tip or is absent.
// Next it archives the pair's local code and records tips that origin lacks, uncommitted files included.
// Each goes under an owner archive tag pushed to origin.
// A parent branch that only the run's own merge puts ahead of its upstream is tagged the same way.
// That branch is then reset to the upstream.
// With req.PrimeRecords set, the prime's local records tip is archived the same way, under a tag named for the run.
// One notice goes through req.Notifier, or the installed push notifier when it is nil.
// The hand-over mark is written last, after every tag landed.
// A failure at any step returns it before the mark is written, so the next rejected push hands the run over again;
// a failed archive wraps ErrArchiveFailed.
// It pushes no branch but the owed code tip, and no tag but the owner archive tags.
func HandOverTips(prime *lymcwd.Location, req HandOverRequest) (HandOverResult, error) {
	_, result, err := runHandOver(prime, req)
	return result, err
}

// handOverSteps is one run of the hand-over flow.
type handOverSteps struct {
	hubPath string
	req     HandOverRequest
	rec     *Mutations
	facts   fabriccore.HandOverFacts
	last    error
}

// runHandOver runs the hand-over flow and returns the snapshot it ended on beside its result.
func runHandOver(prime *lymcwd.Location, req HandOverRequest) (fabriccore.Snapshot, HandOverResult, error) {
	run := &handOverSteps{hubPath: prime.HubPath, req: req, rec: NewMutations(prime.HubPath)}
	run.facts = fabriccore.HandOverFacts{Slug: req.Slug, Machine: req.Entry.Machine, At: req.Entry.At, DroppedIntents: req.DroppedIntents}
	if req.Pair != nil {
		run.facts.PairDir, run.facts.PairRecordsDir = req.Pair.WorktreePath(), RecordsWorktree(req.Pair)
	}
	if req.Parent != nil {
		run.facts.ParentDir = req.Parent.WorktreePath()
	}
	if req.PrimeRecords != nil {
		run.facts.PrimeRecordsDir = RecordsWorktree(req.PrimeRecords)
	}

	snapshot, err := runRule(fabriccore.HandOverRule, fabriccore.HandOverRule(fabriccore.Snapshot{}), run.read, run.lock,
		keepingLastError(&run.last, run.runners()), nil)
	verdict := fabriccore.HandOverVerdict(snapshot)
	result := HandOverResult{Tags: verdict.Tags, TipPushed: verdict.TipPushed}
	if n := len(snapshot.Outcomes); err == nil && n > 0 && snapshot.Outcomes[n-1].Class != fabriccore.OutcomeDone {
		err = handOverError(verdict, run.last)
	}
	return snapshot, result, err
}

// handOverError returns the error of the hand-over whose failed action returned actionErr, worded as verdict says.
func handOverError(verdict fabriccore.HandOverOutcome, actionErr error) error {
	switch {
	case verdict.ArchiveFailed:
		return fmt.Errorf("%w: %s: %w", ErrArchiveFailed, verdict.Stop, actionErr)
	case verdict.LostLeaseOnly:
		if errors.Is(actionErr, gitrepo.ErrLeaseRejected) {
			return errors.New(verdict.Stop + "; " + verdict.WayForward)
		}
		return actionErr
	case verdict.Stop == "":
		return actionErr
	case verdict.WayForward != "":
		return fmt.Errorf("%s: %w; %s", verdict.Stop, actionErr, verdict.WayForward)
	}
	return fmt.Errorf("%s: %w", verdict.Stop, actionErr)
}

// lock takes the run's teardown lock for the phase under lock.
func (h *handOverSteps) lock(phase fabriccore.Phase) (func(), error) {
	if phase != fabriccore.PhaseUnderLock {
		return func() {}, nil
	}
	if err := ensureTeardownLockDir(h.hubPath, h.req.Slug); err != nil {
		return nil, err
	}
	held, acquired, err := lock.AcquireWriteLockWithin(fabriclayout.TeardownLockPath(h.hubPath, h.req.Slug), fabriclayout.StatusPushLockWait)
	if err != nil {
		return nil, fmt.Errorf("take the teardown lock of the run %q: %w", h.req.Slug, err)
	}
	if !acquired {
		return nil, fmt.Errorf("a push or removal of the pair %q still holds its teardown lock: %w", h.req.Slug, ErrPairPushRunning)
	}
	return func() { _ = held.Release() }, nil
}

// read fills the snapshot of the hand-over.
// The facts read before a failed read stay in the snapshot, so the result reports what was done.
func (h *handOverSteps) read(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	defer func() { snapshot.HandOver = h.facts }()
	for _, field := range fields {
		var err error
		switch field {
		case fabriccore.FieldOwedTip:
			err = h.readOwedTip()
		case fabriccore.FieldOwedTipAncestry:
			err = h.readOwedTipAncestry()
		case fabriccore.FieldOwedTipNamed:
			err = h.readOwedTipNamed()
		case fabriccore.FieldParentAhead:
			if err = h.readParentAhead(); err != nil {
				err = fmt.Errorf("%w: parent of %s: %w", ErrArchiveFailed, h.req.Slug, err)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// readOwedTip reads the code tip the run's last transition names and where origin's code branch stands to it.
// The named tip comes from the records worktree's fetched upstream.
func (h *handOverSteps) readOwedTip() error {
	owed := &h.facts.Owed
	owed.Read = true
	upstream, hasUpstream, err := upstreamSHAAt(h.facts.PairRecordsDir)
	if err != nil || !hasUpstream {
		return err
	}
	owed.HasUpstream = true
	owed.Tip, err = lastTransitionCodeTip(h.facts.PairRecordsDir, upstream, h.req.Slug)
	if err != nil || owed.Tip == "" {
		return err
	}
	codeDir := h.facts.PairDir
	owed.CodeBranch, err = gitrepo.New(codeDir).CurrentBranch()
	if err != nil {
		return fmt.Errorf("read the branch checked out at %s: %w", codeDir, err)
	}
	owed.OriginTip, err = remoteHeadTip(codeDir, owed.CodeBranch)
	if err != nil || owed.OriginTip == owed.Tip {
		return err
	}
	owed.Held, err = holdsCommit(codeDir, owed.Tip)
	return err
}

// readOwedTipAncestry reads first whether origin's tip holds the owed tip, and on the next call whether it lags it.
// A diverged origin is logged, since the owed tip is then left to its archive tag.
func (h *handOverSteps) readOwedTipAncestry() error {
	owed := &h.facts.Owed
	codeDir := h.facts.PairDir
	var err error
	if !owed.HoldsRead {
		if _, err := gitrepo.New(codeDir).FetchWithArgs(originRemoteName, owed.OriginTip); err != nil {
			return fmt.Errorf("fetch the tip %s of branch %q from %q: %w", owed.OriginTip, owed.CodeBranch, originRemoteName, err)
		}
		owed.HoldsRead = true
		owed.OriginHolds, err = isAncestorOrEqual(codeDir, owed.Tip, owed.OriginTip)
		return err
	}
	owed.LagsRead = true
	owed.OriginLags, err = isAncestorOrEqual(codeDir, owed.OriginTip, owed.Tip)
	if err == nil && !owed.OriginLags {
		logger.Warn("fabricengine: origin's code branch diverged from the owed tip, so the tip is left to its archive tag", "branch", owed.CodeBranch, "tip", owed.Tip, "origin", owed.OriginTip)
	}
	return err
}

// readOwedTipNamed fetches the records branch again and reads the tip its last transition names.
func (h *handOverSteps) readOwedTipNamed() error {
	owed := &h.facts.Owed
	owed.NamedRead = true
	if err := gitrepo.New(h.facts.PairRecordsDir).Fetch(); err != nil {
		return fmt.Errorf("fetch the records branch after the owed tip's push: %w", err)
	}
	upstream, hasUpstream, err := upstreamSHAAt(h.facts.PairRecordsDir)
	if err != nil || !hasUpstream {
		return err
	}
	owed.NamedHasUpstream = true
	owed.Named, err = lastTransitionCodeTip(h.facts.PairRecordsDir, upstream, h.req.Slug)
	return err
}

// readParentAhead reads what the parent branch holds beyond its upstream.
// On a second call it reads the parents of the one commit the pair's code tip does not hold.
func (h *handOverSteps) readParentAhead() error {
	facts := &h.facts.Parent
	parentDir := h.facts.ParentDir
	parent := gitrepo.New(parentDir)
	if facts.Read {
		parents, err := parent.CommitParents(facts.Foreign()[0])
		facts.ParentsRead, facts.Parents = true, len(parents)
		return err
	}
	facts.Read = true
	branch, err := parent.CurrentBranch()
	if err != nil {
		return fmt.Errorf("read the branch checked out at %s: %w", parentDir, err)
	}
	facts.Branch = branch
	facts.Tip, err = localBranchTip(parentDir, branch)
	if err != nil || facts.Tip == "" {
		return err
	}
	facts.Upstream, facts.HasUpstream, err = parent.Upstream(branch)
	if err != nil || !facts.HasUpstream || facts.Upstream == facts.Tip {
		return err
	}
	facts.Ahead, err = parent.CommitsNotIn(facts.Tip, facts.Upstream)
	if err != nil || len(facts.Ahead) == 0 {
		return err
	}
	pairTip, err := gitrepo.New(h.facts.PairDir).CurrentSHA()
	if err != nil {
		return fmt.Errorf("read the tip of the pair at %s: %w", h.facts.PairDir, err)
	}
	facts.Own, err = parent.CommitsNotIn(pairTip, facts.Upstream)
	return err
}

// runners returns the runners of the hand-over's actions.
func (h *handOverSteps) runners() map[fabriccore.ActionKind]actionRunner {
	// pushed runs the hook of the owed tip's push, which only that push runs.
	pushed := func(sha string) {
		if sha == h.facts.Owed.Tip && owedTipPushedHook != nil {
			owedTipPushedHook()
		}
	}
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionRefCreate: func(action fabriccore.Action) error {
			if err := gitrepo.New(h.facts.PairDir).PushCommit(originRemoteName, action.SHA, action.Ref, gitrepo.RefNamespace{}); err != nil {
				return err
			}
			h.rec.AppendRef(fabriclayout.KindRemoteBranchUpdated, originRemoteName+"/"+action.Ref, action.SHA)
			pushed(action.SHA)
			return nil
		},
		fabriccore.ActionRefMove: func(action fabriccore.Action) error {
			codeDir := h.facts.PairDir
			err := updateRemoteBranch(h.rec, remoteBranchUpdateRequest{
				pathReq: pathRequest{
					what:      "move the code branch of the run's pair on origin",
					container: filepath.Dir(codeDir),
					target:    codeDir,
					ownership: ownedPairWarpCheckout(codeDir, h.facts.PairRecordsDir, ""),
					dirtiness: dirtinessNA("a move of origin's branch touches no checkout file, and the worktree still holds the uncommitted files the archive keeps"),
				},
				repo:     gitrepo.New(codeDir),
				remote:   originRemoteName,
				branch:   action.Ref,
				sha:      action.SHA,
				leaseSHA: action.Expect,
			})
			if err == nil {
				pushed(action.SHA)
			}
			return err
		},
		fabriccore.ActionOwnerTag: func(action fabriccore.Action) error {
			if err := createTagAt(action.Path, action.Ref, action.SHA, action.Message); err != nil {
				return err
			}
			return pushArchiveTag(h.rec, action.Path, action.Ref, nil)
		},
		fabriccore.ActionRefDelete: func(action fabriccore.Action) error {
			_, err := deleteRemoteBranch(h.rec, remoteBranchRequest{
				what:      "delete the code branch an owed tip's push created on origin",
				repoDir:   h.facts.PairDir,
				remote:    originRemoteName,
				branch:    action.Ref,
				ownership: ownedPairWarpBranch(action.Ref, ""),
				dirtiness: dirtyArchivedOnRemote(fabriclayout.OwnerArchiveTagName(h.req.Slug, action.Expect)),
				leaseSHA:  action.Expect,
			})
			return err
		},
		fabriccore.ActionOwnerArchive: func(action fabriccore.Action) error {
			tag, err := archiveOwnerTip(h.rec, action.Path, action.Ref, action.Message, action.CommitUncommitted)
			if err != nil {
				if action.Path != h.facts.PrimeRecordsDir {
					err = fmt.Errorf("archive the %s tip: %w", action.Message, err)
				}
				return err
			}
			if tag != "" {
				h.facts.Tags = append(h.facts.Tags, tag)
			}
			return nil
		},
		fabriccore.ActionParentReset: func(action fabriccore.Action) error {
			req := pathRequest{
				what:      "reset the parent branch to its upstream under an archive tag",
				container: filepath.Dir(action.Path),
				target:    action.Path,
				ownership: ownedWarpCheckout(action.Path),
				dirtiness: dirtinessNA("git reset --keep carries uncommitted changes across and refuses by itself where one touches a file the reset moves"),
			}
			if err := resetKeepUnderArchive(h.rec, req, gitrepo.New(action.Path), action.SHA, action.Ref); err != nil {
				return fmt.Errorf("reset the parent branch %s to its upstream: %w", h.facts.Parent.Branch, err)
			}
			// The parent's tag joins the result only once the reset it archives for has happened.
			h.facts.Tags = append(h.facts.Tags, action.Ref)
			return nil
		},
		fabriccore.ActionNoticePost: func(action fabriccore.Action) error {
			notify := h.req.Notifier
			if notify == nil {
				notify = installedNotifier()
			}
			if notify != nil {
				if _, err := notify(h.hubPath, fabriclayout.PushNotice{Line: action.Message, Topic: action.Ref}); err != nil {
					logger.Warn("fabricengine: the hand-over notice was not posted", "slug", h.req.Slug, "error", err)
				}
			}
			return nil
		},
		fabriccore.ActionHandOverMarkWrite: func(action fabriccore.Action) error {
			mark := fabriclayout.HandOverMark{Machine: action.Ref, At: action.Message, Written: time.Now()}
			return WriteHandOverMark(h.hubPath, h.req.Slug, mark)
		},
	}
}

// WriteHandOverMark writes this machine's hand-over mark of slug, replacing an earlier one.
func WriteHandOverMark(hubPath, slug string, mark fabriclayout.HandOverMark) error {
	path := fabriclayout.HandOverMarkPath(hubPath, slug)
	if err := state.WriteJSON(path, path+".lock", mark); err != nil {
		return fmt.Errorf("fabricengine: write the hand-over mark of %q: %w", slug, err)
	}
	return nil
}

// DropHandOverMark removes this machine's hand-over mark of slug.
// A mark of an earlier hand-over then never stops the pushes of a run this machine takes back.
// An absent mark is no error.
func DropHandOverMark(hubPath, slug string) error {
	markPath := fabriclayout.HandOverMarkPath(hubPath, slug)
	if !pathPresent(markPath) {
		return nil
	}
	req := pathRequest{
		what:      "drop this machine's hand-over mark of a run it takes back",
		container: filepath.Dir(markPath),
		target:    markPath,
		ownership: ownedHubScratch(fabriclayout.HubScratchDir(hubPath)),
		dirtiness: dirtinessNA("the mark is a marker fabric wrote for this machine, never operator content"),
		force:     false,
	}
	if err := removePath(NewMutations(hubPath), req); err != nil {
		return fmt.Errorf("fabricengine: drop the hand-over mark of %q: %w", slug, err)
	}
	return nil
}

// OriginParentRunStatus reads the run record of slug at the upstream tip of a parent pair's records branch.
// parent names the parent pair, and "" names the prime.
// It fetches that branch first, so the answer does not depend on an earlier fetch.
// status is the record's bytes, which the caller decodes.
// at names the record's place as "<path> at <tip> in <records worktree>", for the caller's parse error.
// found is false when the branch has no upstream or the tip holds no record.
func OriginParentRunStatus(prime *lymcwd.Location, slug, parent string) (status []byte, at string, found bool, err error) {
	location := prime
	if parent != "" {
		location, err = lymcwd.NamedWorktree(prime.HubPath, parent)
		if err != nil {
			return nil, "", false, err
		}
	}
	recordsWorktree := RecordsWorktree(location)
	if err := gitrepo.New(recordsWorktree).Fetch(); err != nil {
		return nil, "", false, fmt.Errorf("fabricengine: fetch the records branch of the parent %q: %w", parent, err)
	}
	upstream, hasUpstream, err := upstreamSHAAt(recordsWorktree)
	if err != nil || !hasUpstream {
		return nil, "", false, err
	}
	status, statusPath, found, err := originStatusBytesAtTip(location, recordsWorktree, upstream, slug)
	if err != nil || !found {
		return nil, "", false, err
	}
	return status, fmt.Sprintf("%s at %s in %s", statusPath, upstream, recordsWorktree), true, nil
}

// OriginBattenStatus reads the batten run record of slug at the tip of the prime's records branch on origin.
// It fetches that branch first, so the answer does not depend on an earlier fetch.
// status is the record's bytes, which the caller decodes.
// at names the record's place as "<path> at <tip> in <records worktree>", for the caller's parse error.
// found is false when the branch has no upstream or the tip holds no record.
func OriginBattenStatus(prime *lymcwd.Location, slug string) (status []byte, at string, found bool, err error) {
	recordsWorktree := RecordsWorktree(prime)
	if err := gitrepo.New(recordsWorktree).Fetch(); err != nil {
		return nil, "", false, fmt.Errorf("fabricengine: fetch the prime's records branch: %w", err)
	}
	upstream, hasUpstream, err := upstreamSHAAt(recordsWorktree)
	if err != nil || !hasUpstream {
		return nil, "", false, err
	}
	status, statusPath, found, err := originStatusBytesAtTip(prime, recordsWorktree, upstream, slug)
	if err != nil || !found {
		return nil, "", false, err
	}
	return status, fmt.Sprintf("%s at %s in %s", statusPath, upstream, recordsWorktree), true, nil
}

// lastTransitionCodeTip returns the code tip the newest commit on ref that marks slug's transition names.
// A commit marks it when its Run-Transition trailer is slug; the tip is that commit's Warp-SHA trailer.
// Fabric's other records commits carry a Warp-SHA trailer too and are skipped, as is any other run's transition.
// It returns an empty tip when no commit on ref's first-parent line marks a transition of slug.
func lastTransitionCodeTip(weftPath, ref, slug string) (tip string, err error) {
	commit, found, err := lastTransitionCommit(weftPath, ref, slug)
	if err != nil || !found {
		return "", err
	}
	return trailerValue(commit.Message, fabriclayout.WarpSHATrailerKey), nil
}

// lastTransitionCommit returns the newest commit on ref's first-parent line whose Run-Transition trailer is slug.
// It reports found false when no commit on that line marks a transition of slug.
// The walk ends at that commit, so it reads only the history since the newest transition.
func lastTransitionCommit(weftPath, ref, slug string) (commit gitrepo.LogCommit, found bool, err error) {
	marksSlug := func(message string) bool { return trailerValue(message, fabriclayout.TransitionTrailerKey) == slug }
	commits, err := gitrepo.New(weftPath).Log(ref, gitrepo.LogQuery{FirstParent: true, MessageFilter: marksSlug, Limit: 1})
	if err != nil {
		return gitrepo.LogCommit{}, false, fmt.Errorf("read the records history of %q at %s: %w", slug, ref, err)
	}
	if len(commits) == 0 {
		return gitrepo.LogCommit{}, false, nil
	}
	return commits[0], true, nil
}

// trailerValue returns the value of the last "<key>: <value>" line of message, or "" when it has none.
func trailerValue(message, key string) string {
	value := ""
	for _, line := range strings.Split(message, "\n") {
		if rest, found := strings.CutPrefix(strings.TrimSpace(line), key+":"); found && strings.TrimSpace(rest) != "" {
			value = strings.TrimSpace(rest)
		}
	}
	return value
}

// holdsCommit reports whether the repository at dir holds the commit sha.
func holdsCommit(dir, sha string) (bool, error) {
	if _, err := gitexec.Run([]string{"cat-file", "-e", sha + "^{commit}"}, dir); err != nil {
		var gitErr *gitexec.GitError
		if errors.As(err, &gitErr) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
