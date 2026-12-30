// movedhub.go makes the ledger's entries name the place their hub was moved to.

package pushledger

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// MendMovedLedger makes every entry of the ledger of the hub at hubPath, its present place, name that place.
// It returns how many entries changed, and names in the error each one that could not be mended.
func MendMovedLedger(hubPath string, move movedpath.Move) (int, error) {
	dir := ledgerDir(hubPath)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	held, err := lock.AcquireWriteLock(filepath.Join(dir, ledgerLockName))
	if err != nil {
		return 0, fmt.Errorf("lock the push ledger: %w", err)
	}
	defer held.Release()

	keys, err := entryKeys(hubPath)
	if err != nil {
		return 0, err
	}
	mended := 0
	var failures []error
	for _, key := range keys {
		path := EntryPath(hubPath, key)
		changed, err := state.RewriteFile(path, path+lockSuffix, move.InJSON)
		failures = append(failures, err)
		if changed {
			mended++
		}
	}
	return mended, errors.Join(failures...)
}
