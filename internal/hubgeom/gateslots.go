// gateslots.go implements GateSlots, the hub-mode constructor of the gate-slot pool.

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
// It holds the gate-slot pool and the gate records.
func GateDir(l *lymcwd.Location) string {
	return gateslot.Dir(fabriclayout.BoltDir(l.HubPath))
}

// GateSlots returns the gate-slot pool of l's hub.
// Its slot directory is the Bolt checkout's.
// Its limits are those the Bolt checkout's gate.yaml and this machine's override give, loaded strictly.
// Every read sees a change to either file at once, and parses them only after a change.
func GateSlots(l *lymcwd.Location) *gateslot.Pool {
	return gateSlotsLoadedBy(l, gateslot.LoadConfig)
}

// gateSlotsLoadedBy returns the gate-slot pool of l's hub, whose limits loadConfig reads from the config directories.
// It loads them again only after a config file changes.
func gateSlotsLoadedBy(l *lymcwd.Location, loadConfig func(configengine.Dirs) (gateslot.Config, error)) *gateslot.Pool {
	boltDir := fabriclayout.BoltDir(l.HubPath)
	spec := gateslot.ConfigSpec()
	digest := func() (string, error) {
		return configengine.InputDigest(fabricengine.ConfigDirs(l), spec)
	}
	load := func() (gateslot.Limits, error) {
		dirs := fabricengine.ConfigDirs(l)
		cfg, err := loadConfig(dirs)
		if err != nil {
			named := configengine.ConfigFile(boltDir, "gate")
			for _, file := range gateslot.ConfigFiles(dirs)[1:] {
				named += " and " + file
			}
			return gateslot.Limits{}, fmt.Errorf("load %s: %w", named, err)
		}
		return cfg.Limits(), nil
	}
	return &gateslot.Pool{Dir: GateDir(l), Limits: gateslot.CachedLimits(digest, load)}
}
