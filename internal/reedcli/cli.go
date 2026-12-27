// cli.go builds the cobra command tree for the reed module and holds the state its verbs share.

package reedcli

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/spf13/cobra"
)

// reedCLI carries the resolved *reedengine.Engine for the reed verbs.
// The zero value is invalid: eng is set only for the verbs that resolve a location.
type reedCLI struct {
	eng *reedengine.Engine

	// hubPath is the hub path of the resolved location.
	// It holds only the path: a stored Location would invite code to re-read geometry the engine was already told.
	hubPath string

	// anchorPath is the invoking worktree's anchor.
	// The detached remove child runs in it.
	// The strand verbs resolve their session, socket and reed.json from the cwd, which must equal the anchor.
	// Neither the hub nor, under a subpath anchor, the worktree root is that cwd.
	anchorPath string

	// suppressWatchdogSpawn, when true, makes the watchdog spawn a no-op.
	// Spawning the test binary would run the whole suite recursively.
	suppressWatchdogSpawn bool

	// strands is the test seam for the strand verbs' operations;
	// nil means the in-process engine.
	strands strandOps
	// spawnRemove is the test seam for the detached spawn;
	// nil means the real spawn.
	spawnRemove func(guid string, recursive bool) error

	// endProcesses is the test seam for the pre-step `down` runs in a pair;
	// nil means the real pre-step.
	endProcesses func(ctx context.Context) ([]runproc.Ended, error)

	// openTerminal is the test seam for the window verb's opening of a terminal window;
	// nil means the real opening.
	openTerminal func(dir, title, lymPath string) (kwinplace.OpenedWindow, error)

	// handPlacement is the test seam for the hand-off of a window to the placement child;
	// nil means the real hand-off.
	handPlacement func(lymPath, dir, title string, pid int, armed string) error

	// lymBinary is the test seam for the window verb's lookup of this lym binary.
	// nil means the real lookup.
	lymBinary func() (string, error)

	// placeWindow is the test seam for the placement the window verb runs after it opens a window.
	// nil means the real placement.
	placeWindow func(dir string) error

	// windowTitle is the test seam for the title the window verb forms when no --title is told.
	// nil means the real title.
	windowTitle func(dir string) string

	// watchdogTiming is the test seam for the daemon's timing;
	// nil means the default timing.
	watchdogTiming *watchdogTiming

	// watchdogExeStat and respawnWatchdog are test seams for the daemon's retirement when its binary is replaced.
	// nil means a stat of this process's own binary and the real watchdog spawn.
	watchdogExeStat func() (os.FileInfo, error)
	respawnWatchdog func(hubPath, tmuxPath, shellPath string, suppress bool)

	// watchdogListSessions is the test seam for the daemon's session listing.
	// nil means the real listing.
	watchdogListSessions func(tmuxPath, socketKey string) ([]string, error)

	// watchdogOpenWatch is the test seam for the daemon's discover signal watch;
	// nil means the real watch.
	watchdogOpenWatch reedengine.FileWatchOpener

	// watchdogBarSources are the sources the daemon's bar push computes the status bar's fields from.
	// nil runs no bar push.
	watchdogBarSources *barSources

	// watchdogSinkDir is the test seam for pointing the process-global durable log sink at the hub's logs directory.
	// nil means the real setter.
	watchdogSinkDir func(dir string)

	// The downLock fields are test seams for the wait `down` makes for the watchdog lock.
	// Zero or nil means the real wait, poll interval, lock probe and time.Sleep.
	downLockWait  time.Duration
	downLockPoll  time.Duration
	downLockProbe func(lockPath string) (bool, error)
	downLockSleep func(time.Duration)
}

// strandOps is the set of engine operations behind the strand verbs, so tests can substitute a fake.
type strandOps interface {
	Down() (reedengine.DownResult, error)
	ResolveStrandGUID(name string) (string, error)
	MarkRetiring(guid string, retiring bool) error
	RemoveStrand(guid string, recursive bool) (reedengine.Removed, error)
	Status() (reedengine.StatusResult, error)
}

