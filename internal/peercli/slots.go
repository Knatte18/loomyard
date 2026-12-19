// slots.go runs the slots verb, which changes the slot cap of a peer already approved and nothing else.

package peercli

import (
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/peerengine"
)

// runSlots sets the slot cap of peer, a machine this machine approved, to count and returns the exit code.
// The peer's hubs, key and relay key line stay as they are.
// It shows the old and the new cap, the farm server's pool before and after and this machine's hardware threads.
// It asks for the operator's yes at a terminal, and yes answers that question in its place.
// It refuses inside a tent and under a strand whether or not yes is given.
// It also refuses with neither a terminal nor yes, a count that is no whole number of 1 or more,
// and a peer this machine does not approve.
func runSlots(out io.Writer, d deps, peer, count string, yes bool) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "slots", refusal)
	}
	slots, err := strconv.Atoi(count)
	if err != nil || slots < 1 {
		return outputErr(out, "slots", fmt.Sprintf("the slot count %q is no whole number of 1 or more; "+
			"way forward: run `lym peer slots %s <count>` with a count of 1 or more", count, peer))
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
	index := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == peer })
	if index < 0 {
		return outputErr(out, "slots", "peer "+peer+" is not approved on this machine, so it has no cap to change; "+
			"way forward: approve it with `lym peer approve "+peer+"`, which sets its cap with --slots")
	}
	held := record.Peers[index].Slots
	changed := record
	changed.Peers = slices.Clone(record.Peers)
	changed.Peers[index].Slots = slots
	threads := d.threads()
	if !yes {
		confirmed, err := d.confirm(fmt.Sprintf("Change the slot cap of machine %s on this machine.\n"+
			"Slots: from %d to %d runs at once.\n"+
			"Pool: the approved peers' slots sum from %d to %d, on %d hardware threads.\n",
			peer, held, slots, record.Pool(), changed.Pool(), threads))
		if err != nil {
			return outputErr(out, "slots", "read the operator's answer: "+err.Error())
		}
		if !confirmed {
			return outputErr(out, "slots", "the answer was not yes, so nothing changed; "+
				"way forward: run `lym peer slots "+peer+" "+count+"` again to be asked again")
		}
	}
	updated, previous, written, err := peerengine.SetSlots(dirs, peer, slots, d.farmUser())
	if err != nil {
		return outputErr(out, "slots", err.Error())
	}
	pool := updated.Pool()
	result := map[string]any{"machine": peer, "slots": slots, "previous_slots": previous, "pool_slots": pool, "threads": threads}
	if note := poolNote(pool, threads); note != "" {
		result["pool_note"] = note
	}
	if note := joinNotes(policyNote(written), setupNote(d, dirs, updated, false)); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}
