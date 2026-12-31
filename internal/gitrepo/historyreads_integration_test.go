// historyreads_integration_test.go holds the part of TestGitReads that reads one built commit history.
// Its commits carry fixed dates, so the expected values are literals.

package gitrepo_test

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
)

// The committer dates of the history's commits;
// each commit's author date is an hour earlier.
// dateG is ten hours before dateF, as a skewed clock writes it.
const (
	dateA = "2026-01-01T12:00:00Z"
	dateB = "2026-01-02T12:00:00Z"
	dateS = "2026-01-03T12:00:00Z"
	dateM = "2026-01-04T12:00:00Z"
	dateF = "2026-01-05T12:00:00Z"
	dateG = "2026-01-05T02:00:00Z"
	dateU = "2026-01-06T12:00:00Z"
)

// absentSHA is a well-formed commit name no repository holds.
const absentSHA = "0123456789abcdef0123456789abcdef01234567"

// statusPath is the file the history's main line adds in A and rewrites in B and F.
const statusPath = "runs/a/status.json"

// historyRepo is a repository whose main line is A, B, M, F and G, with the full SHA of each commit.
// S is a side commit off B that adds dir/b.txt,
// and M merges it without a fast-forward.
// F rewrites the first line of statusPath and dir/b.txt,
// and G deletes dir/b.txt and is signed.
// U is off A on the branch up and holds an entry of every kind under pkg.
type historyRepo struct {
	*gitrepo.Repo
	dir                 string
	a, b, s, m, f, g, u string
}

