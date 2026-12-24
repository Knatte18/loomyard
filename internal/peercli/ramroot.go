// ramroot.go runs the ram-root verb, which shows or sets the size of this machine's farm RAM root.

package peercli

import (
	"fmt"
	"io"
	"strconv"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// ramRootVerb names the ram-root verb in its refusals.
	ramRootVerb = "ram-root"
	// ramRootAuto is the ram-root verb's word that drops the set size, so the size follows the machine's memory again.
	ramRootAuto = "auto"
)

// runRAMRoot shows the size of this machine's farm RAM root with what it follows, and returns the exit code.
// A size, a whole number of MB, is first recorded as the RAM root's size, and the word auto drops a recorded one.
// A changed size adds a note naming the root steps the machine then lacks.
// It refuses a size under the least RAM root size and one that is no whole number.
// It also refuses one above the memory the run slots and the machine's own processes leave, though never the least size.
// That upper bound does not hold on a WSL machine outside own-user mode, whose Windows script may raise WSL's memory.
func runRAMRoot(out io.Writer, d deps, size string) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, ramRootVerb, err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, ramRootVerb, err.Error())
	}
	if size != "" {
		var setMB int64
		if size != ramRootAuto {
			setMB, err = strconv.ParseInt(size, 10, 64)
			if err != nil || setMB < peerengine.FarmRAMRootLeastMB {
				return outputErr(out, ramRootVerb, fmt.Sprintf("the size %q is no whole number of MB of %d or more; "+
					"way forward: run `lym peer ram-root <MB>` with %d or more, or `lym peer ram-root %s` to size it from the memory",
					size, peerengine.FarmRAMRootLeastMB, peerengine.FarmRAMRootLeastMB, ramRootAuto))
			}
			if _, inWSL := d.wsl(); !inWSL || record.Mode == peerengine.ModeOwnUser {
				sized, err := peerengine.SizeRAMRoot(dirs, record, d.threads())
				if err != nil {
					return outputErr(out, ramRootVerb, err.Error())
				}
				// The least size is what the machine takes with no size set, so it stays accepted on a small one.
				largest := max(peerengine.FarmRAMRootLeastMB, sized.MemoryMB-peerengine.MemoryNeedMB(0, sized.Slots))
				if setMB > largest {
					return outputErr(out, ramRootVerb, fmt.Sprintf("the size %d MB is more than the %d MB this machine's memory of %d MB takes beside %d run slots; "+
						"way forward: run `lym peer ram-root <MB>` with %d or less, or `lym peer ram-root %s` to size it from the memory",
						setMB, largest, sized.MemoryMB, sized.Slots, largest, ramRootAuto))
				}
			}
		}
		if record, err = peerengine.SetRAMRoot(dirs, setMB); err != nil {
			return outputErr(out, ramRootVerb, err.Error())
		}
	}
	sized, err := peerengine.SizeRAMRoot(dirs, record, d.threads())
	if err != nil {
		return outputErr(out, ramRootVerb, err.Error())
	}
	result := map[string]any{
		"ram_root_mb": sized.MB, "memory_mb": sized.MemoryMB, "slots": sized.Slots, "set_mb": sized.OverrideMB,
	}
	if size != "" {
		if note := setupNote(d, dirs, record, false); note != "" {
			result["note"] = note
		}
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}
