// area_root.go — the per-hub area root `lyma-<uid>-<h>`: its name, its opening and its held run directory.

package lymtemp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// areaRootPrefix starts the name of every per-hub area root, beside the lym root's own name.
	areaRootPrefix = "lyma-"

	// areaHashBytes is how many leading bytes of the hub path's SHA-256 the area root's name carries, as hex.
	areaHashBytes = 4
)

var (
	// heldRunsMu guards heldRuns.
	heldRunsMu sync.Mutex
	// heldRuns keeps the runs NewRun made reachable, so the lock file each holds stays open for the process's life.
	heldRuns []*run
)

// areaRootPrefixFor is the name prefix of every area root of uid.
func areaRootPrefixFor(uid int) string {
	return fmt.Sprintf("%s%d-", areaRootPrefix, uid)
}

// AreaRootPath returns the area root of hubPath under tempDir, named `lyma-<uid>-<h>`.
// The <h> is the first four bytes of the SHA-256 of the cleaned hub path, hex-encoded.
// Two hub paths get two roots, and the uid keeps one user's roots apart from another's.
func AreaRootPath(tempDir string, uid int, hubPath string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(hubPath)))
	return filepath.Join(tempDir, areaRootPrefixFor(uid)+hex.EncodeToString(sum[:areaHashBytes]))
}

// OpenAreaRoot opens the area root of hubPath under the system temp directory, creating it 0700 when absent.
// It is refused unless the root is a real directory, owned by the user, with mode exactly 0700.
// The error names the path and the way forward.
// That is to remove the directory, or give it to the user with mode 0700, then run `lym area start` again.
func OpenAreaRoot(hubPath string) (*Root, error) {
	absolute, err := filepath.Abs(hubPath)
	if err != nil {
		return nil, fmt.Errorf("resolve hub path %q: %w", hubPath, err)
	}
	uid := os.Getuid()
	path := AreaRootPath(os.TempDir(), uid, absolute)
	root, err := openRoot(path, uid, time.Now)
	if err != nil {
		return nil, fmt.Errorf("%w; remove the directory, or give it to the user with mode 0700, then run `lym area start` again", err)
	}
	return root, nil
}

// NewRun sweeps the root of dead owners' run directories, then creates a run directory under it.
// It holds the directory's lock until the process ends, so the root's sweep never takes it while the process lives.
// It returns the directory's path.
func (r *Root) NewRun() (dir string, err error) {
	created, err := r.newRun()
	if err != nil {
		return "", err
	}
	heldRunsMu.Lock()
	heldRuns = append(heldRuns, created)
	heldRunsMu.Unlock()
	return created.dir, nil
}
