// movedhub.go makes the run records of a worktree name the place its hub was moved to.
// It also declares the capability of an engine whose provider files sessions by their working directory.

package shuttleengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// HubMover is an optional capability of an engine: its provider's sessions follow a hub that was moved.
// No session of the hub may run during a call, and a second call changes nothing.
type HubMover interface {
	// MoveSessions files every session of the moved hub under its present place, on every account.
	// worktrees holds the present path of each folder of the hub that a session is started in.
	// The sessions of every other folder are left as they are, and no settings file of the provider is written.
	MoveSessions(move movedpath.Move, worktrees []string) (MovedSessions, error)
	// MendLaunchFiles makes the files a launch wrote into dir for its session name the hub's present place.
	// It reports whether one changed; a dir without such files is no change.
	MendLaunchFiles(dir string, move movedpath.Move) (bool, error)
}

// MovedSessions is what moving a hub's sessions did.
type MovedSessions struct {
	// Folders counts the session folders that were renamed.
	Folders int
	// Left holds the session folders that keep their old name though they are, or may be, the hub's.
	Left []LeftSessions
	// Settings holds the provider's settings files that still name the old place, each once.
	Settings []string
}

// LeftSessions is a session folder that kept its old name.
type LeftSessions struct {
	Folder     string
	Cause      string
	WayForward string
}

// MendMovedRuns makes the run records of the worktree anchored at anchorPath name the present place of its moved hub.
// mendLaunch does the same for the files that an engine wrote into the directory it is given.
// It returns how many session directories changed, those of sessions opened with no prompt included.
// A record that cannot be mended is named in the error, and the others are mended.
func MendMovedRuns(cfg Config, anchorPath string, move movedpath.Move, mendLaunch func(dir string) (bool, error)) (int, error) {
	var dirs []string
	var failures []error
	for _, root := range []string{runDirRoot(cfg, anchorPath), filepath.Join(anchorPath, lymdirs.DotLymDirName, openMarkerDirName)} {
		under, err := RunDirs(root)
		if err != nil {
			failures = append(failures, fmt.Errorf("shuttle: list the session directories in %s: %w", root, err))
			continue
		}
		dirs = append(dirs, under...)
	}
	mended := 0
	for _, dir := range dirs {
		changed, err := mendLaunch(dir)
		failures = append(failures, err)
		for _, name := range []string{runStateFileName, launchSpecFileName} {
			path := filepath.Join(dir, name)
			rewritten, err := state.RewriteFile(path, path+".lock", move.InJSON)
			changed = changed || rewritten
			failures = append(failures, err)
		}
		if changed {
			mended++
		}
	}
	return mended, errors.Join(failures...)
}
