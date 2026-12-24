// start.go runs `lym peer start`: it readies this machine to link and serve, and words the root steps it still lacks.

package peercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// sshPortFlag is the start verb's flag that sets the SSH port this machine names to its peers.
	sshPortFlag = "ssh-port"
	// wslKernelMark is the word of a WSL kernel's release, in some case.
	wslKernelMark = "microsoft"
	// lingerStepName names the root step that lets the operator's user manager run with no login.
	lingerStepName = "lingering"
	// startWayForward ends the note of a verb that found a root step lagging.
	startWayForward = "way forward: run `lym peer start` on this machine, which writes each script anew and prints the command to run"
	// startAgainWayForward follows a start step that could not reach the user's systemd bus.
	startAgainWayForward = "way forward: run `lym peer start` again from a login shell of the operator's user"
)

// errUnnamedDistro refuses a verb that writes the Windows script in a session that does not name its distribution.
var errUnnamedDistro = errors.New("this machine runs in WSL, but this session sets no " + desktoplauncher.WSLDistroEnv +
	", which the Windows script and its path need; way forward: run it from the distribution's own terminal " +
	"or through `wsl.exe -d <distro>`, each of which sets it")

// wslDistro reports whether this process runs in a WSL distribution, with the distribution's name.
// The name is empty in a login that sets no WSL_DISTRO_NAME, as an sshd login does.
// Such a login is told by the interop file, or by the kernel's release on a distribution with interop off.
func wslDistro() (string, bool) {
	if name := os.Getenv(desktoplauncher.WSLDistroEnv); name != "" {
		return name, true
	}
	if _, err := os.Stat(desktoplauncher.WSLInteropPath); err == nil {
		return "", true
	}
	release, err := os.ReadFile(desktoplauncher.KernelReleasePath)
	return "", err == nil && strings.Contains(strings.ToLower(string(release)), wslKernelMark)
}

// rootStepLine returns one root step with its reason and the command that runs it.
func rootStepLine(step peerengine.RootStep) string {
	return step.Name + " (" + step.Reason + "): " + step.Command
}

// rootStepsNote returns the root steps the operator still has to run, each with its command, and "" for none.
func rootStepsNote(steps []peerengine.RootStep) string {
	if len(steps) == 0 {
		return ""
	}
	lines := make([]string, len(steps))
	for i, step := range steps {
		lines[i] = rootStepLine(step)
	}
	return "root steps this machine still lacks: " + strings.Join(lines, "; ")
}

// lackingRootSteps returns the root steps record leaves undone on this machine.
// farmUserPending reads a farm-user machine whose record holds no mode yet as one that serves under the farm user.
func lackingRootSteps(d deps, dirs peerengine.Dirs, record peerengine.Record, farmUserPending bool) ([]peerengine.RootStep, error) {
	if farmUserPending && record.Mode == "" && d.farmUser() {
		record.Mode = peerengine.ModeFarmUser
	}
	distro, inWSL := d.wsl()
	if inWSL && distro == "" {
		// An sshd login sets no name, and the steps only print the script's path, so a placeholder stands for it.
		distro = "<distro>"
	}
	return peerengine.LackingRootSteps(dirs, record, distro)
}

// startOutput collects what a start step prints.
type startOutput struct {
	units   []string
	started []string
}

// runStart readies this machine to link and serve and returns the exit code.
// It lifts the record of a release whose farm server failed to start, so that release is tried once more.
func runStart(ctx context.Context, out io.Writer, d deps, sshPort string) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "start", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "start", err.Error())
	}
	if !record.Joined {
		return outputErr(out, "start", "this machine has not joined, so nothing is written or started; "+
			"way forward: the operator runs `lym peer join` on this machine from a shell outside any lym session")
	}
	// The start below writes the peer record, which has a running peer service try the release again.
	if err := peerengine.LiftFailedRelease(dirs); err != nil {
		return outputErr(out, "start", err.Error()+"; way forward: fix the cause named there, then run `lym peer start` again")
	}
	fields, err := readyMachine(ctx, d, dirs, readying{sshPort: sshPort})
	if err != nil {
		return outputErrWith(out, "start", err.Error(), fields)
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: fields})
}

// outputErrWith prints the refusal of the verb named verb and returns its exit code.
// The refusal stands beside the fields the verb has to report, nil for none.
func outputErrWith(out io.Writer, verb, message string, fields map[string]any) int {
	if fields == nil {
		return outputErr(out, verb, message)
	}
	return output.ErrFields(out, "lym peer "+verb+": "+message, map[string]any{peerEnvelopeKey: fields})
}

// readying states how a machine is readied.
type readying struct {
	// sshPort is the port the operator passed; empty keeps the recorded one.
	sshPort string
	// windowsFarm writes the Windows script of a farm also while the record runs tier runs for no sender.
	windowsFarm bool
	// scriptsOnly writes the root-step scripts and keeps and starts nothing.
	scriptsOnly bool
}

