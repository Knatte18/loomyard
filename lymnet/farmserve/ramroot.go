// ramroot.go holds the server's RAM root, the in-memory directory that holds a directory per peer and the server's log.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/internal/links"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// ramRoot is a directory with a tmpfs mounted at it, which holds the files of the server's runs.
type ramRoot struct {
	dir string
	// boundMB bounds what the root's cache items hold together, in MB.
	// They are every peer's caches, prebuilt binaries, tree stores and kept builds, and the log.
	boundMB int64
	// sharedCaches, when not empty, holds every language's caches, which each peer's directory then links to.
	sharedCaches string
	// jobs removes the prebuilt binaries of the root and tells their hold files; nil in a root that holds none.
	jobs farmjob.Jobs
	// own is set in own-user mode, whose install directory keeps the peers' caches and the log.
	own *ownStores
	// log is the server's log, which its runners write to as well; nil until openLog opens it.
	log *os.File
	// wantMB returns the size in MB the root is to have;
	// nil keeps the size it has.
	wantMB func() (int64, error)

	// mu guards ready, unfitWarned and unfitMB.
	mu sync.Mutex
	// ready holds each peer whose directories this server has made, by name.
	ready map[string]*peerRoot
	// unfitWarned says a size the root could not take was logged,
	// and unfitMB is that size.
	unfitWarned bool
	unfitMB     int64
}

// ownStores is where an own-user server keeps its peers' caches, each peer's under an identity of its own.
type ownStores struct {
	// installDir is the server's install directory, which survives the server and its RAM root.
	installDir string
	ids        SubordinateIDs
}

// dir returns the directory that holds a directory of caches per peer.
func (s *ownStores) dir() string {
	return filepath.Join(s.installDir, netdirs.OwnFarmStoresDirName)
}

// logPath returns the path of the server's log.
// An own-user server's lies outside its mount namespace's RAM root, where the operator reads it.
func (r *ramRoot) logPath() string {
	if r.own != nil {
		return filepath.Join(r.own.installDir, netdirs.FarmLogName)
	}
	return filepath.Join(r.dir, netdirs.FarmLogName)
}

// openLog opens the server's log, readable by its owner alone, and sends the server's own log lines there.
// Lines logged before it is called go to the server's standard error.
func (r *ramRoot) openLog() error {
	file, err := os.OpenFile(r.logPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("farmserve: open the log: %w", err)
	}
	r.log = file
	netlog.SetOutput(file)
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

// openRAMRoot creates dir and has a tmpfs mounted at it, whose caches boundMB bounds.
// A tmpfs already mounted there, such as the farm machine's own of the farm user, is kept as it is.
// Otherwise one of size is mounted, which needs the capability to mount.
func openRAMRoot(dir, size string, boundMB int64) (*ramRoot, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("farmserve: create the RAM root: %w", err)
	}
	if err := mountTmpfs(dir, size); err != nil {
		return nil, fmt.Errorf("farmserve: mount the RAM root %s: %w", dir, err)
	}
	return &ramRoot{dir: dir, boundMB: boundMB}, nil
}

// fitSize mounts the root again at the size wantMB returns, when that differs from the size the root has.
// A size it cannot read or take is logged, once per size,
// and the root keeps the size it has:
// a tmpfs takes no size below what its files hold.
func (r *ramRoot) fitSize() {
	if r.wantMB == nil {
		return
	}
	want, err := r.wantMB()
	if err != nil {
		r.warnUnfit(want, err)
		return
	}
	size, err := r.sizeMB()
	if err != nil {
		r.warnUnfit(want, err)
		return
	}
	if size == want {
		return
	}
	if err := resizeTmpfs(r.dir, want); err != nil {
		r.warnUnfit(want, err)
		return
	}
	r.mu.Lock()
	r.unfitWarned = false
	r.mu.Unlock()
	netlog.Info("farmserve: mounted the RAM root again at a new size", "dir", r.dir, "from_mb", size, "to_mb", want)
}

// warnUnfit logs that the root keeps its size instead of want, err saying why, unless the last such line named want.
func (r *ramRoot) warnUnfit(want int64, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unfitWarned && r.unfitMB == want {
		return
	}
	r.unfitWarned, r.unfitMB = true, want
	netlog.Warn("farmserve: the RAM root keeps the size it has", "dir", r.dir, "want_mb", want, "err", err)
}

