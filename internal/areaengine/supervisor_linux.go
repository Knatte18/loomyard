//go:build linux

// supervisor_linux.go runs the area's supervisor: its record, its socket, its launcher and the reaping of its tree.

package areaengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/Knatte18/tenter/tenter"
	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
)

// stateDirMode is the mode of the area state directory, so no other user reads or replaces the supervisor's socket.
const stateDirMode = 0o700

// Supervise runs the supervisor of one hub's area until no process of its tree is left, or until ctx ends.
// It becomes the child subreaper, writes the supervisor record and listens on the supervisor socket.
// It then starts the launcher with the area's environment and sends it the rules and the hub root.
// It brings up the tmux server and serves the verbs of handle.
// It reaps every child and every orphan it adopts.
// It so outlives the server for as long as any process of the tree lives.
// Once a day it refreshes the times of the creel directories.
// A launcher that exits makes every later boot refuse.
func Supervise(ctx context.Context, cfg SuperviseConfig) error {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("area: become the child subreaper: %w", err)
	}
	scope, err := HostProc().scope(os.Getpid())
	if err != nil {
		return fmt.Errorf("area: read the supervisor's own scope: %w", err)
	}
	if err := os.MkdirAll(cfg.StateDir, stateDirMode); err != nil {
		return fmt.Errorf("area: create the area state directory %s: %w", cfg.StateDir, err)
	}
	if err := WriteRecord(cfg.StateDir, Record{PID: os.Getpid(), Scope: scope}); err != nil {
		return err
	}
	listener, err := listenOnSupervisorSocket(cfg.StateDir)
	if err != nil {
		return err
	}
	logRules(cfg)
	launcher, launcherPID, err := startLauncher(cfg)
	if err != nil {
		_ = listener.Close()
		return err
	}
	super := &supervisor{cfg: cfg, launcher: launcher, launcherPID: launcherPID, lastRefresh: cfg.Now()}
	reaped := make(chan struct{})
	go func() {
		super.reapChildren()
		close(reaped)
	}()
	if err := super.ensureServer(); err != nil {
		launcher.markExited()
		_ = listener.Close()
		return err
	}

	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	// A caller waiting on the launcher would hold Serve past its context, so the launcher is cut loose with it.
	stopLauncherWait := context.AfterFunc(serveCtx, launcher.markExited)
	defer stopLauncherWait()
	super.serving = serveCtx
	served := make(chan error, 1)
	go func() { served <- Serve(serveCtx, listener, super.handle) }()
	go super.refreshDaily(serveCtx)

	select {
	case <-reaped:
		stopServing()
		return <-served
	case err := <-served:
		return err
	}
}

// refreshDaily asks every refreshCheckEvery whether the creel directories' times are due, until ctx ends.
func (s *supervisor) refreshDaily(ctx context.Context) {
	var failing logger.Episode
	ticker := time.NewTicker(refreshCheckEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.refreshTimes(s.cfg.Now()); err != nil {
				failing.Fail("area: the creel directories' times were not refreshed", "err", err)
				continue
			}
			failing.Recover("area: the creel directories' times are refreshed again")
		}
	}
}

// listenOnSupervisorSocket removes a socket file a dead supervisor left and listens on the supervisor socket in stateDir.
func listenOnSupervisorSocket(stateDir string) (*net.UnixListener, error) {
	socket := SupervisorSocket(stateDir)
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("area: remove the stale supervisor socket %s: %w", socket, err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("area: listen on the supervisor socket %s: %w", socket, err)
	}
	return listener, nil
}

// logRules logs the kernel's Landlock ABI and every rule the area runs under, with its rights and its source.
func logRules(cfg SuperviseConfig) {
	abi, err := tenter.LandlockABI()
	logger.Info("area: the supervisor starts", "hub", cfg.HubKey, "landlock_abi", abi, "abi_err", err)
	for _, rule := range cfg.Rules {
		logger.Info("area: rule", "path", rule.Path, "rights", fmt.Sprintf("%#x", rule.Access), "source", rule.Source)
	}
}

// startLauncher starts `lym area exec` as the supervisor's child over a socket pair.
// It sends the launcher the rules and the hub root.
// The launcher gets the socket pair's far end as file descriptor 3.
// It gets the area's environment, never the supervisor's own.
// The supervisor's reaping collects the launcher, so this does not wait on it.
func startLauncher(cfg SuperviseConfig) (*Launcher, int, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("area: create the launcher's socket pair: %w", err)
	}
	near := os.NewFile(uintptr(fds[0]), "launcher-near")
	far := os.NewFile(uintptr(fds[1]), "launcher-far")
	defer far.Close()
	nearConn, err := net.FileConn(near)
	_ = near.Close()
	if err != nil {
		return nil, 0, fmt.Errorf("area: wrap the launcher's socket: %w", err)
	}
	conn := nearConn.(*net.UnixConn)

	cmd := exec.Command(cfg.LymBinary, areaCommand, execCommand, supervisorFlag, strconv.Itoa(os.Getpid()))
	cmd.Env = cfg.Env
	cmd.Dir = cfg.HubRoot
	cmd.ExtraFiles = []*os.File{far}
	logger.Info("area: start the launcher", "argv", cmd.Args, "dir", cmd.Dir)
	if err := cmd.Start(); err != nil {
		_ = conn.Close()
		return nil, 0, fmt.Errorf("area: start the launcher %s: %w", cfg.LymBinary, err)
	}
	encoder := json.NewEncoder(conn)
	if err := errors.Join(encoder.Encode(cfg.Rules), encoder.Encode(cfg.HubRoot)); err != nil {
		_ = conn.Close()
		_ = cmd.Process.Kill()
		return nil, 0, fmt.Errorf("area: send the launcher its rules and hub root: %w", err)
	}
	return newLauncher(conn), cmd.Process.Pid, nil
}

// reapChildren waits for every child and adopted orphan of the supervisor until none is left.
// It marks the launcher exited when the launcher is the one reaped.
// The supervisor is the only process that reaps like this.
// It reaps nothing while a child the supervisor waits on itself runs, so that child's own wait gets its status.
func (s *supervisor) reapChildren() {
	for {
		// The wait leaves the exited child in place, and only tells that there is one to reap.
		var info unix.Siginfo
		err := unix.Waitid(unix.P_ALL, 0, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return
		}
		s.reapExited()
	}
}

// reapExited reaps every child that has exited, once no child the supervisor waits on itself runs.
func (s *supervisor) reapExited() {
	s.childWaits.Lock()
	defer s.childWaits.Unlock()
	for {
		var status unix.WaitStatus
		pid, err := unix.Wait4(-1, &status, unix.WNOHANG, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || pid <= 0 {
			return
		}
		logger.Debug("area: the supervisor reaped a process", "pid", pid, "exit_status", status.ExitStatus(), "signaled", status.Signaled())
		if pid == s.launcherPID {
			s.launcher.markExited()
		}
	}
}
