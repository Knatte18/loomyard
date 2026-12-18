// peerservice.go runs the peer service, the long-lived farm mode that keeps the policy file in step with the peer record.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/watch"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// peerServiceMode is the mode word of the peer service, the word after `lym farm`.
const peerServiceMode = farmwire.PeerServiceMode

// peerServiceRecheck is the wait between two syncs of the policy that no change of the record wakes.
const peerServiceRecheck = time.Minute

// peerServiceFloor is the least time between the start of one sync and the start of the next.
const peerServiceFloor = time.Second

// peersDirMode is the mode of the peers directory the service makes when it is missing.
const peersDirMode = 0o755

// PeerService is the peer service's input.
type PeerService struct {
	// Dirs are the directories of the machine's peer link.
	Dirs peerengine.Dirs
	// FarmUser reports whether the machine has the farm user's account; nil asks the system.
	FarmUser func() bool
	// Recheck is the wait between two syncs that no change of the record wakes; 0 means a minute.
	Recheck time.Duration
	// After returns a channel that receives once d has passed; nil means time.After.
	After func(time.Duration) <-chan time.Time
}

// RunPeerService keeps the policy file in step with the peer record until ctx ends, and then returns nil.
// It syncs at its start, at each change of the record, and once every recheck period,
// so a policy directory a root step makes later gets the policy within that period.
// Two syncs start at least a second apart.
// A failed sync is logged once per episode and never ends the service.
// It returns ErrRunning when another peer service holds the lock in the peers directory.
func RunPeerService(ctx context.Context, service PeerService) error {
	peersDir := filepath.Join(service.Dirs.State, netdirs.PeersDirName)
	if err := os.MkdirAll(peersDir, peersDirMode); err != nil {
		return fmt.Errorf("farmserve: make the peers directory: %w", err)
	}
	lockPath := filepath.Join(peersDir, netdirs.PeerServiceLockName)
	lock, held, err := filelock.TryAcquire(lockPath)
	if err != nil {
		return fmt.Errorf("farmserve: take the peer service's lock: %w", err)
	}
	if !held {
		return fmt.Errorf("%w: another peer service holds %s", ErrRunning, lockPath)
	}
	defer func() { _ = lock.Release() }()

	farmUser, after, recheck := service.FarmUser, service.After, service.Recheck
	if farmUser == nil {
		farmUser = peerengine.HasFarmUser
	}
	if after == nil {
		after = time.After
	}
	if recheck == 0 {
		recheck = peerServiceRecheck
	}

	var events <-chan watch.Event
	watcher, err := watch.Watch(peersDir, filepath.Base(service.Dirs.RecordPath()))
	if err != nil {
		netlog.Debug("farmserve: the peer record is not watched", "dir", peersDir, "err", err)
	} else {
		defer func() { _ = watcher.Close() }()
		events = watcher.Events()
	}

	warned := false
	for {
		if _, err := peerengine.SyncPolicy(service.Dirs, farmUser()); err != nil {
			err = fmt.Errorf("%w; way forward: fix the cause named there, or run `lym peer start` on this machine", err)
			if warned {
				netlog.Debug("farmserve: the policy is still not in step with the peer record", "err", err)
			} else {
				netlog.Warn("farmserve: the policy is not in step with the peer record", "err", err)
			}
			warned = true
		} else {
			warned = false
		}
		floor := after(peerServiceFloor)
		wake := after(recheck)
		for woken := false; !woken; {
			select {
			case <-ctx.Done():
				return nil
			case <-wake:
				woken = true
			case _, open := <-events:
				if !open {
					events = nil
					continue
				}
				woken = true
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-floor:
		}
	}
}

// runPeerServiceMode runs the peer service mode over args, whose only element is the mode word.
// It runs the service until SIGINT or SIGTERM, and exits 3 when another peer service runs already.
func runPeerServiceMode(host Host, args []string) int {
	if len(args) != 1 {
		return refuseUnknownMode(args)
	}
	dirs, err := host.Peers()
	if err != nil {
		return fail(exitFailure, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	err = RunPeerService(ctx, PeerService{Dirs: dirs})
	switch {
	case err == nil:
		return 0
	case errors.Is(err, ErrRunning):
		return fail(RunningExit, err)
	}
	return fail(exitFailure, err)
}
