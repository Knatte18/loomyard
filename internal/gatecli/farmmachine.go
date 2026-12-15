// farmmachine.go keeps what every hub on this machine shares of one farm machine.
// Its record holds the farm machine's SSH destination, this machine's public key and each paired hub's packages.
// The one setup script is rendered from that record.
// An SSH check tells whether the farm machine trusts this machine and holds a hub's packages.

package gatecli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/state"
)

// farmMachine is the machine-wide record of one farm machine that hubs on this machine pair with.
// The pairing is this machine's: every hub on it reaches the farm machine at one destination with one key.
type farmMachine struct {
	// SSH is the farm machine's SSH destination as the last pairing named it, empty in a record written before it was kept.
	SSH string `json:"ssh,omitempty"`
	// Key is the public key this machine's ssh offers the farm machine.
	Key string `json:"key,omitempty"`
	// Packages maps the path of each hub paired with the farm machine to the OS packages its runs need there.
	Packages map[string][]string `json:"packages"`
	// Keys maps a hub's path to the public key it offered, as a record kept them before the key was this machine's.
	// The setup script authorizes them beside Key until a pairing writes Key, which drops them.
	Keys map[string]string `json:"keys,omitempty"`
}

// farmMachineDirChars matches each character a farm machine's directory name replaces.
var farmMachineDirChars = regexp.MustCompile(`[^A-Za-z0-9.-]`)

// farmMachineDir returns the directory that holds what this machine keeps of the farm machine at target.
// It sits under the per-user lym state directory stateDir.
// Its name is the farm machine's SSH host and port, each character but a letter, a digit, a dot or a dash replaced,
// so an IPv6 host still makes one plain directory name on every platform.
func farmMachineDir(stateDir string, target sshTarget) string {
	name := farmMachineDirChars.ReplaceAllString(target.host, "_") + "-" + target.port
	return filepath.Join(stateDir, lymdirs.FarmMachinesDirName, name)
}

// machineSetupPackages returns the OS packages the setup script installs for every hub machine records:
// the tools every farm run needs, then each hub's packages in the order of the hubs' paths, each once.
// It refuses a name that is no Debian package name.
// The record is a file outside every hub, and each name is written into a script that runs as root.
func machineSetupPackages(machine farmMachine) ([]string, error) {
	packages := slices.Clone(farmToolPackages)
	for _, hub := range slices.Sorted(maps.Keys(machine.Packages)) {
		for _, name := range machine.Packages[hub] {
			if !langtable.IsDebianPackageName(name) {
				return nil, fmt.Errorf("the farm machine's record names %q for the hub at %s, which is no Debian package name", name, hub)
			}
			if !slices.Contains(packages, name) {
				packages = append(packages, name)
			}
		}
	}
	return packages, nil
}

