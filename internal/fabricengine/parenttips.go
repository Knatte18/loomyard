// parenttips.go holds the code-side reads a parent-merge needs.
// They are a branch's tips and their relation, the paths between two commits, the holds-work test,
// and the search for the commit that landed a task on a branch.
// It also holds FastForwardPair, the fast-forward-only move of a pair to its upstream.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ReadParentTips returns the tips of branch in the pair's code repository.
// When fetch is true it fetches the repository's remotes first.
// A missing local branch is an error naming it; a failed fetch is an error naming the command that reproduces it.
// A branch with no configured or no fetched upstream returns ParentNoUpstream with an empty Upstream.
func (f *Fabric) ReadParentTips(branch string, fetch bool) (fabriclayout.ParentTips, error) {
	snapshot, err := f.runParentTips(branch, fetch)
	if err != nil {
		return fabriclayout.ParentTips{}, err
	}
	facts := snapshot.ParentTips
	return fabriclayout.ParentTips{Local: facts.Local, Upstream: facts.Upstream, Relation: fabriccore.ParentTipsVerdict(snapshot)}, nil
}

// runParentTips runs the parent-tips flow for branch and returns the snapshot it ended on.
func (f *Fabric) runParentTips(branch string, fetch bool) (fabriccore.Snapshot, error) {
	facts := fabriccore.ParentTipFacts{Fetch: fetch}
	failed := func(step string, err error) error {
		return fmt.Errorf("fabricengine: read tips of %q: %s%w", branch, step, err)
	}
	readTips := func() error {
		if facts.Fetch {
			if err := f.code.Fetch(); err != nil {
				return failed("", err)
			}
		}
		local, err := f.code.RefSHA("refs/heads/" + branch)
		if err != nil {
			return failed("local branch: ", err)
		}
		upstream, hasUpstream, err := f.code.Upstream(branch)
		if err != nil {
			return failed("upstream: ", err)
		}
		facts.TipsRead, facts.Local, facts.HasUpstream = true, local, hasUpstream
		if hasUpstream {
			facts.Upstream = upstream
		}
		return nil
	}
	read := func(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
		for _, field := range fields {
			var err error
			switch field {
			case fabriccore.FieldParentTips:
				if err := readTips(); err != nil {
					return err
				}
			case fabriccore.FieldParentTipBehind:
				facts.BehindRead = true
				if facts.Behind, err = f.code.IsAncestor(facts.Local, facts.Upstream); err != nil {
					return failed("classify: ", err)
				}
			case fabriccore.FieldParentTipAhead:
				facts.AheadRead = true
				if facts.Ahead, err = f.code.IsAncestor(facts.Upstream, facts.Local); err != nil {
					return failed("classify: ", err)
				}
			}
		}
		snapshot.ParentTips = facts
		return nil
	}
	start := fabriccore.ParentTipsRule(fabriccore.Snapshot{ParentTips: facts})
	return runRule(fabriccore.ParentTipsRule, start, read, nil, nil, nil)
}

// ChangedPaths returns the paths that differ between from and to in the pair's code repository.
// The paths are repository-relative and sorted.
func (f *Fabric) ChangedPaths(from, to string) ([]string, error) {
	paths, err := diffNames(f.warpPath, from, to, nil)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: changed paths from %s to %s: %w", from, to, err)
	}
	return paths, nil
}

