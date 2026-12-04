//go:build linux

// slackrelay_linux.go serves the supervisor's slack-relay verb: the relay it runs outside the area, and its end.

package areaengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// relayStopGrace is how long the relay gets to exit after SIGTERM, and again after SIGKILL.
	relayStopGrace = 10 * time.Second
	// relayPrimeFlag is the flag of the relay's command that names the prime worktree.
	relayPrimeFlag = "--prime"
	// relayWorkingDir is the relay's working directory, which lies under no hub.
	relayWorkingDir = "/"
)

// relayPrimeWayForward is the way past a prime the supervisor starts no relay for.
const relayPrimeWayForward = "way forward: run `lym slack start` from a pane of the hub's prime"

// slackRelay serves a request on the area's Slack relay, which runs outside the area as the supervisor's child.
// It starts only that relay, with fixed arguments, and answers no token.
// A refusal names the way forward.
func (s *supervisor) slackRelay(_ Peer, req Request) Answer {
	switch req.Action {
	case RelayActionStart:
		return s.startRelay(req.Argument)
	case RelayActionStop:
		s.relayMu.Lock()
		defer s.relayMu.Unlock()
		if err := s.endRelay(); err != nil {
			return refusal(fmt.Sprintf("area: end the Slack relay: %v; %s", err, restartWayForward))
		}
		return Answer{OK: true}
	case RelayActionPresence:
		changed, err := s.cfg.SetPresence(req.Argument)
		if err != nil {
			return refusal(err.Error())
		}
		return Answer{OK: true, RelayStatus: strconv.FormatBool(changed)}
	case RelayActionStatus:
		status, err := s.cfg.RelayStatus()
		if err != nil {
			return refusal(err.Error())
		}
		return Answer{OK: true, RelayStatus: status}
	default:
		return refusal(fmt.Sprintf("area: %s knows no action %q; %s", VerbSlackRelay, req.Action, restartWayForward))
	}
}

// startRelay starts the hub's relay for the prime worktree named prime, unless the one it started still runs.
func (s *supervisor) startRelay(prime string) Answer {
	if !namesDirectoryIn(s.cfg.HubRoot, prime) {
		return refusal(fmt.Sprintf("area: %q names no directory directly under the hub root %s; %s", prime, s.cfg.HubRoot, relayPrimeWayForward))
	}
	s.relayMu.Lock()
	defer s.relayMu.Unlock()
	if s.relay != nil && !exited(s.relay.pidfd) {
		return Answer{OK: true}
	}
	if err := s.endRelay(); err != nil {
		return refusal(fmt.Sprintf("area: clear the Slack relay that ended: %v; %s", err, restartWayForward))
	}
	if err := s.cfg.RelayConfigured(); err != nil {
		return refusal(err.Error())
	}

	argv := append(slices.Clone(s.cfg.RelayArgv), relayPrimeFlag, prime)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = relayWorkingDir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	logger.Info("area: the supervisor starts the Slack relay", "argv", cmd.Args, "dir", cmd.Dir)
	var pidfd int
	var err error
	// The supervisor reaps nothing until the descriptor is open, so it names the started process.
	// The supervisor's reaping collects the relay.
	s.runOwnChild(func() {
		if err = cmd.Start(); err != nil {
			return
		}
		if pidfd, err = unix.PidfdOpen(cmd.Process.Pid, 0); err != nil {
			err = errors.Join(err, cmd.Process.Kill())
		}
	})
	if err != nil {
		return refusal(fmt.Sprintf("area: start the Slack relay: %v; %s", err, restartWayForward))
	}
	s.relay = &relayChild{pid: cmd.Process.Pid, pidfd: pidfd}
	if err := s.updateRecord(func(record *Record) { record.RelayPID = cmd.Process.Pid }); err != nil {
		return refusal(errors.Join(err, s.endRelay()).Error())
	}
	return Answer{OK: true}
}

// endRelay ends the relay the supervisor started, with SIGTERM and then SIGKILL, and drops it from the record.
// It does nothing when none was started.
// The caller holds relayMu.
func (s *supervisor) endRelay() error {
	if s.relay == nil {
		return nil
	}
	if !exited(s.relay.pidfd) {
		logger.Info("area: the supervisor ends the Slack relay", "pid", s.relay.pid)
		gone := false
		for _, signal := range []unix.Signal{unix.SIGTERM, unix.SIGKILL} {
			if err := unix.PidfdSendSignal(s.relay.pidfd, signal, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
				return fmt.Errorf("signal the process %d: %w", s.relay.pid, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), relayStopGrace)
			hasExited, err := awaitExit(ctx, s.relay.pidfd, nil)
			cancel()
			if err != nil {
				return err
			}
			if hasExited {
				gone = true
				break
			}
		}
		if !gone {
			return fmt.Errorf("the process %d outlived SIGKILL", s.relay.pid)
		}
	}
	_ = unix.Close(s.relay.pidfd)
	s.relay = nil
	return s.updateRecord(func(record *Record) { record.RelayPID = 0 })
}

// namesDirectoryIn reports whether name is a single path element that names a directory, and no link, in parent.
func namesDirectoryIn(parent, name string) bool {
	if name == "" || name == "." || name == ".." || name != filepath.Base(name) {
		return false
	}
	info, err := os.Lstat(filepath.Join(parent, name))
	return err == nil && info.IsDir()
}
