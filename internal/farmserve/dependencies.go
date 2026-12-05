// dependencies.go keeps the dependencies callers send in the RAM root's dependency cache of their language:
// the install of those a run's data carries.

package farmserve

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// stagedDependenciesName is the directory, under a run's temporary directory, for unpacking the run's dependency stream.
const stagedDependenciesName = "dependencies"

// receiveDependencies unpacks stream, a tar stream of the dependency files of the language name, under staging.
// It copies them into the language's dependency cache at cache, each where the language places it.
// A file the cache already holds is kept.
// A file that marks its dependency whole to the language's tools is copied after every other file.
// Each directory and file it creates there is given to owner when owner is set, so the run user's builds can use them.
// It acts through a handle on cache that cannot leave it.
// The run user writes the cache.
// It therefore refuses a stream whose file lies below a path there that is no directory, a symlink included.
// It refuses an entry that is no dependency file of the language, and a stream that does not end at size bytes.
func receiveDependencies(stream io.Reader, size int64, staging, cache string, name farmwire.Language, owner *RunUser) error {
	lang, ok := languageOf(name)
	if !ok {
		return fmt.Errorf("%q is no language the farm runs", name)
	}
	if lang.farm.Dependencies == langtable.DependenciesNone {
		return fmt.Errorf("%q keeps no dependency cache, so it takes no dependency stream", name)
	}
	counted := &countingReader{reader: io.LimitReader(stream, size)}
	if err := os.Mkdir(staging, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := unpackFiles(counted, staging); err != nil {
		return err
	}
	if counted.read != size {
		return fmt.Errorf("the dependency stream ended after %d of its %d bytes", counted.read, size)
	}
	// A server with no owner creates no shared directories at start, so the first install makes the cache.
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return err
	}
	defer root.Close()
	var markers []string
	install := func(relative string) error {
		target := lang.cachePath(relative)
		if err := makeOwnedDirs(root, path.Dir(target), owner); err != nil {
			return err
		}
		return installFile(root, filepath.Join(staging, filepath.FromSlash(relative)), target, owner)
	}
	err = filepath.WalkDir(staging, func(staged string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(staging, staged)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if !lang.layout.IsDependencyFile(relative) {
			return fmt.Errorf("%q is no %s dependency file", relative, name)
		}
		if lang.layout.IsHeldMarker(relative) {
			markers = append(markers, relative)
			return nil
		}
		return install(relative)
	})
	if err != nil {
		return err
	}
	for _, marker := range markers {
		if err := install(marker); err != nil {
			return err
		}
	}
	return nil
}

// makeOwnedDirs creates the directory dir, a slash path below root, and each of its missing parents.
// Each directory it creates is given to owner when owner is set.
// It returns an error naming the path when a component exists and is no directory.
func makeOwnedDirs(root *os.Root, dir string, owner *RunUser) error {
	built := ""
	for _, component := range strings.Split(dir, "/") {
		built = path.Join(built, component)
		info, err := root.Lstat(built)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := root.Mkdir(built, 0o755); err != nil {
				if errors.Is(err, fs.ErrExist) {
					continue
				}
				return err
			}
			if err := ownPath(root, built, owner); err != nil {
				return err
			}
		case err != nil:
			return err
		case !info.IsDir():
			return fmt.Errorf("%q in the dependency cache is no directory, so no dependency file goes below it", built)
		}
	}
	return nil
}

// installFile copies the staged file at staged to name, a slash path below root, and gives it to owner when owner is set.
// Every user may read the copy.
// Every user may also execute it when the staged file is executable by its owner.
// The copy is made under a temporary name and renamed into place, so a run that reads name never sees a part of the file.
// A file name already holds is kept.
// A copy that fails leaves no file at name or under the temporary name.
func installFile(root *os.Root, staged, name string, owner *RunUser) error {
	if _, err := root.Lstat(name); err == nil {
		return nil
	}
	source, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if info.Mode()&0o100 != 0 {
		mode = 0o755
	}
	temporary := fmt.Sprintf("%s.part%d", name, rand.Uint64())
	target, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	// The creation mode is masked by the process umask, so the mode is set again to reach every user.
	_, copyErr := io.Copy(target, source)
	err = errors.Join(copyErr, target.Chmod(mode), target.Close())
	if err == nil {
		err = ownPath(root, temporary, owner)
	}
	if err == nil {
		err = root.Rename(temporary, name)
	}
	if err != nil {
		return errors.Join(err, root.Remove(temporary))
	}
	return nil
}

// ownPath gives owner the file at name, a slash path below root, never following a symlink.
// It does nothing when owner is nil.
func ownPath(root *os.Root, name string, owner *RunUser) error {
	if owner == nil {
		return nil
	}
	return root.Lchown(name, int(owner.UID), int(owner.GID))
}

// countingReader counts what it reads from reader.
type countingReader struct {
	reader io.Reader
	read   int64
}

// Read implements io.Reader.
func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.read += int64(n)
	return n, err
}
