// farmserver.go is the step of `lym machine start` that starts the farm server in own-user mode.

package machinecli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/lymnet/peerengine"
)

// startRunning is the outcome of a farm server that serves already.
const startRunning = "running"

// farmServerBound bounds the wait for a started farm server to say that it serves.
// Its start probes take seconds, and a loaded machine stretches them.
const farmServerBound = 2 * time.Minute

// startFarmServer is the outcome of the own-user farm server under `lym machine start`.
type startFarmServer struct {
	// Outcome is startStarted, startRunning or startFailed.
	Outcome string `json:"outcome"`
	// Detail says why the server did not start, with its way forward.
	Detail string `json:"detail,omitempty"`
}

// startOwnUserServer starts the farm server through lymPath when the peer record serves peers in own-user mode.
// It returns nil for a machine that does not serve so, or whose serving is off.
// A server that serves already is left alone.
func startOwnUserServer(d deps, lymPath string) *startFarmServer {
	failed := func(err error) *startFarmServer {
		return &startFarmServer{Outcome: startFailed, Detail: err.Error()}
	}
	record, err := d.peerRecord()
	if err != nil {
		return failed(fmt.Errorf("%w; way forward: fix the record it names, then run lym machine start again", err))
	}
	if record.Mode != peerengine.ModeOwnUser || record.ServingOff {
		return nil
	}
	running, err := d.farmServer(lymPath)
	switch {
	case err != nil:
		return failed(err)
	case running:
		return &startFarmServer{Outcome: startRunning}
	}
	return &startFarmServer{Outcome: startStarted}
}

// readPeerRecord reads this machine's peer record.
func readPeerRecord() (peerengine.Record, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return peerengine.Record{}, err
	}
	return peerengine.ReadRecord(dirs)
}

// spawnOwnUserServer starts `<lymPath> farm serve -own-user` as a process that outlives this one.
// It returns once the server serves, and reports true when another one does already.
// Any other end of the process is an error that carries what it wrote, its refusal and way forward among it.
func spawnOwnUserServer(lymPath string) (bool, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return false, err
	}
	installDir := filepath.Join(dirs.State, lymdirs.OwnFarmInstallDirName)
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return false, fmt.Errorf("make the farm server's directory: %w", err)
	}
	logPath := filepath.Join(installDir, lymdirs.OwnFarmStartLogName)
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

	cmd := exec.Command(lymPath, farmserve.OwnUserServeArgs()...)
	// The server outlives this command, so it keeps no hold on the directory the command ran in.
	cmd.Dir = installDir
	cmd.Stderr = log
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	proc.Detach(cmd)
	logger.Info("machinecli: spawning the own-user farm server", "exe", lymPath, "log", logPath)
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("start %s: %w", lymPath, err)
	}
	ready := make(chan bool, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		ready <- strings.TrimSpace(line) == farmserve.OwnUserReadyLine
	}()
	select {
	case serves := <-ready:
		if serves {
			proc.Reap(cmd)
			return false, nil
		}
	case <-time.After(farmServerBound):
		proc.Reap(cmd)
		return false, fmt.Errorf("the farm server has not said within %s that it serves; way forward: read %s",
			farmServerBound, logPath)
	}

	err = cmd.Wait()
	logger.Info("machinecli: the own-user farm server did not stay", "pid", cmd.Process.Pid, "err", err)
	var exited *exec.ExitError
	if errors.As(err, &exited) && exited.ExitCode() == farmserve.RunningExit {
		return true, nil
	}
	written, readErr := os.ReadFile(logPath)
	if readErr == nil && int64(len(written)) > info.Size() {
		return false, errors.New(strings.TrimSpace(string(written[info.Size():])))
	}
	cause := errors.Join(err, readErr)
	if cause == nil {
		return false, errors.New("the farm server ended before it served and wrote nothing; way forward: run lym machine start again")
	}
	return false, fmt.Errorf("the farm server ended before it served: %w; way forward: read %s", cause, logPath)
}
