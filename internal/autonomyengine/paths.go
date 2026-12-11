// paths.go declares the autonomy module's sender name, its freshness bound and the paths of its files.

package autonomyengine

import (
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// ProgramName is the upper-case program name every autonomy module sends under.
const ProgramName = "AUTONOMY"

// StaleAfter is how long a module's tick record, or a mark it leaves in creel, counts as fresh.
// A route to the module applies only while the record or the mark is younger than it.
// Creel's fallback sweep holds off only for as long.
// A dobby ticks at least once per batten `notice_probe_s`, 30 seconds by default.
// Its idle backoff stops at one minute,
// so a live module whose mailbox reads succeed stays fresh unless a hub sets `notice_probe_s` to StaleAfter or more.
// A mailbox message that keeps failing holds back the tick record through a bounded number of failed reads.
// While one does, the module stays fresh only while `notice_probe_s` stays under StaleAfter divided by that bound.
// A hub past the first threshold reads every module as stale.
// One past the second reads a module as stale while a message fails.
// Its runs' posts then fall back to the orch as at off, which settles nothing without the operator.
const StaleAfter = 5 * time.Minute

// The names of the files and directory under the module's directory.
const (
	tickFileName     = "tick.json"
	tickLockName     = "tick.lock"
	relayFileName    = "relay.json"
	relayLockName    = "relay.lock"
	forwardsDirName  = "forwards"
	answerersDirName = "answerers"
)

// Sender answers the program name the module of one dobby sends under.
// It is `<shortname>:AUTONOMY` for the prime's dobby, whose beamSlug is empty.
// It is `<shortname>:<beamSlug>:AUTONOMY` for a beam's.
func Sender(shortname, beamSlug string) (string, error) {
	return agentname.FormatScopedProgram(shortname, beamSlug, ProgramName)
}

// Paths holds the module's directory and the files under it.
type Paths struct {
	// Dir is the module's directory under a worktree's `.lym`.
	Dir string
	// TickPath is the tick record, and TickLockPath its lock.
	TickPath     string
	TickLockPath string
	// RelayPath is the relay record, and RelayLockPath its lock.
	RelayPath     string
	RelayLockPath string
	// ForwardsDir is the directory of the module's forward files.
	ForwardsDir string
	// AnswerersDir holds one directory per answerer, named by its question's id, which holds the answerer's verdict.
	AnswerersDir string
}

// PathsAt answers the module's paths for the worktree whose anchor is anchorPath.
func PathsAt(anchorPath string) Paths {
	dir := filepath.Join(anchorPath, lymdirs.DotLymDirName, lymdirs.AutonomyDirName)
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
