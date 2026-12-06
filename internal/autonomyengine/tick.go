// tick.go declares the module's tick record: the time of its last tick whose mailbox read succeeded.

package autonomyengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// TickRecord is the module's record of its last tick whose mailbox read succeeded.
type TickRecord struct {
	// At is the time of that tick.
	At time.Time `json:"at"`
}

// FreshAt reports whether now is less than StaleAfter after the record's At.
func (r TickRecord) FreshAt(now time.Time) bool {
	return now.Sub(r.At) < StaleAfter
}

// WriteTick records at as the time of the module's last successful tick, atomically under the record's lock.
func WriteTick(paths Paths, at time.Time) error {
	return state.WriteJSON(paths.TickPath, paths.TickLockPath, TickRecord{At: at})
}

// ReadTick reads the tick record.
// It answers found false for an absent record.
func ReadTick(paths Paths) (TickRecord, bool, error) {
	return state.ReadJSON[TickRecord](paths.TickPath, paths.TickLockPath)
}
