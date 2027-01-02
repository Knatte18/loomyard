// inuse.go refuses to move a hub that something still uses:
// a caller inside it, a process that holds one of its locks, its tmux server, its tent camp, or a run that has not ended.

package hubmove

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/actionengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/lymnet/farmlisten"
)

// lockFileSuffix ends the name of every lock file of the pushers and the gate slots.
const lockFileSuffix = ".lock"

// namedLock is a lock file and what holds it while it works.
type namedLock struct {
	holder string
	path   string
	// land marks a land lock, which an action's script run holds too.
	land bool
}

// refuseHubInUse refuses the move of a hub that is in use, or whose links name a third folder.
func refuseHubInUse(r route, req Request, deps Deps) error {
	if cwd := realSpelling(req.Cwd); liesIn(r.standing, cwd) {
		return fmt.Errorf("the working directory %s lies inside the hub; way forward: run the command from a folder outside %s", cwd, r.standing)
	}
	if err := refuseThirdFolder(r); err != nil {
		return err
	}
	worktrees, err := pairedWorktrees(r.standing)
	if err != nil {
		return err
	}
	if err := refuseHeldLocks(r, worktrees); err != nil {
		return err
	}
	// The server's name comes from the path the hub had when the server started.
	for _, path := range slices.Compact([]string{r.hub.Former[0], r.standing}) {
		server := reedengine.ServerName(path)
		answers, err := deps.ServerAnswers(r.standing, server)
		if err != nil {
			return fmt.Errorf("whether the hub's tmux server %s runs cannot be told: %w; way forward: fix the cause it names, then run the command again", server, err)
		}
		if answers {
			return fmt.Errorf("the hub's tmux server %s still answers; way forward: %s", server, r.stopWayForward(""))
		}
	}
	if err := refuseStandingCamp(r); err != nil {
		return err
	}
	return refuseUnfinishedRuns(r, worktrees)
}

// stopWayForward returns how the operator stops what runs in the hub.
// action is the slug of the action whose script runs, empty for none.
func (r route) stopWayForward(action string) string {
	stop := "end each process of the hub that still runs, then run this command again"
	if r.moves() {
		stop = fmt.Sprintf("run `lym beam stop --all` in the prime worktree of %s, end what still runs after it, then run this command again", r.standing)
	}
	if action == "" {
		return stop
	}
	return fmt.Sprintf("let the action %s end, or run `lym action stop %s` in the prime worktree of %s; then %s", action, action, r.standing, stop)
}

// refuseThirdFolder refuses a hub whose git links name a folder that is neither its old nor its new place.
func refuseThirdFolder(r route) error {
	gitDir, err := dotgit.GitDirOutside(fabriclayout.BoltDir(r.standing), r.standing)
	inFormer := slices.ContainsFunc(r.hub.Former, func(former string) bool { return liesIn(former, gitDir) })
	if err == nil && (gitDir == "" || !r.moves() && inFormer) {
		return nil
	}
	return orchcli.RefuseMovedHub(r.standing)
}

// pairedWorktrees returns the location of every worktree of the hub that has a records sibling, the prime included.
func pairedWorktrees(hub string) ([]*lymcwd.Location, error) {
	entries, err := os.ReadDir(hub)
	if err != nil {
		return nil, fmt.Errorf("read the hub %s: %w; way forward: fix the cause it names, then run the command again", hub, err)
	}
	var worktrees []*lymcwd.Location
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		location, err := lymcwd.NamedWorktree(hub, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read the anchor of %s: %w; way forward: fix the cause it names, then run the command again", entry.Name(), err)
		}
		if isDir(fabricengine.RecordsWorktree(location)) {
			worktrees = append(worktrees, location)
		}
	}
	return worktrees, nil
}

// recordsOf returns the location of worktree's records sibling, at the anchor of worktree.
func recordsOf(worktree *lymcwd.Location) *lymcwd.Location {
	records := *worktree
	records.WorktreeName = filepath.Base(fabricengine.RecordsWorktree(worktree))
	return &records
}

// refuseHeldLocks refuses a hub with a held lock, and names every holder.
func refuseHeldLocks(r route, worktrees []*lymcwd.Location) error {
	locks, err := hubLocks(r.standing)
	if err != nil {
		return err
	}
	for _, worktree := range worktrees {
		of, err := worktreeLocks(worktree)
		if err != nil {
			return err
		}
		locks = append(locks, of...)
	}
	listenerLock := farmlisten.NewPaths(fabriclayout.HubScratchDir(r.standing)).Lock
	var holders []string
	action := ""
	for _, candidate := range locks {
		held, err := lock.Held(candidate.path)
		if err != nil {
			return fmt.Errorf("whether %s runs cannot be told from its lock: %w; way forward: fix the cause it names, then run the command again", candidate.holder, err)
		}
		if !held {
			continue
		}
		note := lock.HolderNote(candidate.path)
		if candidate.path == listenerLock {
			note = listenerNote(r.standing, note)
		}
		if candidate.land {
			slug, err := actionHolding(r.standing, candidate.path)
			if err != nil {
				return fmt.Errorf("whether an action or a landing holds %s cannot be told: %w; way forward: fix the cause it names, then run the command again", candidate.path, err)
			}
			if slug != "" {
				action, candidate.holder = slug, "the action "+slug
			}
		}
		holders = append(holders, fmt.Sprintf("%s (%s, %s)", candidate.holder, candidate.path, note))
	}
	if len(holders) == 0 {
		return nil
	}
	return fmt.Errorf("the hub still runs: %s; way forward: %s", strings.Join(holders, "; "), r.stopWayForward(action))
}

