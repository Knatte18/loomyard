// resumelaunch.go holds the launch step of Resume: the relaunch of each strand the resume plans to bring back.

package reedengine

import "fmt"

// launchPlannedStrandsLocked relaunches each strand of st named in toLaunch, in table order.
// It answers how many it launched.
// Each launch is saved, so the new pane is tracked at once.
func (e *Engine) launchPlannedStrandsLocked(st *ReedState, toLaunch []Strand) (int, error) {
	launch := make(map[string]bool, len(toLaunch))
	for _, s := range toLaunch {
		launch[s.GUID] = true
	}
	if len(toLaunch) > 0 && e.replayCheck != nil {
		if err := e.replayCheck(); err != nil {
			return 0, err
		}
	}
	launched := 0
	for i := range st.Strands {
		strand := &st.Strands[i]
		if !launch[strand.GUID] {
			continue
		}
		if err := e.launchStrandLocked(st, strand, e.revivalCmd(*strand)); err != nil {
			return launched, fmt.Errorf("resume strand %s: %w", strand.GUID, err)
		}
		// Persist after each launch, before the apply below, so the pane is tracked at once.
		// If a later launch or apply fails, the pane is already recorded:
		// the next resume then neither reaps it as untracked nor launches it twice.
		if err := SaveState(e.stateDir(), st); err != nil {
			return launched, fmt.Errorf("persist strand: %w", err)
		}
		// Consecutive splits without a re-apply halve the same target pane until tmux silently refuses to split it;
		// a re-apply re-stretches the bottom or active pane,
		// so the next launch splits the tallest pane the policy just sized.
		if _, err := e.reconcileApplyPersistLocked(st); err != nil {
			return launched, err
		}
		launched++
	}
	return launched, nil
}
