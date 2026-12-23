// verbs.go runs the keep-off verb, and holds the notes and refusals the verbs share.

package peercli

import (
	"fmt"
	"io"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// peerEnvelopeKey is the envelope key the peer verbs carry their result under.
	peerEnvelopeKey = "peer"
	// grantRefusalWayForward ends the refusal of a granting verb under a strand.
	grantRefusalWayForward = "way forward: run the verb from a shell outside any lym session"
)

// outputErr prints the refusal of the verb named verb and returns its exit code.
func outputErr(out io.Writer, verb, message string) int {
	return output.Err(out, "lym peer "+verb+": "+message)
}

// refuseGrant returns a refusal when the process may not grant, and "" when it may.
func refuseGrant(d deps) string {
	if d.strandName() != "" {
		return "this process runs under a lym strand, and this verb changes which work this machine takes or hands out, which is the operator's to decide; " +
			grantRefusalWayForward
	}
	return ""
}

// policyNote returns the line a verb adds when its change reached the record alone, "" when nothing needs saying.
func policyNote(written peerengine.PolicyWrite) string {
	if written == peerengine.PolicyAwaitsSetup {
		return "the change is in the peer record alone, since this machine has no policy directory yet; " +
			"way forward: run `lym peer start`, which prints the root step that makes it and writes the policy file once it exists"
	}
	return ""
}

// setupNote returns the root steps this machine lacks after record changed, with the way forward, and "" when none lags.
// farmUserPending reads a farm-user machine that has not run `lym peer start` as one whose peer setup script lags.
func setupNote(d deps, dirs peerengine.Dirs, record peerengine.Record, farmUserPending bool) string {
	lacking, err := lackingRootSteps(d, dirs, record, farmUserPending)
	if err != nil {
		return "the root steps this machine lacks could not be read: " + err.Error() + "; " + startWayForward
	}
	if len(lacking) == 0 {
		return ""
	}
	return rootStepsNote(lacking) + "; " + startWayForward
}

// farmUserNote returns the notes of a verb that changed a farm-user machine's record, ending with the way forward.
// lead is a note the verb adds first, "" for none.
func farmUserNote(d deps, dirs peerengine.Dirs, record peerengine.Record, written peerengine.PolicyWrite, lead string) string {
	var notes []string
	for _, note := range []string{lead, policyNote(written), setupNote(d, dirs, record, true)} {
		if note != "" {
			notes = append(notes, note)
		}
	}
	return strings.Join(notes, "; ")
}

// poolNote returns the note on a pool of run slots above this machine's hardware threads.
// It returns "" for a pool within them.
func poolNote(pool, threads int) string {
	if pool <= threads {
		return ""
	}
	return fmt.Sprintf("this machine's pool of %d run slots is above its %d hardware threads; "+
		"the farm server offers them all, and `lym peer slots <count>` lowers the pool", pool, threads)
}

// runKeepOff keeps the language row off this machine, or with remove lets it run here again, and returns the exit code.
// It refuses under a strand, for both forms, and a row the language table does not name.
func runKeepOff(out io.Writer, d deps, row string, remove bool) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "keep-off", refusal)
	}
	languages := langtable.Shipped()
	if _, known := languages.Lookup(row); !known && row != farmcore.KeepOffAll {
		return outputErr(out, "keep-off", fmt.Sprintf("%q is not a language row; way forward: name one of %s, or %s for every row",
			row, strings.Join(languages.Names(), ", "), farmcore.KeepOffAll))
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "keep-off", err.Error())
	}
	farmUser := d.farmUser()
	record, written, err := peerengine.SetKeptOff(dirs, row, remove, farmUser)
	if err != nil {
		return outputErr(out, "keep-off", err.Error())
	}
	result := map[string]any{"kept_off": keptOffOf(record)}
	if note := joinNotes(policyNote(written), setupNote(d, dirs, record, false)); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// joinNotes returns the notes that hold something, joined by semicolons, and "" when none does.
func joinNotes(notes ...string) string {
	var held []string
	for _, note := range notes {
		if note != "" {
			held = append(held, note)
		}
	}
	return strings.Join(held, "; ")
}

// keptOffOf returns the rows the record keeps off, an empty list when it keeps none.
func keptOffOf(record peerengine.Record) []string {
	if record.KeptOff == nil {
		return []string{}
	}
	return record.KeptOff
}

// linkLineRefusal returns the refusal of a verb whose record change went through and whose relay key line did not.
func linkLineRefusal(dirs peerengine.Dirs, err error) string {
	return "the peer record did change, but the relay key line in " + dirs.AuthorizedKeys + " could not be updated: " + err.Error() +
		"; way forward: fix the cause, then run the same command again"
}
