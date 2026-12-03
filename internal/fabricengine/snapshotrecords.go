// snapshotrecords.go holds the exported read-only reads of another pair's records, each through a snapshot reader:
// the slug's archive and set-aside tags with their files, one file of a records branch, a branch's upstream,
// and a snapshot of a live pair's records branch at its tip.
// None of them writes a branch, a tag or a remote-tracking ref; a commit only origin holds is fetched by its SHA alone.

package fabricengine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrRecordsTipUnreadable marks a pair whose records branch tip cannot be read.
// The branch is absent where the read looks, or origin cannot be asked or fetched from.
// A standing pair whose task branch cannot be read is marked too.
// PairRecordsSnapshot returns an error wrapping it.
var ErrRecordsTipUnreadable = errors.New("fabricengine: the records branch tip cannot be read")

// RecordsSnapshot is the content of a pair's records branch at one tip.
type RecordsSnapshot struct {
	// Branch is the records branch read.
	Branch string
	// Tip is the commit the files were read at.
	Tip string
	// FromOrigin reports that the tip is origin's, read because the pair stands on no worktree here.
	FromOrigin bool
	// Files holds each file read, keyed by its slash path relative to the anchor the branch records.
	Files map[string][]byte
}

// PairRecordsSnapshot reads files and whole directories of slug's records branch at one tip.
// It reads the local branch's tip when slug's pair stands on a worktree here, and origin's tip otherwise;
// an origin tip the records repository lacks is fetched by its SHA, writing no branch, tag or remote-tracking ref.
// files and dirs are slash paths relative to the anchor the branch records at that tip.
// A file the tip lacks is left out, and a directory contributes every regular file under it.
// A tip that cannot be read, locally or at origin, is an error wrapping ErrRecordsTipUnreadable.
func (t *Topology) PairRecordsSnapshot(l *lymcwd.Location, slug string, files, dirs []string) (RecordsSnapshot, error) {
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return RecordsSnapshot{}, fmt.Errorf("resolve the records repository: %w", err)
	}
	reader := newSnapshotReader(l.HubPath, nil)
	repo := reader.repo(recordsRoot)

	snapshot, err := t.pairRecordsTip(l, reader, recordsRoot, slug)
	if err != nil {
		return RecordsSnapshot{}, err
	}

	anchor, err := recordsAnchorAt(l, repo, recordsRoot, snapshot.Tip, fmt.Sprintf("the records branch %q", snapshot.Branch))
	if err != nil {
		return RecordsSnapshot{}, err
	}
	rels := append([]string(nil), files...)
	for _, dir := range dirs {
		under, err := repo.FilesUnderDirAtRevision(snapshot.Tip, path.Join(filepath.ToSlash(anchor), dir))
		if err != nil {
			return RecordsSnapshot{}, fmt.Errorf("list %s of the records branch %q at %s: %w", dir, snapshot.Branch, snapshot.Tip, err)
		}
		for _, rel := range under {
			rels = append(rels, path.Join(dir, rel))
		}
	}
	if snapshot.Files, err = recordsFilesAt(repo, snapshot.Tip, anchor, rels); err != nil {
		return RecordsSnapshot{}, fmt.Errorf("read the records branch %q: %w", snapshot.Branch, err)
	}
	return snapshot, nil
}

