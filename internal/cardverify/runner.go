// runner.go runs a card's `**Verify:**` line through the platform shell.

package cardverify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// DefaultTimeout bounds a slot-held line when no timeout is set.
const DefaultTimeout = 10 * time.Minute

// slotSite labels the slot holder and the wait record of a slot-held line.
const slotSite = "card verify"

// gateCallPrefix holds the words every `lym gate test` call starts with.
var gateCallPrefix = []string{"lym", "gate", "test"}

// waitFlag is the gate flag that lets a `lym gate test` line block for its slots itself, outside any timeout.
const waitFlag = "--wait"

// controlOperators are the shell constructs that make a line more than one `lym gate test` call.
var controlOperators = []string{";", "&", "|", "\n", "`", "$(", "<", ">"}

// errBoundPassed is the cancel cause of a line's context once the line's own bound has passed.
var errBoundPassed = errors.New("cardverify: the line's bound passed")

// Runner runs a card's `**Verify:**` lines in a worktree.
type Runner struct {
	// Worktree is the directory every line runs in.
	Worktree string
	// Slots is the gate-slot pool a slot-held line takes one slot from;
	// nil runs every line unslotted with the parent's environment.
	Slots *gateslot.Pool
	// WaitDir is the directory a slot-held line writes its wait record into while it waits; empty writes none.
	WaitDir string
	// Timeout bounds a slot-held line from the moment its slot is held; zero means DefaultTimeout.
	Timeout time.Duration
	// Phase, when set, is called with true right before a slot-held line acquires its slot.
	// It is called with false right before any line runs, so a caller can tell the slot wait from the run.
	Phase func(slotWait bool)
	// Tied, when set, makes a line run tied to the calling process.
	// It is called with the line's process tree once the line runs, so a caller can record the tree.
	Tied func(proc.TreeRecord)
	// Tent is where a line runs that does more than call `lym gate`; nil runs every line outside a tent.
	// Such a line finds no `lym` in it.
	Tent *tentrun.Tent
}

// RunLine runs one `**Verify:**` line in the worktree, writing its output to out.
// It returns how the line failed, or the empty string when it passed.
// Cancelling ctx during the slot wait fails the line; during the run it ends the line's process group.
// A `lym gate test` call that holds `--wait` takes its own slots and runs unslotted and outside the timeout,
// since the gate's own pre-tier ceiling and tier timeouts bound it.
// Any other line, a gate call without `--wait` included, runs under the timeout.
// With a pool, such a line takes one slot of it and waits for it without a cap,
// its timeout counts from the moment the slot is held,
// and a gate call inside it inherits the slot instead of taking a second.
// No line sees the prebuilt-lym variable, because a line's own go test builds lym once per test binary.
// No line sees the strand-name variable,
// so a gate call inside a line runs in-process and never takes the capped form of a strand.
// No line's PATH holds an entry an agent session put there for itself.
// A line of nothing but `lym gate` calls that make their own tents runs outside the runner's tent.
// Any other line runs in it.
func (r Runner) RunLine(ctx context.Context, line string, out io.Writer) string {
	line = strings.TrimSpace(line)
	if verifyrun.HoldsOnlyGateCalls(line) {
		r.Tent = nil
	}
	inherited := shuttleengines.WithoutSessionPath(r.Tent.Environ())
	env := slices.DeleteFunc(gateslot.StripPrebuilt(inherited), func(entry string) bool { return strings.HasPrefix(entry, agentname.StrandNameEnv+"=") })
	if IsGateCall(line) {
		r.phase(false)
		return r.execute(ctx, line, env, out, 0)
	}
	if r.Slots == nil {
		r.phase(false)
		return r.execute(ctx, line, env, out, r.timeout())
	}
	r.phase(true)
	lease, err := r.acquire(ctx)
	if err != nil {
		return fmt.Sprintf("could not acquire a gate slot: %v", err)
	}
	defer func() {
		if err := lease.Release(); err != nil {
			logger.Warn("cardverify: release gate slot", "site", slotSite, "cause", err)
		}
	}()
	limits, err := r.Slots.Limits()
	if err != nil {
		return fmt.Sprintf("could not acquire a gate slot: read gate limits: %v", err)
	}
	r.phase(false)
	env = gateslot.HolderEnv(env, lease, limits.Tier0Parallel)
	return r.execute(ctx, line, env, out, r.timeout())
}

// phase tells Phase, when set, whether the line's slot wait or its run comes next.
func (r Runner) phase(slotWait bool) {
	if r.Phase != nil {
		r.Phase(slotWait)
	}
}

// IsGateCall reports whether line is exactly one `lym gate test` call
// that holds `--wait` before any `--` and no shell control operator.
// Such a line blocks for its slots itself, so it needs no slot or timeout from its caller.
func IsGateCall(line string) bool {
	for _, operator := range controlOperators {
		if strings.Contains(line, operator) {
			return false
		}
	}
	words := strings.Fields(line)
	if len(words) < len(gateCallPrefix) {
		return false
	}
	for i, word := range gateCallPrefix {
		if words[i] != word {
			return false
		}
	}
	for _, word := range words[len(gateCallPrefix):] {
		switch word {
		case "--":
			return false
		case waitFlag:
			return true
		}
	}
	return false
}

// timeout returns Timeout, or DefaultTimeout when Timeout is zero or negative.
func (r Runner) timeout() time.Duration {
	if r.Timeout <= 0 {
		return DefaultTimeout
	}
	return r.Timeout
}

// execute runs line under env and returns how it failed, empty when it passed; a zero bound runs without one.
func (r Runner) execute(ctx context.Context, line string, env []string, out io.Writer, bound time.Duration) string {
	runCtx := ctx
	if bound > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeoutCause(ctx, bound, errBoundPassed)
		defer cancel()
	}
	var code int
	var err error
	if r.Tied != nil {
		code, err = verifyrun.RunTiedIn(runCtx, r.Tent, line, r.Worktree, env, out, r.Tied)
	} else {
		code, err = verifyrun.RunIn(runCtx, r.Tent, line, r.Worktree, env, out)
	}
	switch {
	case tentrun.IsRefusal(err):
		return fmt.Sprintf("did not run, which is a fault of the machine and not of the code: %v", err)
	case errors.Is(err, context.DeadlineExceeded) && errors.Is(context.Cause(runCtx), errBoundPassed):
		return fmt.Sprintf("timed out after %s", bound)
	case errors.Is(err, context.DeadlineExceeded):
		return "stopped at the caller's deadline"
	case err != nil:
		return fmt.Sprintf("failed to start: %v", err)
	case code != 0:
		return fmt.Sprintf("exited %d", code)
	}
	return ""
}

// acquire takes one slot, keeping a wait record in the wait directory until the acquire returns.
// A failure to write the record is only logged, since the record is for display only.
func (r Runner) acquire(ctx context.Context) (*gateslot.Lease, error) {
	if r.WaitDir != "" {
		waitPath, err := gateslot.WriteWait(r.WaitDir, gateslot.Wait{Site: slotSite, PID: os.Getpid(), Started: time.Now()})
		if err != nil {
			logger.Warn("cardverify: write gate wait record", "site", slotSite, "cause", err)
		} else {
			defer os.Remove(waitPath)
		}
	}
	return r.Slots.Acquire(ctx, gateslot.Holder{Worktree: r.Worktree, Site: slotSite})
}
