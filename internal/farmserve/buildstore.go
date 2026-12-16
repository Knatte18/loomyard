// buildstore.go keeps each hub's builds in the RAM root: the tree a run's build left, kept under the build's key.
// Later runs of the same key start from that tree instead of building again.

package farmserve

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// buildKeyPattern matches a build key a caller may name: letters, digits, dots, dashes and underscores.
// It opens with a letter or digit, so the key is one path element below a hub's build store.
var buildKeyPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,127}$`)

// buildStore is one hub's kept builds in the RAM root, a directory per build key that holds the tree its build left.
// A kept build never changes: a run copies it out, and a second keep of its key leaves it as it is.
// It is safe for concurrent use, since a build enters the store whole, by one rename.
type buildStore struct {
	dir string
}

// newBuildStore returns the kept builds of hub in the peer's directory peerDir.
// The store's directory is made by its first keep.
func newBuildStore(peerDir, hub string) *buildStore {
	return &buildStore{dir: filepath.Join(peerDir, lymdirs.FarmBuildStoreDirName, hub)}
}

// layOut copies the build kept under key into dir, an empty directory, and marks the build used.
// It reports false, with dir left empty, when the store keeps no build of key.
// It does the same, and logs the cause, when the kept build cannot be read or copied.
// It returns an error only when a failed copy leaves files in dir that it cannot remove.
func (s *buildStore) layOut(key, dir string) (bool, error) {
	kept := filepath.Join(s.dir, key)
	if _, err := os.Stat(kept); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		logger.Warn("farmserve: a kept build cannot be read, so the run builds again", "build", kept, "err", err)
		return false, nil
	}
	if err := copyTree(kept, dir); err != nil {
		logger.Warn("farmserve: a kept build was not copied, so the run builds again", "build", kept, "err", err)
		if emptyErr := emptyDir(dir); emptyErr != nil {
			return false, fmt.Errorf("farmserve: empty %s after a failed copy of the kept build %s: %w", dir, key, errors.Join(err, emptyErr))
		}
		return false, nil
	}
	markUsed(kept)
	return true, nil
}

// keep moves built, a whole copy of a run's tree as its build left it, into the store under key.
// A key the store keeps already keeps its first build, and built stays where it is.
// A move that fails is logged, since a later run of key then builds again.
func (s *buildStore) keep(key, built string) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		logger.Warn("farmserve: a build was not kept, since the build store could not be made", "dir", s.dir, "err", err)
		return
	}
	kept := filepath.Join(s.dir, key)
	err := os.Rename(built, kept)
	switch {
	case err == nil:
		// A live run may have put a link in the build's place, and marking the build used would follow it.
		// The store is the server's alone, so no run changes the entry from here on.
		if info, err := os.Lstat(kept); err != nil || !info.IsDir() {
			logger.Warn("farmserve: a build was not kept, since it is no directory", "dir", kept, "err", errors.Join(err, os.Remove(kept)))
			return
		}
		markUsed(kept)
	case errors.Is(err, fs.ErrExist):
		logger.Debug("farmserve: a build's key is kept already, so the first build stays", "dir", kept)
	default:
		logger.Warn("farmserve: a build was not kept", "dir", kept, "err", err)
	}
}

// markUsed sets the modification time of the kept build at dir to now, which a trim orders its items by.
func markUsed(dir string) {
	now := time.Now()
	if err := os.Chtimes(dir, now, now); err != nil {
		logger.Warn("farmserve: a kept build's use was not marked", "dir", dir, "err", err)
	}
}

// keepBuiltTree copies tree, as the run's build left it, into the run directory runDir for the server to keep.
// The copy takes its kept name only once it is whole.
// A copy that fails is removed and logged, so the server keeps nothing and a later run builds again.
func keepBuiltTree(tree, runDir string) {
	incoming := filepath.Join(runDir, lymdirs.FarmRunBuildIncomingName)
	err := copyTree(tree, incoming)
	if err == nil {
		err = os.Rename(incoming, filepath.Join(runDir, lymdirs.FarmRunBuildName))
	}
	if err == nil {
		return
	}
	logger.Warn("farmserve: the run's build was not kept, so a later run builds again", "err", err)
	if err := os.RemoveAll(incoming); err != nil {
		logger.Warn("farmserve: a part copy of the run's build was left behind", "dir", incoming, "err", err)
	}
}

// copyTree copies the directory src into dst, which it creates when missing.
// It copies directories, regular files with their modes and modification times, and symlinks as they read.
// Each directory it makes is writable by its owner, so the copy can be filled and removed,
// and it leaves out every other kind of file, such as a socket a command left.
// It leaves out the `.git` entry at the top of src, so no copy holds a repository that a later git would follow.
// A run may change src while it is copied, so every read stays below src:
// a symlink put in place of a file or directory never leads the copy outside it.
// It returns an error for a src that is no directory itself, a symlink to one included.
func copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("farmserve: copy %s: it is no directory, its mode is %s", src, info.Mode())
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	return copyDir(root, ".", dst)
}

// copyDir copies the directory at name below root into dst.
func copyDir(root *os.Root, name, dst string) error {
	// Without blocking, since a FIFO put in the directory's place would hold the open until a writer comes.
	dir, err := root.OpenFile(name, os.O_RDONLY|openNonBlock, 0)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()|0o700); err != nil {
		return err
	}
	for _, entry := range entries {
		if name == "." && entry.Name() == ".git" {
			continue
		}
		child, target := filepath.Join(name, entry.Name()), filepath.Join(dst, entry.Name())
		switch kind := entry.Type(); {
		case kind.IsDir():
			err = copyDir(root, child, target)
		case kind&fs.ModeSymlink != 0:
			var linkTarget string
			if linkTarget, err = root.Readlink(child); err == nil {
				// It keeps the link's target verbatim, whatever that names.
				err = fslink.CreateFileLink(target, linkTarget)
			}
		case kind.IsRegular():
			err = copyFile(root, child, target)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies the regular file at name below root, its mode and its modification time to dst, which must not exist.
// It copies nothing when name is by now another kind of file.
func copyFile(root *os.Root, name, dst string) error {
	// Without blocking, since a FIFO put in the file's place would hold the open until a writer comes.
	in, err := root.OpenFile(name, os.O_RDONLY|openNonBlock, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		return errors.Join(err, out.Close())
	}
	// The umask may have narrowed the mode the file was made with.
	if err := out.Chmod(info.Mode().Perm()); err != nil {
		return errors.Join(err, out.Close())
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}

// emptyDir removes everything in dir and leaves dir itself.
func emptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		failures = append(failures, os.RemoveAll(filepath.Join(dir, entry.Name())))
	}
	return errors.Join(failures...)
}

// buildStoreItems returns an item of each kept build of each hub, at `<hub>/<build>` below dir.
// A trim removes an item whole; there are none when dir does not exist.
// A build's last use is its directory's modification time, which keeping it and laying it out set.
func buildStoreItems(dir string) ([]cacheItem, error) {
	hubs, err := dirNames(dir)
	if err != nil {
		return nil, err
	}
	var items []cacheItem
	for _, hub := range hubs {
		builds, err := dirNames(filepath.Join(dir, hub))
		if err != nil {
			return nil, err
		}
		for _, build := range builds {
			path := filepath.Join(dir, hub, build)
			info, err := os.Lstat(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			files, err := fileItems(path)
			if err != nil {
				return nil, err
			}
			items = append(items, cacheItem{path: path, kind: itemKeptBuild, bytes: totalBytes(files), lastUse: info.ModTime()})
		}
	}
	return items, nil
}
