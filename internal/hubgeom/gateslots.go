// gateslots.go implements GateSlots, the hub-mode constructor of the gate-slot pool.

package hubgeom

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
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
// Its directory for temporary files is the hub's shared one, or none when the hub's env config sets one itself.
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
	return &gateslot.Pool{
		Dir: GateDir(l), Limits: gateslot.CachedLimits(digest, load),
		TempDir: func() string { return buildTempDir(l) },
	}
}

// buildTempDir returns the directory for temporary files that the builds of l's hub share.
// It is empty when the hub's env config sets the directory itself, and when none can be used, which is logged.
func buildTempDir(l *lymcwd.Location) string {
	hubEnv, err := envconfig.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		logger.Warn("hubgeom: a build keeps the inherited directory for temporary files, since the env config did not read", "hub", l.HubPath, "cause", err)
		return ""
	}
	if _, set := hubEnv.Vars[gateslot.TempDirEnv]; set {
		return ""
	}
	dir, err := gateslot.SharedTempDir(l.HubPath)
	if err != nil {
		logger.Warn("hubgeom: a build keeps the inherited directory for temporary files", "hub", l.HubPath, "cause", err)
		return ""
	}
	return dir
}
