//go:build linux

// launcher_linux.go is the body of `lym area exec`: the one process that restricts itself and starts every area process.

package areaengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/logger"
)

// launcherOutputTail is how much of a failed process's output the launcher's answer carries.
const launcherOutputTail = 2000

// ServeLauncher restricts the calling process and starts the processes the supervisor asks for, over conn.
// It refuses unless the peer of conn is both its parent and supervisorPID, so a launcher run by hand refuses;
// way forward: `lym area start` from a host shell starts it.
// It reads the area's rules and the hub root from conn, and restricts itself to those rules with tenter.
// It then answers each StartRequest with a StartAnswer until conn closes.
// A child starts with the launcher's own environment.
// Its directory is the request's, under the hub root, entered with no symbolic link followed.
// Every child is logged and reaped here, so each process of the area descends from the one restriction.
func ServeLauncher(conn *net.UnixConn, supervisorPID int) error {
	peer, err := readPeer(conn)
	if err != nil {
		return fmt.Errorf("area: the launcher cannot tell its supervisor: %w; %s", err, launcherStartWayForward)
	}
	peer.close()
	if peer.PID != os.Getppid() || peer.PID != supervisorPID {
		return fmt.Errorf("area: the launcher's socket peer is process %d, and its parent is process %d, not supervisor %d; %s",
			peer.PID, os.Getppid(), supervisorPID, launcherStartWayForward)
	}
	decoder := json.NewDecoder(conn)
	var rules []tenter.Rule
	if err := decoder.Decode(&rules); err != nil {
		return fmt.Errorf("area: read the launcher's rules: %w", err)
	}
	var hubRoot string
	if err := decoder.Decode(&hubRoot); err != nil {
		return fmt.Errorf("area: read the launcher's hub root: %w", err)
	}
	if err := tenter.Restrict(rules); err != nil {
		return fmt.Errorf("area: the launcher cannot restrict itself: %w; %s", err, launcherStartWayForward)
	}
	encoder := json.NewEncoder(conn)
	for {
		var req StartRequest
		if err := decoder.Decode(&req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("area: read a start request: %w", err)
		}
		if err := encoder.Encode(startProcess(hubRoot, req)); err != nil {
			return fmt.Errorf("area: answer a start request: %w", err)
		}
	}
}

// launcherStartWayForward is the way to start a launcher that refused to run.
const launcherStartWayForward = "way forward: run `lym area start` from a host shell, which starts the launcher"

// startProcess starts the process req describes as the launcher's child, in req.Dir under hubRoot, and answers for it.
// A request that waits answers after the process exited, with the process's output when it failed.
// Any other child is reaped in the background, its standard output in the request's output file when it names one.
func startProcess(hubRoot string, req StartRequest) StartAnswer {
	if len(req.Argv) == 0 {
		return StartAnswer{Error: "the request names no program"}
	}
	if err := ChdirBeneath(hubRoot, req.Dir); err != nil {
		return StartAnswer{Error: err.Error()}
	}
	cmd := exec.Command(req.Argv[0], req.Argv[1:]...)
	logger.Info("area: the launcher starts a process", "argv", cmd.Args, "dir", req.Dir, "wait", req.Wait)
	if req.Wait {
		output, err := cmd.CombinedOutput()
		logger.Info("area: a process the launcher waited on ended", "argv0", req.Argv[0], "err", err)
		if err != nil {
			return StartAnswer{Error: fmt.Sprintf("%v: %s", err, tail(output, launcherOutputTail))}
		}
		return StartAnswer{PID: cmd.Process.Pid}
	}
	if req.Output != "" {
		// O_NONBLOCK keeps a pipe planted at the path from holding the open until a reader comes.
		output, err := OpenBeneath(hubRoot, req.Output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NONBLOCK, 0o600)
		if err != nil {
			return StartAnswer{Error: err.Error()}
		}
		// The child holds a descriptor of its own once it has started.
		defer output.Close()
		cmd.Stdout = output
	}
	if err := cmd.Start(); err != nil {
		return StartAnswer{Error: err.Error()}
	}
	go func() {
		err := cmd.Wait()
		logger.Info("area: a process the launcher started ended", "argv0", req.Argv[0], "pid", cmd.Process.Pid, "err", err)
	}()
	return StartAnswer{PID: cmd.Process.Pid}
}

// tail returns the last limit bytes of output as text.
func tail(output []byte, limit int) string {
	if len(output) > limit {
		output = output[len(output)-limit:]
	}
	return string(output)
}
