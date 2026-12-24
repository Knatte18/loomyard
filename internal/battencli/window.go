// window.go reopens the terminal window of a resumed run, and holds the predicates that decide whether it may:
// the run is past Open-Window, and its window is not closed for good at Close-Window or a later row.
// It also holds the rows' setting lookup, which turns the window off for a root-driven beam.

package battencli

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// openWindowTimeout is the time the reopened Open-Window command may run, the default of any Command row.
const openWindowTimeout = 30 * time.Second

// openWindowKey is the batten.yaml key that switches a run's terminal window on.
const openWindowKey = "open_window"

// rowSettings returns the setting lookup of the rows of slug's run, over the hub of prime.
// A lookup reads its setting over the task worktree locateTask finds at that time,
// so a task's run_settings in that worktree's local layer switch a row for that task alone.
// batten.open_window reads as false for a root-driven beam, whatever its layers hold:
// such a beam has no orch or dobby of its own, so nobody works in its session.
// Whether a beam is root-driven is judged at each lookup,
// so a beam made self-driven since the run started reads its layers again.
func rowSettings(prime *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error)) func(module, key string) (any, error) {
	return func(module, key string) (any, error) {
		if module == "batten" && key == openWindowKey {
			rootDriven, err := hubgeom.RootDriven(prime, slug)
			if err != nil {
				return nil, err
			}
			if rootDriven {
				return false, nil
			}
		}
		taskLocation, err := locateTask()
		if err != nil {
			return nil, err
		}
		return configreg.SettingLookup(fabricengine.ConfigDirs(taskLocation))(module, key)
	}
}

// ReopenRunWindow opens the terminal window of slug's run in the hub of prime again, under the rules of a resumed run.
// A run with no status opens nothing.
// It drives no row and leaves the calling process's network gate alone.
func ReopenRunWindow(ctx context.Context, prime *lymcwd.Location, slug string) error {
	c := newBattenCLI()
	c.location, c.slug = prime, slug
	c.inProcess = &inProcessPass{ctx: ctx, stop: func() {}}
	if err := c.wire(prime, slug); err != nil {
		return err
	}
	status, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil {
		return fmt.Errorf("battencli: decode status file %s: %w", c.shedPaths.StatusPath, err)
	}
	if !found {
		return nil
	}
	return c.reopenWindow(ctx, status)
}

// reopenWindow runs the Open-Window row's command, batten.open_window_command, once for a resumed run past the row.
// It does so only when no client is attached to the task worktree's reed session:
// the window the first run opened is gone with that client.
// A status whose history holds no Open-Window entry opens nothing;
// so does one whose current producer is still at or before the row, and so does an attached client.
// A failed client check only warns and opens nothing.
// With no client attached, it also opens nothing for a run whose window is closed for good,
// or when batten.open_window is off.
// batten.open_window is read as the row reads it, so a forced run and a task's batten.open_window: false apply here too.
func (c *battenCLI) reopenWindow(ctx context.Context, status shedengine.Status) error {
	if c.clientAttached == nil {
		return nil
	}
	past := pastOpenWindow(status)
	var attachChecked, attached, closed, enabled bool
	if past {
		var err error
		attached, err = c.clientAttached()
		if err != nil {
			logger.Warn("battencli: cannot tell whether a client is attached, not reopening the window", "slug", c.slug, "cause", err)
		}
		attachChecked = err == nil
	}
	// The client check comes before any setting is read: the settings are read from the task worktree,
	// and a teardown resume whose task worktree is gone must not fail on them.
	if attachChecked && !attached {
		var err error
		if closed, err = c.windowClosed(status); err != nil {
			return err
		}
		if !closed {
			if enabled, err = c.battenSwitch(openWindowKey); err != nil {
				return err
			}
		}
	}
	if !windowReopens(enabled, past, attachChecked, attached, closed) {
		return nil
	}
	deps := c.env.Command
	deps.Setting = c.env.Setting
	deps.ExecutableSetting = c.env.ExecutableSetting
	row := shedadapters.CommandRow{
		CommandModule: "batten",
		CommandKey:    "open_window_command",
		Timeout:       openWindowTimeout,
	}
	if _, _, err := shedadapters.NewCommandProducer(battenrecipe.NameOpenWindow, row, deps).Call(ctx); err != nil {
		return fmt.Errorf("battencli: reopen the window: %w", err)
	}
	return nil
}

// battenSwitch reads the bool batten setting key as the run's rows read it.
func (c *battenCLI) battenSwitch(key string) (bool, error) {
	value, err := c.env.Setting("batten", key)
	if err != nil {
		return false, fmt.Errorf("battencli: reopen the window: read %s: %w; way forward: correct it, then %s", battenKeyName(key), err, c.env.Resume)
	}
	enabled, isBool := value.(bool)
	if !isBool {
		return false, fmt.Errorf("battencli: reopen the window: %s holds %v, not a bool; way forward: correct it, then %s", battenKeyName(key), value, c.env.Resume)
	}
	return enabled, nil
}

// pastOpenWindow reports whether status is past Open-Window.
// It holds an Open-Window history entry, and its current producer is a row after Open-Window.
func pastOpenWindow(status shedengine.Status) bool {
	switch status.CurrentProducer {
	case battenrecipe.NameWorktreeCreate, battenrecipe.NameSeedChild, battenrecipe.NameOpenWindow:
		return false
	}
	for _, entry := range status.History {
		if entry.Producer == battenrecipe.NameOpenWindow {
			return true
		}
	}
	return false
}

// windowClosed reports whether the run's window is closed for good:
// batten.close_window is on and the run's current row is Close-Window or a later row.
// History must not decide this, since a goto back to Run-Shed or earlier only appends to it
// and the window must open again.
func (c *battenCLI) windowClosed(status shedengine.Status) (bool, error) {
	if !closesWindowAt(status.CurrentProducer) {
		return false, nil
	}
	return c.battenSwitch("close_window")
}
