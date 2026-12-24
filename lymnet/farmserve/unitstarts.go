// unitstarts.go starts the peer service and the own-user farm server, through their units or directly.

package farmserve

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// farmServerBound bounds the wait for a started farm server to say that it serves, and for its start probe.
// Start probes take seconds, and a loaded machine stretches them.
const farmServerBound = 2 * time.Minute

// UnitStarts starts the peer service and the own-user farm server:
// through the process's unit where systemd has it loaded, and as a detached process otherwise.
type UnitStarts struct {
	// Units reaches the user's systemd manager.
	Units UserUnits
	// Lym is the path of the lym that is started.
	Lym string
	// StateDir is the per-user lym state directory.
	StateDir string
	// Probe runs the own-user start probe with flags beside its own; nil runs Lym's.
	Probe func(lym string, flags ...string) error
	// SpawnOwnUser starts the own-user server detached and reports whether one served already;
	// nil starts the process.
	SpawnOwnUser func(lym, stateDir string) (bool, error)
	// SpawnPeerService starts the peer service detached; nil starts the process.
	SpawnPeerService func(lym, stateDir string) error
	// CommandLine returns the arguments of the live process pid, the program first, and none when they cannot be read;
	// nil reads them from /proc.
	CommandLine func(pid int) []string
}

// StartOutcome says what a start found.
type StartOutcome struct {
	// Running says the process served before this call.
	Running bool
	// Outside says it serves outside its unit, which therefore was not started.
	Outside bool
	// PID is the own-user server's pid when it serves outside its unit.
	PID int
}

// OwnUserServer starts the own-user farm server unless one serves already.
// A start through the unit runs the start probe first, whose refusal the unit's start would not show.
// The probe leaves swap to a unit whose loaded file limits it, and judges any other start by the swap of this process.
func (s UnitStarts) OwnUserServer(ctx context.Context) (StartOutcome, error) {
	probe, spawnServer := s.Probe, s.SpawnOwnUser
	if probe == nil {
		probe = probeOwnUser
	}
	if spawnServer == nil {
		spawnServer = startOwnUserServer
	}
	direct := func() (StartOutcome, error) {
		running, err := spawnServer(s.Lym, s.StateDir)
		return StartOutcome{Running: running}, err
	}
	state, usable, err := s.unitState(ctx, netdirs.OwnFarmServerUnitName)
	switch {
	case err != nil:
		return StartOutcome{}, err
	case !usable:
		return direct()
	case state.Active:
		return StartOutcome{Running: true}, nil
	case !state.Loaded:
		return direct()
	}
	pid, serves, err := s.OwnUserServes()
	if err != nil {
		return StartOutcome{}, err
	}
	if serves {
		return StartOutcome{Running: true, Outside: true, PID: pid}, nil
	}
	var flags []string
	if !state.NeedDaemonReload && s.Units.limitsSwap(netdirs.OwnFarmServerUnitName) {
		flags = append(flags, AheadOfUnitFlag)
	}
	if err := probe(s.Lym, flags...); err != nil {
		return StartOutcome{}, err
	}
	return StartOutcome{}, s.Units.Start(ctx, netdirs.OwnFarmServerUnitName)
}

// StopOwnUserServer ends the own-user farm server, and disables its unit when it runs through that.
// Where none runs it does nothing.
func (s UnitStarts) StopOwnUserServer(ctx context.Context) error {
	state, usable, err := s.unitState(ctx, netdirs.OwnFarmServerUnitName)
	if err != nil {
		return err
	}
	if usable && state.Active {
		return s.Units.Disable(ctx, netdirs.OwnFarmServerUnitName, true)
	}
	pid, serves, err := s.OwnUserServes()
	if err != nil || !serves {
		return err
	}
	return terminate(strconv.Itoa(pid))
}