// actionHolding returns the slug of the action whose script run holds the land lock at landLock in hub.
// It is empty when a landing holds it.
func actionHolding(hub, landLock string) (string, error) {
	prime, err := hubgeom.PrimeOfHub(hub)
	if err != nil {
		return "", err
	}
	// An action runs in the prime alone.
	if landLock != shedrun.LandLock(recordsOf(prime)) {
		return "", nil
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(hub))
	if err != nil {
		return "", fmt.Errorf("read the board: %w", err)
	}
	return actionengine.LandLockHolder(fabriclayout.ActionRunsDir(hub), tasks)
}

// listenerNote returns a clause naming the process of the gate farm's listener in hub.
// The listener writes no holder into its lock file, so its process record names it.
// It returns fallback when no live record does.
func listenerNote(hub, fallback string) string {
	records, err := runproc.List(fabriclayout.RunProcDir(hub), runproc.HubOwner)
	if err != nil {
		return fallback
	}
	for _, record := range records {
		if record.Role == runproc.RoleFarmListener {
			return fmt.Sprintf("held by pid %d running `%s`", record.PID, strings.Join(record.Argv, " "))
		}
	}
	return fallback
}

// hubLocks returns the locks of the processes that serve the whole hub.
func hubLocks(hub string) ([]namedLock, error) {
	scratch := fabriclayout.HubScratchDir(hub)
	locks := []namedLock{
		{holder: "the Slack relay", path: filepath.Join(scratch, lymdirs.SlackDirName, slackengine.RelayLockFileName)},
		{holder: "the reed watchdog", path: filepath.Join(scratch, reedcli.WatchdogLockFileName)},
		{holder: "the gate farm's listener", path: farmlisten.NewPaths(scratch).Lock},
		{holder: "the creel daemon", path: hubgeom.CreelLockPath(hub)},
	}
	for _, dir := range []struct{ holder, path string }{
		{"a pusher", filepath.Join(scratch, lymdirs.PusherDirName)},
		{"a gate run", gateslot.Dir(fabriclayout.BoltDir(hub))},
		{"a waiting gate run", gateslot.QueueDir(fabriclayout.BoltDir(hub))},
	} {
		entries, err := os.ReadDir(dir.path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read the locks of %s: %w; way forward: fix the cause it names, then run the command again", dir.holder, err)
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), lockFileSuffix) {
				locks = append(locks, namedLock{holder: dir.holder, path: filepath.Join(dir.path, entry.Name())})
			}
		}
	}
	return locks, nil
}

// worktreeLocks returns the locks of the processes that serve worktree alone, its runs included.
func worktreeLocks(worktree *lymcwd.Location) ([]namedLock, error) {
	records := recordsOf(worktree)
	name := worktree.WorktreeName
	orch := orchroute.Paths(records)
	locks := []namedLock{
		{holder: "the dobby of " + name, path: filepath.Join(hubgeom.DobbyBeamDir(records), dobbyengine.LockFileName)},
		{holder: "the orch watcher of " + name, path: orch.WatchLockPath},
		{holder: "a start of the orch of " + name, path: orch.StartLockPath},
		{holder: "a run of " + name, path: shedrun.PrimeRunLock(records)},
		{holder: "a landing of " + name, path: shedrun.LandLock(records), land: true},
	}
	runs, err := shedrun.RunIDs(records)
	if err != nil {
		return nil, fmt.Errorf("list the runs of %s: %w; way forward: fix the cause it names, then run the command again", name, err)
	}
	for _, run := range runs {
		holder := fmt.Sprintf("the run %s of %s", run, name)
		locks = append(locks,
			namedLock{holder: holder, path: shedrun.RunLock(records, run)},
			namedLock{holder: holder, path: shedrun.DriverLock(records, run)},
			namedLock{holder: holder, path: shedrun.LoopLock(records, run)})
	}
	return locks, nil
}

// refuseUnfinishedRuns refuses a hub with a run that has neither finished nor been cancelled, and names each one.
func refuseUnfinishedRuns(r route, worktrees []*lymcwd.Location) error {
	var unfinished []string
	for _, worktree := range worktrees {
		records := recordsOf(worktree)
		runs, err := shedrun.List(records)
		if err != nil {
			return fmt.Errorf("%w; way forward: fix the cause it names, then run the command again", err)
		}
		for _, run := range runs {
			_, open, err := shedrun.ReadRunEnd(records, run)
			if err != nil {
				return fmt.Errorf("%w; way forward: repair the file, then run the command again", err)
			}
			if open {
				unfinished = append(unfinished, fmt.Sprintf("%s in %s", run, worktree.WorktreeName))
			}
		}
	}
	if len(unfinished) == 0 {
		return nil
	}
	end := "let each run finish, or end it for good with `lym batten cancel <slug>`, then run this command again"
	if !r.moves() {
		end = fmt.Sprintf("move the hub's folder back to %s, where the runs still work; there, %s", r.hub.Former[0], end)
	}
	return fmt.Errorf("the hub has unfinished runs: %s; way forward: %s", strings.Join(unfinished, ", "), end)
}

// tmuxServerAnswers reports whether the tmux server named server answers.
// It asks with the tmux that the hub at hub is set to use.
// A machine without that tmux runs no server.
func tmuxServerAnswers(hub, server string) (bool, error) {
	prime, err := hubgeom.PrimeOfHub(hub)
	if err != nil {
		return false, err
	}
	config, err := reedengine.LoadConfig(fabricengine.ConfigDirs(prime), "reed")
	if err != nil {
		return false, err
	}
	if _, err := exec.LookPath(config.Tmux); errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	_, err = reedengine.ListSessions(config.Tmux, server)
	if reedengine.IsNoServer(err) {
		return false, nil
	}
	return err == nil, err
}
