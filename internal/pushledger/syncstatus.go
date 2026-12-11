// syncstatus.go renders the one-line sync field of a status bar from the ledger.

package pushledger

import (
	"fmt"
	"time"
)

// SyncStatus returns the hub's sync field, `sync: <minutes>m · <seconds>s`, at now.
// The minutes are those the oldest owed work has waited, zero while none is owed.
// An owed entry's work dates from its first-owed time or its oldest landing, whichever is earlier,
// so the field drops as soon as the push of that work lands, even while other work stays owed.
// The seconds are the longest push interval in force across the owed entries, or base while none is owed.
// An entry that is held and not owed counts towards neither.
// An unreadable ledger is returned as its error.
func SyncStatus(hubPath string, now time.Time, base time.Duration) (string, error) {
	entries, err := List(hubPath)
	if err != nil {
		return "", err
	}
	var oldest time.Time
	var longest time.Duration
	for _, entry := range entries {
		if !entry.Owed() {
			continue
		}
		oldest = earliest(oldest, entry.OwedSince())
		longest = max(longest, time.Duration(entry.IntervalS)*time.Second)
	}
	minutes := 0
	if !oldest.IsZero() {
		minutes = int(now.Sub(oldest) / time.Minute)
	}
	if longest == 0 {
		longest = base
	}
	return fmt.Sprintf("sync: %dm · %ds", minutes, int(longest/time.Second)), nil
}

// earliest returns the earlier of a and b, where a zero time stands for no time at all.
func earliest(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}
