// slots.go runs the slots verb, which changes this machine's pool of run slots and nothing else.

package peercli

import (
	"fmt"
	"io"
	"strconv"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/peerengine"
)

// runSlots sets the pool of run slots this machine offers its peers to count and returns the exit code.
// It shows the old and the new pool and this machine's hardware threads.
// It asks for the operator's yes at a terminal, and yes answers that question in its place.
// It refuses under a strand whether or not yes is given.
// It also refuses with neither a terminal nor yes, and a count that is no whole number of 1 or more.
func runSlots(out io.Writer, d deps, count string, yes bool) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "slots", refusal)
	}
	slots, err := strconv.Atoi(count)
	if err != nil || slots < 1 {
		return outputErr(out, "slots", fmt.Sprintf("the slot count %q is no whole number of 1 or more; "+
			"way forward: run `lym peer slots <count>` with a count of 1 or more", count))
	}
	if !yes && !d.terminal() {
		return outputErr(out, "slots", "the change asks for the operator's yes at a terminal, and this process has none; "+
			"way forward: run the verb in a terminal, or pass --yes from a shell outside any lym session")
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "slots", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "slots", err.Error())
	}
	threads := d.threads()
	if !yes {
		confirmed, err := d.confirm(fmt.Sprintf("Change this machine's pool of run slots, which every peer's runs share.\n"+
			"Slots: from %d to %d runs at once, on %d hardware threads.\n",
			record.Slots, slots, threads))
		if err != nil {
			return outputErr(out, "slots", "read the operator's answer: "+err.Error())
		}
		if !confirmed {
			return outputErr(out, "slots", "the answer was not yes, so nothing changed; "+
				"way forward: run `lym peer slots "+count+"` again to be asked again")
		}
	}
	updated, previous, written, err := peerengine.SetSlots(dirs, slots, d.farmUser())
	if err != nil {
		return outputErr(out, "slots", err.Error())
	}
	result := map[string]any{"slots": slots, "previous_slots": previous, "threads": threads}
	if note := poolNote(slots, threads); note != "" {
		result["pool_note"] = note
	}
	if note := joinNotes(policyNote(written), setupNote(d, dirs, updated, false)); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}
