// inprocess.go runs a pass of "lym batten run" inside the calling process.
// It also registers a pass in the hub's owner record, in its own process or in its host's.

package battencli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gopanic"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/tendercli"
)

const (
	// cancelWatchFloor and cancelWatchCeiling bound the wait between two reads of an in-process pass's cancel watch.
	cancelWatchFloor   = time.Second
	cancelWatchCeiling = 30 * time.Second
)

// inProcessPass is what a pass run inside its caller's process keeps beside its receiver.
type inProcessPass struct {
	// ctx is the pass's context.
	ctx context.Context
	// stop ends the pass's context.
	stop context.CancelFunc
	// network is the pass's context carrying the pass's own network gate; nil until the pass is wired in a hub.
	network context.Context

	// mu guards unregister and ended.
	// A pass that panicked returns while a goroutine of it may still register its record.
	mu sync.Mutex
	// unregister removes the pass's in-process record; nil until the pass registers one.
	unregister func()
	// ended reports that the pass returned.
	ended bool
}

// keepUnregister keeps the removal of the pass's in-process record for the pass's end.
// A pass that already ended removes the record at once.
func (p *inProcessPass) keepUnregister(unregister func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		unregister()
		return
	}
	p.unregister = unregister
}

// end removes the pass's in-process record, when it registered one, and marks the pass ended.
func (p *inProcessPass) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ended = true
	if p.unregister != nil {
		p.unregister()
		p.unregister = nil
	}
}

// RunPassInProcess runs one pass of `lym batten run` inside this process, as the verb runs in primeAnchor.
// args are the batten group's arguments: `run`, the slug and the pass's flags.
// It writes the pass's envelope to out and returns the code the verb exits with.
// The pass registers an in-process record in the hub's owner record and removes it when it returns.
// No end of the run's processes signals that record.
// A cancel of the run that begins while the pass runs ends the pass's context,
// so the pass returns and frees the run's locks for the cancel.
// The pass leaves the dobby that drives the run alone.
// A pause holds the network calls the pass makes on its own goroutine under its run's pause entry,
// through a network gate of the pass's own, whatever gate this process installed.
// A wait there ends when the pass's context ends, and so does a remote git call that runs under it.
// A panic of the pass is recovered and logged with its stack.
// So is a panic of a goroutine its batten or shed code starts.
// The pass then ends its context, writes an error envelope and returns dobbyengine.PassExitPanicked at once.
// It waits for none of its other goroutines, which may hold file locks only the end of this process frees.
// A goroutine that panics after the pass returned is logged only, and its exit code tells nothing of it.
func RunPassInProcess(ctx context.Context, primeAnchor string, args []string, out io.Writer) int {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	pass := &inProcessPass{stop: stop}
	// Deferred here, so the record of a pass that panicked is removed without waiting for its body.
	defer pass.end()
	return runPassInProcess(ctx, args, out, func(ctx context.Context) int {
		pass.ctx = ctx
		c := newBattenCLI()
		c.inProcess = pass
		cmd := c.command()
		cmd.SetOut(out)
		cmd.SetErr(out)
		cmd.SetArgs(args)
		return clihelp.RunRootCtx(lymcwd.WithCwd(ctx, primeAnchor), cmd, out)
	})
}

// runPassInProcess runs run, a pass's body, and returns the body's code.
// A panic of the body, or of a goroutine started under the context run gets, ends that context.
// It then writes an error envelope to out and returns dobbyengine.PassExitPanicked without waiting for the body.
// args name the pass in the log.
func runPassInProcess(ctx context.Context, args []string, out io.Writer, run func(ctx context.Context) int) int {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	panicked := make(chan any, 1)
	// Set ahead of the log line, so the pass's own exit cannot overtake a panic that precedes it while it is logged.
	var panicking atomic.Bool
	ctx = gopanic.WithCatcher(ctx, func(recovered any, stack []byte) {
		panicking.Store(true)
		// Logged ahead of the send, so the stack is written before the process can end over the exit.
		logger.Error("battencli: a pass run in process panicked", "args", args, "panic", fmt.Sprint(recovered), "stack", string(stack))
		select {
		case panicked <- recovered:
		default:
		}
	})
	exited := make(chan int, 1)
	gopanic.Go(ctx, func() {
		exited <- run(ctx)
	})
	var recovered any
	select {
	case code := <-exited:
		if !panicking.Load() {
			return code
		}
		recovered = <-panicked
	case recovered = <-panicked:
	}
	stop()
	output.Err(out, fmt.Sprintf("battencli: the pass panicked: %v; the trace log of the dobby's process holds its stack", recovered))
	return dobbyengine.PassExitPanicked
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
// It is the in-process pass's context carrying its gate once the pass has one, and the background otherwise,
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
// The run's seed must already agree with this invocation or be written,
// so a start refused before or at the seed registers nothing.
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
		c.inProcess.keepUnregister(func() {
			if err := runproc.Remove(dir, runID, record); err != nil {
				logger.Warn("battencli: could not remove the in-process batten record", "slug", runID, "error", err.Error())
			}
		})
	}
}

// RemoveEarlierPassRecords removes the in-process records in the run-process directory dir that name this process.
// The caller calls it before it starts any pass, so each such record is one an earlier image of the process left.
func RemoveEarlierPassRecords(dir string) error {
	owners, err := runproc.Owners(dir)
	if err != nil {
		return err
	}
	var failures []error
	for owner, records := range owners {
		for _, record := range records {
			if record.InProcess && record.PID == os.Getpid() {
				failures = append(failures, runproc.Remove(dir, owner, record))
			}
		}
	}
	return errors.Join(failures...)
}

// stopOnCancel ends the in-process pass's context once a cancel of its run begins.
// It watches until ctx ends or the function it returns is called.
func (c *battenCLI) stopOnCancel(ctx context.Context) (stopWatch func()) {
	done := make(chan struct{})
	gopanic.Go(ctx, func() {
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
	})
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
