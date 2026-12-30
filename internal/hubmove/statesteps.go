// statesteps.go holds the mending steps for the sessions of the hub and for the state that lym stores with paths in it.

package hubmove

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/loomcli"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// move returns the hub's move, by which stored paths are rewritten.
func (hub MovedHub) move() movedpath.Move {
	return movedpath.New(hub.Former, hub.Path)
}

// moveSessions files the agents' sessions of the hub under its present folder, on every account of this machine.
// The provider's own settings files are named and left as they are.
func moveSessions(hub MovedHub) (Outcome, error) {
	worktrees, movers, err := worktreesAndMovers(hub)
	if err != nil {
		return Outcome{}, err
	}
	var folders []string
	for _, worktree := range worktrees {
		folders = append(folders, worktree.WorktreePath(), worktree.AnchorPath())
	}
	var outcome Outcome
	renamed := Change{Kind: "session folders renamed"}
	var failures []error
	for _, mover := range movers {
		moved, err := mover.MoveSessions(hub.move(), folders)
		failures = append(failures, err)
		renamed.Count += moved.Folders
		for _, left := range moved.Left {
			outcome.Left = append(outcome.Left, Unmended{What: left.Folder, Cause: left.Cause, WayForward: left.WayForward})
		}
		if len(moved.Settings) > 0 {
			outcome.Warnings = append(outcome.Warnings, fmt.Sprintf("these settings files of the agents still name the old place, and lym writes none of them: %s; "+
				"way forward: accept the moved folder when a session asks whether to trust it, and change a rule of your own that names the old place by hand", strings.Join(moved.Settings, ", ")))
		}
	}
	outcome.Changed = []Change{renamed}
	return outcome, errors.Join(failures...)
}

// worktreesAndMovers returns the paired worktrees of the hub, and the engines whose sessions follow its move.
func worktreesAndMovers(hub MovedHub) ([]*lymcwd.Location, []shuttleengine.HubMover, error) {
	worktrees, err := pairedWorktrees(hub.Path)
	if err != nil {
		return nil, nil, err
	}
	prime, err := hubgeom.PrimeOfHub(hub.Path)
	if err != nil {
		return nil, nil, err
	}
	return worktrees, shuttleengines.HubMovers(fabricengine.ConfigDirs(prime)), nil
}

// worktreeCounts counts what mending the stored paths of the hub and its worktrees changed.
type worktreeCounts struct {
	strandTables, identities, orchStates, runs, approvals int
	dobbyStates, agentRecords, ledgerEntries, teardowns   int
}

// mendWorktreeState makes what lym stores of the hub and each worktree name the present folder.
// Those are records that lym reads again after a start.
func mendWorktreeState(hub MovedHub) (Outcome, error) {
	worktrees, movers, err := worktreesAndMovers(hub)
	if err != nil {
		return Outcome{}, err
	}
	prime, err := hubgeom.PrimeOfHub(hub.Path)
	if err != nil {
		return Outcome{}, err
	}
	var counts worktreeCounts
	var failures []error
	for _, worktree := range worktrees {
		err := errors.Join(
			counts.mendWorktree(worktree, movers, hub.move()),
			counts.mendWorktreeRecords(prime, worktree, hub.move()),
		)
		if err != nil {
			failures = append(failures, fmt.Errorf("the worktree %s: %w", worktree.WorktreeName, err))
		}
	}
	failures = append(failures, counts.mendHubRecords(prime, hub.move()))
	return Outcome{Changed: []Change{
		{Kind: "strand tables rewritten", Count: counts.strandTables},
		{Kind: "strand identity records moved", Count: counts.identities},
		{Kind: "orch states rewritten", Count: counts.orchStates},
		{Kind: "run folders with their paths rewritten", Count: counts.runs},
		{Kind: "autorun approvals moved", Count: counts.approvals},
		{Kind: "dobby states rewritten", Count: counts.dobbyStates},
		{Kind: "helper agent records rewritten", Count: counts.agentRecords},
		{Kind: "push ledger entries rewritten", Count: counts.ledgerEntries},
		{Kind: "pending teardown records rewritten", Count: counts.teardowns},
	}}, errors.Join(failures...)
}

// mendWorktree mends the stored paths of one worktree and adds what changed to the counts.
// A part that fails does not stop the others.
func (c *worktreeCounts) mendWorktree(worktree *lymcwd.Location, movers []shuttleengine.HubMover, move movedpath.Move) error {
	anchor := worktree.AnchorPath()
	strands, reedErr := reedengine.MendMovedAnchor(filepath.Join(anchor, lymdirs.DotLymDirName), anchor, move)
	c.strandTables += countOf(strands.StrandTable)
	c.identities += strands.Identities

	orchMended, orchErr := orchengine.MendMovedState(orchroute.Paths(worktree), move)
	c.orchStates += countOf(orchMended)

	approvalMoved, approvalErr := loomcli.MoveAutorunApproval(move, anchor)
	c.approvals += countOf(approvalMoved)

	runs, runsErr := mendRuns(worktree, movers, move)
	c.runs += runs
	return errors.Join(reedErr, orchErr, approvalErr, runsErr)
}

// mendRuns mends the stored paths of the runs of worktree and returns how many run folders changed.
func mendRuns(worktree *lymcwd.Location, movers []shuttleengine.HubMover, move movedpath.Move) (int, error) {
	config, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(worktree), "shuttle")
	if err != nil {
		return 0, err
	}
	return shuttleengine.MendMovedRuns(config, worktree.AnchorPath(), move, func(dir string) (bool, error) {
		changed := false
		var failures []error
		for _, mover := range movers {
			mended, err := mover.MendLaunchFiles(dir, move)
			changed = changed || mended
			failures = append(failures, err)
		}
		return changed, errors.Join(failures...)
	})
}

// countOf returns 1 for a change that was made and 0 for none.
func countOf(changed bool) int {
	if changed {
		return 1
	}
	return 0
}

// mendHubView makes the hub view's list of hubs name the present folder.
// The list of a running server is left, since the server would write its own back.
func mendHubView(hub MovedHub) (Outcome, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return Outcome{}, err
	}
	paths := hubview.Paths(stateDir)
	mended, err := hubview.MendMovedHub(paths, hub.move())
	if errors.Is(err, hubview.ErrServerRuns) {
		return Outcome{Left: []Unmended{{
			What:       paths.State,
			Cause:      err.Error(),
			WayForward: "close the hub view's pages and wait until its server ends, then run the same command again",
		}}}, nil
	}
	return Outcome{Changed: []Change{{Kind: "hub view lists rewritten", Count: countOf(mended)}}}, err
}

// rewriteWorkspaces writes the hub's editor workspace files anew, since their start task names the hub's folder.
func rewriteWorkspaces(hub MovedHub) (Outcome, error) {
	prime, err := hubgeom.PrimeOfHub(hub.Path)
	if err != nil {
		return Outcome{}, err
	}
	mutations := fabricengine.NewMutations(hub.Path)
	_, err = fabricengine.RegenerateHubWorkspace(mutations, prime)
	rewritten := Change{Kind: "workspace files rewritten"}
	for _, mutation := range mutations.Snapshot().Entries() {
		rewritten.Count += countOf(strings.HasSuffix(mutation.Target, filepath.Ext(fabricengine.HubWorkspacePath(prime))))
	}
	return Outcome{Changed: []Change{rewritten}}, err
}
