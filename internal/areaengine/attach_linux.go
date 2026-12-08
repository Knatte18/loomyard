//go:build linux

// attach_linux.go serves the supervisor's attach-scope verb: an attach client's entry into its scope and its end.

package areaengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// The ways past a refused attach.
const (
	filteredAttachWayForward = "way forward: attach from a terminal whose shell carries no seccomp filter, such as a Konsole window"
	attachScopeWayForward    = "way forward: attach from a desktop terminal, such as a Konsole window, whose session reaches the user bus"
)

// attachScope serves an attach client.
// The action AttachEnter moves the calling process into an attach scope of its own and records it.
// It answers the rules the client restricts itself to and the directory of the tmux socket.
// It refuses a caller that carries a seccomp filter.
// The action AttachWait is accepted only from the parent of the process req names.
// It answers once that process has exited and, when it had entered, its scope is ended.
// A refusal names the way forward.
func (s *supervisor) attachScope(peer Peer, req Request) Answer {
	switch req.Action {
	case AttachEnter:
		return s.enterAttachScope(peer)
	case AttachWait:
		return s.awaitAttachClient(peer, req.PID)
	default:
		return refusal(fmt.Sprintf("area: %s knows no action %q; %s", VerbAttachScope, req.Action, restartWayForward))
	}
}

// enterAttachScope moves the peer into a new attach scope, records it and starts the watch for its exit.
func (s *supervisor) enterAttachScope(peer Peer) Answer {
	// The descriptor is opened ahead of every check, so the checks, the move and the watch name one process.
	pidfd, err := unix.PidfdOpen(peer.PID, 0)
	if err != nil {
		return refusal(fmt.Sprintf("area: cannot open the attach client %d: %v; %s", peer.PID, err, attachScopeWayForward))
	}
	watched := false
	defer func() {
		if !watched {
			_ = unix.Close(pidfd)
		}
	}()
	filters, err := HostProc().seccompFilters(peer.PID)
	if err != nil {
		return refusal(fmt.Sprintf("area: cannot read the seccomp filters of the attach client %d: %v; %s", peer.PID, err, filteredAttachWayForward))
	}
	if filters > 0 {
		return refusal(fmt.Sprintf("area: the attach client %d carries a seccomp filter; %s", peer.PID, filteredAttachWayForward))
	}
	if peer.PIDFD >= 0 && exited(peer.PIDFD) {
		return refusal(fmt.Sprintf("area: the attach client %d ended while it was checked; %s", peer.PID, attachScopeWayForward))
	}
	client := s.attachmentOf(peer.PID)
	if !s.beginEntry(client) {
		return refusal(fmt.Sprintf("area: process %d is an attach client already; %s", peer.PID, attachScopeWayForward))
	}

	unit := AttachScopeName(s.cfg.HubKey, peer.PID)
	logger.Info("area: the supervisor makes an attach scope through busctl", "pid", peer.PID, "scope", unit)
	var cgroup string
	s.runOwnChild(func() { cgroup, err = proc.StartScope(peer.PID, unit) })
	if err == nil {
		err = s.updateRecord(func(record *Record) {
			putScope(record, MadeScope{Name: unit, Kind: KindAttach, PID: peer.PID, Cgroup: cgroup})
			record.Attaches = append(record.Attaches, AttachClient{PID: peer.PID, Scope: unit})
		})
	}
	if err != nil {
		logger.Warn("area: the attach scope was not made", "pid", peer.PID, "scope", unit, "err", err)
		s.dropAttachment(peer.PID, client)
		return refusal(fmt.Sprintf("area: no scope %s could be made: %v; %s", unit, err, attachScopeWayForward))
	}
	close(client.entered)
	watched = true
	go s.endAfterExit(pidfd, peer.PID, unit, client)
	tmuxSocketDir := filepath.Join(s.cfg.AreaRoot, tmuxSocketDirName())
	return Answer{OK: true, Rules: AttachRuleset(s.cfg.Rules, tmuxSocketDir), TmuxSocketDir: tmuxSocketDir}
}

