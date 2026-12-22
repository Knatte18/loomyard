// tenting.go implements creelengine's Tenting seam over the hub's creel config and reed server.
// It reads the tented senders' Slack budget settings.
// It also lists the reed server's panes that the strand identity records bind.

package creelcli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

var _ creelengine.Tenting = (*hubTenting)(nil)

// hubTenting is creelengine.Tenting over one hub.
// It reads the hub's config and identity records at each call and caches nothing.
type hubTenting struct {
	hubPath string
	// budgetPath is the Slack budget file of the hub, empty when stateErr is set.
	budgetPath string
	// stateErr is why the per-user state directory could not be resolved, or nil.
	stateErr error
}

// newTentingSeam returns the Tenting of the hub at hubPath whose geometry is geometry.
// It resolves the per-user state directory that holds the hub's Slack budget file once.
func newTentingSeam(geometry creelengine.Geometry, hubPath string) *hubTenting {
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
