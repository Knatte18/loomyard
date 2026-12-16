// forced_linux.go writes the ssh program that stands in for sshd with a forced command.

package sshkit

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/shell"
)

// ForcedCommand writes a program named ssh that runs command for a login, as sshd runs the forced command of a key.
// A call with -G goes to the ssh at installed with an empty config, as Isolated's does.
// Any other call drops the options and the destination and joins the remaining words into SSH_ORIGINAL_COMMAND.
// It then sets SSH_CONNECTION and execs command, so command's stdin and stdout are the login's.
// It answers nothing by itself.
// It returns the environment entry that makes a started process find the program as ssh.
func ForcedCommand(tb testing.TB, installed string, command ...string) (pathEntry string) {
	tb.Helper()
	resolver, _ := Isolated(tb, installed)
	dir := tb.TempDir()
	program := filepath.Join(dir, "ssh")
	quote := shell.Posix().Quote
	words := make([]string, len(command))
	for i, word := range command {
		words[i] = quote(word)
	}
	script := "#!/bin/sh\n" +
		"[ \"$1\" = -G ] && exec " + quote(resolver) + " \"$@\"\n" +
		"while [ $# -gt 0 ] && [ \"$1\" != -- ]; do shift; done\n" +
		"shift 2\n" +
		"SSH_ORIGINAL_COMMAND=$*\n" +
		"SSH_CONNECTION='127.0.0.1 1 127.0.0.1 22'\n" +
		"export SSH_ORIGINAL_COMMAND SSH_CONNECTION\n" +
		"exec " + strings.Join(words, " ") + "\n"
	// A fork while the file is open for writing would leave the child holding it, and its exec would fail.
	syscall.ForkLock.RLock()
	err := os.WriteFile(program, []byte(script), 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		tb.Fatalf("sshkit: write %s: %v", program, err)
	}
	return "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
}
