// flows_integration_test.go runs the package's broad flows over real repositories, one for each family of operations:
// reads, local writes, push and fetch, the remote-refs lock and the tree stream.
// A flow asserts outcomes and repository state, and a new git effect extends its family's flow.

package gitrepo_test

import (
	"archive/tar"
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// flowCommitAll commits every change in dir under message and returns the commit.
func flowCommitAll(t *testing.T, dir, message string) string {
	t.Helper()
	gitkit.Git(t, dir, "add", "-A")
	gitkit.Git(t, dir, "commit", "-m", message)
	return gitrepo.RigRefSHA(t, dir, "HEAD")
}

// flowBranch commits one file on a new branch of dir started at main, leaves main checked out and returns the commit.
func flowBranch(t *testing.T, dir, branch string) string {
	t.Helper()
	gitkit.Git(t, dir, "checkout", "-q", "-b", branch, "main")
	tip := gitrepo.RigCommit(t, dir, branch+".txt", branch)
	gitkit.Git(t, dir, "checkout", "-q", "main")
	return tip
}

// flowFile returns the content of the file name below dir.
func flowFile(t *testing.T, dir, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", name, err)
	}
	return string(content)
}

// flowWrite writes content to the file name below dir, making its parent directories.
func flowWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
}

// flowTar returns the content of each entry of a tar stream by name, a symbolic link's entry holding its target.
func flowTar(t *testing.T, stream io.Reader) map[string]string {
	t.Helper()
	entries := map[string]string{}
	reader := tar.NewReader(stream)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return entries
		}
		if err != nil {
			t.Fatalf("tar Next(): %v", err)
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read the tar entry %s: %v", header.Name, err)
		}
		entries[header.Name] = string(content) + header.Linkname
	}
}

func TestReadsFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	remote, dir := gitrepo.NewRigRemote(t)
	repo := gitrepo.New(dir)
	seed := gitrepo.RigRefSHA(t, dir, "HEAD")
	flowWrite(t, dir, "a.txt", "one\n")
	flowWrite(t, dir, "dir/b.txt", "two\n")
	base := flowCommitAll(t, dir, "base")
	gitkit.Git(t, dir, "checkout", "-q", "-b", "side")
	flowWrite(t, dir, "side.txt", "side\n")
	side := flowCommitAll(t, dir, "side\n\nKey: side")
	gitkit.Git(t, dir, "checkout", "-q", "main")
	flowWrite(t, dir, "c.txt", "c\n")
	flowWrite(t, dir, "dir/b.txt", "TWO\nthree\n")
	second := flowCommitAll(t, dir, "second\n\nKey-One: one\nKey-Two: two\nKey-Two: three")
	gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge side", "side")
	merge := gitrepo.RigRefSHA(t, dir, "HEAD")
	gitkit.Git(t, dir, "tag", "light", base)
	gitkit.Git(t, dir, "tag", "-a", "-m", "annotated", "archive/a", second)
	gitkit.Git(t, dir, "config", "readtest.key", "value")
	flowWrite(t, dir, ".git/info/exclude", "x.log\n")
	flowWrite(t, dir, "staged.txt", "staged\n")
	gitkit.Git(t, dir, "add", "staged.txt")
	flowWrite(t, dir, "dir/b.txt", "edited\n")
	flowWrite(t, dir, "u.txt", "untracked\n")
	flowWrite(t, dir, "x.log", "ignored\n")

	// equal fails the test unless a read succeeded with exactly want.
	equal := func(t *testing.T, call string, got any, err error, want any) {
		t.Helper()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = (%+v, %v); want (%+v, nil)", call, got, err, want)
		}
	}

	t.Run("Ancestry", func(t *testing.T) {
		counts, err := repo.AheadBehind(second, "side")
		equal(t, "AheadBehind(second, side)", counts, err, gitrepo.AheadBehind{Ahead: 1, Behind: 1})
		counts, err = repo.AheadBehind(merge, second)
		equal(t, "AheadBehind(merge, second)", counts, err, gitrepo.AheadBehind{Ahead: 2})
		if _, err := repo.AheadBehind("main", "no-such-branch"); err == nil {
			t.Error("AheadBehind(main, no-such-branch) error = nil; want an error")
		}
		for _, rev := range []string{"main", merge} {
			got, err := repo.ResolveSHA(rev)
			equal(t, "ResolveSHA("+rev+")", got, err, merge)
		}
		if _, err := repo.ResolveSHA("no-such-ref-anywhere"); err == nil {
			t.Error("ResolveSHA(no-such-ref-anywhere) error = nil; want an error")
		}
		notIn, err := repo.CommitsNotIn(merge, second)
		equal(t, "CommitsNotIn(merge, second)", notIn, err, []string{merge, side})
		ancestors, err := repo.AncestorSHAs(second)
		equal(t, "AncestorSHAs(second)", ancestors, err, []string{second, base, seed})
		is, err := repo.IsAncestor(base, merge)
		equal(t, "IsAncestor(base, merge)", is, err, true)
		is, err = repo.IsAncestor(side, second)
		equal(t, "IsAncestor(side, second)", is, err, false)
		fork, err := repo.MergeBase(second, side)
		equal(t, "MergeBase(second, side)", fork, err, base)
		shares, err := repo.SharesHistory("main", "side")
		equal(t, "SharesHistory(main, side)", shares, err, true)
		resolved, err := repo.ResolveSHA("origin/main")
		equal(t, "ResolveSHA(origin/main)", resolved, err, seed)
	})

	t.Run("FirstParentLine", func(t *testing.T) {
		shas, err := repo.FirstParentSHAs(merge)
		equal(t, "FirstParentSHAs(merge)", shas, err, []string{merge, second, base, seed})
		parents, err := repo.FirstParentsNotIn(merge, second)
		equal(t, "FirstParentsNotIn(merge, second)", parents, err, map[string]string{merge: second, side: base})
		touching, err := repo.FirstParentPathCommits(merge, "side.txt", 0, "")
		equal(t, "FirstParentPathCommits(side.txt)", touching, err, []string{merge})
		chain, err := repo.FirstParentChain(merge)
		var chained []string
		for _, commit := range chain {
			chained = append(chained, commit.SHA)
		}
		equal(t, "FirstParentChain(merge)", chained, err, []string{seed, base, second, merge})
		containing, err := repo.FirstParentMessagesContaining(merge, "Key-One:")
		equal(t, "FirstParentMessagesContaining(Key-One:)", containing, err,
			[]gitrepo.CommitMessage{{SHA: second, Message: "second\n\nKey-One: one\nKey-Two: two\nKey-Two: three\n"}})
		messages, err := repo.FirstParentMessages(seed + "..HEAD")
		if err != nil || len(messages) != 3 || messages[0].SHA != merge || messages[2].SHA != base {
			t.Errorf("FirstParentMessages(seed..HEAD) = (%+v, %v); want merge, second and base", messages, err)
		}
	})

	t.Run("Commits", func(t *testing.T) {
		detail, err := repo.CommitDetail(second)
		equal(t, "CommitDetail(second).Paths", detail.Paths, err, []string{"c.txt", "dir/b.txt"})
		found, err := repo.CommitsWithSubject("second")
		if err != nil || len(found) != 1 || found[0].SHA != second {
			t.Errorf("CommitsWithSubject(second) = (%+v, %v); want the one commit %s", found, err, second)
		}
		past := gitrepo.CommitQuery{Tips: []string{"HEAD"}, HideRefs: []gitrepo.RefSet{gitrepo.RemoteBranches}}
		count, err := repo.CountCommits(past)
		equal(t, "CountCommits(past origin)", count, err, 4)
		listed, err := repo.Commits(gitrepo.CommitQuery{Tips: []string{"HEAD"}, Hide: []string{second}})
		equal(t, "Commits(HEAD not second)", listed, err, []string{merge, side})
		recent, err := repo.RecentMessages("HEAD", 1)
		if err != nil || len(recent) != 1 || !strings.HasPrefix(recent[0], "merge side") {
			t.Errorf("RecentMessages(HEAD, 1) = (%q, %v); want the merge's message", recent, err)
		}
		scan, err := repo.TrailerScan([]string{"Key-Two"})
		want := gitrepo.CommitTrailers{SHA: second, Values: [][]string{{"two", "three"}}}
		if err != nil || !slices.ContainsFunc(scan, func(entry gitrepo.CommitTrailers) bool { return reflect.DeepEqual(entry, want) }) {
			t.Errorf("TrailerScan(Key-Two) = (%+v, %v); want it to hold %+v", scan, err, want)
		}
		subjects, err := repo.CommitSubjects([]string{second, base})
		if err != nil || len(subjects) != 2 || subjects[0].Subject != "second" || subjects[1].Subject != "base" {
			t.Errorf("CommitSubjects() = (%+v, %v); want second then base", subjects, err)
		}
		author, err := repo.AuthorOf(second)
		equal(t, "AuthorOf(second).Email", author.Email, err, gitkit.Git(t, dir, "show", "-s", "--format=%ae", second))
		added, err := repo.AddedFilesInCommits(base, merge)
		slices.Sort(added)
		equal(t, "AddedFilesInCommits(base, merge)", added, err, []string{"c.txt", "side.txt"})
	})

	t.Run("ReportsOverHistory", func(t *testing.T) {
		tags, err := repo.TagRefs("archive/")
		if err != nil || len(tags) != 1 || tags[0].Name != "archive/a" || tags[0].Commit != second {
			t.Errorf("TagRefs(archive/) = (%+v, %v); want archive/a at %s", tags, err, second)
		}
		branches, err := repo.BranchRefs()
		if err != nil || len(branches) != 2 || branches[0].Name != "main" || branches[0].Commit != merge || branches[1].Commit != side {
			t.Errorf("BranchRefs() = (%+v, %v); want main at the merge and side", branches, err)
		}
		log, err := repo.Log(merge, gitrepo.LogQuery{FirstParent: true, PathPrefix: "dir"})
		var logged []string
		for _, commit := range log {
			logged = append(logged, commit.SHA)
		}
		equal(t, "Log(first parent, dir)", logged, err, []string{second, base})
		subdirs, err := repo.SubdirsAtRevision(merge, "")
		equal(t, "SubdirsAtRevision(merge)", subdirs, err, []string{"dir"})
		removed, err := repo.PreImageLines(second)
		equal(t, "PreImageLines(second)", removed, err, map[string][]int{"dir/b.txt": {1}})
		blame, err := repo.BlameLines(merge, "dir/b.txt", []int{1, 2})
		equal(t, "BlameLines(dir/b.txt)", blame, err, map[int]string{1: second, 2: second})
	})

	t.Run("Trees", func(t *testing.T) {
		content, err := repo.FileAtRevision(base, "a.txt")
		equal(t, "FileAtRevision(base, a.txt)", string(content), err, "one\n")
		if _, err := repo.FileAtRevision(base, "c.txt"); !errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			t.Errorf("FileAtRevision(base, c.txt) error = %v; want ErrPathNotAtRevision", err)
		}
		content, found, err := repo.FileAt("refs/tags/archive/a", "c.txt")
		if err != nil || !found || string(content) != "c\n" {
			t.Errorf("FileAt(archive/a, c.txt) = (%q, %v, %v); want (c, true, nil)", content, found, err)
		}
		inDir, err := repo.FilesInDirAtRevision(merge, "dir")
		equal(t, "FilesInDirAtRevision(dir)", inDir, err, []string{"b.txt"})
		under, err := repo.FilesUnderDirAtRevision(merge, "dir")
		equal(t, "FilesUnderDirAtRevision(dir)", under, err, []string{"b.txt"})
		entries, err := repo.TreeEntriesUnderDirAtRevision(merge, "dir")
		equal(t, "TreeEntriesUnderDirAtRevision(dir)", entries, err, []gitrepo.TreeEntry{{Path: "b.txt", Kind: gitrepo.TreeEntryFile}})
		dirs, err := repo.TreeDirs(second)
		equal(t, "TreeDirs(second)", dirs, err, []string{"dir"})
		has, err := repo.TreeHasDir("HEAD", "dir")
		equal(t, "TreeHasDir(HEAD, dir)", has, err, true)
		files, err := repo.TreeFiles(base)
		var paths []string
		for _, file := range files {
			paths = append(paths, file.Path)
		}
		equal(t, "TreeFiles(base)", paths, err, []string{"a.txt", "dir/b.txt", "seed.txt"})
		if len(files) > 0 {
			blob, err := repo.Blob(files[0].Object)
			equal(t, "Blob(a.txt)", string(blob), err, "one\n")
		}
		written := filepath.Join(t.TempDir(), "written")
		if err := repo.WriteTreeAtRevision(base, written); err != nil {
			t.Fatalf("WriteTreeAtRevision(base) error = %v", err)
		}
		if got := flowFile(t, written, "a.txt"); got != "one\n" {
			t.Errorf("a.txt written from base = %q; want one", got)
		}
	})

	t.Run("Diffs", func(t *testing.T) {
		changes, err := repo.TreeChanges(base, second)
		if err != nil || len(changes) != 2 || changes[0].Path != "c.txt" || changes[1].Path != "dir/b.txt" {
			t.Errorf("TreeChanges(base, second) = (%+v, %v); want c.txt and dir/b.txt", changes, err)
		}
		lines, err := repo.LineCounts(base, second)
		equal(t, "LineCounts(base, second)", lines, err,
			[]gitrepo.LineCount{{Path: "c.txt", Added: 1}, {Path: "dir/b.txt", Added: 2, Deleted: 1}})
		added, err := repo.AddedLines(base, second)
		equal(t, "AddedLines(base, second)", added, err, []string{"c", "TWO", "three"})
		id, err := repo.PatchID([]byte(gitkit.Git(t, dir, "diff", base, second) + "\n"))
		if err != nil || id == "" {
			t.Errorf("PatchID() = (%q, %v); want an id", id, err)
		}
	})

	t.Run("RefsBranchesAndWorktrees", func(t *testing.T) {
		tags, err := repo.ForEachRef("refs/tags")
		if err != nil || len(tags) != 2 || tags[0].Name != "refs/tags/archive/a" || tags[1].Name != "refs/tags/light" {
			t.Errorf("ForEachRef(refs/tags) = (%+v, %v); want archive/a and light", tags, err)
		}
		peeled, err := repo.VerifyCommit("refs/tags/archive/a")
		equal(t, "VerifyCommit(archive/a)", peeled, err, second)
		symbolic, err := repo.SymbolicRef("HEAD")
		equal(t, "SymbolicRef(HEAD)", symbolic, err, "refs/heads/main")
		branch, detached, err := repo.HeadBranchThroughGit()
		if err != nil || branch != "main" || detached {
			t.Errorf("HeadBranchThroughGit() = (%q, %v, %v); want (main, false, nil)", branch, detached, err)
		}
		upstream, err := repo.HeadUpstreamRef()
		equal(t, "HeadUpstreamRef()", upstream, err, "refs/remotes/origin/main")
		upstream, err = repo.BranchUpstreamRef("side")
		equal(t, "BranchUpstreamRef(side)", upstream, err, "")
		sha, err := repo.UpstreamSHA()
		equal(t, "UpstreamSHA()", sha, err, seed)
		unpushed, err := repo.HasUnpushed()
		equal(t, "HasUnpushed()", unpushed, err, true)
		unpulled, err := repo.HasUnpulled()
		equal(t, "HasUnpulled()", unpulled, err, false)
		worktrees, err := repo.Worktrees()
		if err != nil || len(worktrees) != 1 || worktrees[0].Head != merge || worktrees[0].Branch != "main" || !worktrees[0].Main {
			t.Errorf("Worktrees() = (%+v, %v); want the main worktree at the merge", worktrees, err)
		}
	})

	t.Run("ConfigAndRemotes", func(t *testing.T) {
		value, found, err := repo.Config("readtest.key")
		if err != nil || !found || value != "value" {
			t.Errorf("Config(readtest.key) = (%q, %v, %v); want (value, true, nil)", value, found, err)
		}
		entries, err := repo.ConfigEntries(`^readtest\.`)
		equal(t, "ConfigEntries(readtest)", entries, err, []gitrepo.ConfigEntry{{Key: "readtest.key", Value: "value"}})
		value, found, err = repo.LocalConfig("branch.main.remote")
		if err != nil || !found || value != "origin" {
			t.Errorf("LocalConfig(branch.main.remote) = (%q, %v, %v); want (origin, true, nil)", value, found, err)
		}
		names, err := repo.RemoteNames()
		equal(t, "RemoteNames()", names, err, []string{"origin"})
		url, err := repo.RemoteURL("origin")
		equal(t, "RemoteURL(origin)", url, err, remote)
		if _, err := repo.RemoteURL("upstream"); !errors.Is(err, gitrepo.ErrRemoteNotConfigured) {
			t.Errorf("RemoteURL(upstream) error = %v; want ErrRemoteNotConfigured", err)
		}
		refspecs, err := repo.RemoteFetchRefspecs("origin")
		equal(t, "RemoteFetchRefspecs(origin)", refspecs, err, []string{"+refs/heads/*:refs/remotes/origin/*"})
		if _, err := repo.RemoteFetchRefspecs("upstream"); !errors.Is(err, gitrepo.ErrRemoteNotConfigured) {
			t.Errorf("RemoteFetchRefspecs(upstream) error = %v; want ErrRemoteNotConfigured", err)
		}
		listing, err := repo.ListRemote("origin", gitrepo.RemoteQuery{Patterns: []string{"refs/heads/*"}})
		if tip, listed := listing.Tip("refs/heads/main"); err != nil || !listed || tip != seed {
			t.Errorf("ListRemote(origin) = (%+v, %v); want main at %s", listing, err, seed)
		}
	})

	t.Run("StatusAndFiles", func(t *testing.T) {
		statuses, err := repo.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll})
		var lines []string
		for _, entry := range statuses {
			lines = append(lines, entry.String())
		}
		slices.Sort(lines)
		equal(t, "Status()", lines, err, []string{" M dir/b.txt", "?? u.txt", "A  staged.txt"})
		staged, err := repo.StagedPaths(nil)
		equal(t, "StagedPaths()", staged, err, []string{"staged.txt"})
		untracked, err := repo.UntrackedFiles()
		equal(t, "UntrackedFiles()", untracked, err, []string{"u.txt"})
		newPaths, err := repo.NewPathsIn([]string{"."})
		equal(t, "NewPathsIn(.)", newPaths, err, []string{"staged.txt", "u.txt"})
		ignored, err := repo.IgnoredPaths([]string{"u.txt", "x.log"}, gitrepo.IgnoreQuery{})
		equal(t, "IgnoredPaths()", ignored, err, []string{"x.log"})
		listed, err := repo.Files(gitrepo.FileQuery{Tracked: true, Pathspec: []string{"dir", "staged.txt"}})
		equal(t, "Files(tracked)", listed, err, []string{"dir/b.txt", "staged.txt"})
		roots, err := repo.TrackedRootEntries()
		equal(t, "TrackedRootEntries()", roots, err, []string{"a.txt", "c.txt", "dir", "seed.txt", "side.txt", "staged.txt"})
		gitDir, err := repo.GitDir()
		if err != nil {
			t.Fatalf("GitDir() error = %v", err)
		}
		entries, err := repo.IndexEntriesIn(filepath.Join(gitDir, "index"), []string{"staged.txt"})
		equal(t, "IndexEntriesIn(staged.txt)", entries, err,
			[]gitrepo.IndexEntry{{Mode: "100644", Blob: gitkit.RevParse(t, dir, ":staged.txt"), Path: "staged.txt"}})
		tree, err := repo.WorktreeTree()
		if err != nil || gitkit.Git(t, dir, "show", tree+":u.txt") != "untracked" {
			t.Errorf("WorktreeTree() = (%q, %v); want a tree holding the untracked file", tree, err)
		}
	})
}

func TestLocalWritesFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := gitrepo.NewRigRepo(t)
	repo := gitrepo.New(dir)
	head := func(t *testing.T) string {
		t.Helper()
		return gitrepo.RigRefSHA(t, dir, "HEAD")
	}

	t.Run("CommitsTakeOnlyWhatTheyAreTold", func(t *testing.T) {
		flowWrite(t, dir, "wip.txt", "wip")
		gitkit.Git(t, dir, "add", "wip.txt")
		flowWrite(t, dir, "a.txt", "a")
		before := head(t)

		if sha, committed, err := repo.StageAndCommit("none", nil); err != nil || committed || sha != "" {
			t.Errorf("StageAndCommit(nil) = (%q, %v, %v); want no commit", sha, committed, err)
		}
		if _, err := repo.CommitEmpty("must not happen"); !errors.Is(err, gitrepo.ErrIndexNotEmpty) {
			t.Errorf("CommitEmpty() over a staged file error = %v; want ErrIndexNotEmpty", err)
		}
		if got := head(t); got != before {
			t.Errorf("HEAD after the refused commits = %s; want %s", got, before)
		}
		sha, committed, err := repo.StageAndCommit("a only", []string{"a.txt"})
		if err != nil || !committed || sha != head(t) {
			t.Fatalf("StageAndCommit(a.txt) = (%q, %v, %v); want the new HEAD", sha, committed, err)
		}
		if got := gitkit.Git(t, dir, "show", "--name-only", "--format=", "HEAD"); got != "a.txt" {
			t.Errorf("files of the commit = %q; want a.txt alone", got)
		}
		sha, err = repo.CommitPathAllowEmpty("path", "a.txt")
		if err != nil || sha != head(t) || gitkit.Git(t, dir, "diff", "--cached", "--name-only") != "wip.txt" {
			t.Errorf("CommitPathAllowEmpty() = (%q, %v); want a new HEAD with wip.txt still staged", sha, err)
		}
		if _, committed, err = repo.StageAllAndCommit("all"); err != nil || !committed || gitkit.GitStatusPorcelain(t, dir) != "" {
			t.Errorf("StageAllAndCommit() = (%v, %v); want a commit leaving a clean tree", committed, err)
		}
		parentTree := gitkit.RevParse(t, dir, "HEAD^{tree}")
		sha, err = repo.CommitEmpty("empty")
		if err != nil || gitkit.RevParse(t, dir, sha+"^{tree}") != parentTree {
			t.Errorf("CommitEmpty() = (%q, %v); want a commit with its parent's tree", sha, err)
		}

		flowWrite(t, dir, "a.txt", "changed")
		flowWrite(t, dir, "new.txt", "new")
		if err := repo.StageTrackedChanges(); err != nil {
			t.Fatalf("StageTrackedChanges() error = %v", err)
		}
		if got := gitkit.Git(t, dir, "diff", "--cached", "--name-only"); got != "a.txt" {
			t.Errorf("staged by StageTrackedChanges() = %q; want a.txt alone", got)
		}
		flowCommitAll(t, dir, "settle")
	})

	t.Run("Merges", func(t *testing.T) {
		base := head(t)
		flowBranch(t, dir, "feature")
		gitrepo.RigCommit(t, dir, "seed.txt", "main")
		gitkit.Git(t, dir, "checkout", "-q", "-b", "clash", base)
		gitrepo.RigCommit(t, dir, "seed.txt", "clash")
		gitkit.Git(t, dir, "checkout", "-q", "main")
		before := head(t)

		outcome, err := repo.MergeStart("clash", false)
		if err != nil || outcome != gitrepo.MergeConflicted {
			t.Fatalf("MergeStart(clash) = (%v, %v); want MergeConflicted", outcome, err)
		}
		if got, err := repo.ConflictedFiles(); err != nil || !slices.Equal(got, []string{"seed.txt"}) {
			t.Errorf("ConflictedFiles() = (%q, %v); want seed.txt", got, err)
		}
		if heads, err := repo.MergeHeads(); err != nil || len(heads) != 1 {
			t.Errorf("MergeHeads() = (%q, %v); want the one head", heads, err)
		}
		if err := repo.ResetHard(before); err != nil {
			t.Fatalf("ResetHard() error = %v", err)
		}
		if present, err := repo.MergeHeadPresent(); err != nil || present {
			t.Errorf("MergeHeadPresent() after the reset = (%v, %v); want false", present, err)
		}

		tree, clean, err := repo.MergeTree(before, gitkit.RevParse(t, dir, "feature"))
		if err != nil || !clean {
			t.Fatalf("MergeTree() = clean %v, %v; want a clean merge", clean, err)
		}
		written, err := repo.WriteCommitTree(tree, []string{before}, "land feature")
		if err != nil || head(t) != before || gitkit.RevParse(t, dir, written+"^{tree}") != tree {
			t.Errorf("WriteCommitTree() = (%q, %v); want a commit of the tree with HEAD unmoved", written, err)
		}

		if outcome, err := repo.MergeStart("feature", true); err != nil || outcome != gitrepo.MergeStaged || head(t) != before {
			t.Fatalf("MergeStart(feature, squash) = (%v, %v); want MergeStaged with HEAD unmoved", outcome, err)
		}
		if err := repo.ResetHard(before); err != nil {
			t.Fatalf("ResetHard() error = %v", err)
		}
		if outcome, err := repo.MergeStart("feature", false); err != nil || outcome != gitrepo.MergeStaged {
			t.Fatalf("MergeStart(feature) = (%v, %v); want MergeStaged", outcome, err)
		}
		if err := repo.MergeConclude("merged feature"); err != nil {
			t.Fatalf("MergeConclude() error = %v", err)
		}
		if got := gitkit.Git(t, dir, "log", "-1", "--format=%s"); got != "merged feature" {
			t.Errorf("merge commit subject = %q; want merged feature", got)
		}
		if outcome, err := repo.MergeStart("feature", false); err != nil || outcome != gitrepo.MergeAlreadyUpToDate {
			t.Errorf("MergeStart(feature) again = (%v, %v); want MergeAlreadyUpToDate", outcome, err)
		}

		ahead := flowBranch(t, dir, "ahead")
		if outcome, err := repo.MergeStart("ahead", false); err != nil || outcome != gitrepo.MergeFastForwarded || head(t) != ahead {
			t.Errorf("MergeStart(ahead) = (%v, %v); want a fast-forward to %s", outcome, err, ahead)
		}
		merged := head(t)
		if err := repo.MergeFFOnly("clash"); err == nil || head(t) != merged {
			t.Errorf("MergeFFOnly(clash) error = %v; want a refusal with HEAD unmoved", err)
		}
	})

	t.Run("ReplaysOneCommit", func(t *testing.T) {
		pickable := flowBranch(t, dir, "pick")
		if err := repo.CherryPick(pickable); err != nil || flowFile(t, dir, "pick.txt") != "pick" {
			t.Fatalf("CherryPick() error = %v; want the commit's file", err)
		}
		before := head(t)
		var gitErr *gitexec.GitError
		if err := repo.CherryPick(gitkit.RevParse(t, dir, "clash")); !errors.As(err, &gitErr) {
			t.Errorf("CherryPick(clash) error = %v; want a *gitexec.GitError", err)
		}
		if err := repo.CherryPickAbort(); err != nil || head(t) != before || gitkit.GitStatusPorcelain(t, dir) != "" {
			t.Errorf("CherryPickAbort() error = %v; want HEAD restored and a clean tree", err)
		}
	})

	t.Run("Resets", func(t *testing.T) {
		later := head(t)
		earlier := gitkit.RevParse(t, dir, "HEAD~1")
		flowWrite(t, dir, "pick.txt", "dirty")
		if err := repo.ResetKeep(earlier); !gitrepo.IsLocalChangeRefusal(err) || head(t) != later {
			t.Errorf("ResetKeep() over a change error = %v; want git's refusal with HEAD unmoved", err)
		}
		if err := repo.ResetHard(earlier); err != nil || head(t) != earlier {
			t.Errorf("ResetHard() error = %v; want HEAD at %s", err, earlier)
		}
		if err := repo.ResetKeep(later); err != nil || head(t) != later {
			t.Errorf("ResetKeep() error = %v; want HEAD at %s", err, later)
		}
	})

	t.Run("HistoryWrites", func(t *testing.T) {
		chain, err := repo.FirstParentChain(head(t))
		if err != nil {
			t.Fatalf("FirstParentChain() error = %v", err)
		}
		imported, err := repo.ImportChain("", chain[:2])
		if err != nil || len(imported) != 2 {
			t.Fatalf("ImportChain() = (%q, %v); want two commits", imported, err)
		}
		written, err := repo.FirstParentChain(imported[1])
		if err != nil || len(written) != 2 || written[1].Tree != chain[1].Tree || written[1].Message != chain[1].Message {
			t.Errorf("FirstParentChain(imported) = (%+v, %v); want the source trees and messages", written, err)
		}
		tip := head(t)
		gitkit.Git(t, dir, "reset", "-q", "--hard", "HEAD~1")
		if err := repo.ExpireUnreachableReflog("refs/heads/main", "HEAD"); err != nil {
			t.Fatalf("ExpireUnreachableReflog() error = %v", err)
		}
		if got := gitkit.Git(t, dir, "reflog", "show", "--format=%H", "refs/heads/main"); strings.Contains(got, tip) {
			t.Errorf("reflog of main holds the unreachable %s after the expiry", tip)
		}
	})

	t.Run("OwnBranchPlumbing", func(t *testing.T) {
		dir := gitrepo.NewRigRepo(t)
		repo := gitrepo.New(dir)
		first := gitrepo.RigRefSHA(t, dir, "HEAD")
		second := gitrepo.RigCommit(t, dir, "seed.txt", "second")

		gitkit.Git(t, dir, "branch", "topic", first)
		if err := repo.UpdateRefFrom("refs/heads/topic", second, first, "move"); err != nil || gitrepo.RigRefSHA(t, dir, "topic") != second {
			t.Errorf("UpdateRefFrom() error = %v; want topic moved", err)
		}
		if err := repo.UpdateRefFrom("refs/heads/topic", first, first, "stale"); !errors.Is(err, gitrepo.ErrRefMoved) {
			t.Errorf("UpdateRefFrom(stale) error = %v; want ErrRefMoved", err)
		}

		flowWrite(t, dir, "seed.txt", "mine")
		var gitErr *gitexec.GitError
		if err := repo.ReadTreeMove(second, first); !errors.As(err, &gitErr) || flowFile(t, dir, "seed.txt") != "mine" {
			t.Errorf("ReadTreeMove() over a change error = %v; want a refusal that keeps the change", err)
		}
		if err := repo.ReadTreeReset(first, true); err != nil || flowFile(t, dir, "seed.txt") != "seed" {
			t.Errorf("ReadTreeReset() error = %v; want the first commit's content", err)
		}
		if err := repo.ReadTreeReset(second, true); err != nil {
			t.Fatalf("ReadTreeReset(second) error = %v", err)
		}

		ownIndex := flowFile(t, dir, ".git/index")
		indexCopy := filepath.Join(t.TempDir(), "index")
		if err := os.WriteFile(indexCopy, []byte(ownIndex), 0o644); err != nil {
			t.Fatalf("write the index copy: %v", err)
		}
		flowWrite(t, dir, "seed.txt", "changed")
		flowWrite(t, dir, "added", "new")
		if err := repo.StageUpdateIntoIndex(indexCopy, nil); err != nil {
			t.Fatalf("StageUpdateIntoIndex() error = %v", err)
		}
		if err := repo.StageIntoIndex(indexCopy, []string{"added"}); err != nil {
			t.Fatalf("StageIntoIndex() error = %v", err)
		}
		if err := repo.SetIndexEntry(indexCopy, "sub", "160000", first); err != nil {
			t.Fatalf("SetIndexEntry() error = %v", err)
		}
		if got, err := repo.IndexGitlinks(indexCopy, []string{"."}); err != nil || !slices.Equal(got, []string{"sub"}) {
			t.Errorf("IndexGitlinks() = (%q, %v); want sub", got, err)
		}
		tree, err := repo.WriteIndexTree(indexCopy)
		if err != nil || gitkit.Git(t, dir, "show", tree+":seed.txt") != "changed" || gitkit.Git(t, dir, "show", tree+":added") != "new" {
			t.Errorf("WriteIndexTree() = (%q, %v); want the staged contents", tree, err)
		}
		if flowFile(t, dir, ".git/index") != ownIndex {
			t.Errorf("the checkout's own index changed")
		}

		theirs := flowCommitAll(t, dir, "ours")
		gitkit.Git(t, dir, "checkout", "-q", "-b", "side", second)
		other := gitrepo.RigCommit(t, dir, "seed.txt", "theirs")
		gitkit.Git(t, dir, "checkout", "-q", "main")
		result, err := repo.MergeTreeStages(theirs, other)
		if err != nil || result.Clean || len(result.Stages) != 3 {
			t.Fatalf("MergeTreeStages() = (%+v, %v); want a conflict of three stages", result, err)
		}
		if err := repo.UpdateIndexInfo(result.Stages); err != nil {
			t.Fatalf("UpdateIndexInfo() error = %v", err)
		}
		if unmerged, err := repo.HasUnmergedEntries(); err != nil || !unmerged {
			t.Errorf("HasUnmergedEntries() = (%v, %v); want true", unmerged, err)
		}
	})
}

func TestPushAndFetchFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	namespace := gitrepo.RefNamespace{Heads: "refs/lym/heads/", Tags: "refs/lym/tags/"}

	t.Run("PushAndRebaseRetry", func(t *testing.T) {
		t.Parallel()
		remote, dir := gitrepo.NewRigRemote(t)
		repo := gitrepo.New(dir)

		gitkit.Git(t, dir, "checkout", "-q", "-b", "fresh")
		tip := gitrepo.RigCommit(t, dir, "fresh.txt", "fresh")
		if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("PushRebaseFree() of a new branch error = %v", err)
		}
		if upstream, err := repo.BranchUpstreamRef("fresh"); err != nil || upstream != "refs/remotes/origin/fresh" {
			t.Errorf("BranchUpstreamRef(fresh) = (%q, %v); want the pushed branch", upstream, err)
		}
		if got := gitrepo.RigRefSHA(t, remote, "refs/heads/fresh"); got != tip {
			t.Errorf("origin fresh = %q; want %q", got, tip)
		}
		gitkit.Git(t, dir, "checkout", "-q", "main")

		other := gitrepo.RigClone(t, remote)
		otherRepo := gitrepo.New(other)
		gitrepo.RigCommit(t, other, "b.txt", "b")
		if err := otherRepo.Push(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("Push() from the other clone error = %v", err)
		}
		gitrepo.RigCommit(t, dir, "a.txt", "a")
		if err := repo.Push(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("Push() behind the remote error = %v; want the rebase retry to recover", err)
		}
		if got := gitkit.Git(t, remote, "ls-tree", "--name-only", "main"); got != "a.txt\nb.txt\nseed.txt" {
			t.Errorf("origin main holds %q; want both clones' files", got)
		}

		if err := otherRepo.Pull(); err != nil {
			t.Fatalf("Pull() error = %v", err)
		}
		gitrepo.RigCommit(t, other, "shared.txt", "other")
		if err := otherRepo.Push(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("Push() of the conflicting file error = %v", err)
		}
		local := gitrepo.RigCommit(t, dir, "shared.txt", "local")
		if err := repo.Push(gitrepo.RefNamespace{}); !errors.Is(err, gitrepo.ErrPullRebaseFailed) {
			t.Fatalf("Push() with a rebase conflict error = %v; want ErrPullRebaseFailed", err)
		}
		if got := gitrepo.RigRefSHA(t, dir, "HEAD"); got != local || gitkit.GitStatusPorcelain(t, dir) != "" {
			t.Errorf("HEAD after the aborted rebase = %q; want %q with a clean tree", got, local)
		}
		requireNoRebaseInProgress(t, dir, "Push()")

		onRemote := gitrepo.RigRefSHA(t, remote, "refs/heads/main")
		flowWrite(t, dir, "seed.txt", "dirty")
		if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); !errors.Is(err, gitrepo.ErrPushRejected) {
			t.Errorf("PushRebaseFree() against a diverged remote error = %v; want ErrPushRejected", err)
		}
		if got := gitrepo.RigRefSHA(t, remote, "refs/heads/main"); got != onRemote || flowFile(t, dir, "seed.txt") != "dirty" {
			t.Errorf("origin main = %q and seed.txt = %q; want both untouched", got, flowFile(t, dir, "seed.txt"))
		}
	})

	t.Run("AnAuthRefusalIsItsOwnError", func(t *testing.T) {
		t.Parallel()
		remote, dir := gitrepo.NewRigRemote(t)
		hook := "#!/bin/sh\necho 'fatal: The requested URL returned error: 403' >&2\nexit 1\n"
		if err := os.WriteFile(filepath.Join(remote, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
			t.Fatalf("write the hook: %v", err)
		}
		gitrepo.RigCommit(t, dir, "a.txt", "a")
		if err := gitrepo.New(dir).PushRebaseFree(gitrepo.RefNamespace{}); !errors.Is(err, gitrepo.ErrPushAuthRefused) {
			t.Errorf("PushRebaseFree() error = %v; want ErrPushAuthRefused", err)
		}
	})

	t.Run("TheSettingsAndNamespacePickWhereAPushLands", func(t *testing.T) {
		t.Parallel()
		remote, dir := gitrepo.NewRigRemote(t)
		second, _ := gitrepo.NewRigRemote(t)
		repo := gitrepo.New(dir)
		gitkit.Git(t, dir, "remote", "add", "second", second)
		gitkit.Git(t, dir, "config", "branch.dest.pushRemote", "second")
		gitkit.Git(t, dir, "checkout", "-q", "-b", "dest")
		tip := gitrepo.RigCommit(t, dir, "dest.txt", "dest")

		if err := repo.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("PushRebaseFree() error = %v", err)
		}
		if got, other := gitrepo.RigRefSHA(t, second, "refs/heads/dest"), gitrepo.RigRefSHA(t, remote, "refs/heads/dest"); got != tip || other != "" {
			t.Errorf("dest on second, origin = %q, %q; want %q on second alone", got, other, tip)
		}
		if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/second/dest"); got != tip {
			t.Errorf("tracking ref second/dest = %q; want %q", got, tip)
		}

		gitkit.Git(t, dir, "config", "--replace-all", "remote.origin.fetch", "+refs/lym/heads/*:refs/remotes/origin/*")
		gitkit.Git(t, dir, "config", "--add", "remote.origin.fetch", "+refs/lym/tags/*:refs/tags/*")
		refspecs, err := repo.RemoteFetchRefspecs("origin")
		wantRefspecs := []string{"+refs/lym/heads/*:refs/remotes/origin/*", "+refs/lym/tags/*:refs/tags/*"}
		if err != nil || !slices.Equal(refspecs, wantRefspecs) {
			t.Errorf("RemoteFetchRefspecs(origin) = (%q, %v); want %q", refspecs, err, wantRefspecs)
		}
		gitkit.Git(t, dir, "checkout", "-q", "-b", "spaced", "main")
		spaced := gitrepo.RigCommit(t, dir, "spaced.txt", "spaced")
		if err := repo.PushRebaseFree(namespace); err != nil {
			t.Fatalf("PushRebaseFree(namespace) error = %v", err)
		}
		if got := gitrepo.RigRefSHA(t, remote, "refs/lym/heads/spaced"); got != spaced {
			t.Errorf("origin refs/lym/heads/spaced = %q; want %q", got, spaced)
		}
		if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/spaced"); got != spaced {
			t.Errorf("tracking ref origin/spaced = %q; want %q", got, spaced)
		}
		if got := gitrepo.RigRefSHA(t, remote, "refs/heads/spaced"); got != "" {
			t.Errorf("origin refs/heads/spaced = %q; want none", got)
		}
		if got := gitkit.Git(t, dir, "config", "branch.spaced.merge"); got != "refs/lym/heads/spaced" {
			t.Errorf("branch.spaced.merge = %q; want refs/lym/heads/spaced", got)
		}
		if unpushed, err := repo.HasUnpushed(); err != nil || unpushed {
			t.Errorf("HasUnpushed() = (%v, %v); want false", unpushed, err)
		}
	})

	t.Run("QueuedBranchPushesShareOneRoundAndADeclinedRefHoldsBackNoOther", func(t *testing.T) {
		t.Parallel()
		remote, dir := gitrepo.NewRigRemote(t)
		repo := gitrepo.New(dir)
		branches := []string{"one", "declined", "two"}
		tips := map[string]string{}
		for _, branch := range branches {
			tips[branch] = flowBranch(t, dir, branch)
		}
		hook := "#!/bin/sh\nwhile read old new ref; do\n  if [ \"$ref\" = refs/heads/declined ]; then exit 1; fi\ndone\n"
		if err := os.WriteFile(filepath.Join(remote, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
			t.Fatalf("write the hook: %v", err)
		}
		release, held, err := repo.TryHoldPushRound()
		if err != nil || !held {
			t.Fatalf("TryHoldPushRound() = (%v, %v); want held", held, err)
		}
		errs := make([]error, len(branches))
		var pushes sync.WaitGroup
		for i, branch := range branches {
			pushes.Go(func() { errs[i] = gitrepo.New(dir).PushBranch("origin", branch, gitrepo.RefNamespace{}) })
		}
		awaitQueuedPushes(t, filepath.Join(dir, ".git", gitrepo.PushRoundDirName), len(branches))
		if err := release(); err != nil {
			t.Fatalf("release() error = %v", err)
		}
		pushes.Wait()

		for i, branch := range branches {
			want, rejected := tips[branch], false
			if branch == "declined" {
				want, rejected = "", true
			}
			if errors.Is(errs[i], gitrepo.ErrPushRejected) != rejected || (!rejected && errs[i] != nil) {
				t.Errorf("PushBranch(%s) error = %v; want rejected %v", branch, errs[i], rejected)
			}
			if got := gitrepo.RigRefSHA(t, remote, "refs/heads/"+branch); got != want {
				t.Errorf("origin %s = %q; want %q", branch, got, want)
			}
			if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/"+branch); got != want {
				t.Errorf("tracking ref origin/%s = %q; want %q", branch, got, want)
			}
		}
	})

	t.Run("LeasedUpdatesAndRemoteDeletes", func(t *testing.T) {
		t.Parallel()
		remote, dir := gitrepo.NewRigRemote(t)
		repo := gitrepo.New(dir)
		first := gitrepo.RigRefSHA(t, dir, "HEAD")
		second := gitrepo.RigCommit(t, dir, "a.txt", "a")
		if err := repo.PushBranch("origin", "main", gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("PushBranch(main) error = %v", err)
		}

		if err := repo.UpdateRemoteBranchLeased("origin", "main", first, second, gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("UpdateRemoteBranchLeased() error = %v", err)
		}
		err := repo.UpdateRemoteBranchLeased("origin", "main", second, second, gitrepo.RefNamespace{})
		if !errors.Is(err, gitrepo.ErrLeaseRejected) || gitrepo.RigRefSHA(t, remote, "refs/heads/main") != first {
			t.Errorf("UpdateRemoteBranchLeased(stale) error = %v; want ErrLeaseRejected with the branch unmoved", err)
		}

		gitkit.Git(t, dir, "push", "origin", second+":refs/heads/doomed", second+":refs/heads/leased")
		for _, want := range []bool{true, false} {
			if deleted, err := repo.DeleteRemoteBranch("origin", "doomed", gitrepo.RefNamespace{}); err != nil || deleted != want {
				t.Errorf("DeleteRemoteBranch(doomed) = (%v, %v); want (%v, nil)", deleted, err, want)
			}
		}
		err = repo.DeleteRemoteBranchLeased("origin", "leased", first, gitrepo.RefNamespace{})
		if !errors.Is(err, gitrepo.ErrLeaseRejected) || gitrepo.RigRefSHA(t, remote, "refs/heads/leased") != second {
			t.Errorf("DeleteRemoteBranchLeased(stale) error = %v; want ErrLeaseRejected with the branch kept", err)
		}
		if err := repo.DeleteRemoteBranchLeased("origin", "leased", second, gitrepo.RefNamespace{}); err != nil {
			t.Errorf("DeleteRemoteBranchLeased() error = %v", err)
		}
		if got := gitrepo.RigRefSHA(t, remote, "refs/heads/leased"); got != "" {
			t.Errorf("origin leased = %q; want it deleted", got)
		}

		gitkit.Git(t, dir, "push", "origin", first+":"+namespace.Tag("kept"), first+":"+namespace.Tag("gone"))
		errs := repo.DeleteRemoteTagsLeased("origin",
			[]gitrepo.TagLease{{Name: "gone", Expect: first}, {Name: "kept", Expect: second}}, namespace)
		if len(errs) != 2 || errs[0] != nil || !errors.Is(errs[1], gitrepo.ErrLeaseRejected) {
			t.Errorf("DeleteRemoteTagsLeased() = %v; want the stale lease alone refused", errs)
		}
		if got := gitrepo.RigRefSHA(t, remote, namespace.Tag("kept")); got != first {
			t.Errorf("origin's kept tag = %q; want %q", got, first)
		}
		if got := gitrepo.RigRefSHA(t, remote, namespace.Tag("gone")); got != "" {
			t.Errorf("origin's gone tag = %q; want it deleted", got)
		}
	})

	t.Run("FetchAndPull", func(t *testing.T) {
		t.Parallel()
		remote, dir := gitrepo.NewRigRemote(t)
		repo := gitrepo.New(dir)
		gitkit.Git(t, dir, "push", "-u", "origin", "main:removed")
		gitkit.Git(t, dir, "branch", "--set-upstream-to=origin/main", "main")
		other := gitrepo.RigClone(t, remote)
		otherRepo := gitrepo.New(other)
		before := gitrepo.RigRefSHA(t, dir, "HEAD")
		advanced := gitrepo.RigCommit(t, other, "b.txt", "b")
		if err := otherRepo.Push(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("Push() from the other clone error = %v", err)
		}
		gitkit.Git(t, other, "push", "origin", "--delete", "removed")
		gitkit.Git(t, dir, "remote", "add", "second", remote)
		gitkit.Git(t, dir, "config", "fetch.all", "true")

		if err := repo.Fetch(); err != nil {
			t.Fatalf("Fetch() error = %v", err)
		}
		if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/second/main"); got != advanced {
			t.Errorf("second/main after a fetch with fetch.all = %q; want %q", got, advanced)
		}
		gitkit.Git(t, dir, "config", "--unset", "fetch.all")
		gitkit.Git(t, dir, "remote", "remove", "second")
		if got, head := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/main"), gitrepo.RigRefSHA(t, dir, "HEAD"); got != advanced || head != before {
			t.Errorf("origin/main, HEAD = %q, %q; want %q with HEAD unmoved", got, head, advanced)
		}
		if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/removed"); got != "" {
			t.Errorf("origin/removed = %q; want it pruned", got)
		}
		if unpulled, err := repo.HasUnpulled(); err != nil || !unpulled {
			t.Errorf("HasUnpulled() = (%v, %v); want true", unpulled, err)
		}
		if err := repo.Pull(); err != nil || gitrepo.RigRefSHA(t, dir, "HEAD") != advanced {
			t.Errorf("Pull() error = %v; want a fast-forward to %s", err, advanced)
		}

		gitrepo.RigCommit(t, other, "c.txt", "c")
		if err := otherRepo.Push(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("Push() from the other clone error = %v", err)
		}
		local := gitrepo.RigCommit(t, dir, "d.txt", "d")
		if err := repo.Pull(); err == nil || gitrepo.RigRefSHA(t, dir, "HEAD") != local {
			t.Errorf("Pull() of a diverged branch error = %v; want a refusal with HEAD unmoved", err)
		}

		gitkit.Git(t, dir, "push", "origin", "main:feat")
		if err := repo.DropRemoteTracking("origin", "feat"); err != nil || gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/feat") != "" {
			t.Errorf("DropRemoteTracking() error = %v; want the tracking ref gone", err)
		}

		gitkit.Git(t, dir, "remote", "set-url", "origin", filepath.Join(dir, "missing.git"))
		if err := repo.Fetch(); !errors.Is(err, gitrepo.ErrFetchTransport) {
			t.Errorf("Fetch() of an unreachable remote error = %v; want ErrFetchTransport", err)
		}
	})
}

