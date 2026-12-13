// childspawnerror.go reads a failed child bootstrap's output:
// it folds the output into the spawn error and maps the refusal kind it carries onto the sentinel the inner run acts on.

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

// childSpawnError folds a failed child bootstrap's own output into runErr,
// so the returned error carries the child's diagnosis rather than only its exit status.
// It returns nil for a nil runErr and runErr unchanged when the child said nothing.
// It truncates output past maxChildOutputInError with an explicit marker.
// An output carrying the not-parked refusal (kind shedrun.StartNotParkedKind) also wraps battenshed.ErrChildNotParked.
// An output carrying the busy-pane refusal (kind shedrun.StartDriverBusyKind) also wraps battenshed.ErrChildDriverBusy.
// The caller retries on those two rather than failing.
// The late-driver refusal is the one of kind shedrun.StartDriverStartingKind.
// An output carrying it also wraps battenshed.ErrChildDriverStarting.
// The caller then waits for that driver rather than failing.
// The park refusal (kind shedrun.StartParkedKind) also wraps battenshed.ErrChildParked,
// so the caller waits for the dobby's resume rather than failing.
// An output carrying a held-run-lock refusal (kind shedengine.ShedBusyKind) also wraps battenshed.ErrChildRunBusy.
// The owned-elsewhere refusal (kind shedrun.StartOwnedElsewhereKind) also wraps a *battenshed.ChildOwnedElsewhereError.
// The error names the owner the refusal carries, so the caller pauses rather than failing the spawn.
// The pause refusal (kind shedrun.StartPausedKind) is marked shedengine.RefusalPause,
// so the failed status it leaves reads as a stop the covering pause caused.
//
// The cut at maxChildOutputInError lands on a rune boundary only by chance.
// strings.ToValidUTF8 drops the partial rune the cut leaves dangling, so the error text never holds invalid UTF-8.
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
// Each output line is tried as an envelope, since the child's stdout and stderr share one buffer.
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
