// diskroot.go runs the disk-root verb, which shows, sets or empties what this machine's farm keeps on disk.

package peercli

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// diskRootVerb names the disk-root verb in its refusals.
	diskRootVerb = "disk-root"
	// diskRootOff has the farm keep every hub in RAM.
	diskRootOff = "off"
	// diskRootOn allows disk again, within the bound there was.
	diskRootOn = "on"
	// diskRootAuto drops the set bound, so the default one holds again.
	diskRootAuto = "auto"
	// diskRootEmpty has the farm empty its disk root.
	diskRootEmpty = "empty"
)

// diskRootEmptyNote says when a requested emptying happens.
const diskRootEmptyNote = "the farm server empties the disk root within about a minute, or at its next start when it does not run; " +
	"what an active run holds goes after that run"

// runDiskRoot shows what this machine allows its farm on disk, and returns the exit code.
// change is first carried out when it is not empty:
// off, on, auto, empty, or a bound as a whole number of MB of 1 or more.
func runDiskRoot(out io.Writer, d deps, change string) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, diskRootVerb, err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, diskRootVerb, err.Error())
	}
	note := ""
	if change != "" {
		changed, known := changedDiskRoot(change)
		if !known {
			return outputErr(out, diskRootVerb, fmt.Sprintf("%q is no bound of 1 MB or more and none of the verb's words; "+
				"way forward: run `lym peer disk-root <MB>`, or `lym peer disk-root` with %s, %s, %s or %s",
				change, diskRootOff, diskRootOn, diskRootAuto, diskRootEmpty))
		}
		var written peerengine.PolicyWrite
		record, written, err = peerengine.SetDiskRoot(dirs, changed, d.farmUser())
		if err != nil {
			return outputErr(out, diskRootVerb, err.Error())
		}
		note = policyNote(written)
		if change == diskRootEmpty {
			note = joinNotes(diskRootEmptyNote, note)
		}
	}
	result := map[string]any{
		"allowed": !record.DiskRoot.Off, "set_bound_mb": record.DiskRoot.SetBoundMB,
		"default_bound_mb": peerengine.DefaultDiskRootBoundMB,
	}
	if note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// changedDiskRoot returns what the verb's word or bound makes of a machine's disk root settings.
// It reports false for a change that is neither.
func changedDiskRoot(change string) (func(peerengine.DiskRootSettings) peerengine.DiskRootSettings, bool) {
	var apply func(settings *peerengine.DiskRootSettings)
	switch change {
	case diskRootOff:
		apply = func(settings *peerengine.DiskRootSettings) { settings.Off = true }
	case diskRootOn:
		apply = func(settings *peerengine.DiskRootSettings) { settings.Off = false }
	case diskRootAuto:
		apply = func(settings *peerengine.DiskRootSettings) { settings.SetBoundMB = 0 }
	case diskRootEmpty:
		apply = func(settings *peerengine.DiskRootSettings) { settings.EmptyBefore = time.Now() }
	default:
		boundMB, err := strconv.ParseInt(change, 10, 64)
		if err != nil || boundMB < 1 {
			return nil, false
		}
		apply = func(settings *peerengine.DiskRootSettings) { settings.SetBoundMB = boundMB }
	}
	return func(settings peerengine.DiskRootSettings) peerengine.DiskRootSettings {
		apply(&settings)
		return settings
	}, true
}
