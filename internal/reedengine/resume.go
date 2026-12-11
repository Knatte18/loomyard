// resume.go implements the engine op Resume,
// and the pure planning helpers that decide which strands it relaunches, drops and holds.
// Resume is the only replayer; it skips anchor:hidden strands, which are pending their first surface rather than dead.

package reedengine

import (
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
)

// ResumeResult reports the outcome of Resume.
type ResumeResult struct {
	Session string
	Resumed int
	// Dropped counts the finished strands Resume removed from state instead of relaunching.
	Dropped int
	// Held names the strands Resume left down instead of relaunching:
	// those a pause covering this pair holds, and those a caller ended on purpose (Strand.Held).
	Held []string
}

// planResumeLaunches splits the non-live strands into those to relaunch and those to drop.
// A non-live strand is dropped, hidden or not, when its DoneWhen list is non-empty and every path in it exists:
// its work finished, and a relaunch would redo it.
// Every other non-live, non-hidden strand is relaunched;
// a hidden strand that is not dropped is neither.
// A live strand is in neither list.
// A non-live strand a caller ended on purpose (Strand.Held) is returned in held.
// It is never dropped or relaunched, whatever its done-when list.
// When paused, every strand that would be relaunched is returned in held instead, so a pause leaves it down.
func planResumeLaunches(strands []Strand, liveIDs map[string]bool, exists func(path string) bool, paused bool) (launch, drop, held []Strand) {
	for _, s := range strands {
		live := s.PaneID != "" && liveIDs[s.PaneID]
		if live {
			continue
		}
		if s.Held {
			held = append(held, s)
			continue
		}
		if len(s.DoneWhen) > 0 && allPathsExist(s.DoneWhen, exists) {
			drop = append(drop, s)
			continue
		}
		if s.Display.Anchor == render.AnchorHidden {
			continue
		}
		if paused {
			held = append(held, s)
			continue
		}
		launch = append(launch, s)
	}
	return launch, drop, held
}

// pairPaused reports whether a live pause entry covers this engine's pair.
// The prime (empty NameSlug) and a standalone geometry (empty PauseRecordPath) are never covered.
// An unreadable pause record holds nothing.
func (e *Engine) pairPaused() bool {
	if e.geom.PauseRecordPath == "" || e.geom.NameSlug == "" {
		return false
	}
	record, err := pauserecord.Read(e.geom.PauseRecordPath)
	if err != nil {
		logger.Warn("reed: resuming despite an unreadable pause record", "path", e.geom.PauseRecordPath, "cause", err)
		return false
	}
	_, covered := record.Covering(e.geom.NameSlug)
	return covered
}

// dropStrands removes drop's strands from st, logs one Info line per strand, and returns how many it removed.
func dropStrands(st *ReedState, drop []Strand) int {
	dropping := make(map[string]bool, len(drop))
	for _, s := range drop {
		dropping[s.GUID] = true
		logger.Info("reed: resume dropped a finished strand", "name", s.Name, "guid", s.GUID)
	}
	kept := st.Strands[:0]
	for _, s := range st.Strands {
		if !dropping[s.GUID] {
			kept = append(kept, s)
		}
	}
	st.Strands = kept
	pruneWindowGroups(st)
	return len(drop)
}

// allPathsExist reports whether exists holds for every path.
func allPathsExist(paths []string, exists func(path string) bool) bool {
	for _, path := range paths {
		if !exists(path) {
			return false
		}
	}
	return true
}

// pathExists reports whether a file or directory is at path.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Resume boots the server and session if they are absent, then reconciles stale bindings.
// It drops the non-live strands whose done-when paths all exist and relaunches the other non-live strands.
// It re-applies the layout.
// A strand whose required pane scope does not start is refused alone and logged at Warn, and the others still launch.
// Resume then answers the refusals joined as its error, beside the result of the strands it did launch.
func (e *Engine) Resume() (ResumeResult, error) {
	var result ResumeResult
	err := e.withRevivalFirst(e.withBootOpLock, func() error {
		dropped := 0
		booted, stripped, err := e.ensureServerAndSessionLocked()
		if err != nil {
			return err
		}

		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}

		// On a server rebirth the reborn session reuses pane ids, so a stale
		// binding would look live to reconcile below and wrongly skip relaunch.
		// Clear every binding first so all non-hidden strands are rebuilt.
		// Clear the Selvage binding too, for the same reason.
		// A reused pane id would otherwise pass for the still-live Selvage pane.
		// Selvage is not a strand binding, so the strand clear does not reach it.
		// ensureSelvagePaneLocked then rebuilds it before any strand replay runs.
		if booted {
			e.clearAllPaneBindingsLocked(st)
			st.StrippedEnv = stripped
			clearSelvagePaneBinding(st)
		}

		if err := e.ensureSelvagePaneLocked(st); err != nil {
			return err
		}
		e.markResolvedStrandWindowLocked(st)

		live, windows, err := e.listReconcilePanesLocked(st)
		if err != nil {
			return fmt.Errorf("list panes: %w", err)
		}
		killed, err := e.reconcileLocked(st, live, windows)
		if err != nil {
			return fmt.Errorf("reconcile: %w", err)
		}
		if len(killed) > 0 {
			live, windows, err = e.listStrandAndWindowPanes(st)
			if err != nil {
				return fmt.Errorf("list panes after reconcile: %w", err)
			}
		}
		// Liveness is read from engineAliveIDSet.
		// A strand bound to a dead-but-present pane, such as the kept sole dead pane, is not live.
		// So is one bound to a shell-only pane past the launch grace; both must be relaunched.
		// The present set includes the own-window panes, so a live one is never relaunched beside itself.
		toLaunch, toDrop, toHold := planResumeLaunches(st.Strands, e.engineAliveIDSet(presentPanes(st.Strands, live, windows)), pathExists, e.pairPaused())

		// A finished strand has no live pane,
		// so dropping it kills nothing.
		if len(toDrop) > 0 {
			dropped = dropStrands(st, toDrop)
			if err := SaveState(e.stateDir(), st); err != nil {
				return fmt.Errorf("persist dropped strands: %w", err)
			}
		}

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
				return fmt.Errorf("resume strand %s: %w", st.Strands[i].GUID, err)
			}
			// Persist after each launch, before the apply below, so the pane is tracked at once.
			// If a later launch or apply fails, the pane is already recorded:
			// the next resume then neither reaps it as untracked nor launches it twice.
			if err := SaveState(e.stateDir(), st); err != nil {
				return fmt.Errorf("persist strand: %w", err)
			}
			// Re-apply the layout after each launch.
			// Consecutive splits without a re-apply halve the same target pane until tmux silently refuses to split it;
			// a re-apply re-stretches the bottom or active pane,
			// so the next launch splits the tallest pane the policy just sized.
			if _, err := e.reconcileApplyPersistLocked(st); err != nil {
				return err
			}
			launched++
		}

		if _, err := e.reconcileApplyPersistLocked(st); err != nil {
			return err
		}

		var held []string
		for _, s := range toHold {
			held = append(held, s.Name)
		}
		result = ResumeResult{Session: e.SessionName(), Resumed: launched, Dropped: dropped, Held: held}
		return errors.Join(refused...)
	})
	return result, err
}
