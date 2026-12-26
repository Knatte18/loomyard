// block.go runs the leave, block and forget verbs, which drop peers from this machine's record.

package peercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// outsideShell ends the words of a step only the operator takes.
	outsideShell = ", from a shell outside any lym session"
	// killPeerService ends a peer service that runs outside its unit.
	killPeerService = "pkill -f 'lym farm peer-service'"
	// linkAgainOverSSH says how a machine that no tailnet links again is linked after a lifted block.
	linkAgainOverSSH = "one with no shared tailnet is linked again with `lym peer join <machine>` on one local network, " +
		"and with `lym peer join --ssh <destination>` elsewhere"
)

// runLeave takes this machine out, stops and disables its processes' units and returns the exit code.
// On a machine that has not joined it does the same for what is left.
func runLeave(ctx context.Context, out io.Writer, d deps) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "leave", err.Error())
	}
	before, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "leave", err.Error())
	}
	farmUser := d.farmUser()
	_, written, err := peerengine.Leave(dirs, farmUser)
	if err != nil {
		return outputErr(out, "leave", err.Error())
	}
	outside, err := stopPeerUnits(ctx, d, dirs)
	if err != nil {
		return outputErr(out, "leave", "this machine left, and stopping its processes failed: "+err.Error()+
			"; way forward: fix what it names, then run `lym peer leave` again")
	}
	notes := append(outside, policyNote(written))
	if before.Farms() {
		notes = append(notes, "files of peers' runs may stay in this machine's disk root; way forward: before a leave, "+
			"run `lym peer join --farm-for none` and wait until the farm server has stopped")
	}
	if farmUser {
		notes = append(notes, "the farm server runs as the farm user, so this leave cannot stop it, and it gives no lease from now on; "+
			"way forward: end it as root with `sudo pkill -u "+netdirs.FarmUserName+" -f '^"+netdirs.FarmInstallDir+"/'`")
	}
	dropped := make([]string, len(before.Peers))
	for i, peer := range before.Peers {
		dropped[i] = peer.Name
	}
	result := map[string]any{
		"left": true, "dropped": dropped,
		"next": "`lym peer join` opts this machine in again",
	}
	if note := joinNotes(notes...); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// stopPeerUnits stops and disables the units of the peer service and the own-user farm server.
// It returns a note for each of the two that runs outside its unit, naming the command that ends it.
func stopPeerUnits(ctx context.Context, d deps, dirs peerengine.Dirs) ([]string, error) {
	units, err := d.units()
	if err != nil {
		return nil, err
	}
	if units.Booted != nil && units.Booted() {
		var failures []error
		for _, name := range []string{netdirs.PeerServiceUnitName, netdirs.OwnFarmServerUnitName} {
			if err := units.Disable(ctx, name, true); err != nil {
				failures = append(failures, fmt.Errorf("disable %s: %w", name, err))
			}
		}
		if len(failures) > 0 {
			return nil, errors.Join(failures...)
		}
	}
	starts := farmserve.UnitStarts{Units: units, Lym: dirs.Lym, StateDir: dirs.State}
	var notes []string
	// With the unit stopped, the restart restarts nothing and only tells whether a service still runs.
	service, err := starts.RestartPeerService(ctx)
	if err != nil {
		return nil, err
	}
	if service.Outside {
		notes = append(notes, "the peer service runs outside its unit and ends by itself at its next round; "+
			"`"+killPeerService+"` ends it now")
	}
	pid, serves, err := starts.OwnUserServes()
	if err != nil {
		return nil, err
	}
	if serves {
		notes = append(notes, "the farm server runs outside its unit as pid "+strconv.Itoa(pid)+
			"; way forward: run `kill "+strconv.Itoa(pid)+"`")
	}
	return notes, nil
}

// runBlock drops peer and keeps it out, or with remove lifts that block, and returns the exit code.
func runBlock(ctx context.Context, out io.Writer, d deps, peer string, remove bool) int {
	if remove {
		if refusal := refuseGrant(d); refusal != "" {
			return outputErr(out, "block", refusal)
		}
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "block", err.Error())
	}
	farmUser := d.farmUser()
	if remove {
		written, err := peerengine.UnblockPeer(dirs, peer, farmUser)
		if err != nil {
			return outputErr(out, "block", err.Error())
		}
		return output.Ok(out, map[string]any{peerEnvelopeKey: map[string]any{
			"unblocked": peer, "note": joinNotes("the machine is learned anew", linkAgainOverSSH, policyNote(written)),
		}})
	}
	dropped, written, err := peerengine.BlockPeer(dirs, peer, farmUser)
	if err != nil {
		return outputErr(out, "block", err.Error())
	}
	return reportDropped(ctx, out, d, dirs, droppedPeer{verb: "block", peer: peer, dropped: dropped, written: written})
}

