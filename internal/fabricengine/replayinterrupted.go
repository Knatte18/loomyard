// replayinterrupted.go keeps the tip a by-entry board replay starts from under a local tag while it is needed.
// It also puts back the commits that a replay whose process died, or whose move failed, left under such a tag.

package fabricengine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// interruptedReplayTagPrefix is the prefix of the local tag that keeps a board replay's starting tip while it runs.
	interruptedReplayTagPrefix = setAsideTagPrefix + "interrupted-replay/"
	// noReplayBase stands in the tag's name for the base of a replay whose two sides share no commit.
	noReplayBase = "none"
)

// interruptedReplay is a starting tip that a replay no longer running left under its tag.
type interruptedReplay struct {
	tag string
	// base is the commit the replay counted its commits from, empty when its two sides shared none.
	base string
	tip  string
}

// interruptedReplayTag returns the name of the tag that keeps tip, the start of a replay of the commits past base.
func interruptedReplayTag(base, tip string) string {
	return interruptedReplayTagPrefix + cmp.Or(base, noReplayBase) + "/" + tip[:fabriclayout.ArchiveTagSHALen]
}

// runReplayKeep tags SHA, the tip the replay of the checkout at the action's Path starts from.
// The tag's name also holds Base.
func runReplayKeep(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	repo := env.reader.repo(action.Path)
	tag := interruptedReplayTag(action.Base, action.SHA)
	_, found, err := repo.RefObject("refs/tags/" + tag)
	if err == nil && !found {
		err = repo.CreateTag(tag, action.SHA)
	}
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("keep the board's tip %s under the tag %s while it is replayed: %w", action.SHA, tag, err)
	}
	return fabriccore.Produced{}, nil
}

// runReplayRelease drops the tag that keeps SHA, the tip the replay of the checkout at the action's Path started from.
// A Guarded release keeps the tag, and returns an error naming it, unless the branch or a restore's tag holds SHA.
func runReplayRelease(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	repo := env.reader.repo(action.Path)
	tag := interruptedReplayTag(action.Base, action.SHA)
	if action.Guarded {
		held, err := startingTipHeld(repo, action.SHA)
		if err != nil || !held {
			return fabriccore.Produced{}, errors.Join(err,
				fmt.Errorf("the board's starting tip %s stays under the tag %s, and the next board pull or push puts its commits back", action.SHA, tag))
		}
	}
	return fabriccore.Produced{}, dropLocalTag(repo, tag, action.SHA)
}

// startingTipHeld reports whether repo's branch or the tag of a refused restore holds tip.
func startingTipHeld(repo *gitrepo.Repo, tip string) (bool, error) {
	if held, err := repo.IsAncestor(tip, "HEAD"); err != nil || held {
		return held, err
	}
	_, found, err := repo.RefObject("refs/tags/" + fabriccore.SetAsideTagName(setAsideTagPrefix, restoreFailedSlug, tip))
	return found, err
}

// keptByReplayTag reports whether the tag of an interrupted replay in repo is read to keep tip.
func keptByReplayTag(repo *gitrepo.Repo, tip string) bool {
	interrupted, err := interruptedReplays(repo)
	return err == nil && slices.ContainsFunc(interrupted, func(replay interruptedReplay) bool { return replay.tip == tip })
}

// dropLocalTag deletes tag, which names sha, in repo's repository, and does nothing when no such tag exists.
// Git refuses the delete when the tag no longer names sha.
func dropLocalTag(repo *gitrepo.Repo, tag, sha string) error {
	if _, found, err := repo.RefObject("refs/tags/" + tag); err != nil || !found {
		return err
	}
	commonDir, err := repo.CommonDir()
	if err != nil {
		return fmt.Errorf("drop the tag %s: %w", tag, err)
	}
	if _, err := gitexec.Run([]string{"update-ref", "-d", "refs/tags/" + tag, sha}, commonDir); err != nil {
		return fmt.Errorf("drop the tag %s: %w", tag, err)
	}
	return nil
}

