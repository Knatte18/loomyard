// tenting.go implements creelengine's Tenting seam over the hub's shuttle and creel configs and its run records.
// It reads the hub's tenting switch, a strand's last launch record and the tented senders' Slack budget settings.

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

// HubTenting reports whether the shuttle config of the hub's prime has the tenting switch on.
func (t *hubTenting) HubTenting() (bool, error) {
	prime, err := lymcwd.NamedWorktree(t.hubPath, t.primeName())
	if err != nil {
		return false, err
	}
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec().Name)
	if err != nil {
		return false, shuttleengine.TentingUnreadable(err)
	}
	return cfg.Tenting, nil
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

// RelaunchWayForward names the hub's tenting switch and the relaunch of receiver that bring it under tenter.
func (t *hubTenting) RelaunchWayForward(receiver string) string {
	return fmt.Sprintf("turn %s on in the receiver's hub while it is off, and relaunch %s under tenter, with tenter on its PATH",
		configengine.KeyName(shuttleengine.ConfigSpec().Name, shuttleengine.TentingKey), receiver)
}
