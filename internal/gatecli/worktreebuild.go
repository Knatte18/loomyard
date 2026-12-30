// worktreebuild.go runs one build step of a hub once in a worktree, outside every tier run, and reports how it ended.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// worktreeBuild is one run of a hub's build step in a worktree, outside every tier run.
type worktreeBuild struct {
	// location is the worktree's place in its hub, whose gate slots the build holds.
	location *lymcwd.Location
	// root is the worktree root the build's dir resolves against.
	root string
	// cfg is the gate config whose limits bound the gate slots.
	cfg gateslot.Config
	// step is the declared build step to run.
	step gateslot.BuildStep
	// hubEnv holds the hub's environment variables, which the build gets.
	hubEnv envconfig.Config
	// tent is where the build runs; nil runs it outside a tent.
	tent *tentrun.Tent
	// site labels the build in the log, in its gate slot and in its wait record.
	site string
	// gate is the gate key whose priority the slot is taken with, empty for none.
	gate string
	// timeoutUnit is the length of one minute of the step's timeout_min.
	timeoutUnit time.Duration
	// pipeWaitDelay and niceness are those of a tier's shell.
	pipeWaitDelay time.Duration
	niceness      int
}

// worktreeBuildEnd is how one worktreeBuild run ended.
type worktreeBuildEnd struct {
	// dir is the directory the build ran in, and timeout its bound.
	dir     string
	timeout time.Duration
	// slotErr is why no gate slot was held, in which case the build did not run.
	slotErr error
	// runErr is the error of the build's shell, and started whether that shell ran.
	// It is a tentrun.Refusal when no tent started, and the build then never ran.
	runErr  error
	started bool
	// exit is the shell's exit code, and timedOut whether the build ran past its bound.
	exit     int
	timedOut bool
}

// run runs the build step in its dir under the worktree root, with its output to out, and returns how it ended.
// The build holds one gate slot, or runs inside the slot an enclosing gate run holds.
// It runs with the gate's child environment and the build's own variables.
// The build is bounded by its own timeout_min counted from the slot hold.
// It writes no run record.
func (b worktreeBuild) run(ctx context.Context, out io.Writer) worktreeBuildEnd {
	step := b.step
	end := worktreeBuildEnd{dir: resolveRunDir(b.root, step.Dir), timeout: time.Duration(step.TimeoutMin) * b.timeoutUnit}
	lease, tier0Parallel, err := b.holdSlot(ctx)
	if err != nil {
		end.slotErr = err
		return end
	}
	if lease != nil {
		defer releaseSlot(lease, end.dir)
	}

	buildCtx, cancel := withTimeoutMin(ctx, end.timeout, elapsedSinceNow(), time.After)
	defer cancel()
	buildEnv := gateslot.HolderEnv(slices.Concat(gateEnv(b.tent.Environ(), b.hubEnv), renderBuildEnv(step)), lease, tier0Parallel)
	cmd := gaterun.NewShellChild(buildCtx, step.Command)
	cmd.Dir = end.dir
	cmd.Env = buildEnv
	cmd.Stdout = out
	cmd.Stderr = out
	logger.Info("gate: spawning the build in the worktree", "site", b.site, "dir", end.dir, "command", step.Command)
	stay, err := b.tent.Enter(buildCtx, cmd)
	if err == nil {
		_, _, err = gaterun.RunTiedChild(cmd, b.pipeWaitDelay, b.niceness, 0, nil)
		err = stay.End(err)
	}
	end.runErr = err
	end.started = cmd.Process != nil
	end.exit = exitCodeOf(end.runErr)
	logger.Info("gate: the build in the worktree ended", "site", b.site, "exit", end.exit, "error", end.runErr)
	end.timedOut = gatecore.TimedOut(gatecore.TimeoutFacts{
		CallCancelled: ctx.Err() != nil, CauseIsTimeout: errors.Is(context.Cause(buildCtx), errTimeoutMinPassed), Exit: end.exit,
	})
	return end
}

// holdSlot takes one gate slot for the build, waiting until one frees or ctx is cancelled.
// It keeps a wait record until the acquire returns.
// The lease is nil, with no wait, inside the slot an enclosing gate run holds.
// It also returns the pool's Tier0Parallel limit, the `-p` value for the build's Go flags.
func (b worktreeBuild) holdSlot(ctx context.Context) (*gateslot.Lease, int, error) {
	pool := hubgeom.GateSlots(b.location)
	pool.KeepLimits(b.cfg.Limits())
	limits, err := pool.Limits()
	if err != nil {
		logger.Warn("gate: the gate limits did not read, so the build keeps those of the call's start", "site", b.site, "cause", err)
		limits = b.cfg.Limits()
	}
	if inherited := os.Getenv(gateslot.InheritEnv); inherited != "" && pool.Inherited(inherited) {
		return nil, limits.Tier0Parallel, nil
	}
	waitPath, err := gateslot.WriteWait(gateslot.WaitDir(b.location.AnchorPath()), gateslot.Wait{Site: b.site, PID: os.Getpid(), Started: time.Now()})
	if err != nil {
		logger.Warn("gate: could not write the gate wait record", "site", b.site, "cause", err)
	} else {
		defer os.Remove(waitPath)
	}
	lease, err := pool.Acquire(ctx, gateslot.Holder{
		Worktree: b.root, Site: b.site,
		Priority: gateslot.SlotPriority(b.gate, holdsParentLock(b.location, originSlug(b.location))),
	})
	return lease, limits.Tier0Parallel, err
}

// BuildWorktree runs step once in location's worktree, on this machine and with no test run.
// A nil error means the build passed: the worktree, uncommitted edits included, still builds.
// cfg is the gate config of location's hub, and step a build step it declares.
// A step that sets no dir runs in the worktree's anchor.
// site labels the build in the log and in the gate slot it holds.
// The build's output goes to out.
func BuildWorktree(ctx context.Context, location *lymcwd.Location, cfg gateslot.Config, step gateslot.BuildStep, site string, out io.Writer) error {
	if step.Dir == "" {
		step.Dir = location.AnchorRel
	}
	root := location.WorktreePath()
	hubEnv, err := envconfig.LoadConfig(configDirs(location, true))
	if err != nil {
		return fmt.Errorf("read the env config: %w", err)
	}
	tent, err := hubgeom.GateTent(location)
	if err != nil {
		return fmt.Errorf("read whether the build runs in a tent: %w", err)
	}
	end := worktreeBuild{
		location: location, root: root, cfg: cfg, step: step, hubEnv: hubEnv, tent: tent,
		site: site, timeoutUnit: time.Minute, pipeWaitDelay: defaultPipeWaitDelay,
	}.run(ctx, out)
	buildKeyName := step.KeyName()
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("%s was cancelled: %w", buildKeyName, ctx.Err())
	case end.slotErr != nil:
		return fmt.Errorf("hold a gate slot for %s: %w", buildKeyName, end.slotErr)
	case tentrun.IsRefusal(end.runErr):
		return fmt.Errorf("%s did not run: %w", buildKeyName, end.runErr)
	case !end.started:
		return fmt.Errorf("start %s in %s: %w", buildKeyName, end.dir, end.runErr)
	case end.timedOut:
		return fmt.Errorf("%s ran past its timeout of %s", buildKeyName, end.timeout)
	case end.exit != 0:
		return fmt.Errorf("%s exited %d", buildKeyName, end.exit)
	}
	return nil
}
