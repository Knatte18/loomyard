// parenttips.go holds the code-side reads a parent-merge needs: branch tips, commit ranges, holds-work, landing search.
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
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ReadParentTips returns the tips of branch in the pair's code repository.
// When fetch is true it fetches the repository's remotes first.
// A branch with no configured or no fetched upstream returns ParentNoUpstream with an empty Upstream.
func (f *Fabric) ReadParentTips(branch string, fetch bool) (fabriclayout.ParentTips, error) {
	snapshot, err := f.runParentTips(branch, fetch)
	if err != nil {
		return fabriclayout.ParentTips{}, err
	}
	facts := snapshot.ParentTips
	return fabriclayout.ParentTips{Local: facts.Local, Upstream: facts.Upstream, Relation: fabriccore.ParentTipsVerdict(snapshot)}, nil
}

// runParentTips reads the tips of branch in the pair's code repository and returns the snapshot it ended on.
// When fetch is true it fetches the repository's remotes first.
func (f *Fabric) runParentTips(branch string, fetch bool) (fabriccore.Snapshot, error) {
	facts := fabriccore.ParentTipFacts{Fetch: fetch}
	failed := func(step string, err error) error {
		return fmt.Errorf("fabricengine: read tips of %q: %s%w", branch, step, err)
	}
	reader := newSnapshotReader()
	repo := reader.repo(f.warpPath)
	reader.field(fabriccore.FieldParentTips, func(*fabriccore.Snapshot) error {
		if facts.Fetch {
			if err := repo.Fetch(); err != nil {
				return failed("", f.withTransportCause(reader, err))
			}
		}
		local, err := repo.RefSHA("refs/heads/" + branch)
		if err != nil {
			return failed("local branch: ", err)
		}
		upstream, hasUpstream, err := repo.Upstream(branch)
		if err != nil {
			return failed("upstream: ", err)
		}
		facts.TipsRead, facts.Local, facts.HasUpstream = true, local, hasUpstream
		if hasUpstream {
			facts.Upstream = upstream
		}
		return nil
	})
	// Ancestry checks classify the tips, since each answers in process on a short history where a count runs git.
	reader.field(fabriccore.FieldParentTipBehind, func(*fabriccore.Snapshot) error {
		behind, err := repo.IsAncestor(facts.Local, facts.Upstream)
		if err != nil {
			return failed("classify: ", err)
		}
		facts.BehindRead, facts.Behind = true, behind
		return nil
	})
	reader.field(fabriccore.FieldParentTipAhead, func(*fabriccore.Snapshot) error {
		ahead, err := repo.IsAncestor(facts.Upstream, facts.Local)
		if err != nil {
			return failed("classify: ", err)
		}
		facts.AheadRead, facts.Ahead = true, ahead
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.ParentTips = facts })
	start := fabriccore.ParentTipsRule(fabriccore.Snapshot{ParentTips: facts})
	return runRule(fabriccore.ParentTipsRule, start, reader, nil, nil, nil)
}

// ChangedPaths returns the sorted, repository-relative paths that differ between from and to in the pair's code repo.
func (f *Fabric) ChangedPaths(from, to string) ([]string, error) {
	paths, err := diffNames(f.code, from, to, nil)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: changed paths from %s to %s: %w", from, to, err)
	}
	return paths, nil
}

// PathsAt returns the paths of paths that commit's tree in the pair's code repo holds, in the order given.
// Each path is slash-separated and repository-relative.
func (f *Fabric) PathsAt(commit string, paths []string) ([]string, error) {
	var held []string
	for _, path := range paths {
		present, err := f.code.TreeHasPath(commit, path)
		if err != nil {
			return nil, fmt.Errorf("fabricengine: paths at %s: %w", commit, err)
		}
		if present {
			held = append(held, path)
		}
	}
	return held, nil
}

