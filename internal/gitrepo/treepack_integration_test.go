// treepack_integration_test.go covers carrying a commit's tree to a store of tree objects against real git repositories.
// It also covers listing the worktree's files that differ from that tree, and writing them as a tar stream.
// It reuses gitrepo_test.go's fixture helpers.

package gitrepo_test

import (
	"archive/tar"
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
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

// readFile returns the content of the file name below dir.
func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", name, err)
	}
	return string(content)
}

func TestTreePackCarriesACommitsTreeToAStore(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	source, repo := gitrepo.NewRigEmptyRepo(t)
	writeFile(t, source, "a.txt", "a\n")
	if err := os.Mkdir(filepath.Join(source, "d"), 0o755); err != nil {
		t.Fatalf("Mkdir(d): %v", err)
	}
	writeFile(t, source, "d/b.txt", "first\n")
	writeFile(t, source, "run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(source, "run.sh"), 0o755); err != nil {
		t.Fatalf("Chmod(run.sh): %v", err)
	}
	if err := os.Symlink("a.txt", filepath.Join(source, "link")); err != nil {
		t.Fatalf("Symlink(link): %v", err)
	}
	commitAll(t, source, "first")
	first, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree(): %v", err)
	}
	storeDir := t.TempDir()
	gitkit.Git(t, storeDir, "init", "--quiet")
	store := gitrepo.New(storeDir)

	if present, err := store.PresentTrees([]string{first}); err != nil || len(present) != 0 {
		t.Errorf("PresentTrees() of an empty store = %q, %v; want none", present, err)
	}
	pack, err := repo.TreePack(first, nil)
	if err != nil || len(pack) == 0 {
		t.Fatalf("TreePack(first, none) = %d bytes, %v; want a pack", len(pack), err)
	}
	storePack(t, storeDir, pack)
	present, err := store.PresentTrees([]string{"HEAD", first, "ffffffffffffffffffffffffffffffffffffffff"})
	if err != nil || !slices.Equal(present, []string{first}) {
		t.Errorf("PresentTrees() = %q, %v; want only %s", present, err, first)
	}
	dir := checkOutInto(t, storeDir, first)
	if got := readFile(t, dir, "d/b.txt"); got != "first\n" {
		t.Errorf("d/b.txt = %q; want %q", got, "first\n")
	}
	if info, err := os.Stat(filepath.Join(dir, "run.sh")); err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("Stat(run.sh) = %v, %v; want an executable file", info, err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "link")); err != nil || target != "a.txt" {
		t.Errorf("Readlink(link) = %q, %v; want a.txt", target, err)
	}

	writeFile(t, source, "d/b.txt", "second\n")
	gitkit.Git(t, source, "commit", "-am", "second")
	second, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree(): %v", err)
	}
	delta, err := repo.TreePack(second, []string{first})
	if err != nil || len(delta) == 0 || len(delta) >= len(pack) {
		t.Fatalf("TreePack(second, first) = %d bytes, %v; want a pack smaller than the first one's %d bytes", len(delta), err, len(pack))
	}
	storePack(t, storeDir, delta)
	dir = checkOutInto(t, storeDir, second)
	if got := readFile(t, dir, "d/b.txt"); got != "second\n" {
		t.Errorf("d/b.txt = %q; want %q", got, "second\n")
	}
	if none, err := repo.TreePack(second, []string{second}); err != nil || none != nil {
		t.Errorf("TreePack(second, second) = %d bytes, %v; want no pack", len(none), err)
	}
}

func TestWorktreeChangesCountsTheExecutableBitOnlyWhileFileModeIsOn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := gitrepo.NewRigEmptyRepo(t)
	writeFile(t, dir, "run.sh", "#!/bin/sh\n")
	commitAll(t, dir, "base")
	tree, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree(): %v", err)
	}
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatalf("Chmod(run.sh): %v", err)
	}
	gitkit.Git(t, dir, "config", "core.fileMode", "true")

	changed, _, err := repo.WorktreeChanges(tree)

	if err != nil || !slices.Equal(changed, []string{"run.sh"}) {
		t.Errorf("WorktreeChanges() with core.fileMode on = %q, %v; want run.sh changed", changed, err)
	}
	gitkit.Git(t, dir, "config", "core.fileMode", "false")
	changed, _, err = repo.WorktreeChanges(tree)
	if err != nil || len(changed) != 0 {
		t.Errorf("WorktreeChanges() with core.fileMode off = %q, %v; want no change", changed, err)
	}
}

func TestWorktreeChangesAndWriteFilesTar(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := gitrepo.NewRigEmptyRepo(t)
	writeFile(t, dir, ".gitignore", "ignored.txt\n")
	writeFile(t, dir, "edited.txt", "committed\n")
	writeFile(t, dir, "deleted.txt", "committed\n")
	writeFile(t, dir, "kept.txt", "committed\n")
	writeFile(t, dir, "assumed.txt", "committed\n")
	writeFile(t, dir, "skipped.txt", "committed\n")
	commitAll(t, dir, "base")
	tree, err := repo.HeadTree()
	if err != nil {
		t.Fatalf("HeadTree(): %v", err)
	}
	gitkit.Git(t, dir, "update-index", "--assume-unchanged", "assumed.txt")
	gitkit.Git(t, dir, "update-index", "--skip-worktree", "skipped.txt")
	writeFile(t, dir, "edited.txt", "uncommitted edit\n")
	writeFile(t, dir, "assumed.txt", "assumed edit\n")
	if err := os.Remove(filepath.Join(dir, "deleted.txt")); err != nil {
		t.Fatalf("Remove(deleted.txt): %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "skipped.txt")); err != nil {
		t.Fatalf("Remove(skipped.txt): %v", err)
	}
	writeFile(t, dir, "new.txt", "untracked\n")
	writeFile(t, dir, "staged.txt", "staged\n")
	gitkit.Git(t, dir, "add", "staged.txt")
	writeFile(t, dir, "ignored.txt", "ignored\n")

	changed, removed, err := repo.WorktreeChanges(tree)

	if err != nil {
		t.Fatalf("WorktreeChanges(): %v", err)
	}
	if want := []string{"assumed.txt", "edited.txt", "new.txt", "staged.txt"}; !slices.Equal(changed, want) {
		t.Errorf("WorktreeChanges() changed = %q; want %q", changed, want)
	}
	if want := []string{"deleted.txt", "skipped.txt"}; !slices.Equal(removed, want) {
		t.Errorf("WorktreeChanges() removed = %q; want %q", removed, want)
	}
	var stream bytes.Buffer
	if err := repo.WriteFilesTar(&stream, append(changed, removed...)); err != nil {
		t.Fatalf("WriteFilesTar(): %v", err)
	}
	contents := map[string]string{}
	reader := tar.NewReader(&stream)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read the tar stream: %v", err)
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read %s: %v", header.Name, err)
		}
		contents[header.Name] = string(content)
	}
	want := map[string]string{
		"assumed.txt": "assumed edit\n", "edited.txt": "uncommitted edit\n", "new.txt": "untracked\n", "staged.txt": "staged\n",
	}
	if len(contents) != len(want) {
		t.Errorf("WriteFilesTar() entries = %q; want %q", contents, want)
	}
	for name, content := range want {
		if contents[name] != content {
			t.Errorf("WriteFilesTar() entry %s = %q; want %q", name, contents[name], content)
		}
	}
}
