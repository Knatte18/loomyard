// ramroot.go opens the server's RAM root, the root in memory, and keeps it at the size it is to have.

package farmserve

import (
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/lymnet/netlog"
)

// openRAMRoot creates dir and has a tmpfs mounted at it, whose caches boundMB bounds.
// A tmpfs already mounted there, such as the farm machine's own of the farm user, is kept as it is.
// Otherwise one of size is mounted, which needs the capability to mount.
func openRAMRoot(dir, size string, boundMB int64) (*storageRoot, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("farmserve: create the RAM root: %w", err)
	}
	if err := mountTmpfs(dir, size); err != nil {
		return nil, fmt.Errorf("farmserve: mount the RAM root %s: %w", dir, err)
	}
	return &storageRoot{dir: dir, boundMB: boundMB}, nil
}

// fitSize mounts the root again at the size wantMB returns, when that differs from the size the root has.
// A size it cannot read or take is logged, once per size,
// and the root keeps the size it has:
// a tmpfs takes no size below what its files hold.
func (r *storageRoot) fitSize() {
	if r.wantMB == nil {
		return
	}
	want, err := r.wantMB()
	if err != nil {
		r.warnUnfit(want, err)
		return
	}
	size, err := r.sizeMB()
	if err != nil {
		r.warnUnfit(want, err)
		return
	}
	if size == want {
		return
	}
	if err := resizeTmpfs(r.dir, want); err != nil {
		r.warnUnfit(want, err)
		return
	}
	r.mu.Lock()
	r.unfitWarned = false
	r.mu.Unlock()
	netlog.Info("farmserve: mounted the RAM root again at a new size", "dir", r.dir, "from_mb", size, "to_mb", want)
}

// warnUnfit logs that the root keeps its size instead of want, err saying why, unless the last such line named want.
func (r *storageRoot) warnUnfit(want int64, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unfitWarned && r.unfitMB == want {
		return
	}
	r.unfitWarned, r.unfitMB = true, want
	netlog.Warn("farmserve: the RAM root keeps the size it has", "dir", r.dir, "want_mb", want, "err", err)
}

// noRoot is the gauge of a server with no RAM root, which grants nothing.
type noRoot struct {
	// dir is the RAM root the server could not keep.
	dir string
}

// pressure returns an error, since there is no RAM root.
func (n noRoot) pressure(int) (rootPressure, error) { return rootPressure{}, n.err() }

// trim does nothing, since there is no RAM root.
func (n noRoot) trim(int64) {}

// trimLive does nothing, since there is no RAM root.
func (n noRoot) trimLive(time.Time, int64) {}

// freeMB returns an error, since there is no RAM root.
func (n noRoot) freeMB() (int64, error) { return 0, n.err() }

// sizeMB returns an error, since there is no RAM root.
func (n noRoot) sizeMB() (int64, error) { return 0, n.err() }

// err says the server has no RAM root.
func (n noRoot) err() error { return fmt.Errorf("farmserve: no RAM root at %q", n.dir) }
