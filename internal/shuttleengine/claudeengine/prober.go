// prober.go reads a Claude session's process liveness from Claude's session registry,
// and a turn's interrupt and progress from the transcript its turn start names.
// Both layouts are Claude Code internals, and no failure to read them is an error.

package claudeengine

import (
	"bytes"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.SessionProber = (*Claude)(nil)

var _ shuttleengine.TurnProgressReader = (*Claude)(nil)

// interruptMarkerPrefix starts the text of the user entry Claude Code writes when the user interrupts a turn.
const interruptMarkerPrefix = "[Request interrupted by user"

// ProcessLiveness reports the liveness of the session's process.
// It reads the session registries of every known config directory as one set.
// A session they do not prove alive lives by its tent when it was ever launched in one.
func (c *Claude) ProcessLiveness(sessionID string) shuttleengine.Liveness {
	registered := processLiveness(sessionID, c.registryDirs(), proc.IsAlive, proc.StartTime)
	if registered == shuttleengine.LivenessAlive {
		return registered
	}
	if inTent := c.tentLiveness(sessionID); inTent != shuttleengine.LivenessUnproven {
		return inTent
	}
	return registered
}

// processLiveness answers from the entries of every registry in registryDirs that name sessionID.
// A live pid whose start time equals the entry's procStart is alive, and any alive entry wins.
// Dead needs an entry whose pid is gone and no registry, entry or file that leaves the answer open.
// No entry, an unreadable registry or entry, and an unreadable start time all read unproven.
// A live pid whose entry has no procStart, or whose start time differs (a reused pid), also reads unproven.
// So does an entry written in another PID namespace, whose pid names no process or an unrelated one here.
func processLiveness(sessionID string, registryDirs []string, alive func(pid int) bool, startTime func(pid int) (string, bool)) shuttleengine.Liveness {
	ownNamespace, _ := proc.PIDNamespace()
	sawDead, sawDoubt := false, false
	for _, registryDir := range registryDirs {
		records, err := readRegistry(registryDir)
		if err != nil {
			sawDoubt = true
			continue
		}
		for _, record := range records {
			if record.ReadErr != nil || record.DecodeErr != nil {
				sawDoubt = true
				continue
			}
			entry := record.Entry
			if entry.SessionID != sessionID {
				continue
			}
			if writtenInOtherPIDNamespace(entry, ownNamespace) {
				sawDoubt = true
				continue
			}
			if !alive(entry.PID) {
				sawDead = true
				continue
			}
			live, readable := startTime(entry.PID)
			if readable && entry.ProcStart != "" && live == entry.ProcStart {
				return shuttleengine.LivenessAlive
			}
			sawDoubt = true
		}
	}
	if sawDead && !sawDoubt {
		return shuttleengine.LivenessDead
	}
	return shuttleengine.LivenessUnproven
}

// writtenInOtherPIDNamespace reports whether entry's pid counts in another PID namespace than ownNamespace.
// An entry that names no namespace counts as this one's, and so does every entry when ownNamespace is empty.
func writtenInOtherPIDNamespace(entry registryEntry, ownNamespace string) bool {
	return entry.PIDDomain != "" && ownNamespace != "" && !strings.HasSuffix(entry.PIDDomain, ":"+ownNamespace)
}

// TurnStartInterrupt reports whether the user interrupted the turn that turnStart began, and the interrupt's time.
// turnStart's UserPromptSubmit payload names the turn's transcript in transcript_path.
func (c *Claude) TurnStartInterrupt(turnStart shuttleengine.SessionSignal) (time.Time, bool) {
	var at time.Time
	var interrupted bool
	scanTranscript(c.transcriptNamedBy(turnStart.Raw), func(data []byte) bool {
		var found bool
		at, interrupted, found = newestEntryInterrupt(data)
		return found
	})
	return at, interrupted
}

// TurnStartProgress reports the progress of the turn that turnStart began,
// as the newest main-chain entry of its transcript shows it.
// turnStart's UserPromptSubmit payload names that transcript in transcript_path.
func (c *Claude) TurnStartProgress(turnStart shuttleengine.SessionSignal) shuttleengine.TurnProgress {
	progress := shuttleengine.TurnProgressUnknown
	scanTranscript(c.transcriptNamedBy(turnStart.Raw), func(data []byte) bool {
		var found bool
		progress, found = newestTurnProgress(data)
		return found
	})
	return progress
}

// newestTurnProgress reads the turn's progress from the newest main-chain user or assistant entry in data.
// Bytes after the last newline are a line still being written and are never read;
// blank and unparsable lines, sidechain entries and entries of any other type are skipped.
// A user entry reads in flight (a prompt, a task notification or a tool result).
// The interrupt marker, also a user entry, reads unknown.
// An assistant entry is read by its message's stop reason, never by its last content block:
// tool_use reads in flight, end_turn and stop_sequence read over, and an absent, null or other reason reads unknown.
// found is false when data holds no such entry.
func newestTurnProgress(data []byte) (progress shuttleengine.TurnProgress, found bool) {
	complete := data[:bytes.LastIndexByte(data, '\n')+1]
	for e := range linesBackward[transcriptEntry](complete) {
		if e.IsSidechain || (e.Type != "user" && e.Type != "assistant") {
			continue
		}
		if e.Type == "user" {
			if strings.HasPrefix(e.finalText(), interruptMarkerPrefix) {
				return shuttleengine.TurnProgressUnknown, true
			}
			return shuttleengine.TurnInFlight, true
		}
		switch e.Message.StopReason {
		case "tool_use":
			return shuttleengine.TurnInFlight, true
		case "end_turn", "stop_sequence":
			return shuttleengine.TurnOver, true
		}
		return shuttleengine.TurnProgressUnknown, true
	}
	return shuttleengine.TurnProgressUnknown, false
}

// newestEntryInterrupt scans the complete lines of data from the last to the first.
// It reports whether the first main-chain user or assistant entry is the user's interrupt marker,
// and it returns that entry's timestamp.
// found is false when data holds no such entry; an entry whose timestamp does not parse is found and not an interrupt.
func newestEntryInterrupt(data []byte) (at time.Time, interrupted, found bool) {
	for e := range linesBackward[transcriptEntry](data) {
		if e.IsSidechain || (e.Type != "user" && e.Type != "assistant") {
			continue
		}
		if e.Type != "user" || !strings.HasPrefix(e.finalText(), interruptMarkerPrefix) {
			return time.Time{}, false, true
		}
		at, err := time.Parse(time.RFC3339Nano, e.Timestamp)
		if err != nil {
			return time.Time{}, false, true
		}
		return at, true, true
	}
	return time.Time{}, false, false
}
