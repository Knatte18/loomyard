// tenting.go implements creelengine's Tenting seam over the hub's shuttle and creel configs and its run records.
// It reads the hub's tenting switch, a strand's last launch record and the tented senders' Slack budget settings.
// It also lists the reed server's panes that the strand identity records bind.

package creelcli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

var _ creelengine.Tenting = (*hubTenting)(nil)

// hubTenting is creelengine.Tenting over one hub.
// It reads the hub's configs and run records at each call and caches nothing.
type hubTenting struct {
	hubPath string
	// budgetPath is the Slack budget file of the hub, empty when stateErr is set.
	budgetPath string
	// stateErr is why the per-user state directory could not be resolved, or nil.
	stateErr error
}

// newHubTenting returns the Tenting of the hub at hubPath whose geometry is geometry.
// It resolves the per-user state directory that holds the hub's Slack budget file once.
func newHubTenting(geometry creelengine.Geometry, hubPath string) *hubTenting {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return &hubTenting{hubPath: hubPath, stateErr: err}
	}
	budgetPath := filepath.Join(stateDir, lymdirs.CreelSlackBudgetDirName, creelengine.SocketDirName(geometry.Shortname, hubPath)+".json")
	return &hubTenting{hubPath: hubPath, budgetPath: budgetPath}
}

// primeName is the directory name of the hub's prime worktree, named for the repository the hub holds.
func (t *hubTenting) primeName() string {
	return strings.TrimSuffix(filepath.Base(t.hubPath), fabriclayout.HubSuffix)
}

// HubTenting reports whether tenting is on for the hub: its prime's switch on, on a kernel that enforces tenter.
func (t *hubTenting) HubTenting() (bool, error) {
	prime, err := lymcwd.NamedWorktree(t.hubPath, t.primeName())
	if err != nil {
		return false, err
	}
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec().Name)
	if err != nil {
		return false, shuttleengine.TentingUnreadable(err)
	}
	return cfg.TentingState() == shuttleengine.TentingOn, nil
}

// StrandTented reports whether the run record of the last launch of strand's session says it ran inside tenter.
// An orch is read from the run directory its orch state names, resolved from the orch's name alone.
// Any other strand is found by its guid among the runs of its worktree.
// A strand with no run record reads untented.
func (t *hubTenting) StrandTented(strand creelengine.Strand) (bool, error) {
	if creelengine.IsOrchStrand(strand.Name) {
		return t.orchTented(strand.Name)
	}
	location, err := lymcwd.ResolveWorktree(strand.Worktree)
	if err != nil {
		return false, fmt.Errorf("creel: resolve worktree %s: %w", strand.Worktree, err)
	}
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(location), shuttleengine.ConfigSpec().Name)
	if err != nil {
		return false, err
	}
	run, _, err := shuttleengine.FindRun(cfg, location.AnchorPath(), strand.GUID)
	if errors.Is(err, shuttleengine.ErrNoRunRecord) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return run.Tented, nil
}

// orchTented reports whether the run directory that the orch state of the orch called name records ran inside tenter.
// The orch's worktree is the prime for a name with no slug and the beam of that slug otherwise.
// An orch state with no run directory reads untented.
func (t *hubTenting) orchTented(name string) (bool, error) {
	parsed, err := agentname.Parse(name)
	if err != nil {
		return false, err
	}
	worktreeName := parsed.Slug
	if worktreeName == "" {
		worktreeName = t.primeName()
	}
	location, err := lymcwd.NamedWorktree(t.hubPath, worktreeName)
	if err != nil {
		return false, err
	}
	orchState, _, err := orchengine.PeekState(orchroute.Paths(location))
	if err != nil {
		return false, err
	}
	if orchState.RunDir == "" {
		return false, nil
	}
	return shuttleengine.LaunchTented(orchState.RunDir)
}

// SlackDailyBytes reads creel.tented_slack_daily_bytes from the hub's board config.
// It returns the error that kept the per-user state directory from resolving, so a post is refused with it.
func (t *hubTenting) SlackDailyBytes() (int64, error) {
	if t.stateErr != nil {
		return 0, t.stateErr
	}
	cfg, err := creelconfig.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(t.hubPath)})
	if err != nil {
		return 0, err
	}
	return cfg.TentedSlackDailyBytes, nil
}

// SlackBudgetPath is the hub's Slack budget file under the per-user state directory.
// It is empty when that directory is unreadable.
func (t *hubTenting) SlackBudgetPath() string {
	return t.budgetPath
}

// PlacedPanes lists the live panes of the hub's reed server that a strand identity record binds, each with its strand.
// It lists the server through the prime's reed engine, and scans the records of that server's socket.
func (t *hubTenting) PlacedPanes() ([]creelengine.PlacedPane, error) {
	prime, err := lymcwd.NamedWorktree(t.hubPath, t.primeName())
	if err != nil {
		return nil, err
	}
	reed, _, err := wireReed(prime, reedengine.Outside{})
	if err != nil {
		return nil, err
	}
	panes, err := reed.ListServerPanes()
	if err != nil {
		return nil, fmt.Errorf("creel: list the panes of the hub's reed server: %w", err)
	}
	records, err := reedengine.ScanStrandIdentities(reedengine.ServerSocketPath(reed.Socket()))
	if err != nil {
		return nil, err
	}
	return placedPanes(panes.Bindings(), records), nil
}

// placedPanes pairs each live pane of bindings with the strand of every record that binds the same pane id and pid.
func placedPanes(bindings []reedengine.PaneBinding, records []reedengine.StrandIdentity) []creelengine.PlacedPane {
	var placed []creelengine.PlacedPane
	for _, binding := range bindings {
		for _, record := range records {
			if record.Binding != nil && *record.Binding == binding {
				placed = append(placed, creelengine.PlacedPane{PID: binding.PanePID, Strand: record.Name})
			}
		}
	}
	return placed
}

// RelaunchWayForward names the hub's tenting switch and the relaunch of receiver that bring it under tenter.
func (t *hubTenting) RelaunchWayForward(receiver string) string {
	return fmt.Sprintf("turn %s on in the receiver's hub while it is off, and relaunch %s under tenter, with tenter on its PATH",
		configengine.KeyName(shuttleengine.ConfigSpec().Name, shuttleengine.TentingKey), receiver)
}
