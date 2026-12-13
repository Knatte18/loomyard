// worktreegone.go is the end of a beam dobby whose worktree is gone:
// how it reads that, and how it stops the agents it last saw in flight.

package dobbyengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// worktreeGone reports whether this is a beam dobby whose worktree's git link no longer exists.
// A teardown of the beam removes that link with its worktree.
// The worktree's root is no mark, because every state write recreates the record's directory;
// the dobby's own writes never recreate the git link.
// The prime's dobby never reads as gone.
func (d *daemon) worktreeGone() bool {
	return d.geom.Slug != "" && worktreeRootGone(d.geom.WorktreeRoot)
}

// worktreeRootGone reports whether the git link of the worktree at root no longer exists.
func worktreeRootGone(root string) bool {
	_, err := os.Stat(filepath.Join(root, ".git"))
	return errors.Is(err, fs.ErrNotExist)
}

// readKeptAgents reads the state record's tidy and describer agents in flight without creating a directory.
// The prime's dobby, which never takes the exit, reads nothing.
// A record that does not decode reads as absent with one Warn.
func (d *daemon) readKeptAgents() (*TidyState, *DescribeState, error) {
	if d.geom.Slug == "" {
		return d.keptTidy, d.keptDescribe, nil
	}
	record, _, err := state.ReadJSON[State](d.geom.StatePath, lockPath(d.geom.StatePath))
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("dobbyengine: the state record does not decode and reads as absent", "path", d.geom.StatePath, "error", err)
		return nil, nil, nil
	}
	return record.Tidy, record.Describe, err
}

// rememberKeptAgents keeps the agents a read found, so a dobby whose worktree vanishes can stop those the last tick saw.
// A failed read is logged once per episode and keeps the earlier ones.
func (d *daemon) rememberKeptAgents(tidy *TidyState, describe *DescribeState, readErr error) {
	if readErr != nil {
		d.stateRead.Fail("dobbyengine: the state record is unreadable; the dobby goes on", "worktree", d.geom.WorktreeName, "error", readErr)
		return
	}
	d.stateRead.Recover("dobbyengine: the state record reads again", "worktree", d.geom.WorktreeName)
	d.keptTidy, d.keptDescribe = tidy, describe
}

// exitWorktreeGone writes the reason a beam dobby ends to the prime's dobby log.
// It also stops the tidy, describer and friction reflection agents the dobby last saw in flight.
// It touches nothing at the removed worktree's path.
func (d *daemon) exitWorktreeGone() {
	logPrime := func(text string) {
		if d.deps.Log != nil {
			d.deps.Log(d.geom.PrimeLogPath, d.deps.Now().UTC().Format(time.RFC3339)+" "+text, false)
		}
	}
	logPrime(fmt.Sprintf("stop: the worktree of beam %s is gone", d.geom.Slug))
	if d.deps.PrimeTidyShuttle == nil {
		return
	}
	stop := func(kind, guid string) {
		if err := d.deps.PrimeTidyShuttle.StopStrand(guid); err != nil {
			logPrime(fmt.Sprintf("the %s agent %s of beam %s did not stop: %v; way forward: lym reed remove %s", kind, guid, d.geom.Slug, err, guid))
			return
		}
		logPrime(fmt.Sprintf("stopped the %s agent %s of beam %s", kind, guid, d.geom.Slug))
	}
	if d.keptTidy != nil {
		stop("board-tidy", d.keptTidy.StrandGUID)
	}
	if d.keptDescribe != nil {
		stop("describer", d.keptDescribe.StrandGUID)
	}
	if d.keptReflection != "" {
		stop("friction reflection", d.keptReflection)
	}
}
