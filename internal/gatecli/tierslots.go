// tierslots.go takes the local gate slots a tier run needs, runs it inside them and releases them.
// It also words the site label that the slots' holder and wait records carry.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
)

// siteLabelPrefix starts the site label of every holder and wait record this verb writes,
// so that a record names the command that holds or waits for a slot.
const siteLabelPrefix = "lym gate test"

// slotWait is when a tier's wait for its gate slots started, and when it ended with the tier free to run.
type slotWait struct {
	start, held time.Time
}

// heldSlots is a local lease a tier run already holds and the wait that took it.
type heldSlots struct {
	lease *gateslot.Lease
	wait  slotWait
}

// runWithSlots takes the slots of run's tier unless the call is unslotted, inherited or the run empty.
// A non-nil held gives the slots and the wait already taken in place of an acquire.
// It runs body inside them with the environment the slots give and the times the wait for them started and ended.
// It releases the slots and reports the tier's outcome.
// A wait that does not end with the slots held halts the call.
// A --copies call takes one lease of the copies' slots together and runs the copies the pool holds inside it.
// A vet-step or guard-step run of a copies call runs once, in the slots of its own tier.
// It refuses to run inside a slot an enclosing gate run holds, since it needs a lease of its own.
func (e *execution) runWithSlots(run tierRun, empty bool, held *heldSlots, body func(env []string, wait slotWait) tierResult) runEnd {
	startReported := e.startReported
	e.startReported = false
	if held != nil {
		defer releaseSlot(held.lease, e.request.root)
		return e.runInSlots(run, held.lease.InheritEnv(e.envOf(run)), held.wait, 0, startReported, body)
	}
	wait := slotWait{start: e.slotNow()}
	env := e.envOf(run)
	copying := e.request.copies > 0 && !empty && !run.vetStep && !run.guardStep
	if copying && e.inherited {
		return runEnd{code: output.Err(e.out, "gate test: --copies needs a lease of its own, and this call runs inside a slot an enclosing gate run holds; way forward: run the call outside a held gate slot, then re-run the same command"), halt: true}
	}
	copiesRun := 0
	if copying {
		copiesRun = e.request.copies
	}
	if e.pool != nil && !e.inherited && !empty {
		count := run.tier.Slots
		if copying {
			limits, err := e.pool.Limits()
			if err != nil {
				return runEnd{code: output.Err(e.out, fmt.Sprintf("gate test: cannot read the gate slot limits: %v; way forward: re-run the same command", err)), halt: true}
			}
			count, copiesRun = copyLease(e.request.copies, run.tier.Slots, limits.Slots)
		}
		lease, code := acquireSlot(e.ctx, e.out, e.pool, e.location, e.request, tierName(run.number), count, e.priority)
		if lease == nil {
			return runEnd{code: code, halt: true}
		}
		defer releaseSlot(lease, e.request.root)
		env = lease.InheritEnv(env)
	}
	wait.held = e.slotNow()
	if copying && copiesRun < e.request.copies {
		printLine(e.request.stderr, copiesClampLine(e.request.copies, copiesRun, tierName(run.number)))
	}
	return e.runInSlots(run, env, wait, copiesRun, startReported, body)
}

// runInSlots runs body for run inside slots already held, with env and the wait that took them, and reports the outcome.
// copiesRun is the number of copies the slots hold, 0 for a call without copies.
// startReported says the observer already heard the tier run start.
func (e *execution) runInSlots(run tierRun, env []string, wait slotWait, copiesRun int, startReported bool, body func(env []string, wait slotWait) tierResult) runEnd {
	e.request.copiesRun = copiesRun
	defer func() { e.request.copiesRun = 0 }()
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	if e.request.observer.Started != nil && !startReported {
		e.request.observer.Started(run.number)
	}
	// Space that was short only while the run waited for its slots says nothing of the run.
	if e.tempSpace != nil {
		e.tempSpace.takeLowest()
	}
	return e.report(run, body(env, wait), wait)
}

// acquireSlot takes count slots of pool for tier, waiting with priority.
// It keeps a wait record in the worktree's wait directory until the acquire returns.
// The wait has no cap of its own: it ends when the slots free or ctx is cancelled.
// It returns the held lease, or a nil lease and the exit code to return, 1 for any failure, a cancelled ctx included.
func acquireSlot(ctx context.Context, out io.Writer, pool *gateslot.Pool, location *lymcwd.Location, request testRequest, tier string, count int, priority gateslot.Priority) (*gateslot.Lease, int) {
	if request.phase != nil {
		request.phase(runPhase{State: phaseSlots, Tier: tier})
	}
	waitPath, err := gateslot.WriteWait(gateslot.WaitDir(location.AnchorPath()), gateslot.Wait{Site: tierSite(request, tier), PID: os.Getpid(), Started: time.Now()})
	if err != nil {
		logger.Warn("gate test: could not write the gate wait record", "cause", err)
	} else {
		defer os.Remove(waitPath)
	}

	lease, err := pool.AcquireSlots(ctx, tierHolder(location, request, tier, priority), count)
	switch gatecore.AcquireOutcome(err != nil, ctx.Err() != nil) {
	case gatecore.SlotHeld:
		return lease, 0
	case gatecore.SlotCancelled:
		return nil, 1
	default:
		return nil, output.Err(out, fmt.Sprintf("gate test: cannot acquire a gate slot: %v; way forward: re-run the same command", err))
	}
}

// tierSite returns the site label that a wait for tier's slots and its holder record name.
func tierSite(request testRequest, tier string) string {
	site := strings.TrimSpace(siteLabelPrefix + " " + tier + " " + renderTargetList(request.targets, " ", "targets"))
	return strings.TrimSpace(site + " " + request.siteNote)
}

// tierHolder returns the holder record of a tier run of request that waits with priority.
func tierHolder(location *lymcwd.Location, request testRequest, tier string, priority gateslot.Priority) gateslot.Holder {
	return gateslot.Holder{
		Worktree: location.WorktreePath(), Site: tierSite(request, tier), Tier: tier, GateKey: request.gate,
		Marker: runMarkerEntry(os.Getpid()), Priority: priority,
	}
}

// releaseSlot releases lease.
// A failure is only logged, naming dir.
func releaseSlot(lease *gateslot.Lease, dir string) {
	if err := lease.Release(); err != nil {
		logger.Warn("gate test: could not release the gate slot", "dir", dir, "cause", err)
	}
}