// noRoot is the gauge of a server with no RAM root, which grants nothing.
type noRoot struct {
	// dir is the RAM root the server could not keep.
	dir string
}

// pressure returns an error, since there is no RAM root.
func (n noRoot) pressure(int) (rootPressure, error) { return rootPressure{}, n.err() }

// trim does nothing, since there is no RAM root.
func (n noRoot) trim(int64) {}

// trimLive does nothing, since there is no RAM root.
func (n noRoot) trimLive(time.Time, int64) {}

// freeMB returns an error, since there is no RAM root.
func (n noRoot) freeMB() (int64, error) { return 0, n.err() }

// sizeMB returns an error, since there is no RAM root.
func (n noRoot) sizeMB() (int64, error) { return 0, n.err() }

// err says the server has no RAM root.
func (n noRoot) err() error { return fmt.Errorf("farmserve: no RAM root at %q", n.dir) }

// peersDir returns the directory of the root that holds a directory per peer.
func (r *ramRoot) peersDir() string {
	return filepath.Join(r.dir, netdirs.FarmPeersDirName)
}

// storesDir returns the directory that holds a directory per peer with that peer's caches.
func (r *ramRoot) storesDir() string {
	if r.own != nil {
		return r.own.dir()
	}
	return r.peersDir()
}

// peerAt returns the directories of the peer named name, which it does not create, with no identity of its own.
func (r *ramRoot) peerAt(name string) *peerRoot {
	return &peerRoot{dir: filepath.Join(r.peersDir(), name), stores: filepath.Join(r.storesDir(), name), view: r.dir, jobs: r.jobs}
}

// peer returns the directories of the peer named name, made on the first call for it.
func (r *ramRoot) peer(name string) (*peerRoot, error) {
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
		if err := r.own.makePeer(p); err != nil {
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

// makePeer gives p its identity and creates the directory of its caches, which belongs to that identity.
func (s *ownStores) makePeer(p *peerRoot) error {
	if err := makePassable(s.dir()); err != nil {
		return fmt.Errorf("farmserve: create the peers' caches: %w", err)
	}
	// A directory of the server's own user was never given away, since the server ended first.
	// Every finished one belongs to a subordinate id, so an empty one is made anew.
	if uid, err := ownerOf(p.stores); err == nil && uid == os.Getuid() {
		if err := os.Remove(p.stores); err != nil {
			netlog.Debug("farmserve: a peer's caches of the server's own user stay", "dir", p.stores, "err", err)
		}
	}
	as, err := s.ids.identityOfPeer(p.stores)
	if err != nil {
		return err
	}
	err = os.Mkdir(p.stores, 0o700)
	switch {
	case errors.Is(err, fs.ErrExist):
	case err != nil:
		return fmt.Errorf("farmserve: create a peer's caches: %w", err)
	default:
		if err := as.own(p.stores); err != nil {
			return errors.Join(fmt.Errorf("farmserve: give a peer its caches: %w", err), os.Remove(p.stores))
		}
	}
	p.as = as
	return nil
}

// peers returns the directories of every peer the root or the install directory holds any for.
// A peer that has no identity is left out with a warning, so it stops no work on the others.
func (r *ramRoot) peers() ([]*peerRoot, error) {
	names, err := dirNames(r.peersDir())
	if err != nil {
		return nil, fmt.Errorf("farmserve: list the peers' directories: %w", err)
	}
	if r.own != nil {
		stored, err := dirNames(r.storesDir())
		if err != nil {
			return nil, fmt.Errorf("farmserve: list the peers' caches: %w", err)
		}
		names = slices.Compact(slices.Sorted(slices.Values(append(names, stored...))))
	}
	var peers []*peerRoot
	for _, name := range names {
		p := r.peerAt(name)
		if r.own != nil {
			as, err := r.own.ids.identityOfPeer(p.stores)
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
// Of each peer the caches, the hubs' tree stores and the kept builds stay.
// Whatever else lies in the root goes, such as a directory no language names any more.
func (r *ramRoot) sweep() error {
	failures := []error{removeAllBut(r.dir, netdirs.FarmPeersDirName)}
	peers, err := r.peers()
	failures = append(failures, err)
	for _, p := range peers {
		kept := append(sharedDirNames(), netdirs.FarmTreeStoreDirName, netdirs.FarmBuildStoreDirName)
		failures = append(failures, removeAllBut(p.dir, kept...))
	}
	return errors.Join(failures...)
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
