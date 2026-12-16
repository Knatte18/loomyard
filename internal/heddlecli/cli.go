// cli.go builds the heddle cobra command and its pre-run, which resolves the hub.
// The verbs live in verbs.go.

package heddlecli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// groupName is the command name of the module's group.
const groupName = "heddle"

// heddleCLI holds what the verbs share once the pre-run has resolved the hub.
// A nil save means heddleengine.Save, and a nil spawnSync means boardengine.SpawnSync.
// A zero renderer waits heddleengine.DefaultBoltLockWait.
// So a receiver a test builds by hand behaves like the one the command builds.
type heddleCLI struct {
	location *lymcwd.Location
	boltDir  string
	out      io.Writer
	renderer heddleengine.Renderer
	// save writes the store into the Bolt checkout.
	save func(boltDir string, store heddleengine.Store) error
	// spawnSync starts the board's detached Bolt sync of the checkout.
	spawnSync func(boltDir string) error
	// lockWait is how long a write waits for its lock; zero means heddleengine.DefaultBoltLockWait.
	lockWait time.Duration
}

// writeLockWait returns how long a write waits for its lock.
func (c *heddleCLI) writeLockWait() time.Duration {
	if c.lockWait == 0 {
		return heddleengine.DefaultBoltLockWait
	}
	return c.lockWait
}

// Command returns the cobra command for the heddle module.
func Command() *cobra.Command {
	return commandOf(&heddleCLI{})
}

// commandOf builds the heddle command tree over c, so a test can hand it a receiver with its seams replaced.
func commandOf(c *heddleCLI) *cobra.Command {
	heddle := &cobra.Command{
		Use:   groupName,
		Short: "list, set, remove, show and render the instruction entries heddle stores for the hub, and print lym's glossary",
		Long: `heddle delivers the instruction text agents get from two layers: the
entries lym ships in its binary, read-only, and the repository's own in
heddle.json in the hub's Bolt checkout. It renders file
targets into git-excluded files at a worktree's anchor directory, in that
order, and it appends prompt targets to the system prompt of the Claude
sessions launched in the hub: claude-prompt to every one, orch-prompt to an
orch session alone. An entry with a condition renders only in a repository that
tracks a file matching its glob. A hub that sets
` + lymOverrideName() + ` may override a shipped entry's text with set --layer lym.

set and remove change the repository's store under the Bolt write lock, render
HEDDLE.md beside it, an index of the files rendered next to it: what the agent
files, the session prompts, an orch session, the board-policy skill and the
Claude settings receive. They render every file target
into every live worktree of the hub unless given --no-render, and start the
board's detached Bolt sync, which commits and pushes the store and those files.
A worktree also takes a change when lym makes it, at a take-in render
and at a hand render; a Claude session takes it at its launch or adoption, or
at its next compaction after a file render. Every verb but glossary runs from a
code worktree of a hub.`,
		RunE:              clihelp.GroupRunE,
		PersistentPreRunE: c.resolvePersistentPreRun,
	}
	heddle.AddCommand(c.listCmd(), c.getCmd(), c.setCmd(), c.removeCmd(), c.importPatternCmd(), c.showCmd(), c.renderCmd(), glossaryCmd())
	return heddle
}

// resolvePersistentPreRun resolves the hub for a verb and stores it on c.
// The group itself and the glossary verb resolve nothing.
// So a bare listing, an unknown-subcommand error or the glossary needs no hub.
func (c *heddleCLI) resolvePersistentPreRun(cmd *cobra.Command, args []string) error {
	if cmd.Name() == groupName || (cmd.Name() == glossaryVerb && cmd.HasParent() && cmd.Parent().Name() == groupName) {
		return nil
	}
	ctx := cmd.Context()
	c.out = cmd.OutOrStdout()
	cwd, err := lymcwd.CwdFrom(ctx)
	if err == nil {
		err = c.wire(cwd)
	}
	if err != nil {
		clihelp.Abort(ctx, output.Err(c.out, err.Error()))
		return nil
	}
	return nil
}

