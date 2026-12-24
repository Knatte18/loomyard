// start.go records what a machine's start step decides, writes the root steps and names the ones the machine still lacks.

package peerengine

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
)

const (
	// wslSSHPort is the SSH port of a WSL distribution that serves, which the Windows port proxy carries.
	wslSSHPort = "2222"
	// defaultSSHPort is the SSH port of any other machine, since the drop-in's Port line replaces sshd's default.
	defaultSSHPort = "22"

	// PeerSetupStepName names the peer setup script as a root step.
	PeerSetupStepName = "peer setup script"
	// WindowsSetupStepName names the Windows script as a root step.
	WindowsSetupStepName = "Windows script"
)

// StartRequest states what a start step is run for.
type StartRequest struct {
	// FarmUser reports that this machine has the farm user.
	FarmUser bool
	// WSL reports that this machine runs in a WSL distribution.
	WSL bool
	// Distro is the name of the WSL distribution, required with WSL.
	Distro string
	// User is the operator's login name in the distribution, required with WSL.
	User string
	// SSHPort is the port the operator passed, empty when none.
	SSHPort string
	// Farm writes the Windows script of a farm also while the record runs tier runs for no sender.
	Farm bool
}

// StartResult reports what Start recorded and wrote.
type StartResult struct {
	// Mode is the serving mode the record holds, empty in the exception.
	Mode Mode
	// Port is the SSH port the record holds.
	Port string
	// Exception reports a WSL distribution that has not joined and has neither a farm user nor a recorded mode.
	// Its start writes the Windows script alone, and the caller starts nothing.
	Exception bool
	// Scripts are the paths of the root-step scripts Start wrote.
	Scripts RootStepScripts
	// Policy reports how the policy stands after the start.
	Policy PolicyWrite
	// Lacking are the root steps the machine still has to run.
	Lacking []RootStep
}

// RootStep is a root step a machine lacks.
type RootStep struct {
	// Name is the step's name, PeerSetupStepName or WindowsSetupStepName.
	Name string
	// Command is what the operator runs for the step.
	Command string
	// Reason is why the step is lacking.
	Reason string
}

// Start records the machine's serving mode and SSH port, writes its root steps and names the ones it lacks.
// On a first run, one whose record holds no mode, it records ModeFarmUser with a farm user and ModeOwnUser without one.
// A WSL distribution with neither a farm user nor a recorded mode records no mode.
// While it has not joined either, that is the exception.
// It never changes a recorded mode or role.
// The port is the request's, else the record's.
// Failing both it is the port of the destination an earlier build stored.
// Failing that it is 2222 in a WSL distribution with a farm user or with no mode, else 22.
// It writes the peer setup script on a machine with the farm user, then syncs the policy.
// The script installs the packages of the hubs of every covered peer.
// A recorded name that is no Debian package name is refused, and no script is written.
// It writes the Windows script in WSL unless the recorded mode is own-user, which needs no farm user.
// The script is that of a farm when the request asks for it or the record runs tier runs for a sender.
// That form sizes the RAM root by the record's slots and set size.
// While no pool is recorded, this machine's thread count sizes the slots.
// Run again over the same machine it changes nothing that already holds.
func Start(dirs Dirs, request StartRequest) (StartResult, error) {
	requested := ""
	if request.SSHPort != "" {
		var usable bool
		if requested, usable = normalizePort(request.SSHPort); !usable {
			return StartResult{}, fmt.Errorf("--ssh-port %q is no port from 1 to %d; way forward: pass a port number in that range",
				request.SSHPort, highestPort)
		}
	}

	var result StartResult
	var record Record
	err := records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		next := current
		// Such a distribution serves as neither kind of user.
		unserving := request.WSL && !request.FarmUser && next.Mode == ""
		result.Exception = unserving && !next.Joined
		switch {
		case next.Mode != "" || unserving:
		case request.FarmUser:
			next.Mode = ModeFarmUser
		default:
			next.Mode = ModeOwnUser
		}
		next.SSHPort = cmp.Or(requested, next.SSHPort)
		if next.SSHPort == "" {
			next.SSHPort, _ = destinationPort(next.SSH)
		}
		if next.SSHPort == "" {
			next.SSHPort = defaultSSHPort
			if request.WSL && (request.FarmUser || next.Mode == "") {
				next.SSHPort = wslSSHPort
			}
		}
		record = next
		return next, nil
	})
	if err != nil {
		return StartResult{}, err
	}
	result.Mode, result.Port = record.Mode, record.SSHPort

	// The Windows script creates the farm user, so an own-user machine has none.
	windows := request.WSL && record.Mode != ModeOwnUser
	if request.FarmUser || windows {
		packages, err := coveredPackages(record)
		if err != nil {
			return StartResult{}, err
		}
		result.Scripts, err = WriteRootSteps(dirs, RootSteps{
			Port: record.SSHPort, FarmUser: request.FarmUser, WSL: windows, Distro: request.Distro, User: request.User,
			Farm:     request.Farm || record.Farms(),
			Packages: packages, Slots: RAMRootSlots(record, runtime.NumCPU()), RAMRootMB: record.RAMRootMB,
		})
		if err != nil {
			return StartResult{}, err
		}
	}
	if result.Policy, err = SyncPolicy(dirs, request.FarmUser); err != nil {
		return StartResult{}, err
	}
	distro := ""
	if request.WSL {
		distro = request.Distro
	}
	if result.Lacking, err = LackingRootSteps(dirs, record, distro); err != nil {
		return StartResult{}, err
	}
	return result, nil
}

