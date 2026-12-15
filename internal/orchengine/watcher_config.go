// watcher_config.go keeps a running watcher on the current orch.yaml.
// A changed layer file is loaded at the next tick, and the thresholds in force are recorded in State.

package orchengine

import (
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// configFollow is how the watcher follows orch.yaml; the zero value follows nothing.
type configFollow struct {
	// read answers the config and whether it was loaded at this call, nil when the watcher was never told one.
	read func() (cfg Config, loaded bool, err error)
	// failures is the failure episode of the reads, which repeat on every tick while the file does not load.
	failures logger.Episode
}

// configFileStamp identifies one version of a config layer file; the zero value is a file that cannot be read.
type configFileStamp struct {
	modTimeNS int64
	size      int64
}

// ConfigReader returns a reader of the orch config under dirs for a caller that polls it.
// The first call loads the config, and a later call loads it only when a layer file changed since the last good load.
// loaded is false, and cfg is zero, when nothing changed or the load failed.
// A failed load is tried again at the next call.
// The reader is not safe for concurrent use.
func ConfigReader(dirs configengine.Dirs) func() (cfg Config, loaded bool, err error) {
	spec := ConfigSpec()
	var paths []string
	for _, layer := range []configengine.Layer{configengine.LayerDefault, configengine.LayerWorktree, configengine.LayerMachine, configengine.LayerLocal} {
		if path, applies := configengine.LayerFile(dirs, spec, layer); applies {
			paths = append(paths, path)
		}
	}
	var lastGood []configFileStamp
	return func() (Config, bool, error) {
		// The stamps are taken before the load, so a write during the load still reads as a change at the next call.
		stamps := make([]configFileStamp, len(paths))
		for i, path := range paths {
			if info, err := os.Stat(path); err == nil {
				stamps[i] = configFileStamp{modTimeNS: info.ModTime().UnixNano(), size: info.Size()}
			}
		}
		if lastGood != nil && slices.Equal(stamps, lastGood) {
			return Config{}, false, nil
		}
		cfg, err := LoadConfig(dirs, spec.Name)
		if err != nil {
			return Config{}, false, err
		}
		lastGood = stamps
		return cfg, true, nil
	}
}

// WatchConfig tells the watcher the function that reads its config, called once per tick.
// loaded is true when cfg was loaded at that call, and the watcher then goes on with cfg.
// A watcher never told one keeps the config it was built with.
func (w *Watcher) WatchConfig(read func() (cfg Config, loaded bool, err error)) {
	w.config.read = read
}

// refreshConfig takes up a changed config and records the thresholds in force in st, saving st when they differ.
// A config that does not load leaves the watcher on the one it has and is no tick error.
func (w *Watcher) refreshConfig(st *State) error {
	if w.config.read == nil {
		return nil
	}
	cfg, loaded, err := w.config.read()
	if err != nil {
		w.config.failures.Fail("orch: the orch config does not load; the watcher keeps the one it has", "error", err)
	} else {
		w.config.failures.Recover("orch: the orch config loads again")
	}
	if loaded && cfg != w.cfg {
		logger.Info("orch: the watcher took up a changed config", "softThreshold", cfg.SoftThreshold(), "threshold", cfg.Threshold(), "mode", cfg.Mode())
		w.cfg = cfg
	}
	soft, hard := w.cfg.SoftThreshold(), w.cfg.Threshold()
	if st.WatcherSoftThresholdTokens == soft && st.WatcherThresholdTokens == hard {
		return nil
	}
	st.WatcherSoftThresholdTokens, st.WatcherThresholdTokens = soft, hard
	return w.save(*st)
}
