// childspawnerror.go reads a failed child bootstrap's output:
// it folds the output into the spawn error and marks that error with the refusal kind the output carries.

package battencli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// maxChildOutputInError caps the child output folded into a spawn error.
// It keeps a misbehaving child from pushing an unbounded string into a status file committed onto prime's own pair.
const maxChildOutputInError = 2000

// childSpawnError returns runErr with a failed child bootstrap's own output added,
// so the returned error carries the child's diagnosis rather than only its exit status.
// It returns nil for a nil runErr and runErr unchanged when the child said nothing.
// Long output is truncated with an explicit marker.
// The returned error also wraps the error that matches the refusal the output carries:
// battenshed.ErrChildNotParked for not-parked, battenshed.ErrChildDriverBusy for busy-pane,
// battenshed.ErrChildDriverStarting for late-driver, battenshed.ErrChildParked for park,
// battenshed.ErrChildRunBusy for a held run lock,
// and a *battenshed.ChildOwnedElsewhereError, naming the owner the refusal carries, for owned-elsewhere.
// For the pause refusal it is instead marked shedengine.RefusalPause, as a stop the covering pause caused.
func childSpawnError(runErr error, childOutput string) error {
	if runErr == nil {
		return nil
	}
	trimmed := strings.TrimSpace(childOutput)
	if trimmed == "" {
		return runErr
	}
	kind := childRefusalKind(trimmed)
	if len(trimmed) > maxChildOutputInError {
		// The cut can split a rune, and the partial rune it leaves is dropped so it adds no invalid UTF-8.
		trimmed = strings.ToValidUTF8(trimmed[:maxChildOutputInError], "") + " ... (truncated)"
	}
	switch kind {
	case shedrun.StartNotParkedKind:
		return fmt.Errorf("%w: %w: %s", battenshed.ErrChildNotParked, runErr, trimmed)
	case shedrun.StartDriverBusyKind:
		return fmt.Errorf("%w: %w: %s", battenshed.ErrChildDriverBusy, runErr, trimmed)
	case shedrun.StartDriverStartingKind:
		return fmt.Errorf("%w: %w: %s", battenshed.ErrChildDriverStarting, runErr, trimmed)
	case shedrun.StartParkedKind:
		return fmt.Errorf("%w: %w: %s", battenshed.ErrChildParked, runErr, trimmed)
	case shedengine.ShedBusyKind:
		return fmt.Errorf("%w: %w: %s", battenshed.ErrChildRunBusy, runErr, trimmed)
	case shedrun.StartOwnedElsewhereKind:
		return fmt.Errorf("%w: %w: %s", &battenshed.ChildOwnedElsewhereError{Owner: childRefusalOwner(childOutput)}, runErr, trimmed)
	case shedrun.StartPausedKind:
		return shedengine.MarkRefusal(shedengine.RefusalPause, fmt.Errorf("%w: %s", runErr, trimmed))
	}
	return fmt.Errorf("%w: %s", runErr, trimmed)
}

// childRefusalOwner returns the "owner" of the first refusal envelope in a child bootstrap's output that carries one.
// It returns "" when no line does.
// The output may mix the child's stdout and stderr.
func childRefusalOwner(childOutput string) string {
	for line := range strings.Lines(childOutput) {
		var envelope struct {
			OK    bool   `json:"ok"`
			Owner string `json:"owner"`
		}
		if json.Unmarshal([]byte(line), &envelope) != nil {
			continue
		}
		if !envelope.OK && envelope.Owner != "" {
			return envelope.Owner
		}
	}
	return ""
}

// childRefusalKind returns the "kind" of the first refusal envelope in a child bootstrap's output that carries one.
// It returns "" when no line does.
// The output may mix the child's stdout and stderr.
func childRefusalKind(childOutput string) string {
	for line := range strings.Lines(childOutput) {
		var envelope struct {
			OK   bool   `json:"ok"`
			Kind string `json:"kind"`
		}
		if json.Unmarshal([]byte(line), &envelope) != nil {
			continue
		}
		if !envelope.OK && envelope.Kind != "" {
			return envelope.Kind
		}
	}
	return ""
}
