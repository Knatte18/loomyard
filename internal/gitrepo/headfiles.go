// headfiles.go writes files of the working tree back as HEAD holds them, without touching the index.
// It also names what stands in the way of a path that cannot be written back.

package gitrepo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// HeadFileObstacle is why a path cannot be written back from HEAD.
type HeadFileObstacle string

// The obstacles a path can meet.
const (
	// HeadFileAbsent means HEAD holds nothing at the path.
	HeadFileAbsent HeadFileObstacle = "absent"
	// HeadFileDirectory means HEAD holds a directory at the path.
	HeadFileDirectory HeadFileObstacle = "directory"
	// HeadFileSubmodule means HEAD holds a submodule at the path.
	HeadFileSubmodule HeadFileObstacle = "submodule"
	// HeadFileBehindLink means a directory on the way to the path is now a symbolic link.
	HeadFileBehindLink HeadFileObstacle = "behind-link"
)

// HeadFileError is the refusal to write one path back from HEAD.
type HeadFileError struct {
	// Path is slash-separated and relative to the checkout root.
	Path     string
	Obstacle HeadFileObstacle
}

// Error implements error.
func (e *HeadFileError) Error() string {
	return fmt.Sprintf("gitrepo: %q cannot be written back from HEAD: %s", e.Path, e.Obstacle)
}

// Modes of tree entries, as git prints them.
const (
	treeModeDirectory  = "040000"
	treeModeSubmodule  = "160000"
	treeModeSymlink    = "120000"
	treeModeExecutable = "100755"
)

// headFile is one file as HEAD holds it.
type headFile struct {
	path string
	mode string
	// content is the form a checkout writes, or a symbolic link's target.
	content []byte
}

// RestoreHeadFiles writes each file of paths in the working tree as HEAD holds it, a deleted one included.
// The uncommitted changes of those files are lost, and the index and every other file stay as they are.
// paths are slash-separated, clean and relative to the checkout root.
// When one of them is no file HEAD holds, or lies behind a symbolic link, no file is written,
// and the error is a *HeadFileError.
func (r *Repo) RestoreHeadFiles(paths []string) error {
	files := make([]headFile, 0, len(paths))
	for _, path := range paths {
		file, err := r.readHeadFile(path)
		if err != nil {
			return err
		}
		if r.liesBeyondSymlink(path) {
			return &HeadFileError{Path: path, Obstacle: HeadFileBehindLink}
		}
		files = append(files, file)
	}

	root, err := os.OpenRoot(r.path)
	if err != nil {
		return fmt.Errorf("gitrepo: open the checkout %s: %w", r.path, err)
	}
	defer root.Close()
	for _, file := range files {
		if err := writeHeadFile(root, file); err != nil {
			return fmt.Errorf("gitrepo: write %s back in %s: %w", file.path, r.path, err)
		}
	}
	return nil
}

// readHeadFile returns the file HEAD holds at path, which is slash-separated and relative to the checkout root.
func (r *Repo) readHeadFile(path string) (headFile, error) {
	listed, err := r.runChecked("ls-tree", "-z", "HEAD", "--", path)
	if err != nil {
		return headFile{}, fmt.Errorf("gitrepo: look for %s at HEAD in %s: %w", path, r.path, err)
	}
	mode, _, _ := strings.Cut(listed, " ")
	switch mode {
	case "":
		return headFile{}, &HeadFileError{Path: path, Obstacle: HeadFileAbsent}
	case treeModeDirectory:
		return headFile{}, &HeadFileError{Path: path, Obstacle: HeadFileDirectory}
	case treeModeSubmodule:
		return headFile{}, &HeadFileError{Path: path, Obstacle: HeadFileSubmodule}
	}
	content, err := r.runChecked("cat-file", "--filters", "HEAD:"+path)
	if err != nil {
		return headFile{}, fmt.Errorf("gitrepo: read %s at HEAD in %s with its filters: %w", path, r.path, err)
	}
	return headFile{path: path, mode: mode, content: []byte(content)}, nil
}

// writeHeadFile replaces what stands at file's path under root with file, making its directory when it is missing.
func writeHeadFile(root *os.Root, file headFile) error {
	name := filepath.FromSlash(file.path)
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	// A link standing at the path would otherwise take the write, and an existing file would keep its mode.
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	switch file.mode {
	case treeModeSymlink:
		return root.Symlink(string(file.content), name)
	case treeModeExecutable:
		return root.WriteFile(name, file.content, 0o755)
	}
	return root.WriteFile(name, file.content, 0o644)
}
