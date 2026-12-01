// treestream_integration_test.go covers the tree stream's methods against real git repositories.
// The methods are WriteWorktreeTar, ExcludePatterns, HasUncommittedChanges and InitEmpty.
// It reuses gitrepo_test.go's fixture helpers.

package gitrepo_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeExcludes points the repository at dir to an info/exclude holding a comment, a blank line and "info.log".
func writeExcludes(t *testing.T, dir string) {
	t.Helper()

	infoDir := filepath.Join(dir, ".git", "info")
	if err := os.MkdirAll(infoDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(info): %v", err)
	}
	writeFile(t, infoDir, "exclude", "# comment\n\ninfo.log\n")
}

func TestWorktreeTarAndExcludePatterns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	writeFile(t, dir, ".gitignore", "ignored.txt\n")
	writeFile(t, dir, "edited.txt", "committed\n")
	writeFile(t, dir, "deleted.txt", "committed\n")
	if err := os.Mkdir(filepath.Join(dir, "replaced"), 0o755); err != nil {
		t.Fatalf("Mkdir(replaced): %v", err)
	}
	writeFile(t, dir, "replaced/old.txt", "committed\n")
	commitAll(t, dir, "base")
	// The directory moves and a symlink to its new place takes its name.
	if err := os.Rename(filepath.Join(dir, "replaced"), filepath.Join(dir, "moved")); err != nil {
		t.Fatalf("Rename(replaced): %v", err)
	}
	if err := os.Symlink("moved", filepath.Join(dir, "replaced")); err != nil {
		t.Fatalf("Symlink(replaced): %v", err)
	}
	writeFile(t, dir, "edited.txt", "uncommitted edit\n")
	if err := os.Remove(filepath.Join(dir, "deleted.txt")); err != nil {
		t.Fatalf("Remove(deleted.txt): %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatalf("Mkdir(nested): %v", err)
	}
	writeFile(t, dir, "nested/untracked.txt", "new\n")
	writeFile(t, dir, "ignored.txt", "x\n")
	writeFile(t, dir, "info.log", "x\n")
	writeFile(t, dir, "global.log", "x\n")
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(run.sh): %v", err)
	}
	if err := os.Symlink("edited.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatalf("Symlink(link): %v", err)
	}
	head := gitkit.Git(t, dir, "rev-parse", "HEAD")
	gitkit.Git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatalf("Mkdir(sub): %v", err)
	}
	writeExcludes(t, dir)
	outside := t.TempDir()
	writeFile(t, outside, "excludes", "# comment\n\nglobal.log\n")
	gitkit.Git(t, dir, "config", "core.excludesFile", filepath.Join(outside, "excludes"))

	var stream bytes.Buffer
	if err := repo.WriteWorktreeTar(&stream); err != nil {
		t.Fatalf("WriteWorktreeTar() error = %v", err)
	}
	headers := map[string]*tar.Header{}
	contents := map[string]string{}
	var names []string
	reader := tar.NewReader(&stream)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar Next() error = %v", err)
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("tar read %s: %v", header.Name, err)
		}
		headers[header.Name], contents[header.Name] = header, string(content)
		names = append(names, header.Name)
	}
	slices.Sort(names)
	if want := []string{".gitignore", "edited.txt", "link", "moved/old.txt", "nested/untracked.txt", "replaced", "run.sh"}; !slices.Equal(names, want) {
		t.Fatalf("tar entries = %v; want %v", names, want)
	}
	if got := contents["edited.txt"]; got != "uncommitted edit\n" {
		t.Errorf("edited.txt content = %q; want the worktree's bytes", got)
	}
	if got := headers["run.sh"].Mode; got != 0o755 {
		t.Errorf("run.sh mode = %o; want 755", got)
	}
	if got := headers["edited.txt"].Mode; got != 0o644 {
		t.Errorf("edited.txt mode = %o; want 644", got)
	}
	if link := headers["link"]; link.Typeflag != tar.TypeSymlink || link.Linkname != "edited.txt" {
		t.Errorf("link entry = (type %q, target %q); want a symlink to edited.txt", link.Typeflag, link.Linkname)
	}

	info, global, err := repo.ExcludePatterns()
	if err != nil {
		t.Fatalf("ExcludePatterns() error = %v", err)
	}
	if !slices.Equal(info, []string{"info.log"}) || !slices.Equal(global, []string{"global.log"}) {
		t.Errorf("ExcludePatterns() = (%q, %q); want ([info.log], [global.log])", info, global)
	}

	unsetDir, unset := newRepo(t)
	writeExcludes(t, unsetDir)
	info, global, err = unset.ExcludePatterns()
	if err != nil {
		t.Fatalf("ExcludePatterns() with core.excludesFile unset, error = %v", err)
	}
	if !slices.Equal(info, []string{"info.log"}) || len(global) != 0 {
		t.Errorf("ExcludePatterns() with core.excludesFile unset = (%q, %q); want ([info.log], [])", info, global)
	}

	cleanDir, clean := newRepo(t)
	writeFile(t, cleanDir, "base.txt", "committed\n")
	commitAll(t, cleanDir, "base")
	gitkit.Git(t, cleanDir, "config", "core.excludesFile", filepath.Join(outside, "excludes"))
	writeFile(t, cleanDir, "global.log", "x\n")
	if changed, err := clean.HasUncommittedChanges(); err != nil || changed {
		t.Errorf("HasUncommittedChanges() with a globally ignored file alone = (%v, %v); want false", changed, err)
	}
	writeFile(t, cleanDir, "new.txt", "x\n")
	if changed, err := clean.HasUncommittedChanges(); err != nil || !changed {
		t.Errorf("HasUncommittedChanges() with an untracked file = (%v, %v); want true", changed, err)
	}
}

func TestInitEmpty(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := t.TempDir()
	if err := gitrepo.New(dir).InitEmpty([]string{"info.log", "global.log"}); err != nil {
		t.Fatalf("InitEmpty() error = %v", err)
	}

	if _, _, code, err := runGit(t, dir, "rev-parse", "--verify", "-q", "HEAD"); err != nil || code == 0 {
		t.Errorf("rev-parse HEAD = (exit %d, %v); want a repository with no commit", code, err)
	}
	exclude, err := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if err != nil || string(exclude) != "info.log\nglobal.log\n" {
		t.Errorf("info/exclude = (%q, %v); want the two patterns, one per line", exclude, err)
	}
	writeFile(t, dir, "seen.txt", "x\n")
	writeFile(t, dir, "info.log", "x\n")
	if status := gitkit.GitStatusPorcelain(t, dir); strings.TrimSpace(status) != "?? seen.txt" {
		t.Errorf("git status = %q; want seen.txt alone listed as untracked", status)
	}
}
