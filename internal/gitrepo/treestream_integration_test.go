// treestream_integration_test.go covers carrying a checkout elsewhere without its history, against real git repositories.
// The checkout travels as tar streams of its files, as packs of its commit's tree and as its ignore patterns.

package gitrepo_test

import (
	"archive/tar"
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// checkOutInto checks tree out into a new clone of the store at storeDir and returns the clone's directory.
func checkOutInto(t *testing.T, storeDir, tree string) string {
	t.Helper()
	dir := t.TempDir()
	gitkit.Git(t, storeDir, "clone", "--quiet", ".", dir)
	gitkit.Git(t, dir, "read-tree", "-u", "--reset", tree)
	return dir
}

// storePack keeps pack in the repository at storeDir and indexes it.
func storePack(t *testing.T, storeDir string, pack []byte) {
	t.Helper()
	// A pack ends with its checksum, which its file name carries.
	name := filepath.Join(storeDir, ".git", "objects", "pack", fmt.Sprintf("pack-%x.pack", pack[len(pack)-sha1.Size:]))
	if err := os.WriteFile(name, pack, 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
	gitkit.Git(t, storeDir, "index-pack", name)
}

// requireFile reports an error unless the file name below dir holds want.
func requireFile(t *testing.T, dir, name, want string) {
	t.Helper()
	if content, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(content) != want {
		t.Errorf("%s = (%q, %v); want %q", name, content, err, want)
	}
}

// readTar returns the headers and the contents of a tar stream's entries by name.
func readTar(t *testing.T, stream io.Reader) (headers map[string]*tar.Header, contents map[string]string) {
	t.Helper()
	headers, contents = map[string]*tar.Header{}, map[string]string{}
	reader := tar.NewReader(stream)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return headers, contents
		}
		if err != nil {
			t.Fatalf("read the tar stream: %v", err)
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read %s: %v", header.Name, err)
		}
		headers[header.Name], contents[header.Name] = header, string(content)
	}
}

func TestWorktreeTarAndExcludePatterns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	filekit.WriteIn(t, dir, ".gitignore", "ignored.txt\n")
	for _, name := range []string{"assumed.txt", "deleted.txt", "edited.txt", "replaced/old.txt", "skipped.txt"} {
		filekit.WriteIn(t, dir, name, "committed\n")
	}
	filekit.WriteIn(t, dir, "d/b.txt", "first\n")
	filekit.WriteIn(t, dir, "run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatalf("Chmod(run.sh): %v", err)
	}
	if err := os.Symlink("edited.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatalf("Symlink(link): %v", err)
	}
	commitAll(t, dir, "first")

	filekit.WriteIn(t, dir, ".git/info/exclude", "# comment\n\ninfo.log\n")
	info, global, err := repo.ExcludePatterns()
	if err != nil || !slices.Equal(info, []string{"info.log"}) || len(global) != 0 {
		t.Errorf("ExcludePatterns() with core.excludesFile unset = (%q, %q, %v); want ([info.log], [], nil)", info, global, err)
	}
	outside := t.TempDir()
	filekit.WriteIn(t, outside, "excludes", "# comment\n\nglobal.log\n")
	gitkit.Git(t, dir, "config", "core.excludesFile", filepath.Join(outside, "excludes"))
	info, global, err = repo.ExcludePatterns()
	if err != nil || !slices.Equal(info, []string{"info.log"}) || !slices.Equal(global, []string{"global.log"}) {
		t.Errorf("ExcludePatterns() = (%q, %q, %v); want ([info.log], [global.log], nil)", info, global, err)
	}
	for _, name := range []string{"ignored.txt", "info.log", "global.log"} {
		filekit.WriteIn(t, dir, name, "x\n")
	}
	if changed, err := repo.HasUncommittedChanges(); err != nil || changed {
		t.Errorf("HasUncommittedChanges() with ignored files alone = (%v, %v); want false", changed, err)
	}
	gitkit.Git(t, dir, "config", "status.showUntrackedFiles", "no")
	filekit.WriteIn(t, dir, "untracked.txt", "x\n")
	if changed, err := repo.HasUncommittedChanges(); err != nil || !changed {
		t.Errorf("HasUncommittedChanges() with an untracked file git status is set to hide = (%v, %v); want true", changed, err)
	}
	gitkit.Git(t, dir, "config", "--unset", "status.showUntrackedFiles")
	if err := os.Remove(filepath.Join(dir, "untracked.txt")); err != nil {
		t.Fatalf("Remove(untracked.txt): %v", err)
	}

	head := carryTreesToAStore(t, dir, repo)

	if err := os.Rename(filepath.Join(dir, "replaced"), filepath.Join(dir, "moved")); err != nil {
		t.Fatalf("Rename(replaced): %v", err)
	}
	if err := os.Symlink("moved", filepath.Join(dir, "replaced")); err != nil {
		t.Fatalf("Symlink(replaced): %v", err)
	}
	if changed, err := repo.HasUncommittedChanges(); err != nil || !changed {
		t.Errorf("HasUncommittedChanges() with a replaced directory = (%v, %v); want true", changed, err)
	}
	gitkit.Git(t, dir, "update-index", "--assume-unchanged", "assumed.txt")
	gitkit.Git(t, dir, "update-index", "--skip-worktree", "skipped.txt")
	filekit.WriteIn(t, dir, "assumed.txt", "assumed edit\n")
	filekit.WriteIn(t, dir, "edited.txt", "uncommitted edit\n")
	for _, name := range []string{"deleted.txt", "skipped.txt"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatalf("Remove(%s): %v", name, err)
		}
	}
	filekit.WriteIn(t, dir, "nested/untracked.txt", "new\n")
	filekit.WriteIn(t, dir, "staged.txt", "staged\n")
	gitkit.Git(t, dir, "add", "staged.txt")
	gitkit.Git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+gitkit.RevParse(t, dir, "HEAD")+",sub")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatalf("Mkdir(sub): %v", err)
	}

	changed, removed, err := repo.WorktreeChanges(head)
	requireList(t, "WorktreeChanges() changed", changed, err,
		"assumed.txt", "edited.txt", "moved/old.txt", "nested/untracked.txt", "replaced", "staged.txt")
	requireList(t, "WorktreeChanges() removed", removed, err, "deleted.txt", "replaced/old.txt", "skipped.txt")
	var stream bytes.Buffer
	blobs, err := repo.WriteFilesTar(&stream, append(changed, removed...))
	if err != nil {
		t.Fatalf("WriteFilesTar(): %v", err)
	}
	hashed, err := repo.HashFile("edited.txt")
	if err != nil || blobs["edited.txt"] != hashed || len(blobs) != 6 {
		t.Errorf("WriteFilesTar() blobs = %q; want the five regular files and the symlink, with edited.txt as git's %q, %v", blobs, hashed, err)
	}
	_, contents := readTar(t, &stream)
	want := map[string]string{
		"assumed.txt": "assumed edit\n", "edited.txt": "uncommitted edit\n", "moved/old.txt": "committed\n",
		"nested/untracked.txt": "new\n", "replaced": "", "staged.txt": "staged\n",
	}
	if !maps.Equal(contents, want) {
		t.Errorf("WriteFilesTar() entries = %q; want %q", contents, want)
	}

	stream.Reset()
	all, err := repo.Files(gitrepo.FileQuery{Tracked: true, Untracked: true})
	if err != nil {
		t.Fatalf("Files() error = %v", err)
	}
	if _, err := repo.WriteFilesTar(&stream, all); err != nil {
		t.Fatalf("WriteFilesTar() of every file: %v", err)
	}
	headers, contents := readTar(t, &stream)
	maps.Copy(want, map[string]string{".gitignore": "ignored.txt\n", "d/b.txt": "second\n", "link": "", "run.sh": "#!/bin/sh\n"})
	if !maps.Equal(contents, want) {
		t.Fatalf("WriteFilesTar() of every file: entries = %q; want %q", contents, want)
	}
	if run, edited := headers["run.sh"].Mode, headers["edited.txt"].Mode; run != 0o755 || edited != 0o644 {
		t.Errorf("modes of run.sh and edited.txt = %o, %o; want 755, 644", run, edited)
	}
	if link := headers["link"]; link.Typeflag != tar.TypeSymlink || link.Linkname != "edited.txt" {
		t.Errorf("link entry = (type %q, target %q); want a symlink to edited.txt", link.Typeflag, link.Linkname)
	}

	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o644); err != nil {
		t.Fatalf("Chmod(run.sh): %v", err)
	}
	for _, fileMode := range []bool{true, false} {
		gitkit.Git(t, dir, "config", "core.fileMode", fmt.Sprint(fileMode))
		changed, _, err := repo.WorktreeChanges(head)
		if err != nil || slices.Contains(changed, "run.sh") != fileMode {
			t.Errorf("WorktreeChanges() with core.fileMode %v = (%q, %v); want run.sh in it: %v", fileMode, changed, err, fileMode)
		}
	}
}

