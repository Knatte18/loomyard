// resumelaunch.go holds the launch step of Resume: the relaunch of each strand the resume plans to bring back.

package reedengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// launchPlannedStrandsLocked relaunches each strand of st named in toLaunch, in table order.
// It answers how many it launched, and the refusal of each strand whose required pane scope did not start.
// Such a strand is logged at Warn and skipped, and the others still launch.
// Each launch is saved before the layout is applied again, so the new pane is tracked at once.
func (e *Engine) launchPlannedStrandsLocked(st *ReedState, toLaunch []Strand) (int, []error, error) {
	launch := make(map[string]bool, len(toLaunch))
	for _, s := range toLaunch {
		launch[s.GUID] = true
	}
	launched := 0
	var refused []error
	for i := range st.Strands {
		if !launch[st.Strands[i].GUID] {
			continue
		}
		if err := e.launchRevivedLocked(st, &st.Strands[i]); err != nil {
			// A scope that does not start usually fails for the whole host.
			// The strands that do not require one still launch, so a refusal holds back that strand alone.
			if errors.Is(err, ErrPaneScopeRequired) {
				logger.Warn("reed: resume refused a strand whose required pane scope did not start", "guid", st.Strands[i].GUID, "name", st.Strands[i].Name, "err", err)
				refused = append(refused, fmt.Errorf("resume strand %s: %w", st.Strands[i].GUID, err))
				continue
			}
			return launched, refused, fmt.Errorf("resume strand %s: %w", st.Strands[i].GUID, err)
		}
		// Persist after each launch, before the apply below, so the pane is tracked at once.
		// If a later launch or apply fails, the pane is already recorded:
		// the next resume then neither reaps it as untracked nor launches it twice.
		if err := SaveState(e.stateDir(), st); err != nil {
			return launched, refused, fmt.Errorf("persist strand: %w", err)
		}
		// Re-apply the layout after each launch.
		// Consecutive splits without a re-apply halve the same target pane until tmux silently refuses to split it;
		// a re-apply re-stretches the bottom or active pane,
		// so the next launch splits the tallest pane the policy just sized.
		if _, err := e.reconcileApplyPersistLocked(st); err != nil {
			return launched, refused, err
		}
		launched++
	}
	return launched, refused, nil
}
