//go:build !linux

// realtmux_pty_other_test.go declares the pty helpers for the platforms that have no harness.
// They let the tests that attach a client compile everywhere; no subtest that calls one is generated here.

package reedengine

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// ptyUnsupported is the failure of a test that reaches the pty harness where there is none.
const ptyUnsupported = "the pty harness runs on Linux only"

// attachGeometryPTY stands for a child process attached to a pty, which this platform cannot start.
type attachGeometryPTY struct {
	master *os.File
	cmd    *exec.Cmd
}

// drew reports false, since no child writes to a pty here.
func (p *attachGeometryPTY) drew(text string) bool {
	return false
}

// forget does nothing, since no child writes to a pty here.
func (p *attachGeometryPTY) forget() {}

// startInPTY fails the test.
func startInPTY(t *testing.T, argv []string, cols, rows int) *attachGeometryPTY {
	t.Helper()
	t.Fatal(ptyUnsupported)
	return nil
}

// waitForClientAttached fails the test.
func waitForClientAttached(t *testing.T, e *Engine, timeout time.Duration) {
	t.Helper()
	t.Fatal(ptyUnsupported)
}

// attachedSession is one session of a test server with one client attached to it.
type attachedSession struct {
	name   string
	paneID string
	client string
}

// attachOneClientPerSession fails the test.
func attachOneClientPerSession(t *testing.T, e *Engine, names ...string) []attachedSession {
	t.Helper()
	t.Fatal(ptyUnsupported)
	return nil
}
