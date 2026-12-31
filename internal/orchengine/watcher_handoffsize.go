// watcher_handoffsize.go holds the orch's handoff to a size.
// A cycle's first handoff over the limit is refused by mail, and the next one is taken whatever its size.

package orchengine

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// refuseOversizedHandoff reports whether the written handoff was refused for its size, by mail asking for a shorter one.
// It refuses at most one handoff per cycle; a later one over the limit is logged as a warning and not refused.
// A refusal needs a new turn end to pass the note gate, and starts the handoff timeout anew from the refusal's read.
func (w *Watcher) refuseOversizedHandoff(st *State, now time.Time) (bool, error) {
	size, err := handoffSize(st.PendingHandoff)
	if err != nil {
		return false, err
	}
	limit := w.cfg.HandoffLimit()
	if size <= limit {
		return false, nil
	}
	if st.HandoffRefused {
		logger.Warn("orch: the handoff is over the limit after a refusal and is taken as it is", "strandGUID", st.Strand, "path", st.PendingHandoff, "bytes", size, "limit", limit)
		return false, nil
	}
	body, err := RenderHandoffTooLarge(w.stencilsDir, st.PendingHandoff, w.paths.NoteTemplatePath, size, limit)
	if err != nil {
		return false, err
	}
	logger.Info("orch: handoff refused for its size", "strandGUID", st.Strand, "path", st.PendingHandoff, "bytes", size, "limit", limit)
	st.Refusal, st.HandoffRefused = RefusalSent, true
	// The answered request's id would give its old read time back while the refusal is still being sent.
	st.RequestID, st.RequestReadAt = 0, time.Time{}
	// A restarted watcher must not read the refused handoff's turn end again and pass the gate on it.
	st.PhaseEventsOffset = w.cursor
	if err := w.sendStep(st, true, CreelStep{}, body, now); err != nil {
		return false, err
	}
	w.newest, w.seen = nil, phaseEvents{}
	return true, nil
}

// handoffSize returns the size in bytes of the handoff file at path, zero when it does not exist.
func handoffSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("orch: stat handoff: %w", err)
	}
	return info.Size(), nil
}
