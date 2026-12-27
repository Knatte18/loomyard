// runtemp.go keeps the temporary files of runs on disk in the RAM root, while that root has room for them.

package farmserve

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// tmpfsPageBytes is the unit in which a file in the RAM root takes space there: the machine's memory page.
var tmpfsPageBytes = int64(os.Getpagesize())

// ramTemps are the temporary directories the RAM root holds of runs whose other files lie on disk.
// The zero ramTemps holds none.
// It is safe for concurrent use.
type ramTemps struct {
	mu   sync.Mutex
	held map[*ramTemp]bool
}

// ramTemp is where one run on disk has its temporary files in the RAM root.
type ramTemp struct {
	root *storageRoot
	// dir is a run directory of the run's peer in root, of which the run uses the temporary directory alone.
	dir runDir
	// ranShort is called when the root's free space fell too low during a run whose files held more than its share.
	ranShort func()
}

// makeTemp makes room in the root for the temporary files of a run of the peer named name whose other files lie on disk.
// active is how many runs hold slots on the root.
// ranShort is called when the root runs short of free space during the run and the run's files hold more than its share.
// It returns nil when the root has no room to spare or none could be made, which is logged.
func (r *storageRoot) makeTemp(name string, active int, ranShort func()) *ramTemp {
	r.fitSize()
	r.temps.mu.Lock()
	defer r.temps.mu.Unlock()
	free, err := r.freeMB()
	var size int64
	if err == nil {
		size, err = r.sizeMB()
	}
	if err != nil {
		netlog.Warn("farmserve: a run's temporary files lie on disk, since the RAM root was not read", "err", err)
		return nil
	}
	facts := tempFacts{freeMB: free, sizeMB: size, promisedMB: r.temps.promisedLocked(), active: active}
	if !tempFits(facts) {
		netlog.Info("farmserve: a run's temporary files lie on disk, since the RAM root is short of room",
			"free_mb", free, "size_mb", size, "promised_mb", facts.promisedMB)
		return nil
	}
	peer, err := r.peer(name)
	var dir runDir
	if err == nil {
		dir, err = peer.newRun()
	}
	if err != nil {
		netlog.Warn("farmserve: a run's temporary files lie on disk, since they got no directory in the RAM root", "err", err)
		return nil
	}
	temp := &ramTemp{root: r, dir: dir, ranShort: ranShort}
	if r.temps.held == nil {
		r.temps.held = map[*ramTemp]bool{}
	}
	r.temps.held[temp] = true
	return temp
}

// promisedMB returns the space in MB that the runs with temporary files here may still take of their shares.
func (t *ramTemps) promisedMB() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.promisedLocked()
}

// promisedLocked returns what promisedMB does; the caller holds mu.
func (t *ramTemps) promisedLocked() int64 {
	var promised int64
	for temp := range t.held {
		promised += max(0, tempShareMB-temp.writtenMB())
	}
	return promised
}

// tempDir returns the directory that holds the run's temporary files.
func (t *ramTemp) tempDir() string {
	return filepath.Join(t.dir.path, netdirs.FarmRunTmpName)
}

// writtenMB returns what the temporary files hold now in MB, 0 when they may not be read.
func (t *ramTemp) writtenMB() int64 {
	var written int64
	err := t.dir.peer.as.act(func() error {
		written = bytesBelow(t.tempDir(), tmpfsPageBytes)
		return nil
	})
	if err != nil {
		netlog.Warn("farmserve: a run's temporary files were not measured", "dir", t.dir.path, "err", err)
	}
	return written >> 20
}

// freeMB returns the free space of the RAM root in MB.
// It tells ranShort when that is too low for the run's result and the run's files hold more than its share.
func (t *ramTemp) freeMB() (int64, error) {
	free, err := t.root.freeMB()
	if err == nil && free < lowFreeMB && t.writtenMB() > tempShareMB {
		t.ranShort()
	}
	return free, err
}

// remove deletes the temporary files and gives their share of the root back.
func (t *ramTemp) remove() error {
	err := t.dir.remove()
	t.root.temps.mu.Lock()
	defer t.root.temps.mu.Unlock()
	delete(t.root.temps.held, t)
	return err
}
