// paneinputs.go holds the runner entry points that play keys into a live strand's pane outside a verified send:
// Inject, which plays a caller's inputs, and AcceptStartupGate, which plays an engine's gate-accept sequence.

package shuttleengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Inject plays inputs into the live pane of the run identified by guid.
// It delivers keys whatever state the provider is in, including while it is busy, with no ready-pane check.
// The guarded way to send the interrupt key is "lym creel interrupt".
func (r *Runner) Inject(guid string, inputs []PaneInput) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	if len(inputs) == 0 {
		return fmt.Errorf("shuttle: Inject: inputs must not be empty — there is nothing to deliver")
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return err
	}
	if err := refuseInterruptKey(engine, inputs); err != nil {
		return err
	}
	if err := requireLiveStrand(r.reed, guid); err != nil {
		return err
	}
	return playInputs(r.reed, guid, inputs)
}

// AcceptStartupGate accepts the startup gate shown in the pane of the live strand guid identifies, through its engine.
// It sends the engine's gate-accept sequence only when the engine reads the pane, as it is at the call, as a gate.
// A ready or pending pane sends nothing, and neither does a gate whose accepting option the engine cannot locate.
// It reports whether it sent any input.
// The engine is the one the run's record names, or for a strand with no run record the live strand's provider.
// Accepting a gate is the engine's own choreography, so the call grants no permission the strand did not already ask for.
func (r *Runner) AcceptStartupGate(guid string) (bool, error) {
	engine, err := r.interruptEngine(guid)
	if err != nil {
		return false, err
	}
	if err := requireLiveStrand(r.reed, guid); err != nil {
		return false, err
	}
	capture, err := r.reed.CapturePane(guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: capture strand %q's pane to read its startup gate: %w", guid, err)
	}
	if engine.Startup(capture) != StartupTrustPrompt {
		return false, nil
	}
	inputs := engine.TrustDismissSequence(capture)
	sent, err := playInputsSent(r.reed, guid, inputs)
	if err != nil {
		return sent > 0, err
	}
	if sent == 0 {
		return false, nil
	}
	logger.Info("shuttle: accepted startup gate", "strandGUID", guid, "inputs", sent)
	return true, nil
}
