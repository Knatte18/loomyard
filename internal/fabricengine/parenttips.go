// parenttips.go holds the code-side reads a parent-merge needs.
// They are a branch's tips and their relation, the paths between two commits, and the holds-work test.
// It also holds FastForwardPair, the fast-forward-only move of a pair to its upstream.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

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
	fromSHA, err := f.code.ResolveSHA(from)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: commit log from %s to %s: %w", from, to, err)
	}
	toSHA, err := f.code.ResolveSHA(to)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: commit log from %s to %s: %w", from, to, err)
	}
	shas, err := f.code.CommitsNotIn(toSHA, fromSHA)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: commit log from %s to %s: %w", from, to, err)
	}
	lines := make([]string, 0, len(shas))
	for _, sha := range shas {
		detail, err := f.code.CommitDetail(sha)
		if err != nil {
			return nil, fmt.Errorf("fabricengine: commit log from %s to %s: %w", from, to, err)
		}
		subject, _, _ := strings.Cut(detail.Message, "\n")
		lines = append(lines, sha[:shortSHALength]+" "+subject)
	}
	return lines, nil
}

// CommitMessages lists the whole message of every commit reachable from to and not from from.
// The commits come from the pair's code repository, newest first.
// A message keeps its body and trailer paragraphs.
// An empty range returns an empty slice, and a ref that does not resolve is an error naming it.
func (f *Fabric) CommitMessages(from, to string) ([]string, error) {
	fromSHA, err := f.code.ResolveSHA(from)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: commit messages from %s to %s: %w", from, to, err)
	}
	toSHA, err := f.code.ResolveSHA(to)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: commit messages from %s to %s: %w", from, to, err)
	}
	shas, err := f.code.CommitsNotIn(toSHA, fromSHA)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: commit messages from %s to %s: %w", from, to, err)
	}
	messages := make([]string, 0, len(shas))
	for _, sha := range shas {
		detail, err := f.code.CommitDetail(sha)
		if err != nil {
			return nil, fmt.Errorf("fabricengine: commit messages from %s to %s: %w", from, to, err)
		}
		messages = append(messages, detail.Message)
	}
	return messages, nil
}

// LandingCommitsBetween returns the landing commits reachable from to and not from from in the pair's code repository.
// They are keyed by the run each one's landing trailer names, each list newest first as seven-character SHA prefixes.
// A commit with no landing trailer is left out, and a ref that does not resolve is an error naming it.
func (f *Fabric) LandingCommitsBetween(from, to string) (map[string][]string, error) {
	fromSHA, err := f.code.ResolveSHA(from)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: landing commits from %s to %s: %w", from, to, err)
	}
	toSHA, err := f.code.ResolveSHA(to)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: landing commits from %s to %s: %w", from, to, err)
	}
	shas, err := f.code.CommitsNotIn(toSHA, fromSHA)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: landing commits from %s to %s: %w", from, to, err)
	}
	landings := map[string][]string{}
	for _, sha := range shas {
		detail, err := f.code.CommitDetail(sha)
		if err != nil {
			return nil, fmt.Errorf("fabricengine: landing commits from %s to %s: %w", from, to, err)
		}
		if run := trailerValue(detail.Message, fabriclayout.LandingTrailerKey); run != "" {
			landings[run] = append(landings[run], sha[:shortSHALength])
		}
	}
	return landings, nil
}

// ErrBranchUnresolved marks a FirstParentCommits error whose branch resolves to no commit.
var ErrBranchUnresolved = errors.New("the branch resolves to no commit")

// ErrCommitUnresolved marks a FirstParentCommits error whose since commit resolves to no commit.
var ErrCommitUnresolved = errors.New("the commit resolves to no commit")

// FirstParentCommit is one commit of a branch's first-parent history with its first parent.
type FirstParentCommit struct {
	// SHA is the commit's full SHA.
	SHA string
	// Parent is the full SHA of the commit's first parent, empty for a root commit.
	Parent string
}

// FirstParentCommits returns the commits of branch's first-parent history newer than since, newest first.
// branch and since are each resolved to a commit in the pair's code repository.
// Each may be a branch, a remote-tracking ref or a SHA.
// The result is true when the walk met since, and holds the commits before it.
// The walk stops after limit+1 commits it has not met since in, so a longer range returns limit+1 commits and false.
// A history that ends without meeting since returns false with every commit it holds.
// A branch or since that resolves to no commit is an error wrapping ErrBranchUnresolved or ErrCommitUnresolved.
func (f *Fabric) FirstParentCommits(branch, since string, limit int) ([]FirstParentCommit, bool, error) {
	tip, err := f.code.ResolveSHA(branch)
	if err != nil {
		return nil, false, fmt.Errorf("fabricengine: first-parent commits of %q: %w: %v", branch, ErrBranchUnresolved, err)
	}
	sinceSHA, err := f.code.ResolveSHA(since)
	if err != nil {
		return nil, false, fmt.Errorf("fabricengine: first-parent commits since %q: %w: %v", since, ErrCommitUnresolved, err)
	}
	history, err := f.code.Log(tip, gitrepo.LogQuery{FirstParent: true, Limit: limit + 1})
	if err != nil {
		return nil, false, fmt.Errorf("fabricengine: first-parent commits of %q: %w", branch, err)
	}
	var commits []FirstParentCommit
	for _, entry := range history {
		if entry.SHA == sinceSHA {
			return commits, true, nil
		}
		commit := FirstParentCommit{SHA: entry.SHA}
		if len(entry.Parents) > 0 {
			commit.Parent = entry.Parents[0]
		}
		commits = append(commits, commit)
	}
	return commits, false, nil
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
