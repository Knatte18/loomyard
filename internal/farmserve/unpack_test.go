// unpack_test.go covers the bounds of a tar stream that carries a Go distribution,
// and the removal and unpack that turn a checked-out tree into the caller's worktree.

package farmserve

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUnpackFilesRefusesASymlink(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var stream bytes.Buffer
	archive := tar.NewWriter(&stream)
	mustDo(t, archive.WriteHeader(&tar.Header{Name: "bin/", Typeflag: tar.TypeDir, Mode: 0o755}))
	mustDo(t, archive.WriteHeader(&tar.Header{Name: "src", Typeflag: tar.TypeSymlink, Linkname: "../../etc", Mode: 0o777}))
	mustDo(t, archive.Close())
	dir := t.TempDir()

	err := unpackFiles(&stream, dir)

	if err == nil || !strings.Contains(err.Error(), "a symlink, which this stream may not carry") {
		t.Errorf("unpackFiles() error = %v; want a refusal of the symlink", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "src")); !os.IsNotExist(err) {
		t.Errorf("Lstat(src) error = %v; want no link made", err)
	}
}

// writeTreeFile writes content to the slash path name below dir, making its directories.
func writeTreeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	mustDo(t, os.MkdirAll(filepath.Dir(path), 0o755))
	mustDo(t, os.WriteFile(path, []byte(content), 0o644))
}

func TestRemoveTreePathsThenUnpackOverGivesTheWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{"kept.txt", "edited.txt", "gone/deep/a.txt", "replaced/b.txt"} {
		writeTreeFile(t, dir, name, "checked out\n")
	}
	var stream bytes.Buffer
	archive := tar.NewWriter(&stream)
	mustDo(t, archive.WriteHeader(&tar.Header{Name: "edited.txt", Typeflag: tar.TypeReg, Size: 5, Mode: 0o755}))
	_, err := archive.Write([]byte("edit\n"))
	mustDo(t, err)
	mustDo(t, archive.WriteHeader(&tar.Header{Name: "replaced", Typeflag: tar.TypeSymlink, Linkname: "kept.txt", Mode: 0o777}))
	mustDo(t, archive.Close())

	mustDo(t, removeTreePaths(dir, []string{"gone/deep/a.txt", "replaced/b.txt", "never-there.txt"}))
	mustDo(t, unpackOver(&stream, dir))

	if _, err := os.Lstat(filepath.Join(dir, "gone")); !os.IsNotExist(err) {
		t.Errorf("Lstat(gone) error = %v; want the emptied directories removed", err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "replaced")); err != nil || target != "kept.txt" {
		t.Errorf("Readlink(replaced) = %q, %v; want a symlink to kept.txt in the removed directory's place", target, err)
	}
	info, err := os.Stat(filepath.Join(dir, "edited.txt"))
	if content, readErr := os.ReadFile(filepath.Join(dir, "edited.txt")); err != nil || readErr != nil || string(content) != "edit\n" || info.Mode()&0o111 == 0 {
		t.Errorf("edited.txt = %q, %v, %v; want the stream's executable file", content, info, errors.Join(err, readErr))
	}
	if content, err := os.ReadFile(filepath.Join(dir, "kept.txt")); err != nil || string(content) != "checked out\n" {
		t.Errorf("kept.txt = %q, %v; want it untouched", content, err)
	}
}

func TestRemoveTreePathsRefusesAPathOutsideTheTree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		path string
		want string
	}{
		{"LeavesTheTree", "../outside.txt", "leaves the tree"},
		{"GitComponent", "sub/.git/config", ".git component"},
		{"ThroughASymlink", "link/a.txt", "runs through a symlink"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			dir := filepath.Join(parent, "tree")
			writeTreeFile(t, parent, "outside.txt", "outside\n")
			writeTreeFile(t, parent, "elsewhere/a.txt", "elsewhere\n")
			writeTreeFile(t, dir, "sub/.git/config", "config\n")
			mustDo(t, os.Symlink(filepath.Join(parent, "elsewhere"), filepath.Join(dir, "link")))

			err := removeTreePaths(dir, []string{tt.path})

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("removeTreePaths(%q) error = %v; want one naming %q", tt.path, err, tt.want)
			}
			for _, name := range []string{"outside.txt", "elsewhere/a.txt", "tree/sub/.git/config"} {
				if _, err := os.Stat(filepath.Join(parent, filepath.FromSlash(name))); err != nil {
					t.Errorf("Stat(%s) error = %v; want it kept", name, err)
				}
			}
		})
	}
}
