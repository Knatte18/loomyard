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
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// sshPortFlag is the start verb's flag that sets the SSH port this machine's offers name.
	sshPortFlag = "ssh-port"
	// wslKernelMark is the word of a WSL kernel's release, in some case.
	wslKernelMark = "microsoft"
	// lingerStepName names the root step that lets the operator's user manager run with no login.
	lingerStepName = "lingering"
	// startWayForward ends the note of a verb that found a root step lagging.
	startWayForward = "way forward: run `lym peer start` on this machine, which writes each script anew and prints the command to run"
	// startAgainWayForward follows a start step that could not reach the user's systemd bus.
	startAgainWayForward = "way forward: run `lym peer start` again from a login shell of the operator's user"
	// hubRecordsPattern is the shell pattern of the machine records of hubs in the farm machine's distribution.
	// They lie under each user's default state directory, so a user who moved that directory goes unseen.
	hubRecordsPattern = "/home/*/" + standalonestate.HomeStateSubdir + "/" + standalonestate.LymDirName + "/" +
		lymdirs.HubsDirName + "/" + hubregistry.RecordFileName
)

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
	distro, _ := d.wsl()
	return peerengine.LackingRootSteps(dirs, record, distro)
}

// startOutput collects what a start step prints.
type startOutput struct {
	units   []string
	started []string
}

// runStart readies this machine to link and serve and returns the exit code.
// It refuses inside a tent.
// In WSL it also refuses a session with no distribution name, unless the machine is in own-user mode.
// It records the serving mode and SSH port, and writes the root-step scripts.
// It keeps the units of the peer service and, in own-user mode, of the farm server.
// It then starts each process, through its unit where it has one, and prints the root steps the machine still lacks.
// A WSL distribution with neither a farm user nor a recorded mode records no mode and starts nothing.
func runStart(ctx context.Context, out io.Writer, d deps, sshPort string) int {
	if d.inTent() {
		return outputErr(out, "start", "this process runs inside a tent, and this verb writes this machine's scripts and units and starts its processes; "+
			"way forward: run it from a shell outside the tent, or have the orch run it")
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "start", err.Error())
	}
	distro, inWSL := d.wsl()
	if inWSL && distro == "" {
		record, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return outputErr(out, "start", err.Error())
		}
		if record.Mode != peerengine.ModeOwnUser {
			return outputErr(out, "start", "this machine runs in WSL, but this session sets no "+desktoplauncher.WSLDistroEnv+
				", which the Windows script and its path need; way forward: run it from the distribution's own terminal "+
				"or through `wsl.exe -d <distro>`, each of which sets it")
		}
	}
	operator, err := d.operator()
	if err != nil {
		return outputErr(out, "start", err.Error())
	}
	units, err := d.units()
	if err != nil {
		return outputErr(out, "start", err.Error())
	}

	result, err := peerengine.Start(dirs, peerengine.StartRequest{
		FarmUser: d.farmUser(), WSL: inWSL, Distro: distro, User: operator, SSHPort: sshPort,
		HubRecords: hubRecordsPattern, HubPathKey: hubregistry.HubPathKey,
	})
	if err != nil {
		return outputErr(out, "start", err.Error())
	}
	fields := map[string]any{"mode": result.Mode, "ssh_port": result.Port, "scripts": scriptPaths(result.Scripts)}
	lacking := result.Lacking
	if !result.Exception {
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
			return output.ErrFields(out, "lym peer start: "+err.Error(), map[string]any{peerEnvelopeKey: fields})
		}
	}
	fields["root_steps"] = rootStepLines(lacking)
	if note := rootStepsNote(lacking); note != "" {
		fields["next"] = note
	} else {
		fields["next"] = "nothing else to do"
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: fields})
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
// It starts the peer service and, in own-user mode, the farm server, and records the peer service as started.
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
	serveOwnUser := mode == peerengine.ModeOwnUser && !record.ServingOff

	if units.Booted != nil && units.Booted() {
		// Lingering comes first, since it starts the user manager that every later `systemctl --user` call needs.
		lingers, err := units.KeepLinger(ctx, operator)
		if err != nil {
			return false, err
		}
		lingerLacking = !lingers
		wanted := []farmserve.Unit{farmserve.PeerServiceUnit(dirs.Lym, stateEnv)}
		if mode == peerengine.ModeOwnUser {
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
	if err := peerengine.RecordPeerServiceStarted(dirs); err != nil {
		return lingerLacking, err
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
			"`, and the unit takes over at the next boot, or at the next `lym machine start` while this machine accepts a peer's hub")
	case server.Running:
		started.started = append(started.started, "the farm server runs")
	default:
		started.started = append(started.started, "the farm server started")
	}
	return lingerLacking, nil
}
