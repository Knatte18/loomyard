// paneinputs.go plays keys into a live strand's pane outside a verified send.
// The keys are a caller's own inputs, or one step of accepting a provider's startup gate.

package shuttleengine

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// gateConfirmKey is the key that confirms the option a startup gate's caret stands on.
const gateConfirmKey = "Enter"

// confirmsGate reports whether inputs hold the key that confirms a startup gate.
func confirmsGate(inputs []PaneInput) bool {
	return slices.ContainsFunc(inputs, func(in PaneInput) bool { return in.Key == gateConfirmKey })
}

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

// AcceptStartupGate plays one step of accepting the startup gate in the pane of the live strand guid identifies.
// It sends keys only when the strand's engine reads the pane, as it is at the call, as a gate.
// A gate whose caret stands off the accepting option gets the caret's move alone, and a later call confirms it.
// A ready or pending pane sends nothing, and neither does a gate whose accepting option the engine cannot locate.
// It reports whether it confirmed the gate, so a caller calls again on false while the gate stands.
// The engine is the one the run's record names, or for a strand with no run record the live strand's provider.
// Accepting a gate is the engine's own choreography, so the call grants no permission the strand did not already ask for.
func (r *Runner) AcceptStartupGate(guid string) (bool, error) {
	engine, _, err := r.interruptTarget(guid)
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
	confirmed := confirmsGate(inputs[:sent])
	if err != nil || !confirmed {
		return confirmed, err
	}
	logger.Info("shuttle: accepted startup gate", "strandGUID", guid, "inputs", sent)
	return true, nil
}

// dismissStartupGate plays one step of dismissing the startup gate that capture, a fresh reading of the pane, shows:
// a move of the caret, or the confirmation once the caret stands on the accepting option.
//
// Two confirmations with no move between them are at least a dismissal gap apart on the run's clock,
// so a capture taken before the provider redraws never confirms the next gate.
// A move ends the gap: a caret off the accepting option is never the gate just confirmed.
// A failed send is logged and leaves the gate for a later capture.
func (run *Run) dismissStartupGate(capture string) {
	inputs := run.engine.TrustDismissSequence(capture)
	now := run.clock.Now()
	if confirmsGate(inputs) && run.dismissed && now.Sub(run.dismissedAt) < dismissalGap(run.runner.cfg) {
		logger.Debug("shuttle: startup gate dismissal held for the dismissal gap", "strandGUID", run.record().StrandGUID)
		return
	}
	sent, err := playInputsSent(run.runner.reed, run.record().StrandGUID, inputs)
	if confirmsGate(inputs[:sent]) {
		run.dismissed, run.dismissedAt = true, now
	} else if sent > 0 {
		run.dismissed = false
	}
	if err != nil {
		run.failures.Fail("startup dismiss", "shuttle: dismiss trust prompt (non-fatal)", "strandGUID", run.record().StrandGUID, "error", err)
		return
	}
	if sent == 0 {
		return
	}
	run.failures.Recover("startup dismiss", "shuttle: trust prompt dismissal sends again", "strandGUID", run.record().StrandGUID)
	// Logged at Info, not Debug: a dismissal is a lifecycle event, not a routine polling probe.
	if run.dismissed {
		logger.Info("shuttle: dismissed startup gate", "strandGUID", run.record().StrandGUID, "inputs", sent)
	} else {
		logger.Info("shuttle: moved the startup gate's caret toward its accepting option", "strandGUID", run.record().StrandGUID, "inputs", sent)
	}
}

// playInputs sends inputs to guid's pane through reed in order.
// It waits each input's SettleMS after sending it; a zero SettleMS adds no pause.
func playInputs(reed ReedOps, guid string, inputs []PaneInput) error {
	_, err := playInputsSent(reed, guid, inputs)
	return err
}

// playInputsSent sends inputs to guid's pane through reed in order, waiting each input's SettleMS after it.
// It also reports how many inputs were delivered before it returned, so a failure on the first input reports 0.
func playInputsSent(reed ReedOps, guid string, inputs []PaneInput) (int, error) {
	sent := 0
	for _, in := range inputs {
		if in.Key != "" {
			if err := reed.SendKey(guid, in.Key); err != nil {
				return sent, fmt.Errorf("shuttle: send key %q: %w", in.Key, err)
			}
		} else if err := reed.SendText(guid, in.Text, in.Submit); err != nil {
			return sent, fmt.Errorf("shuttle: send text: %w", err)
		}
		sent++
		if in.SettleMS > 0 {
			inputSleep(time.Duration(in.SettleMS) * time.Millisecond)
		}
	}
	return sent, nil
}
