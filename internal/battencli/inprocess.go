// inprocess.go runs a pass of "lym batten run" inside the calling process, as a dobby runs the passes of its runs.
// It also registers a pass in the hub's owner record, in its own process or in its host's.

package battencli

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/tendercli"
)

const (
	// cancelWatchFloor and cancelWatchCeiling bound the wait between two reads of an in-process pass's cancel watch.
	// The wait starts at the floor and doubles to the ceiling while no cancel begins.
	cancelWatchFloor   = time.Second
	cancelWatchCeiling = 30 * time.Second
	// passPanicExit is the exit code of an in-process pass that panicked, the code a panicking Go program exits with.
	passPanicExit = 2
)

// inProcessPass is what a pass run inside its caller's process keeps beside its receiver.
type inProcessPass struct {
	// ctx is the pass's context, which stop ends.
	ctx context.Context
	// stop ends the pass's context.
	stop context.CancelFunc
	// network is the pass's context carrying the pass's own network gate; nil until the pass is wired in a hub.
	network context.Context
	// unregister removes the pass's in-process record; nil until the pass registers one.
	unregister func()
}

// RunPassInProcess runs one pass of `lym batten run` inside this process, as the verb runs in primeAnchor.
// args are the batten group's arguments: `run`, the slug and the pass's flags.
// It writes the pass's envelope to out and returns the code the verb exits with.
// The pass registers an in-process record in the hub's owner record and removes it when it returns.
// No end of the run's processes signals that record.
// A cancel of the run that begins while the pass runs ends the pass's context,
// so the pass returns and frees the run's locks for the cancel.
// The pass leaves the dobby that drives the run alone, since that dobby is its caller.
// The pass carries a network gate of its own on its context, whatever gate this process installed.
// A pause holds the network calls the pass makes on its own goroutine through it, under its run's pause entry.
// A wait there ends when the pass's context ends.
// A panic of the pass is recovered and logged with its stack; the pass then writes an error envelope and returns 2.
func RunPassInProcess(ctx context.Context, primeAnchor string, args []string, out io.Writer) (code int) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	c := newBattenCLI()
	c.inProcess = &inProcessPass{ctx: ctx, stop: stop}
	defer func() {
		if c.inProcess.unregister != nil {
			c.inProcess.unregister()
		}
	}()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.Error("battencli: a pass run in process panicked", "args", args, "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
			output.Err(out, fmt.Sprintf("battencli: the pass panicked: %v; the trace log of the dobby's process holds its stack", recovered))
			code = passPanicExit
		}
	}()
	cmd := c.command()
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	return clihelp.RunRootCtx(lymcwd.WithCwd(ctx, primeAnchor), cmd, out)
}

// gateNetworkCalls makes a pause hold the pass's network calls under slug's pause entry.
// A pass in a process of its own moves the process's network gate to slug.
// A pass run in process leaves its host's gate alone, since every pass in the host shares it, and the host may have none.
// It carries a gate of its own on its network context instead, over the prime location; outside a hub it carries none.
func (c *battenCLI) gateNetworkCalls(location *lymcwd.Location, slug string) {
	if c.inProcess == nil {
		pauserecord.SetGateSlug(slug)
		return
	}
	if gate, ok := tendercli.PassGate(location, slug); ok {
		c.inProcess.network = pauserecord.WithGate(c.inProcess.ctx, gate)
	}
}

// networkContext returns the context the pass's network calls go out under.
// It is the in-process pass's context carrying its gate once gateNetworkCalls set one, and the background otherwise,
// so the calls of a pass in a process of its own go through the process's installed gate.
func (c *battenCLI) networkContext() context.Context {
	if c.inProcess != nil && c.inProcess.network != nil {
		return c.inProcess.network
	}
	return context.Background()
}

// registerSeededRun records the batten of runID in the hub's owner record, for verb "run" only.
// A pass in its own process registers that process.
// An in-process pass registers an in-process record of its host, which it removes when it returns.
// It runs once a seed agrees with this invocation or is written;
// a start refused before or at the seed registers nothing.
// A failed registration is logged and the run goes on.
func (c *battenCLI) registerSeededRun(location *lymcwd.Location, runID, verb string) {
	if verb != "run" {
		return
	}
	dir := fabriclayout.RunProcDir(location.HubPath)
	record := runproc.SelfRecord(runproc.RoleBatten)
	if c.inProcess != nil {
		record = runproc.InProcessRecord(runproc.RoleBatten)
	}
	if err := runproc.Register(dir, runID, record); err != nil {
		logger.Warn("battencli: could not register the batten process", "slug", runID, "error", err.Error())
		return
	}
	if c.inProcess != nil {
		c.inProcess.unregister = func() {
			if err := runproc.Remove(dir, runID, record); err != nil {
				logger.Warn("battencli: could not remove the in-process batten record", "slug", runID, "error", err.Error())
			}
		}
	}
}

// stopOnCancel ends the in-process pass's context once a cancel of its run begins.
// It watches until ctx ends or the function it returns is called.
// It first reads the run's cancel lock after cancelWatchFloor.
// It doubles the wait to cancelWatchCeiling while no cancel holds the lock.
func (c *battenCLI) stopOnCancel(ctx context.Context) (stopWatch func()) {
	done := make(chan struct{})
	go func() {
		wait := cancelWatchFloor
		for {
			timer := time.NewTimer(wait)
			select {
			case <-done:
				timer.Stop()
				return
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if c.endPassOnCancel() {
				return
			}
			wait = min(wait*2, cancelWatchCeiling)
		}
	}()
	return func() { close(done) }
}

// endPassOnCancel ends the in-process pass's context when a cancel of its run holds the cancel lock.
// It reports whether it did.
// A lock that cannot be read ends nothing.
func (c *battenCLI) endPassOnCancel() bool {
	reading, err := readCancelLock(c.location, c.slug)
	if err != nil {
		logger.Debug("battencli: an in-process pass could not read the cancel lock", "slug", c.slug, "error", err.Error())
		return false
	}
	if !reading.Present {
		return false
	}
	logger.Info("battencli: a cancel of the run began, so the in-process pass ends", "slug", c.slug)
	c.inProcess.stop()
	return true
}
