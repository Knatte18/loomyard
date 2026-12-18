// halt.go holds loom's halt friction, the Go-authored note a `blocked` or `failed` halt leaves.
// The hooks that write it are loomAfterStep, under step, and loomPostRun, under run.
//
// A halt writes its note and spawns no reflection:
// the note stays in the friction directory, among the run's records.

package loomcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/frictionengine"
	"github.com/Knatte18/loomyard/internal/haltnote"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// haltNote describes one `blocked` or `failed` halt.
type haltNote struct {
	Producer  string
	State     shedengine.State
	Reason    string
	History   []shedengine.HistoryEntry
	TraceFile string
	// Interrupted is true for the halt of a step that ended without an envelope.
	Interrupted bool
	// Deliberate is true for an interrupted halt whose loop a lym end of the run's processes signalled on purpose.
	Deliberate bool
	// BuildSkew is true for a failed halt on a board stencil that a lym build newer than the running one wrote.
	// It is also true for one on a config refusal of a hub such a build reconciled.
	BuildSkew bool
	// Transient is true for a failed halt whose status records a transient class.
	Transient bool
}

// writeHistoryRows appends the history section of a friction note:
// one `- <producer> / <outcome> / <at>` row per entry, or a single line saying there are none.
func writeHistoryRows(b *strings.Builder, history []shedengine.HistoryEntry) {
	b.WriteString("\nhistory:\n")
	if len(history) == 0 {
		b.WriteString("no history entries\n")
		return
	}
	for _, h := range history {
		b.WriteString("- " + h.Producer + " / " + string(h.Outcome) + " / " + h.At + "\n")
	}
}

// writeHaltNote records n as a friction note named `loom-halt`.
// The note carries the anomaly kind the halt classifies as and the history behind it.
// It is a no-op when frictionDir is empty (Tier 2 off) or when friction.NotePath rejects the id.
func writeHaltNote(frictionDir string, n haltNote) error {
	if frictionDir == "" {
		return nil
	}
	friction.EnsureDir(frictionDir)
	path := friction.NotePath(frictionDir, haltnote.NoteID)
	if path == "" {
		return nil
	}

	note := haltnote.Note{
		Producer:       n.Producer,
		State:          string(n.State),
		Reason:         n.Reason,
		HistoryEntries: len(n.History),
		TraceFile:      n.TraceFile,
	}
	if kind, ok := loomengine.ClassifyHalt(n.State, n.Reason, n.Interrupted, n.Deliberate, n.BuildSkew, n.Transient); ok {
		note.Anomaly = string(kind)
	}
	for _, h := range n.History {
		note.History = append(note.History, haltnote.Row{Producer: h.Producer, Outcome: string(h.Outcome), At: h.At, RoutedTo: h.RoutedTo, Repeats: h.Repeats, LastAt: h.LastAt})
	}

	if err := os.WriteFile(path, haltnote.Render(note), 0o644); err != nil {
		return fmt.Errorf("loom: write halt note %s: %w", path, err)
	}
	return nil
}

// blockedReason returns the reason a blocked halt's note quotes:
// the producer's report with its line breaks kept when it gave one, and the one-line reason otherwise.
func blockedReason(report, reason string) string {
	if report != "" {
		return report
	}
	return reason
}

// reflectHalt writes n as a halt note and returns the envelope's "friction" status, always skipped.
// It spawns no reflection, so no stop holds the driver lock for a friction session.
// A note write failure only logs.
func (c *loomCLI) reflectHalt(n haltNote) string {
	if c.frictionDir == "" {
		return frictionengine.StatusSkipped
	}
	if err := writeHaltNote(c.frictionDir, n); err != nil {
		logger.Warn("loom: could not write the halt note", "dir", c.frictionDir, "error", err)
	}
	return frictionengine.StatusSkipped
}

// failedHalt reports the halt behind err when it is a `failed` one.
// It is never one for shedengine.ErrShedBusy.
// Otherwise it is one only when the status file reads `failed` with a persisted error equal to err.Error().
// That is how shedengine persists the producer-error and unrecognised-outcome arms.
// A stale `failed` status left by an earlier invocation therefore never writes a second note.
// The halt is a build skew when err's chain holds a board stencil that a newer lym build wrote,
// or a config refusal of a hub such a build reconciled.
// It is transient when the status records a transient class.
// A network-class stop is no halt while a Go driver holds the run's driver lock, since that driver waits it out.
func (c *loomCLI) failedHalt(err error) (haltNote, bool) {
	if err == nil || errors.Is(err, shedengine.ErrShedBusy) {
		return haltNote{}, false
	}
	st, found, readErr := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if readErr != nil || !found {
		return haltNote{}, false
	}
	if st.State != shedengine.StateFailed || st.Error != err.Error() {
		return haltNote{}, false
	}
	class := shedengine.TransientClass(st.Transient)
	if class == shedengine.TransientGitTransport || class == shedengine.TransientGitHubAPI {
		held, lockErr := c.driverLockHeld()
		if lockErr != nil {
			logger.Warn("loom: could not probe the driver lock; writing the halt note", "error", lockErr)
		} else if held {
			return haltNote{}, false
		}
	}
	var skew *stencilstore.NewerBoardCopyError
	var newerConfig *configengine.NewerBuildError
	return haltNote{
		Producer:  st.CurrentProducer,
		State:     shedengine.StateFailed,
		Reason:    st.Error,
		History:   st.History,
		TraceFile: logger.TraceFile(),
		BuildSkew: errors.As(err, &skew) || errors.As(err, &newerConfig),
		Transient: st.Transient != "",
	}, true
}

// loomAfterStep is loom's AfterStep hook and returns the envelope's "friction" key.
// It reports skipped for every step, since no run reflects its friction notes.
// A `failed` halt behind stepErr and a `blocked` result each write a halt note.
// Every other state, done, awaiting and paused included, writes nothing.
// Every step that returns, with or without an error, vouches for what it left on disk:
// a step error records the handoff voucher from the status file before the halt check.
// A busy refusal is the exception: its driver vouches on its own exit.
func (c *loomCLI) loomAfterStep(ctx context.Context, res shedengine.StepResult, stepErr error) string {
	if stepErr != nil {
		if !errors.Is(stepErr, shedengine.ErrShedBusy) {
			recordHandoffVoucherFromStatus(loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location), c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
		}
		if n, ok := c.failedHalt(stepErr); ok {
			return c.reflectHalt(n)
		}
		return frictionengine.StatusSkipped
	}
	if res.State == shedengine.StateBlocked {
		return c.reflectHalt(haltNote{
			Producer:  res.Producer,
			State:     shedengine.StateBlocked,
			Reason:    blockedReason(res.HaltReport, res.Reason),
			History:   res.History,
			TraceFile: logger.TraceFile(),
		})
	}
	return frictionengine.StatusSkipped
}
