// syncstatus.go computes a hub's sync field, the line reed's status bar draws for how long the hub has been unpushed.

package fabriccli

import (
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
)

// syncStatusUnread is the field of a hub whose configuration or ledger does not read.
const syncStatusUnread = "sync: ?"

// SyncStatusLine returns the sync field of the hub at hubPath, `sync: <minutes>m · <seconds>s`.
// The minutes are those the oldest work still owed to origin has waited.
// The seconds are the push interval the prime's configuration sets.
// It returns the empty string for a directory with no Bolt checkout.
// It returns `sync: ?` when the configuration or the ledger does not read, and logs that failure at Debug.
// Reed's watchdog computes it for the status bar, so it touches no network and only reads.
func SyncStatusLine(hubPath string, now time.Time) string {
	line, err := readSyncStatusLine(hubPath, now)
	if err != nil {
		logger.Debug("fabriccli: the hub's sync field was not read", "hub", hubPath, "error", err)
		return syncStatusUnread
	}
	return line
}

// readSyncStatusLine returns the sync field of the hub at hubPath, empty for a directory with no Bolt checkout.
// The base interval is the one the prime's configuration sets.
func readSyncStatusLine(hubPath string, now time.Time) (string, error) {
	bolt := fabriclayout.BoltDir(hubPath)
	if _, err := os.Stat(bolt); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	boltLocation, err := lymcwd.ResolveWorktree(bolt)
	if err != nil {
		return "", err
	}
	prime, err := hubgeom.PrimeWithoutGit(boltLocation)
	if err != nil {
		return "", err
	}
	config, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return "", err
	}
	timing, _ := config.PushTiming()
	return pushledger.SyncStatus(hubPath, now, timing.Interval)
}
