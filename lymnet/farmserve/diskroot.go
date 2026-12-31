// diskroot.go holds the server's disk root: how it weighs on a grant without a walk of its caches, and its clean-up.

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

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// diskCleanInterval is the longest time between two clean-ups of the disk root.
	diskCleanInterval = time.Hour
	// diskKeep is how long the disk root keeps an item no run uses, as its last clean-up within a day finds it.
	diskKeep = 24*time.Hour - diskCleanInterval
)

// diskRoot is the root on the farm machine's disk, within the bound the machine sets.
// What it holds is measured by its trims and clean-ups, and between them followed by the disk's free space.
// So a weighing walks no cache, and it counts the files of the runs too.
type diskRoot struct {
	*storageRoot
	// settings returns what the machine allows on disk now.
	settings func() peerengine.DiskRootSettings
	now      func() time.Time

	// removing is held while a trim or a clean-up runs.
	removing sync.Mutex

	// facts guards the fields below.
	facts sync.Mutex
	// measured is set once the root was measured: it held heldMB while the disk had freeMB free.
	measured         bool
	heldMB, freeAtMB int64
	// left holds each hub that keeps its files in RAM now but left some here.
	left map[diskHub]bool
	// cleaned is when the last clean-up began, zero before the first.
	cleaned time.Time
	// tried is what the last clean-up was asked to remove early, and carried what one with no run beside it removed.
	tried, carried diskOrders
	// settled is set once a clean-up with no run beside it ran to its end.
	settled bool
}

// diskHub names one hub of a peer in the disk root, the hub by the name of its directories there.
type diskHub struct{ peer, hub string }

// diskOrders is what a clean-up is to remove before its time.
type diskOrders struct {
	// off says the machine allows no disk.
	off bool
	// emptyBefore is when the operator asked for an empty root.
	emptyBefore time.Time
	// left counts the hubs that keep their files in RAM now.
	left int
}

// openDiskRoot returns the disk root at dir, made when missing, whose runners see their files at view.
func openDiskRoot(dir, view string, settings func() peerengine.DiskRootSettings, now func() time.Time) (*diskRoot, error) {
	if err := makePassable(dir); err != nil {
		return nil, fmt.Errorf("farmserve: create the disk root: %w", err)
	}
	return &diskRoot{storageRoot: &storageRoot{dir: dir, view: view}, settings: settings, now: now, left: map[diskHub]bool{}}, nil
}

// space returns the root's space: the disk's size and free space, the bound, and about what the root holds.
func (r *diskRoot) space() (farmwire.DiskRoot, error) {
	free, err := r.freeMB()
	if err != nil {
		return farmwire.DiskRoot{}, err
	}
	size, err := r.sizeMB()
	if err != nil {
		return farmwire.DiskRoot{}, err
	}
	r.facts.Lock()
	defer r.facts.Unlock()
	var held int64
	if r.measured {
		held = max(0, r.heldMB+r.freeAtMB-free)
	}
	return farmwire.DiskRoot{SizeMB: size, FreeMB: free, HeldMB: held, BoundMB: r.settings().BoundMB(free + held)}, nil
}

// pressure returns how the root weighs on the next grant beside active runs that hold slots on it.
// It holds the grant for the disk's free space under its floor, or for the root over its bound.
// It marks a live trim due for either, and for a root past its low mark.
func (r *diskRoot) pressure(active int) (rootPressure, error) {
	space, err := r.space()
	if err != nil {
		return rootPressure{}, err
	}
	facts := pressureFacts{
		disk: true, freeMB: space.FreeMB, sizeMB: space.SizeMB, heldMB: space.HeldMB, boundMB: space.BoundMB, active: active,
	}
	if pressure, under := floorPressure(facts); under {
		return pressure, nil
	}
	return cachePressure(facts), nil
}

