// datastore.go keeps the data files each hub's runs need from outside the worktree, by their content.
// It lays them out below a run's home.

package farmserve

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/links"
	"github.com/Knatte18/lymnet/netdirs"
)

// incomingDataPattern is the os.CreateTemp pattern of a data file that is still arriving.
const incomingDataPattern = ".incoming-*"

// dataStore is one hub's data files in one root, each a file named by the SHA-256 of its content.
// No run reaches the store, so what it keeps never changes.
// It is safe for concurrent use, and a file enters the store whole.
type dataStore struct {
	dir string
}

// newDataStore returns the data files of the hub whose directories are named hub in the peer's directory peerDir.
func newDataStore(peerDir, hub string) *dataStore {
	return &dataStore{dir: filepath.Join(peerDir, netdirs.FarmDataStoreDirName, hub)}
}

// use returns the digests of the files of dirs that the store lacks, each once, and marks the others used now.
// dirs come from the caller, and are refused when a path leaves the home or a digest is malformed.
func (s *dataStore) use(dirs []farmwire.DataDir) ([]string, error) {
	if err := checkDataDirs(dirs); err != nil {
		return nil, err
	}
	var missing, held []string
	for digest, size := range dataSizes(dirs) {
		kept := filepath.Join(s.dir, digest)
		info, err := os.Lstat(kept)
		switch {
		case err == nil && info.Mode().IsRegular() && info.Size() == size:
			held = append(held, kept)
		case err == nil || errors.Is(err, fs.ErrNotExist):
			missing = append(missing, digest)
		default:
			return nil, fmt.Errorf("farmserve: look up a data file: %w", err)
		}
	}
	markPathsUsed(held)
	slices.Sort(missing)
	return missing, nil
}

// checkDataDirs refuses dirs unless each path in them lies below its parent and each file has a digest and a length.
func checkDataDirs(dirs []farmwire.DataDir) error {
	below := func(name string) bool { return name != "." && fs.ValidPath(name) }
	for _, dir := range dirs {
		if !below(dir.Path) {
			return fmt.Errorf("farmserve: the data directory %q is no path below the home", dir.Path)
		}
		for _, file := range dir.Files {
			if !below(file.Path) {
				return fmt.Errorf("farmserve: %q is no path below the data directory %q", file.Path, dir.Path)
			}
			if file.Link == "" && (!farmwire.ValidDigest(file.Digest) || file.Size < 0) {
				return fmt.Errorf("farmserve: the data file %q of %q has no valid digest and length", file.Path, dir.Path)
			}
		}
	}
	return nil
}

// dataSizes returns the length of each content the files of dirs hold, by its digest.
func dataSizes(dirs []farmwire.DataDir) map[string]int64 {
	sizes := map[string]int64{}
	for _, dir := range dirs {
		for _, file := range dir.Files {
			if file.Link == "" {
				sizes[file.Digest] = file.Size
			}
		}
	}
	return sizes
}

// receive keeps the contents that open stream, one after another, under digests in order.
// Each digest must be one of a file of dirs, and each content must match its digest.
func (s *dataStore) receive(stream io.Reader, digests []string, dirs []farmwire.DataDir) error {
	if len(digests) == 0 {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	sizes := dataSizes(dirs)
	for _, digest := range digests {
		size, listed := sizes[digest]
		if !listed {
			return fmt.Errorf("the content %q belongs to no file the lease lists", digest)
		}
		if err := s.keep(stream, digest, size); err != nil {
			return fmt.Errorf("the content %s: %w", digest, err)
		}
	}
	return nil
}

// keep stores the next size bytes of stream under digest, which they must hash to.
func (s *dataStore) keep(stream io.Reader, digest string, size int64) (err error) {
	incoming, err := os.CreateTemp(s.dir, incomingDataPattern)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(incoming.Name()))
		}
	}()
	hash := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(incoming, hash), stream, size)
	if err := errors.Join(copyErr, incoming.Close()); err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != digest {
		return fmt.Errorf("it hashes to %s", got)
	}
	return os.Rename(incoming.Name(), filepath.Join(s.dir, digest))
}

// layOut makes each of dirs below home, a directory no run works in yet, with a copy of every file and each link.
// The store must hold the content of every file.
func (s *dataStore) layOut(dirs []farmwire.DataDir, home string) error {
	if len(dirs) == 0 {
		return nil
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	// The links come last, when every directory stands, so no write passes through one.
	linked := map[string]string{}
	for _, dir := range dirs {
		if err := root.MkdirAll(filepath.FromSlash(dir.Path), 0o700); err != nil {
			return err
		}
		for _, file := range dir.Files {
			name := filepath.FromSlash(path.Join(dir.Path, file.Path))
			if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
				return err
			}
			if file.Link != "" {
				linked[name] = file.Link
				continue
			}
			if err := s.copyTo(root, name, file); err != nil {
				return err
			}
		}
	}
	for name, target := range linked {
		if err := links.Create(filepath.Join(home, name), target); err != nil {
			return err
		}
	}
	return nil
}

// copyTo copies the content of file to name below root, which must not exist.
func (s *dataStore) copyTo(root *os.Root, name string, file farmwire.DataFile) error {
	kept, err := os.Open(filepath.Join(s.dir, file.Digest))
	if err != nil {
		return err
	}
	defer kept.Close()
	mode := fs.FileMode(0o644)
	if file.Executable {
		mode = 0o755
	}
	laidOut, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(laidOut, kept)
	// The umask may have narrowed the mode the file was made with.
	return errors.Join(copyErr, laidOut.Chmod(mode), laidOut.Close())
}
