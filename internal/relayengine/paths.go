// paths.go declares the run relay's sender name, its freshness bound and the paths of its files.

package relayengine

import (
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// ProgramName is the upper-case program name every run relay sends under.
const ProgramName = agentname.ProgramRelay

// StaleAfter is how long a relay's tick record, or a mark it leaves in creel, counts as fresh.
// A route to the relay applies only while the record or the mark is younger than it.
// Creel's fallback sweep holds off only for as long.
// A dobby ticks at least once per batten `notice_probe_s`, 30 seconds by default.
// Its idle backoff stops at one minute,
// so a live relay whose mailbox reads succeed stays fresh unless a hub sets `notice_probe_s` to StaleAfter or more.
// A mailbox message that keeps failing holds back the tick record through a bounded number of failed reads.
// While one does, the relay stays fresh only while `notice_probe_s` stays under StaleAfter divided by that bound.
// A hub past the first threshold reads every relay as stale.
// One past the second reads a relay as stale while a message fails.
// Its runs' posts then fall back to the orch.
const StaleAfter = 5 * time.Minute

// The names of the files and directories under the relay's directory.
// The autonomy module's directory held the same names before the relay took them over.
const (
	tickFileName     = "tick.json"
	tickLockName     = "tick.lock"
	relayFileName    = "relay.json"
	relayLockName    = "relay.lock"
	forwardsDirName  = "forwards"
	answerersDirName = "answerers"
)

// Sender answers the program name the relay of one dobby sends under.
// It is `<shortname>:RELAY` for the prime's dobby, whose beamSlug is empty.
// It is `<shortname>:<beamSlug>:RELAY` for a beam's.
func Sender(shortname, beamSlug string) (string, error) {
	return agentname.FormatScopedProgram(shortname, beamSlug, ProgramName)
}

// Paths holds a relay's directory and the files under it.
type Paths struct {
	// Dir is the relay's directory under a worktree's `.lym`.
	Dir string
	// TickPath is the tick record, and TickLockPath its lock.
	TickPath     string
	TickLockPath string
	// RelayPath is the relay record, and RelayLockPath its lock.
	RelayPath     string
	RelayLockPath string
	// ForwardsDir is the directory of the relay's forward files.
	ForwardsDir string
	// AnswerersDir holds one directory per answerer, named by its question's id, which holds the answerer's verdict.
	AnswerersDir string
}

// PathsAt answers the relay's paths for the worktree whose anchor is anchorPath.
func PathsAt(anchorPath string) Paths {
	return pathsIn(filepath.Join(anchorPath, lymdirs.DotLymDirName, lymdirs.RelayDirName))
}

// TakeOverPathsAt answers where the autonomy module of an older build kept its relay files in the worktree at anchorPath.
// The relay takes the record over from there, and removes the tick record that would still route posts there.
func TakeOverPathsAt(anchorPath string) Paths {
	return pathsIn(filepath.Join(anchorPath, lymdirs.DotLymDirName, lymdirs.AutonomyDirName))
}

// pathsIn answers the paths of the relay files under dir.
func pathsIn(dir string) Paths {
	return Paths{
		Dir:           dir,
		TickPath:      filepath.Join(dir, tickFileName),
		TickLockPath:  filepath.Join(dir, tickLockName),
		RelayPath:     filepath.Join(dir, relayFileName),
		RelayLockPath: filepath.Join(dir, relayLockName),
		ForwardsDir:   filepath.Join(dir, forwardsDirName),
		AnswerersDir:  filepath.Join(dir, answerersDirName),
	}
}
