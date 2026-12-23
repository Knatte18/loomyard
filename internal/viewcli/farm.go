// farm.go reads what a hub's farm panel shows: the prime's farm settings and this machine's farm machines and peers.
// It also reads what this machine runs for its peers.

package viewcli

import (
	"fmt"
	"net"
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

// readPeers returns a row for each peer of the machine's record under stateDir, and the machine's pool of run slots.
// A record that has not joined has no peer, and the pool is 0 while there is none.
func readPeers(stateDir string) ([]hubview.FarmPeerRow, int, error) {
	record, err := peerengine.ReadRecord(peerengine.Dirs{
		State: stateDir, PolicyFile: filepath.Join(lymdirs.FarmPolicyDir, lymdirs.FarmPolicyFileName),
	})
	if err != nil {
		return nil, 0, err
	}
	if !record.Joined {
		return nil, 0, nil
	}
	var rows []hubview.FarmPeerRow
	for _, peer := range record.Peers {
		serves := "does not farm for this machine"
		if peer.Farms {
			serves = servesText[peer.Mode]
		}
		rows = append(rows, hubview.FarmPeerRow{Name: peer.Name, Serves: serves, RunsHere: record.FarmsFor(peer.Name)})
	}
	return rows, record.Pool(), nil
}

// readFarm reads the farm settings of the hub whose prime is prime and every farm machine and peer under stateDir.
// On a machine with no farm machine it reads the peers alone.
// A machine whose record or throttle record does not read carries its cause.
// Overrides and peers that do not read carry their cause too, so the hub's switches still show.
func readFarm(prime *lymcwd.Location, stateDir string) (hubview.FarmFacts, error) {
	var facts hubview.FarmFacts
	var err error
	if facts.Peers, facts.Slots, err = readPeers(stateDir); err != nil {
		facts.PeersCause = oneLine(err)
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
	facts.Enabled = config.Farm.Enabled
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
			Name: machine.Name, SSHAddress: net.JoinHostPort(machine.SSHHost, machine.SSHPort),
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
