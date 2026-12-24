// weaver.go implements WeaverProducer, which runs Weaver as a shed producer.
// It also holds claimConflict, the plan-conflict claim a stuck run makes.

package shedadapters

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// weaverEngineLabel is the engine label that log lines and error text carry.
const weaverEngineLabel = "weaver"

// WeaverRunner is a function that runs Weaver.
type WeaverRunner func(weaverengine.RunDeps) (weaverengine.RunResult, error)

var _ WeaverRunner = weaverengine.Run

// weaverOutcomeDone and weaverOutcomeStuck copy weaverengine's unexported outcome literals and must match them.
const (
	weaverOutcomeDone  = "done"
	weaverOutcomeStuck = "stuck"
)

// WeaverProducer is a shed producer that runs Weaver once per Call.
// One Call runs every remaining batch of the plan and the plan-level verify.
type WeaverProducer struct {
	name string
	run  WeaverRunner
	deps weaverengine.RunDeps
}

var _ shedengine.ShedProducer = (*WeaverProducer)(nil)

// NewWeaverProducer returns a WeaverProducer named name that drives deps through run.
// A nil run defaults to Weaver's own run.
// An empty deps.ReentryStep becomes "re-step the <name> row".
// deps.RowName becomes name.
func NewWeaverProducer(name string, run WeaverRunner, deps weaverengine.RunDeps) *WeaverProducer {
	if run == nil {
		run = weaverengine.Run
	}
	if deps.ReentryStep == "" {
		deps.ReentryStep = fmt.Sprintf("re-step the %s row", name)
	}
	deps.RowName = name
	return &WeaverProducer{name: name, run: run, deps: deps}
}

// Call runs one iteration of the producer.
// A done result is Done, pointing at Weaver's summary, even when a cancellation arrived during the run.
// A done or stuck result carries the plan-level verify's spans as gate spans of the verify entry.
// A stuck result over a new plan conflict asks for a reroute to plan review, and over a repeated one does not.
// A busy run and a fault in Weaver's config or state map to Stuck with the error's text.
// A build skew, an error wrapping weaverengine.ErrBuildSkew, is returned as the call's error.
// A cancellation before the run, or one during a run that does not end done, returns the context error instead.
func (p *WeaverProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name, weaverEngineLabel); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	result, err := p.run(p.deps)
	if err != nil {
		if cerr := cancelErr(ctx, p.name, weaverEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		if errors.Is(err, weaverengine.ErrBuildSkew) {
			return "", shedengine.OutputPointer{}, err
		}
		return shedengine.Stuck, shedengine.OutputPointer{Reason: err.Error()}, nil
	}

	switch result.Outcome {
	case weaverOutcomeDone:
		return shedengine.Done, shedengine.OutputPointer{Path: summaryparser.Path(p.deps.Geom.RunDir), GateSpans: weaverVerifySpans(result)}, nil

	case weaverOutcomeStuck:
		if cerr := cancelErr(ctx, p.name, weaverEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		logger.Warn("shedadapters: weaver run is stuck", "producer", p.name, "engine", weaverEngineLabel, "stuckReason", result.StuckReason, "batchesDone", result.BatchesDone)
		ptr := claimConflict(p.name, weaverEngineLabel, result.StuckReason, runplan.ConflictDir(p.deps.Geom.AnchorRoot), shedengine.OutputPointer{GateSpans: weaverVerifySpans(result)})
		return shedengine.Stuck, ptr, nil

	default:
		if cerr := cancelErr(ctx, p.name, weaverEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): unrecognized weaver outcome %q", p.name, weaverEngineLabel, result.Outcome)
	}
}

// weaverVerifySpans returns the run's plan-level verify spans as the gate spans of one entry named for the verify.
// A run that ran no verify returns nil.
func weaverVerifySpans(result weaverengine.RunResult) []shedengine.GateSpan {
	return gateSpansOf(&shuttleengine.GateOutcome{Entries: []shuttleengine.GateEntryOutcome{{Name: weaverengine.VerifyGateName, Spans: result.VerifySpans}}})
}

// planConflictWayForward is the way-forward clause that ends the Stuck reason for a Weaver plan conflict.
// It names the steps that clear the conflict.
const planConflictWayForward = "the run's parent records the fix as a decision naming the conflicting pending cards by slug and number with \"lym loom decision add <slug> --by parent … --amends-plan\", then runs \"lym loom goto --to Plan-Burler-Review\" and \"lym loom resume\" in the task worktree; once the task's scope is closed no amendment enters the record and the settled plan takes no goto back to Plan-Burler-Review, so the parent files the fix as a board note for a new task with \"lym board upsert\" and kind note, then runs \"lym loom goto --to Plan-Write\" (\"--to Parts-Plan-Write\" for a split plan) and \"lym loom resume\", which writes the plan again from the record as it stands"

// claimConflict claims the plan-conflict record in conflictDir for a stuck row named name over engine.
// It returns ptr with its Reason set.
// A new conflict sets Reroute and asks plan review to clear it.
// A repeat of the last routed conflict names the hand edit that clears it.
// No record, or a claim that fails, keeps reason as it is.
// A failed claim is logged.
func claimConflict(name, engine, reason, conflictDir string, ptr shedengine.OutputPointer) shedengine.OutputPointer {
	ptr.Reason = reason
	route, err := runplan.ClaimConflictRoute(conflictDir)
	if err != nil {
		logger.Warn("shedadapters: plan-conflict record not claimed; the stuck outcome halts", "producer", name, "engine", engine, "error", err)
		return ptr
	}
	switch {
	case route.New:
		ptr.Reroute = true
		ptr.Reason = engine + " plan conflict, asking a reroute to plan review: " + reason + "; if plan review does not clear it: " + planConflictWayForward
	case route.Found:
		ptr.Reason = "the same " + engine + " plan conflict recurred after a reroute of it was asked for: " + reason + "; way forward: " + planConflictWayForward
	}
	return ptr
}
