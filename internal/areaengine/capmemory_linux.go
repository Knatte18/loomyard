//go:build linux

// capmemory_linux.go serves the supervisor's cap-memory and kill-scope verbs.

package areaengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// Names of the cgroup v2 mount and of the file in a cgroup whose write of 1 kills every process in it.
const (
	cgroupMount    = "/sys/fs/cgroup"
	cgroupKillFile = "cgroup.kill"
)

// capMemory moves the process req names into a new pane or run scope of the area, capped at req's limit, and records it.
// A run scope yields the CPU.
// A pane scope is delegated, so a program in the pane may make child cgroups below it.
// It sets those properties alone and starts no process for the caller.
// It refuses a process CapAdmission refuses.
func (s *supervisor) capMemory(_ Peer, req Request) Answer {
	if req.Kind != KindPane && req.Kind != KindRun {
		return refusal(fmt.Sprintf("area: a memory cap makes a %s or %s scope, not %q", KindPane, KindRun, req.Kind))
	}
	if req.Limit < 0 {
		return refusal(fmt.Sprintf("area: the memory limit %d is negative", req.Limit))
	}
	// The descriptor is opened ahead of every check, so the checks and the move name one process.
	pidfd, err := unix.PidfdOpen(req.PID, 0)
	if err != nil {
		return refusal(fmt.Sprintf("area: cannot open process %d: %v", req.PID, err))
	}
	defer unix.Close(pidfd)
	if err := HostProc().CapAdmission(req.PID, os.Getpid(), s.launcherPID, s.serverPID(), s.cfg.HubKey); err != nil {
		logger.Info("area: the supervisor refuses a memory cap", "pid", req.PID, "cause", err)
		return refusal(err.Error())
	}
	if exited(pidfd) {
		return refusal(fmt.Sprintf("area: process %d ended while it was checked", req.PID))
	}

	var weight uint64
	if req.Kind == KindRun {
		weight = proc.LowCPUWeight
	}
	unit := madeScopeName(s.cfg.HubKey, req.Kind, req.PID)
	logger.Info("area: the supervisor caps a process through busctl", "pid", req.PID, "scope", unit, "bytes", req.Limit)
	var cgroup string
	s.runOwnChild(func() { cgroup, err = proc.CapScope(req.PID, unit, req.Limit, weight, req.Kind == KindPane) })
	if err != nil {
		logger.Warn("area: the scope was not made", "pid", req.PID, "scope", unit, "err", err)
		return refusal(fmt.Sprintf("area: make the scope %s: %v", unit, err))
	}
	if err := s.recordScope(MadeScope{Name: unit, Kind: req.Kind, PID: req.PID, Cgroup: cgroup}); err != nil {
		logger.Warn("area: the scope is not recorded", "scope", unit, "err", err)
		return refusal(err.Error())
	}
	return Answer{OK: true, Cgroup: cgroup}
}

// killScope kills every process of the scope whose cgroup req names.
// It refuses a cgroup the record does not list as a pane or run scope of the area.
// A scope already emptied and removed is done.
func (s *supervisor) killScope(_ Peer, req Request) Answer {
	s.recordMu.Lock()
	record, _, err := ReadRecord(s.cfg.StateDir)
	s.recordMu.Unlock()
	if err != nil {
		return refusal(err.Error())
	}
	listed := slices.ContainsFunc(record.Scopes, func(scope MadeScope) bool {
		return scope.Cgroup == req.Cgroup && (scope.Kind == KindPane || scope.Kind == KindRun)
	})
	if !listed {
		return refusal(fmt.Sprintf("area: the cgroup %q is no pane or run scope the supervisor made", req.Cgroup))
	}
	logger.Info("area: the supervisor kills a scope", "cgroup", req.Cgroup)
	err = os.WriteFile(filepath.Join(cgroupMount, filepath.FromSlash(req.Cgroup), cgroupKillFile), []byte("1"), 0)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, unix.ENODEV) {
		return refusal(fmt.Sprintf("area: kill the scope %s: %v", req.Cgroup, err))
	}
	return Answer{OK: true}
}

// recordScope adds scope to the supervisor record, in place of an earlier scope of the same name.
func (s *supervisor) recordScope(scope MadeScope) error {
	return s.updateRecord(func(record *Record) { putScope(record, scope) })
}

// putScope adds scope to record, in place of an earlier scope of the same name.
func putScope(record *Record, scope MadeScope) {
	record.Scopes = slices.DeleteFunc(record.Scopes, func(old MadeScope) bool { return old.Name == scope.Name })
	record.Scopes = append(record.Scopes, scope)
}

// updateRecord rewrites the supervisor record with change applied to it.
func (s *supervisor) updateRecord(change func(record *Record)) error {
	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	record, found, err := ReadRecord(s.cfg.StateDir)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("area: the supervisor record in %s is gone; %s", s.cfg.StateDir, restartWayForward)
	}
	change(&record)
	return WriteRecord(s.cfg.StateDir, record)
}

// serverPID answers the process listening on the area's tmux socket, and 0 when none can be told.
func (s *supervisor) serverPID() int {
	conn, err := s.dialServer()
	if err != nil {
		return 0
	}
	defer conn.Close()
	peer, err := readPeer(conn)
	if err != nil {
		logger.Warn("area: cannot tell who listens on the tmux socket", "err", err)
		return 0
	}
	defer peer.close()
	return peer.PID
}

// exited reports whether the process pidfd names has ended.
// A poll that fails reads as ended, since the process can then not be vouched for.
func exited(pidfd int) bool {
	ready, err := unix.Poll([]unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}}, 0)
	return err != nil || ready > 0
}
