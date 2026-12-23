// list.go runs `lym peer list`: this machine's role, its peers with their links and possible runs, and the rows kept off.
// It names the hub's peers that are not linked.
// It also names the hubs and beams that keep-off does not move.

package peercli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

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
	"github.com/Knatte18/lymnet/tailnet"
)

// unlinkedWayForward is the steps that make a machine a peer, in the order they run.
const unlinkedWayForward = "way forward: the operator, from a shell outside any lym session, installs lym on that machine " +
	"and runs `lym peer join` on it and the root steps it prints; two joined machines then link by themselves, " +
	"when both are untagged nodes of one tailnet user"

// runList lists whether this machine joined, its role, pool, blocks and kept-off rows, and the peers of the record.
// It returns the exit code.
// A machine that has not joined lists no peer of its record, and its role names the approvals an earlier build left.
// Each peer carries what it says of its role, its link as `tailnet`, `ssh` or `away`, and the runs possible each way.
// It carries the meeting record's `linked` and `mail` state too, both false with no meeting.
// A record of meetings that does not read is named under `meetings_error`.
// A peer with no open link, and a machine that was refused one, carries why.
// Run inside a hub, it also names the gate.farm.peers entries and the gate.farm.ssh that no linked peer covers.
func runList(out io.Writer, d deps, cwd string) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "list", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "list", err.Error())
	}
	role := roleText(record)
	var joinedPeers []peerengine.Peer
	if record.Joined {
		joinedPeers = record.Peers
	} else if len(record.Peers) > 0 {
		names := make([]string, len(record.Peers))
		for i, peer := range record.Peers {
			names[i] = peer.Name
		}
		role += "; approvals an earlier build left, which that join drops: " + strings.Join(names, ", ")
	}
	blocks := make([]string, len(record.Blocked))
	for i, held := range record.Blocked {
		blocks[i] = held.Name + ": `" + unblockCommand(held.Name) + "` lifts it"
	}
	result := map[string]any{
		"joined": record.Joined, "role": role, "slots": record.Slots, "blocked": blocks, "kept_off": keptOffOf(record),
	}
	if _, inWSL := d.wsl(); inWSL && record.Joined && !d.ownTailscale() {
		if _, err := tailnet.ReadFeed(dirs.TailnetFeedPath(), time.Now()); err != nil {
			result["status_feed"] = err.Error() + "; " + peerservice.FeedWayForward(record.Mode == peerengine.ModeOwnUser)
		}
	}
	meetings, err := peerservice.ReadMeetings(dirs)
	if err != nil {
		result["meetings_error"] = err.Error() + "; way forward: fix what it names, then run lym peer list again"
	}
	self, err := d.machine()
	if err != nil {
		self = "<this machine>"
	}
	peers := make([]map[string]any, 0, len(record.Peers)+len(record.Revoked))
	linked := func(name string) bool {
		return slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == name })
	}
	blocked := func(name string) bool {
		return slices.ContainsFunc(record.Blocked, func(held peerengine.BlockedPeer) bool { return held.Name == name })
	}
	for _, peer := range joinedPeers {
		origins := make([]string, 0, len(peer.Hubs))
		for _, hub := range peer.Hubs {
			origins = append(origins, hub.Origin)
		}
		var meeting peerservice.Meeting
		if at := slices.IndexFunc(meetings, func(met peerservice.Meeting) bool { return met.Machine == peer.Name }); at >= 0 {
			meeting = meetings[at]
		}
		link := "tailnet"
		switch {
		case !meeting.Linked:
			link = "away"
		case peer.SSHOnly(), meeting.SSH:
			link = "ssh"
		}
		sendsThere, runsHere := peerRuns(record, peer, meeting, self)
		row := map[string]any{
			"name": peer.Name, "ssh": peer.SSH, "hubs": origins, "link": link,
			"sends": peer.Sends, "farms": peer.Farms, "linked": meeting.Linked, "mail": meeting.Mail,
			"runs_there": sendsThere, "runs_here": runsHere,
		}
		cause := meeting.Cause
		if cause == "" && peer.BlockedBy {
			cause = peerservice.CauseBlockedBy
		}
		if cause != "" {
			row["cause"] = linkCause(peer, cause, self)
		}
		if note := unboundNote(record, peer); note != "" {
			row["unbound"] = note
		}
		peers = append(peers, row)
	}
	for _, revoked := range record.Revoked {
		// A peer linked again keeps its entry, which holds its ports back, and is listed as linked alone.
		if linked(revoked.Name) || blocked(revoked.Name) {
			continue
		}
		peers = append(peers, map[string]any{
			"name": revoked.Name, "link": "dropped, its ports parked until this machine's next boot",
		})
	}
	for _, meeting := range meetings {
		if meeting.Cause == "" || linked(meeting.Machine) || blocked(meeting.Machine) {
			continue
		}
		peers = append(peers, map[string]any{
			"name": meeting.Machine, "link": "none", "cause": causeText(meeting.Cause, meeting.Machine, self),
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

// causeText returns why no link stands with peer, with the way forward where the operator has one.
// self is this machine's name.
func causeText(cause, peer, self string) string {
	switch cause {
	case peerservice.CauseNameHeld:
		return cause + operatorRuns + "`lym peer forget " + peer + "` here if that machine was reinstalled"
	case peerservice.CauseFull:
		return cause + operatorRuns + "`lym peer block <machine>` here, or `lym peer leave` on a machine no longer used"
	case peerservice.CausePeerNameHeld:
		return cause + operatorRuns + "`lym peer forget " + self + "` on " + peer
	case peerservice.CausePeerFull:
		return cause + operatorRuns + "`lym peer block <machine>` on " + peer + ", or `lym peer leave` on a machine no longer used"
	case peerservice.CauseBlockedBy:
		return cause + operatorRuns + "`" + unblockCommand(self) + "` on " + peer
	}
	return cause
}

// unboundNote returns which flags of the join peer lost with its earlier key.
// The note names the joins that name peer again, and is empty when peer lost none.
func unboundNote(record peerengine.Record, peer peerengine.Peer) string {
	joins := joinsNaming(record, peer.Name,
		slices.Contains(peer.Unbound, "--"+farmForFlag), slices.Contains(peer.Unbound, "--"+trustOrchFlag))
	if len(joins) == 0 {
		return ""
	}
	return "its key changed before any connection proved the earlier one, so " + strings.Join(peer.Unbound, " and ") +
		" no longer names it; way forward: the operator, from a shell outside any lym session, runs " + strings.Join(joins, " and ")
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
		entries[i] = farmcore.PeerEntry{
			Name: peer.Name, Destination: peer.SSH, OwnUser: peer.Mode == peerengine.ModeOwnUser, Farms: peer.Farms, BlockedBy: peer.BlockedBy,
			SSHOnly: peer.SSHOnly(),
		}
	}
	var lines []string
	var failures []error
	for _, hub := range hubs {
		if !farmcore.KeptOff(record.KeptOff, hub.Scoper) {
			continue
		}
		choice := farmcore.ChoosePeer(farmcore.PeerFacts{
			Joined: record.Joined, Send: record.Send,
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
// choice is the peer choice of hub over this machine's linked peers.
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
	case farmcore.PeerNotJoined:
		return "this machine has not joined; way forward: the operator runs `lym peer join` on this machine " +
			"from a shell outside any lym session"
	case farmcore.PeerNotSending:
		return "this machine joined with no leave to send; way forward: the operator runs `" + sendJoinCommand + "` " +
			"on this machine from a shell outside any lym session"
	case farmcore.PeerNoneLinked:
		return "this machine is linked with no peer; " + unlinkedWayForward
	case farmcore.PeerSSHUnmatched:
		return gateslot.FarmSSHKeyName() + " matches no one linked peer by user, host and port, and " + gateslot.FarmPeersKeyName() +
			" is unset; way forward: set " + gateslot.FarmPeersKeyName() + " from the prime to the peers the hub's runs may go to"
	case farmcore.PeerUnlisted:
		return gateslot.FarmPeersKeyName() + " names no peer this machine is linked with; way forward: add a linked peer " +
			"to it from the prime, or have the operator run `lym peer join` on a listed one from a shell outside any lym session"
	case farmcore.PeerUnreachable:
		return "no linked peer the hub lists names a farm-user destination; way forward: the operator, from a shell outside any " +
			"lym session, runs `lym peer start` on that machine and the root steps it prints, or `lym peer join --own-user` there " +
			"and names that machine in " + gateslot.FarmPeersKeyName() + " here"
	case farmcore.PeerNotFarming:
		return "no linked peer the hub lists runs tier runs for this machine (" + strings.Join(choice.NotFarming, ", ") +
			"); way forward: the operator, from a shell outside any lym session, runs `" + peerengine.FarmForCommand(nil, choice.Machine) +
			"` on such a peer, keeping the names that peer covers already in the list, since the flag replaces it"
	case farmcore.PeerBlocksUs:
		return "every linked peer the hub lists blocks this machine (" + strings.Join(choice.Blocking, ", ") +
			")" + operatorRuns + "`" + unblockCommand(choice.Machine) + "` on such a peer"
	case farmcore.PeerSSHOnly:
		return "every linked peer the hub lists is linked over SSH alone (" + strings.Join(choice.SSHOnly, ", ") +
			"), and " + oneTailnetNeeded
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

// unlinkedHubPeers returns one line for each gate.farm.peers entry other than machine that no linked peer holds.
// It adds one line for a gate.farm.ssh that no linked peer matches by user, host and port,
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
			lines = append(lines, gateslot.FarmPeersKeyName()+" names "+name+", which no linked peer matches; "+unlinkedWayForward)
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
		lines = append(lines, gateslot.FarmSSHKeyName()+" "+hub.SSH+" matches no linked peer by user, host and port; "+unlinkedWayForward)
	case matches > 1 && len(hub.Peers) == 0:
		lines = append(lines, gateslot.FarmSSHKeyName()+" "+hub.SSH+" matches several linked peers by user, host and port; "+
			"way forward: set "+gateslot.FarmPeersKeyName()+" from the prime to the peers the hub's runs may go to")
	}
	return lines
}
