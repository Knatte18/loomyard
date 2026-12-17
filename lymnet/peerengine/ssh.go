// ssh.go builds the ssh login a sender makes to a peer's farm machine.

package peerengine

import (
	"context"
	"os/exec"
	"strconv"

	"github.com/Knatte18/lymnet/spawn"
)

const (
	// SSHProgram is the ssh client every login to a peer runs.
	SSHProgram = "ssh"
	// SSHConnectSeconds bounds the connect of a login, so a machine that is off costs a caller no longer.
	SSHConnectSeconds = 10
)

// SSHCommand returns the ssh command that logs in to destination with the private key file at keyPath and asks for words.
// It offers that key alone, runs in batch mode with a connect bound, and accepts a host key it has not seen before.
// options follow those, then `--`, the destination and words, which ssh joins with spaces into the command it asks for.
// The caller logs the spawn.
func SSHCommand(ctx context.Context, keyPath, destination string, options []string, words ...string) *exec.Cmd {
	arguments := []string{
		"-i", keyPath, "-o", "IdentitiesOnly=yes",
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=" + strconv.Itoa(SSHConnectSeconds), "-o", "StrictHostKeyChecking=accept-new",
	}
	arguments = append(arguments, options...)
	arguments = append(arguments, "--", destination)
	arguments = append(arguments, words...)
	return spawn.Command(ctx, SSHProgram, arguments...)
}
