//go:build !linux

// supervisor_other.go refuses to run the supervisor, the launcher and the scope verbs.
// It does so on a platform that cannot run an area.

package areaengine

import (
	"context"
	"errors"
	"net"
)

// Supervise refuses with errors.ErrUnsupported, since no area runs on this platform.
func Supervise(ctx context.Context, cfg SuperviseConfig) error {
	return errors.ErrUnsupported
}

// ServeLauncher refuses with errors.ErrUnsupported, since no area runs on this platform.
func ServeLauncher(conn *net.UnixConn, supervisorPID int) error {
	return errors.ErrUnsupported
}

// attachScope refuses, since no area runs on this platform.
func (s *supervisor) attachScope(Peer, Request) Answer {
	return refusal(errors.ErrUnsupported.Error())
}

// capMemory refuses, since no area runs on this platform.
func (s *supervisor) capMemory(Peer, Request) Answer {
	return refusal(errors.ErrUnsupported.Error())
}

// slackRelay refuses, since no area runs on this platform.
func (s *supervisor) slackRelay(Peer, Request) Answer {
	return refusal(errors.ErrUnsupported.Error())
}

// killScope refuses, since no area runs on this platform.
func (s *supervisor) killScope(Peer, Request) Answer {
	return refusal(errors.ErrUnsupported.Error())
}