// machineSetupKeys returns the public keys machine records, which the setup script authorizes:
// this machine's key, then each key a hub offered in an older record, in the order of the hubs' paths, each once.
// It refuses an entry that is not a key type and base64 text alone.
// The record is a file outside every hub, and each key is written into a script that runs as root.
func machineSetupKeys(machine farmMachine) ([]string, error) {
	var keys []string
	add := func(key, owner string) error {
		kind, data, _ := strings.Cut(key, " ")
		if !sshKeyTypePattern.MatchString(kind) || !sshKeyDataPattern.MatchString(data) {
			return fmt.Errorf("the farm machine's record names %q for %s, which is no SSH public key", key, owner)
		}
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
		return nil
	}
	if machine.Key != "" {
		if err := add(machine.Key, "this machine"); err != nil {
			return nil, err
		}
	}
	for _, hub := range slices.Sorted(maps.Keys(machine.Keys)) {
		if err := add(machine.Keys[hub], "the hub at "+hub); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// writeFarmMachineSetup records the pairing of the hub at hubPath with the farm machine target names.
// The record keeps destination and publicKey as this machine's, for every hub on it, and packages as the hub's own.
// It drops each recorded hub whose path no longer exists.
// It then rewrites that farm machine's setup script from this machine's key and every recorded hub's packages.
// A hub pairs with one farm machine at a time.
// So it also drops the hub's packages from every other farm machine's record and rewrites that machine's script.
// It returns target's script path and the packages that script installs.
func writeFarmMachineSetup(stateDir, hubPath string, target sshTarget, destination, publicKey string, packages []string) (string, []string, error) {
	dir := farmMachineDir(stateDir, target)
	script, installed, err := updateFarmMachine(dir, target.port, func(machine *farmMachine) {
		for hub := range machine.Packages {
			if _, err := os.Stat(hub); hub != hubPath && errors.Is(err, fs.ErrNotExist) {
				delete(machine.Packages, hub)
			}
		}
		machine.SSH, machine.Key, machine.Keys = destination, publicKey, nil
		machine.Packages[hubPath] = packages
	})
	if err != nil {
		return script, installed, err
	}
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		return script, installed, fmt.Errorf("%w; way forward: re-run the same command", err)
	}
	for _, other := range hubFarmMachines(machines, hubPath) {
		if other.dir == dir {
			continue
		}
		if _, _, err := updateFarmMachine(other.dir, other.port(), func(machine *farmMachine) {
			delete(machine.Packages, hubPath)
			delete(machine.Keys, hubPath)
		}); err != nil {
			return script, installed, fmt.Errorf("drop this hub from the farm machine %s: %w", other.name, err)
		}
	}
	return script, installed, nil
}

// farmMachineNamePattern matches a farm machine's directory name whose host is a host name or an IPv4 address.
// Such a host kept every character in the name.
// Its groups are the host and the port.
var farmMachineNamePattern = regexp.MustCompile(`^([A-Za-z0-9.-]+)-([0-9]+)$`)

// nameDestination returns the SSH destination that machine's directory name carries, logging in as the farm user.
// It returns "" for a name whose host had characters replaced, such as an IPv6 address.
// That host cannot be read back from the name.
func nameDestination(machine pairedFarmMachine) string {
	parts := farmMachineNamePattern.FindStringSubmatch(machine.name)
	if parts == nil {
		return ""
	}
	return "ssh://" + lymdirs.FarmUserName + "@" + net.JoinHostPort(parts[1], parts[2])
}

// pairedFarmDestination returns the SSH destination of the one farm machine paired with this machine.
// It reads the records under the per-user lym state directory stateDir.
// A record names a destination only while it lists a paired hub whose path still exists.
// The destination is the one the record keeps.
// A record written before it was kept names the one its directory name carries.
// A record that cannot be read names none.
// It fails, naming the way forward, when no record or several records name one.
func pairedFarmDestination(stateDir string) (string, error) {
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		return "", err
	}
	var destinations, unreadable []string
	for _, machine := range machines {
		path := filepath.Join(machine.dir, lymdirs.FarmMachineRecordName)
		record, _, err := state.ReadJSON[farmMachine](path, path+".lock")
		if err != nil {
			logger.Debug("gate farm: a farm machine record cannot be read, so it names no destination", "machine", machine.name, "err", err)
			unreadable = append(unreadable, path)
			continue
		}
		destination := cmp.Or(record.SSH, nameDestination(machine))
		if destination != "" && listsExistingHub(record) {
			destinations = append(destinations, destination)
		}
	}
	switch len(destinations) {
	case 1:
		return destinations[0], nil
	case 0:
		if len(unreadable) > 0 {
			return "", fmt.Errorf("no farm machine this machine is paired with records its SSH destination, and %s cannot be read; "+
				"way forward: remove each that holds no valid record, then run `lym gate farm pair --%s ssh://%s@<farm machine>:2222` from the prime",
				strings.Join(unreadable, ", "), sshFlag, lymdirs.FarmUserName)
		}
		return "", fmt.Errorf("no farm machine this machine is paired with records its SSH destination; "+
			"way forward: run `lym gate farm pair --%s ssh://%s@<farm machine>:2222` from the prime, naming the farm machine and the port its sshd is to take",
			sshFlag, lymdirs.FarmUserName)
	}
	return "", fmt.Errorf("%d farm machines are paired with this machine: %s; way forward: run `lym gate farm pair --%s <destination>` from the prime, naming one of them",
		len(destinations), strings.Join(destinations, ", "), sshFlag)
}

