// archivereads.go keeps on disk what a report read from an archive tag's commit, so a later report reads it from there.
// A commit never changes, so a kept read stays right for as long as its tag stands.

package reportengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// archiveReadsSuffix ends the name of a commit's file in the directory of kept reads.
	archiveReadsSuffix = ".json"

	// archiveReadsLockSuffix ends the name of the one lock file, which stands beside that directory.
	archiveReadsLockSuffix = ".lock"
)

// tagReads holds what was read from one commit, by anchor-relative path.
// Anchor is the hub's anchor the paths were read under.
// A path the commit does not hold is kept in Files with nil contents.
type tagReads struct {
	Anchor  string              `json:"anchor"`
	Files   map[string][]byte   `json:"files"`
	InDir   map[string][]string `json:"in_dir"`
	Under   map[string][]string `json:"under"`
	Subdirs map[string][]string `json:"subdirs"`
}

// archiveReads is a Reader that keeps its file and directory reads of the archive tags' commits on disk.
// It passes a read of any other commit, and every Log, through to the Reader it wraps.
// It holds the reads of one commit at a time, and writes them out when another commit is read or on keep.
// A file it cannot read or write costs only the reads it would have saved.
// It is not safe for concurrent use.
type archiveReads struct {
	Reader
	dir     string
	anchor  string
	commits map[string]bool

	commit  string
	reads   tagReads
	changed bool
	// unwritable is set by the first failed write, after which none is tried.
	unwritable bool
}

// newArchiveReads returns a Reader over records that keeps its reads of the commits of tags in dir.
// anchor is the hub's anchor.
// It removes the kept reads of every commit that no tag of tags names.
func newArchiveReads(records Reader, dir, anchor string, tags []gitrepo.TagRef) *archiveReads {
	a := &archiveReads{Reader: records, dir: dir, anchor: anchor, commits: map[string]bool{}}
	for _, tag := range tags {
		a.commits[tag.Commit] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warn("report: list the kept archive reads", "dir", dir, "error", err)
	}
	for _, entry := range entries {
		commit, kept := strings.CutSuffix(entry.Name(), archiveReadsSuffix)
		if !kept || a.commits[commit] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Warn("report: remove the kept reads of a commit no archive tag names", "commit", commit, "error", err)
		}
	}
	return a
}

// open makes commit the one whose reads are held, and reports whether its reads are kept at all.
func (a *archiveReads) open(commit string) bool {
	if !a.commits[commit] {
		return false
	}
	if commit == a.commit {
		return true
	}
	a.keep()
	kept, _, err := state.ReadJSON[tagReads](a.path(commit), a.dir+archiveReadsLockSuffix)
	if err != nil {
		logger.Warn("report: read the kept archive reads", "commit", commit, "error", err)
	}
	if err != nil || kept.Anchor != a.anchor {
		kept = tagReads{Anchor: a.anchor}
	}
	for _, lists := range []*map[string][]string{&kept.InDir, &kept.Under, &kept.Subdirs} {
		if *lists == nil {
			*lists = map[string][]string{}
		}
	}
	if kept.Files == nil {
		kept.Files = map[string][]byte{}
	}
	a.commit, a.reads = commit, kept
	return true
}

// keep writes the held reads to disk when they grew since they were last written.
func (a *archiveReads) keep() {
	if !a.changed || a.unwritable {
		return
	}
	a.changed = false
	if err := state.WriteJSON(a.path(a.commit), a.dir+archiveReadsLockSuffix, a.reads); err != nil {
		a.unwritable = true
		logger.Warn("report: keep the archive reads", "commit", a.commit, "error", err)
	}
}

// path returns the file that holds commit's reads.
func (a *archiveReads) path(commit string) string {
	return filepath.Join(a.dir, commit+archiveReadsSuffix)
}

// FileAtRevision returns the contents of relPath at rev.
// The caller must not change them.
func (a *archiveReads) FileAtRevision(rev, relPath string) ([]byte, error) {
	if !a.open(rev) {
		return a.Reader.FileAtRevision(rev, relPath)
	}
	if data, known := a.reads.Files[relPath]; known {
		if data == nil {
			return nil, gitrepo.ErrPathNotAtRevision
		}
		return data, nil
	}
	data, err := a.Reader.FileAtRevision(rev, relPath)
	switch {
	case errors.Is(err, gitrepo.ErrPathNotAtRevision):
		a.reads.Files[relPath] = nil
	case err != nil:
		return nil, err
	default:
		// Nil contents stand for an absent path, so an empty file needs contents that are not nil.
		a.reads.Files[relPath] = append([]byte{}, data...)
	}
	a.changed = true
	return data, err
}

// FilesInDirAtRevision returns the names of the regular files directly in dir at rev.
func (a *archiveReads) FilesInDirAtRevision(rev, dir string) ([]string, error) {
	if !a.open(rev) {
		return a.Reader.FilesInDirAtRevision(rev, dir)
	}
	return a.list(a.reads.InDir, rev, dir, a.Reader.FilesInDirAtRevision)
}

// FilesUnderDirAtRevision returns the regular files in dir's whole subtree at rev.
func (a *archiveReads) FilesUnderDirAtRevision(rev, dir string) ([]string, error) {
	if !a.open(rev) {
		return a.Reader.FilesUnderDirAtRevision(rev, dir)
	}
	return a.list(a.reads.Under, rev, dir, a.Reader.FilesUnderDirAtRevision)
}

// SubdirsAtRevision returns the names of the directories directly in dir at rev.
func (a *archiveReads) SubdirsAtRevision(rev, dir string) ([]string, error) {
	if !a.open(rev) {
		return a.Reader.SubdirsAtRevision(rev, dir)
	}
	return a.list(a.reads.Subdirs, rev, dir, a.Reader.SubdirsAtRevision)
}

// list returns the names lists holds for dir, or those read gives, which it adds to lists.
func (a *archiveReads) list(lists map[string][]string, rev, dir string, read func(rev, dir string) ([]string, error)) ([]string, error) {
	if names, known := lists[dir]; known {
		return slices.Clone(names), nil
	}
	names, err := read(rev, dir)
	if err != nil {
		return nil, err
	}
	lists[dir] = slices.Clone(names)
	a.changed = true
	return names, nil
}

// keepReads writes out the archive reads s still holds, when its records reader keeps them.
func (s Sources) keepReads() {
	if kept, ok := s.Records.(*archiveReads); ok {
		kept.keep()
	}
}
