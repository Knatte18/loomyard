// codetipsettle.go holds the owner's side of a code tip origin lacks.
// It fetches a pair's tips or a worktree's records.
// It classes a failed fetch as local or as origin's.
// It also returns a run to its previous transition when the tip is given up.

package fabricengine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// ErrFetchFailedLocally marks a fetch that failed while origin answered, so its cause lies in the local repository.
var ErrFetchFailedLocally = errors.New("origin answers, so the fetch failed in the local repository")

// FetchPairTips fetches the code branch and the records branch of the pair at pair from origin.
// A reader of origin's fetched refs, such as OriginCodeTip, then sees what origin holds now.
// A records store whose origin layout cannot be read is an error naming the refspecs to restore, with nothing fetched.
// A fetch that fails while origin answers, other than on its transport, is an error wrapping ErrFetchFailedLocally.
// That error names each local ref whose tip does not read.
func FetchPairTips(pair *lymcwd.Location) error {
	if err := FetchRecords(pair); err != nil {
		return err
	}
	if err := gitrepo.New(pair.WorktreePath()).Fetch(); err != nil {
		return fmt.Errorf("fetch the code branch of the pair at %s: %w", pair.WorktreePath(), fetchFailure(pair.WorktreePath(), err))
	}
	return nil
}

// FetchRecords fetches the records store of the worktree at l from origin, the prime's own when l is the prime.
// A records store whose origin layout cannot be read is an error naming the refspecs to restore, with nothing fetched;
// a raw fetch there would fetch nothing and succeed.
// A fetch that fails while origin answers, other than on its transport, is an error wrapping ErrFetchFailedLocally.
// That error names each local ref whose tip does not read.
func FetchRecords(l *lymcwd.Location) error {
	recordsDir := RecordsWorktree(l)
	if _, err := originNamespaceAt(recordsDir); err != nil {
		return err
	}
	if err := gitrepo.New(recordsDir).Fetch(); err != nil {
		return fmt.Errorf("fetch the records branch of the worktree at %s: %w", l.WorktreePath(), fetchFailure(recordsDir, err))
	}
	return nil
}

// fetchFailure returns the error of a fetch in dir that failed with fetchErr.
// A fetch that failed on its transport, as one that timed out, stalled or lost its connection, is returned as it is.
// Any other fetch folds git's exit into its message and names no cause.
// Origin is therefore asked once more, to tell a local cause from an unreachable origin.
// When origin answers, the error wraps ErrFetchFailedLocally and names each local ref whose tip commit does not read.
// A hard crash can leave such a ref, its object file empty.
// An origin that does not answer leaves fetchErr as it is.
func fetchFailure(dir string, fetchErr error) error {
	if gitexec.IsTransportFailure(fetchErr) || errors.Is(fetchErr, gitrepo.ErrFetchTransport) {
		return fetchErr
	}
	if _, err := gitexec.Run([]string{"ls-remote", originRemoteName, "HEAD"}, dir); err != nil {
		return fetchErr
	}
	unreadable, err := unreadableTips(dir)
	if err != nil {
		return fmt.Errorf("%w: %w; the local refs could not be read: %v; run `git -C %s fsck` to find the cause", ErrFetchFailedLocally, fetchErr, err, dir)
	}
	if len(unreadable) == 0 {
		return fmt.Errorf("%w: %w; run `git -C %s fsck` to find the cause", ErrFetchFailedLocally, fetchErr, dir)
	}
	return fmt.Errorf("%w: %w; %s; move each such ref to its last intact commit with `git -C %s update-ref <ref> <commit>`, and `git -C %s fsck` names every corrupt object",
		ErrFetchFailedLocally, fetchErr, strings.Join(unreadable, "; "), dir, dir)
}

// unreadableTips names each local branch and remote-tracking ref in dir whose tip commit does not read, with git's error.
func unreadableTips(dir string) ([]string, error) {
	out, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", "refs/remotes"}, dir)
	if err != nil {
		return nil, err
	}
	readErrs := map[string]error{}
	var unreadable []string
	for line := range strings.Lines(out) {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		readErr, read := readErrs[sha]
		if !read {
			_, readErr = gitexec.Run([]string{"cat-file", "commit", sha}, dir)
			readErrs[sha] = readErr
		}
		if readErr != nil {
			unreadable = append(unreadable, fmt.Sprintf("the tip of %s, %s, does not read: %v", ref, sha, readErr))
		}
	}
	return unreadable, nil
}

