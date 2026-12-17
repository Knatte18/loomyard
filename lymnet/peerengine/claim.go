// claim.go keeps this machine's one claim on the loopback port a peer's farm machine pins for a hub's origin.
// Hubs of one machine that name one origin share that port, so one of them at a time holds its forward.

package peerengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
)

// forwardClaimLockSuffix and forwardClaimRecordSuffix follow a claim's name in the files it keeps.
const (
	forwardClaimLockSuffix   = ".claim"
	forwardClaimRecordSuffix = ".json"
)

// forwardClaim is the record beside a claim's lock: the hub that holds the lock.
type forwardClaim struct {
	Hub string `json:"hub"`
}

// ClaimForward takes this machine's claim on port, the loopback port of peer's farm machine that hub forwards.
// It returns the function that gives the claim back.
// A claim another hub holds is refused, naming that hub and the way forward:
// leaving the farm to that hub, or ending that hub's listener.
// The kernel frees the lock with its holder, so a hub that ends leaves no claim behind.
func ClaimForward(dirs Dirs, peer string, port int, hub string) (release func(), err error) {
	if err := os.MkdirAll(dirs.forwardsDir(), 0o700); err != nil {
		return nil, fmt.Errorf("peerengine: make the forward claims directory: %w", err)
	}
	base := filepath.Join(dirs.forwardsDir(), peerKeyFileName(peer)+"-"+strconv.Itoa(port))
	lockPath, recordPath := base+forwardClaimLockSuffix, base+forwardClaimRecordSuffix
	recordLockPath := recordPath + recordLockSuffix
	held, acquired, err := filelock.TryAcquire(lockPath)
	if err != nil {
		return nil, fmt.Errorf("peerengine: lock the claim on port %d of peer %s: %w", port, peer, err)
	}
	if !acquired {
		// A holder that has not written its record yet leaves the name unknown.
		holder, found, readErr := records.ReadJSON[forwardClaim](recordPath, recordLockPath)
		name := "another hub of this machine"
		if readErr == nil && found && holder.Hub != "" {
			name = holder.Hub
		}
		return nil, fmt.Errorf("port %d of peer %s is forwarded by %s, and two hubs cannot share one forward; "+
			"way forward: leave the farm to that hub, or end its listener by turning its farm off there", port, peer, name)
	}
	if err := records.WriteJSON(recordPath, recordLockPath, forwardClaim{Hub: hub}); err != nil {
		held.Release()
		return nil, fmt.Errorf("peerengine: record the claim on port %d of peer %s: %w", port, peer, err)
	}
	return func() {
		// The record goes before the lock, so a later holder never finds this one's name.
		_ = os.Remove(recordPath)
		held.Release()
	}, nil
}