// ChangedPathsBothSides returns the sorted, deduplicated paths that differ between from and to.
// A rename is reported by both its old and its new path, so a move out of a tree is seen by the tree it left.
// Paths arrive verbatim, never C-quoted.
func (f *Fabric) ChangedPathsBothSides(from, to string) ([]string, error) {
	paths, err := f.code.ChangedPaths(from, to, gitrepo.DiffQuery{})
	if err != nil {
		return nil, fmt.Errorf("fabricengine: changed paths from %s to %s: %w", from, to, err)
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// CommitLog lists the commits reachable from to and not from from in the pair's code repository, newest first.
// Each entry is a seven-character SHA prefix and the commit's subject.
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
// Each message keeps its body and trailer paragraphs, newest commit first.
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
// A commit with no landing trailer is left out.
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
func (f *Fabric) HeadHoldsCommitsNotIn(ref string) (bool, error) {
	refSHA, err := f.code.ResolveSHA(ref)
	if err != nil {
		return false, fmt.Errorf("fabricengine: HEAD commits not in %s: %w", ref, err)
	}
	headSHA, err := f.code.ResolveSHA("HEAD")
	if err != nil {
		return false, fmt.Errorf("fabricengine: HEAD commits not in %s: %w", ref, err)
	}
	// HEAD holds a commit ref lacks exactly when HEAD is not ref or one of its ancestors.
	held, err := f.code.IsAncestor(headSHA, refSHA)
	if err != nil {
		return false, fmt.Errorf("fabricengine: HEAD commits not in %s: %w", ref, err)
	}
	return !held, nil
}

const shortSHALength = 7

// HoldsWork reports whether merging source into base adds nothing: the merge is clean and its tree equals base's tree.
// A conflicted merge holds nothing.
// It holds after a squash landing, where ancestry does not.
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

// landingHoldsWork reports whether the newest landing of the run slug on ref holds the work of source.
// Only landings on ref's first-parent history that source lacks count,
// so an earlier run's landing of the same slug that source already holds does not.
// A landing that a later commit on ref reverts still counts, so the same source is not landed a second time.
func (f *Fabric) landingHoldsWork(slug, ref, source string) (bool, error) {
	commits, err := firstParentLog(f.code, source+".."+ref)
	if err != nil {
		return false, fmt.Errorf("fabricengine: find the landing of %s on %s: %w", slug, ref, err)
	}
	landing, found := fabriccore.NewestLandingOf(commits, slug)
	if !found {
		return false, nil
	}
	return f.HoldsWork(landing, source)
}

// LandingSearch is the answer of a search for a landing commit: the landing Commit, or None saying why there is none.
type LandingSearch struct {
	Commit string
	None   string
}

// The reasons a search for a landing commit finds none.
const (
	// LandingNoNetChange is the reason when the task's commits add nothing to their merge base with the parent.
	LandingNoNetChange = "the task's commits add no net code change against their merge base with the parent"
	// LandingNotFound is the reason when no commit on the parent's first-parent history holds the task's work.
	LandingNotFound = "no commit on the parent branch's first-parent history holds the task's work"
)

// FindLanding finds the commit that landed the task whose last commit is keptTip on the local parent branch.
// It answers the oldest first-parent commit that has keptTip as an ancestor.
// After a squash landing it answers the oldest first-parent commit that holds the task's work while its parent does not.
// Otherwise it answers LandingNoNetChange or LandingNotFound with no commit.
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
// It changes no worktree, index or ref.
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
// A refusal returns a nil error and moves nothing.
// The weft is pulled first; a failure there is logged and does not stop the code side.
// opts.SkipGit skips the weft side.
func (f *Fabric) FastForwardPair(opts SyncOptions) (res fabriclayout.FastForwardResult, err error) {
	_, res, err = f.runFastForward(opts)
	return res, err
}

// runFastForward moves the pair to its upstream only as a fast-forward,
// and returns the snapshot it ended on with the result.
func (f *Fabric) runFastForward(opts SyncOptions) (snapshot fabriccore.Snapshot, res fabriclayout.FastForwardResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	facts := fabriccore.FastForwardFacts{SkipGit: opts.SkipGit, WeftPath: f.weftPath}
	reader := newSnapshotReader()
	reader.field(fabriccore.FieldFastForwardRecord, func(*fabriccore.Snapshot) (err error) {
		facts.RecordRead = true
		facts.RecordExists, err = f.mergeRecordExists()
		return err
	})
	reader.field(fabriccore.FieldFastForwardOrigin, func(*fabriccore.Snapshot) (err error) {
		repo := reader.repo(f.warpPath)
		if err := repo.Fetch(); err != nil {
			return err
		}
		facts.OriginRead = true
		if facts.Dirty, _, err = reader.dirty(scopeTracked, f.warpPath); err != nil || facts.Dirty {
			return err
		}
		var hasUpstream bool
		if facts.Upstream, hasUpstream, err = reader.upstream(f.warpPath); err != nil {
			return err
		}
		if !hasUpstream {
			return fmt.Errorf("fabricengine: no upstream tracking ref for the checked-out branch in %s", f.warpPath)
		}
		if facts.Head, err = reader.headCommit(f.warpPath); err != nil {
			return err
		}
		facts.FastForward, err = repo.IsAncestor(facts.Head, facts.Upstream)
		return err
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.FastForward = facts })

	env := newRunEnv(nil, nil, rec, reader)
	env.fabric, env.sync = f, opts
	snapshot, err = runRule(fabriccore.FastForwardRule, fabriccore.FastForwardRule(fabriccore.Snapshot{}), reader, nil, env, nil)
	if err != nil {
		return snapshot, fabriclayout.FastForwardResult{}, err
	}
	if refusal := fabriccore.FastForwardVerdict(snapshot); refusal != "" {
		return snapshot, fabriclayout.FastForwardResult{Refusal: refusal}, nil
	}
	if failed, ok := fabriccore.LastFailure(snapshot); ok {
		return snapshot, fabriclayout.FastForwardResult{}, failed.Err
	}
	return snapshot, fabriclayout.FastForwardResult{NewHead: snapshot.FastForward.Upstream}, nil
}

// fastForwardWeft pulls the weft during a fast-forward; every skip or failure is logged and the code side goes on.
// A weft HEAD that moved appends KindRepoAdvanced.
// A records store whose origin layout cannot be read is not pulled.
// With no fetch refspec for origin's namespace its upstream would read as missing, and the skip would go unsaid.
func (f *Fabric) fastForwardWeft(rec *Mutations, opts SyncOptions) {
	if _, err := originNamespaceAt(f.records, f.weftPath); err != nil {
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
