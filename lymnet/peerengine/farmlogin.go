// farmlogin.go keeps the key by which this machine logs in to its own farm user, and builds that login.

package peerengine

import (
	"context"
	"net"
	"os/exec"
	"path/filepath"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// farmLoginHost is the address a machine reaches its own sshd at.
	farmLoginHost = "127.0.0.1"
	// farmLoginSources are the addresses the farm user's key admits a login from.
	farmLoginSources = "127.0.0.1,::1"
	// farmLoginKeyComment is the comment of the key's line in the farm user's authorized keys.
	farmLoginKeyComment = "lym-farm-login"
)

// FarmLoginKeyPath returns the path of this machine's private key for its own farm user in the credential directory.
func (d Dirs) FarmLoginKeyPath() string {
	return filepath.Join(d.Release.Credential, netdirs.FarmLoginKeyName)
}

// FarmLoginCommand returns the ssh command that logs in to this machine's farm user and asks for word.
// It connects to the machine's own loopback address at port, with the key made for that login alone.
// It reads no ssh configuration of the operator's.
// The caller logs the spawn.
func FarmLoginCommand(ctx context.Context, dirs Dirs, port, word string) *exec.Cmd {
	destination := "ssh://" + netdirs.FarmUserName + "@" + net.JoinHostPort(farmLoginHost, port)
	// The loopback address is this machine, whose host key changes with no danger when its sshd is installed anew.
	options := []string{"-F", "none", "-o", "NoHostAuthenticationForLocalhost=yes"}
	return SSHCommand(ctx, dirs.FarmLoginKeyPath(), destination, options, word)
}
