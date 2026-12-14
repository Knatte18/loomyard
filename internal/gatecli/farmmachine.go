// farmmachine.go keeps what every hub on this machine shares of one farm machine:
// the record of each paired hub's packages and public key, the one setup script rendered from it,
// and the SSH check of whether the farm machine trusts this machine and holds a hub's packages.

package gatecli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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
type farmMachine struct {
	// Packages maps the path of each hub paired with the farm machine to the OS packages its runs need there.
	Packages map[string][]string `json:"packages"`
	// Keys maps the path of each such hub to the public key its ssh offers the farm machine.
	Keys map[string]string `json:"keys"`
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

// machineSetupKeys returns the public keys of the hubs machine records, which the setup script authorizes.
// They come in the order of the hubs' paths, each once.
// It refuses an entry that is not a key type and base64 text alone.
// The record is a file outside every hub, and each key is written into a script that runs as root.
func machineSetupKeys(machine farmMachine) ([]string, error) {
	var keys []string
	for _, hub := range slices.Sorted(maps.Keys(machine.Keys)) {
		key := machine.Keys[hub]
		kind, data, _ := strings.Cut(key, " ")
		if !sshKeyTypePattern.MatchString(kind) || !sshKeyDataPattern.MatchString(data) {
			return nil, fmt.Errorf("the farm machine's record names %q for the hub at %s, which is no SSH public key", key, hub)
		}
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// writeFarmMachineSetup records packages and publicKey for the hub at hubPath, as one that pairs with target.
// It drops each recorded hub whose path no longer exists.
// It then rewrites that farm machine's setup script, with the keys and packages of every hub the record holds.
// A hub pairs with one farm machine at a time.
// So it also drops the hub from every other farm machine's record and rewrites that machine's script.
// It returns target's script path and the packages that script installs.
func writeFarmMachineSetup(stateDir, hubPath string, target sshTarget, publicKey string, packages []string) (string, []string, error) {
	dir := farmMachineDir(stateDir, target)
	script, installed, err := updateFarmMachine(dir, target.port, func(machine *farmMachine) {
		for hub := range machine.Packages {
			if _, err := os.Stat(hub); hub != hubPath && errors.Is(err, fs.ErrNotExist) {
				delete(machine.Packages, hub)
				delete(machine.Keys, hub)
			}
		}
		machine.Packages[hubPath] = packages
		machine.Keys[hubPath] = publicKey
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

// updateFarmMachine applies change to the record of the farm machine whose directory is dir.
// It then rewrites that machine's setup script, for an sshd on port, from the keys and packages of each recorded hub.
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
		if machine.Keys == nil {
			machine.Keys = map[string]string{}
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
