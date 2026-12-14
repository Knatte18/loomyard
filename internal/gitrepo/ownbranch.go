// ownbranch.go holds the plumbing that acts on a named ref, a named tree or a named index file and follows no HEAD:
// a compare-and-swap ref move, tree and index reads and writes, a staged merge's entries,
// and the leased push of a caller that holds the repository's push locks.

package gitrepo

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ErrRefMoved is matched with errors.Is against the error UpdateRefFrom returns.
// It means the ref no longer holds the old value.
var ErrRefMoved = errors.New("gitrepo: the ref moved since its old value was read")

// IndexStage is one entry of an index file or of a conflicted merge.
type IndexStage struct {
	// Mode is the entry's file mode in git's octal form, such as "100644".
	Mode string
	// Object is the entry's object name.
	Object string
	// Stage is 0 for a merged entry, and 1, 2 or 3 for the base, our and their side of a conflict.
	Stage int
	// Path is the entry's slash-separated path relative to the checkout root.
	Path string
}

// MergeTreeResult is the outcome of merging two commits without touching a worktree or an index.
type MergeTreeResult struct {
	// Tree is the merged tree; on a conflicted merge it holds each conflicted file with its conflict markers.
	Tree string
	// Clean reports whether the merge had no conflicts.
	Clean bool
	// Stages holds the conflicted paths' entries in git's order, and is empty on a clean merge.
	Stages []IndexStage
}

// UpdateRefFrom moves ref from oldSHA to newSHA by compare-and-swap, with reason as the reflog message.
// ref is a full ref name and oldSHA a full object name.
// A ref that holds another value answers ErrRefMoved with git's message, and stays as it is.
func (r *Repo) UpdateRefFrom(ref, newSHA, oldSHA, reason string) error {
	if strings.HasPrefix(ref, "-") || !validSHA(newSHA) || !validSHA(oldSHA) || len(oldSHA) != hex.EncodedLen(len(plumbing.ZeroHash)) {
		return ErrInvalidSHA
	}
	_, err := r.runChecked("update-ref", "-m", reason, ref, newSHA, oldSHA)
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &gitErr) && strings.Contains(gitErr.Stderr, "cannot lock ref") && strings.Contains(gitErr.Stderr, "but expected"):
		return fmt.Errorf("gitrepo: update-ref %s: %w: %s", ref, ErrRefMoved, strings.TrimSpace(gitErr.Stderr))
	default:
		return fmt.Errorf("gitrepo: update-ref %s in %s: %w", ref, r.path, err)
	}
}