// LackingRootSteps returns the root steps the machine still has to run, the Windows script first.
// distro is the name of the WSL distribution, empty on a machine outside WSL, which has no Windows script.
// The Windows script is lacking when its record is missing, below WindowsSetupRevision or names another port.
// It is also lacking when the record runs tier runs for a sender and the script set up no farm.
// It is lacking too when the RAM root a farm's script mounted differs in size from the one the machine calls for now:
// the machine's memory, the slots or the size the operator set changed since it ran.
// While no size is set, a difference within a small tolerance does not count.
// A machine in own-user mode never lacks it.
// The peer setup script, on a machine in farm-user mode, is lacking on the same grounds.
// It is so while the farm user's lym and login are of a build before the script's revision.
// It is also lacking when dpkg's status at Dirs.DpkgStatus lacks a base package or one of a covered peer's hub.
// The same holds when it last ran without the release key the machine trusts now.
// A changed port so names both steps in WSL, since sshd's drop-in and the Windows port proxy each hold it.
func LackingRootSteps(dirs Dirs, record Record, distro string) ([]RootStep, error) {
	setup, err := ReadSetupRecords(dirs)
	if err != nil {
		return nil, err
	}
	port, _ := record.SetupPort()
	var lacking []RootStep
	if distro != "" && record.Mode != ModeOwnUser {
		reason := staleSetupReason(setup.Windows, WindowsSetupRevision, port)
		if reason == "" && record.Farms() && !setup.Windows.Farm {
			reason = "it last ran without setting up a farm, and this machine now runs tier runs"
		}
		if reason == "" && setup.Windows.Farm {
			if reason, err = ramRootSizeReason(dirs, record, *setup.Windows); err != nil {
				return nil, err
			}
		}
		if reason != "" {
			lacking = append(lacking, RootStep{
				Name:    WindowsSetupStepName,
				Command: "run as administrator: " + windowsHostPath(distro, dirs.WindowsSetupScriptPath()),
				Reason:  reason,
			})
		}
	}
	if record.Mode == ModeFarmUser {
		reason := staleSetupReason(setup.Peer, PeerSetupRevision, port)
		if reason == "" {
			if reason, err = releaseKeyReason(dirs, *setup.Peer); err != nil {
				return nil, err
			}
		}
		if reason == "" {
			packages, err := coveredPackages(record)
			if err != nil {
				return nil, err
			}
			if reason, err = lackingPackagesReason(dirs, append(slices.Clone(farmBasePackages), packages...)); err != nil {
				return nil, err
			}
		}
		if reason != "" {
			lacking = append(lacking, RootStep{Name: PeerSetupStepName, Command: "sudo sh " + dirs.SetupScriptPath(), Reason: reason})
		}
	}
	return lacking, nil
}

// staleSetupReason returns why a root step's record does not hold, and "" when it does.
// An empty port skips the port check.
func staleSetupReason(recorded *SetupRecord, revision int, port string) string {
	switch {
	case recorded == nil:
		return "it has not run on this machine"
	case recorded.Revision < revision:
		return fmt.Sprintf("it last ran at revision %d and this lym carries revision %d", recorded.Revision, revision)
	case port != "" && recorded.Port != port:
		return fmt.Sprintf("it last set port %s and this machine names port %s to its peers", recorded.Port, port)
	}
	return ""
}

// releaseKeyReason returns why the release key the peer setup script recorded is not the one the machine trusts.
// It returns "" when they match, and when the machine trusts none.
func releaseKeyReason(dirs Dirs, recorded SetupRecord) (string, error) {
	trust, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return "", fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	if !trusting || recorded.ReleaseKey == lymrelease.EncodeKey(trust.Key) {
		return "", nil
	}
	return "it last ran without the release key this machine trusts", nil
}

// ramRootSizeReason returns why the RAM root the Windows script recorded is not the size the machine calls for.
// It returns "" when the sizes match, and when no memory file is set.
// A size that follows the machine's memory also matches within a small tolerance.
func ramRootSizeReason(dirs Dirs, record Record, recorded SetupRecord) (string, error) {
	if dirs.MemInfo == "" {
		return "", nil
	}
	size, err := SizeRAMRoot(dirs, record, runtime.NumCPU())
	if err != nil {
		return "", err
	}
	tolerance := int64(ramRootSizeToleranceMB)
	if size.OverrideMB > 0 {
		tolerance = 0
	}
	if difference := recorded.RAMRootMB - size.MB; max(difference, -difference) <= tolerance {
		return "", nil
	}
	return fmt.Sprintf("it last mounted a RAM root of %d MB and this machine calls for %d MB", recorded.RAMRootMB, size.MB), nil
}

// lackingPackagesReason returns why the packages named are lacking.
// It returns "" when dpkg holds them or the machine has no dpkg.
func lackingPackagesReason(dirs Dirs, named []string) (string, error) {
	if dirs.DpkgStatus == "" {
		return "", nil
	}
	missing, err := MissingPackages(dirs.DpkgStatus, named)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(missing) == 0 {
		return "", nil
	}
	return "dpkg lacks " + strings.Join(missing, ", "), nil
}
