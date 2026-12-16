// treestore.go keeps each hub's store of tree objects in the RAM root.
// A run checks out the tree of its caller's commit from that store instead of receiving every file.

package farmserve

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// maxHeldTrees bounds the trees a store lists as held, which a grant names to its caller.
const maxHeldTrees = 16

// checkoutIndexName is the file in a run's temporary directory that holds the index of its tree's checkout.
const checkoutIndexName = "checkout-index"

// objectName matches a git object name in its SHA-1 or SHA-256 form.
var objectName = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// treeStore is one hub's repository of tree objects in the RAM root, which holds the trees of the hub's earlier runs.
// It holds no commit, and a file beside the repository lists the trees it holds whole, newest first.
// It is safe for concurrent use.
type treeStore struct {
	dir string
	// mu guards the making of the repository, the list of held trees, leases and broken.
	mu sync.Mutex
	// leases counts the granted leases that may check a tree out of the store, each told at its grant which trees it held.
	leases int
	// broken is set once a checkout failed while another lease relied on the store; the last lease to end removes it.
	broken bool
}

// newTreeStore returns the store of the pairing key, `<peer>/<hub>`, in the RAM root at root.
// The store's directory is made by its first checkout.
func newTreeStore(root, key string) *treeStore {
	return &treeStore{dir: filepath.Join(root, lymdirs.FarmTreeStoreDirName, filepath.FromSlash(key))}
}

// joinLease counts a newly granted lease among the store's users.
// It returns the trees the store holds whole, newest first, for the lease's grant;
// none when it holds none or its list cannot be read.
// The repository stays until the lease leaves, so a caller told of a held tree never finds the store gone.
func (s *treeStore) joinLease() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leases++
	return s.readHeld()
}

// leaveLease takes an ended lease off the store's users.
// A store a failed checkout left broken is removed once no lease relies on it, so the next run makes it anew.
func (s *treeStore) leaveLease() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leases--
	if s.leases == 0 && s.broken {
		s.removeRepository()
	}
}

// readHeld reads the list of held trees; the caller holds mu.
func (s *treeStore) readHeld() []string {
	content, err := os.ReadFile(filepath.Join(s.dir, lymdirs.FarmTreeListName))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("farmserve: a tree store's list was not read, so it names no tree", "dir", s.dir, "err", err)
		}
		return nil
	}
	return strings.Fields(string(content))
}

// checkOut keeps the pack of packBytes that opens stream in the store.
// It then writes the files of tree into dir, an empty directory.
// indexFile is where the checkout keeps its index until it ends.
// tree is listed as held once its files are written, since that proves the store holds every object of it.
// It returns an error before it reads the stream for a tree that is no object name, or a pack over farmwire.MaxPackBytes.
// A pack the store cannot keep, or a tree it cannot check out, leaves the store discarded or its list emptied,
// so a broken store never fails the runs after it.
func (s *treeStore) checkOut(stream io.Reader, packBytes int64, tree, dir, indexFile string) error {
	if !objectName.MatchString(tree) {
		return fmt.Errorf("farmserve: base tree %q is no object name", tree)
	}
	if packBytes < 0 || packBytes > farmwire.MaxPackBytes {
		return fmt.Errorf("farmserve: a pack of %d bytes lies outside 0 to %d bytes", packBytes, farmwire.MaxPackBytes)
	}
	repo, err := s.open()
	if err != nil {
		return err
	}
	if packBytes > 0 {
		pack := make([]byte, packBytes)
		if _, err := io.ReadFull(stream, pack); err != nil {
			return fmt.Errorf("farmserve: read the pack: %w", err)
		}
		if err := repo.TakePack(pack); err != nil {
			s.discardBroken()
			return fmt.Errorf("farmserve: keep the pack: %w", err)
		}
	}
	if err := repo.CheckOutTree(tree, dir, indexFile); err != nil {
		s.discardBroken()
		return fmt.Errorf("farmserve: check out tree %s: %w", tree, err)
	}
	s.markHeld(tree)
	return nil
}

// discardBroken removes the store's repository after a checkout failed in it, so the next run makes it anew.
// While another granted lease relies on the store it removes only the list of held trees,
// and the last lease to end removes the repository.
// The list then names none until a later run lists one.
// The failed checkout's own lease is counted in leases.
func (s *treeStore) discardBroken() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leases <= 1 {
		s.removeRepository()
		return
	}
	s.broken = true
	if err := os.Remove(filepath.Join(s.dir, lymdirs.FarmTreeListName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("farmserve: a broken tree store's list was not removed", "dir", s.dir, "err", err)
	}
}

// removeRepository removes the store whole; the caller holds mu.
func (s *treeStore) removeRepository() {
	s.broken = false
	if err := os.RemoveAll(s.dir); err != nil {
		logger.Warn("farmserve: a broken tree store was not removed", "dir", s.dir, "err", err)
	}
}

// open returns the store's repository, which it makes with no object when the store has none yet.
func (s *treeStore) open() (*gitrepo.Repo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	repo := gitrepo.New(s.dir)
	_, err := os.Stat(filepath.Join(s.dir, ".git"))
	if err == nil {
		return repo, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("farmserve: read the tree store: %w", err)
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, fmt.Errorf("farmserve: create the tree store: %w", err)
	}
	if err := repo.InitEmpty(nil); err != nil {
		return nil, fmt.Errorf("farmserve: create the tree store: %w", err)
	}
	return repo, nil
}

// markHeld lists tree first among the held trees and keeps at most maxHeldTrees of them.
// Writing the list marks the store's last use.
// The list is replaced whole, so a crash or a full RAM root never leaves it torn.
// A list that cannot be written is logged, and the store then names fewer trees than it holds.
func (s *treeStore) markHeld(tree string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trees := slices.DeleteFunc(s.readHeld(), func(held string) bool { return held == tree })
	trees = slices.Insert(trees, 0, tree)
	trees = trees[:min(len(trees), maxHeldTrees)]
	content := strings.Join(trees, "\n") + "\n"
	if err := fsx.AtomicWriteBytes(filepath.Join(s.dir, lymdirs.FarmTreeListName), []byte(content)); err != nil {
		logger.Warn("farmserve: a tree store's list was not written", "dir", s.dir, "err", err)
	}
}

// treeStoreItems returns an item of each pairing's tree store, at `<peer>/<hub>` below dir, which a trim removes whole;
// none when dir does not exist.
// A store's last use is when it last listed a tree as held.
func treeStoreItems(dir string) ([]cacheItem, error) {
	peers, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []cacheItem
	for _, peer := range peers {
		hubs, err := os.ReadDir(filepath.Join(dir, peer.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, hub := range hubs {
			path := filepath.Join(dir, peer.Name(), hub.Name())
			files, err := fileItems(path)
			if err != nil {
				return nil, err
			}
			info, err := os.Stat(filepath.Join(path, lymdirs.FarmTreeListName))
			if errors.Is(err, fs.ErrNotExist) {
				info, err = os.Lstat(path)
			}
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			items = append(items, cacheItem{path: path, kind: itemTreeStore, bytes: totalBytes(files), lastUse: info.ModTime()})
		}
	}
	return items, nil
}
