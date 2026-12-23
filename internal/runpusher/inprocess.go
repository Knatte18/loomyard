// inprocess.go runs the pushers a long-lived process starts on goroutines of that process, in place of a process each.

package runpusher

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

// hostedHolderReleaseWait bounds the wait for a cancelled hosted holder's lock to come free.
// A cancel leaves running a one-minute nap in a host wait, or two half-minute lock waits in a row.
// It also leaves a pair removal's wait on its driver, which can outlast this bound.
const hostedHolderReleaseWait = 2 * time.Minute

// pusherHost runs every pusher its process starts, each on a goroutine of its own.
type pusherHost struct {
	// ctx is the context every hosted pusher runs under.
	ctx context.Context
	// run is the pusher body of one target.
	run func(ctx context.Context, t Target)
}

// installedHost is the host of this process, nil while every start spawns a process.
var installedHost atomic.Pointer[pusherHost]

// hostedCancelKey is the context key under which a hosted pusher's context carries its own cancel.
type hostedCancelKey struct{}

// hostedHolders holds the cancel of each hosted pusher of this process that holds its target's lock, keyed by lock path.
var hostedHolders sync.Map

// HostInProcess makes every pusher this package starts from then on run inside this process, through run.
// Each pusher runs on a goroutine of its own.
// It serves a long-lived process that would otherwise spawn a `lym loom pusher` process for each start.
// Every hosted pusher runs under a context of its own derived from ctx, so they all end once ctx ends.
// A panic of a hosted pusher is logged with its stack and ends that pusher alone; the target's next start runs it again.
// A hosted pusher that holds its target's lock records itself as in process.
// So a takeover never ends its host, and one made inside this process cancels the context of that pusher alone.
// It returns the function that makes the next starts spawn processes again.
func HostInProcess(ctx context.Context, run func(ctx context.Context, t Target)) (uninstall func()) {
	previous := installedHost.Swap(&pusherHost{ctx: ctx, run: run})
	return func() { installedHost.Store(previous) }
}

// hostsPushers reports whether this process runs the pushers it starts inside itself.
func hostsPushers() bool {
	return installedHost.Load() != nil
}

// spawnOrHost starts the pusher of t on a goroutine of this process's host, and as a detached process with no host.
func spawnOrHost(t Target) error {
	host := installedHost.Load()
	if host == nil {
		return spawnPusher(pusherRequest(t))
	}
	logger.Info("runpusher: started the pusher in process", "target", ledgerKey(t))
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("runpusher: a pusher run in process panicked", "target", ledgerKey(t),
					"panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
			}
		}()
		ctx, cancel := context.WithCancel(host.ctx)
		defer cancel()
		host.run(context.WithValue(ctx, hostedCancelKey{}, cancel), t)
	}()
	return nil
}

// lockForRun takes the pusher lock of t for the pusher running under ctx, from a stalled holder too.
// Until release is called, a takeover inside this process can cancel that pusher when it is a hosted one.
func lockForRun(ctx context.Context, t Target, deps Deps) (release func(), acquired bool, err error) {
	unlock, acquired, err := lockOrTakeOver(deps)
	cancel, hosted := ctx.Value(hostedCancelKey{}).(context.CancelFunc)
	if err != nil || !acquired || !hosted {
		return unlock, acquired, err
	}
	path := LockPath(t)
	hostedHolders.Store(path, cancel)
	return func() {
		// Dropped before the lock comes free, since the lock's next holder stores its own cancel under the same path.
		hostedHolders.Delete(path)
		unlock()
	}, true, nil
}

// endHostedHolder cancels the stalled hosted pusher of this process that has held the lock of t from since.
// It reports whether the lock came free within a bounded wait.
// Before the cancel it keeps the goroutine stacks of this process, and stacks is the file that holds them.
// A holder this process has no cancel of is left running and logged, and so is one that keeps the lock past the wait.
// A holder that took the lock at another time than since is left running.
func endHostedHolder(t Target, since time.Time) (ended bool, stacks string, err error) {
	held, found := hostedHolders.Load(LockPath(t))
	cancel, _ := held.(context.CancelFunc)
	if !found || cancel == nil {
		logger.Warn("runpusher: the stalled pusher holding the lock runs inside this process, which holds no cancel of it, "+
			"so it is not ended; a restart of this process frees the lock", "target", ledgerKey(t))
		return false, "", nil
	}
	// A holder records itself before it stores its cancel, so the cancel of a newer holder is met by that one's record.
	record, _, err := readHolder(t)
	if err != nil || !record.Since.Equal(since) {
		return false, "", err
	}
	stacks = keepProcessStacks(t)
	cancel()
	next, free, err := lock.AcquireWriteLockWithin(LockPath(t), hostedHolderReleaseWait)
	if err != nil {
		return false, stacks, err
	}
	if !free {
		record, _, err = readHolder(t)
		if err == nil && record.Since.Equal(since) {
			logger.Warn("runpusher: the stalled pusher holding the lock was cancelled inside this process and did not end; "+
				"a restart of this process frees the lock", "target", ledgerKey(t), "wait", hostedHolderReleaseWait)
		}
		return false, stacks, err
	}
	return true, stacks, next.Release()
}

// keepProcessStacks writes the stacks of every goroutine of this process to the stalled-stderr file of t.
// It returns that file's path, and empty after a failed write, which it logs, since the takeover goes on either way.
func keepProcessStacks(t Target) string {
	stacks := make([]byte, 1<<20)
	written := runtime.Stack(stacks, true)
	for written == len(stacks) {
		stacks = make([]byte, 2*len(stacks))
		written = runtime.Stack(stacks, true)
	}
	kept := stalledStderrPath(t)
	if err := os.WriteFile(kept, stacks[:written], 0o644); err != nil {
		logger.Warn("runpusher: the stalled pusher's goroutine stacks are not kept", "target", ledgerKey(t), "error", err)
		return ""
	}
	return kept
}