// newHistoryRepo builds the history, with main checked out.
// Its config makes git log print signature checks.
func newHistoryRepo(t *testing.T) historyRepo {
	t.Helper()

	dir, repo := newRepo(t)
	h := historyRepo{Repo: repo, dir: dir}
	git := func(args ...string) string { return gitkit.Git(t, dir, args...) }

	filekit.WriteIn(t, dir, "a.txt", "root")
	filekit.WriteIn(t, dir, statusPath, "l1\nl2\nl3\nl4\n")
	git("add", ".")
	h.a = commitAt(t, dir, dateA, "commit", "-m", "commit A")

	git("checkout", "-b", "up")
	filekit.WriteIn(t, dir, "pkg/plain.txt", "plain")
	filekit.WriteIn(t, dir, "pkg/sub/deep.txt", "deep")
	filekit.WriteIn(t, dir, "pkg/sub/run.sh", "#!/bin/sh\n")
	git("add", ".")
	git("update-index", "--chmod=+x", "pkg/sub/run.sh")
	git("update-index", "--add", "--cacheinfo", "120000,"+gitkit.RevParse(t, dir, ":pkg/plain.txt")+",pkg/link")
	git("update-index", "--add", "--cacheinfo", "160000,"+h.a+",pkg/module")
	h.u = commitAt(t, dir, dateU, "commit", "-m", "commit U")
	git("checkout", "--force", "main")

	filekit.WriteIn(t, dir, statusPath, "l1\nL2\nl4\n")
	filekit.WriteIn(t, dir, "docs/x.md", "doc")
	git("add", ".")
	h.b = commitAt(t, dir, dateB, "commit", "-m", "commit B\n\nKey: one")

	git("checkout", "-b", "side")
	filekit.WriteIn(t, dir, "dir/b.txt", "side\n")
	git("add", ".")
	h.s = commitAt(t, dir, dateS, "commit", "-m", "commit S\n\nKey: side")
	git("checkout", "main")
	h.m = commitAt(t, dir, dateM, "merge", "--no-ff", "-m", "merge side", "side")

	filekit.WriteIn(t, dir, statusPath, "X1\nL2\nl4\n")
	filekit.WriteIn(t, dir, "dir/b.txt", "main\n")
	h.f = commitAt(t, dir, dateF, "commit", "-a", "-m", "commit F")

	key := filepath.Join(t.TempDir(), "signing-key")
	gitkit.MustRun(t, dir, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
	git("config", "gpg.format", "ssh")
	git("config", "user.signingkey", key)
	git("config", "log.showSignature", "true")
	git("rm", "-q", "dir/b.txt")
	h.g = commitAt(t, dir, dateG, "commit", "-S", "-m", "commit G\n\nkey: lower case")

	git("branch", "pair/x", h.a)
	git("tag", "-a", "-m", "archive a", "archive/a/1", h.a)
	git("tag", "archive/b/2", h.m)
	git("tag", "other", h.b)
	return h
}

// readHistory drives the history reads over one built repository.
func readHistory(t *testing.T) {
	t.Parallel()

	h := newHistoryRepo(t)
	t.Run("Reachability", h.readReachability)
	t.Run("FilesAtARevision", h.readFilesAtARevision)
	t.Run("FirstParents", h.readFirstParents)
	t.Run("TagsAndBranches", h.readTagsAndBranches)
	t.Run("Log", h.readLog)
	t.Run("Lines", h.readLines)
}

// readReachability checks which commits reach which, and the commits found by subject and by path.
func (h historyRepo) readReachability(t *testing.T) {
	got, err := h.IsAncestor(h.a, h.b)
	requireRead(t, "IsAncestor(A, B)", got, err, true)
	got, err = h.IsAncestor(h.b, h.a)
	requireRead(t, "IsAncestor(B, A)", got, err, false)
	if _, err := h.IsAncestor(absentSHA, h.b); err == nil {
		t.Error("IsAncestor(absent, B) error = nil; want an error")
	}

	base, err := h.MergeBase(h.g, h.u)
	requireRead(t, "MergeBase(G, U)", base, err, h.a)
	h.readMergeBaseAboveMissingRoot(t)
	shas, err := h.CommitsNotIn(h.m, h.a)
	requireList(t, "CommitsNotIn(M, A)", shas, err, h.m, h.s, h.b)
	shas, err = h.CommitsNotIn(h.a, h.m)
	requireList(t, "CommitsNotIn(A, M)", shas, err)
	if _, err := h.CommitsNotIn(absentSHA, h.a); err == nil {
		t.Error("CommitsNotIn(absent, A) error = nil; want an error")
	}
	shas, err = h.AncestorSHAs(h.b)
	requireList(t, "AncestorSHAs(B)", shas, err, h.b, h.a)

	apart, err := h.AheadBehind("main", "up")
	requireRead(t, "AheadBehind(main, up)", apart, err, gitrepo.AheadBehind{Ahead: 5, Behind: 1})
	apart, err = h.AheadBehind("refs/heads/up", "HEAD")
	requireRead(t, "AheadBehind(up, HEAD)", apart, err, gitrepo.AheadBehind{Ahead: 1, Behind: 5})
	if _, err := h.AheadBehind("main", "no-such-branch"); err == nil {
		t.Error("AheadBehind(main, no-such-branch) error = nil; want an error")
	}

	// F is dated after HEAD, so the walk must go on past a commit older than the one it looks for.
	for _, tt := range []struct {
		name, sha string
		want      bool
	}{{"G", h.g, true}, {"F", h.f, true}, {"A", h.a, true}, {"U", h.u, false}, {"absent", absentSHA, false}} {
		got, err := h.HeadContains(tt.sha)
		requireRead(t, "HeadContains("+tt.name+")", got, err, tt.want)
	}

	found, err := h.CommitsWithSubject("commit A")
	if err != nil || len(found) != 1 || found[0].SHA != h.a || !found[0].Committed.Equal(parseDate(t, dateA)) {
		t.Errorf("CommitsWithSubject(commit A) = (%+v, %v); want A once, though several refs reach it", found, err)
	}
	found, err = h.CommitsWithSubject("no such subject")
	requireList(t, "CommitsWithSubject(absent)", found, err)

	shas, err = h.PathRevisions(statusPath, 0)
	requireList(t, "PathRevisions(status)", shas, err, h.f, h.b, h.a)
	shas, err = h.PathRevisions(statusPath, 1)
	requireList(t, "PathRevisions(status, 1)", shas, err, h.f)
	shas, err = h.PathRevisions("never.txt", 0)
	requireList(t, "PathRevisions(never touched)", shas, err)

	detail, err := h.CommitDetail(h.g)
	requireRead(t, "CommitDetail(G)", detail, err, gitrepo.CommitDetail{Message: "commit G\n\nkey: lower case\n", Paths: []string{"dir/b.txt"}})
	detail, err = h.CommitDetail(h.a)
	requireRead(t, "CommitDetail(A)", detail, err, gitrepo.CommitDetail{Message: "commit A\n", Paths: []string{"a.txt", statusPath}})
}

// readMergeBaseAboveMissingRoot checks that a merge base is found without a read of the history far below it.
// It asks in a clone that lacks the root commit A, for the base F of G and a second child of F.
func (h historyRepo) readMergeBaseAboveMissingRoot(t *testing.T) {
	t.Helper()

	clone := filepath.Join(t.TempDir(), "clone")
	gitkit.Git(t, h.dir, "clone", "--quiet", ".", clone)
	sibling := strings.TrimSpace(gitkit.Git(t, clone, "commit-tree", "-p", h.f, "-m", "second child of F", h.f+"^{tree}"))
	if err := os.Remove(filepath.Join(clone, ".git", "objects", h.a[:2], h.a[2:])); err != nil {
		t.Fatalf("remove commit A from the clone: %v", err)
	}

	base, err := gitrepo.New(clone).MergeBase(h.g, sibling)
	requireRead(t, "MergeBase(G, second child of F) without A", base, err, h.f)
}

// readFilesAtARevision checks file contents, directory listings and a written tree at revisions other than HEAD.
func (h historyRepo) readFilesAtARevision(t *testing.T) {
	content, err := h.FileAtRevision(h.a, statusPath)
	requireRead(t, "FileAtRevision(A, status)", string(content), err, "l1\nl2\nl3\nl4\n")
	if _, err := h.FileAtRevision(h.a, "missing.txt"); !errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		t.Errorf("FileAtRevision(A, missing.txt) error = %v; want ErrPathNotAtRevision", err)
	}

	id, err := h.FileIDAtRevision(h.a, statusPath)
	requireRead(t, "FileIDAtRevision(A, status)", id, err, gitkit.Git(t, h.dir, "rev-parse", h.a+":"+statusPath))
	for _, absent := range []string{"missing.txt", "runs", statusPath + "/below"} {
		if _, err := h.FileIDAtRevision(h.a, absent); !errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			t.Errorf("FileIDAtRevision(A, %s) error = %v; want ErrPathNotAtRevision", absent, err)
		}
	}

	files, err := h.FilesInDirAtRevision(h.u, "pkg")
	requireList(t, "FilesInDirAtRevision(U, pkg)", files, err, "plain.txt")
	files, err = h.FilesInDirAtRevision(h.a, "pkg")
	requireList(t, "FilesInDirAtRevision(A, pkg)", files, err)
	files, err = h.FilesUnderDirAtRevision(h.u, "pkg")
	requireList(t, "FilesUnderDirAtRevision(U, pkg)", files, err, "plain.txt", "sub/deep.txt")
	files, err = h.FilesUnderDirAtRevision(h.a, "pkg")
	requireList(t, "FilesUnderDirAtRevision(A, pkg)", files, err)
	entries, err := h.TreeEntriesUnderDirAtRevision(h.u, "pkg")
	requireList(t, "TreeEntriesUnderDirAtRevision(U, pkg)", entries, err,
		gitrepo.TreeEntry{Path: "link", Kind: gitrepo.TreeEntrySymlink},
		gitrepo.TreeEntry{Path: "module", Kind: gitrepo.TreeEntrySubmodule},
		gitrepo.TreeEntry{Path: "plain.txt", Kind: gitrepo.TreeEntryFile},
		gitrepo.TreeEntry{Path: "sub/deep.txt", Kind: gitrepo.TreeEntryFile},
		gitrepo.TreeEntry{Path: "sub/run.sh", Kind: gitrepo.TreeEntryExecutable})
	entries, err = h.TreeEntriesUnderDirAtRevision(h.a, "pkg")
	requireList(t, "TreeEntriesUnderDirAtRevision(A, pkg)", entries, err)

	dirs, err := h.SubdirsAtRevision(h.b, "")
	requireList(t, "SubdirsAtRevision(B, root)", dirs, err, "docs", "runs")
	dirs, err = h.SubdirsAtRevision(h.b, "runs")
	requireList(t, "SubdirsAtRevision(B, runs)", dirs, err, "a")
	dirs, err = h.SubdirsAtRevision(h.b, "absent")
	requireList(t, "SubdirsAtRevision(B, absent)", dirs, err)

	written := filepath.Join(t.TempDir(), "tree")
	if err := h.WriteTreeAtRevision(h.u, written); err != nil {
		t.Fatalf("WriteTreeAtRevision(U) error = %v; want nil", err)
	}
	for name, want := range map[string]string{statusPath: "l1\nl2\nl3\nl4\n", "pkg/sub/run.sh": "#!/bin/sh\n"} {
		content, err := os.ReadFile(filepath.Join(written, name))
		requireRead(t, name+" written from U", string(content), err, want)
	}
	for _, name := range []string{"docs", "pkg/link"} {
		if _, err := os.Lstat(filepath.Join(written, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s written from U: Lstat error = %v; want it absent", name, err)
		}
	}
	// Windows stores no executable bit.
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(written, "pkg/sub/run.sh")); err != nil || info.Mode().Perm()&0o100 == 0 {
			t.Errorf("run.sh written from U: stat = %v, %v; want the owner's execute bit set", info, err)
		}
	}

	readWithAMissingSubtree(t)
	readTreeOutOfOrder(t)
}

