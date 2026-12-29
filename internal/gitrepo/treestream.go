// treestream.go carries a checkout's files and ignore patterns to a copy without history.
// It writes the files at given paths as one tar stream and reads the exclude patterns.
// It also reports uncommitted changes.

package gitrepo

import (
	"archive/tar"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// WriteFilesTar writes the checkout's files at the repo-relative slash paths given to w as a tar stream.
// Each file is written under its path, with the bytes the worktree holds now.
// A regular file keeps its executable bit,
// and a symlink is written as a symlink.
// It leaves out an empty path, a directory and a path the worktree does not hold.
// It also leaves out a path below a directory the worktree replaced with a symlink.
func (r *Repo) WriteFilesTar(w io.Writer, paths []string) error {
	tw := tar.NewWriter(w)
	for _, path := range paths {
		if path == "" {
			continue
		}
		carried, err := r.TarCarries(path)
		if err != nil {
			return err
		}
		if !carried {
			continue
		}
		if err := writeTarEntry(tw, filepath.Join(r.path, filepath.FromSlash(path)), path); err != nil {
			return fmt.Errorf("gitrepo: tar %s: %w", path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("gitrepo: close tar stream: %w", err)
	}
	return nil
}

// TarCarries reports whether WriteFilesTar writes an entry for the file at path, a non-empty repo-relative slash path.
// It does for a regular file or a symlink that lies below no directory the worktree replaced with a symlink.
func (r *Repo) TarCarries(path string) (bool, error) {
	linked, err := behindSymlink(r.path, path)
	if err != nil {
		return false, fmt.Errorf("gitrepo: tar %s: %w", path, err)
	}
	if linked {
		return false, nil
	}
	info, err := os.Lstat(filepath.Join(r.path, filepath.FromSlash(path)))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("gitrepo: tar %s: %w", path, err)
	}
	return info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0, nil
}

// behindSymlink reports whether a directory on the way from root to the slash path name is a symlink.
func behindSymlink(root, name string) (bool, error) {
	dir := root
	parts := strings.Split(name, "/")
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return true, nil
		}
	}
	return false, nil
}

// HasUncommittedChanges reports whether the checkout holds an uncommitted change or an untracked file.
// Every ignore file git reads applies, `core.excludesFile` included, but `status.showUntrackedFiles` does not.
func (r *Repo) HasUncommittedChanges() (bool, error) {
	out, err := r.runChecked("status", "--porcelain", "--untracked-files="+string(UntrackedNormal))
	if err != nil {
		return false, fmt.Errorf("gitrepo: git status: %w", err)
	}
	return strings.TrimSpace(out) != "", nil
}

// writeTarEntry writes the file or symlink at file to tw under name.
// It writes nothing for a path that is absent, a directory or any other kind of file.
func writeTarEntry(tw *tar.Writer, file, name string) error {
	info, err := os.Lstat(file)
	// ENOTDIR is a tracked path whose parent directory is now a file.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil
	}
	if err != nil {
		return err
	}

	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(file)
		if err != nil {
			return err
		}
		return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target, Mode: 0o777})
	case info.Mode().IsRegular():
		// Read whole, so the header's size matches the content even when the file changes meanwhile.
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: int64(len(content)), Mode: mode}); err != nil {
			return err
		}
		_, err = tw.Write(content)
		return err
	}
	return nil
}

// ExcludePatterns returns the checkout's own ignore patterns, without comment and blank lines.
// info holds those of `info/exclude` in the common git directory.
// global holds those of the file `core.excludesFile` names, and none when the key is unset or the file is unreadable.
func (r *Repo) ExcludePatterns() (info, global []string, err error) {
	commonDir, err := r.CommonDir()
	if err != nil {
		return nil, nil, err
	}
	content, err := os.ReadFile(filepath.Join(commonDir, "info", "exclude"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("gitrepo: read info/exclude: %w", err)
	}
	info = patternLines(content)

	args := []string{"config", "--type=path", "--get", "core.excludesFile"}
	stdout, stderr, code, err := r.run(args...) //gitexec:raw — an unset key exits 1, which is an answer and no failure
	if err != nil {
		return nil, nil, fmt.Errorf("gitrepo: git config --get core.excludesFile: %w", err)
	}
	switch code {
	case 0:
	case 1:
		return info, nil, nil
	default:
		return nil, nil, fmt.Errorf("gitrepo: git config --get core.excludesFile: %w", &gitexec.GitError{Args: args, Dir: r.path, ExitCode: code, Stderr: stderr})
	}

	excludesFile := strings.TrimRight(stdout, "\r\n")
	if excludesFile == "" {
		return info, nil, nil
	}
	// git reads a relative path against the top of the worktree.
	if !filepath.IsAbs(excludesFile) {
		excludesFile = filepath.Join(r.path, excludesFile)
	}
	content, err = os.ReadFile(excludesFile)
	if err != nil {
		// git itself passes over an excludes file it cannot read.
		return info, nil, nil
	}
	return info, patternLines(content), nil
}

// patternLines returns the lines of an ignore file that hold a pattern.
func patternLines(content []byte) []string {
	var patterns []string
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		patterns = append(patterns, line)
	}
	return patterns
}
