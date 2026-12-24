// resumecontext.go renders the resume pointer for the provider's session-start hook and records that it did.

package orchengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// ResumeContext returns the one-line pointer to deliver to the session after a compaction,
// and records the delivery in the resume mark, with now and the pointer.
// In the resuming phase with a pending pointer it returns that pointer.
// In the compacting phase it returns the resume prompt, which names the cycle's note.
// Otherwise it returns the reload prompt, which names the role alone.
// When p.AwayPath is set, the returned text also says whether the operator is away or present at the time of the call;
// the mark holds the pointer without that sentence.
// Except when it returns a pending pointer, it also renders the role file,
// so the file the pointer names is current when the session reads it.
func ResumeContext(p Paths, stencilsDir string, now time.Time) (string, error) {
	st, found, err := state.ReadJSON[State](p.StatePath, p.StateLockPath)
	if err != nil {
		return "", fmt.Errorf("orch: load state: %w", err)
	}
	if !found {
		return "", fmt.Errorf("orch: no orch state at %s; start the orch session first", p.StatePath)
	}
	text := st.PendingResume
	if st.Phase != PhaseResuming || text == "" {
		if err := RenderRoleFile(p); err != nil {
			return "", err
		}
		if st.Phase == PhaseCompacting {
			text, err = RenderResumePrompt(stencilsDir, p.RolePath, st.LastHandoff)
		} else {
			text, err = RenderReloadPrompt(stencilsDir, p.RolePath)
		}
		if err != nil {
			return "", err
		}
	}
	if err := WriteResumeMark(p, ResumeMark{At: now, Text: text}); err != nil {
		return "", err
	}
	return WithPresence(p, text), nil
}
