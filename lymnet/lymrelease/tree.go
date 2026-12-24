// tree.go hashes the plugin's file tree, from a list of tracked files or from a directory on disk.

package lymrelease

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The git modes a tracked file can have.
const (
	ModeRegular    = "100644"
	ModeExecutable = "100755"
	ModeSymlink    = "120000"
)

// TreeFile is one tracked file of the plugin.
type TreeFile struct {
	// Path is relative to the plugin root and slash-separated.
	Path string
	// Mode is the git mode.
	Mode string
	// SHA256 is the content's SHA-256 in hex.
	// A symlink's content is its link text, as git stores it.
	SHA256 string
}

// TreeHash returns the SHA-256 in hex of the listing of files, one line per file, sorted by path.
// The order of files does not matter.
func TreeHash(files []TreeFile) string {
	sorted := slices.SortedFunc(slices.Values(files), func(a, b TreeFile) int {
		return cmp.Compare(a.Path, b.Path)
	})
	var listing strings.Builder
	for _, file := range sorted {
		fmt.Fprintf(&listing, "%s %s %s\n", file.Mode, file.SHA256, file.Path)
	}
	return contentSHA256(listing.String())
}

// DiskTree lists the files under dir as tracked files, mapping each to a git mode.
// A symlink is listed by its link text and never followed.
// Only the owner's execute bit marks a regular file executable.
func DiskTree(dir string) ([]TreeFile, error) {
	return diskTreeWithout(dir)
}

// diskTreeWithout lists the files under dir as tracked files, mapping each to a git mode.
// It leaves out the entries at the slash paths skipped, which it never reads.
// A symlink is listed by its link text and never followed.
// Only the owner's execute bit marks a regular file executable.
func diskTreeWithout(dir string, skipped ...string) ([]TreeFile, error) {
	var files []TreeFile
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
		if slices.Contains(skipped, path) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		file, err := diskTreeFile(dir, path, entry)
		files = append(files, file)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list plugin tree %s: %w", dir, err)
	}
	return files, nil
}

// diskTreeFile returns entry, which lies at the slash path path under dir, as a tracked file.
func diskTreeFile(dir, path string, entry fs.DirEntry) (TreeFile, error) {
	full := filepath.Join(dir, filepath.FromSlash(path))
	if entry.Type() == fs.ModeSymlink {
		target, err := os.Readlink(full)
		if err != nil {
			return TreeFile{}, err
		}
		return TreeFile{Path: path, Mode: ModeSymlink, SHA256: contentSHA256(target)}, nil
	}
	// Refused before opening: reading a named pipe would block.
	if !entry.Type().IsRegular() {
		return TreeFile{}, fmt.Errorf("%s is neither a regular file nor a symlink", path)
	}
	info, err := entry.Info()
	if err != nil {
		return TreeFile{}, err
	}
	mode := ModeRegular
	if info.Mode()&0o100 != 0 {
		mode = ModeExecutable
	}
	sum, err := FileSHA256(full)
	if err != nil {
		return TreeFile{}, err
	}
	return TreeFile{Path: path, Mode: mode, SHA256: sum}, nil
}

// FileSHA256 returns the SHA-256 in hex of the file at path.
func FileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// contentSHA256 returns the SHA-256 in hex of content.
func contentSHA256(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}
