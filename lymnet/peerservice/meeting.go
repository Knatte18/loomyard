// meeting.go keeps the record of the machines the peer service has met, whether a link to each is open and why not.

package peerservice

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

// unlinkedCap is the most machines with no entry in the peer record whose cause is kept.
const unlinkedCap = 64

// Why a meeting opened no link.
const (
	// CauseBlocked means this machine blocks the other.
	CauseBlocked = "blocked on this machine"
	// CauseNameHeld means this machine holds the other's name under another key.
	CauseNameHeld = "its name is held here under another key"
	// CauseFull means this machine holds all the peers it can.
	CauseFull = "turned away: this machine holds 64 peers"
	// CauseUnlearned means this machine's tailnet status does not vouch for the other.
	CauseUnlearned = "this machine's tailnet status does not list it"
	// CauseBlockedBy means the other machine blocks this one.
	CauseBlockedBy = "it blocks this machine"
	// CausePeerNameHeld means the other machine holds this machine's name under another key.
	CausePeerNameHeld = "it holds this machine's name under another key"
	// CausePeerFull means the other machine holds all the peers it can.
	CausePeerFull = "it holds 64 peers and takes no more"
	// CausePeerUnlearned means the other machine has not learned this one.
	CausePeerUnlearned = "it has not learned this machine yet"
	// CauseSSHRefused means the other machine's SSH login or host key was turned down.
	CauseSSHRefused = "the SSH login there was refused"
	// CauseUnlearnedOverSSH means the other side of an SSH session proved a key the record holds no peer of that login for.
	CauseUnlearnedOverSSH = "this machine holds no SSH link for the key it proved"
)

// Meeting is what the peer service last learned of one machine it met.
type Meeting struct {
	// Machine is the machine's name.
	Machine string `json:"machine"`
	// PublicKey is the public key the machine proved.
	PublicKey string `json:"public_key"`
	// Met is when the two services last opened or closed a connection.
	Met time.Time `json:"met"`
	// Linked says a link to the machine is open.
	Linked bool `json:"linked"`
	// SSH says the open link runs over an SSH login.
	SSH bool `json:"ssh,omitempty"`
	// Relay is the name of the peer the open link passes through, empty for none.
	Relay string `json:"relay,omitempty"`
	// Mail says the open link carries letters between the orchs of the two machines.
	Mail bool `json:"mail,omitempty"`
	// Cause is why no link stands after the last connection, empty when nothing bars one.
	Cause string `json:"cause,omitempty"`
}

// MailMachines returns the machines of meetings that an open link carries letters to, between the orchs of both machines.
// It is the one rule that tells those machines.
func MailMachines(meetings []Meeting) map[string]bool {
	machines := map[string]bool{}
	for _, meeting := range meetings {
		if meeting.Linked && meeting.Mail {
			machines[meeting.Machine] = true
		}
	}
	return machines
}

// AwayRelays returns the relays of a peer this machine reaches through relays alone, while none of them is linked.
// It returns none for a peer that is linked, that has a way of its own or that a relay still reaches.
func AwayRelays(peer peerengine.Peer, meetings []Meeting) []string {
	linked := func(name string) bool {
		return slices.ContainsFunc(meetings, func(meeting Meeting) bool { return meeting.Machine == name && meeting.Linked })
	}
	if !peer.RelayedAlone() || linked(peer.Name) || slices.ContainsFunc(peer.Via, linked) {
		return nil
	}
	return peer.Via
}

// RelayAwayCause returns why no run reaches the machine called peer while relays, its only ways there, are away.
// It names the way forward, and is empty for no relay.
func RelayAwayCause(peer string, relays []string) string {
	if len(relays) == 0 {
		return ""
	}
	verb := "is"
	if len(relays) > 1 {
		verb = "are"
	}
	names := strings.Join(relays, " and ")
	return peer + " is reached only through " + names + ", which " + verb + " away; " +
		"way forward: see that lym runs on " + names + " and that this machine reaches it"
}

// meetingState is the record file's content.
type meetingState struct {
	Meetings []Meeting `json:"meetings"`
}

