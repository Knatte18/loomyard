// premerge.go implements the pre-merge step the landing producers run ahead of their clean-tree check:
// it clears the merge-in the row itself left parked, so the merge that follows starts afresh.

package landingshed

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
)

// preMerge holds the three functions the pre-merge step uses to probe and change the pair's merge state.
// A nil mergeState skips the whole step, so a producer built by a struct literal runs no probe.
type preMerge struct {
	mergeState          func() (fabriclayout.MidMergeState, error)
	abortMerge          func() error
	stopConflictSession func() (string, error)
}

func newPreMerge(deps Deps) preMerge {
	return preMerge{
		mergeState:          deps.MergeState,
		abortMerge:          deps.AbortMerge,
		stopConflictSession: deps.StopConflictSession,
	}
}

// clear probes the pair's merge state and discards the row's own parked merge-in, if any.
//
// It returns a Stuck reason when the state cannot be cleared.
// It returns an error when the probe or the strand table cannot be read.
// It returns ("", nil) when the pair is free for a fresh merge-in.
// A parked merge-in of parentBranch is stopped over:
// every live conflict session of the run is stopped first, then the merge is aborted.
// A failed stop leaves the merge untouched.
// Any other parked merge, and git merge state fabric did not start, is never stopped over or touched.
func (m preMerge) clear(producer, parentBranch string) (string, error) {
	facts := landingcore.PreMergeFacts{
		ProbeWired:   m.mergeState != nil,
		StopWired:    m.stopConflictSession != nil,
		AbortWired:   m.abortMerge != nil,
		ParentBranch: parentBranch,
		MergeInVerb:  fabriclayout.MergeVerbMergeIn,
	}
	var state fabriclayout.MidMergeState
	var probeErr error
	for {
		step := landingcore.NextPreMergeStep(facts)
		switch step {
		case landingcore.PreMergeReadState:
			state, probeErr = m.mergeState()
			facts.ProbeFailed = probeErr != nil
			facts.NoMerge = state.Kind == fabriclayout.MidMergeNone
			facts.Parked = state.Kind == fabriclayout.MidMergeParked
			facts.Verb, facts.Source = state.Verb, state.Source
		case landingcore.PreMergeStopSession:
			facts.StopGUID, facts.StopError = m.stopConflictSession()
		case landingcore.PreMergeAbort:
			facts.AbortError = m.abortMerge()
		case landingcore.PreMergeFree:
			return "", nil
		case landingcore.PreMergeCleared:
			logger.Info("landingshed: aborted the parked merge-in before merging afresh", "producer", producer, "source", state.Source, "source_sha", state.SourceSHA, "start_sha", state.StartSHA)
			return "", nil
		case landingcore.PreMergeFailProbe:
			return "", fmt.Errorf("landingshed: %s: probe merge state: %w", producer, probeErr)
		case landingcore.PreMergeFailStop:
			return "", fmt.Errorf("landingshed: %s: stop the conflict session: %w", producer, facts.StopError)
		default:
			return landingcore.PreMergeRefusal(step, facts), nil
		}
		facts.Last = step
	}
}
