// unpack.go writes a run's tar stream into its tree directory, and nowhere else.
// It also removes the paths a run's worktree lacks from a tree checked out there.

package farmserve

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fslink"
)

// unpackTar writes the entries of the tar stream into dir, an empty directory, and reads the stream to its end.
// It takes regular files, directories and symlinks.
// It returns an error at the first entry of another type.
// It also returns an error at the first entry with a path it refuses.
// A refused path leaves dir, has a `.git` component, lies below a symlink or names a path already made.
// A stream from any sender therefore writes only below dir.
func unpackTar(stream io.Reader, dir string) error {
	return unpackStream(stream, dir, true, false)
}

// unpackFiles is unpackTar for a stream of regular files and directories alone: it refuses a symlink too.
func unpackFiles(stream io.Reader, dir string) error {
	return unpackStream(stream, dir, false, false)
}

// unpackOver is unpackTar for a dir that holds files already:
// a file or symlink of the stream replaces the file, symlink or empty directory its path names.
func unpackOver(stream io.Reader, dir string) error {
	return unpackStream(stream, dir, true, true)
}

// unpackStream is unpackTar with two switches.
// It takes a symlink only when links is set.
// It replaces what a path names only when replace is set.
func unpackStream(stream io.Reader, dir string, links, replace bool) error {
	reader := tar.NewReader(stream)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("farmserve: read the tar stream: %w", err)
		}
		if !links && header.Typeflag == tar.TypeSymlink {
			return fmt.Errorf("farmserve: tar entry %q: a symlink, which this stream may not carry", header.Name)
		}
		if err := writeEntry(dir, header, reader, replace); err != nil {
			return fmt.Errorf("farmserve: tar entry %q: %w", header.Name, err)
		}
	}
	// The stream may hold padding past the archive's end, and its end says that the whole tree arrived.
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return fmt.Errorf("farmserve: read the tar stream to its end: %w", err)
	}
	return nil
}

// writeEntry creates the file, directory or symlink of header below dir, with content as a file's bytes.
// With replace set, a file or symlink replaces the file, symlink or empty directory its path names.
func writeEntry(dir string, header *tar.Header, content io.Reader, replace bool) error {
	switch header.Typeflag {
	case tar.TypeReg, tar.TypeDir, tar.TypeSymlink:
	default:
		return fmt.Errorf("type %q is no regular file, directory or symlink", string(header.Typeflag))
	}
	path, err := treePath(dir, header.Name)
	if err != nil {
		return err
	}
	if header.Typeflag == tar.TypeDir {
		return os.MkdirAll(path, 0o755)
	}
	if replace {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if header.Typeflag == tar.TypeSymlink {
		// It keeps the target verbatim, whatever that names, and refuses an existing path.
		return fslink.CreateFileLink(path, header.Linkname)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|openNoFollow, header.FileInfo().Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	return errors.Join(err, file.Close())
}

// treePath returns the path below dir of the slash path name.
// It returns an error for a name that leaves dir, has a `.git` component or runs through a symlink below dir.
func treePath(dir, name string) (string, error) {
	local := filepath.FromSlash(name)
	if !filepath.IsLocal(local) {
		return "", errors.New("the path leaves the tree")
	}
	if slices.Contains(strings.Split(name, "/"), ".git") {
		return "", errors.New("the path has a .git component")
	}
	local = filepath.Clean(local)
	parent := dir
	components := strings.Split(local, string(filepath.Separator))
	for _, component := range components[:len(components)-1] {
		parent = filepath.Join(parent, component)
		info, err := os.Lstat(parent)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("the path runs through a symlink")
		}
	}
	return filepath.Join(dir, local), nil
}

// removeTreePaths removes the file or symlink at each slash path of names below dir.
// It then removes each directory below dir that this left empty, so a symlink may take a removed directory's name.
// A path dir does not hold is passed over.
// It returns an error at the first name that leaves dir, has a `.git` component or runs through a symlink.
// Nothing of that name is removed.
func removeTreePaths(dir string, names []string) error {
	// Clean, so the walk up from a removed path stops at dir itself.
	dir = filepath.Clean(dir)
	for _, name := range names {
		path, err := treePath(dir, name)
		if err != nil {
			return fmt.Errorf("farmserve: remove %q: %w", name, err)
		}
		err = os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("farmserve: remove %q: %w", name, err)
		}
		for parent := filepath.Dir(path); parent != dir; parent = filepath.Dir(parent) {
			if os.Remove(parent) != nil {
				break
			}
		}
	}
	return nil
}
