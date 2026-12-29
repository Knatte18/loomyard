// storageroot.go holds a root of the server, in memory or on disk, with a directory per peer.
// A server has one of each.
// The disk root holds no file of a hub in RAM, and the RAM root only the temporary files of runs of a hub on disk.

package farmserve

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/internal/links"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// storageRoot is a directory that holds the files of the server's runs and the caches they share.
type storageRoot struct {
	dir string
	// view is where a runner sees its run's directory and caches;
	// empty means dir.
	view string
	// uses is held while a grant looks up and marks what its run will use, and while one item is removed.
	// So no item goes between a grant's look and its mark.
	uses sync.Mutex
	// boundMB bounds what the root's cache items hold together, in MB.
	// They are every peer's caches, prebuilt binaries, tree stores, kept builds and data files, and the log.
	boundMB int64
	// sharedCaches, when not empty, holds every language's caches, which each peer's directory then links to.
	sharedCaches string
	// jobs removes the prebuilt binaries of the root and tells their hold files; nil in a root that holds none.
	jobs farmjob.Jobs
	// own is set in own-user mode, whose peers each have an identity of their own, and whose log lies outside the root.
	own *ownStores
	// log is the server's log, which its runners write to as well; nil until openLog opens it.
	log *os.File
	// wantMB returns the size in MB the root is to have;
	// nil keeps the size it has.
	wantMB func() (int64, error)
	// temps are the temporary directories the root holds of runs on disk, none in the disk root.
	temps ramTemps

	// mu guards ready, unfitWarned and unfitMB.
	mu sync.Mutex
	// ready holds each peer whose directories this server has made, by name.
	ready map[string]*peerRoot
	// unfitWarned says a size the root could not take was logged.
	// unfitMB is that size.
	unfitWarned bool
	unfitMB     int64
}

// ownStores is an own-user server's record of its peers' identities, which every root of the server shares.
// Each peer has an empty directory there, whose owner is the peer's identity.
type ownStores struct {
	// installDir is the server's install directory, which survives the server and its RAM root.
	installDir string
	ids        SubordinateIDs
	// mu is held while a peer takes an identity, so no two take the same one.
	mu sync.Mutex
}

// dir returns the directory that holds an empty directory per peer.
func (s *ownStores) dir() string {
	return filepath.Join(s.installDir, netdirs.OwnFarmStoresDirName)
}

// identity returns the identity of the peer named name, recorded on the first call for it.
func (s *ownStores) identity(name string) (runIdentity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := makePassable(s.dir()); err != nil {
		return runIdentity{}, fmt.Errorf("farmserve: create the peers' identities: %w", err)
	}
	dir := filepath.Join(s.dir(), name)
	// A directory of the server's own user was never given away, since the server ended first.
	// Every finished one belongs to a subordinate id, so an empty one is made anew.
	if uid, err := ownerOf(dir); err == nil && uid == os.Getuid() {
		if err := os.Remove(dir); err != nil {
			netlog.Debug("farmserve: a peer's directory of the server's own user stays", "dir", dir, "err", err)
		}
	}
	as, err := s.ids.identityOfPeer(dir)
	if err != nil {
		return runIdentity{}, err
	}
	err = os.Mkdir(dir, 0o700)
	if errors.Is(err, fs.ErrExist) {
		return as, nil
	}
	if err != nil {
		return runIdentity{}, fmt.Errorf("farmserve: record a peer's identity: %w", err)
	}
	if err := as.own(dir); err != nil {
		return runIdentity{}, errors.Join(fmt.Errorf("farmserve: record a peer's identity: %w", err), os.Remove(dir))
	}
	return as, nil
}