// pairRecordsTip returns the records branch of slug's pair and the tip PairRecordsSnapshot reads it at.
// A pair on a worktree here gives its local branch's tip; any other pair gives origin's tip, fetched by SHA when absent.
func (t *Topology) pairRecordsTip(l *lymcwd.Location, reader *snapshotReader, recordsRoot, slug string) (RecordsSnapshot, error) {
	repo := reader.repo(recordsRoot)
	if pathPresent(WorktreePath(l, slug)) {
		warp, _, err := t.pairTaskBranchLocal(l, slug)
		if err != nil {
			return RecordsSnapshot{}, fmt.Errorf("%w: read the task branch of the pair %q: %v", ErrRecordsTipUnreadable, slug, err)
		}
		branch := fabriclayout.RecordsBranchName(warp)
		tip, err := repo.RefSHA("refs/heads/" + branch)
		if err != nil {
			return RecordsSnapshot{}, fmt.Errorf("%w: the local records branch %q of the pair %q: %v", ErrRecordsTipUnreadable, branch, slug, err)
		}
		return RecordsSnapshot{Branch: branch, Tip: tip}, nil
	}

	if _, err := repo.RemoteURL(originRemoteName); err != nil {
		return RecordsSnapshot{}, fmt.Errorf("%w: the pair %q stands on no worktree here and the records repository has no origin", ErrRecordsTipUnreadable, slug)
	}
	warp, err := t.originPairBranch(l, slug)
	if err != nil {
		return RecordsSnapshot{}, fmt.Errorf("%w: look up the pair %q on origin: %v", ErrRecordsTipUnreadable, slug, err)
	}
	if warp == "" {
		return RecordsSnapshot{}, fmt.Errorf("%w: origin holds no records branch of the pair %q", ErrRecordsTipUnreadable, slug)
	}
	branch := fabriclayout.RecordsBranchName(warp)
	tip, err := remoteHeadTip(repo, recordsRoot, branch)
	if err != nil {
		return RecordsSnapshot{}, fmt.Errorf("%w: %v", ErrRecordsTipUnreadable, err)
	}
	if tip == "" {
		return RecordsSnapshot{}, fmt.Errorf("%w: origin holds no records branch %q", ErrRecordsTipUnreadable, branch)
	}
	if err := fetchSHAIfMissing(repo, tip); err != nil {
		return RecordsSnapshot{}, fmt.Errorf("%w: fetch the tip %s of the records branch %q from origin: %v", ErrRecordsTipUnreadable, tip, branch, err)
	}
	return RecordsSnapshot{Branch: branch, Tip: tip, FromOrigin: true}, nil
}

// fetchSHAIfMissing fetches sha from origin into repo when repo lacks it.
// The fetch writes no branch, tag or remote-tracking ref.
// It is a by-SHA tip fetch, a read of its own, which no once-a-phase bound of a field's fetch covers.
func fetchSHAIfMissing(repo *gitrepo.Repo, sha string) error {
	if repo.SHAExists(sha) {
		return nil
	}
	_, err := repo.FetchWithArgs(originRemoteName, sha)
	return err
}

// recordsAnchorAt returns the anchor of the records tree at rev in the repository at recordsRoot.
// It reads that anchor under the repo-wide wired names.
// what names the tree in the error of a failed anchor read.
func recordsAnchorAt(l *lymcwd.Location, repo *gitrepo.Repo, recordsRoot, rev, what string) (string, error) {
	names, err := RepoWiredNames(l)
	if err != nil {
		return "", fmt.Errorf("load the fabric config: %w", err)
	}
	anchor, err := treeAnchor(repo, recordsRoot, rev, names, l.AnchorRel)
	if err != nil {
		return "", fmt.Errorf("read the anchor of %s: %w", what, err)
	}
	return anchor, nil
}

// SlugRecordsTags lists the tags that keep slug's records:
// its archive tags on origin, and the records repository's local archive and set-aside tags.
// Each tag carries the content of every path in anchoredRels that its commit holds, under that commit's own anchor.
// A commit only origin holds is fetched by SHA into the records repository before it is read;
// it writes no branch, tag or remote-tracking ref.
// A records repository with no origin lists local tags only; a failed ls-remote or fetch is returned.
// The tags are ordered by committer time, then by name.
func SlugRecordsTags(l *lymcwd.Location, slug string, anchoredRels []string) ([]fabriclayout.RecordsTag, error) {
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, fmt.Errorf("resolve the records repository: %w", err)
	}
	reader := newSnapshotReader(l.HubPath, nil)
	repo := reader.repo(recordsRoot)

	var local []fabriclayout.RecordsTag
	for _, prefix := range []string{fabriclayout.ArchiveTagPrefix + slug + "/", setAsideTagPrefix + slug + "/"} {
		refs, err := repo.TagRefs(prefix)
		if err != nil {
			return nil, fmt.Errorf("list the local tags %q: %w", prefix+"*", err)
		}
		for _, ref := range refs {
			local = append(local, fabriclayout.RecordsTag{Name: ref.Name, Commit: ref.Commit, CommitterTime: ref.Committed})
		}
	}

	var origin map[string]string
	if _, urlErr := repo.RemoteURL(originRemoteName); urlErr == nil {
		if origin, err = remoteArchiveTags(reader, recordsRoot, slug); err != nil {
			return nil, fmt.Errorf("read the archive tags of %q from origin with git ls-remote: %w", slug, err)
		}
	}
	originTimes := map[string]time.Time{}
	for _, name := range fabriccore.OriginOnlyTags(local, origin) {
		commit := origin[name]
		if err := fetchSHAIfMissing(repo, commit); err != nil {
			return nil, fmt.Errorf("fetch the commit %s of the archive tag %q from origin: %w", commit, name, err)
		}
		commits, err := repo.Log(commit, gitrepo.LogQuery{Limit: 1})
		if err != nil || len(commits) == 0 {
			return nil, fmt.Errorf("read the commit %s of the archive tag %q: %v", commit, name, err)
		}
		originTimes[name] = commits[0].Committed
	}
	tags := fabriccore.RecordsTagOrder(local, origin, originTimes)

	if len(anchoredRels) == 0 {
		return tags, nil
	}
	names, err := RepoWiredNames(l)
	if err != nil {
		return nil, fmt.Errorf("load the fabric config: %w", err)
	}
	for i := range tags {
		anchor, err := treeAnchor(repo, recordsRoot, tags[i].Commit, names, l.AnchorRel)
		if err != nil {
			return nil, fmt.Errorf("read the anchor of the tag %q: %w", tags[i].Name, err)
		}
		if tags[i].Files, err = recordsFilesAt(repo, tags[i].Commit, anchor, anchoredRels); err != nil {
			return nil, fmt.Errorf("read the files of the tag %q: %w", tags[i].Name, err)
		}
	}
	return tags, nil
}

