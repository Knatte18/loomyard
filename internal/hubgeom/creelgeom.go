// creelgeom.go builds the geometry creel's daemon and clients are told for one hub.

package hubgeom

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// CreelGeometry builds the creelengine.Geometry of the hub at hubPath, with the socket under the creel root of tempRoot.
// It takes the hub path, since the daemon runs from the hub directory, which is no worktree.
// It takes the temp root path without opening it, so its caller owns the lymtemp root.
// A hub with no recorded shortname is an error naming the shortname record and the hub.
func CreelGeometry(hubPath, tempRoot string) (creelengine.Geometry, error) {
	boltDir := fabriclayout.BoltDir(hubPath)
	shortname, found := fabricengine.ReadShortname(boltDir)
	if !found {
		return creelengine.Geometry{}, fmt.Errorf("hub %q has no usable shortname record %s", hubPath, filepath.Join(boltDir, fabriclayout.ShortnameFileName))
	}
	return CreelGeometryAt(hubPath, shortname, CreelSocketPath(tempRoot, shortname, hubPath)), nil
}

// CreelSocketPath answers the creel socket of the hub at hubPath under shortname:
// creel.sock alone in the hub's directory under the creel root of tempRoot.
func CreelSocketPath(tempRoot, shortname, hubPath string) string {
	return filepath.Join(tempRoot, lymdirs.CreelSocketRootName, creelengine.SocketDirName(shortname, hubPath), lymdirs.CreelSocketName)
}

// MakeCreelSocketDir creates the creel root and the hub's directory above socketPath, each 0700.
// It refuses either one unless it is a real directory of the current user.
// The daemon binds nothing until both exist.
func MakeCreelSocketDir(socketPath string) error {
	hubDir := filepath.Dir(socketPath)
	for _, dir := range []string{filepath.Dir(hubDir), hubDir} {
		if err := lymtemp.MkdirPrivate(dir); err != nil {
			return fmt.Errorf("creel: %w", err)
		}
	}
	return nil
}

// CreelGeometryAt builds the creelengine.Geometry of the hub at hubPath under shortname with its socket at socketPath.
// It reads no file.
// A caller that takes the shortname and socket path from a record builds the geometry from them alone.
func CreelGeometryAt(hubPath, shortname, socketPath string) creelengine.Geometry {
	stateDir := filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.CreelDirName)
	return creelengine.Geometry{
		HubPath:       hubPath,
		Shortname:     shortname,
		StateDir:      stateDir,
		JournalDir:    filepath.Join(stateDir, "journal"),
		LockPath:      filepath.Join(stateDir, "daemon.lock"),
		SocketPath:    socketPath,
		DaemonLogPath: filepath.Join(stateDir, "daemon.log"),
		FlagDir:       filepath.Join(stateDir, lymdirs.CreelFlagDirName),
	}
}