// removeEarlierCaches removes the caches a server of an earlier build kept beside the peers' identities.
func (s *ownStores) removeEarlierCaches() error {
	names, err := dirNames(s.dir())
	failures := []error{err}
	for _, name := range names {
		dir := filepath.Join(s.dir(), name)
		as, err := s.ids.identityOfPeer(dir)
		if err == nil {
			err = as.act(func() error { return removeAllBut(dir) })
		}
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// logPath returns the path of the server's log.
// An own-user server's lies outside its mount namespace's RAM root, where the operator reads it.
func (r *storageRoot) logPath() string {
	if r.own != nil {
		return filepath.Join(r.own.installDir, netdirs.FarmLogName)
	}
	return filepath.Join(r.dir, netdirs.FarmLogName)
}

// openLog opens the server's log, readable by its owner alone, and sends the server's own log lines there, info included.
// Lines logged before it is called go to the server's standard error.
func (r *storageRoot) openLog() error {
	file, err := os.OpenFile(r.logPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("farmserve: open the log: %w", err)
	}
	r.log = file
	netlog.SetOutput(file)
	netlog.ShowInfo()
	return nil
}

// sharedDirNames returns the directories of a peer's caches, which its runs share and a sweep keeps:
// the prebuilt binaries and the top directory of every language's caches, such as the dependency root.
func sharedDirNames() []string {
	names := []string{netdirs.FarmPrebuiltDirName}
	for _, name := range languageCacheDirNames() {
		top, _, _ := strings.Cut(filepath.ToSlash(name), "/")
		if !slices.Contains(names, top) {
			names = append(names, top)
		}
	}
	return names
}

// peersDir returns the directory of the root that holds a directory per peer.
func (r *storageRoot) peersDir() string {
	return filepath.Join(r.dir, netdirs.FarmPeersDirName)
}

// storesDir returns the directory that holds a directory per peer with that peer's caches.
// In own-user mode it is one of its own.
// The caches belong to the peer's identity there, and the peer's directory does not.
func (r *storageRoot) storesDir() string {
	if r.own != nil {
		return filepath.Join(r.dir, netdirs.OwnFarmStoresDirName)
	}
	return r.peersDir()
}

// peerAt returns the directories of the peer named name, which it does not create, with no identity of its own.
func (r *storageRoot) peerAt(name string) *peerRoot {
	return &peerRoot{
		dir: filepath.Join(r.peersDir(), name), stores: filepath.Join(r.storesDir(), name), view: cmp.Or(r.view, r.dir), jobs: r.jobs,
	}
}

// peer returns the directories of the peer named name, made on the first call for it.
func (r *storageRoot) peer(name string) (*peerRoot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if made := r.ready[name]; made != nil {
		return made, nil
	}
	p := r.peerAt(name)
	if err := makePassable(r.peersDir(), p.dir); err != nil {
		return nil, fmt.Errorf("farmserve: create the directory of peer %s: %w", name, err)
	}
	if r.own != nil {
		as, err := r.own.identity(name)
		if err != nil {
			return nil, err
		}
		p.as = as
		if err := p.makeOwnedStores(); err != nil {
			return nil, err
		}
	}
	if r.sharedCaches != "" {
		if err := p.linkSharedCaches(r.sharedCaches); err != nil {
			netlog.Warn("farmserve: a cache of a peer stays unshared", "dir", r.sharedCaches, "err", err)
		}
	}
	if err := p.makeStores(); err != nil {
		return nil, err
	}
	if r.ready == nil {
		r.ready = map[string]*peerRoot{}
	}
	r.ready[name] = p
	return p, nil
}

// makePassable creates each of dirs that is missing, parents first, and lets every user pass but not list each of them.
// A runner of another identity than the server's passes them to what it owns below.
func makePassable(dirs ...string) error {
	const passable = 0o711
	for _, dir := range dirs {
		if err := os.Mkdir(dir, passable); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		// The umask may have narrowed the mode.
		if err := os.Chmod(dir, passable); err != nil {
			return err
		}
	}
	return nil
}

// makeOwnedStores creates the directory of the peer's caches, which belongs to the peer's identity.
// Caches of another identity, which a peer dropped since then held, are removed first.
func (p *peerRoot) makeOwnedStores() error {
	if err := makePassable(filepath.Dir(p.stores)); err != nil {
		return fmt.Errorf("farmserve: create the peers' caches: %w", err)
	}
	if uid, err := ownerOf(p.stores); err == nil {
		if uid == p.as.uid {
			return nil
		}
		if err := removeTree(p.stores); err != nil {
			return fmt.Errorf("farmserve: remove the caches of an earlier peer: %w", err)
		}
	}
	if err := os.Mkdir(p.stores, 0o700); err != nil {
		return fmt.Errorf("farmserve: create a peer's caches: %w", err)
	}
	if err := p.as.own(p.stores); err != nil {
		return errors.Join(fmt.Errorf("farmserve: give a peer its caches: %w", err), os.Remove(p.stores))
	}
	return nil
}

// peers returns the directories of every peer the root holds any for.
// A peer that has no identity is left out with a warning, so it stops no work on the others.
func (r *storageRoot) peers() ([]*peerRoot, error) {
	names, err := r.peerNames()
	if err != nil {
		return nil, err
	}
	var peers []*peerRoot
	for _, name := range names {
		p := r.peerAt(name)
		if r.own != nil {
			as, err := r.own.ids.identityOfPeer(filepath.Join(r.own.dir(), name))
			if err != nil {
				netlog.Warn("farmserve: a peer's directories are left as they are, since it has no identity", "peer", name, "err", err)
				continue
			}
			p.as = as
		}
		peers = append(peers, p)
	}
	return peers, nil
}

// peerNames returns the name of every peer the root holds any directory for.
func (r *storageRoot) peerNames() ([]string, error) {
	names, err := dirNames(r.peersDir())
	if err != nil {
		return nil, fmt.Errorf("farmserve: list the peers' directories: %w", err)
	}
	if r.own == nil {
		return names, nil
	}
	stored, err := dirNames(r.storesDir())
	if err != nil {
		return nil, fmt.Errorf("farmserve: list the peers' caches: %w", err)
	}
	return slices.Compact(slices.Sorted(slices.Values(append(names, stored...)))), nil
}

// dirNames returns the names of the directories in dir, none when dir does not exist.
func dirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// sweep removes what an earlier server's runs left in the root.
// Of each peer the caches, the hubs' tree stores, the kept builds and the data files stay.
// Whatever else lies in the root goes, such as a directory no language names any more.
func (r *storageRoot) sweep() error {
	failures := []error{removeAllBut(r.dir, netdirs.FarmPeersDirName, netdirs.OwnFarmStoresDirName)}
	names, err := dirNames(r.peersDir())
	failures = append(failures, err)
	for _, name := range names {
		failures = append(failures, removeAllBut(filepath.Join(r.peersDir(), name), keptDirNames()...))
	}
	return errors.Join(failures...)
}

// keptDirNames returns the directories of a peer's directory that are no run's: those that outlast every run.
func keptDirNames() []string {
	return append(sharedDirNames(),
		netdirs.FarmTreeStoreDirName, netdirs.FarmBuildStoreDirName, netdirs.FarmDataStoreDirName, netdirs.FarmDiskHubsDirName)
}

// removeAllBut removes every entry of dir but those named kept.
func removeAllBut(dir string, kept ...string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("farmserve: list %s: %w", dir, err)
	}
	var failures []error
	for _, entry := range entries {
		if !slices.Contains(kept, entry.Name()) {
			failures = append(failures, removeTree(filepath.Join(dir, entry.Name())))
		}
	}
	return errors.Join(failures...)
}

// removeTree removes path and everything below it, its read-only directories included.
// Go extracts a module read-only,
// and a directory must be writable for its entries to be removed.
// It follows no symlink.
func removeTree(path string) error {
	_ = filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o755)
		}
		return nil
	})
	return os.RemoveAll(path)
}

// linkSharedCaches replaces each language's cache directory of the peer with a link to its namesake in shared.
// It creates that directory, and the link's parent, when missing.
// Every server that links to one shared directory so shares its caches with the others.
func (p *peerRoot) linkSharedCaches(shared string) error {
	var failures []error
	for _, name := range languageCacheDirNames() {
		target, link := filepath.Join(shared, name), filepath.Join(p.stores, name)
		err := os.MkdirAll(target, 0o755)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(link), 0o755)
		}
		if err == nil {
			err = os.RemoveAll(link)
		}
		if err == nil {
			err = links.Create(link, target)
		}
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}
