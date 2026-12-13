// reedsession.go holds the teardown's reads and writes of the hub's reed sessions:
// it builds a present pair's reed engine, lists the other pairs' live sessions,
// and ends the pair's own session, deleting a gone worktree's launch scripts and strand identity records with it.

package pairteardown

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// otherPairSessions returns the live reed sessions of the hub's pairs other than slug's.
// A hub socket with no tmux server behind it has no sessions.
// The prime's own sessions, the orch among them, are never counted.
func (t *Teardown) otherPairSessions(slug string) ([]string, error) {
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(t.prime), "reed")
	if err != nil {
		return nil, err
	}
	live, err := reedengine.ListSessions(cfg.Tmux, reedengine.ServerName(t.prime.HubPath))
	if err != nil {
		if reedengine.IsNoServer(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list the hub's live sessions: %w", err)
	}

	entries, err := fabricengine.List(t.prime.WorktreePath())
	if err != nil {
		return nil, fmt.Errorf("list worktrees: %w", err)
	}
	removed := filepath.Clean(fabricengine.WorktreePath(t.prime, slug))
	var pairSessions []string
	for _, entry := range entries {
		path := filepath.Clean(filepath.FromSlash(entry.Path))
		if entry.Main || path == removed {
			continue
		}
		pairSessions = append(pairSessions, reedengine.SessionName(path))
	}
	return sessionsOfOtherPairs(live, pairSessions), nil
}

// sessionsOfOtherPairs returns the sessions of live that are named in pairSessions, in live's order.
func sessionsOfOtherPairs(live, pairSessions []string) []string {
	var others []string
	for _, session := range live {
		if slices.Contains(pairSessions, session) {
			others = append(others, session)
		}
	}
	return others
}

// reedEngine builds the reed engine for the present task worktree, and refuses inside a tent, naming the host shell.
func (t *Teardown) reedEngine(task *lymcwd.Location) (*reedengine.Engine, error) {
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(task), "reed")
	if err != nil {
		return nil, err
	}
	geom, err := hubgeom.ReedGeometry(task)
	if err != nil {
		return nil, err
	}
	return shuttleengines.InProcessReed(cfg, geom, "a pair's teardown")
}

// endReedSession ends the pair's session:
// Engine.Down while the task worktree is present, EndSessionByName once it is gone.
// Once it is gone, the launch scripts kept for it outside the worktree are deleted too.
func (t *Teardown) endReedSession(slug string, gone bool) (bool, string, error) {
	if !gone {
		task, err := t.taskLocation(slug)
		if err != nil {
			return false, "", err
		}
		eng, err := t.reedEngine(task)
		if err != nil {
			return false, "", err
		}
		res, err := eng.Down()
		if err != nil {
			return false, "", err
		}
		return true, res.AbandonedSession, nil
	}

	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(t.prime), "reed")
	if err != nil {
		return false, "", err
	}
	ended, err := reedengine.EndSessionByName(
		cfg.Tmux, cfg.Shell,
		reedengine.ServerName(t.prime.HubPath),
		reedengine.SessionName(fabricengine.WorktreePath(t.prime, slug)),
		fabriclayout.HubLogsDir(t.prime.HubPath),
	)
	if err != nil {
		return ended, "", err
	}
	t.removeGoneLaunchScripts(slug)
	return ended, "", nil
}

// removeGoneLaunchScripts deletes the launch scripts and strand identity records of the gone task worktree slug.
// A failure is logged at Warn: a leftover script or record never fails a teardown.
// The anchor's subpath is read from the records sibling.
// With that gone too, the scripts and records of an anchor below the worktree's root stay.
func (t *Teardown) removeGoneLaunchScripts(slug string) {
	// The hub path is resolved first: the scripts and records are filed under the resolved anchor,
	// and a link on the way to a gone directory is no longer followed.
	pair, err := lymcwd.NamedWorktree(standalonestate.Normalize(t.prime.HubPath), slug)
	if err == nil {
		err = errors.Join(reedengine.RemoveLaunchScriptDir(pair.AnchorPath()), reedengine.RemoveStrandIdentityDir(pair.AnchorPath()))
	}
	if err != nil {
		logger.Warn("pairteardown: could not delete the gone worktree's launch scripts or strand identity records", "slug", slug, "err", err)
	}
}
