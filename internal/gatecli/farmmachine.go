// farmmachine.go lists this machine's farm machines from its peer record, each with the directory of its throttle.
// It also readies a hub for the farm at a gate call.

package gatecli

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/sshdest"
)

// farmMachine is a linked peer that runs tier runs for this machine under its farm user.
// Every hub on this machine is paired with it.
type farmMachine struct {
	// name is the farm machine's machine name.
	name string
	// publicKey is the peer's public key for this machine, which it keeps when it is renamed.
	publicKey string
	// dir is the directory of its throttle, which exists only once a throttle was set.
	dir string
	// otherDirs are the other directories that hold a set throttle of it.
	otherDirs []string
}

// earlierFarmMachineRecord is what still counts of the record an earlier build kept beside a farm machine's throttle.
type earlierFarmMachineRecord struct {
	// SSH is the farm machine's SSH destination, empty when none was recorded.
	SSH string `json:"ssh,omitempty"`
}

// linkedFarmMachines returns, by name, the farm machines of the peer record under the per-user state directory stateDir.
func linkedFarmMachines(stateDir string) ([]farmMachine, error) {
	choice, err := resolvePeerIn(peerengine.UserDirs(stateDir))
	if err != nil {
		return nil, err
	}
	return farmMachinesOf(stateDir, choice.Live)
}

// farmMachinesOf returns the farm machines among live, this machine's live peers, in the order of live.
// A peer that serves as its own user, or has no SSH destination, is none.
// stateDir is the per-user state directory that holds their throttles.
func farmMachinesOf(stateDir string, live []farmcore.PeerEntry) ([]farmMachine, error) {
	root := filepath.Join(stateDir, lymdirs.FarmMachinesDirName)
	entries, err := os.ReadDir(root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("list the throttles of the farm machines in %s: %w", root, err)
	}
	// searched are the directories that may hold the throttle of a peer of another name.
	var searched, foreign []string
	for _, entry := range entries {
		if entry.IsDir() && !slices.ContainsFunc(live, func(peer farmcore.PeerEntry) bool { return peer.Name == entry.Name() }) {
			searched = append(searched, filepath.Join(root, entry.Name()))
		}
	}
	for _, peer := range live {
		if path := filepath.Join(root, peer.Name); namesAnotherPeer(path, peer, live) {
			foreign = append(foreign, path)
		}
	}
	searched = append(searched, foreign...)
	var machines []farmMachine
	for _, peer := range live {
		if _, parsed := sshdest.Parse(peer.Destination); peer.OwnUser || !parsed {
			continue
		}
		own := filepath.Join(root, peer.Name)
		if slices.Contains(foreign, own) {
			hash := sha256.Sum256([]byte(peer.PublicKey))
			own = fmt.Sprintf("%s-%x", own, hash[:6])
		}
		dir, otherDirs := throttleDirs(own, searched, peer)
		machines = append(machines, farmMachine{name: peer.Name, publicKey: peer.PublicKey, dir: dir, otherDirs: otherDirs})
	}
	return machines, nil
}

// namesAnotherPeer reports whether the throttle record in dir names the key of a peer of live other than peer.
// A record that cannot be read names none.
func namesAnotherPeer(dir string, peer farmcore.PeerEntry, live []farmcore.PeerEntry) bool {
	throttle, err := gateslot.ReadFarmThrottle(dir)
	return err == nil && throttle.PublicKey != peer.PublicKey &&
		slices.ContainsFunc(live, func(other farmcore.PeerEntry) bool { return other.PublicKey == throttle.PublicKey })
}

