// runs.go words, for one peer of `lym peer list`, whether tier runs may pass to it and from it.
// It also holds the causes and commands that the list's lines share.

package peercli

import (
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/sshdest"
)

const (
	// runsPossible is what a direction of runs reads as when nothing bars it.
	runsPossible = "possible"
	// sendJoinCommand is the command that gives a machine the send half of the role.
	sendJoinCommand = "lym peer join --send"
	// operatorRuns opens a way forward in which the operator runs a command.
	operatorRuns = "; way forward: the operator, from a shell outside any lym session, runs "
)

// unblockCommand returns the command that lifts a block of machine.
func unblockCommand(machine string) string {
	return "lym peer block " + machine + " --remove"
}

// peerRuns returns whether tier runs may go from this machine, called machine, to peer, and from peer to this machine.
// Each is "possible", or what bars it with the way forward.
// meeting is what was last learned of the link to peer, the zero Meeting when nothing was.
// relayAway is why no relay leads to peer, empty when that is not what keeps it away.
func peerRuns(record peerengine.Record, peer peerengine.Peer, meeting peerservice.Meeting, relayAway, machine string) (sendsThere, runsHere string) {
	barredByLink := linkBar(peer, meeting, relayAway, machine)
	switch {
	case !record.Send:
		sendsThere = "this machine joined with no leave to send" + operatorRuns + "`" + sendJoinCommand + "` on this machine"
	case !peer.Farms:
		sendsThere = peer.Name + " runs no tier run for this machine" + operatorRuns + "`" + peerengine.FarmForCommand(nil, machine) +
			"` on " + peer.Name + ", keeping the names it covers already in the list, since the flag replaces it"
	case peer.BlockedBy:
		sendsThere = peer.Name + " blocks this machine" + operatorRuns + "`" + unblockCommand(machine) + "` on " + peer.Name
	default:
		sendsThere = barredByLink
	}
	switch {
	case !record.FarmsFor(peer.Name):
		var covered []string
		for _, held := range record.Peers {
			if record.FarmsFor(held.Name) {
				covered = append(covered, held.Name)
			}
		}
		runsHere = "this machine runs no tier run for " + peer.Name + operatorRuns + "`" +
			peerengine.FarmForCommand(covered, peer.Name) + "` on this machine"
	case !peer.Sends:
		runsHere = peer.Name + " joined with no leave to send" + operatorRuns + "`" + sendJoinCommand + "` on " + peer.Name
	default:
		runsHere = barredByLink
	}
	return sendsThere, runsHere
}

// linkBar returns why the link to peer lets no run pass either way, with the way forward, or "possible" when it does.
// relayAway is why no relay leads to peer, and machine is this machine's name.
func linkBar(peer peerengine.Peer, meeting peerservice.Meeting, relayAway, machine string) string {
	switch {
	case !meeting.Linked && relayAway != "":
		return relayAway
	case !meeting.Linked && peer.SSHLink != (peerengine.SSHLink{}) && meeting.Cause != "":
		return peer.Name + " is away: " + linkCause(peer, meeting.Cause, machine)
	case !meeting.Linked:
		return peer.Name + " is away; way forward: see that its lym runs there"
	}
	return runsPossible
}

// linkCause returns why no link stands with peer for cause, with the way forward where the operator has one.
// machine is this machine's name.
func linkCause(peer peerengine.Peer, cause, machine string) string {
	if cause == peerservice.CauseSSHRefused {
		again := "`lym peer join --ssh " + peer.SSHLink.Destination + "`"
		if peer.SSHLink.HostKey != "" && peerservice.AtLocalAddress(peer.SSHLink.Destination) {
			named := peer.Name
			if endpoint, ok := sshdest.Parse(peer.SSHLink.Destination); ok {
				named = endpoint.User + "@" + peer.Name
			}
			again = "`lym peer join " + named + "`, or " + again + " where " + peer.Name + " is not found"
		}
		return cause + ", likely after a block or a forget of " + machine + " there" + operatorRuns + again
	}
	return causeText(cause, peer.Name, machine)
}