// flowChild returns a command that runs this test binary as the child body env selects, over the clone at dir.
func flowChild(t *testing.T, env, dir string) (run func() ([]byte, error), start func() (io.Reader, func())) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}
	cmd := execkit.Command(binary, "-test.run=^$")
	cmd.Env = append(os.Environ(), env+"="+dir)
	start = func() (io.Reader, func()) {
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatalf("StdoutPipe() error = %v", err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("start the child: %v", err)
		}
		kill := sync.OnceFunc(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		t.Cleanup(kill)
		return stdout, kill
	}
	return cmd.CombinedOutput, start
}

func TestRemoteRefsLockFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	remote, dir := gitrepo.NewRigRemote(t)
	repo := gitrepo.New(dir)
	onRemote := func(t *testing.T) string {
		t.Helper()
		return gitrepo.RigRefSHA(t, remote, "refs/heads/main")
	}

	t.Run("OneLockServesEveryWorktreeAndFetchWaitsOnIt", func(t *testing.T) {
		linked := filepath.Join(t.TempDir(), "linked")
		gitkit.Git(t, dir, "worktree", "add", "-q", "-b", "linked", linked)
		release, err := gitrepo.New(linked).HoldRemoteRefs()
		if err != nil {
			t.Fatalf("HoldRemoteRefs() error = %v", err)
		}
		releaseOnce := sync.OnceValue(release)
		t.Cleanup(func() { _ = releaseOnce() })
		if _, held, err := repo.TryHoldRemoteRefs(); err != nil || held {
			t.Errorf("TryHoldRemoteRefs() while held = (%v, %v); want not held", held, err)
		}
		fetched := make(chan error, 1)
		go func() { fetched <- repo.Fetch() }()
		select {
		case err := <-fetched:
			t.Fatalf("Fetch() returned %v while the lock was held; want it to wait", err)
		case <-time.After(remoteRefsHeldWindow):
		}
		if err := releaseOnce(); err != nil {
			t.Fatalf("release() error = %v", err)
		}
		if err := <-fetched; err != nil {
			t.Errorf("Fetch() error = %v", err)
		}
	})

	t.Run("APushTransfersUnderTheHeldLockAndKeepsAFetchedLaterTip", func(t *testing.T) {
		pushed := gitrepo.RigCommit(t, dir, "pushed.txt", "pushed")
		tracked := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/main")
		releaseAndWait := pushUnderHeldLock(t, dir, remote, "main", pushed, func() error {
			return repo.PushBranch("origin", "main", gitrepo.RefNamespace{})
		})
		if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/main"); got != tracked {
			t.Errorf("origin/main under the held lock = %q; want it unchanged at %q", got, tracked)
		}
		other := gitrepo.RigClone(t, remote)
		later := gitrepo.RigCommit(t, other, "later.txt", "later")
		gitkit.Git(t, other, "push", "-q", "origin", "main")
		// A raw fetch bypasses the held lock, standing in for a fetch that took the lock before the push did.
		gitkit.Git(t, dir, "fetch", "-q", "origin")
		if err := releaseAndWait(); err != nil {
			t.Fatalf("PushBranch() error = %v", err)
		}
		if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/main"); got != later {
			t.Errorf("origin/main after the push recorded = %q; want the later %q", got, later)
		}
		gitkit.Git(t, dir, "merge", "-q", "--ff-only", "origin/main")
	})

	t.Run("ConcurrentFetchesAndPushesAllSucceed", func(t *testing.T) {
		// origin's main moves first, so each fetch writes the tracking ref while the pushes write theirs.
		other := gitrepo.RigClone(t, remote)
		moved := gitrepo.RigCommit(t, other, "moved.txt", "moved")
		gitkit.Git(t, other, "push", "-q", "origin", "main")

		var work sync.WaitGroup
		errs := make([]error, 8)
		for i := range 4 {
			worktree := filepath.Join(t.TempDir(), "pusher")
			branch := "pusher" + string(rune('a'+i))
			gitkit.Git(t, dir, "worktree", "add", "-q", "-b", branch, worktree)
			gitrepo.RigCommit(t, worktree, branch+".txt", branch)
			work.Go(func() { errs[2*i] = gitrepo.New(worktree).PushRebaseFree(gitrepo.RefNamespace{}) })
			work.Go(func() { errs[2*i+1] = gitrepo.New(dir).Fetch() })
		}
		work.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Errorf("concurrent fetches and pushes error = %v; want all to succeed", err)
		}
		if got := gitrepo.RigRefSHA(t, dir, "refs/remotes/origin/main"); got != moved {
			t.Errorf("origin/main after the fetches = %q; want %q", got, moved)
		}
		gitkit.Git(t, dir, "merge", "-q", "--ff-only", "origin/main")
	})

	t.Run("CoalescedPushesShareOneLockAcrossGoroutinesAndProcesses", func(t *testing.T) {
		gitrepo.RigCommit(t, dir, "goroutines.txt", "x")
		var work sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			work.Go(func() { errs[i] = repo.PushCoalesced(gitrepo.RefNamespace{}) })
		}
		work.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("PushCoalesced() in goroutines error = %v", err)
		}
		if got, want := onRemote(t), gitrepo.RigRefSHA(t, dir, "HEAD"); got != want {
			t.Errorf("origin main after the goroutines' pushes = %q; want %q", got, want)
		}

		local := gitrepo.RigCommit(t, dir, "processes.txt", "x")
		outputs := make([][]byte, 4)
		failures := make([]error, len(outputs))
		for i := range outputs {
			run, _ := flowChild(t, pushChildEnv, dir)
			work.Go(func() { outputs[i], failures[i] = run() })
		}
		work.Wait()
		for i, err := range failures {
			if err != nil {
				t.Errorf("child push failed: %v\n%s", err, outputs[i])
			}
		}
		if got := onRemote(t); got != local {
			t.Errorf("origin main = %q; want %q", got, local)
		}
	})

	t.Run("ADeadLockHolderDoesNotWedgeThePush", func(t *testing.T) {
		local := gitrepo.RigCommit(t, dir, "crash.txt", "x")
		_, start := flowChild(t, lockHolderChildEnv, dir)
		stdout, kill := start()
		if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "LOCK-HELD" {
			t.Fatalf("lock holder printed (%q, %v); want LOCK-HELD", line, err)
		}
		lockPath, err := repo.PushLockPath()
		if err != nil {
			t.Fatalf("PushLockPath() error = %v", err)
		}
		if _, free, err := lock.TryAcquireWriteLock(lockPath); err != nil || free {
			t.Fatalf("TryAcquireWriteLock() = (%v, %v); want the child to hold it", free, err)
		}
		kill()
		if err := repo.PushCoalesced(gitrepo.RefNamespace{}); err != nil {
			t.Fatalf("PushCoalesced() after the holder died error = %v", err)
		}
		if got := onRemote(t); got != local {
			t.Errorf("origin main = %q; want %q", got, local)
		}
	})
}

func TestTreeStreamFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := gitrepo.NewRigRepo(t)
	repo := gitrepo.New(dir)
	flowWrite(t, dir, ".gitignore", "ignored.txt\n")
	flowWrite(t, dir, "d/b.txt", "first\n")
	flowWrite(t, dir, "deleted.txt", "committed\n")
	flowCommitAll(t, dir, "base")
	first, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree() error = %v", err)
	}
	storeDir := t.TempDir()
	gitkit.Git(t, storeDir, "init", "--quiet")
	store := gitrepo.New(storeDir)

	t.Run("APackCarriesTheTreeAndThenOnlyWhatChanged", func(t *testing.T) {
		pack, err := repo.TreePack(first, nil)
		if err != nil || len(pack) == 0 {
			t.Fatalf("TreePack(first) = (%d bytes, %v); want a pack", len(pack), err)
		}
		storePack(t, storeDir, pack)
		if present, err := store.PresentTrees([]string{first}); err != nil || !slices.Equal(present, []string{first}) {
			t.Errorf("PresentTrees() = (%q, %v); want the carried tree", present, err)
		}
		if none, err := repo.TreePack(first, []string{first}); err != nil || none != nil {
			t.Errorf("TreePack(first, first) = (%d bytes, %v); want no pack", len(none), err)
		}
		checkout := checkOutInto(t, storeDir, first)
		if got := flowFile(t, checkout, "d/b.txt"); got != "first\n" {
			t.Errorf("d/b.txt from the store = %q; want first", got)
		}
	})

	t.Run("TheWorktreeStreamsItsOwnDifferences", func(t *testing.T) {
		if changed, err := repo.HasUncommittedChanges(); err != nil || changed {
			t.Errorf("HasUncommittedChanges() on a clean tree = (%v, %v); want false", changed, err)
		}
		flowWrite(t, dir, "d/b.txt", "edited\n")
		flowWrite(t, dir, "new.txt", "new\n")
		flowWrite(t, dir, "ignored.txt", "x\n")
		flowWrite(t, dir, ".git/info/exclude", "# comment\ninfo.log\n")
		if err := os.Remove(filepath.Join(dir, "deleted.txt")); err != nil {
			t.Fatalf("remove deleted.txt: %v", err)
		}
		if changed, err := repo.HasUncommittedChanges(); err != nil || !changed {
			t.Errorf("HasUncommittedChanges() = (%v, %v); want true", changed, err)
		}
		if info, global, err := repo.ExcludePatterns(); err != nil || !slices.Equal(info, []string{"info.log"}) || len(global) != 0 {
			t.Errorf("ExcludePatterns() = (%q, %q, %v); want info.log alone", info, global, err)
		}

		var stream bytes.Buffer
		if err := repo.WriteWorktreeTar(&stream); err != nil {
			t.Fatalf("WriteWorktreeTar() error = %v", err)
		}
		want := map[string]string{
			".gitignore": "ignored.txt\n", "d/b.txt": "edited\n", "new.txt": "new\n", "seed.txt": "seed",
		}
		if got := flowTar(t, &stream); !reflect.DeepEqual(got, want) {
			t.Errorf("WriteWorktreeTar() entries = %q; want %q", got, want)
		}

		changed, removed, err := repo.WorktreeChanges(first)
		if err != nil || !slices.Equal(changed, []string{"d/b.txt", "new.txt"}) || !slices.Equal(removed, []string{"deleted.txt"}) {
			t.Fatalf("WorktreeChanges() = (%q, %q, %v); want the edit, the new file and the removal", changed, removed, err)
		}
		stream.Reset()
		if err := repo.WriteFilesTar(&stream, append(changed, removed...)); err != nil {
			t.Fatalf("WriteFilesTar() error = %v", err)
		}
		wantFiles := map[string]string{"d/b.txt": "edited\n", "new.txt": "new\n"}
		if got := flowTar(t, &stream); !reflect.DeepEqual(got, wantFiles) {
			t.Errorf("WriteFilesTar() entries = %q; want %q", got, wantFiles)
		}
	})
}