// readTreeOutOfOrder checks that a listing holds every name of a tree whose entries git did not sort.
func readTreeOutOfOrder(t *testing.T) {
	t.Helper()

	dir, repo := newRepo(t)
	filekit.WriteIn(t, dir, "blob", "x")
	blob, err := hex.DecodeString(gitkit.Git(t, dir, "hash-object", "-w", "blob"))
	if err != nil {
		t.Fatalf("decode the blob's name: %v", err)
	}
	filekit.WriteIn(t, dir, "rawtree", "100644 b\x00"+string(blob)+"100644 a\x00"+string(blob))
	tree := gitkit.Git(t, dir, "hash-object", "-t", "tree", "--literally", "-w", "rawtree")
	commit := gitkit.Git(t, dir, "commit-tree", tree, "-m", "out of order")

	files, err := repo.FilesUnderDirAtRevision(commit, "")
	requireList(t, "FilesUnderDirAtRevision of an unsorted tree", files, err, "a", "b")
}

// readWithAMissingSubtree checks that the reads that walk a whole tree fail on a directory whose tree object is gone.
func readWithAMissingSubtree(t *testing.T) {
	t.Helper()

	dir, repo := newRepo(t)
	filekit.WriteIn(t, dir, "pkg/sub/deep.txt", "deep")
	commitAll(t, dir, "add pkg")
	head := gitkit.RevParse(t, dir, "HEAD")
	subtree := gitkit.RevParse(t, dir, "HEAD:pkg/sub")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", subtree[:2], subtree[2:])); err != nil {
		t.Fatalf("remove the tree of pkg/sub: %v", err)
	}

	_, filesErr := repo.FilesUnderDirAtRevision(head, "pkg")
	_, entriesErr := repo.TreeEntriesUnderDirAtRevision(head, "pkg")
	_, detailErr := repo.CommitDetail(head)
	writeErr := repo.WriteTreeAtRevision(head, t.TempDir())
	for call, err := range map[string]error{
		"FilesUnderDirAtRevision":       filesErr,
		"TreeEntriesUnderDirAtRevision": entriesErr,
		"CommitDetail of a root commit": detailErr,
		"WriteTreeAtRevision":           writeErr,
	} {
		if !errors.Is(err, plumbing.ErrObjectNotFound) {
			t.Errorf("%s with a missing subtree: error = %v; want ErrObjectNotFound", call, err)
		}
	}
}