// ReturnToPreviousTransition gives up the code tip the last transition of slug names.
// It fetches the pair's records branch.
// On origin's ref it finds the newest commit whose Run-Transition names slug, and the previous such commit.
// It skips the records commits that mark no transition.
// It commits, in the pair's records worktree, the run's status as that previous transition left it.
// The commit's Warp-SHA is the previous transition's, never the pair's code HEAD.
// The commit carries a Run-Transition trailer.
// It reports false, committing nothing, when origin's records branch holds fewer than two transitions of slug:
// the first transition names the tip the pair was made at, so nothing earlier can stand in.
// It pushes nothing.
// A records store whose origin layout cannot be read is an error naming the refspecs to restore, with nothing fetched.
func ReturnToPreviousTransition(pair *lymcwd.Location, slug string) (returned bool, err error) {
	recordsDir := RecordsWorktree(pair)
	if _, err := originNamespaceAt(recordsDir); err != nil {
		return false, err
	}
	repo := gitrepo.New(recordsDir)
	if err := repo.Fetch(); err != nil {
		return false, fmt.Errorf("fetch the records branch of %q: %w", slug, err)
	}
	upstream, hasUpstream, err := upstreamSHAAt(recordsDir)
	if err != nil || !hasUpstream {
		return false, err
	}
	commits, err := repo.Log(upstream, gitrepo.LogQuery{FirstParent: true})
	if err != nil {
		return false, fmt.Errorf("read the records history of %q at %s: %w", slug, upstream, err)
	}
	var transitions []gitrepo.LogCommit
	for _, commit := range commits {
		if trailerValue(commit.Message, fabriclayout.TransitionTrailerKey) != slug {
			continue
		}
		transitions = append(transitions, commit)
		if len(transitions) == 2 {
			break
		}
	}
	if len(transitions) < 2 {
		return false, nil
	}
	previous := transitions[1]
	previousTip := trailerValue(previous.Message, fabriclayout.WarpSHATrailerKey)
	if previousTip == "" {
		return false, fmt.Errorf("the previous transition %s of %q names no code tip", previous.SHA, slug)
	}

	status, found, err := statusAtCommit(pair, recordsDir, previous.SHA, slug)
	if err != nil {
		return false, err
	}
	if !found {
		return false, fmt.Errorf("the previous transition %s of %q holds no status record", previous.SHA, slug)
	}
	statusPath := shedrun.StatusFile(pair, slug)
	if err := state.WriteJSON(statusPath, shedrun.StatusLock(pair, slug), status); err != nil {
		return false, fmt.Errorf("write the status of %q as the previous transition left it: %w", slug, err)
	}
	statusRel, err := filepath.Rel(pair.AnchorPath(), statusPath)
	if err != nil {
		return false, fmt.Errorf("place the status path of %q under its anchor: %w", slug, err)
	}

	message := appendTrailerLine(appendWarpSHATrailer(slug+": return to the previous transition", previousTip), fabriclayout.TransitionTrailerKey, slug)
	_, committed, err := CommitAnchoredPaths(NewMutations(pair.HubPath), pair, []string{statusRel}, message, SyncOptions{})
	if err != nil {
		return false, fmt.Errorf("commit the return of %q to its previous transition: %w", slug, err)
	}
	if !committed {
		return false, fmt.Errorf("the status of %q already equals the previous transition's, so the return committed nothing", slug)
	}
	return true, nil
}

// statusAtCommit reads the run record of slug at the records commit sha of the repository at recordsDir.
// found is false when the commit holds none.
func statusAtCommit(pair *lymcwd.Location, recordsDir, sha, slug string) (status shedengine.Status, found bool, err error) {
	names, err := RepoWiredNames(pair)
	if err != nil {
		return shedengine.Status{}, false, fmt.Errorf("load the fabric config: %w", err)
	}
	anchor, err := treeAnchor(recordsDir, sha, names, pair.AnchorRel)
	if err != nil {
		return shedengine.Status{}, false, err
	}
	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		return shedengine.Status{}, false, err
	}
	data, err := showFile(recordsDir, sha, path.Join(filepath.ToSlash(anchor), statusRel))
	if err != nil {
		return shedengine.Status{}, false, fmt.Errorf("read the status of %q at %s: %w", slug, sha, err)
	}
	if data == nil {
		return shedengine.Status{}, false, nil
	}
	status, err = shedengine.ParseStatusTolerant(data)
	if err != nil {
		return shedengine.Status{}, false, fmt.Errorf("parse the status of %q at %s: %w", slug, sha, err)
	}
	return status, true, nil
}
