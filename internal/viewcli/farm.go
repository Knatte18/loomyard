// farm.go reads what a hub's farm panel shows: the prime's farm settings and this machine's farm machines and peers.
// It also reads what this machine runs for its peers.

package viewcli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// farmOf returns the reader of the farm facts of the hub whose prime is prime.
// It reads the farm machine records under the per-user lym state directory stateDir.
func farmOf(prime *lymcwd.Location, stateDir string) func() (hubview.FarmFacts, error) {
	return func() (hubview.FarmFacts, error) { return readFarm(prime, stateDir) }
}

// peerRunsOf returns the reader of what this machine's farm server runs for its peers, in either serving mode.
func peerRunsOf(stateDir string) func() ([]farmserve.PeerRun, error) {
	return func() ([]farmserve.PeerRun, error) {
		status, err := farmserve.ReadPeerStatus(farmserve.StatusDirs(stateDir)...)
		return status.Runs, err
	}
}

// servesText words how a peer that farms for this machine serves the runs sent to it.
var servesText = map[peerengine.Mode]string{
	peerengine.ModeFarmUser: "farms for this machine as its farm user",
	peerengine.ModeOwnUser:  "farms for this machine as its own user",
	peerengine.ModeNone:     "serves no peer",
}

// linkText words whether the link of meeting is open, and which way it goes.
func linkText(meeting peerservice.Meeting) string {
	switch {
	case !meeting.Linked:
		return "not linked now"
	case meeting.Relay != "":
		return "linked through " + meeting.Relay
	case meeting.SSH:
		return "linked directly over SSH"
	}
	return "linked directly"
}

// setLink fills in what row shows of the link to peer, from the last meeting with each machine.
func setLink(row *hubview.FarmPeerRow, peer peerengine.Peer, meetings []peerservice.Meeting) {
	var meeting peerservice.Meeting
	if at := slices.IndexFunc(meetings, func(met peerservice.Meeting) bool { return met.Machine == peer.Name }); at >= 0 {
		meeting = meetings[at]
	}
	row.Link, row.Linked, row.Mail = linkText(meeting), meeting.Linked, peerservice.MailMachines(meetings)[peer.Name]
	switch {
	case meeting.Linked:
	case meeting.Cause != "":
		row.LinkCause = meeting.Cause
	case peer.BlockedBy:
		row.LinkCause = peerservice.CauseBlockedBy
	default:
		row.LinkCause = peerservice.RelayAwayCause(peer.Name, peerservice.AwayRelays(peer, meetings))
	}
}

// readPeers returns a row for each peer of the machine's record under stateDir, and the machine's pool of run slots.
// A record that has not joined has no peer, and the pool is 0 while there is none.
// Links that do not read are linksErr, which comes with the rows, and the rows then say nothing of them.
func readPeers(stateDir string) (rows []hubview.FarmPeerRow, slots int, linksErr, err error) {
	dirs := peerengine.Dirs{
		State: stateDir, PolicyFile: filepath.Join(lymdirs.FarmPolicyDir, lymdirs.FarmPolicyFileName),
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return nil, 0, nil, err
	}
	if !record.Joined {
		return nil, 0, nil, nil
	}
	meetings, linksErr := peerservice.ReadMeetings(dirs)
	for _, peer := range record.Peers {
		serves := "does not farm for this machine"
		if peer.Farms {
			serves = servesText[peer.Mode]
		}
		runsHere := record.FarmsFor(peer.Name)
		row := hubview.FarmPeerRow{Name: peer.Name, Serves: serves, RunsHere: runsHere, SendsHere: runsHere && peer.Sends}
		if linksErr == nil {
			setLink(&row, peer, meetings)
		}
		rows = append(rows, row)
	}
	return rows, record.Pool(time.Now()), linksErr, nil
}

// readFarm reads the farm settings of the hub whose prime is prime and every farm machine and peer under stateDir.
// On a machine with no farm machine it reads the peers alone.
// A machine whose record or throttle record does not read carries its cause.
// Overrides, peers and links that do not read carry their cause too, so the hub's switches still show.
func readFarm(prime *lymcwd.Location, stateDir string) (hubview.FarmFacts, error) {
	var facts hubview.FarmFacts
	rows, slots, linksErr, err := readPeers(stateDir)
	facts.Peers, facts.Slots = rows, slots
	if err != nil {
		facts.PeersCause = oneLine(err)
	}
	if linksErr != nil {
		facts.LinksCause = oneLine(linksErr)
	}
	machines, err := gatecli.FarmMachines(stateDir, prime.HubPath)
	if err != nil {
		return facts, err
	}
	if len(machines) == 0 {
		return facts, nil
	}
	config, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return facts, fmt.Errorf("read the gate config: %w", err)
	}
	facts.Enabled, facts.Storage = config.Farm.Enabled, string(config.Farm.Storage)
	chain, err := hubgeom.TaskSettingChain(prime, prime.WorktreeName)
	if err != nil {
		return facts, err
	}
	if facts.GateHost, err = dobbyengine.LookupGateHost(chain); err != nil {
		return facts, err
	}
	if facts.Overrides, err = readGateHostOverrides(prime); err != nil {
		facts.OverridesCause = strings.ReplaceAll(err.Error(), "\n", " ")
	}
	now := time.Now()
	for _, machine := range machines {
		row := hubview.FarmMachineRow{
			Name: machine.Name, SSHAddress: machine.SSHAddress,
			Paired: machine.PairedWithHub, RecordCause: machine.RecordCause,
		}
		if machine.PairedWithHub {
			throttle, err := gateslot.ReadFarmThrottle(machine.Dir)
			switch {
			case err != nil:
				row.Cause = strings.ReplaceAll(err.Error(), "\n", " ")
			case throttle.On(now):
				row.ThrottledUntil = throttle.Until
			}
		}
		facts.Machines = append(facts.Machines, row)
	}
	return facts, nil
}

// readGateHostOverrides returns where tier runs go for the local beams and board tasks of the hub.
// It holds only those whose own setting overrides the prime's.
func readGateHostOverrides(prime *lymcwd.Location) (map[string]string, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	beams, err := hubgeom.DobbyStart(prime).Beams()
	if err != nil {
		return nil, fmt.Errorf("list the local beams: %w", err)
	}
	var slugs []string
	for _, beam := range beams {
		slugs = append(slugs, beam.Slug)
	}
	for _, task := range tasks {
		slugs = append(slugs, task.Slug)
	}
	slices.Sort(slugs)
	var places []dobbyengine.TaskSettingPlace
	for _, slug := range slices.Compact(slugs) {
		chain, err := hubgeom.TaskSettingChainFromBoard(prime, tasks, slug)
		if err != nil {
			return nil, err
		}
		places = append(places, chain.Places[0])
	}
	overrides, err := dobbyengine.GateHostOverrides(places)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, override := range overrides {
		values[override.Name] = override.Value
	}
	return values, nil
}
