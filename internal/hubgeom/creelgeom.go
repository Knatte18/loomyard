// creelgeom.go builds creel's geometry for one hub and creates the directories above its socket.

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
// It does not open tempRoot: the caller owns the lymtemp root.
func CreelGeometry(hubPath, tempRoot string) (creelengine.Geometry, error) {
	boltDir := fabriclayout.BoltDir(hubPath)
	shortname, found := fabricengine.ReadShortname(boltDir)
	if !found {
		return creelengine.Geometry{}, fmt.Errorf("hub %q has no usable shortname record %s, which `lym fabric shortname <shortname>` writes", hubPath, filepath.Join(boltDir, fabriclayout.ShortnameFileName))
	}
	stateDir := filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.CreelDirName)
	return creelengine.Geometry{
		HubPath:       hubPath,
		Shortname:     shortname,
		StateDir:      stateDir,
		JournalDir:    filepath.Join(stateDir, "journal"),
		LockPath:      CreelLockPath(hubPath),
		SocketPath:    CreelSocketPath(tempRoot, shortname, hubPath),
		DaemonLogPath: filepath.Join(stateDir, "daemon.log"),
		FlagDir:       filepath.Join(stateDir, lymdirs.CreelFlagDirName),
	}, nil
}

// CreelLockPath returns the path of the lock that the creel daemon of the hub at hubPath holds.
func CreelLockPath(hubPath string) string {
	return filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.CreelDirName, "daemon.lock")
}

// CreelSocketPath answers the creel socket of the hub at hubPath under shortname:
// creel.sock alone in the hub's directory under the creel root of tempRoot.
func CreelSocketPath(tempRoot, shortname, hubPath string) string {
	return filepath.Join(tempRoot, lymdirs.CreelSocketRootName, creelengine.SocketDirName(shortname, hubPath), lymdirs.CreelSocketName)
}

// MakeCreelSocketDir creates the creel root and the hub's directory above socketPath, each 0700.
// Both must exist before anything is bound at socketPath.
func MakeCreelSocketDir(socketPath string) error {
	hubDir := filepath.Dir(socketPath)
	for _, dir := range []string{filepath.Dir(hubDir), hubDir} {
		if err := lymtemp.MkdirPrivate(dir); err != nil {
			return fmt.Errorf("creel: %w", err)
		}
	}
	return nil
}
