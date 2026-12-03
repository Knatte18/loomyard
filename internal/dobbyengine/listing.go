// listing.go declares the record of the run listing a dobby's tick read, which readers outside its process draw from.

package dobbyengine

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// Listing is the record of the runs a dobby's last scheduling tick listed, each as the tick judged it.
// Done runs are included.
// A reader outside the dobby's process draws a live dobby's runs from it instead of reading and judging every run again.
// It does so only while PID and StartTicks name the process the dobby's state record names.
// A record an earlier process or another binary wrote says nothing of the runs now.
// It is a machine-local cache that the live dobby's next listing rewrites.
type Listing struct {
	// PID and StartTicks identify the dobby process that wrote the record, as its state record does.
	PID        int    `json:"pid"`
	StartTicks string `json:"start_ticks,omitempty"`
	// WrittenAt is the time of the tick that wrote the record, zero in a record that carries no stamp.
	// A tick writes the record only when its listing changed, so an old stamp can still hold the current runs.
	WrittenAt time.Time `json:"written_at,omitzero"`
	Runs      []RunView `json:"runs"`
}

// ReadListing reads the listing record at path and reports whether it was found.
// An absent file and a file that does not decode both read as not found; the latter logs at Debug.
func ReadListing(path string) (Listing, bool, error) {
	listing, found, err := state.ReadJSON[Listing](path, lockPath(path))
	if errors.Is(err, state.ErrDecode) {
		logger.Debug("dobbyengine: the listing record does not decode and reads as absent", "path", path, "error", err)
		return Listing{}, false, nil
	}
	return listing, found, err
}

// recordListing writes runs as the listing record at Geometry.ListingPath, stamped with this process and with now.
// It writes only when runs differ from the listing last written.
// An empty ListingPath records nothing.
// A write that fails is logged once per episode and holds nothing back; the next tick writes the listing again.
func (d *daemon) recordListing(now time.Time, runs []RunView) {
	if d.geom.ListingPath == "" || (d.listingWritten && reflect.DeepEqual(runs, d.writtenListing)) {
		return
	}
	listing := Listing{PID: os.Getpid(), StartTicks: d.startTicks, WrittenAt: now, Runs: runs}
	if err := state.WriteJSON(d.geom.ListingPath, lockPath(d.geom.ListingPath), listing); err != nil {
		d.listingWrite.Fail("dobbyengine: the listing record was not written; readers draw an older listing", "worktree", d.geom.WorktreeName, "error", err)
		d.listingWritten = false
		return
	}
	d.listingWrite.Recover("dobbyengine: the listing record is written again", "worktree", d.geom.WorktreeName)
	d.writtenListing, d.listingWritten = slices.Clone(runs), true
}
