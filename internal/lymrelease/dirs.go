// dirs.go names the per-user directories a release is kept, pinned and signed from.

package lymrelease

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// Dirs holds the two roots the package works under.
type Dirs struct {
	// State is the per-user lym state directory.
	State string
	// Credential is the directory under State that holds secrets.
	Credential string
}

// UserDirs resolves the roots of the current user.
// It returns an error when the environment names no state directory.
func UserDirs() (Dirs, error) {
	state, err := standalonestate.UserStateDir()
	if err != nil {
		return Dirs{}, err
	}
	return Dirs{State: state, Credential: filepath.Join(state, lymdirs.CredentialDirName)}, nil
}

// ReleaseDir returns the directory that holds the release.
func (d Dirs) ReleaseDir() string {
	return filepath.Join(d.State, lymdirs.ReleaseDirName)
}

// PinDir returns the directory that holds the trust pin and the refused serials.
func (d Dirs) PinDir() string {
	return filepath.Join(d.State, lymdirs.ReleasePinDirName)
}
