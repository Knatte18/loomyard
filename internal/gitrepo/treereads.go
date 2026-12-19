// treereads.go holds the reads of trees, diffs, the index and the ignore rules that run git.
// They cover the tree listings and file reads at a revision.
// They cover the changed paths and line counts between two revisions; the changed paths of two commits read in process.
// They also cover patches, the patch id, index and file listings, the ignore check and the tree of the working tree.

package gitrepo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// validRev reports whether rev may reach git as a revision without being read as an option.
func validRev(rev string) bool {
	return rev != "" && !strings.HasPrefix(rev, "-")
}

// nulFields splits NUL-separated git output into its non-empty fields.
func nulFields(output string) []string {
	return strings.FieldsFunc(output, func(r rune) bool { return r == 0 })
}

// TreeDirs returns the slash-separated path of every directory in rev's tree, at any depth, in git's order.
func (r *Repo) TreeDirs(rev string) ([]string, error) {
	if !validRev(rev) {
		return nil, ErrInvalidSHA
	}
	stdout, err := r.runChecked("ls-tree", "-r", "-d", "-z", "--name-only", rev)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the directories of %s in %s: %w", rev, r.path, err)
	}
	return nulFields(stdout), nil
}

// TreeHasDir reports whether rev's tree holds a directory at the slash-separated path relPath.
func (r *Repo) TreeHasDir(rev, relPath string) (bool, error) {
	if !validRev(rev) {
		return false, ErrInvalidSHA
	}
	stdout, err := r.runChecked("ls-tree", "-d", "-z", "--name-only", rev, "--", relPath)
	if err != nil {
		return false, fmt.Errorf("gitrepo: look for the directory %s at %s in %s: %w", relPath, rev, r.path, err)
	}
	return len(nulFields(stdout)) > 0, nil
}

// TreeHasPath reports whether rev's tree holds an entry, a file or a directory, at the slash-separated path relPath.
func (r *Repo) TreeHasPath(rev, relPath string) (bool, error) {
	if !validRev(rev) {
		return false, ErrInvalidSHA
	}
	stdout, err := r.runChecked("ls-tree", "-z", "--name-only", rev, "--", relPath)
	if err != nil {
		return false, fmt.Errorf("gitrepo: look for %s at %s in %s: %w", relPath, rev, r.path, err)
	}
	return len(nulFields(stdout)) > 0, nil
}

// FileAt returns the content of the file at the slash-separated path relPath in rev's tree.
// It reports false when rev's tree holds no such path.
// rev may be any revision git resolves, such as HEAD or a remote-tracking ref.
func (r *Repo) FileAt(rev, relPath string) ([]byte, bool, error) {
	present, err := r.TreeHasPath(rev, relPath)
	if err != nil || !present {
		return nil, false, err
	}
	content, err := r.runChecked("cat-file", "blob", rev+":"+relPath)
	if err != nil {
		return nil, false, fmt.Errorf("gitrepo: read %s at %s in %s: %w", relPath, rev, r.path, err)
	}
	return []byte(content), true, nil
}

// FilteredFileAt returns the content of the file at the slash-separated path relPath in rev's tree.
// The repository's filters apply, so the content is the form a checkout of rev gives.
// A file stored through a clean and smudge filter, such as git LFS, comes back as its smudged content.
// It reports false when rev's tree holds no such path.
func (r *Repo) FilteredFileAt(rev, relPath string) ([]byte, bool, error) {
	present, err := r.TreeHasPath(rev, relPath)
	if err != nil || !present {
		return nil, false, err
	}
	content, err := r.runChecked("cat-file", "--filters", rev+":"+relPath)
	if err != nil {
		return nil, false, fmt.Errorf("gitrepo: read %s at %s in %s with its filters: %w", relPath, rev, r.path, err)
	}
	return []byte(content), true, nil
}

// TreeFile is one file entry of a tree.
type TreeFile struct {
	// Mode is the entry's octal file mode, such as 100644.
	Mode string

	// Object is the full hex name of the entry's blob, or for a submodule its commit.
	Object string

	// Path is the slash-separated path from the tree's root.
	Path string
}