// readFirstParents checks the walks of the main line, which leave out the side commit S.
func (h historyRepo) readFirstParents(t *testing.T) {
	shas, err := h.FirstParentSHAs(h.g)
	requireList(t, "FirstParentSHAs(G)", shas, err, h.g, h.f, h.m, h.b, h.a)
	parents, err := h.FirstParentsNotIn(h.g, h.b)
	if want := map[string]string{h.g: h.f, h.f: h.m, h.m: h.b, h.s: h.b}; err != nil || !maps.Equal(parents, want) {
		t.Errorf("FirstParentsNotIn(G, B) = (%v, %v); want (%v, nil)", parents, err, want)
	}

	for _, tt := range []struct {
		name, path string
		limit      int
		floor      string
		want       []string
	}{
		{"a file takes the merge and the deletion", "dir/b.txt", 0, "", []string{h.g, h.f, h.m}},
		{"a directory counts the changes under it", "dir", 0, "", []string{h.g, h.f, h.m}},
		{"the root commit changes every path it holds", "a.txt", 0, "", []string{h.a}},
		{"a glob is matched literally", "*.txt", 0, "", nil},
		{"a limit keeps the newest", "dir/b.txt", 2, "", []string{h.g, h.f}},
		{"a floor leaves out itself and every older commit", "dir/b.txt", 0, h.m, []string{h.g, h.f}},
	} {
		shas, err := h.FirstParentPathCommits(h.g, tt.path, tt.limit, tt.floor)
		requireList(t, "FirstParentPathCommits: "+tt.name, shas, err, tt.want...)
	}

	messages, err := h.FirstParentMessagesContaining(h.g, "Key:")
	requireList(t, "FirstParentMessagesContaining(G, Key:)", messages, err, gitrepo.CommitMessage{SHA: h.b, Message: "commit B\n\nKey: one\n"})
	messages, err = h.FirstParentMessagesContaining(h.g, "key:")
	requireList(t, "FirstParentMessagesContaining(G, key:)", messages, err, gitrepo.CommitMessage{SHA: h.g, Message: "commit G\n\nkey: lower case\n"})

	chain, err := h.FirstParentChain(h.g)
	var chained []string
	for _, commit := range chain {
		chained = append(chained, commit.SHA)
	}
	requireList(t, "SHAs of FirstParentChain(G)", chained, err, h.a, h.b, h.m, h.f, h.g)
	if len(chain) != 5 {
		return
	}
	want := gitrepo.ChainCommit{
		SHA: h.b, Tree: treeSHA(t, h.dir, h.b), Message: "commit B\n\nKey: one\n",
		AuthorName: "Ada Author", AuthorEmail: "ada@author.example", Authored: parseDate(t, dateB).Add(-time.Hour),
		CommitterName: "Cid Committer", CommitterEmail: "cid@committer.example", Committed: parseDate(t, dateB),
	}
	if chain[1] != want {
		t.Errorf("FirstParentChain(G)[1] = %+v; want %+v", chain[1], want)
	}
	if chain[4].Message != "commit G\n\nkey: lower case\n" {
		t.Errorf("FirstParentChain(G)[4].Message = %q; want the signed commit's message alone", chain[4].Message)
	}
}

