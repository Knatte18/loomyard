package sshkit

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/shell"
)

// Isolated writes a program named ssh that runs the ssh at installed with an empty config file and no agent.
// It returns the program's path and the environment entry that makes a started process find it as ssh.
func Isolated(tb testing.TB, installed string) (program, pathEntry string) {
	tb.Helper()
	dir := tb.TempDir()
	config := filepath.Join(dir, "config")
	if err := os.WriteFile(config, nil, 0o600); err != nil {
		tb.Fatalf("sshkit: write %s: %v", config, err)
	}
	program = filepath.Join(dir, "ssh")
	quote := shell.Posix().Quote
	script := "#!/bin/sh\nexec /usr/bin/env -u SSH_AUTH_SOCK " + quote(installed) + " -F " + quote(config) + " \"$@\"\n"
	// A fork while the file is open for writing would leave the child holding it, and its exec would fail.
	syscall.ForkLock.RLock()
	err := os.WriteFile(program, []byte(script), 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		tb.Fatalf("sshkit: write %s: %v", program, err)
	}
	return program, "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
}
