// rootkeeping.go opens the server's disk root beside its RAM root, and keeps both clean while the server runs.
// It also keeps the server's log within a bound of its own.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// rootCheckInterval is the time between two looks at whether a root is due for a clean-up.
	// It is also the time between two looks at the log's size.
	rootCheckInterval = time.Minute
	// logBoundMB is the size in MB past which the server's log is emptied.
	logBoundMB = 64
	// ramKeep is how long the RAM root keeps its caches after its last run, on a machine that allows disk.
	ramKeep = time.Hour
	// setAsidePrefix starts the name of a directory of a root that holds a dropped peer's directories until they are gone.
	setAsidePrefix = "gone-"
)

// farmRoots are the roots of a server.
// The zero farmRoots are those of a server that could not keep a RAM root, which grants no run.
type farmRoots struct {
	ram *storageRoot
	// disk is nil when the server has no RAM root, since a runner sees its files at the RAM root's path.
	disk *diskRoot
}

// all returns the roots there are.
func (r farmRoots) all() []*storageRoot {
	var roots []*storageRoot
	if r.ram != nil {
		roots = append(roots, r.ram)
	}
	if r.disk != nil {
		roots = append(roots, r.disk.storageRoot)
	}
	return roots
}

// prepareRoots opens the roots opts names and removes what the runs of an earlier server left in them.
func prepareRoots(opts Options) farmRoots {
	if opts.RAMRoot == "" {
		return farmRoots{}
	}
	ram := prepareRAMRoot(opts)
	if ram == nil {
		return farmRoots{}
	}
	if ram.own != nil {
		if err := ram.own.removeEarlierCaches(); err != nil {
			netlog.Warn("farmserve: caches of an earlier build stay beside the peers' identities", "err", err)
		}
	}
	return farmRoots{ram: ram, disk: prepareDiskRoot(opts, ram)}
}

// prepareDiskRoot opens the disk root below the install directory of opts, beside ram, whose log its runs write to.
// A root it cannot open is warned about and yields nil, so every hub's files lie in RAM.
func prepareDiskRoot(opts Options, ram *storageRoot) *diskRoot {
	settings := func() peerengine.DiskRootSettings {
		// A policy that cannot be read admits no lease, so nothing is granted under the default this gives.
		policy, _ := opts.policy()
		return policy.DiskRoot
	}
	root, err := openDiskRoot(filepath.Join(opts.InstallDir, netdirs.FarmDiskRootDirName), opts.RAMRoot, settings, opts.Now)
	if err != nil {
		netlog.Warn("farmserve: serving with no disk root, so every hub's files lie in RAM", "err", err)
		return nil
	}
	if err := root.sweep(); err != nil {
		netlog.Warn("farmserve: the disk root keeps leftovers of an earlier server", "err", err)
	}
	root.sharedCaches, root.jobs, root.own, root.log = opts.SharedCaches, opts.Jobs, ram.own, ram.log
	return root
}

// keepRoots cleans up the roots at once and then for as long as the server runs, whenever a clean-up is due.
// While the policy covers no peer it removes every peer's files on disk as soon as no run is on disk.
func (s *server) keepRoots() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	// ramEmptied is the end of the last run the RAM root was emptied after.
	var ramEmptied time.Time
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		ramEmptied = s.lookAtRoots(ramEmptied)
		select {
		case s.looked <- struct{}{}:
		default:
		}
		timer.Reset(rootCheckInterval)
	}
}

// keepLogBounded empties the server's log whenever it has passed its bound.
// It looks at once and then for as long as the server runs.
// The server must have a RAM root.
func (s *server) keepLogBounded() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		s.roots.ram.emptyLogPastBound()
		timer.Reset(rootCheckInterval)
	}
}

// emptyLogPastBound empties the server's log once it holds more than its bound.
// A root with no open log is left alone, and a log that cannot be measured or emptied is warned about.
func (r *storageRoot) emptyLogPastBound() {
	if r.log == nil {
		return
	}
	info, err := r.log.Stat()
	if err == nil && info.Size() > logBoundMB<<20 {
		err = r.log.Truncate(0)
	}
	if err != nil {
		netlog.Warn("farmserve: the server's log was not kept within its bound", "err", err)
	}
}