// TreeFiles returns every file of rev's whole tree at any depth, a submodule's commit included, in git's order.
func (r *Repo) TreeFiles(rev string) ([]TreeFile, error) {
	if !validRev(rev) {
		return nil, ErrInvalidSHA
	}
	stdout, err := r.runChecked("ls-tree", "-r", "-z", "--full-tree", rev)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the files of %s in %s: %w", rev, r.path, err)
	}
	var files []TreeFile
	for _, entry := range nulFields(stdout) {
		meta, path, found := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) != 3 {
			continue
		}
		files = append(files, TreeFile{Mode: fields[0], Object: fields[2], Path: path})
	}
	return files, nil
}

// Blob returns the content of the blob sha.
func (r *Repo) Blob(sha string) ([]byte, error) {
	if !validSHA(sha) {
		return nil, ErrInvalidSHA
	}
	content, err := r.runChecked("cat-file", "blob", sha)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read the blob %s in %s: %w", sha, r.path, err)
	}
	return []byte(content), nil
}

// HashFile returns the SHA of the blob that staging the file at relPath, relative to the checkout, would record.
// The filters and line-ending conversion of that path apply, and no object is written.
func (r *Repo) HashFile(relPath string) (string, error) {
	stdout, err := r.runChecked("hash-object", "--", relPath)
	if err != nil {
		return "", fmt.Errorf("gitrepo: hash %s in %s: %w", relPath, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// DiffQuery shapes a read of the paths that differ between two revisions.
type DiffQuery struct {
	// Filter, when set, keeps only the changes of the kinds its letters name, as git's --diff-filter does, such as "D".
	Filter string

	// Pathspec, when non-empty, limits the read to the paths it matches.
	Pathspec []string
}

// ChangedPaths returns the slash-separated paths that differ between from and to, in git's order.
// from and to may each name a commit or a tree.
// A rename counts as a deletion and an addition, so both its paths are listed.
// Two commits with no filter and only plain pathspecs are diffed in process.
// A plain pathspec has no glob character, magic prefix or "." element.
// Git answers every other query, and one the in-process read cannot answer as git would.
func (r *Repo) ChangedPaths(from, to string, q DiffQuery) ([]string, error) {
	if !validRev(from) || !validRev(to) {
		return nil, ErrInvalidSHA
	}
	if paths, err := r.changedPathsInProcess(from, to, q); err == nil {
		return paths, nil
	}
	args := []string{"diff", "--name-only", "-z", "--no-renames", "--ignore-submodules=none"}
	if q.Filter != "" {
		args = append(args, "--diff-filter="+q.Filter)
	}
	args = append(append(args, from, to, "--"), q.Pathspec...)
	stdout, err := r.runChecked(args...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the paths that differ between %s and %s in %s: %w", from, to, r.path, err)
	}
	return nulFields(stdout), nil
}

// changedPathsInProcess lists the paths that differ between the trees of the commits from and to, diffed through go-git.
// Each path is listed once, in bytewise order, which is git's order for the paths of two trees.
// It is errAskGit when this handle reads through git, or q sets a filter or a pathspec that is not plain.
// It is errAskGit when from or to is no revision commitOf resolves to a commit.
// A repository with a replace ref is errAskGit too, since git would diff the replacement.
// git reads a pathspec relative to the directory it runs in, so a pathspec on a handle off a checkout root is errAskGit.
func (r *Repo) changedPathsInProcess(from, to string, q DiffQuery) ([]string, error) {
	if q.Filter != "" || !r.readsInProcess() {
		return nil, errAskGit
	}
	if len(q.Pathspec) > 0 {
		if _, err := r.geometry(); err != nil {
			return nil, errAskGit
		}
	}
	for _, spec := range q.Pathspec {
		if !isPlainPathspec(spec) {
			return nil, errAskGit
		}
	}
	selected := func(path string) bool {
		return len(q.Pathspec) == 0 || slices.ContainsFunc(q.Pathspec, func(spec string) bool { return matchesPlainPathspec(path, spec) })
	}
	paths, err := readGoGit(r, func(repo *git.Repository) ([]string, error) {
		replaced, err := readRefValues(repo, []string{replaceRefPrefix})
		if err != nil || len(replaced) > 0 {
			return nil, errAskGit
		}
		var trees [2]*object.Tree
		for i, rev := range []string{from, to} {
			commit, err := commitOf(repo, rev)
			if err != nil {
				return nil, err
			}
			if trees[i], err = commit.Tree(); err != nil {
				return nil, errAskGit
			}
		}
		changes, err := object.DiffTree(trees[0], trees[1])
		if err != nil {
			return nil, errAskGit
		}
		paths := []string{}
		for _, change := range changes {
			for _, path := range []string{change.From.Name, change.To.Name} {
				if path != "" && selected(path) {
					paths = append(paths, path)
				}
			}
		}
		slices.Sort(paths)
		return slices.Compact(paths), nil
	})
	if err != nil {
		return nil, errAskGit
	}
	return paths, nil
}

// StagedPaths returns the slash-separated paths whose index entry differs from HEAD.
// A non-empty pathspec limits them to the paths it matches.
// A rename counts as a deletion and an addition.
func (r *Repo) StagedPaths(pathspec []string) ([]string, error) {
	stdout, err := r.runChecked(append([]string{"diff", "--cached", "--name-only", "-z", "--no-renames", "--ignore-submodules=none", "--"}, pathspec...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the staged paths of %s: %w", r.path, err)
	}
	return nulFields(stdout), nil
}

// TreeChange is one path a commit changes against its parent.
type TreeChange struct {
	Path string

	// NewMode is the path's file mode after the change, all zeros for a deletion.
	NewMode string

	// OldBlob and NewBlob are the path's blob before and after the change, empty where the path is absent.
	OldBlob string
	NewBlob string
}

// TreeChanges returns the paths the commit sha changes against parent, at any depth and with renames split.
// An empty parent compares a root commit against the empty tree.
func (r *Repo) TreeChanges(parent, sha string) ([]TreeChange, error) {
	if !validSHA(sha) || (parent != "" && !validSHA(parent)) {
		return nil, ErrInvalidSHA
	}
	args := []string{"diff-tree", "-r", "--no-renames", "--no-abbrev", "--no-commit-id", "-z", "--raw"}
	if parent == "" {
		args = append(args, "--root", sha)
	} else {
		args = append(args, parent, sha)
	}
	stdout, err := r.runChecked(args...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the paths %s changes in %s: %w", sha, r.path, err)
	}
	isZero := func(blob string) bool { return strings.Trim(blob, "0") == "" }

	var changes []TreeChange
	records := strings.Split(stdout, "\x00")
	for i := 0; i+1 < len(records); i += 2 {
		fields := strings.Fields(strings.TrimPrefix(records[i], ":"))
		if len(fields) < 5 {
			return nil, fmt.Errorf("gitrepo: unreadable diff-tree entry %q of %s in %s", records[i], sha, r.path)
		}
		change := TreeChange{Path: records[i+1], NewMode: fields[1]}
		if !isZero(fields[2]) {
			change.OldBlob = fields[2]
		}
		if !isZero(fields[3]) {
			change.NewBlob = fields[3]
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// LineCount is the lines a file change adds and deletes.
type LineCount struct {
	// Path is the file's path after the change.
	Path string

	Added   int
	Deleted int

	// Binary marks a change git counts no lines of; Added and Deleted are then 0.
	Binary bool
}

// LineCounts returns the lines each file changed between from and to adds and deletes, with renames detected.
func (r *Repo) LineCounts(from, to string) ([]LineCount, error) {
	if !validRev(from) || !validRev(to) {
		return nil, ErrInvalidSHA
	}
	stdout, err := r.runChecked("diff", "--numstat", "-z", "-M", from, to, "--")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: count the lines changed from %s to %s in %s: %w", from, to, r.path, err)
	}
	var counts []LineCount
	records := strings.Split(stdout, "\x00")
	for i := 0; i < len(records); i++ {
		if records[i] == "" {
			continue
		}
		fields := strings.SplitN(records[i], "\t", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("gitrepo: numstat record %q from %s to %s in %s has no counts", records[i], from, to, r.path)
		}
		count := LineCount{Path: fields[2]}
		// A rename leaves the path field empty, and its source and destination follow as records of their own.
		if count.Path == "" && i+2 < len(records) {
			count.Path = records[i+2]
			i += 2
		}
		if fields[0] == "-" && fields[1] == "-" {
			count.Binary = true
			counts = append(counts, count)
			continue
		}
		if count.Added, err = strconv.Atoi(fields[0]); err != nil {
			return nil, fmt.Errorf("gitrepo: numstat record %q from %s to %s in %s: %w", records[i], from, to, r.path, err)
		}
		if count.Deleted, err = strconv.Atoi(fields[1]); err != nil {
			return nil, fmt.Errorf("gitrepo: numstat record %q from %s to %s in %s: %w", records[i], from, to, r.path, err)
		}
		counts = append(counts, count)
	}
	return counts, nil
}

// AddedLines returns the text of every line the change from from to to adds, renames detected, in diff order.
func (r *Repo) AddedLines(from, to string) ([]string, error) {
	if !validRev(from) || !validRev(to) {
		return nil, ErrInvalidSHA
	}
	patch, err := r.runChecked("diff", "--unified=0", "--no-color", "--no-ext-diff", "--no-textconv", "-M", from, to, "--")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read the lines added from %s to %s in %s: %w", from, to, r.path, err)
	}
	var added []string
	inHunk := false
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case inHunk && strings.HasPrefix(line, "+"):
			added = append(added, line[1:])
		}
	}
	return added, nil
}

// PatchQuery shapes a read of a patch.
type PatchQuery struct {
	// Context is the number of unchanged lines shown around each change.
	Context int

	// Binary renders a binary change as a patch git can apply, in place of a one-line notice.
	Binary bool

	// Pathspec, when non-empty, limits the patch to the paths it matches.
	Pathspec []string
}

// Patch returns the patch that takes the revision from to the revision to, or to the working tree when to is empty.
// A rename shows as a deletion and an addition, and neither an external diff driver nor a text conversion applies.
func (r *Repo) Patch(from, to string, q PatchQuery) (string, error) {
	if !validRev(from) || (to != "" && !validRev(to)) {
		return "", ErrInvalidSHA
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames"}
	if q.Binary {
		args = append(args, "--binary")
	}
	args = append(args, "-U"+strconv.Itoa(q.Context), from)
	if to != "" {
		args = append(args, to)
	}
	stdout, err := r.runChecked(append(append(args, "--"), q.Pathspec...)...)
	if err != nil {
		return "", fmt.Errorf("gitrepo: read the patch from %s in %s: %w", from, r.path, err)
	}
	return stdout, nil
}

// NewFilePatch returns the patch that adds the file at relPath, relative to the checkout, as a new file.
// The index plays no part, so an untracked file renders as a tracked one does.
// A binary file renders as a patch git can apply, and context is the number of context lines.
func (r *Repo) NewFilePatch(relPath string, context int) (string, error) {
	stdout, err := r.runChecked("diff", "--no-index", "--no-color", "--no-ext-diff", "--no-textconv", "--binary",
		"-U"+strconv.Itoa(context), "--", "/dev/null", relPath)
	// A file differs from /dev/null, which git reports as exit 1 with the patch on stdout.
	var gitErr *gitexec.GitError
	if err != nil && !(errors.As(err, &gitErr) && gitErr.ExitCode == 1) {
		return "", fmt.Errorf("gitrepo: render %s as a new file in %s: %w", relPath, r.path, err)
	}
	return stdout, nil
}

// PatchID returns the stable patch id of diff, the text of a patch, and empty for a diff that changes nothing.
func (r *Repo) PatchID(diff []byte) (string, error) {
	if len(diff) == 0 {
		return "", nil
	}
	stdout, err := r.runCheckedStdin(string(diff), "patch-id", "--stable")
	if err != nil {
		return "", fmt.Errorf("gitrepo: patch-id in %s: %w", r.path, err)
	}
	fields := strings.Fields(stdout)
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}

// IndexEntry is one entry of an index file.
type IndexEntry struct {
	Mode string
	Blob string
	Path string
}

// IndexEntriesIn returns the entries of the index file indexFile that pathspec matches, read literally, in git's order.
// indexFile need not be the checkout's own index.
func (r *Repo) IndexEntriesIn(indexFile string, pathspec []string) ([]IndexEntry, error) {
	stdout, err := r.runCheckedEnv(indexFileEnv(indexFile), append([]string{"ls-files", "-s", "-z", "--"}, pathspec...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list %s in the index %s: %w", strings.Join(pathspec, " "), indexFile, err)
	}
	var entries []IndexEntry
	for _, record := range nulFields(stdout) {
		meta, path, found := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) < 2 {
			continue
		}
		entries = append(entries, IndexEntry{Mode: fields[0], Blob: fields[1], Path: path})
	}
	return entries, nil
}

// FileQuery shapes a listing of the checkout's files.
// With neither Tracked nor Untracked set, the listing holds the tracked files.
type FileQuery struct {
	// Tracked lists the files the index holds.
	Tracked bool

	// Untracked lists the files the index lacks that the checkout's ignore rules do not ignore.
	Untracked bool

	// Ignored, with Untracked, lists instead the untracked files the ignore rules ignore.
	Ignored bool

	// CollapseDirs, with Untracked, lists a directory holding only such files as one entry ending in a slash.
	CollapseDirs bool

	// Pathspec, when non-empty, limits the listing to the paths it matches.
	Pathspec []string
}

// mergedStage is the stage of an index entry that is not in conflict.
// go-git's own index.Merged constant is 1, the stage of a conflict's common ancestor, so it cannot stand in.
const mergedStage index.Stage = 0

// indexEntriesInProcess returns the checkout's index entries in index order, read through go-git.
// It is errAskGit when this handle reads through git.
// It is errAskGit for a bare repository, which has no index.
// It is errAskGit when go-git cannot decode the index, as for a split or sparse index.
func (r *Repo) indexEntriesInProcess() ([]*index.Entry, error) {
	if !r.readsInProcess() {
		return nil, errAskGit
	}
	entries, err := readGoGit(r, func(repo *git.Repository) ([]*index.Entry, error) {
		if _, err := repo.Worktree(); err != nil {
			return nil, errAskGit
		}
		idx, err := repo.Storer.Index()
		if err != nil {
			return nil, errAskGit
		}
		return idx.Entries, nil
	})
	if err != nil {
		return nil, errAskGit
	}
	return entries, nil
}

// isPlainPathspec reports whether spec names a path or a directory literally, so a prefix test matches as git does.
// A glob character, a magic prefix, ".", an empty element and a "." or ".." element all need git's own pathspec rules.
func isPlainPathspec(spec string) bool {
	if spec == "" || spec == "." || strings.HasPrefix(spec, ":") || strings.HasPrefix(spec, "/") ||
		strings.ContainsAny(spec, refGlobCharacters) {
		return false
	}
	for _, element := range strings.Split(strings.TrimSuffix(spec, "/"), "/") {
		if element == "" || element == "." || element == ".." {
			return false
		}
	}
	return true
}

// matchesPlainPathspec reports whether path equals spec or lies under it as a directory.
// A spec ending in a slash matches only below it.
func matchesPlainPathspec(path, spec string) bool {
	if strings.HasSuffix(spec, "/") {
		return strings.HasPrefix(path, spec)
	}
	return path == spec || strings.HasPrefix(path, spec+"/")
}

// trackedFilesInProcess lists the tracked files q selects from the index, read in process.
// It is errAskGit unless q asks for the tracked listing alone with plain pathspecs.
// It is errAskGit for an index with an unmerged entry, which git lists once per stage.
// A submodule matched by a pathspec ending in a slash is errAskGit too.
func (r *Repo) trackedFilesInProcess(q FileQuery) ([]string, error) {
	if q.Untracked || q.Ignored || q.CollapseDirs {
		return nil, errAskGit
	}
	for _, spec := range q.Pathspec {
		if !isPlainPathspec(spec) {
			return nil, errAskGit
		}
	}
	entries, err := r.indexEntriesInProcess()
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, entry := range entries {
		if entry.Stage != mergedStage {
			return nil, errAskGit
		}
		matched := len(q.Pathspec) == 0
		for _, spec := range q.Pathspec {
			if entry.Mode == filemode.Submodule && spec == entry.Name+"/" {
				return nil, errAskGit
			}
			if matchesPlainPathspec(entry.Name, spec) {
				matched = true
			}
		}
		if matched {
			paths = append(paths, entry.Name)
		}
	}
	return paths, nil
}

// Files lists the checkout-relative, slash-separated paths of the files q selects, in git's order.
// The tracked listing reads the index in process when every pathspec is plain.
// A plain pathspec has no glob character, magic prefix or "." element.
// Git answers every other query, and a tracked listing the in-process read cannot answer as git would.
func (r *Repo) Files(q FileQuery) ([]string, error) {
	if paths, err := r.trackedFilesInProcess(q); err == nil {
		return paths, nil
	}
	args := []string{"ls-files", "-z"}
	if q.Tracked {
		args = append(args, "--cached")
	}
	if q.Untracked {
		args = append(args, "--others", "--exclude-standard")
		if q.Ignored {
			args = append(args, "--ignored")
		}
		if q.CollapseDirs {
			args = append(args, "--directory")
		}
	}
	args = append(append(args, "--"), q.Pathspec...)
	stdout, err := r.runChecked(args...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the files of %s: %w", r.path, err)
	}
	return nulFields(stdout), nil
}

// IgnoreQuery shapes an ignore check.
type IgnoreQuery struct {
	// ExcludesFile, when set, replaces the core.excludesFile setting for the check.
	ExcludesFile string

	// NoIndex judges a path by the ignore rules alone, even when the index tracks it.
	NoIndex bool
}

// IgnoredPaths returns those of paths that the checkout's ignore rules ignore, each as given.
// A path is checkout-relative, and one ending in a slash names a directory.
func (r *Repo) IgnoredPaths(paths []string, q IgnoreQuery) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	var args []string
	if q.ExcludesFile != "" {
		args = append(args, "-c", "core.excludesFile="+q.ExcludesFile)
	}
	args = append(args, "check-ignore", "-z", "--stdin")
	if q.NoIndex {
		args = append(args, "--no-index")
	}
	stdout, err := r.runCheckedStdin(strings.Join(paths, "\x00")+"\x00", args...)
	var gitErr *gitexec.GitError
	switch {
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("gitrepo: check the ignore rules of %s: %w", r.path, err)
	}
	return nulFields(stdout), nil
}

// WorktreeTree returns the id of the git tree that `git add -A` would stage from the working tree.
// Uncommitted edits count, so a committed change and the same bytes left uncommitted give the same id.
// The checkout's exclude and ignore files apply to untracked paths, and every tracked file stays in the tree.
// The tree is built in a throwaway index in a temporary directory, which it removes.
// The real index, HEAD and every ref are left untouched.
func (r *Repo) WorktreeTree() (string, error) {
	dir, err := lymtemp.MkdirTemp("worktree-tree-index-*")
	if err != nil {
		return "", fmt.Errorf("gitrepo: worktree tree of %s: create the temporary index: %w", r.path, err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index"), "GIT_LITERAL_PATHSPECS=1"}
	for _, args := range [][]string{{"read-tree", "HEAD"}, {"add", "-A"}} {
		if _, err := r.runCheckedEnv(env, args...); err != nil {
			return "", fmt.Errorf("gitrepo: worktree tree of %s: git %s: %w", r.path, args[0], err)
		}
	}
	tree, err := r.runCheckedEnv(env, "write-tree")
	if err != nil {
		return "", fmt.Errorf("gitrepo: worktree tree of %s: git write-tree: %w", r.path, err)
	}
	return strings.TrimSpace(tree), nil
}