// runForget drops peer with no block and returns the exit code.
// For a machine with no entry it removes the relay key line that a failed removal left.
func runForget(ctx context.Context, out io.Writer, d deps, peer string) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "forget", refusal)
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "forget", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "forget", err.Error())
	}
	if !slices.ContainsFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == peer }) {
		held, err := peerengine.HasLinkLine(dirs, peer)
		if err != nil {
			return outputErr(out, "forget", err.Error())
		}
		if held {
			if err := peerengine.SyncLinkLine(dirs, peer); err != nil {
				return outputErr(out, "forget", linkLineRefusal(dirs, err))
			}
			return output.Ok(out, map[string]any{peerEnvelopeKey: map[string]any{
				"forgot": peer,
				"note":   "machine " + peer + " was no longer linked; its relay key line is removed from " + dirs.AuthorizedKeys,
			}})
		}
	}
	dropped, written, err := peerengine.ForgetPeer(dirs, peer, d.farmUser())
	if err != nil {
		return outputErr(out, "forget", err.Error())
	}
	return reportDropped(ctx, out, d, dirs, droppedPeer{verb: "forget", peer: peer, dropped: dropped, written: written})
}

// droppedPeer is what a block or a forget did to the record.
type droppedPeer struct {
	// verb is "block" or "forget".
	verb    string
	peer    string
	dropped peerengine.Dropped
	written peerengine.PolicyWrite
}

// reportDropped prints what the removal dropped and the steps that serve the machine again, and returns the exit code.
// When the machine's farm role went with the entry it also disables the farm server's unit.
// It does not stop the unit, so a run granted before finishes.
func reportDropped(ctx context.Context, out io.Writer, d deps, dirs peerengine.Dirs, done droppedPeer) int {
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, done.verb, err.Error())
	}
	bound := []string{}
	if done.dropped.Farmed {
		bound = append(bound, "this machine runs no tier run for "+done.peer+" any longer")
	}
	if done.dropped.TrustOrch {
		bound = append(bound, "this machine no longer trusts the orch of "+done.peer)
	}
	if done.dropped.LastFarmed {
		bound = append(bound, done.peer+" was the last machine it ran tier runs for, so it has no farm role now")
		if err := disableFarmServer(ctx, d); err != nil {
			return outputErr(out, done.verb, "the record changed, and the farm server's unit was not disabled: "+err.Error()+
				"; way forward: fix what it names, then run `lym peer start`")
		}
	}
	if relayed := done.dropped.Relayed; len(relayed) > 0 {
		bound = append(bound, "this machine drops the peers it knew through "+done.peer+" alone: "+strings.Join(relayed, ", "))
	}
	notes := []string{servingAgainNote(record, done)}
	if d.farmUser() {
		notes = append(notes, farmUserNote(d, dirs, record, done.written))
	}
	key := "blocked"
	if done.verb == "forget" {
		key = "forgot"
	}
	result := map[string]any{key: done.peer, "dropped": bound}
	if note := joinNotes(notes...); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// disableFarmServer disables the own-user farm server's unit and leaves a running server to finish.
func disableFarmServer(ctx context.Context, d deps) error {
	units, err := d.units()
	if err != nil {
		return err
	}
	if units.Booted == nil || !units.Booted() {
		return nil
	}
	return units.Disable(ctx, netdirs.OwnFarmServerUnitName, false)
}

// joinsNaming returns the join commands that name peer again, with the farm role when farmed and trust when trusted.
// A list a join names replaces the recorded one, so each command names every machine record covers already.
func joinsNaming(record peerengine.Record, peer string, farmed, trusted bool) []string {
	var covered, orchs []string
	for _, held := range record.Peers {
		if held.Farmed {
			covered = append(covered, held.Name)
		}
		if held.TrustOrch {
			orchs = append(orchs, held.Name)
		}
	}
	var joins []string
	if farmed {
		joins = append(joins, "`"+peerengine.FarmForCommand(covered, peer)+"`")
	}
	if trusted {
		joins = append(joins, "`lym peer join --trust-orch "+strings.Join(append(orchs, peer), ",")+"`")
	}
	return joins
}

// servingAgainNote returns the steps that serve the removed machine again, and "" when there is nothing to take.
// record is the record after the removal.
func servingAgainNote(record peerengine.Record, done droppedPeer) string {
	again := strings.Join(joinsNaming(record, done.peer, done.dropped.Farmed, done.dropped.TrustOrch), " and ")
	if done.verb == "block" {
		lift := "way back: run `lym peer block " + done.peer + " --remove`"
		if again != "" {
			lift += ", and once " + done.peer + " is linked again " + again
		}
		return lift + outsideShell + "; " + linkAgainOverSSH
	}
	switch {
	case again != "":
		return "way back: once " + done.peer + " is linked again, run " + again + outsideShell
	case record.FarmAll:
		return done.peer + " is served again once it is learned"
	}
	return ""
}
