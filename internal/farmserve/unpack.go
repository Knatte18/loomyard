// unpack.go writes a run's tar stream into its tree directory, and nowhere else.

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
	return unpackStream(stream, dir, true)
}

// unpackFiles is unpackTar for a stream of regular files and directories alone: it refuses a symlink too.
func unpackFiles(stream io.Reader, dir string) error {
	return unpackStream(stream, dir, false)
}

// unpackStream is unpackTar, which takes a symlink only when links is set.
func unpackStream(stream io.Reader, dir string, links bool) error {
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
		if err := writeEntry(dir, header, reader); err != nil {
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
func writeEntry(dir string, header *tar.Header, content io.Reader) error {
	switch header.Typeflag {
	case tar.TypeReg, tar.TypeDir, tar.TypeSymlink:
	default:
		return fmt.Errorf("type %q is no regular file, directory or symlink", string(header.Typeflag))
	}
	name := filepath.FromSlash(header.Name)
	if !filepath.IsLocal(name) {
		return errors.New("the path leaves the tree")
	}
	if slices.Contains(strings.Split(header.Name, "/"), ".git") {
		return errors.New("the path has a .git component")
	}
	name = filepath.Clean(name)
	parent := dir
	components := strings.Split(name, string(filepath.Separator))
	for _, component := range components[:len(components)-1] {
		parent = filepath.Join(parent, component)
		info, err := os.Lstat(parent)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return errors.New("the path runs through a symlink")
		}
	}
	path := filepath.Join(dir, name)
	switch header.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(path, 0o755)
	case tar.TypeSymlink:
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