// PeerService starts the peer service unless one runs already.
// A direct start beside a running service ends at once, so it reads as a start.
func (s UnitStarts) PeerService(ctx context.Context) (StartOutcome, error) {
	spawnService := s.SpawnPeerService
	if spawnService == nil {
		spawnService = startPeerService
	}
	state, usable, err := s.unitState(ctx, netdirs.PeerServiceUnitName)
	switch {
	case err != nil:
		return StartOutcome{}, err
	case !usable, !state.Active && !state.Loaded:
		return StartOutcome{}, spawnService(s.Lym, s.StateDir)
	case state.Active:
		return StartOutcome{Running: true}, nil
	}
	// A unit start beside a service outside the unit would fail only after systemctl returned, unseen here.
	outside, err := s.peerServiceLocked()
	if err != nil {
		return StartOutcome{}, err
	}
	if outside {
		return StartOutcome{Running: true, Outside: true}, nil
	}
	return StartOutcome{}, s.Units.Start(ctx, netdirs.PeerServiceUnitName)
}

// RestartPeerService restarts a peer service that runs through its unit.
// One that runs outside its unit is left as it is and reported so, and where none runs nothing happens.
func (s UnitStarts) RestartPeerService(ctx context.Context) (StartOutcome, error) {
	state, usable, err := s.unitState(ctx, netdirs.PeerServiceUnitName)
	if err != nil {
		return StartOutcome{}, err
	}
	if usable && state.Active {
		return StartOutcome{Running: true}, s.Units.Restart(ctx, netdirs.PeerServiceUnitName)
	}
	outside, err := s.peerServiceLocked()
	if err != nil {
		return StartOutcome{}, err
	}
	return StartOutcome{Running: outside, Outside: outside}, nil
}

// peerServiceLocked reports whether a process holds the peer service's lock.
// The service writes no pid file, so the lock is what tells that one runs.
func (s UnitStarts) peerServiceLocked() (bool, error) {
	peersDir := filepath.Join(s.StateDir, netdirs.PeersDirName)
	if err := os.MkdirAll(peersDir, peersDirMode); err != nil {
		return false, fmt.Errorf("farmserve: make the peers directory: %w", err)
	}
	lock, free, err := filelock.TryAcquire(filepath.Join(peersDir, netdirs.PeerServiceLockName))
	if err != nil {
		return false, fmt.Errorf("farmserve: check the peer service's lock: %w", err)
	}
	if !free {
		return true, nil
	}
	if err := lock.Release(); err != nil {
		return false, fmt.Errorf("farmserve: release the peer service's lock: %w", err)
	}
	return false, nil
}

// unitState returns the state of the unit name, and reports false on a machine where no unit can be used.
func (s UnitStarts) unitState(ctx context.Context, name string) (UnitState, bool, error) {
	if s.Units.Booted == nil || !s.Units.Booted() {
		return UnitState{}, false, nil
	}
	state, err := s.Units.State(ctx, name)
	switch {
	case errors.Is(err, ErrNoUserBus):
		return UnitState{}, false, nil
	case err != nil:
		return UnitState{}, false, fmt.Errorf("%w; way forward: run `systemctl --user status %s`, "+
			"then run the same command again", err, name)
	}
	return state, true, nil
}

// startOwnUserServer starts `<lym> farm serve -own-user` as a process that outlives this one.
// It returns once the server serves, and reports true when another one does already.
// Any other end of the process is an error that carries what it wrote, its refusal and way forward among it.
func startOwnUserServer(lym, stateDir string) (bool, error) {
	installDir := filepath.Join(stateDir, netdirs.OwnFarmInstallDirName)
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return false, fmt.Errorf("make the farm server's directory: %w", err)
	}
	logPath := filepath.Join(installDir, netdirs.OwnFarmStartLogName)
	log, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return false, fmt.Errorf("open the farm server's start log: %w", err)
	}
	defer log.Close()
	// A server that serves already may still hold the log, so this start's lines are told by where they begin.
	info, err := log.Stat()
	if err != nil {
		return false, fmt.Errorf("read the farm server's start log: %w", err)
	}

	cmd := spawn.Command(context.Background(), lym, OwnUserServeArgs()...)
	// The server outlives this command, so it keeps no hold on the directory the command ran in.
	cmd.Dir = installDir
	cmd.Stderr = log
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	spawn.Detach(cmd)
	const what = "the own-user farm server"
	netlog.Info("farmserve: starting the own-user farm server", "exe", lym, "log", logPath)
	if err := spawn.Start(cmd, what); err != nil {
		return false, fmt.Errorf("start %s: %w", lym, err)
	}
	ready := make(chan bool, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		ready <- strings.TrimSpace(line) == OwnUserReadyLine
	}()
	select {
	case serves := <-ready:
		if serves {
			spawn.Reap(cmd, what)
			return false, nil
		}
	case <-time.After(farmServerBound):
		spawn.Reap(cmd, what)
		return false, fmt.Errorf("the farm server has not said within %s that it serves; way forward: read %s",
			farmServerBound, logPath)
	}

	err = spawn.Wait(cmd, what)
	var exited *exec.ExitError
	if errors.As(err, &exited) && exited.ExitCode() == RunningExit {
		return true, nil
	}
	return false, endedBeforeServing(err, logPath, info.Size())
}

