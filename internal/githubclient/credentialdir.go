// credentialdir.go resolves lym's per-user credential directory.

package githubclient

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// ErrNoCredentialDir is returned when no environment variable resolves lym's per-user credential directory.
var ErrNoCredentialDir = errors.New("githubclient: no per-user directory for lym's credentials; way forward: set HOME, XDG_STATE_HOME or LOCALAPPDATA to an absolute path")

// CredentialDir returns lym's per-user credential directory, under its per-user state directory.
// The GitHub token cache, the Slack token file and the release private key live there.
// A directory that does not resolve is an error matching ErrNoCredentialDir.
func CredentialDir() (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoCredentialDir, err)
	}
	return filepath.Join(stateDir, lymdirs.CredentialDirName), nil
}
