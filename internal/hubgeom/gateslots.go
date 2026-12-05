// gateslots.go implements GateSlots, the hub-mode constructor of the gate-slot pool every Go-side gate site is told.

package hubgeom

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// GateDir returns the gate directory of l's hub, the Bolt checkout's, which every worktree of the hub shares.
// It holds the gate-slot pool and the gate records the hub's worktrees share.
func GateDir(l *lymcwd.Location) string {
	return gateslot.Dir(fabriclayout.BoltDir(l.HubPath))
}

// GateSlots returns the gate-slot pool of l's hub.
// Its slot directory is the Bolt checkout's.
// Its limits are read strictly from the Bolt checkout's gate.yaml and this machine's override at every acquire.
// While the pool holds no kept limits, a gate config that cannot be loaded surfaces at acquire.
// It surfaces as an error naming each file in the stack.
// Once it holds some, from an earlier read or from Pool.KeepLimits, the acquire uses them and logs a warning.
func GateSlots(l *lymcwd.Location) *gateslot.Pool {
	boltDir := fabriclayout.BoltDir(l.HubPath)
	return &gateslot.Pool{
		Dir: GateDir(l),
		Limits: func() (gateslot.Limits, error) {
			dirs := fabricengine.ConfigDirs(l)
			cfg, err := gateslot.LoadConfig(dirs)
			if err != nil {
				named := configengine.ConfigFile(boltDir, "gate")
				for _, file := range gateslot.ConfigFiles(dirs)[1:] {
					named += " and " + file
				}
				return gateslot.Limits{}, fmt.Errorf("load %s: %w", named, err)
			}
			return cfg.Limits(), nil
		},
	}
}
