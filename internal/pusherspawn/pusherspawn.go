// Package pusherspawn starts the detached process of a push target's background pusher.
// The process runs in the hub's Bolt directory and is registered under the hub's owner.
// It appends its standard error to its target's stderr file.
// It judges no start condition: whether a pusher may start is its caller's to decide.
package pusherspawn

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// Request is one detached pusher process to start.
type Request struct {
	// Args is the command line after the lym binary.
	Args []string
	// Dir is the directory the process starts in.
	Dir string
	// RunProcDir is the directory of the owner records the process is registered in.
	RunProcDir string
	// Owner is the owner the process is registered under.
	Owner string
	// Role is the role the process is registered as.
	Role string
	// Stderr is the file the process appends its standard error to.
	Stderr string
}

// NewRequest returns the request of the pusher flags name in hub, registered as role.
// The process starts in the hub's Bolt directory, outside every pair, so a removal of a pair leaves it standing.
// It is registered under the hub's owner, so no run's teardown, cancel or hand-over reaches it.
func NewRequest(hub string, flags fabriclayout.PusherFlags, role string) Request {
	return Request{
		Args:       fabriclayout.PusherCommand(flags),
		Dir:        fabriclayout.BoltDir(hub),
		RunProcDir: fabriclayout.RunProcDir(hub),
		Owner:      runproc.HubOwner,
		Role:       role,
		Stderr:     fabriclayout.PusherStatePath(hub, flags, fabriclayout.PusherStderrSuffix),
	}
}

// Start starts the detached, windowless process req describes from the lym binary at exe, and registers it.
// A failed registration is logged and never fails the start, since the pusher is already running.
// A stderr file that cannot be opened is logged too, and the process starts with its standard error discarded.
func Start(exe string, req Request) error {
	cmd := exec.Command(exe, req.Args...)
	cmd.Dir = req.Dir
	if stderr, err := openStderrFile(req.Stderr); err != nil {
		logger.Warn("pusherspawn: the pusher's standard error is discarded, so a takeover captures no goroutine stacks of it",
			"path", req.Stderr, "error", err)
	} else {
		defer stderr.Close()
		cmd.Stderr = stderr
	}
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		logger.Warn("pusherspawn: spawn the pusher failed", "exe", exe, "args", req.Args, "dir", req.Dir, "error", err)
		return fmt.Errorf("pusherspawn: spawn the pusher: %w", err)
	}
	proc.Reap(cmd)
	pid := cmd.Process.Pid
	logger.Info("pusherspawn: spawned the pusher", "exe", exe, "args", req.Args, "dir", req.Dir, "pid", pid)
	if err := runproc.Register(req.RunProcDir, req.Owner, runproc.ChildRecord(pid, req.Role, cmd.Args)); err != nil {
		logger.Warn("pusherspawn: the pusher is not registered", "owner", req.Owner, "pid", pid, "error", err)
	}
	return nil
}

// openStderrFile opens the stderr file at path for appending, creating it and its directory when absent.
func openStderrFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}