// WriteTreeFromIndex writes the checkout's own index as a tree object and returns the tree's SHA.
func (r *Repo) WriteTreeFromIndex() (string, error) {
	stdout, err := r.runChecked("write-tree")
	if err != nil {
		return "", fmt.Errorf("gitrepo: write-tree in %s: %w", r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// ReadTreeReset makes the index hold tree, and the worktree too when worktree is true.
// It discards what the index held, and with worktree set the uncommitted changes of the paths it rewrites.
func (r *Repo) ReadTreeReset(tree string, worktree bool) error {
	if !validSHA(tree) {
		return ErrInvalidSHA
	}
	args := []string{"read-tree", "--reset"}
	if worktree {
		args = append(args, "-u")
	}
	if _, err := r.runChecked(append(args, tree)...); err != nil {
		return fmt.Errorf("gitrepo: read-tree --reset %s in %s: %w", tree, r.path, err)
	}
	return nil
}

// ReadTreeMove moves the index and the worktree from the tree from to the tree to, keeping the uncommitted changes.
// It changes nothing and returns git's error when the move would overwrite one.
func (r *Repo) ReadTreeMove(from, to string) error {
	if !validSHA(from) || !validSHA(to) {
		return ErrInvalidSHA
	}
	// read-tree takes a file whose timestamps alone changed for an uncommitted change until the index is refreshed.
	if _, err := r.runChecked("update-index", "-q", "--refresh"); err != nil {
		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) {
			return fmt.Errorf("gitrepo: refresh the index of %s: %w", r.path, err)
		}
	}
	if _, err := r.runChecked("read-tree", "-m", "-u", from, to); err != nil {
		return fmt.Errorf("gitrepo: read-tree -m %s %s in %s: %w", from, to, r.path, err)
	}
	return nil
}

// StageIntoIndex stages every change under pathspecs into the index file indexFile.
// It leaves the checkout's own index alone.
// An empty pathspecs stages nothing.
func (r *Repo) StageIntoIndex(indexFile string, pathspecs []string) error {
	if len(pathspecs) == 0 {
		return nil
	}
	if _, err := r.runCheckedEnv(indexFileEnv(indexFile), append([]string{"add", "-A", "--"}, pathspecs...)...); err != nil {
		return fmt.Errorf("gitrepo: stage into the index %s: %w", indexFile, err)
	}
	return nil
}

// StageUpdateIntoIndex stages, into the index file indexFile, the changes of the tracked files under pathspecs.
// It adds no untracked file and leaves the checkout's own index alone.
// An empty pathspecs covers the directory the handle runs in.
func (r *Repo) StageUpdateIntoIndex(indexFile string, pathspecs []string) error {
	if len(pathspecs) == 0 {
		pathspecs = []string{"."}
	}
	if _, err := r.runCheckedEnv(indexFileEnv(indexFile), append([]string{"add", "-u", "--"}, pathspecs...)...); err != nil {
		return fmt.Errorf("gitrepo: stage tracked changes into the index %s: %w", indexFile, err)
	}
	return nil
}

// HasUnmergedEntries reports whether the checkout's own index holds an entry of an unresolved conflict.
// It reads the index alone and runs no filter.
func (r *Repo) HasUnmergedEntries() (bool, error) {
	stdout, err := r.runChecked("ls-files", "--unmerged", "-z")
	if err != nil {
		return false, fmt.Errorf("gitrepo: list the unmerged entries of %s: %w", r.path, err)
	}
	return stdout != "", nil
}

// IndexGitlinks returns, sorted, the gitlink paths under pathspecs in the index file indexFile.
// An empty pathspecs covers the whole index.
func (r *Repo) IndexGitlinks(indexFile string, pathspecs []string) ([]string, error) {
	stdout, err := r.runCheckedEnv(indexFileEnv(indexFile), append([]string{"ls-files", "-s", "-z", "--"}, pathspecs...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the index %s: %w", indexFile, err)
	}
	entries, err := parseIndexStages(nulFields(stdout))
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if entry.Mode == gitlinkMode {
			paths = append(paths, entry.Path)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// MergeTreeStages merges the commits ours and theirs without touching the index or the worktree.
// A conflicted merge is not an error: the result then holds the conflicted paths' entries.
func (r *Repo) MergeTreeStages(ours, theirs string) (MergeTreeResult, error) {
	if !validSHA(ours) || !validSHA(theirs) {
		return MergeTreeResult{}, ErrInvalidSHA
	}
	stdout, err := r.runChecked("merge-tree", "--write-tree", "-z", "--no-messages", ours, theirs)
	var gitErr *gitexec.GitError
	if err != nil && !(errors.As(err, &gitErr) && gitErr.ExitCode == 1) {
		return MergeTreeResult{}, fmt.Errorf("gitrepo: merge-tree %s %s in %s: %w", ours, theirs, r.path, err)
	}
	records := nulFields(stdout)
	if len(records) == 0 || !validSHA(records[0]) {
		return MergeTreeResult{}, fmt.Errorf("gitrepo: merge-tree %s %s in %s: unexpected output %q", ours, theirs, r.path, stdout)
	}
	stages, parseErr := parseIndexStages(records[1:])
	if parseErr != nil {
		return MergeTreeResult{}, parseErr
	}
	return MergeTreeResult{Tree: records[0], Clean: err == nil, Stages: stages}, nil
}

// parseIndexStages parses records of the form "<mode> <object> <stage>\t<path>".
func parseIndexStages(records []string) ([]IndexStage, error) {
	var stages []IndexStage
	for _, record := range records {
		info, path, found := strings.Cut(record, "\t")
		fields := strings.Fields(info)
		if !found || len(fields) != 3 {
			return nil, fmt.Errorf("gitrepo: unexpected index entry %q", record)
		}
		stage, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("gitrepo: unexpected index entry %q: %w", record, err)
		}
		stages = append(stages, IndexStage{Mode: fields[0], Object: fields[1], Stage: stage, Path: path})
	}
	return stages, nil
}

// UpdateIndexInfo replaces, in the checkout's own index, the entry of each path in stages with that path's stages.
// A path given its conflict stages keeps no merged entry.
func (r *Repo) UpdateIndexInfo(stages []IndexStage) error {
	if len(stages) == 0 {
		return nil
	}
	var removals, additions strings.Builder
	removed := map[string]bool{}
	for _, stage := range stages {
		if !validSHA(stage.Object) {
			return ErrInvalidSHA
		}
		if !removed[stage.Path] {
			removed[stage.Path] = true
			fmt.Fprintf(&removals, "0 %s\t%s\x00", plumbing.ZeroHash, stage.Path)
		}
		fmt.Fprintf(&additions, "%s %s %d\t%s\x00", stage.Mode, stage.Object, stage.Stage, stage.Path)
	}
	if _, err := r.runCheckedStdin(removals.String()+additions.String(), "update-index", "-z", "--index-info"); err != nil {
		return fmt.Errorf("gitrepo: update-index --index-info in %s: %w", r.path, err)
	}
	return nil
}

// UpdateRemoteBranchLeasedUnderHeldLocks moves the origin ref ns maps branch to on remote to sha.
// The move is a force-with-lease on expectSHA, for a caller that holds the push round lock and the remote-refs lock.
// It takes neither lock: it sends one git push of its own and then writes the branch's tracking ref.
// Its arguments and errors are those of a leased update.
// An empty expectSHA leases on the branch's absence.
// A branch that no longer sits at expectSHA is ErrLeaseRejected.
// A refusal for want of authentication or permission wraps ErrPushAuthRefused.
// A failed tracking-ref write is logged, not returned, since the remote has already moved.
func (r *Repo) UpdateRemoteBranchLeasedUnderHeldLocks(remote, branch, sha, expectSHA string, ns RefNamespace) error {
	if !validSHA(sha) || (expectSHA != "" && !validSHA(expectSHA)) {
		return ErrInvalidSHA
	}
	dest, err := r.resolvePushDestination(remote, branch, ns)
	if err != nil {
		return err
	}
	remoteRef := ns.Branch(branch)
	if _, err := r.runChecked("push", "--force-with-lease="+remoteRef+":"+expectSHA, dest.url, sha+":"+remoteRef); err != nil {
		return leasedPushError(err, expectSHA)
	}
	r.traceLandedPush(dest, sha)
	if dest.trackingRef != "" {
		if err := r.moveTrackingRef(dest.trackingRef, sha, false); err != nil {
			logger.Warn("gitrepo: push landed but its tracking ref was not recorded", "branch", dest.branch, "trackingRef", dest.trackingRef, "error", err)
		}
	}
	return nil
}

// CommonDirLockFiles returns the names of the lock files and the queue directory a fetch or push opens.
// The names are relative to a common git dir.
func CommonDirLockFiles() []string {
	return []string{RemoteRefsLockFileName, pushRoundLockFileName, pushRoundDirName}
}
