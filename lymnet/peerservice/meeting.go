// meeting.go keeps the record of the peers the peer service has met and whether a link to each is open.

package peerservice

import (
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

// Meeting is what the peer service last learned of one peer it met.
type Meeting struct {
	// Machine is the peer's machine name.
	Machine string `json:"machine"`
	// PublicKey is the public key the peer's offer named.
	PublicKey string `json:"public_key"`
	// Met is when the two services last opened or closed a connection.
	Met time.Time `json:"met"`
	// Approves says the peer approves this machine.
	Approves bool `json:"approves"`
	// Linked says a link to the peer is open.
	Linked bool `json:"linked"`
	// Mail says the open link carries letters between the orchs of the two machines.
	Mail bool `json:"mail,omitempty"`
}

// MailMachines returns the machines of meetings that an open link carries letters to, between the orchs of both machines.
// It is the one rule by which a reader of the record tells those machines.
func MailMachines(meetings []Meeting) map[string]bool {
	machines := map[string]bool{}
	for _, meeting := range meetings {
		if meeting.Linked && meeting.Mail {
			machines[meeting.Machine] = true
		}
	}
	return machines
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
func RecordMeeting(dirs peerengine.Dirs, meeting Meeting) error {
	path, lock := meetingPaths(dirs)
	err := records.UpdateJSON(path, lock, func(state meetingState, _ bool) (meetingState, error) {
		state.Meetings = slices.DeleteFunc(state.Meetings, func(earlier Meeting) bool { return earlier.Machine == meeting.Machine })
		state.Meetings = append(state.Meetings, meeting)
		return state, nil
	})
	if err != nil {
		return fmt.Errorf("peerservice: record the meeting of %s: %w", meeting.Machine, err)
	}
	return nil
}
