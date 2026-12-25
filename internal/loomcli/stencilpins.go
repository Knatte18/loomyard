// stencilpins.go pins the stencils a run may render when the run is first seeded.
// A start or resume that puts a driver to work reports the pinned stencils whose installed board copies changed since.
// It warns the run's parent orch when any of them was changed by hand.

package loomcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// stencilsChangedField is the envelope key that lists the stencils changed since the run started.
const stencilsChangedField = "stencils_changed"

// writeStencilPins records the body hash of each installed stencil as the run's stencil pins.
// A failure is only logged:
// the run starts without pins, and its resumes warn of nothing.
func (c *loomCLI) writeStencilPins() {
	pins, err := stencilstore.Pins(c.runDeps.Geom.StencilsDir, stencils.Registry())
	if err != nil {
		logger.Warn("loom: could not hash the installed stencils; the run starts without stencil pins", "error", err)
		return
	}
	if err := shedrun.WriteStencilPins(c.location, shedrun.SelfRunID, shedrun.StencilPins{Stencils: pins}); err != nil {
		logger.Warn("loom: could not write the run's stencil pins; the run starts without them", "error", err)
	}
}

// warnChangedStencils returns the names of the run's pinned stencils whose installed board copies changed or are gone.
// When any was changed by hand, it posts one notice to the run's parent orch.
// Changes that a lym update alone made post none.
// A run with no pins returns none.
// A failure is only logged at Warn.
func (c *loomCLI) warnChangedStencils() []string {
	pins, found, err := shedrun.ReadStencilPins(c.location, c.runID)
	if err != nil {
		logger.Warn("loom: could not read the run's stencil pins; no stencil change is reported", "error", err)
		return nil
	}
	if !found {
		return nil
	}
	changes, err := stencilstore.ChangedPins(c.runDeps.Geom.StencilsDir, pins.Stencils)
	if err != nil {
		logger.Warn("loom: could not compare the installed stencils with the run's pins; no stencil change is reported", "error", err)
		return nil
	}
	var names []string
	byHand := 0
	for _, change := range changes {
		names = append(names, change.Name)
		if change.ByHand {
			byHand++
		}
	}
	if byHand == 0 {
		if len(names) > 0 {
			logger.Info("loom: stencils lym wrote itself changed since the run started; the parent orch is not told", "changed", len(names))
		}
		return names
	}
	if err := c.notifyParent(stencilsChangedNotice(seedSlug(c.location.WorktreeName), len(names), byHand)); err != nil {
		logger.Warn("loom: could not tell the parent orch that stencils changed since the run started", "changed", names, "error", err)
	}
	return names
}

// stencilsChangedNotice returns the parent notice that changed stencils of the run slug differ since it started.
// byHand is how many of them were changed by hand.
func stencilsChangedNotice(slug string, changed, byHand int) string {
	return fmt.Sprintf(`loom %s: stencils changed since the run started: %d, by hand: %d; list them with "lym stencil changed %s"`,
		slug, changed, byHand, slug)
}

// withChangedStencils adds changed to fields as the stencils_changed entry and returns fields.
// It leaves fields as they are when changed is empty.
func withChangedStencils(fields map[string]any, changed []string) map[string]any {
	if len(changed) > 0 {
		fields[stencilsChangedField] = changed
	}
	return fields
}