// leftByReplay reports whether an ended replay may have left a tag in repo:
// that of its starting tip, or that of a move of the checked-out branch.
func leftByReplay(repo *gitrepo.Repo) (bool, error) {
	interrupted, err := interruptedReplays(repo)
	if err != nil || len(interrupted) > 0 {
		return err == nil, err
	}
	marks, err := halfMoveMarks(repo)
	return len(marks) > 0, err
}

// interruptedReplays lists the starting tips that board replays left under a tag in repo.
// Without the board's locks held, one of them may belong to a replay that still runs.
func interruptedReplays(repo *gitrepo.Repo) ([]interruptedReplay, error) {
	refs, err := repo.ForEachRef("refs/tags/" + interruptedReplayTagPrefix)
	if err != nil {
		return nil, fmt.Errorf("list the tags of interrupted board replays: %w", err)
	}
	var interrupted []interruptedReplay
	for _, ref := range refs {
		tag := strings.TrimPrefix(ref.Name, "refs/tags/")
		tip, ok := ref.Commit()
		if !ok {
			return nil, fmt.Errorf("the tag %s of an interrupted board replay names no commit", tag)
		}
		base, _, _ := strings.Cut(strings.TrimPrefix(tag, interruptedReplayTagPrefix), "/")
		if base == noReplayBase {
			base = ""
		}
		interrupted = append(interrupted, interruptedReplay{tag: tag, base: base, tip: tip})
	}
	return interrupted, nil
}

// putBackBeforePull puts back the commits a dead process's replay left under a tag.
// It takes no lock without the tag of a replay's starting tip or of an unfinished branch move.
// With either it waits for the board's push lock and write lock until ctx ends,
// and it fails while files of an unfinished move are uncommitted.
func (b *Bolt) putBackBeforePull(ctx context.Context, rec *Mutations) error {
	repo := newSnapshotReader("", nil).repo(b.path)
	if left, err := leftByReplay(repo); err != nil || !left {
		return err
	}
	pushLockPath, err := repo.PushLockPath()
	if err != nil {
		return err
	}
	writeLockPath, err := BoltLockPath(b.path, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return err
	}
	pushLock, writeLock, err := acquirePushAndWriteLocks(ctx, pushLockPath, writeLockPath)
	if err != nil {
		return err
	}
	defer func() {
		_ = writeLock.Release()
		_ = pushLock.Release()
	}()
	return b.putBackHeld(repo, rec)
}

// putBackBeforePush puts back the commits a dead process's replay left under a tag.
// It takes no lock without the tag of a replay's starting tip or of an unfinished branch move.
// With either it waits for the board's push lock until ctx ends, and a held write lock reports a deferral.
// It fails while files of an unfinished move are uncommitted.
func (b *Bolt) putBackBeforePush(ctx context.Context, rec *Mutations) (deferred bool, err error) {
	repo := newSnapshotReader("", nil).repo(b.path)
	if left, err := leftByReplay(repo); err != nil || !left {
		return false, err
	}
	pushLockPath, err := repo.PushLockPath()
	if err != nil {
		return false, err
	}
	writeLockPath, err := BoltLockPath(b.path, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return false, err
	}
	pushLock, err := acquireHookedLock(ctx, pushLockPath)
	if err != nil {
		return false, fmt.Errorf("fabricengine: acquire push lock: %w", err)
	}
	defer func() { _ = pushLock.Release() }()
	writeLock, held, err := lock.TryAcquireWriteLock(writeLockPath)
	if err != nil {
		return false, fmt.Errorf("fabricengine: acquire board write lock: %w", err)
	}
	if !held {
		return true, nil
	}
	defer func() { _ = writeLock.Release() }()
	return false, b.putBackHeld(repo, rec)
}

