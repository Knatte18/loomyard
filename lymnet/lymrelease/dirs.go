// dirs.go names the per-user directories a release is kept, pinned and signed from.

package lymrelease

import (
	"path/filepath"

	"github.com/Knatte18/lymnet/netdirs"
)

// Dirs holds the two roots the package works under.
type Dirs struct {
	// State is the per-user lym state directory.
	State string
	// Credential is the directory under State that holds secrets.
	Credential string
}

// UserDirs returns the roots of the user whose per-user lym state directory is state.
func UserDirs(state string) Dirs {
	return Dirs{State: state, Credential: filepath.Join(state, netdirs.CredentialDirName)}
}

// ReleaseDir returns the directory that holds the release.
func (d Dirs) ReleaseDir() string {
	return filepath.Join(d.State, netdirs.ReleaseDirName)
}

// PinDir returns the directory that holds the trust pin and the refused serials.
func (d Dirs) PinDir() string {
	return filepath.Join(d.State, netdirs.ReleasePinDirName)
}