// trim removes the root's least recently used items until shortMB of them are gone.
// It also goes on until the root holds three quarters of its bound or less, the files of its runs included.
func (r *diskRoot) trim(shortMB int64) {
	r.trimUnused(time.Time{}, shortMB)
}

// trimLive removes as trim does, but keeps each item a run may have used since since, the grant of the oldest run here.
// Each grant marks what its run was told the farm holds, so any other item may go beside the runs.
func (r *diskRoot) trimLive(since time.Time, shortMB int64) {
	r.trimUnused(since.Add(-buildCacheMarkInterval), shortMB)
}

// trimUnused trims the root by shortMB at least, and down to three quarters of its bound.
// It keeps an item used at keepSince or later, unless keepSince is zero.
func (r *diskRoot) trimUnused(keepSince time.Time, shortMB int64) {
	r.removing.Lock()
	defer r.removing.Unlock()
	listed, unlisted, err := r.listCaches()
	if err != nil {
		netlog.Warn("farmserve: the disk root was not listed, so nothing is trimmed", "err", err)
		return
	}
	free, err := r.freeMB()
	if err != nil {
		netlog.Warn("farmserve: the disk root's free space was not read, so nothing is trimmed", "err", err)
		return
	}
	var items []cacheItem
	for _, l := range listed {
		items = append(items, l.items...)
	}
	running := runningBinaries()
	for i := range items {
		items[i].keepSince = keepSince
		items[i].inUse = running[items[i].file] || !keepSince.IsZero() && !items[i].lastUse.Before(keepSince)
	}
	held := totalBytes(items) + unlisted + r.runBytes()
	bound := r.settings().BoundMB(free+held>>20) << 20
	chosen := chooseTrim(items, bound, max(shortMB<<20, held-bound*trimTargetQuarters/4), time.Time{})
	removed, freed := r.removeItems(chosen, nil)
	r.record(held - freed)
	netlog.Info("farmserve: trimmed the disk root", "live", !keepSince.IsZero(), "items", removed, "freed_mb", freed>>20,
		"held_mb", (held-freed)>>20, "bound_mb", bound>>20)
}

// peerCaches is what the root lists of one peer's caches.
type peerCaches struct {
	peer  *peerRoot
	items []cacheItem
}

// listCaches returns the items of each peer's caches, and the bytes held by the peers it cannot list.
// Such a peer is warned about and left out.
func (r *diskRoot) listCaches() (listed []peerCaches, unlistedBytes int64, err error) {
	peers, err := r.peers()
	if err != nil {
		return nil, 0, err
	}
	for _, p := range peers {
		items, err := p.cacheItems()
		if err != nil {
			netlog.Warn("farmserve: a peer's caches on disk were not listed, so none of them is removed", "dir", p.dir, "err", err)
			unlistedBytes += p.keptBytes()
			continue
		}
		listed = append(listed, peerCaches{p, items})
	}
	return listed, unlistedBytes, nil
}

// keptBytes returns what the peer's directories that outlast its runs hold, less what may not be read.
func (p *peerRoot) keptBytes() int64 {
	var total int64
	err := p.as.act(func() error {
		for _, name := range keptDirNames() {
			total += bytesBelow(filepath.Join(p.stores, name), 1)
			if p.dir != p.stores {
				total += bytesBelow(filepath.Join(p.dir, name), 1)
			}
		}
		return nil
	})
	if err != nil {
		netlog.Warn("farmserve: a peer's caches on disk were not measured", "dir", p.dir, "err", err)
	}
	return total
}

// record notes that the root holds heldBytes as of now.
func (r *diskRoot) record(heldBytes int64) {
	free, err := r.freeMB()
	if err != nil {
		netlog.Warn("farmserve: the disk root was not measured", "err", err)
		return
	}
	r.facts.Lock()
	defer r.facts.Unlock()
	r.measured, r.heldMB, r.freeAtMB = true, heldBytes>>20, free
}