// refuseHalfMovedBoard refuses the board checkout at path while it may hold the files of an unfinished branch move.
// own are the files the caller wrote itself, relative to path, and they alone never refuse.
// repo is the handle on path.
func refuseHalfMovedBoard(repo *gitrepo.Repo, path string, own []string) error {
	if err := refuseChangedStartingTip(repo, path, own); err != nil {
		return err
	}
	return refuseHalfMoved(repo, path, own)
}

// refuseChangedStartingTip refuses a board on an interrupted replay's starting tip that holds an uncommitted file.
// The board is the checkout at path.
// Git writes the files of a move before it moves the branch.
// A commit of such a file, which may be half of a move, would revert the local commits.
// own are the files the caller wrote itself, relative to path, and they alone never refuse.
// repo is the handle on path.
func refuseChangedStartingTip(repo *gitrepo.Repo, path string, own []string) error {
	interrupted, err := interruptedReplays(repo)
	if err != nil || len(interrupted) == 0 {
		return err
	}
	head, err := repo.CurrentSHA()
	if err != nil {
		return err
	}
	index := slices.IndexFunc(interrupted, func(replay interruptedReplay) bool { return replay.tip == head })
	if index < 0 {
		return nil
	}
	changed, err := repo.WorktreeChangedFiles()
	if err != nil {
		return fmt.Errorf("read the uncommitted files of the board checkout: %w", err)
	}
	changed = slices.DeleteFunc(changed, func(file string) bool { return slices.Contains(own, file) })
	if len(changed) == 0 {
		return nil
	}
	slices.Sort(changed)
	return fmt.Errorf("a board replay in %s ended early, and the branch stands on its starting tip, kept under the tag %s, with uncommitted files: %s; "+
		"way forward: check each, restore those that hold a half-made move with `git -C %s restore --staged --worktree -- <files>`, "+
		"commit those that are a write of their own with git, then run the verb again",
		path, interrupted[index].tag, strings.Join(changed, " "), path)
}

// putBackHeld puts back the commits of every interrupted replay.
// Its caller holds the board's push and write locks.
// It first commits the uncommitted files a registered replayer claims, which the dead process may have half applied.
// It commits and puts back nothing, and returns an error, while the board may hold files of an unfinished branch move.
// An error of commits that are not put back names the tag that still keeps them.
func (b *Bolt) putBackHeld(repo *gitrepo.Repo, rec *Mutations) error {
	if err := refuseHalfMovedBoard(repo, b.path, nil); err != nil {
		return err
	}
	if err := settleHalfMoves(repo, b.path); err != nil {
		return err
	}
	interrupted, err := interruptedReplays(repo)
	if err != nil || len(interrupted) == 0 {
		return err
	}
	leftover, err := claimedUncommitted(repo)
	if err != nil {
		return err
	}
	if len(leftover) > 0 {
		sha, committed, err := commitBoardPaths(repo, fabriccore.BoltLeftoverCommitMessage, leftover)
		if err != nil {
			return fmt.Errorf("commit the files an interrupted board replay left in %s: %w", b.path, err)
		}
		if committed {
			rec.Append(fabriclayout.KindCommitCreated, b.path, sha)
		}
	}
	for _, replay := range interrupted {
		if err := b.putBack(repo, rec, replay); err != nil {
			return fmt.Errorf("a board replay in %s ended early and left its local commits under the tag %s, and they could not be put back; "+
				"way forward: bring the commits of `git -C %s log HEAD..%s` onto the board, delete the tag with `git -C %s tag -d %s`, then run the verb again: %w",
				b.path, replay.tag, b.path, replay.tag, b.path, replay.tag, err)
		}
		logger.Warn("fabricengine: the local commits of an interrupted board replay were put back", "path", b.path, "tip", replay.tip)
	}
	return nil
}