// lookAtRoots removes from the roots what is due to go now.
// ramEmptied is the end of the last run the RAM root was emptied after, zero for none,
// and the result is that time as this look leaves it.
func (s *server) lookAtRoots(ramEmptied time.Time) time.Time {
	oldestOnDisk := func() time.Time {
		granted, _ := s.sched.use(s.sched.disk)
		return granted
	}
	busy := !oldestOnDisk().IsZero()
	due := s.roots.disk.cleanDue(busy)
	if !busy && (due || s.coversNoPeer()) {
		pruneRevokedPeers(s.opts, farmRoots{disk: s.roots.disk})
	}
	if due {
		s.roots.disk.clean(oldestOnDisk)
	}
	running, ended := s.sched.use(s.sched.ram)
	if running.IsZero() && ended != ramEmptied && s.opts.Now().Sub(ended) >= ramKeep && !s.roots.disk.settings().Off &&
		s.roots.ram.giveBack(s.opts.Now()) {
		return ended
	}
	return ramEmptied
}

// coversNoPeer reports whether a policy is written and covers no peer.
func (s *server) coversNoPeer() bool {
	policy, err := writtenPolicy(s.opts)
	return err == nil && len(policy.Peers) == 0
}

// holdsDisk reports whether the disk root holds any peer's files.
// A root that cannot be listed counts as holding some.
func (s *server) holdsDisk() bool {
	disk := s.roots.disk
	if disk == nil {
		return false
	}
	peers, err := disk.peerNames()
	if err != nil || len(peers) > 0 {
		return true
	}
	names, err := dirNames(disk.dir)
	return err != nil || slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(name, setAsidePrefix) })
}

// giveBack removes every item of the root no grant has used since since, so the memory it takes is free again.
// It reports false when the root could not be listed, so nothing went.
func (r *storageRoot) giveBack(since time.Time) bool {
	items, err := r.peerItems(runningBinaries())
	if err != nil {
		netlog.Warn("farmserve: the RAM root was not listed, so its memory is not given back", "err", err)
		return false
	}
	var chosen []cacheItem
	for _, item := range items {
		if !item.inUse {
			item.keepSince = since
			chosen = append(chosen, item)
		}
	}
	if removed, freed := r.removeItems(chosen, nil); removed > 0 {
		netlog.Info("farmserve: emptied the RAM root, which no run has used for a while", "items", removed, "freed_mb", freed>>20)
	}
	return true
}

// removePeer removes everything the root holds of the peer named name, which no run may be of.
// A later run of the peer has its directories made anew, and need not wait for the removal to end.
func (r *storageRoot) removePeer(name string) error {
	gone, err := r.setPeerAside(name)
	if gone == "" {
		return err
	}
	return errors.Join(err, removeTree(gone))
}

// removeSetAside removes what an earlier removal of a dropped peer left behind in the root.
func (r *storageRoot) removeSetAside() error {
	names, err := dirNames(r.dir)
	failures := []error{err}
	for _, name := range names {
		if strings.HasPrefix(name, setAsidePrefix) {
			failures = append(failures, removeTree(filepath.Join(r.dir, name)))
		}
	}
	return errors.Join(failures...)
}

// setPeerAside moves what the root holds of the peer named name into a new directory in the root, which it returns.
// The path is empty when no such directory could be made.
func (r *storageRoot) setPeerAside(name string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.ready, name)
	p := r.peerAt(name)
	gone, err := tempdir.Make(r.dir, setAsidePrefix)
	if err != nil {
		return "", fmt.Errorf("farmserve: set a dropped peer's directories aside: %w", err)
	}
	var failures []error
	for i, dir := range slices.Compact([]string{p.stores, p.dir}) {
		if err := os.Rename(dir, filepath.Join(gone, strconv.Itoa(i))); !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return gone, errors.Join(failures...)
}
