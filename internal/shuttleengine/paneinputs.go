// paneinputs.go holds the two runner entry points that play keys into a live strand's pane outside a verified send:
// Inject, which plays a caller's inputs, and AcceptStartupGate, which plays an engine's gate-accept sequence.

package shuttleengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Inject plays inputs into the live pane of the run identified by guid.
// It delivers keys whatever state the provider is in, including while it is busy.
// It skips the ready-pane check that guards sends and interrupts.
// It refuses any input list that holds the engine's interrupt key or a control character in a text.
// The guarded way to send the interrupt key is "lym creel interrupt", which the refusal names.
// An empty inputs list is rejected.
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
// It captures the pane once.
// It plays the engine's gate-accept sequence only when the engine reads that capture as a gate.
// A ready or pending pane sends nothing, and neither does a gate whose accepting option the engine cannot locate.
// It reports whether it sent any input.
// It fails when the strand is not live, its run record cannot be read, the capture fails or a send fails.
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