// putBack replays the commits of interrupted onto the board's tip and drops its tag.
// The board's tip is left as it was on an error, and the tag then stays.
func (b *Bolt) putBack(repo *gitrepo.Repo, rec *Mutations, interrupted interruptedReplay) error {
	head, err := repo.CurrentSHA()
	if err != nil {
		return err
	}
	held, err := repo.IsAncestor(interrupted.tip, head)
	if err != nil {
		return err
	}
	if !held {
		upstream, err := repo.UpstreamSHA()
		if errors.Is(err, gitrepo.ErrNoUpstream) {
			upstream, err = head, nil
		}
		if err != nil {
			return err
		}
		local, err := repo.CommitsNotIn(interrupted.tip, cmp.Or(interrupted.base, head))
		if err != nil {
			return err
		}
		location, ended, err := b.endedByOrigin(repo, interrupted.tip, upstream, local, "")
		if err != nil {
			return err
		}
		landed, err := landedCommits(repo, interrupted.base, head, local)
		if err != nil {
			return err
		}
		_, outcome, err := runReplay(rec, location, fabriccore.ReplayFacts{
			Store: fabriccore.StoreBolt, Dir: b.path, Upstream: head, Base: interrupted.base, Tip: interrupted.tip, Landed: landed, Ended: ended,
		})
		if err != nil {
			return err
		}
		b.reportReplay(rec, outcome)
	}
	return dropLocalTag(repo, interrupted.tag, interrupted.tip)
}

// landedCommits returns the commits of local of which the history of head past base already holds a copy.
// An empty base stands for the whole history.
// A copy has the original's message and author, date included, and changes no path the original leaves alone.
func landedCommits(repo *gitrepo.Repo, base, head string, local []string) ([]string, error) {
	var history []string
	var err error
	if base == "" {
		history, err = repo.AncestorSHAs(head)
	} else {
		history, err = repo.CommitsNotIn(head, base)
	}
	if err != nil {
		return nil, err
	}
	details := make(map[string]gitrepo.CommitDetail, len(history))
	for _, sha := range history {
		if details[sha], err = repo.CommitDetail(sha); err != nil {
			return nil, err
		}
	}
	var landed []string
	for _, commit := range local {
		original, err := repo.CommitDetail(commit)
		if err != nil {
			return nil, err
		}
		for _, sha := range history {
			if !mayBeCopy(original, details[sha]) {
				continue
			}
			same, err := sameAuthor(repo, commit, sha)
			if err != nil {
				return nil, err
			}
			if same {
				landed = append(landed, commit)
				break
			}
		}
	}
	return landed, nil
}

// mayBeCopy reports whether candidate has original's message and changes some path, none that original leaves alone.
func mayBeCopy(original, candidate gitrepo.CommitDetail) bool {
	return strings.TrimRight(candidate.Message, "\n") == strings.TrimRight(original.Message, "\n") &&
		len(candidate.Paths) > 0 &&
		!slices.ContainsFunc(candidate.Paths, func(path string) bool { return !slices.Contains(original.Paths, path) })
}

// sameAuthor reports whether the commits a and b have one author, date included.
func sameAuthor(repo *gitrepo.Repo, a, b string) (bool, error) {
	first, err := repo.AuthorOf(a)
	if err != nil {
		return false, err
	}
	second, err := repo.AuthorOf(b)
	return first == second, err
}

// heldBackPush records a push of the board that never started, and returns what the push then returns.
// A nil cause defers it to the next push, and any other cause fails it.
func (b *Bolt) heldBackPush(rec *Mutations, opts SyncOptions, cause error) error {
	repo := newSnapshotReader("", nil).repo(b.path)
	branch, _, err := repo.HeadRef()
	if err != nil {
		return errors.Join(cause, err)
	}
	job := &pushJob{rec: rec, hubPath: filepath.Dir(b.path), side: fabriclayout.RepoBolt, path: b.path, opts: opts, repo: repo, branch: branch}
	switch {
	case cause == nil:
		return job.deferral()
	case callEnded(cause):
		return job.fail(fabriclayout.PushFailureTransport, cause, nil, nil, "")
	default:
		return job.fail(fabriclayout.PushFailureOther, cause, nil, nil, "")
	}
}
