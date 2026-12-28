// snapshotrecords.go holds the exported read-only reads of another pair's records and of the archive tags.
// They read a slug's archive and set-aside tags, every archive tag of the records repository and its origin,
// one file or the upstream of a records branch, and a pair's branch tip; none writes a branch, tag or remote-tracking ref.

package fabricengine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrRecordsTipUnreadable marks a pair whose records branch tip cannot be read.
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
// It reads the local branch's tip when slug's pair stands on a worktree here, and origin's tip otherwise.
// files and dirs are slash paths relative to the anchor the branch records at that tip.
// A file the tip lacks is left out, and a directory contributes every regular file under it.
// A tip that cannot be read is an error wrapping ErrRecordsTipUnreadable.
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

// pairRecordsTip returns the snapshot of slug's records branch with its tip resolved and no files read.
// The tip is the local branch's when slug's pair stands on a worktree here, and origin's otherwise.
// An origin tip's commit that the repository lacks is fetched, writing no branch, tag or remote-tracking ref.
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

// fetchSHAIfMissing fetches sha from origin into repo when repo lacks it, writing no branch, tag or remote-tracking ref.
func fetchSHAIfMissing(repo *gitrepo.Repo, sha string) error {
	if repo.SHAExists(sha) {
		return nil
	}
	_, err := repo.FetchWithArgs(originRemoteName, sha)
	return err
}

// recordsAnchorAt returns the anchor of the records tree at rev; what names the tree in the error of a failed read.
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
// A records repository with no origin lists local tags only.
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
	} else if !errors.Is(urlErr, gitrepo.ErrRemoteNotConfigured) {
		return nil, fmt.Errorf("read the origin of %s: %w", recordsRoot, urlErr)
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

// RecordsArchiveTags lists the archive tags of the records repository at recordsRoot:
// its own and those only its origin holds, such as one deleted locally but kept on origin,
// ordered by committer time, then by name.
// With slugs given it lists only the tags of those slugs.
// A repository with no origin lists its own tags alone.
// The commits of the tags only origin holds that the repository lacks are fetched from origin,
// and the fetch writes no branch, tag or remote-tracking ref.
func RecordsArchiveTags(recordsRoot string, slugs ...string) ([]gitrepo.TagRef, error) {
	reader := newSnapshotReader("", nil)
	repo := reader.repo(recordsRoot)
	wantedSlugs := make(map[string]bool, len(slugs))
	for _, slug := range slugs {
		wantedSlugs[slug] = true
	}
	wanted := func(name string) bool {
		if len(slugs) == 0 {
			return true
		}
		slug, named := fabriclayout.ArchiveTagSlug(name)
		return named && wantedSlugs[slug]
	}

	local, err := repo.TagRefs(fabriclayout.ArchiveTagPrefix)
	if err != nil {
		return nil, fmt.Errorf("list the local archive tags of %s: %w", recordsRoot, err)
	}
	local = slices.DeleteFunc(local, func(tag gitrepo.TagRef) bool { return !wanted(tag.Name) })
	if _, urlErr := repo.RemoteURL(originRemoteName); urlErr != nil {
		if errors.Is(urlErr, gitrepo.ErrRemoteNotConfigured) {
			return local, nil
		}
		return nil, fmt.Errorf("read the origin of %s: %w", recordsRoot, urlErr)
	}
	origin, err := remoteTagsUnder(reader, recordsRoot, fabriclayout.ArchiveTagPrefix, 0)
	if err != nil {
		return nil, fmt.Errorf("read the archive tags of %s from origin with git ls-remote: %w", recordsRoot, err)
	}

	held := make(map[string]bool, len(local))
	for _, tag := range local {
		held[tag.Name] = true
	}
	var originOnly, commits []string
	for name, commit := range origin {
		if !held[name] && wanted(name) {
			originOnly = append(originOnly, name)
			commits = append(commits, commit)
		}
	}
	if len(originOnly) == 0 {
		return local, nil
	}
	slices.Sort(commits)
	commits = slices.DeleteFunc(slices.Compact(commits), repo.SHAExists)
	if len(commits) > 0 {
		// --no-tags keeps git from following origin's tags into local ones, which the fetch must never write.
		if _, err := repo.FetchWithArgs(append([]string{"--no-tags", originRemoteName}, commits...)...); err != nil {
			return nil, fmt.Errorf("fetch the commits of the %d archive tags only origin holds: %w", len(originOnly), err)
		}
	}

	tags := local
	for _, name := range originOnly {
		commit := origin[name]
		logged, err := repo.Log(commit, gitrepo.LogQuery{Limit: 1})
		if err != nil {
			return nil, fmt.Errorf("read the commit %s of the archive tag %q: %w", commit, name, err)
		}
		if len(logged) == 0 {
			return nil, fmt.Errorf("read the commit %s of the archive tag %q: git logged no commit", commit, name)
		}
		tags = append(tags, gitrepo.TagRef{Name: name, Commit: commit, Committed: logged[0].Committed})
	}
	slices.SortFunc(tags, func(a, b gitrepo.TagRef) int {
		if byTime := a.Committed.Compare(b.Committed); byTime != 0 {
			return byTime
		}
		return strings.Compare(a.Name, b.Name)
	})
	return tags, nil
}

// RecordsBranchFile reads the file anchoredRel of the records branch, under the anchor the branch itself records.
// It reads the local branch when it exists, else origin's copy.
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
			if errors.Is(urlErr, gitrepo.ErrRemoteNotConfigured) {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("read the origin of %s: %w", recordsRoot, urlErr)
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

// recordsFilesAt reads each of rels under anchor at rev, keyed by rel, and leaves out a path absent at rev.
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
