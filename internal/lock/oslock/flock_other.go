//go:build !linux

// flock_other.go refuses the open for a holder record on the platforms that keep none.

package oslock

import (
	"errors"
	"os"
)

// openRecordFile refuses: a holder record is kept on Linux only.
func openRecordFile(lockPath string, flag int) (*os.File, error) {
	return nil, errors.New("lock: a holder record is kept on Linux only")
}
