// farmmachine.go keeps what every hub on this machine shares of one farm machine.
// Its record holds the farm machine's SSH destination and the hubs on this machine that reach it.
// A gate call with a chosen peer writes it, beside the hub's farm token.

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
	// SSH is the farm machine's SSH destination as last recorded, empty in a record written before it was kept.
	SSH string `json:"ssh,omitempty"`
	// Packages holds the path of each hub paired with the farm machine as a key; its values are not read.
	Packages map[string][]string `json:"packages"`
}

// farmMachineDirChars matches each character a farm machine's directory name replaces.
var farmMachineDirChars = regexp.MustCompile(`[^A-Za-z0-9.-]`)

// farmMachineDir returns the directory that holds what this machine keeps of the farm machine at target.
// It sits under the per-user lym state directory stateDir.
// Its name is the farm machine's SSH host and port, each character but a letter, a digit, a dot or a dash replaced,
// so an IPv6 host still makes one plain directory name on every platform.
func farmMachineDir(stateDir string, target sshdest.Endpoint) string {
	name := farmMachineDirChars.ReplaceAllString(target.Host, "_") + "-" + target.Port
	return filepath.Join(stateDir, lymdirs.FarmMachinesDirName, name)
}

// readyHubForFarm makes the farm token of the hub of location when it holds none, and records the farm machines of live.
// A token that cannot be made is printed to stderr with its cause, and a record that cannot be written is logged.
func readyHubForFarm(location *lymcwd.Location, live []farmcore.PeerEntry, stderr io.Writer) {
	if _, err := ensureFarmToken(farmTokenPath(location), rand.Reader); err != nil {
		printLine(stderr, fmt.Sprintf("gate test: cannot make the hub's farm token, so no tier run goes to a farm: %v; "+
			"way forward: fix what the error names, then re-run the same command", err))
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		logger.Warn("gate test: the per-user lym state directory is unknown, so no farm machine is recorded", "cause", err)
		return
	}
	recordFarmMachines(stateDir, location.HubPath, live)
}

// recordFarmMachines records under stateDir that the hub at hubPath reaches each peer of live that has a destination.
// A record that already lists the hub at that destination is left unwritten.
// A write drops each recorded hub whose path no longer exists, and one that fails is logged.
func recordFarmMachines(stateDir, hubPath string, live []farmcore.PeerEntry) {
	for _, peer := range live {
		target, parsed := sshdest.Parse(peer.Destination)
		if !parsed {
			continue
		}
		dir := farmMachineDir(stateDir, target)
		path := filepath.Join(dir, lymdirs.FarmMachineRecordName)
		record, _, err := state.ReadJSON[farmMachine](path, path+".lock")
		if _, listed := record.Packages[hubPath]; err == nil && listed && record.SSH == peer.Destination {
			continue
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
			logger.Warn("gate test: could not record the farm machine", "destination", peer.Destination, "cause", err)
		}
	}
}

// updateFarmMachine applies change to the record of the farm machine whose directory is dir.
// The update runs under the record's lock, so concurrent writers each keep the others' entries.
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