// startPeerService starts `<lym> farm peer-service` as a process that outlives this one.
// Its output is appended to a log in the peers directory.
func startPeerService(lym, stateDir string) error {
	peersDir := filepath.Join(stateDir, netdirs.PeersDirName)
	if err := os.MkdirAll(peersDir, peersDirMode); err != nil {
		return fmt.Errorf("farmserve: make the peers directory: %w", err)
	}
	log, err := os.OpenFile(filepath.Join(peersDir, netdirs.PeerServiceLogName), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("farmserve: open the peer service's log: %w", err)
	}
	defer log.Close()
	cmd := spawn.Command(context.Background(), lym, farmwire.FarmCommand, peerServiceMode)
	cmd.Dir = peersDir
	cmd.Stdout, cmd.Stderr = log, log
	spawn.Detach(cmd)
	const what = "the peer service"
	if err := spawn.Start(cmd, what); err != nil {
		return fmt.Errorf("farmserve: start %s: %w", lym, err)
	}
	spawn.Reap(cmd, what)
	return nil
}

// OwnUserServes returns the pid of the running own-user server, and reports whether one runs.
// It takes no lock, so it never keeps a starting server from the server's own.
func (s UnitStarts) OwnUserServes() (int, bool, error) {
	// A killed server leaves its pid file, so a process with that pid and another command line reads as no server.
	commandLine := s.CommandLine
	if commandLine == nil {
		commandLine = readCommandLine
	}
	path := filepath.Join(s.StateDir, netdirs.OwnFarmInstallDirName, netdirs.FarmServerPidName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("farmserve: read the farm server's pid file: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, false, fmt.Errorf("farmserve: the farm server's pid file %s holds no pid: %w", path, err)
	}
	if _, lives := spawn.StartTime(pid); !lives || !isOwnUserServer(commandLine(pid)) {
		return 0, false, nil
	}
	return pid, true, nil
}

// isOwnUserServer reports whether args is the command line of an own-user server.
func isOwnUserServer(args []string) bool {
	return len(args) > 3 && args[1] == farmwire.FarmCommand && args[2] == farmwire.ServeMode &&
		slices.Contains(args[3:], OwnUserFlag)
}

// readCommandLine returns the arguments of the process pid.
// It returns none when they cannot be read, as of a process that ended.
func readCommandLine(pid int) []string {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

// probeOwnUser runs the own-user start probe of lym with flags and returns what a failed one wrote as its error.
func probeOwnUser(lym string, flags ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), farmServerBound)
	defer cancel()
	args := append([]string{farmwire.FarmCommand, probeMode, OwnUserFlag}, flags...)
	cmd := spawn.Command(ctx, lym, args...)
	var written bytes.Buffer
	cmd.Stdout, cmd.Stderr = &written, &written
	err := spawn.Run(cmd, "the own-user start probe")
	if err == nil {
		return nil
	}
	if text := strings.TrimSpace(written.String()); text != "" {
		return errors.New(text)
	}
	return fmt.Errorf("farmserve: the own-user start probe wrote nothing: %w; way forward: run `%s %s`",
		err, lym, strings.Join(args, " "))
}