// ChangedPathsBothSides returns the paths that differ between from and to in the pair's code repository.
// The paths are repository-relative, sorted and deduplicated.
// A rename is reported by both its old and its new path, so a move out of a tree is seen by the tree it left.
// Each path is read from NUL-separated output and arrives verbatim, never in core.quotePath's C-quoted form.
func (f *Fabric) ChangedPathsBothSides(from, to string) ([]string, error) {
	out, err := gitexec.Run([]string{"diff", "--name-only", "-z", "--no-renames", from, to}, f.warpPath)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: changed paths from %s to %s: %w", from, to, err)
	}
	var paths []string
	for _, path := range strings.Split(out, "\x00") {
		if path != "" {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// CommitLog lists the commits reachable from to and not from from in the pair's code repository, newest first.
// Each entry is a seven-character SHA prefix and the commit's subject.
// An empty range returns an empty slice, and a ref that does not resolve is an error naming it.
func (f *Fabric) CommitLog(from, to string) ([]string, error) {
	lines := []string{}
	err := f.forEachCommitBetween("commit log", from, to, func(sha, message string) {
		subject, _, _ := strings.Cut(message, "\n")
		lines = append(lines, sha[:shortSHALength]+" "+subject)
	})
	if err != nil {
		return nil, err
	}
	return lines, nil
}

// forEachCommitBetween calls visit with the SHA and whole message of each commit reachable from to and not from from.
// The commits come from the pair's code repository, newest first.
// A ref that does not resolve, or a failed read, returns an error that starts "fabricengine: <what> from <from> to <to>".
func (f *Fabric) forEachCommitBetween(what, from, to string, visit func(sha, message string)) error {
	wrap := func(err error) error {
		return fmt.Errorf("fabricengine: %s from %s to %s: %w", what, from, to, err)
	}
	fromSHA, err := f.code.ResolveSHA(from)
	if err != nil {
		return wrap(err)
	}
	toSHA, err := f.code.ResolveSHA(to)
	if err != nil {
		return wrap(err)
	}
	shas, err := f.code.CommitsNotIn(toSHA, fromSHA)
	if err != nil {
		return wrap(err)
	}
	for _, sha := range shas {
		detail, err := f.code.CommitDetail(sha)
		if err != nil {
			return wrap(err)
		}
		visit(sha, detail.Message)
	}
	return nil
}

// CommitMessages lists the whole message of every commit reachable from to and not from from.
// The commits come from the pair's code repository, newest first.
// A message keeps its body and trailer paragraphs.
// An empty range returns an empty slice, and a ref that does not resolve is an error naming it.
func (f *Fabric) CommitMessages(from, to string) ([]string, error) {
	messages := []string{}
	err := f.forEachCommitBetween("commit messages", from, to, func(_, message string) {
		messages = append(messages, message)
	})
	if err != nil {
		return nil, err
	}
	return messages, nil
}

// LandingCommitsBetween returns the landing commits reachable from to and not from from in the pair's code repository.
// They are keyed by the run each one's landing trailer names, each list newest first as seven-character SHA prefixes.
// A commit with no landing trailer is left out, and a ref that does not resolve is an error naming it.
func (f *Fabric) LandingCommitsBetween(from, to string) (map[string][]string, error) {
	var commits []fabriccore.LogCommit
	err := f.forEachCommitBetween("landing commits", from, to, func(sha, message string) {
		commits = append(commits, fabriccore.LogCommit{SHA: sha, Message: message})
	})
	if err != nil {
		return nil, err
	}
	return fabriccore.LandingShortSHAsByRun(commits, shortSHALength), nil
}

// HeadHoldsCommitsNotIn reports whether the pair's code HEAD holds a commit that ref lacks.
// A ref that does not resolve is an error naming it.
func (f *Fabric) HeadHoldsCommitsNotIn(ref string) (bool, error) {
	refSHA, err := f.code.ResolveSHA(ref)
	if err != nil {
		return false, fmt.Errorf("fabricengine: HEAD commits not in %s: %w", ref, err)
	}
	headSHA, err := f.code.ResolveSHA("HEAD")
	if err != nil {
		return false, fmt.Errorf("fabricengine: HEAD commits not in %s: %w", ref, err)
	}
	shas, err := f.code.CommitsNotIn(headSHA, refSHA)
	if err != nil {
		return false, fmt.Errorf("fabricengine: HEAD commits not in %s: %w", ref, err)
	}
	return len(shas) > 0, nil
}

// shortSHALength is the number of leading SHA characters a commit log entry shows.
const shortSHALength = 7

// HoldsWork reports whether merging source into base adds nothing: the merge is clean and its tree equals base's tree.
// A conflicted merge holds nothing.
// It holds after a squash landing of source's work onto base, where ancestry does not.
func (f *Fabric) HoldsWork(base, source string) (bool, error) {
	baseSHA, err := f.code.ResolveSHA(base)
	if err != nil {
		return false, fmt.Errorf("fabricengine: holds-work test: %w", err)
	}
	sourceSHA, err := f.code.ResolveSHA(source)
	if err != nil {
		return false, fmt.Errorf("fabricengine: holds-work test: %w", err)
	}
	merged, clean, err := f.code.MergeTree(baseSHA, sourceSHA)
	if err != nil {
		return false, fmt.Errorf("fabricengine: holds-work test: %w", err)
	}
	if !clean {
		return false, nil
	}
	baseTree, err := f.code.CommitTree(baseSHA)
	if err != nil {
		return false, fmt.Errorf("fabricengine: holds-work test: %w", err)
	}
	return merged == baseTree, nil
}

// LandingSearch is the answer of FindLanding.
// Commit is the landing commit.
// None says why no commit was found, one of LandingNoNetChange and LandingNotFound, and is empty when Commit is set.
type LandingSearch struct {
	Commit string
	None   string
}

// The reasons FindLanding finds no landing commit.
const (
	// LandingNoNetChange is the reason when the task's commits add nothing to their merge base with the parent.
	LandingNoNetChange = "the task's commits add no net code change against their merge base with the parent"
	// LandingNotFound is the reason when no commit on the parent's first-parent history holds the task's work.
	LandingNotFound = "no commit on the parent branch's first-parent history holds the task's work"
)

// FindLanding finds the commit that landed the task whose last commit is keptTip on the local parent branch.
// It reads the pair's code repository and writes nothing.
// It answers the oldest commit on the branch's first-parent history that has keptTip as an ancestor.
// When none has, as after a squash landing, it answers another commit.
// That commit is the oldest first-parent commit that holds the task's work while its first parent does not.
// A task that adds no net change against its merge base with the branch answers LandingNoNetChange.
// A task no commit holds answers LandingNotFound.
// Each of those two answers carries no commit.
// Only the commits the branch gained since the task forked are tested, never the branch's whole age.
// A ref or commit that does not resolve is an error naming it.
func (f *Fabric) FindLanding(parentBranch, keptTip string) (LandingSearch, error) {
	failed := func(step string, err error) (LandingSearch, error) {
		return LandingSearch{}, fmt.Errorf("fabricengine: find the landing of %s on %s: %s: %w", keptTip, parentBranch, step, err)
	}
	parentTip, err := f.code.RefSHA("refs/heads/" + parentBranch)
	if err != nil {
		return failed("parent branch", err)
	}
	keptSHA, err := f.code.ResolveSHA(keptTip)
	if err != nil {
		return failed("kept tip", err)
	}
	base, err := f.code.MergeBase(keptSHA, parentTip)
	if err != nil {
		return failed("merge base", err)
	}
	history, err := f.code.Log(parentTip, gitrepo.LogQuery{FirstParent: true})
	if err != nil {
		return failed("history", err)
	}
	// The list ends at the first commit the merge base reaches, which need not be the merge base itself:
	// every commit below it is an ancestor of the merge base and cannot qualify.
	end := len(history) - 1
	for i, commit := range history {
		reached, err := f.code.IsAncestor(commit.SHA, base)
		if err != nil {
			return failed("ancestry", err)
		}
		if reached {
			end = i
			break
		}
	}
	oldestFirst := slices.Clone(history[:end+1])
	slices.Reverse(oldestFirst)

	for _, commit := range oldestFirst {
		holds, err := f.code.IsAncestor(keptSHA, commit.SHA)
		if err != nil {
			return failed("ancestry", err)
		}
		if holds {
			return LandingSearch{Commit: commit.SHA}, nil
		}
	}

	noNetChange, err := f.HoldsWork(base, keptSHA)
	if err != nil {
		return failed("holds-work", err)
	}
	if noNetChange {
		return LandingSearch{None: LandingNoNetChange}, nil
	}
	previousHolds, err := f.HoldsWork(oldestFirst[0].SHA, keptSHA)
	if err != nil {
		return failed("holds-work", err)
	}
	for _, commit := range oldestFirst[1:] {
		holds, err := f.HoldsWork(commit.SHA, keptSHA)
		if err != nil {
			return failed("holds-work", err)
		}
		if holds && !previousHolds {
			return LandingSearch{Commit: commit.SHA}, nil
		}
		previousHolds = holds
	}
	return LandingSearch{None: LandingNotFound}, nil
}

// CommitTime returns the committer time of the commit sha in the pair's code repository, in UTC.
// A sha that is no commit is an error.
func (f *Fabric) CommitTime(sha string) (time.Time, error) {
	commits, err := f.code.Log(sha, gitrepo.LogQuery{Limit: 1})
	if err != nil {
		return time.Time{}, fmt.Errorf("fabricengine: commit time of %s: %w", sha, err)
	}
	if len(commits) == 0 {
		return time.Time{}, fmt.Errorf("fabricengine: commit time of %s: no commit read", sha)
	}
	return commits[0].Committed.UTC(), nil
}

// ConflictsWith reports whether merging ref into the pair's code HEAD stops on a conflict.
// The merge runs in memory and changes no worktree, index or ref.
// A ref that does not resolve is an error naming it.
func (f *Fabric) ConflictsWith(ref string) (bool, error) {
	refSHA, err := f.code.ResolveSHA(ref)
	if err != nil {
		return false, fmt.Errorf("fabricengine: conflict test against %s: %w", ref, err)
	}
	headSHA, err := f.code.ResolveSHA("HEAD")
	if err != nil {
		return false, fmt.Errorf("fabricengine: conflict test against %s: %w", ref, err)
	}
	_, clean, err := f.code.MergeTree(headSHA, refSHA)
	if err != nil {
		return false, fmt.Errorf("fabricengine: conflict test against %s: %w", ref, err)
	}
	return !clean, nil
}

// FastForwardPair moves the pair to its upstream only as a fast-forward and never rewrites it.
// A merge record, a dirty code worktree, or a local head that is not an ancestor of the fetched upstream is a refusal.
// A refusal returns a nil error and moves nothing.
// Once none applies, it pulls the weft first; a failure there is logged and does not stop the code side.
// It then resets the code side to the upstream the fetch returned.
// opts.SkipGit skips the weft side.
func (f *Fabric) FastForwardPair(opts SyncOptions) (res fabriclayout.FastForwardResult, err error) {
	_, res, err = f.runFastForward(opts)
	return res, err
}

// runFastForward runs the fast-forward flow and returns the snapshot it ended on beside the result.
func (f *Fabric) runFastForward(opts SyncOptions) (snapshot fabriccore.Snapshot, res fabriclayout.FastForwardResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	facts := fabriccore.FastForwardFacts{SkipGit: opts.SkipGit, WeftPath: f.weftPath}
	readOrigin := func() (err error) {
		if err := f.code.Fetch(); err != nil {
			return err
		}
		facts.OriginRead = true
		if facts.Dirty, err = f.warpWorktreeDirty(); err != nil || facts.Dirty {
			return err
		}
		if facts.Upstream, err = f.warpUpstreamSHA(); err != nil {
			return err
		}
		if facts.Head, err = f.code.CurrentSHA(); err != nil {
			return err
		}
		facts.FastForward, err = f.code.IsAncestor(facts.Head, facts.Upstream)
		return err
	}
	read := func(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) (err error) {
		for _, field := range fields {
			switch field {
			case fabriccore.FieldFastForwardRecord:
				facts.RecordRead = true
				facts.RecordExists, err = f.mergeRecordExists()
			case fabriccore.FieldFastForwardOrigin:
				err = readOrigin()
			}
			if err != nil {
				return err
			}
		}
		snapshot.FastForward = facts
		return nil
	}

	var actionErr error
	runners := keepingLastError(&actionErr, map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionWeftPull: func(fabriccore.Action) error {
			f.fastForwardWeft(rec, opts)
			return nil
		},
		fabriccore.ActionResetHard: func(action fabriccore.Action) error {
			if err := f.ResetHard(rec, action.SHA); err != nil {
				return err
			}
			f.recordWarpAdvance(rec, facts.Head)
			// The pair took in origin's commits; the worktree seam hears of them.
			// The call logs a failure and never fails the move.
			f.fireTookIn(facts.Head, action.SHA)
			return nil
		},
	})

	snapshot, err = runRule(fabriccore.FastForwardRule, fabriccore.FastForwardRule(fabriccore.Snapshot{}), read, nil, runners, nil)
	if err != nil {
		return snapshot, fabriclayout.FastForwardResult{}, err
	}
	if refusal := fabriccore.FastForwardVerdict(snapshot); refusal != "" {
		return snapshot, fabriclayout.FastForwardResult{Refusal: refusal}, nil
	}
	if actionErr != nil {
		return snapshot, fabriclayout.FastForwardResult{}, actionErr
	}
	return snapshot, fabriclayout.FastForwardResult{NewHead: snapshot.FastForward.Upstream}, nil
}

// fastForwardWeft pulls the weft during a fast-forward.
// A weft with no upstream is skipped.
// A failed pull is logged, and the code side goes on.
// A weft HEAD that moved appends KindRepoAdvanced.
// A weft that carries a move record or an empty own anchor marker is not pulled.
// Neither is a weft whose upstream carries another anchor marker.
// For such a weft, the warning names the way forward.
// A records store whose origin layout cannot be read is not pulled either,
// and the warning names the refspecs to restore:
// with no fetch refspec mapping origin's namespace, its upstream would read as missing and the skip would go unsaid.
func (f *Fabric) fastForwardWeft(rec *Mutations, opts SyncOptions) {
	if _, err := originNamespaceAt(f.weftPath); err != nil {
		logger.Warn("fabricengine: fast-forward: the records store's layout cannot be read, continuing to the code side", "weft", f.weftPath, "err", err)
		return
	}
	hasUpstream, err := f.weftHasUpstream()
	if err != nil {
		logger.Warn("fabricengine: fast-forward: resolve weft upstream failed, continuing to the code side", "weft", f.weftPath, "err", err)
		return
	}
	if !hasUpstream {
		return
	}
	stop, err := f.weftAnchorStopBeforePull()
	if err != nil {
		logger.Warn("fabricengine: fast-forward: weft anchor comparison failed, continuing to the code side", "weft", f.weftPath, "err", err)
		return
	}
	if stop != nil {
		logger.Warn("fabricengine: fast-forward: weft pull failed, continuing to the code side", "weft", f.weftPath, "err", stop.Error(), "way_forward", stop.WayForward)
		return
	}
	before, beforeErr := weftSHAOrEmpty(f)
	if err := f.PullWeft(opts); err != nil {
		logger.Warn("fabricengine: fast-forward: weft pull failed, continuing to the code side", "weft", f.weftPath, "err", err)
		return
	}
	if beforeErr != nil {
		return
	}
	if after, afterErr := weftSHAOrEmpty(f); afterErr == nil && after != before {
		rec.Append(fabriclayout.KindRepoAdvanced, f.weftPath, after)
	}
}