// readyMachine records the serving mode and SSH port and writes the root-step scripts.
// It keeps the systemd user units and starts the processes.
// It returns the fields a verb reports, the root steps the machine still lacks among them.
// A failure after the scripts were written comes with the fields.
// In WSL it refuses a session with no distribution name, unless the machine is in own-user mode.
// A WSL distribution that has not joined and has neither a farm user nor a recorded mode starts nothing.
func readyMachine(ctx context.Context, d deps, dirs peerengine.Dirs, ready readying) (map[string]any, error) {
	distro, inWSL := d.wsl()
	if inWSL && distro == "" {
		record, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return nil, err
		}
		if record.Mode != peerengine.ModeOwnUser {
			return nil, errUnnamedDistro
		}
	}
	operator, err := d.operator()
	if err != nil {
		return nil, err
	}
	units, err := d.units()
	if err != nil {
		return nil, err
	}

	result, err := peerengine.Start(dirs, peerengine.StartRequest{
		FarmUser: d.farmUser(), WSL: inWSL, Distro: distro, User: operator, SSHPort: ready.sshPort, Farm: ready.windowsFarm,
	})
	if err != nil {
		return nil, err
	}
	fields := map[string]any{"mode": result.Mode, "ssh_port": result.Port, "scripts": scriptPaths(result.Scripts)}
	lacking := result.Lacking
	if !result.Exception && !ready.scriptsOnly {
		var started startOutput
		lingerLacking, err := keepAndStart(ctx, dirs, units, d.stateEnv(), operator, result.Mode, &started)
		if lingerLacking {
			lacking = append(lacking, peerengine.RootStep{
				Name: lingerStepName, Command: "loginctl enable-linger " + operator,
				Reason: "this machine refuses lingering without root, so the units stop at the operator's last logout",
			})
		}
		fields["units"], fields["started"] = nonNil(started.units), nonNil(started.started)
		if err != nil {
			fields["root_steps"] = rootStepLines(lacking)
			return fields, err
		}
	}
	fields["root_steps"] = rootStepLines(lacking)
	if note := rootStepsNote(lacking); note != "" {
		fields["next"] = note
	} else {
		fields["next"] = "nothing else to do"
	}
	return fields, nil
}

// scriptPaths returns the paths of the scripts a start wrote, under their names.
func scriptPaths(scripts peerengine.RootStepScripts) map[string]string {
	paths := map[string]string{}
	if scripts.Peer != "" {
		paths["peer_setup"] = scripts.Peer
	}
	if scripts.Windows != "" {
		paths["windows"] = scripts.Windows
		paths["windows_host"] = scripts.WindowsHost
	}
	return paths
}

// rootStepLines returns each root step as a line, an empty list for none.
func rootStepLines(steps []peerengine.RootStep) []string {
	lines := make([]string, len(steps))
	for i, step := range steps {
		lines[i] = rootStepLine(step)
	}
	return lines
}

// nonNil returns lines, or an empty list when it holds none, so a result field never reads null.
func nonNil(lines []string) []string {
	if lines == nil {
		return []string{}
	}
	return lines
}

// keepAndStart keeps lingering and the units.
// It starts the peer service and, on an own-user machine that runs tier runs, the farm server.
// On any other machine it stops and disables the farm server's unit.
// Each unit sets stateEnv, the NAME=value entries that have it read the state directory of dirs.
// It reports whether lingering stays refused, which takes a root step.
// A start the machine refuses is the returned error, and its units stay enabled and not started.
func keepAndStart(
	ctx context.Context, dirs peerengine.Dirs, units farmserve.UserUnits, stateEnv []string,
	operator string, mode peerengine.Mode, started *startOutput,
) (lingerLacking bool, err error) {
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return false, err
	}
	serveOwnUser := mode == peerengine.ModeOwnUser && record.Farms()

	if units.Booted != nil && units.Booted() {
		// Lingering comes first, since it starts the user manager that every later `systemctl --user` call needs.
		lingers, err := units.KeepLinger(ctx, operator)
		if err != nil {
			return false, err
		}
		lingerLacking = !lingers
		wanted := []farmserve.Unit{farmserve.PeerServiceUnit(dirs.Lym, stateEnv)}
		if serveOwnUser {
			wanted = append(wanted, farmserve.OwnUserServerUnit(dirs.Lym, stateEnv))
		}
		for _, unit := range wanted {
			changed, err := units.Keep(ctx, unit)
			if errors.Is(err, farmserve.ErrNoUserBus) {
				started.units = append(started.units, unit.Name+" is kept but not reachable, since this session has no user bus; "+startAgainWayForward)
				continue
			}
			if err != nil {
				return lingerLacking, err
			}
			if changed {
				started.units = append(started.units, unit.Name+" written or enabled")
			} else {
				started.units = append(started.units, unit.Name+" already kept")
			}
		}
		if !serveOwnUser {
			// The stop ends the runs of a server the unit holds.
			err := units.Disable(ctx, netdirs.OwnFarmServerUnitName, true)
			if err != nil && !errors.Is(err, farmserve.ErrNoUserBus) {
				return lingerLacking, err
			}
		}
	}

	starts := farmserve.UnitStarts{Units: units, Lym: dirs.Lym, StateDir: dirs.State}
	service, err := starts.PeerService(ctx)
	if err != nil {
		return lingerLacking, err
	}
	switch {
	case service.Outside:
		started.started = append(started.started, "the peer service runs outside its unit, which takes over at the next boot")
	case service.Running:
		started.started = append(started.started, "the peer service runs")
	default:
		started.started = append(started.started, "the peer service started")
	}
	if !serveOwnUser {
		return lingerLacking, nil
	}

	server, err := starts.OwnUserServer(ctx)
	if err != nil {
		return lingerLacking, fmt.Errorf("the own-user farm server did not start, and its unit stays enabled and not started: %w; "+
			"way forward: fix what it names, then run `lym peer start` again", err)
	}
	switch {
	case server.Outside:
		started.started = append(started.started, "the farm server runs outside its unit as pid "+strconv.Itoa(server.PID)+
			", so its unit is enabled and not started; way forward: run `kill "+strconv.Itoa(server.PID)+
			"`, after which the peer service starts the unit")
	case server.Running:
		started.started = append(started.started, "the farm server runs")
	default:
		started.started = append(started.started, "the farm server started")
	}
	return lingerLacking, nil
}
