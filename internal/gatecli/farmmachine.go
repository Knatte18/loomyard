// farmmachine.go keeps what every hub on this machine shares of one farm machine.
// Its record holds the farm machine's SSH destination and the hubs on this machine that reach it.

package gatecli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/sshdest"
)

// farmMachine is the machine-wide record of one farm machine that hubs on this machine reach.
// Every hub on this machine reaches it at one destination.
type farmMachine struct {
	// SSH is the farm machine's SSH destination as last recorded, empty when none was recorded.
	SSH string `json:"ssh,omitempty"`
	// Packages holds the path of each hub paired with the farm machine as a key; its values carry no meaning.
	Packages map[string][]string `json:"packages"`
}

// farmHostDirChars matches each character of an SSH host that is not an ASCII letter, digit, dot or dash.
var farmHostDirChars = regexp.MustCompile(`[^A-Za-z0-9.-]`)

// farmMachineDir returns the directory that holds what this machine keeps of the farm machine named name.
// It sits under the per-user state directory stateDir.
// name is a machine name of the peer record, whose characters all stand in a file name.
func farmMachineDir(stateDir, name string) string {
	return filepath.Join(stateDir, lymdirs.FarmMachinesDirName, name)
}

// farmHostDirName returns the directory name formed from target's SSH host and port.
func farmHostDirName(target sshdest.Endpoint) string {
	return farmHostDirChars.ReplaceAllString(target.Host, "_") + "-" + target.Port
}

// adoptFarmMachineDir moves what this machine keeps of peer under another name to peer's own directory under stateDir.
// An earlier build named the directory by the SSH host and port, and a renamed machine left one under its old name.
// So a throttle in force and the hubs already paired go on.
// A directory of another peer of live stays where it is, and a move that fails is logged.
// A directory whose throttle slot a run holds stays too.
// It returns a directory that stays for that reason, and "" when none does.
func adoptFarmMachineDir(stateDir string, peer farmcore.PeerEntry, live []farmcore.PeerEntry) (unmoved string) {
	own := farmMachineDir(stateDir, peer.Name)
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		logger.Warn("gate test: cannot look for an earlier record of the farm machine", "machine", peer.Name, "cause", err)
		return ""
	}
	for _, machine := range machines {
		ofLivePeer := slices.ContainsFunc(live, func(other farmcore.PeerEntry) bool { return farmMachineDir(stateDir, other.Name) == machine.dir })
		if ofLivePeer || !machine.reachedAt(peer.Destination) {
			continue
		}
		held, err := moveUnheldFarmMachineDir(machine.dir, own)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("gate test: could not move the farm machine's earlier directory to its machine name; way forward: remove that directory",
				"machine", peer.Name, "directory", machine.dir, "cause", err)
		}
		if held {
			unmoved = machine.dir
		}
	}
	return unmoved
}

// moveUnheldFarmMachineDir renames the farm machine directory from to to while it holds the throttle slot of from.
// When another run holds that slot, it reports held and leaves the directory in place.
func moveUnheldFarmMachineDir(from, to string) (held bool, err error) {
	slot, acquired, err := lock.TryAcquireWriteLock(filepath.Join(from, lymdirs.FarmThrottleSlotLockName))
	if err != nil {
		return false, err
	}
	if !acquired {
		return true, nil
	}
	err = os.Rename(from, to)
	return false, errors.Join(err, slot.Release())
}

// readyHubForFarm makes the farm token of the hub of location when it holds none.
// It also enters the hub in this machine's record of hubs, and records the farm machines of live.
// A failure of the token or of the hub's entry is only printed to stderr, and one of a farm machine's record only logged.
func readyHubForFarm(location *lymcwd.Location, live []farmcore.PeerEntry, stderr io.Writer) {
	if _, err := ensureFarmToken(farmTokenPath(location), rand.Reader); err != nil {
		printLine(stderr, fmt.Sprintf("gate test: cannot make the hub's farm token, so no tier run goes to a farm: %v; "+
			"way forward: fix what the error names, then re-run the same command", err))
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		logger.Warn("gate test: the per-user lym state directory is unknown, so neither the hub nor a farm machine is recorded", "cause", err)
		return
	}
	if err := recordHubForPeers(stateDir, location); err != nil {
		printLine(stderr, fmt.Sprintf("gate test: cannot make this hub known to the peer service, which then opens no farm connection for it: %v; "+
			"way forward: fix what the error names, then re-run the same command", err))
	}
	recordFarmMachines(stateDir, location.HubPath, live)
}

// recordFarmMachines records under stateDir that the hub at hubPath reaches each peer of live that has a destination.
// A record that already lists the hub at that destination is left unwritten.
// A write drops each recorded hub whose path no longer exists.
// A write that fails is logged.
// A peer whose directory under another name is still in use is recorded in that directory.
func recordFarmMachines(stateDir, hubPath string, live []farmcore.PeerEntry) {
	for _, peer := range live {
		if _, parsed := sshdest.Parse(peer.Destination); !parsed {
			continue
		}
		dir := farmMachineDir(stateDir, peer.Name)
		path := filepath.Join(dir, lymdirs.FarmMachineRecordName)
		record, _, err := state.ReadJSON[farmMachine](path, path+".lock")
		if _, listed := record.Packages[hubPath]; err == nil && listed && record.SSH == peer.Destination {
			continue
		}
		// A record written under the new name while the earlier directory stays would make every later move onto it fail.
		if unmoved := adoptFarmMachineDir(stateDir, peer, live); unmoved != "" {
			dir = unmoved
		}
		err = updateFarmMachine(dir, func(machine *farmMachine) {
			for hub := range machine.Packages {
				if _, err := os.Stat(hub); hub != hubPath && errors.Is(err, fs.ErrNotExist) {
					delete(machine.Packages, hub)
				}
			}
			machine.SSH = peer.Destination
			machine.Packages[hubPath] = []string{}
		})
		if err != nil {
			logger.Warn("gate test: could not record the farm machine", "machine", peer.Name, "destination", peer.Destination, "cause", err)
		}
	}
}

// updateFarmMachine applies change to the record of the farm machine whose directory is dir.
// Concurrent writers each keep the others' entries.
func updateFarmMachine(dir string, change func(*farmMachine)) error {
	record := filepath.Join(dir, lymdirs.FarmMachineRecordName)
	err := state.UpdateJSON(record, record+".lock", func(machine farmMachine, _ bool) (farmMachine, error) {
		if machine.Packages == nil {
			machine.Packages = map[string][]string{}
		}
		change(&machine)
		return machine, nil
	})
	if err != nil {
		err = fmt.Errorf("%w; way forward: remove %s when it holds no valid record, after which the next gate call of each hub "+
			"paired with that farm machine records it again; otherwise re-run the same command", err, record)
	}
	return err
}