// wireLocation resolves the engine of the worktree at location, with its hub path and anchor, onto c.
func (c *reedCLI) wireLocation(location *lymcwd.Location) error {
	// The _lym/config/ root is anchored at location.AnchorPath(), not at the worktree root or a fabric sibling.
	// Reed config lives with the worktree the operator is standing in.
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(location), "reed")
	if err != nil {
		return err
	}
	reedGeom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return err
	}
	c.eng = reedengine.New(cfg, reedGeom, shuttleengines.EnvScrub())
	c.eng.SetRevival(orchengine.RevivalFilter(fabricengine.ConfigDirs(location)))
	c.hubPath = location.HubPath
	c.anchorPath = location.AnchorPath()
	return nil
}

// strandEngine returns the set strands seam, else the resolved engine.
func (c *reedCLI) strandEngine() strandOps {
	if c.strands != nil {
		return c.strands
	}
	return c.eng
}

// Command returns the cobra command tree for the reed module.
//
// A bare listing or an unknown subcommand needs no git repository.
func Command() *cobra.Command {
	sources := productionBarSources()
	c := &reedCLI{suppressWatchdogSpawn: testing.Testing(), watchdogBarSources: &sources}

	parent := &cobra.Command{
		Use:   "reed",
		Short: "manage the tmux strand overlay for this worktree",
		Long: `reed drives a per-hub tmux server that lays out one strand per pane for
this worktree's session: adding, removing, resuming, and attaching to
strands, plus rendering their layout on every mutation.

The tmux session is named after this worktree's directory, so that name must
carry none of ".", ":", "\" or any control character or invalid UTF-8 — tmux
silently rewrites all of these and would then create a session reed can never
address or tear down. Every reed verb refuses up front, naming the directory,
rather than booting substrate it cannot reach.`,
		// RunE is set so that bare "lym reed" lists subcommands and "lym reed bogus"
		// emits a JSON error envelope instead of falling through to cobra's plain-text help.
		RunE: clihelp.GroupRunE,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// Each command named in this condition skips the resolution.
			// arm-window and place-window are told their hub on a flag and resolve their worktrees from it.
			// The watchdog daemon is told its hub path on its own flags, and it must never use c.eng.
			// Running the normal pre-run would make it refuse to start outside a worktree and hold a geometry it must not use.
			// switch, follow, button and copy are told their inputs on flags and resolve no location from the cwd.
			// They load no config, so a reed.yaml that fails to load cannot abort a click or a copy.
			// window is told a worktree directory that may lie outside the hub's worktrees, so a location lookup would refuse it.
			// retile resolves its own location and moves windows only, so a reed.yaml that fails to load cannot stop it.
			// detach is told a worktree directory and resolves its own location from it.
			if cmd.Name() == "reed" || cmd.Name() == "watchdog" || cmd.Name() == "switch" || cmd.Name() == "follow" || cmd.Name() == "button" || cmd.Name() == "copy" || cmd.Name() == "window" || cmd.Name() == "detach" || cmd.Name() == kwinplace.ArmVerbName || cmd.Name() == kwinplace.ChildVerbName || cmd.Name() == retileVerbName {
				return nil
			}

			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				// The error is already self-describing.
				// Passing it through unchanged avoids repeating its text.
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			// attach and up boot a session, so they refuse fabric's own checkouts, the Bolt checkout and a records sibling.
			// A session booted there sits on the hub's server under a name no reed listing of the hub's worktrees shows.
			if cmd.Name() == attachVerb || cmd.Name() == "up" {
				if err := fabricengine.RequireDrivableWorktree(location); err != nil {
					output.Err(out, fmt.Sprintf("reed: lym reed %s boots a session only in a worktree of the hub: %v; way forward: run it from the hub's prime or a task worktree under %s", cmd.Name(), err, location.HubPath))
					clihelp.Abort(ctx, 1)
					return nil
				}
			}

			if err := c.wireLocation(location); err != nil {
				output.Err(out, err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}
			return nil
		},
	}

	parent.AddCommand(c.upCmd(), c.downCmd(), c.addCmd(), c.removeCmd(), c.statusCmd(), c.resumeCmd(), c.attachCmd(), c.windowCmd(), c.detachCmd(), c.watchdogCmd(), c.listCmd(), c.switchCmd(), c.followCmd(), c.buttonCmd(), c.copyCmd(), c.armWindowCmd(), c.placeWindowCmd(), c.retileCmd())

	return parent
}