// runBytes returns what the run directories of every peer hold, less what may not be read.
func (r *diskRoot) runBytes() int64 {
	peers, err := r.peers()
	if err != nil {
		netlog.Warn("farmserve: the runs on disk were not measured", "err", err)
		return 0
	}
	var total int64
	for _, p := range peers {
		names, err := dirNames(p.dir)
		if err != nil {
			netlog.Warn("farmserve: a peer's runs on disk were not measured", "dir", p.dir, "err", err)
			continue
		}
		err = p.as.act(func() error {
			for _, name := range names {
				if !slices.Contains(keptDirNames(), name) {
					total += bytesBelow(filepath.Join(p.dir, name), 1)
				}
			}
			return nil
		})
		if err != nil {
			netlog.Warn("farmserve: a peer's runs on disk were not measured", "dir", p.dir, "err", err)
		}
	}
	return total
}

// bytesBelow returns the size of the regular files below dir, less those removed meanwhile or not readable.
// Each file's size is rounded up to a whole number of units of unit bytes, a number above zero.
func bytesBelow(dir string, unit int64) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += (info.Size() + unit - 1) / unit * unit
		}
		return nil
	})
	return total
}

// holdHub marks a grant on disk of the peer's hub, whose files the root then holds.
func (r *diskRoot) holdHub(peer, hub string) error {
	r.facts.Lock()
	delete(r.left, diskHub{peer, hub})
	r.facts.Unlock()
	mark := r.hubMark(peer, hub)
	if err := os.MkdirAll(filepath.Dir(mark), 0o700); err != nil {
		return fmt.Errorf("farmserve: mark a hub on disk: %w", err)
	}
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return fmt.Errorf("farmserve: mark a hub on disk: %w", err)
	}
	// A write of nothing to an empty file sets no modification time.
	now := r.now()
	return os.Chtimes(mark, now, now)
}

// leaveHub has the next clean-up remove what the peer's hub left here, as its files lie in RAM now.
// The caches of a peer do not tell its hubs apart, so all of them go with it.
func (r *diskRoot) leaveHub(peer, hub string) {
	if _, err := os.Stat(r.hubMark(peer, hub)); errors.Is(err, fs.ErrNotExist) {
		return
	}
	r.facts.Lock()
	defer r.facts.Unlock()
	r.left[diskHub{peer, hub}] = true
}

// hubMark returns the path of the file that says the root holds files of the peer's hub.
func (r *diskRoot) hubMark(peer, hub string) string {
	return filepath.Join(r.peersDir(), peer, netdirs.FarmDiskHubsDirName, hub)
}

// orders returns what the next clean-up is to remove before its time; the caller holds facts.
func (r *diskRoot) orders() diskOrders {
	settings := r.settings()
	// In one location, so that two readings of one order compare as equal.
	return diskOrders{off: settings.Off, emptyBefore: settings.EmptyBefore.UTC(), left: len(r.left)}
}

// cleanDue reports whether a clean-up is due.
// active says a run holds slots on the root, which keeps what it may use through that clean-up.
// A new order is due at once, and again once no run is left to keep anything.
func (r *diskRoot) cleanDue(active bool) bool {
	r.facts.Lock()
	defer r.facts.Unlock()
	if r.cleaned.IsZero() || r.now().Sub(r.cleaned) >= diskCleanInterval {
		return true
	}
	orders := r.orders()
	if !orders.off {
		r.carried.off = false
	}
	open := orders.off && !r.carried.off || orders.emptyBefore.After(r.carried.emptyBefore) || orders.left > 0
	return open && (!active || orders != r.tried)
}