// readTagsAndBranches checks the tag and branch listings, each ref peeled to its commit and dated.
func (h historyRepo) readTagsAndBranches(t *testing.T) {
	row := func(name, commit string, committed time.Time) string {
		return fmt.Sprintf("%s %s %s", name, commit, committed.UTC().Format(time.RFC3339))
	}
	tags := func(prefix string) ([]string, error) {
		refs, err := h.TagRefs(prefix)
		var rows []string
		for _, ref := range refs {
			rows = append(rows, row(ref.Name, ref.Commit, ref.Committed))
		}
		return rows, err
	}
	rows, err := tags("archive/")
	requireList(t, "TagRefs(archive/)", rows, err, "archive/a/1 "+h.a+" "+dateA, "archive/b/2 "+h.m+" "+dateM)
	rows, err = tags("nope/")
	requireList(t, "TagRefs(nope/)", rows, err)

	// git creates a ref's lock file empty, writes the new value into it and renames it over the ref:
	// these stand for one update caught before its write and one caught before its rename.
	filekit.WriteIn(t, h.dir, ".git/refs/heads/pair/z.lock", "")
	filekit.WriteIn(t, h.dir, ".git/refs/heads/side.lock", h.a+"\n")
	branches, err := h.BranchRefs()
	rows = nil
	for _, ref := range branches {
		rows = append(rows, row(ref.Name, ref.Commit, ref.Committed))
	}
	requireList(t, "BranchRefs()", rows, err,
		"main "+h.g+" "+dateG, "pair/x "+h.a+" "+dateA, "side "+h.s+" "+dateS, "up "+h.u+" "+dateU)
}