// throttleDirs returns the directory of peer's throttle, and the other directories that hold a set throttle of peer.
// The directory is own, or the one of searched that holds a later throttle of peer.
// While own holds no record, it may also be one whose record names the peer's key, though that throttle has ended.
// So a throttle set before the peer was renamed still holds, and ending it keeps its directory.
// An unreadable record in own keeps own, and one elsewhere is passed over.
func throttleDirs(own string, searched []string, peer farmcore.PeerEntry) (dir string, others []string) {
	latest, ownErr := gateslot.ReadFarmThrottle(own)
	dir = own
	recorded := latest.PublicKey != "" || !latest.Until.IsZero()
	if !latest.Until.IsZero() {
		others = append(others, own)
	}
	for _, other := range searched {
		if other == own {
			continue
		}
		throttle, err := gateslot.ReadFarmThrottle(other)
		if err != nil {
			logger.Debug("gate farm: a throttle outside a farm machine's own directory cannot be read, so it counts as none", "directory", other, "err", err)
			continue
		}
		namesKey := throttle.PublicKey == peer.PublicKey
		if (throttle.Until.IsZero() && !namesKey) || !throttlesPeer(other, throttle, peer) {
			continue
		}
		if !throttle.Until.IsZero() {
			others = append(others, other)
		}
		if ownErr == nil && (throttle.Until.After(latest.Until) || (!recorded && namesKey)) {
			dir, latest, recorded = other, throttle, true
		}
	}
	return dir, slices.DeleteFunc(others, func(other string) bool { return other == dir })
}

// throttlesPeer reports whether throttle, read from dir, is one of peer's.
// A throttle of an earlier build names no key and is known by the SSH destination in the record beside it.
func throttlesPeer(dir string, throttle gateslot.FarmThrottle, peer farmcore.PeerEntry) bool {
	if throttle.PublicKey != "" {
		return throttle.PublicKey == peer.PublicKey
	}
	path := filepath.Join(dir, lymdirs.EarlierFarmMachineRecordName)
	record, _, err := state.ReadJSON[earlierFarmMachineRecord](path, path+".lock")
	if err != nil {
		logger.Debug("gate farm: an earlier build's farm machine record cannot be read, so its throttle counts as none", "record", path, "err", err)
		return false
	}
	recorded, parsed := sshdest.Parse(record.SSH)
	destination, _ := sshdest.Parse(peer.Destination)
	return parsed && recorded == destination
}

// setFarmThrottle sets the throttle of the machine of machines that name names to end at until.
// An until not after now ends it.
// Every other throttle set for that machine is ended too.
// It returns the machine it set.
func setFarmThrottle(machines []farmMachine, name string, until time.Time) (farmMachine, error) {
	machine, err := pickFarmMachine(machines, name)
	if err != nil {
		return farmMachine{}, err
	}
	if err := writeFarmThrottle(machine, machine.dir, until); err != nil {
		return farmMachine{}, err
	}
	for _, dir := range machine.otherDirs {
		if err := writeFarmThrottle(machine, dir, time.Time{}); err != nil {
			return farmMachine{}, err
		}
	}
	return machine, nil
}

// writeFarmThrottle writes the throttle record of machine in dir, to end at until.
func writeFarmThrottle(machine farmMachine, dir string, until time.Time) error {
	path := gateslot.FarmThrottlePath(dir)
	if err := state.WriteJSON(path, path+".lock", gateslot.FarmThrottle{Until: until, PublicKey: machine.publicKey}); err != nil {
		return fmt.Errorf("write the throttle of the farm machine %s: %w; way forward: re-run the same command", machine.name, err)
	}
	return nil
}

// readyHubForFarm makes the farm token of the hub of location when it holds none.
// It also enters the hub in this machine's record of hubs.
// A failure is only printed to stderr, or logged when the per-user state directory is unknown.
func readyHubForFarm(location *lymcwd.Location, stderr io.Writer) {
	if _, err := ensureFarmToken(farmTokenPath(location), rand.Reader); err != nil {
		printLine(stderr, fmt.Sprintf("gate test: cannot make the hub's farm token, so no tier run goes to a farm: %v; "+
			"way forward: fix what the error names, then re-run the same command", err))
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		logger.Warn("gate test: the per-user lym state directory is unknown, so the hub is not recorded", "cause", err)
		return
	}
	if err := recordHubForPeers(stateDir, location); err != nil {
		printLine(stderr, fmt.Sprintf("gate test: cannot make this hub known to the peer service, which then opens no farm connection for it: %v; "+
			"way forward: fix what the error names, then re-run the same command", err))
	}
}