// clean removes each item no run has used for a day, and before its time what these no longer keep:
// a machine that allows no disk, an operator who asked for an empty root, and a hub that keeps its files in RAM now.
// oldest returns when the oldest run on the root was granted its slots, zero for none, and is asked again as items go.
// What such a run may use stays.
// An order to empty the root can arrive after an earlier clean-up.
// With no run beside the clean-up, such an order also takes what was used between the order and now.
// It measures the root as it goes.
func (r *diskRoot) clean(oldest func() time.Time) {
	r.removing.Lock()
	defer r.removing.Unlock()
	now := r.now()
	r.facts.Lock()
	r.cleaned = now
	orders := r.orders()
	r.tried = orders
	// The first clean-up keeps to the order's own time, since an order carried out before a restart is read again.
	arrived := r.settled && orders.emptyBefore.After(r.carried.emptyBefore)
	left := map[diskHub]bool{}
	for hub := range r.left {
		left[hub] = true
	}
	r.facts.Unlock()

	listed, unlisted, err := r.listCaches()
	if err != nil {
		netlog.Warn("farmserve: the disk root was not listed, so nothing is cleaned up", "err", err)
		return
	}
	// seen is set once a run was on the root, which may have had items kept for it even if it ended meanwhile.
	seen := false
	asked := func() time.Time {
		granted := oldest()
		seen = seen || !granted.IsZero()
		return granted
	}
	granted := asked()
	applied := orders
	// Beside a run the order keeps its own time, so a busy root is not emptied over and over.
	if arrived && granted.IsZero() {
		applied.emptyBefore = now
	}
	running := runningBinaries()
	var items, chosen []cacheItem
	for _, l := range listed {
		items = append(items, l.items...)
		marks, err := fileItems(filepath.Join(l.peer.dir, netdirs.FarmDiskHubsDirName))
		if err != nil {
			netlog.Warn("farmserve: a peer's hubs on disk were not listed", "dir", l.peer.dir, "err", err)
		}
		for _, item := range slices.Concat(l.items, marks) {
			item.keepSince = cleanBefore(now, granted, applied, leftBehind(l.peer, item, left))
			if !running[item.file] && item.lastUse.Before(item.keepSince) {
				chosen = append(chosen, item)
			}
		}
	}
	removed, freed := r.removeItems(chosen, asked)
	r.record(totalBytes(items) + unlisted + r.runBytes() - freed)
	if removed > 0 {
		netlog.Info("farmserve: cleaned up the disk root", "items", removed, "freed_mb", freed>>20)
	}
	if !asked().IsZero() || seen {
		return
	}
	r.facts.Lock()
	defer r.facts.Unlock()
	r.carried, r.settled = orders, true
	for hub := range left {
		delete(r.left, hub)
	}
}

// cleanBefore returns the time a clean-up at now removes an item last used before.
// leftBehind says the item belongs to a hub that keeps its files in RAM now.
// A run granted at oldest, unless zero, keeps what it may have used, whatever the orders say.
func cleanBefore(now, oldest time.Time, orders diskOrders, leftBehind bool) time.Time {
	before := now.Add(-diskKeep)
	if orders.emptyBefore.After(before) {
		before = orders.emptyBefore
	}
	if orders.off || leftBehind {
		before = now
	}
	if kept := oldest.Add(-buildCacheMarkInterval); !oldest.IsZero() && kept.Before(before) {
		before = kept
	}
	return before
}

// leftBehind reports whether item of peer p may hold files of a hub in left:
// that hub's own store or mark, or any of the caches the peer's hubs share.
func leftBehind(p *peerRoot, item cacheItem, left map[diskHub]bool) bool {
	peer := filepath.Base(p.dir)
	own, err := filepath.Rel(p.dir, item.path)
	parts := strings.Split(filepath.ToSlash(own), "/")
	perHub := []string{netdirs.FarmTreeStoreDirName, netdirs.FarmBuildStoreDirName, netdirs.FarmDataStoreDirName, netdirs.FarmDiskHubsDirName}
	if err == nil && len(parts) > 1 && slices.Contains(perHub, parts[0]) {
		return left[diskHub{peer, parts[1]}]
	}
	for hub := range left {
		if hub.peer == peer {
			return true
		}
	}
	return false
}
