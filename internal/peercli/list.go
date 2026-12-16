// list.go runs `lym peer list`: the peers with their link state, and the hub's peers that no approval covers.

package peercli

import (
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/peerengine"
)

// unlinkedWayForward is the steps that make a machine a peer, ended with the one that carries them to its farm user.
const unlinkedWayForward = "way forward: the operator, from a shell outside any lym session, installs lym on that machine " +
	"and trusts the release key there with lym machine release trust, runs lym peer offer and lym peer approve on both machines, " +
	"and runs that machine's peer setup script"

// runList lists the peers of the record and returns the exit code.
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
	peers := make([]map[string]any, 0, len(record.Peers)+len(record.Revoked))
	for _, peer := range record.Peers {
		origins := make([]string, 0, len(peer.Hubs))
		for _, hub := range peer.Hubs {
			origins = append(origins, hub.Origin)
		}
		peers = append(peers, map[string]any{
			"name": peer.Name, "ssh": peer.SSH, "hubs": origins, "slots": peer.Slots, "link": "approved here",
		})
	}
	for _, revoked := range record.Revoked {
		// A peer approved again keeps its entry, which holds its ports back, and is listed as approved alone.
		if slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == revoked.Name }) {
			continue
		}
		peers = append(peers, map[string]any{
			"name": revoked.Name, "link": "revoked, its key kept until the peer setup script reruns",
		})
	}
	result := map[string]any{"peers": peers}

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
	hubEndpoint, hubParsed := farmcore.ParseDestination(hub.SSH)
	matches := 0
	var ownUserMatches []string
	for _, peer := range record.Peers {
		endpoint, parsed := farmcore.ParseDestination(peer.SSH)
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
