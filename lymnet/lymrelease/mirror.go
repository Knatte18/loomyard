// mirror.go mirrors a plugin's files into a directory, replacing what the directory held.

package lymrelease

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/internal/links"
)

// MirrorFiles replaces target with exactly files, each a repo-relative slash path under sourceRel.
// Anything built inside target is removed too, such as a plugin's build-on-first-run binary.
// That forces a rebuild from the new source instead of running old code.
func MirrorFiles(root, sourceRel string, files []string, target string) error {
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	prefix := strings.TrimSuffix(sourceRel, "/") + "/"
	for _, f := range files {
		rel, ok := strings.CutPrefix(f, prefix)
		if !ok {
			continue
		}
		if err := copyEntry(filepath.Join(root, filepath.FromSlash(f)), filepath.Join(target, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	return nil
}

// copyEntry copies the file or symlink at src to dst, creating the directories above dst.
func copyEntry(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return links.Copy(src, dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
