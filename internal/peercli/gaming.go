// gaming.go runs the gaming verb, which shows or changes what gaming mode means on this farm machine.

package peercli

import (
	"io"
	"time"

	"github.com/spf13/pflag"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// gamingVerb names the gaming verb in its refusals.
	gamingVerb = "gaming"
	// programFlag is the gaming verb's flag that names a program or a folder, once per entry.
	programFlag = "program"
	// cpusFlag is the gaming verb's flag that sets the CPUs the farm prefers.
	cpusFlag = "cpus"
)

// gamingChangeOf returns the change the gaming verb's flags name, and whether they name any.
func gamingChangeOf(flags *pflag.FlagSet) (peerengine.GamingChange, bool) {
	var change peerengine.GamingChange
	if flags.Changed(programFlag) {
		programs, _ := flags.GetStringArray(programFlag)
		change.Programs = &programs
	}
	if flags.Changed(cpusFlag) {
		cpus, _ := flags.GetString(cpusFlag)
		change.CPUs = &cpus
	}
	if flags.Changed(slotsFlag) {
		slots, _ := flags.GetInt(slotsFlag)
		change.Slots = &slots
	}
	return change, change != peerengine.GamingChange{}
}

// runGaming shows this machine's gaming mode with the program that has it on, and returns the exit code.
// With changed set it first makes change, for which it refuses under a strand and on a machine that has no gaming mode.
// It then adds a note naming the root steps the machine lacks.
func runGaming(out io.Writer, d deps, change peerengine.GamingChange, changed bool) int {
	if refusal := refuseGrant(d); changed && refusal != "" {
		return outputErr(out, gamingVerb, refusal)
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, gamingVerb, err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, gamingVerb, err.Error())
	}
	note := ""
	if changed {
		if _, inWSL := d.wsl(); !inWSL || record.Mode == peerengine.ModeOwnUser {
			return outputErr(out, gamingVerb, "gaming mode is kept by the Windows script of a WSL farm with a farm user, which this machine does not have; "+
				"way forward: run `lym peer slots <count>` to lower this machine's run slots instead")
		}
		if !record.Farms() {
			return outputErr(out, gamingVerb, "gaming mode is kept by the Windows script of a farm, and this machine runs no tier runs for any sender; "+
				"way forward: run `lym peer join --farm-for all` on this machine from a shell outside any lym session")
		}
		var written peerengine.PolicyWrite
		if record, written, err = peerengine.SetGaming(dirs, change, d.farmUser()); err != nil {
			return outputErr(out, gamingVerb, err.Error())
		}
		note = joinNotes(policyNote(written), setupNote(d, dirs, record, false))
	}
	policy, err := peerengine.ReadRecordPolicy(dirs.RecordPath())
	if err != nil {
		return outputErr(out, gamingVerb, err.Error())
	}
	result := map[string]any{
		"programs": append([]string{}, record.Gaming.Programs...), "cpus": record.Gaming.CPUs, "slots": record.Gaming.Slots,
		"running": policy.GamingProgram(time.Now()),
	}
	if note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}