// readLog checks the walk from M under each shape of query.
func (h historyRepo) readLog(t *testing.T) {
	// plainCommit accepts every commit but the merge.
	plainCommit := func(message string) bool { return strings.HasPrefix(message, "commit ") }
	for _, tt := range []struct {
		name  string
		query gitrepo.LogQuery
		want  []string
	}{
		{"every parent", gitrepo.LogQuery{}, []string{h.m, h.s, h.b, h.a}},
		{"first parent only", gitrepo.LogQuery{FirstParent: true}, []string{h.m, h.b, h.a}},
		{"first parent since a date", gitrepo.LogQuery{FirstParent: true, Since: parseDate(t, dateB)}, []string{h.m, h.b}},
		{"every parent since a date", gitrepo.LogQuery{Since: parseDate(t, dateS)}, []string{h.m, h.s}},
		{"path prefix", gitrepo.LogQuery{PathPrefix: "runs"}, []string{h.b, h.a}},
		{"first parent through a message filter", gitrepo.LogQuery{FirstParent: true, MessageFilter: plainCommit}, []string{h.b, h.a}},
		{"first parent through a message filter with a limit", gitrepo.LogQuery{FirstParent: true, MessageFilter: plainCommit, Limit: 1}, []string{h.b}},
		{"message filter with a limit", gitrepo.LogQuery{MessageFilter: plainCommit, Limit: 1}, []string{h.s}},
	} {
		commits, err := h.Log(h.m, tt.query)
		var shas []string
		for _, commit := range commits {
			shas = append(shas, commit.SHA)
			if tt.query.PathPrefix != "" && !slices.Equal(commit.Paths, []string{statusPath}) {
				t.Errorf("Log(%s) commit %s Paths = %v; want [%s]", tt.name, commit.SHA, commit.Paths, statusPath)
			}
		}
		requireList(t, "Log("+tt.name+")", shas, err, tt.want...)
	}

	newest, err := h.Log(h.m, gitrepo.LogQuery{Limit: 1})
	if err != nil || len(newest) != 1 || newest[0].SHA != h.m || !slices.Equal(newest[0].Parents, []string{h.b, h.s}) ||
		newest[0].Paths != nil || !newest[0].Committed.Equal(parseDate(t, dateM)) {
		t.Errorf("Log(limit) = (%+v, %v); want M alone with parents B and S, no paths and M's date", newest, err)
	}
}

// readLines checks the lines a commit replaces and the main-line commit that brought each line.
func (h historyRepo) readLines(t *testing.T) {
	for _, tt := range []struct {
		name, sha string
		want      map[string][]int
	}{
		{"two rewritten lines beside an added file", h.b, map[string][]int{statusPath: {2, 3}}},
		{"two files", h.f, map[string][]int{statusPath: {1}, "dir/b.txt": {1}}},
		{"a root commit", h.a, map[string][]int{}},
		{"a merge that only adds a file", h.m, map[string][]int{}},
	} {
		lines, err := h.PreImageLines(tt.sha)
		requireRead(t, "PreImageLines: "+tt.name, lines, err, tt.want)
	}

	blamed, err := h.BlameLines(h.m, statusPath, []int{1, 2, 3})
	requireRead(t, "BlameLines(M, status)", blamed, err, map[int]string{1: h.a, 2: h.b, 3: h.a})
	blamed, err = h.BlameLines(h.m, "dir/b.txt", []int{1})
	requireRead(t, "BlameLines(M, dir/b.txt)", blamed, err, map[int]string{1: h.m})
	if blamed, err := h.BlameLines(h.m, statusPath, nil); err != nil || len(blamed) != 0 {
		t.Errorf("BlameLines(M, status, no lines) = (%v, %v); want none", blamed, err)
	}
}