// meetingPaths returns the paths of the meeting record of dirs and of its lock.
func meetingPaths(dirs peerengine.Dirs) (path, lock string) {
	path = filepath.Join(dirs.State, netdirs.PeersDirName, netdirs.PeerServiceStateName)
	return path, path + ".lock"
}

// ReadMeetings returns the meetings recorded on dirs, one per machine, and none where no record exists.
func ReadMeetings(dirs peerengine.Dirs) ([]Meeting, error) {
	path, lock := meetingPaths(dirs)
	state, _, err := records.ReadJSON[meetingState](path, lock)
	if err != nil {
		return nil, fmt.Errorf("peerservice: read the meetings: %w", err)
	}
	return state.Meetings, nil
}

// RecordMeeting records meeting on dirs, in place of the earlier one of the same machine.
// Of the meetings with a cause whose machine the peer record holds no entry for,
// only the newest are kept, up to a fixed cap.
func RecordMeeting(dirs peerengine.Dirs, meeting Meeting) error {
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return err
	}
	unlinked := func(held Meeting) bool {
		return held.Cause != "" && !slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool { return peer.Name == held.Machine })
	}
	path, lock := meetingPaths(dirs)
	err = records.UpdateJSON(path, lock, func(state meetingState, _ bool) (meetingState, error) {
		state.Meetings = slices.DeleteFunc(state.Meetings, func(earlier Meeting) bool { return earlier.Machine == meeting.Machine })
		state.Meetings = append(state.Meetings, meeting)
		excess := -unlinkedCap
		for _, held := range state.Meetings {
			if unlinked(held) {
				excess++
			}
		}
		state.Meetings = slices.DeleteFunc(state.Meetings, func(held Meeting) bool {
			if excess <= 0 || !unlinked(held) {
				return false
			}
			excess--
			return true
		})
		return state, nil
	})
	if err != nil {
		return fmt.Errorf("peerservice: record the meeting of %s: %w", meeting.Machine, err)
	}
	return nil
}

// recordNoneLinked records every meeting on dirs as one with no open link.
// A meeting that was linked keeps when it was, and keeps its cause only when that is a block on either machine.
// Every other meeting stays as it is.
// The caller must hold no link open.
func recordNoneLinked(dirs peerengine.Dirs) error {
	meetings, err := ReadMeetings(dirs)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(meetings, func(meeting Meeting) bool { return meeting.Linked }) {
		return nil
	}
	path, lock := meetingPaths(dirs)
	err = records.UpdateJSON(path, lock, func(state meetingState, _ bool) (meetingState, error) {
		for i := range state.Meetings {
			meeting := &state.Meetings[i]
			if !meeting.Linked {
				continue
			}
			meeting.Linked, meeting.SSH, meeting.Relay, meeting.Mail = false, false, "", false
			if meeting.Cause != CauseBlocked && meeting.Cause != CauseBlockedBy {
				meeting.Cause = ""
			}
		}
		return state, nil
	})
	if err != nil {
		return fmt.Errorf("peerservice: record that no link is open: %w", err)
	}
	return nil
}

// causeOfOurs returns why this machine opens no link to a machine it gave verdict.
func causeOfOurs(verdict peerengine.LearnVerdict) string {
	switch verdict {
	case peerengine.LearnBlockedKey, peerengine.LearnBlocked:
		return CauseBlocked
	case peerengine.LearnNameHeld:
		return CauseNameHeld
	case peerengine.LearnFull:
		return CauseFull
	case peerengine.LearnUnlearned:
		return CauseUnlearned
	}
	panic(fmt.Sprintf("peerservice: the verdict %d refuses no machine", verdict))
}

// causeOfTheirs returns why the other machine's refusal opens no link.
// A refusal this build does not know reads as the other not having learned this machine.
func causeOfTheirs(refusal string) string {
	switch refusal {
	case refusalBlocked:
		return CauseBlockedBy
	case refusalNameHeld:
		return CausePeerNameHeld
	case refusalFull:
		return CausePeerFull
	}
	return CausePeerUnlearned
}