// awaitAttachClient answers the parent of the process pid once pid has exited and any attach scope it entered is ended.
// A wait that arrives before the process entered its scope waits for the entry or the exit.
func (s *supervisor) awaitAttachClient(peer Peer, pid int) Answer {
	// The descriptor is opened ahead of the parent check, so the check and the wait name one process.
	pidfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return refusal(fmt.Sprintf("area: cannot open the attach client %d: %v; %s", pid, err, restartWayForward))
	}
	defer unix.Close(pidfd)
	parent, err := HostProc().parentPID(pid)
	if err != nil {
		return refusal(fmt.Sprintf("area: cannot tell the parent of process %d: %v; %s", pid, err, restartWayForward))
	}
	if parent != peer.PID {
		return refusal(fmt.Sprintf("area: only the parent of process %d waits for it, and process %d is not; %s", pid, peer.PID, restartWayForward))
	}
	client := s.attachmentOf(pid)
	hasExited, err := awaitExit(s.serving, pidfd, client.entered)
	if err != nil {
		return refusal(fmt.Sprintf("area: wait for the attach client %d: %v; %s", pid, err, restartWayForward))
	}
	stopping := refusal(fmt.Sprintf("area: the supervisor is stopping while process %d is attached; %s", pid, restartWayForward))
	select {
	case <-client.entered:
		select {
		case <-client.ended:
			if client.failure != nil {
				return refusal(fmt.Sprintf("area: end the scope of the attach client %d: %v; %s", pid, client.failure, restartWayForward))
			}
			return Answer{OK: true}
		case <-s.serving.Done():
			return stopping
		}
	default:
	}
	if !hasExited {
		return stopping
	}
	s.dropAttachment(pid, client)
	return Answer{OK: true}
}

// endAfterExit waits for the attach client pidfd names to exit, ends its scope and drops it from the record.
// It closes pidfd.
// A supervisor that stops serving leaves the client and its scope alone.
func (s *supervisor) endAfterExit(pidfd, pid int, unit string, client *attachment) {
	defer unix.Close(pidfd)
	hasExited, err := awaitExit(s.serving, pidfd, nil)
	if err == nil && !hasExited {
		return
	}
	if err == nil {
		err = s.endAttachScope(unit)
	}
	if err != nil {
		logger.Warn("area: an attach scope is not ended", "pid", pid, "scope", unit, "err", err)
	}
	client.failure = err
	s.dropAttachment(pid, client)
	close(client.ended)
}

// endAttachScope stops the attach scope unit, waits until it holds no process and drops it from the record.
func (s *supervisor) endAttachScope(unit string) error {
	logger.Info("area: the supervisor stops an attach scope", "scope", unit)
	var err error
	s.runOwnChild(func() { err = proc.StopScope(unit) })
	if err != nil {
		return err
	}
	if err := HostProc().AwaitEmptyScope(unit); err != nil {
		return err
	}
	return s.updateRecord(func(record *Record) {
		record.Scopes = slices.DeleteFunc(record.Scopes, func(scope MadeScope) bool { return scope.Name == unit })
		record.Attaches = slices.DeleteFunc(record.Attaches, func(client AttachClient) bool { return client.Scope == unit })
	})
}

// attachmentOf answers the state of the attach client pid, new when the supervisor holds none.
func (s *supervisor) attachmentOf(pid int) *attachment {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	client, found := s.attachments[pid]
	if !found {
		client = &attachment{entered: make(chan struct{}), ended: make(chan struct{})}
		if s.attachments == nil {
			s.attachments = map[int]*attachment{}
		}
		s.attachments[pid] = client
	}
	return client
}

// beginEntry marks the entry of client as under way, and answers false when it already is or was.
func (s *supervisor) beginEntry(client *attachment) bool {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	if client.entering {
		return false
	}
	client.entering = true
	return true
}

// dropAttachment forgets client, unless pid has since got another state.
func (s *supervisor) dropAttachment(pid int, client *attachment) {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	if s.attachments[pid] == client {
		delete(s.attachments, pid)
	}
}

// awaitExit blocks until the process pidfd names exits, ctx ends or stop closes, and reports whether the process exited.
// The kernel marks an exited process's pidfd with POLLIN, and a reaped one's with POLLHUP.
func awaitExit(ctx context.Context, pidfd int, stop <-chan struct{}) (bool, error) {
	wake, waker, err := os.Pipe()
	if err != nil {
		return false, fmt.Errorf("area: create the pipe that ends a wait: %w", err)
	}
	defer wake.Close()
	returned := make(chan struct{})
	defer close(returned)
	// Closing the pipe's write end wakes the poll.
	go func() {
		select {
		case <-ctx.Done():
		case <-stop:
		case <-returned:
		}
		_ = waker.Close()
	}()
	polled := []unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}, {Fd: int32(wake.Fd()), Events: unix.POLLIN}}
	for {
		_, err := unix.Poll(polled, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("area: poll a process descriptor: %w", err)
		}
		return polled[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0, nil
	}
}
