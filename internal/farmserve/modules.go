// modules.go keeps the modules callers send in the RAM root's module cache:
// which of a run's modules the cache lacks, and the install of those a run's data carries.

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
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// stagedModulesName is the directory under a run's temporary directory that the run's module stream is unpacked into.
const stagedModulesName = "modules"

// moduleCacheDir returns the module cache directory in the RAM root at root.
func moduleCacheDir(root string) string {
	return filepath.Join(root, lymdirs.FarmGoModCacheDirName)
}

// moduleDownloads returns the download directory of the module cache in the RAM root at root.
func moduleDownloads(root string) string {
	return filepath.Join(moduleCacheDir(root), filepath.FromSlash(farmwire.ModuleDownloadDir))
}

// missingModules returns the modules of wanted whose needed files the download directory dir lacks.
// A module whose path or version names no file there counts as missing.
func missingModules(dir string, wanted []farmwire.Module) []farmwire.Module {
	var missing []farmwire.Module
	for _, module := range wanted {
		for _, suffix := range module.NeededSuffixes() {
			name, ok := module.CacheFile(suffix)
			if !ok || !isRegularFile(filepath.Join(dir, filepath.FromSlash(name))) {
				missing = append(missing, module)
				break
			}
		}
	}
	return missing
}

// receiveModules unpacks stream, a tar stream of module files, under staging.
// It copies them into the download directory of the module cache at cache.
// A file the download directory already holds is kept.
// Each directory and file it creates there is given to owner when owner is set, so the run user's builds can use them.
// It acts through a handle on cache that cannot leave it.
// The run user writes the download directory.
// It therefore refuses a stream whose file lies below a path there that is no directory, a symlink included.
// It refuses an entry that is no module file, and a stream that does not end at size bytes.
func receiveModules(stream io.Reader, size int64, staging, cache string, owner *RunUser) error {
	counted := &countingReader{reader: io.LimitReader(stream, size)}
	if err := os.Mkdir(staging, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := unpackFiles(counted, staging); err != nil {
		return err
	}
	if counted.read != size {
		return fmt.Errorf("the module stream ended after %d of its %d bytes", counted.read, size)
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
	return filepath.WalkDir(staging, func(staged string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(staging, staged)
		if err != nil {
			return err
		}
		if !farmwire.IsModuleFile(filepath.ToSlash(relative)) {
			return fmt.Errorf("%q is no module file", filepath.ToSlash(relative))
		}
		name := path.Join(farmwire.ModuleDownloadDir, filepath.ToSlash(relative))
		if err := makeOwnedDirs(root, path.Dir(name), owner); err != nil {
			return err
		}
		return installFile(root, staged, name, owner)
	})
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
			return fmt.Errorf("%q in the module cache is no directory, so no module file goes below it", built)
		}
	}
	return nil
}

// installFile copies the staged file at staged to name, a slash path below root, and gives it to owner when owner is set.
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
	temporary := fmt.Sprintf("%s.part%d", name, rand.Uint64())
	target, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(target, source)
	err = errors.Join(copyErr, target.Close())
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