// carryTreesToAStore packs the tree of dir's commit into a new store and checks it out from there.
// It then commits a change and carries the new tree over as a pack of what the store lacks, and returns that tree.
func carryTreesToAStore(t *testing.T, dir string, repo *gitrepo.Repo) (tree string) {
	t.Helper()

	first, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree(): %v", err)
	}
	storeDir, store := newRepo(t)
	present, err := store.PresentTrees([]string{first})
	requireList(t, "PresentTrees() of an empty store", present, err)
	pack, err := repo.TreePack(first, nil)
	if err != nil || len(pack) == 0 {
		t.Fatalf("TreePack(first, none) = %d bytes, %v; want a pack", len(pack), err)
	}
	storePack(t, storeDir, pack)
	present, err = store.PresentTrees([]string{"HEAD", first, "ffffffffffffffffffffffffffffffffffffffff"})
	requireList(t, "PresentTrees()", present, err, first)
	carried := checkOutInto(t, storeDir, first)
	requireFile(t, carried, "d/b.txt", "first\n")
	if info, err := os.Stat(filepath.Join(carried, "run.sh")); err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("Stat(run.sh) = %v, %v; want an executable file", info, err)
	}
	if target, err := os.Readlink(filepath.Join(carried, "link")); err != nil || target != "edited.txt" {
		t.Errorf("Readlink(link) = %q, %v; want edited.txt", target, err)
	}

	filekit.WriteIn(t, dir, "d/b.txt", "second\n")
	gitkit.Git(t, dir, "commit", "-am", "second")
	second, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree(): %v", err)
	}
	delta, err := repo.TreePack(second, []string{first})
	if err != nil || len(delta) == 0 || len(delta) >= len(pack) {
		t.Fatalf("TreePack(second, first) = %d bytes, %v; want a pack smaller than the first one's %d bytes", len(delta), err, len(pack))
	}
	storePack(t, storeDir, delta)
	requireFile(t, checkOutInto(t, storeDir, second), "d/b.txt", "second\n")
	if none, err := repo.TreePack(second, []string{second}); err != nil || none != nil {
		t.Errorf("TreePack(second, second) = %d bytes, %v; want no pack", len(none), err)
	}
	return second
}
