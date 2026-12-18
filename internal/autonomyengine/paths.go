// paths.go declares the autonomy module's program name and the paths of its files.

package autonomyengine

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// ProgramName is the upper-case program name the autonomy module mails and runs its verbs under.
const ProgramName = agentname.ProgramAutonomy

// The names of the files and directory under the module's directory.
const (
	cacheFileName   = "cache.json"
	cacheLockName   = "cache.lock"
	forwardsDirName = "forwards"
)

// Paths holds the module's directory and the files under it.
type Paths struct {
	// Dir is the module's directory under a worktree's `.lym`.
	Dir string
	// CachePath is the cache of the offers the module made, and CacheLockPath its lock.
	CachePath     string
	CacheLockPath string
	// ForwardsDir is the directory of the module's forward files.
	ForwardsDir string
}

// PathsAt answers the module's paths for the worktree whose anchor is anchorPath.
func PathsAt(anchorPath string) Paths {
	dir := filepath.Join(anchorPath, lymdirs.DotLymDirName, lymdirs.AutonomyDirName)
	return Paths{
		Dir:           dir,
		CachePath:     filepath.Join(dir, cacheFileName),
		CacheLockPath: filepath.Join(dir, cacheLockName),
		ForwardsDir:   filepath.Join(dir, forwardsDirName),
	}
}