// wire resolves the hub of cwd into c's location and Bolt checkout.
// A cwd that does not resolve is refused with the way forward.
// A worktree fabric does not drive keeps fabric's own error text.
// A hub without a Bolt checkout is refused, and the error names `lym fabric clone`, which creates one.
func (c *heddleCLI) wire(cwd string) error {
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return fmt.Errorf("heddle: %w; way forward: run lym heddle from a code worktree of a hub, such as its prime", err)
	}
	if err := fabricengine.RequireDrivableWorktree(location); err != nil {
		return err
	}
	boltDir := fabriclayout.BoltDir(location.HubPath)
	if info, err := os.Stat(boltDir); err != nil || !info.IsDir() {
		return fmt.Errorf("heddle: the hub's Bolt checkout %s is missing; way forward: lym heddle runs only in a hub `lym fabric clone` made, which creates one", boltDir)
	}
	c.location = location
	c.boltDir = boltDir
	return nil
}

// namedWorktree returns the location of the worktree of c's hub that name is the last path element of.
// A name that matches no listed worktree, or only a worktree git marks prunable, is refused.
// So a render writes and seeds only in an existing worktree of its own hub.
func (c *heddleCLI) namedWorktree(name string) (*lymcwd.Location, error) {
	entries, err := fabricengine.List(c.location.WorktreePath())
	if err != nil {
		return nil, fmt.Errorf("heddle: list the hub's worktrees: %w", err)
	}
	prunable := false
	for _, entry := range entries {
		if filepath.Base(filepath.FromSlash(entry.Path)) != name {
			continue
		}
		if !entry.Prunable {
			return lymcwd.NamedWorktree(c.location.HubPath, name)
		}
		prunable = true
	}
	if prunable {
		return nil, fmt.Errorf("heddle: worktree %q is listed but its directory is gone; way forward: run `git worktree prune` in the hub's prime to clear the stale entry, and see `lym fabric list`", name)
	}
	return nil, fmt.Errorf("heddle: no worktree named %q in this hub; way forward: pick the last element of a path `lym fabric list` prints", name)
}

// ChangeStore applies change to the store of the hub cwd lies in, under the Bolt write lock.
// It then starts the board's detached Bolt sync.
// It is the write path `lym heddle set` and `remove` use.
// So another module's verb can write heddle entries of its own through it.
// A cwd that is no drivable worktree of a hub, or a change the store refuses, returns the error and saves nothing.
// A sync that did not start after the save returns a warning naming `lym board sync`, with no error.
func ChangeStore(cwd string, change func(*heddleengine.Store) error) (warning string, err error) {
	return (&heddleCLI{}).changeStore(cwd, change)
}

// changeStore applies change through c's seams, so a test can replace the save and the sync.
// It renders no worktree.
func (c *heddleCLI) changeStore(cwd string, change func(*heddleengine.Store) error) (warning string, err error) {
	if err := c.wire(cwd); err != nil {
		return "", err
	}
	file := c.repositoryFile()
	if err := c.saveLocked(file, change); err != nil {
		return "", err
	}
	return c.syncAfterSave(file), nil
}

// ChangeStoreAndRender applies change to the repository store of cwd's hub and saves it under the Bolt write lock.
// A refused change saves nothing and is returned.
// It then renders every file target into each live worktree of the hub before it starts the sync.
// Each worktree that failed to render, each render warning and a sync that did not start is one warning, with no error.
func ChangeStoreAndRender(cwd string, change func(*heddleengine.Store) error) (warnings []string, err error) {
	return (&heddleCLI{}).changeStoreAndRender(cwd, change)
}

// changeStoreAndRender applies and renders the change through c's seams, so a test can replace the save and the sync.
func (c *heddleCLI) changeStoreAndRender(cwd string, change func(*heddleengine.Store) error) (warnings []string, err error) {
	if err := c.wire(cwd); err != nil {
		return nil, err
	}
	file := c.repositoryFile()
	if err := c.saveLocked(file, change); err != nil {
		return nil, err
	}
	_, failed, warnings := c.renderEveryWorktree()
	for _, failure := range failed {
		warnings = append(warnings, failure.Worktree+": "+failure.Error)
	}
	if warning := c.syncAfterSave(file); warning != "" {
		warnings = append(warnings, warning)
	}
	return warnings, nil
}

// saveStore writes the store through c's save seam, or heddleengine.Save when none is set.
func (c *heddleCLI) saveStore(store heddleengine.Store) error {
	if c.save != nil {
		return c.save(c.boltDir, store)
	}
	return heddleengine.Save(c.boltDir, store)
}

// startSync starts the board's Bolt sync through c's spawnSync seam, or boardengine.SpawnSync when none is set.
func (c *heddleCLI) startSync() error {
	if c.spawnSync != nil {
		return c.spawnSync(c.boltDir)
	}
	return boardengine.SpawnSync(c.boltDir)
}
