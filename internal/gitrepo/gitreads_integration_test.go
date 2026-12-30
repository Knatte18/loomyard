// gitreads_integration_test.go covers the typed reads of a repository, over one clone of a bare remote.
// The clone holds two commits past origin, tags of both kinds and a linked worktree.
// It also holds a staged rename and addition, an unstaged edit, and untracked and ignored files.
// The reads of a longer history run over a repository of their own.

package gitrepo_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGitReads(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("History", readHistory)

	clone, bareRemote := publishedClone(t)
	repo := gitrepo.New(clone)
	seed := gitkit.RevParse(t, clone, "HEAD")

	filekit.WriteIn(t, clone, ".gitignore", "*.log\n")
	if err := os.Mkdir(filepath.Join(clone, "dir"), 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	filekit.WriteIn(t, clone, "dir/a.txt", "a\n")
	filekit.WriteIn(t, clone, "old.txt", "old\n")
	commitAll(t, clone, "base")
	base := gitkit.RevParse(t, clone, "HEAD")
	// A plain move with both paths staged by name must read as a rename, committed and staged alike.
	move := func(from, to string) {
		if err := os.Rename(filepath.Join(clone, from), filepath.Join(clone, to)); err != nil {
			t.Fatalf("Rename: %v", err)
		}
		gitkit.Git(t, clone, "add", "--", from, to)
	}
	move("old.txt", "new.txt")
	filekit.WriteIn(t, clone, "dir/a.txt", "a\nb\n")
	commitAll(t, clone, "second\n\nKey-One: one\nKey-Two: two\nKey-Two: three")
	second := gitkit.RevParse(t, clone, "HEAD")

	gitkit.Git(t, clone, "tag", "light", base)
	gitkit.Git(t, clone, "tag", "-a", "-m", "annotated", "annotated", second)
	gitkit.Git(t, clone, "branch", "side", base)
	// A commit that only a branch other than HEAD's holds.
	extra := strings.TrimSpace(gitkit.Git(t, clone, "commit-tree", "-p", base, "-m", "extra", base+"^{tree}"))
	gitkit.Git(t, clone, "branch", "extra", extra)
	linked := filepath.Join(t.TempDir(), "linked")
	gitkit.Git(t, clone, "worktree", "add", linked, "side")
	// Git names a worktree by its real path, with forward slashes on every platform.
	realPath := func(p string) string {
		resolved, resolveErr := filepath.EvalSymlinks(p)
		if resolveErr != nil {
			t.Fatalf("EvalSymlinks(%s): %v", p, resolveErr)
		}
		return resolved
	}
	detached := filepath.Join(t.TempDir(), "detached")
	gitkit.Git(t, clone, "worktree", "add", "--detach", detached, base)
	gone := filepath.Join(t.TempDir(), "gone")
	gitkit.Git(t, clone, "worktree", "add", "--detach", gone, base)
	goneReal := realPath(gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatalf("RemoveAll(%s): %v", gone, err)
	}
	gitkit.Git(t, clone, "config", "readtest.key", "value")
	gitkit.Git(t, clone, "config", "readtest.Sub.Key", "sub value")
	// Git merges two blocks of one branch name, which its config command never writes, so the file is appended to.
	config, err := os.ReadFile(filepath.Join(clone, ".git", "config"))
	if err != nil {
		t.Fatalf("read the repository config: %v", err)
	}
	filekit.WriteIn(t, clone, ".git/config", string(config)+
		"[branch \"task.v1\"]\n\tremote = origin\n[branch \"task.v1\"]\n\tmerge = refs/heads/task.v1\n[branch \"blank\"]\n\tmerge = \n")
	filekit.WriteIn(t, clone, ".git/info/exclude", "cache/\n")
	if err := os.Mkdir(filepath.Join(clone, "cache"), 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	filekit.WriteIn(t, clone, "cache/x.txt", "ignored\n")

	move("new.txt", "renamed.txt")
	filekit.WriteIn(t, clone, "staged.txt", "staged\n")
	gitkit.Git(t, clone, "add", "staged.txt")
	filekit.WriteIn(t, clone, "dir/a.txt", "a\nb\nc\n")
	filekit.WriteIn(t, clone, "u.txt", "untracked\n")
	filekit.WriteIn(t, clone, "x.log", "ignored\n")

	t.Run("Status", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			q    gitrepo.StatusQuery
			want []string
		}{
			{"EveryChange", gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll},
				[]string{" M dir/a.txt", "?? u.txt", "A  staged.txt", "R  new.txt -> renamed.txt"}},
			{"NoUntracked", gitrepo.StatusQuery{Untracked: gitrepo.UntrackedNone},
				[]string{" M dir/a.txt", "A  staged.txt", "R  new.txt -> renamed.txt"}},
			{"APathspecLimits", gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll, Pathspec: []string{"dir"}},
				[]string{" M dir/a.txt"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				entries, err := repo.Status(tt.q)
				var got []string
				for _, entry := range entries {
					got = append(got, entry.String())
				}
				slices.Sort(got)
				want := slices.Sorted(slices.Values(tt.want))
				if err != nil || !slices.Equal(got, want) {
					t.Errorf("Status(%+v) = (%q, %v); want (%q, nil)", tt.q, got, err, want)
				}
			})
		}

		// A copy and a rename in the worktree alone each have a source record, which must not read as an entry.
		dir, own := newRepo(t)
		filekit.WriteIn(t, dir, "orig.txt", "one\ntwo\nthree\nfour\n")
		filekit.WriteIn(t, dir, "old.txt", "moved outside git\n")
		commitAll(t, dir, "base")
		// Git reports a copy only with this setting, and only of a source that changed too.
		gitkit.Git(t, dir, "config", "status.renames", "copies")
		filekit.WriteIn(t, dir, "copy.txt", "one\ntwo\nthree\nfour\n")
		filekit.WriteIn(t, dir, "orig.txt", "one\ntwo\nthree\nfour\nfive\n")
		gitkit.Git(t, dir, "add", "orig.txt", "copy.txt")
		if err := os.Rename(filepath.Join(dir, "old.txt"), filepath.Join(dir, "moved.txt")); err != nil {
			t.Fatalf("Rename(old.txt): %v", err)
		}
		gitkit.Git(t, dir, "add", "-N", "moved.txt")
		filekit.WriteIn(t, dir, "u.txt", "untracked\n")
		// A query that names no untracked mode lists the untracked file all the same.
		gitkit.Git(t, dir, "config", "status.showUntrackedFiles", "no")

		entries, err := own.Status(gitrepo.StatusQuery{})
		var got []string
		for _, entry := range entries {
			got = append(got, entry.String())
		}
		slices.Sort(got)
		want := []string{" R old.txt -> moved.txt", "?? u.txt", "C  orig.txt -> copy.txt", "M  orig.txt"}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Status() over a copy and a worktree rename = (%q, %v); want (%q, nil)", got, err, want)
		}
	})

	t.Run("Refs", func(t *testing.T) {
		t.Parallel()
		if got, found, err := repo.RefObject("refs/tags/light"); err != nil || !found || got != base {
			t.Errorf("RefObject(light) = (%q, %v, %v); want (%q, true, nil)", got, found, err, base)
		}
		if _, found, err := repo.RefObject("refs/tags/lig"); err != nil || found {
			t.Errorf("RefObject(lig) found = %v, err = %v; want false, nil, since a prefix names no ref", found, err)
		}
		wantTips := []gitrepo.RefTip{{Name: "refs/tags/light", Object: base}}
		if got, err := repo.RefTips("refs/tags/light"); err != nil || !slices.Equal(got, wantTips) {
			t.Errorf("RefTips(refs/tags/light) = (%+v, %v); want (%+v, nil)", got, err, wantTips)
		}
		tags, err := repo.ForEachRef("refs/tags")
		if err != nil || len(tags) != 2 {
			t.Fatalf("ForEachRef(refs/tags) = (%+v, %v); want the two tags", tags, err)
		}
		if commit, ok := tags[0].Commit(); tags[0].Name != "refs/tags/annotated" || tags[0].Type != "tag" || !ok || commit != second {
			t.Errorf("ForEachRef(refs/tags)[0] = %+v; want the annotated tag peeling to %s", tags[0], second)
		}
		if commit, ok := tags[1].Commit(); !ok || commit != base {
			t.Errorf("ForEachRef(refs/tags)[1].Commit() = (%q, %v); want (%q, true)", commit, ok, base)
		}
		if got, err := repo.VerifyCommit("refs/tags/annotated"); err != nil || got != second {
			t.Errorf("VerifyCommit(annotated) = (%q, %v); want (%q, nil)", got, err, second)
		}
		if got, err := repo.SymbolicRef("HEAD"); err != nil || got != "refs/heads/main" {
			t.Errorf("SymbolicRef(HEAD) = (%q, %v); want (refs/heads/main, nil)", got, err)
		}
	})

	t.Run("Branches", func(t *testing.T) {
		t.Parallel()
		got, err := repo.BranchCheckouts()
		want := []gitrepo.BranchCheckout{{Name: "extra"}, {Name: "main", WorktreePath: clone}, {Name: "side", WorktreePath: linked}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("BranchCheckouts() = (%+v, %v); want (%+v, nil)", got, err, want)
		}
		if got, err := repo.BranchUpstreamRef("main"); err != nil || got != "refs/remotes/origin/main" {
			t.Errorf("BranchUpstreamRef(main) = (%q, %v); want (refs/remotes/origin/main, nil)", got, err)
		}
		if got, err := repo.BranchUpstreamRef("side"); err != nil || got != "" {
			t.Errorf("BranchUpstreamRef(side) = (%q, %v); want (\"\", nil)", got, err)
		}
		if got, err := repo.HeadUpstreamRef(); err != nil || got != "refs/remotes/origin/main" {
			t.Errorf("HeadUpstreamRef() = (%q, %v); want (refs/remotes/origin/main, nil)", got, err)
		}
		reflog, err := repo.Reflog("refs/heads/main")
		if err != nil || len(reflog) == 0 || reflog[0].Value != second || !strings.HasPrefix(reflog[0].Subject, "commit") {
			t.Errorf("Reflog(main) = (%+v, %v); want the commit of %s first", reflog, err, second)
		}
		worktrees, err := repo.Worktrees()
		for i := range worktrees {
			worktrees[i].Path = filepath.FromSlash(worktrees[i].Path)
		}
		wantWorktrees := []gitrepo.Worktree{
			{Path: realPath(clone), Head: second, Branch: "main", Main: true},
			{Path: realPath(linked), Head: base, Branch: "side"},
			{Path: realPath(detached), Head: base, Detached: true},
			{Path: goneReal, Head: base, Detached: true, Prunable: true},
		}
		byPath := func(a, b gitrepo.Worktree) int { return strings.Compare(a.Path, b.Path) }
		slices.SortFunc(worktrees, byPath)
		slices.SortFunc(wantWorktrees, byPath)
		if err != nil || !reflect.DeepEqual(worktrees, wantWorktrees) {
			t.Errorf("Worktrees() = (%+v, %v); want (%+v, nil)", worktrees, err, wantWorktrees)
		}
	})

	t.Run("ConfigAndRemotes", func(t *testing.T) {
		t.Parallel()
		if got, found, err := repo.Config("readtest.key"); err != nil || !found || got != "value" {
			t.Errorf("Config(readtest.key) = (%q, %v, %v); want (value, true, nil)", got, found, err)
		}
		if _, found, err := repo.Config("readtest.unset"); err != nil || found {
			t.Errorf("Config(readtest.unset) found = %v, err = %v; want false, nil", found, err)
		}
		entries, err := repo.ConfigEntries(`^readtest\.`)
		want := []gitrepo.ConfigEntry{{Key: "readtest.key", Value: "value"}, {Key: "readtest.Sub.key", Value: "sub value"}}
		if err != nil || !slices.Equal(entries, want) {
			t.Errorf("ConfigEntries(^readtest.) = (%+v, %v); want (%+v, nil)", entries, err, want)
		}
		if entries, err := repo.ConfigEntries(`^readtest\.none`); err != nil || entries != nil {
			t.Errorf("ConfigEntries(^readtest.none) = (%+v, %v); want (nil, nil)", entries, err)
		}
		if got, err := repo.RemoteNames(); err != nil || !slices.Equal(got, []string{"origin"}) {
			t.Errorf("RemoteNames() = (%q, %v); want ([origin], nil)", got, err)
		}
		listing, err := repo.ListRemote("origin", gitrepo.RemoteQuery{Symrefs: true, Patterns: []string{"HEAD", "refs/heads/*"}})
		if tip, found := listing.Tip("refs/heads/main"); err != nil || !found || tip != seed || listing.Symrefs["HEAD"] != "refs/heads/main" {
			t.Errorf("ListRemote(origin) = (%+v, %v); want main at %s and HEAD naming it", listing, err, seed)
		}

		if got, err := repo.RemoteURL("origin"); err != nil || got != bareRemote {
			t.Errorf("RemoteURL(origin) = (%q, %v); want (%q, nil)", got, err, bareRemote)
		}
		if got, err := repo.RemoteURL("upstream"); !errors.Is(err, gitrepo.ErrRemoteNotConfigured) {
			t.Errorf("RemoteURL(upstream) = (%q, %v); want ErrRemoteNotConfigured, not another remote's URL", got, err)
		}
		for _, tt := range []struct {
			key, want string
			set       bool
		}{
			{"remote.origin.url", bareRemote, true},
			{"branch.task.v1.remote", "origin", true},
			{"branch.task.v1.MERGE", "refs/heads/task.v1", true},
			{"branch.blank.merge", "", true},
			{"branch.blank.remote", "", false},
			{"branch.absent.remote", "", false},
		} {
			if got, set, err := repo.LocalConfig(tt.key); err != nil || got != tt.want || set != tt.set {
				t.Errorf("LocalConfig(%s) = (%q, %v, %v); want (%q, %v, nil)", tt.key, got, set, err, tt.want, tt.set)
			}
		}
		for _, key := range []string{"user.name", "branch.remote", "branch.task."} {
			if _, _, err := repo.LocalConfig(key); err == nil {
				t.Errorf("LocalConfig(%s) error = nil; want a key it cannot read refused", key)
			}
		}
	})

	t.Run("Commits", func(t *testing.T) {
		t.Parallel()
		past := gitrepo.CommitQuery{Tips: []string{"HEAD"}, HideRefs: []gitrepo.RefSet{gitrepo.RemoteBranches}}
		if got, err := repo.Commits(past); err != nil || !slices.Equal(got, []string{second, base}) {
			t.Errorf("Commits(HEAD past origin) = (%q, %v); want ([%s %s], nil)", got, err, second, base)
		}
		if got, err := repo.CountCommits(gitrepo.CommitQuery{Tips: []string{"HEAD"}, Hide: []string{base}}); err != nil || got != 1 {
			t.Errorf("CountCommits(HEAD not base) = (%d, %v); want (1, nil)", got, err)
		}
		exceptMain := gitrepo.CommitQuery{Tips: []string{"HEAD"}, HideRefs: []gitrepo.RefSet{{Glob: "refs/heads/*", Except: []string{"refs/heads/main"}}}}
		if got, err := repo.CountCommits(exceptMain); err != nil || got != 1 {
			t.Errorf("CountCommits(HEAD not other branches) = (%d, %v); want (1, nil)", got, err)
		}
		everyTip := gitrepo.CommitQuery{
			Tips:     []string{"HEAD"},
			TipRefs:  []gitrepo.RefSet{gitrepo.LocalBranches, gitrepo.Tags},
			HideRefs: []gitrepo.RefSet{gitrepo.RemoteBranches},
		}
		if got, err := repo.CountCommits(everyTip); err != nil || got != 3 {
			t.Errorf("CountCommits(every tip past origin) = (%d, %v); want (3, nil), the extra branch's commit included", got, err)
		}
		everyTip.Hide = []string{strings.Repeat("1", 40)}
		everyTip.IgnoreMissing = true
		if got, err := repo.CountCommits(everyTip); err != nil || got != 3 {
			t.Errorf("CountCommits(every tip, unknown hidden, IgnoreMissing) = (%d, %v); want (3, nil)", got, err)
		}
		if has, err := repo.HasCommit(second); err != nil || !has {
			t.Errorf("HasCommit(second) = (%v, %v); want (true, nil)", has, err)
		}
		if has, err := repo.HasCommit(strings.Repeat("1", 40)); err != nil || has {
			t.Errorf("HasCommit(unknown) = (%v, %v); want (false, nil)", has, err)
		}
		if shares, err := repo.SharesHistory("main", "side"); err != nil || !shares {
			t.Errorf("SharesHistory(main, side) = (%v, %v); want (true, nil)", shares, err)
		}
		if got, err := repo.RecentMessages("HEAD", 1); err != nil || len(got) != 1 || !strings.HasPrefix(got[0], "second\n") {
			t.Errorf("RecentMessages(HEAD, 1) = (%q, %v); want the second commit's message alone", got, err)
		}
		messages, err := repo.FirstParentMessages(seed + "..HEAD")
		if err != nil || len(messages) != 2 || messages[0].SHA != second || messages[1].SHA != base || !strings.HasPrefix(messages[1].Message, "base") {
			t.Errorf("FirstParentMessages(seed..HEAD) = (%+v, %v); want second then base", messages, err)
		}
		scan, err := repo.TrailerScan([]string{"Key-One", "Key-Two"})
		want := gitrepo.CommitTrailers{SHA: second, Values: [][]string{{"one"}, {"two", "three"}}}
		if err != nil || len(scan) != 3 || !reflect.DeepEqual(scan[0], want) || scan[1].Values[0] != nil {
			t.Errorf("TrailerScan() = (%+v, %v); want three commits, the newest %+v", scan, err, want)
		}
		subjects, err := repo.CommitSubjects([]string{second, base})
		if err != nil || len(subjects) != 2 || subjects[0].Subject != "second" || subjects[1].Subject != "base" || !strings.HasPrefix(second, subjects[0].ShortSHA) {
			t.Errorf("CommitSubjects() = (%+v, %v); want second then base", subjects, err)
		}
		author, err := repo.AuthorOf(second)
		wantAuthor := strings.Split(gitkit.Git(t, clone, "show", "-s", "--format=%an%n%ae%n%aI", second), "\n")
		if err != nil || author.Name != wantAuthor[0] || author.Email != wantAuthor[1] || author.Date != wantAuthor[2] {
			t.Errorf("AuthorOf(second) = (%+v, %v); want %q", author, err, wantAuthor)
		}
	})

	t.Run("Trees", func(t *testing.T) {
		t.Parallel()
		if got, err := repo.TreeDirs(second); err != nil || !slices.Equal(got, []string{"dir"}) {
			t.Errorf("TreeDirs(second) = (%q, %v); want ([dir], nil)", got, err)
		}
		if has, err := repo.TreeHasDir("HEAD", "dir"); err != nil || !has {
			t.Errorf("TreeHasDir(HEAD, dir) = (%v, %v); want (true, nil)", has, err)
		}
		if has, err := repo.TreeHasDir("HEAD", "new.txt"); err != nil || has {
			t.Errorf("TreeHasDir(HEAD, new.txt) = (%v, %v); want (false, nil)", has, err)
		}
		if content, found, err := repo.FileAt("refs/tags/annotated", "dir/a.txt"); err != nil || !found || string(content) != "a\nb\n" {
			t.Errorf("FileAt(annotated, dir/a.txt) = (%q, %v, %v); want (a b, true, nil)", content, found, err)
		}
		if _, found, err := repo.FileAt("HEAD", "old.txt"); err != nil || found {
			t.Errorf("FileAt(HEAD, old.txt) found = %v, err = %v; want false, nil", found, err)
		}
		files, err := repo.TreeFiles(second)
		var paths []string
		for _, file := range files {
			paths = append(paths, file.Path)
		}
		if want := []string{".gitignore", "dir/a.txt", "new.txt", "seed.txt"}; err != nil || !slices.Equal(paths, want) || files[2].Mode != "100644" {
			t.Fatalf("TreeFiles(second) = (%+v, %v); want the files %q", files, err, want)
		}
		if content, err := repo.Blob(files[2].Object); err != nil || string(content) != "old\n" {
			t.Errorf("Blob(new.txt) = (%q, %v); want (old, nil)", content, err)
		}
	})

	t.Run("Diffs", func(t *testing.T) {
		t.Parallel()
		if got, err := repo.ChangedPaths(base, second, gitrepo.DiffQuery{}); err != nil || !slices.Equal(got, []string{"dir/a.txt", "new.txt", "old.txt"}) {
			t.Errorf("ChangedPaths(base, second) = (%q, %v); want both paths of the rename", got, err)
		}
		if got, err := repo.ChangedPaths(base, second, gitrepo.DiffQuery{Filter: "D"}); err != nil || !slices.Equal(got, []string{"old.txt"}) {
			t.Errorf("ChangedPaths(base, second, D) = (%q, %v); want ([old.txt], nil)", got, err)
		}
		if got, err := repo.StagedPaths(nil); err != nil || !slices.Equal(got, []string{"new.txt", "renamed.txt", "staged.txt"}) {
			t.Errorf("StagedPaths() = (%q, %v); want the rename split and the addition", got, err)
		}
		changes, err := repo.TreeChanges(base, second)
		if err != nil || len(changes) != 3 || changes[0].OldBlob == "" || changes[0].NewBlob == "" || changes[1].OldBlob != "" || changes[2].NewBlob != "" {
			t.Errorf("TreeChanges(base, second) = (%+v, %v); want a modification, an addition and a deletion", changes, err)
		}
		counts, err := repo.LineCounts(base, second)
		want := []gitrepo.LineCount{{Path: "dir/a.txt", Added: 1}, {Path: "new.txt"}}
		if err != nil || !slices.Equal(counts, want) {
			t.Errorf("LineCounts(base, second) = (%+v, %v); want (%+v, nil)", counts, err, want)
		}
		if got, err := repo.AddedLines(base, second); err != nil || !slices.Equal(got, []string{"b"}) {
			t.Errorf("AddedLines(base, second) = (%q, %v); want ([b], nil)", got, err)
		}
		id, err := repo.PatchID([]byte(gitkit.Git(t, clone, "diff", base, second) + "\n"))
		again, againErr := repo.PatchID([]byte(gitkit.Git(t, clone, "diff", "-U5", base, second) + "\n"))
		if err != nil || againErr != nil || id == "" || id != again {
			t.Errorf("PatchID() = (%q, %v) and (%q, %v); want one non-empty id for the same change", id, err, again, againErr)
		}
		if id, err := repo.PatchID(nil); err != nil || id != "" {
			t.Errorf("PatchID(nil) = (%q, %v); want (\"\", nil)", id, err)
		}
	})

	t.Run("IndexAndFiles", func(t *testing.T) {
		t.Parallel()
		gitDir, err := repo.GitDir()
		if err != nil {
			t.Fatalf("GitDir() error = %v", err)
		}
		entries, err := repo.IndexEntriesIn(filepath.Join(gitDir, "index"), []string{"staged.txt"})
		want := []gitrepo.IndexEntry{{Mode: "100644", Blob: gitkit.RevParse(t, clone, ":staged.txt"), Path: "staged.txt"}}
		if err != nil || !slices.Equal(entries, want) {
			t.Errorf("IndexEntriesIn(staged.txt) = (%+v, %v); want (%+v, nil)", entries, err, want)
		}
		tests := []struct {
			name string
			q    gitrepo.FileQuery
			want []string
		}{
			{"Tracked", gitrepo.FileQuery{Pathspec: []string{"dir", "staged.txt"}}, []string{"dir/a.txt", "staged.txt"}},
			{"Untracked", gitrepo.FileQuery{Untracked: true}, []string{"u.txt"}},
			{"Ignored", gitrepo.FileQuery{Untracked: true, Ignored: true}, []string{"cache/x.txt", "x.log"}},
			{"IgnoredCollapsed", gitrepo.FileQuery{Untracked: true, Ignored: true, CollapseDirs: true}, []string{"cache/", "x.log"}},
		}
		for _, tt := range tests {
			if got, err := repo.Files(tt.q); err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("Files(%s) = (%q, %v); want (%q, nil)", tt.name, got, err, tt.want)
			}
		}
		if got, err := repo.IgnoredPaths([]string{"u.txt", "x.log", "dir/"}, gitrepo.IgnoreQuery{}); err != nil || !slices.Equal(got, []string{"x.log"}) {
			t.Errorf("IgnoredPaths() = (%q, %v); want ([x.log], nil)", got, err)
		}
		if got, err := repo.IgnoredPaths([]string{"u.txt"}, gitrepo.IgnoreQuery{}); err != nil || got != nil {
			t.Errorf("IgnoredPaths(u.txt) = (%q, %v); want (nil, nil)", got, err)
		}

		changed, err := repo.WorktreeChangedFiles()
		slices.Sort(changed)
		requireList(t, "WorktreeChangedFiles()", changed, err, "dir/a.txt", "new.txt", "renamed.txt", "staged.txt", "u.txt")
		roots, err := repo.TrackedRootEntries()
		requireList(t, "TrackedRootEntries()", roots, err, ".gitignore", "dir", "renamed.txt", "seed.txt", "staged.txt")

		// An untracked nested repository with an ignored file, an empty submodule and a symlinked tracked directory.
		dir, own := newRepo(t)
		filekit.WriteIn(t, dir, ".gitignore", "*.log\n")
		commitAll(t, dir, "base")
		gitkit.MustRun(t, dir, "git", "init", "nested")
		nested := filepath.Join(dir, "nested")
		filekit.WriteIn(t, nested, "file.txt", "x\n")
		filekit.WriteIn(t, nested, "outer.log", "x\n")
		filekit.WriteIn(t, nested, "d/f.txt", "x\n")
		gitkit.Git(t, nested, "add", "d")
		gitkit.Git(t, nested, "update-index", "--add", "--cacheinfo", "160000,"+gitkit.RevParse(t, dir, "HEAD")+",sub")
		if err := os.Mkdir(filepath.Join(nested, "sub"), 0o755); err != nil {
			t.Fatalf("Mkdir(sub): %v", err)
		}
		if err := os.Rename(filepath.Join(nested, "d"), filepath.Join(nested, "e")); err != nil {
			t.Fatalf("Rename(d): %v", err)
		}
		if err := os.Symlink("e", filepath.Join(nested, "d")); err != nil {
			t.Fatalf("Symlink(d): %v", err)
		}
		wantNested := []string{"nested/d", "nested/e/f.txt", "nested/file.txt"}
		untracked, err := own.UntrackedFiles()
		requireList(t, "UntrackedFiles() over a nested repository", untracked, err, wantNested...)
		changed, err = own.WorktreeChangedFiles()
		requireList(t, "WorktreeChangedFiles() over a nested repository", changed, err, wantNested...)
	})

	t.Run("WorktreeTreeLeavesTheIndexAlone", func(t *testing.T) {
		t.Parallel()
		dir, own := newRepo(t)
		filekit.WriteIn(t, dir, "a.txt", "a\n")
		commitAll(t, dir, "a")
		filekit.WriteIn(t, dir, "a.txt", "changed\n")
		filekit.WriteIn(t, dir, "b.txt", "new\n")

		tree, err := own.WorktreeTree()
		if err != nil {
			t.Fatalf("WorktreeTree() error = %v", err)
		}
		if staged, err := own.StagedPaths(nil); err != nil || len(staged) != 0 {
			t.Errorf("StagedPaths() after WorktreeTree() = (%q, %v); want the real index untouched", staged, err)
		}
		gitkit.Git(t, dir, "add", "-A")
		if want := strings.TrimSpace(gitkit.Git(t, dir, "write-tree")); tree != want {
			t.Errorf("WorktreeTree() = %q; want %q, the tree git add -A stages", tree, want)
		}
	})
}