// listsExistingHub reports whether machine lists a paired hub whose path still exists on this machine.
// A hub whose path cannot be read for another cause than its absence counts as existing.
func listsExistingHub(machine farmMachine) bool {
	for hub := range machine.Packages {
		if _, err := os.Stat(hub); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// updateFarmMachine applies change to the record of the farm machine whose directory is dir.
// It then rewrites that machine's setup script, for an sshd on port, from the keys and the packages of each recorded hub.
// It returns the script's path and the packages it installs.
// The record and the script are written under one lock, so concurrent pairings leave a script that matches the record.
func updateFarmMachine(dir, port string, change func(*farmMachine)) (string, []string, error) {
	record := filepath.Join(dir, lymdirs.FarmMachineRecordName)
	script := filepath.Join(dir, lymdirs.FarmSetupScriptName)
	var installed []string
	badEntry := false
	err := state.UpdateJSON(record, record+".lock", func(machine farmMachine, _ bool) (farmMachine, error) {
		if machine.Packages == nil {
			machine.Packages = map[string][]string{}
		}
		change(&machine)
		var keys []string
		var packagesErr, keysErr error
		installed, packagesErr = machineSetupPackages(machine)
		keys, keysErr = machineSetupKeys(machine)
		if err := cmp.Or(packagesErr, keysErr); err != nil {
			badEntry = true
			return machine, fmt.Errorf("%w; way forward: remove %s, then run `lym gate farm pair` from each hub paired with that farm machine", err, record)
		}
		return machine, fsx.AtomicWriteBytes(script, []byte(renderFarmSetupScript(port, keys, installed)))
	})
	if err != nil && !badEntry {
		err = fmt.Errorf("%w; way forward: remove %s when it holds no valid record, then run `lym gate farm pair` from each hub paired with that farm machine; "+
			"otherwise re-run the same command", err, record)
	}
	return script, installed, err
}

// farmPackagesProbeHeader opens the program that asks the farm machine which packages it holds,
// so a stand-in for ssh in a test can tell that program from a start's.
const farmPackagesProbeHeader = "# Lists the named packages this farm machine holds, each with its dpkg status."

// renderPackagesProbe returns the bash program that prints a line `<name> <status>` for each of packages dpkg knows,
// and a line `+<status> <provided names>` for every package dpkg knows, since a wanted name may be a virtual one.
// A package dpkg does not know prints no line of its own, and a machine with no dpkg prints nothing.
func renderPackagesProbe(packages []string) string {
	quote := shell.Posix().Quote
	quoted := make([]string, len(packages))
	for i, name := range packages {
		quoted[i] = quote(name)
	}
	return farmPackagesProbeHeader + "\n" +
		`dpkg-query -W -f='${Package} ${db:Status-Status}\n' -- ` + strings.Join(quoted, " ") + " 2>/dev/null\n" +
		`dpkg-query -W -f='+${db:Status-Status} ${Provides}\n' 2>/dev/null` + "\n" +
		"exit 0\n"
}

// lackingPackages returns, in wanted's order, each package of wanted that the farm machine does not hold.
// A held package is one printed names as installed, or as provided by an installed package.
// printed is the output of the packages probe.
func lackingPackages(printed string, wanted []string) []string {
	var installed []string
	for line := range strings.Lines(printed) {
		name, status, _ := strings.Cut(strings.TrimSpace(line), " ")
		if name == "+installed" {
			// The rest lists the provided names, each with an optional architecture and version, as `a:any (= 1), b`.
			for provided := range strings.SplitSeq(status, ",") {
				if fields := strings.Fields(provided); len(fields) > 0 {
					virtual, _, _ := strings.Cut(fields[0], ":")
					installed = append(installed, virtual)
				}
			}
		} else if status == "installed" {
			installed = append(installed, name)
		}
	}
	var lacking []string
	for _, name := range wanted {
		if !slices.Contains(installed, name) {
			lacking = append(lacking, name)
		}
	}
	return lacking
}

// probeFarmPackages logs in to the farm machine at destination over SSH and returns which of packages it lacks.
// A login that succeeds says the farm machine trusts this machine's key.
// A pairing then needs no setup step there beyond installing the packages it lacks.
// An error wrapping errFarmUnreachable says the farm machine did not answer.
// One wrapping errFarmKeyRefused says it refused this machine's key.
func probeFarmPackages(ctx context.Context, destination string, target sshTarget, packages []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshStartBound)
	defer cancel()
	cmd := farmSSHCommand(ctx, destination)
	cmd.Stdin = strings.NewReader(renderPackagesProbe(packages))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	logger.Info("gate farm: asking the farm machine over SSH which packages it holds", "destination", destination)
	printed, err := cmd.Output()
	logger.Info("gate farm: the SSH package probe ended", "destination", destination, "exit", cmd.ProcessState.ExitCode(), "err", err)
	var exited *exec.ExitError
	switch {
	case errors.As(err, &exited) && exited.ExitCode() == sshUnreachableExit:
		return nil, sshRefusal(destination, target, strings.TrimSpace(stderr.String()))
	case err != nil:
		return nil, fmt.Errorf("the package probe on %s failed: %v: %s; way forward: fix the cause it names on the farm machine, then re-run the same command",
			destination, err, strings.TrimSpace(stderr.String()))
	}
	return lackingPackages(string(printed), packages), nil
}
