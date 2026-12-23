// inprocess.go runs the pushers a long-lived process starts on goroutines of that process, in place of a process each.

package runpusher

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/logger"
)

// pusherHost runs every pusher its process starts, each on a goroutine of its own.
type pusherHost struct {
	// ctx is the context every hosted pusher runs under.
	ctx context.Context
	// run is the pusher body of one target.
	run func(ctx context.Context, t Target)
}

// installedHost is the host of this process, nil while every start spawns a process.
var installedHost atomic.Pointer[pusherHost]

// HostInProcess makes every pusher this package starts from then on run inside this process, through run.
// Each pusher runs on a goroutine of its own.
// It serves a long-lived process that would otherwise spawn a `lym loom pusher` process for each start.
// Every hosted pusher runs under ctx, so they all end once ctx ends.
// A panic of a hosted pusher is logged with its stack and ends that pusher alone; the target's next start runs it again.
// A hosted pusher that holds its target's lock records itself as in process, so no takeover ends it and its host with it.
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
		host.run(host.ctx, t)
	}()
	return nil
}