// RecordsBranchFile reads the file anchoredRel of the records branch.
// It resolves the path under the anchor the branch itself records.
// It reads the local branch when it exists, else origin's copy;
// that copy is fetched by SHA into the records repository, writing no branch, tag or remote-tracking ref.
// found is false when the branch, or the file on it, is absent.
func RecordsBranchFile(l *lymcwd.Location, branch, anchoredRel string) (content []byte, found bool, err error) {
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, false, fmt.Errorf("resolve the records repository: %w", err)
	}
	reader := newSnapshotReader(l.HubPath, nil)
	repo := reader.repo(recordsRoot)

	rev := "refs/heads/" + branch
	exists, err := reader.branchExists(recordsRoot, branch)
	if err != nil {
		return nil, false, fmt.Errorf("look up the records branch %q: %w", branch, err)
	}
	if !exists {
		if _, urlErr := repo.RemoteURL(originRemoteName); urlErr != nil {
			return nil, false, nil
		}
		if rev, err = remoteHeadTip(repo, recordsRoot, branch); err != nil || rev == "" {
			return nil, false, err
		}
		if err := fetchSHAIfMissing(repo, rev); err != nil {
			return nil, false, fmt.Errorf("fetch the tip %s of the records branch %q from origin: %w", rev, branch, err)
		}
	}

	anchor, err := recordsAnchorAt(l, repo, recordsRoot, rev, fmt.Sprintf("the records branch %q", branch))
	if err != nil {
		return nil, false, err
	}
	files, err := recordsFilesAt(repo, rev, anchor, []string{anchoredRel})
	if err != nil {
		return nil, false, fmt.Errorf("read the records branch %q: %w", branch, err)
	}
	content, found = files[anchoredRel]
	return content, found, nil
}

// RecordsBranchHasUpstream reports whether the records repository configures an upstream for branch.
// It looks for branch.<branch>.remote or branch.<branch>.merge.
func RecordsBranchHasUpstream(l *lymcwd.Location, branch string) (bool, error) {
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false, fmt.Errorf("resolve the records repository: %w", err)
	}
	repo := newSnapshotReader(l.HubPath, nil).repo(recordsRoot)
	for _, key := range []string{"branch." + branch + ".remote", "branch." + branch + ".merge"} {
		_, set, err := repo.LocalConfig(key)
		if err != nil {
			return false, fmt.Errorf("read %s in %s: %w", key, recordsRoot, err)
		}
		if set {
			return true, nil
		}
	}
	return false, nil
}

// recordsFilesAt reads each of rels under anchor at rev in repo.
// It keys each file by the rel it was asked for and leaves out a path absent at rev.
func recordsFilesAt(repo *gitrepo.Repo, rev, anchor string, rels []string) (map[string][]byte, error) {
	files := make(map[string][]byte, len(rels))
	for _, rel := range rels {
		data, err := showFile(repo, rev, filepath.ToSlash(filepath.Join(anchor, rel)))
		if err != nil {
			return nil, fmt.Errorf("read %s at %s: %w", rel, rev, err)
		}
		if data != nil {
			files[rel] = data
		}
	}
	return files, nil
}
