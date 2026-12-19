// list.go runs `lym peer list`: the peers with their link state and the rows kept off.
// It names the hub's peers no approval covers.
// It also names the hubs and beams that keep-off does not move.

package peercli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/sshdest"
)

// unlinkedWayForward is the steps that make a machine a peer, in the order they run.
const unlinkedWayForward = "way forward: the operator, from a shell outside any lym session, installs lym on that machine " +
	"and runs `lym peer start` on it and the root steps it prints; discovery on a shared tailnet then records each machine's offer, " +
	"and `lym peer approve <machine>` on both approves it, or else `lym peer offer` on each and `lym peer approve --offer` " +
	"with its token on the other"

// runList lists the peers of the record and returns the exit code.
// Each approved peer carries the peer service's meeting record's `linked` and `mail` state, both false with no meeting;
// a record that does not read is named under `meetings_error`.
// Run inside a hub, it also names the gate.farm.peers entries and the gate.farm.ssh that no approved peer covers.
func runList(out io.Writer, d deps, cwd string) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "list", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "list", err.Error())
	}
	result := map[string]any{"kept_off": keptOffOf(record)}
	meetings, err := peerservice.ReadMeetings(dirs)
	if err != nil {
		result["meetings_error"] = err.Error() + "; way forward: fix what it names, then run lym peer list again"
	}
	peers := make([]map[string]any, 0, len(record.Peers)+len(record.Revoked))
	for _, peer := range record.Peers {
		origins := make([]string, 0, len(peer.Hubs))
		for _, hub := range peer.Hubs {
			origins = append(origins, hub.Origin)
		}
		var meeting peerservice.Meeting
		if at := slices.IndexFunc(meetings, func(met peerservice.Meeting) bool { return met.Machine == peer.Name }); at >= 0 {
			meeting = meetings[at]
		}
		peers = append(peers, map[string]any{
			"name": peer.Name, "ssh": peer.SSH, "hubs": origins, "slots": peer.Slots, "link": "approved here",
			"linked": meeting.Linked, "mail": meeting.Mail,
		})
	}
	for _, revoked := range record.Revoked {
		// A peer approved again keeps its entry, which holds its ports back, and is listed as approved alone.
		if slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == revoked.Name }) {
			continue
		}
		peers = append(peers, map[string]any{
			"name": revoked.Name, "link": "revoked, its ports parked until this machine's next boot",
		})
	}
	result["peers"] = peers
	lacking, err := lackingRootSteps(d, dirs, record, true)
	if err != nil {
		result["root_steps_error"] = err.Error() + "; " + startWayForward
	}
	if len(lacking) > 0 {
		lines := rootStepLines(lacking)
		for i := range lines {
			lines[i] += "; " + startWayForward
		}
		result["root_steps"] = lines
	}

	if len(record.KeptOff) > 0 {
		machine, err := d.machine()
		if err != nil {
			return outputErr(out, "list", err.Error()+"; way forward: set the name with lym machine name <name>")
		}
		stays, err := d.keptOffStays(record, machine)
		if err != nil {
			result["keep_off_does_not_move_error"] = err.Error() + "; way forward: fix what the error names, then run lym peer list again"
		}
		if len(stays) > 0 {
			result["keep_off_does_not_move"] = stays
		}
	}

	hub, inHub, err := d.hubFarm(cwd)
	if err != nil {
		result["hub_config_error"] = err.Error() + "; way forward: fix the key it names with lym config gate from the prime"
	}
	if inHub && err == nil {
		machine, err := d.machine()
		if err != nil {
			return outputErr(out, "list", err.Error()+"; way forward: set the name with lym machine name <name>")
		}
		if unlinked := unlinkedHubPeers(record, hub, machine); len(unlinked) > 0 {
			result["unlinked"] = unlinked
		}
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// keptOffStays returns one line for each hub and beam whose gate runs stay on this machine though its row is kept off.
// A hub whose row record keeps off stays when it has no farm to send a run to,
// and its line names the one cause that holds with its way forward.
// A beam, or the root, of any other such hub stays when its beam.gate_host is local.
// A hub whose beams cannot be read adds an error and leaves the other hubs listed.
func (d deps) keptOffStays(record peerengine.Record, machine string) ([]string, error) {
	hubs, err := d.liveHubs()
	if err != nil {
		return nil, err
	}
	entries := make([]farmcore.PeerEntry, len(record.Peers))
	for i, peer := range record.Peers {
		entries[i] = farmcore.PeerEntry{Name: peer.Name, Destination: peer.SSH, OwnUser: peer.Mode == peerengine.ModeOwnUser}
	}
	var lines []string
	var failures []error
	for _, hub := range hubs {
		if !farmcore.KeptOff(record.KeptOff, hub.Scoper) {
			continue
		}
		choice := farmcore.ChoosePeer(farmcore.PeerFacts{
			Machine: machine, FarmUser: lymdirs.FarmUserName, Peers: hub.Peers, SSH: hub.SSH, Entries: entries,
		})
		if cause := noFarmCause(hub, choice); cause != "" {
			lines = append(lines, "hub "+hub.Shortname+": its gate runs stay on this machine, which keeps its row "+hub.Scoper+
				" off, since "+cause)
			continue
		}
		beams, err := d.localBeams(hub.Prime)
		if err != nil {
			failures = append(failures, fmt.Errorf("read the beams of hub %s: %w", hub.Shortname, err))
			continue
		}
		for _, slug := range beams {
			subject := "beam " + slug
			if slug == "" {
				subject = "the root"
			}
			lines = append(lines, subject+" of hub "+hub.Shortname+": its gate runs stay on this machine, which keeps its row "+
				hub.Scoper+" off, since "+beamGateHostKeyName+" is local; way forward: set "+beamGateHostKeyName+
				" to auto, farm or farm-first for it")
		}
	}
	return lines, errors.Join(failures...)
}

// noFarmCause returns why hub has no farm to send a gate run to, with its way forward, or "" when it has one.
// choice is the peer choice of hub over this machine's approved peers.
func noFarmCause(hub linkedHub, choice farmcore.PeerChoice) string {
	switch {
	case !hub.Enabled:
		return gateslot.FarmEnabledKeyName() + " is off; way forward: from the prime of the hub, run `lym config gate --set " +
			gateslot.FarmEnabledKey + "=true`"
	case hub.Listen == "":
		return gateslot.FarmListenKeyName() + " is empty; way forward: from the prime of the hub, set it to the address its farm listener binds"
	case !hub.FarmLanguage:
		return "its language row " + hub.Scoper + " names no farm language; way forward: set gate.scoper of the hub to a row that names one"
	}
	switch choice.Bar {
	case farmcore.PeerNoneApproved:
		return "this machine approves no peer; " + unlinkedWayForward
	case farmcore.PeerSSHUnmatched:
		return gateslot.FarmSSHKeyName() + " matches no one approved peer by user, host and port, and " + gateslot.FarmPeersKeyName() +
			" is unset; way forward: set " + gateslot.FarmPeersKeyName() + " from the prime to the peers the hub's runs may go to"
	case farmcore.PeerUnlisted:
		return gateslot.FarmPeersKeyName() + " names no peer this machine approves; way forward: add an approved peer to it from the prime, " +
			"or approve a listed one with lym peer approve"
	case farmcore.PeerUnreachable:
		return "no approved peer the hub lists takes a connection; " + unlinkedWayForward
	}
	return ""
}

// beamGateHostKeyName is the full name of the beam setting that places a beam's gate runs.
var beamGateHostKeyName = configengine.KeyName(beamsetting.Module, beamsetting.GateHostKey)

// localBeamsOf returns the slugs of the beams of the hub with the given prime whose beam.gate_host is local.
// The prime's own setting comes first under the empty slug, which stands for the hub's root.
func localBeamsOf(prime *lymcwd.Location) ([]string, error) {
	beams, err := hubgeom.DobbyStart(prime).Beams()
	if err != nil {
		return nil, fmt.Errorf("list the local beams: %w", err)
	}
	slugs := []string{""}
	for _, beam := range beams {
		slugs = append(slugs, beam.Slug)
	}
	var local []string
	for _, slug := range slugs {
		chain, err := hubgeom.TaskSettingChain(prime, slug)
		if err != nil {
			return nil, err
		}
		host, err := dobbyengine.LookupGateHost(chain)
		if err != nil {
			return nil, err
		}
		if host == beamsetting.GateHostLocal {
			local = append(local, slug)
		}
	}
	return local, nil
}

// unlinkedHubPeers returns one line for each gate.farm.peers entry other than machine that no approved peer holds.
// It adds one line for a gate.farm.ssh that no approved peer matches by user, host and port,
// or that several match while gate.farm.peers names none, since the hub then has no peer.
// A peer that serves as its own user counts as a match only when gate.farm.peers names it.
// It dials in, so that list alone links it.
func unlinkedHubPeers(record peerengine.Record, hub hubFarm, machine string) []string {
	var lines []string
	for _, name := range hub.Peers {
		if name == machine {
			continue
		}
		if !slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == name }) {
			lines = append(lines, gateslot.FarmPeersKeyName()+" names "+name+", which no approved peer matches; "+unlinkedWayForward)
		}
	}
	if hub.SSH == "" {
		return lines
	}
	hubEndpoint, hubParsed := sshdest.Parse(hub.SSH)
	matches := 0
	var ownUserMatches []string
	for _, peer := range record.Peers {
		endpoint, parsed := sshdest.Parse(peer.SSH)
		if !hubParsed || !parsed || endpoint != hubEndpoint {
			continue
		}
		if peer.Mode == peerengine.ModeOwnUser && !slices.Contains(hub.Peers, peer.Name) {
			ownUserMatches = append(ownUserMatches, peer.Name)
			continue
		}
		matches++
	}
	switch {
	case matches == 0 && len(ownUserMatches) > 0:
		lines = append(lines, gateslot.FarmSSHKeyName()+" "+hub.SSH+" matches "+strings.Join(ownUserMatches, ", ")+
			", which serves as its own user and is linked to a hub by "+gateslot.FarmPeersKeyName()+" alone; "+
			"way forward: set "+gateslot.FarmPeersKeyName()+" from the prime to name it")
	case matches == 0:
		lines = append(lines, gateslot.FarmSSHKeyName()+" "+hub.SSH+" matches no approved peer by user, host and port; "+unlinkedWayForward)
	case matches > 1 && len(hub.Peers) == 0:
		lines = append(lines, gateslot.FarmSSHKeyName()+" "+hub.SSH+" matches several approved peers by user, host and port; "+
			"way forward: set "+gateslot.FarmPeersKeyName()+" from the prime to the peers the hub's runs may go to")
	}
	return lines
}
