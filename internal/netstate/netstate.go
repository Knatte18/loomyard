// netstate.go returns the release and peer places of the current user.

package netstate

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// ReleaseDirs returns the current user's directories a release is kept, pinned and signed from.
// It returns an error when the environment names no state directory.
func ReleaseDirs() (lymrelease.Dirs, error) {
	state, err := standalonestate.UserStateDir()
	if err != nil {
		return lymrelease.Dirs{}, err
	}
	return lymrelease.UserDirs(state), nil
}

// PeerDirs returns the current user's places of the peer record, the keys and the policy file.
// It returns an error when the environment names no state directory.
func PeerDirs() (peerengine.Dirs, error) {
	state, err := standalonestate.UserStateDir()
	if err != nil {
		return peerengine.Dirs{}, fmt.Errorf("resolve peer directories: %w", err)
	}
	return peerengine.UserDirs(state), nil
}
