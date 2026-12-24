// weaver.go holds the lazy Weaver producer and the batchifier resolution with its Stuck reason.

package loomshed

import (
	"context"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// weaverProducer is the lazy Weaver producer:
// each Call takes the run state and the batchifier weaver.yaml names as they are at that time.
type weaverProducer struct {
	name  string
	dirs  configengine.Dirs
	run   shedadapters.WeaverRunner
	deps  weaverengine.RunDeps
	state weaverengine.StateDeps
}

var _ shedengine.ShedProducer = (*weaverProducer)(nil)

// NewWeaverProducer returns a producer identified as name that runs Weaver through run with deps.
// On every Call it takes the run state over state,
// and the batchifier of the profile deps.Config names, resolved from dirs;
// the caller leaves deps.Batcher nil.
func NewWeaverProducer(name string, dirs configengine.Dirs, run shedadapters.WeaverRunner, deps weaverengine.RunDeps, state weaverengine.StateDeps) shedengine.ShedProducer {
	return &weaverProducer{name: name, dirs: dirs, run: run, deps: deps, state: state}
}

// Call implements shedengine.ShedProducer.
// An unreadable state file and a batcher.yaml fault each give Stuck with their way forward, not an error,
// and spawn nothing.
func (w *weaverProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, w.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	if _, err := weaverengine.RunState(w.state); err != nil {
		if cerr := cancelErr(ctx, w.name); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return shedengine.Stuck, shedengine.OutputPointer{Reason: err.Error()}, nil
	}

	resolved, stuckReason, err := resolveBatchifier(ctx, w.name, w.dirs, w.deps.Config.BatchProfile, weaverengine.BatchProfileKeyName())
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if stuckReason != "" {
		return shedengine.Stuck, shedengine.OutputPointer{Reason: stuckReason}, nil
	}

	deps := w.deps
	deps.Batcher = resolved
	return shedadapters.NewWeaverProducer(w.name, w.run, deps).Call(ctx)
}

// batchifierReasonPrefix opens the Stuck reason of a batchifier that did not resolve; the error text follows.
const batchifierReasonPrefix = "batchifier did not resolve: "

// batchifierWayForward closes the Stuck reason with the next step for the operator.
// The fault sits in the configured profile choice or in batcher.yaml, so the step names both.
func batchifierWayForward(chooser string) string {
	return "; way forward: fix " + chooser + " or the batcher.yaml profile it names, then re-step"
}

// resolveBatchifier returns the batchifier that profile names under dirs, for the row named name.
// chooser is the full name of the config key that named profile.
// A batchifier that does not resolve gives a non-empty stuckReason, never its error,
// so the run blocks for a human, who resumes it after fixing the config;
// returning that error would instead fail and abort the run.
// The only returned error is a cancellation, which replaces the verdict.
func resolveBatchifier(ctx context.Context, name string, dirs configengine.Dirs, profile, chooser string) (batcher.Batcher, string, error) {
	resolved, err := batcher.Named(dirs, profile, chooser)
	if err == nil {
		return resolved, "", nil
	}
	if cerr := cancelErr(ctx, name); cerr != nil {
		return nil, "", cerr
	}
	// The fault reaches the row only when the config changed after an earlier check passed,
	// and an operator would not guess that without being told, so the cause is surfaced rather than discarded.
	logger.Warn("loomshed: batchifier did not resolve", "producer", name, "anchorPath", dirs.Anchor, "profile", profile, "cause", err)
	return nil, batchifierReasonPrefix + err.Error() + batchifierWayForward(chooser), nil
}
