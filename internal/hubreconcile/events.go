// events.go records the config layer files a walk rewrote as hub events, one event per changed key.

package hubreconcile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// eventActor is the actor of every config-change event the walk records.
const eventActor = "hubreconcile"

// anchorSnapshot is the bytes of the config files under one worktree's anchor, taken before a step wrote them.
type anchorSnapshot struct {
	anchor string
	prior  map[string][]byte
}

// configModuleNames returns every module whose config file a reconcile under one anchor may write:
// the registered modules and the modules their cross-module moves name, retired ones included.
func configModuleNames() []string {
	var names []string
	for _, module := range configreg.Modules() {
		names = append(names, module.Name)
		for _, move := range module.Spec().CrossMoves {
			names = append(names, move.Module)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// configChangeDrafts returns one event per key that differs between prior and the module files now under anchor.
// A module's base file is of baseLayer and its local override file of the local layer.
// A file prior did not capture, or that cannot be read now, yields no event.
func configChangeDrafts(anchor string, baseLayer configengine.Layer, prior map[string][]byte) []hubevents.Draft {
	var drafts []hubevents.Draft
	for _, module := range configModuleNames() {
		files := []struct {
			path  string
			layer configengine.Layer
		}{
			{configengine.ConfigFile(anchor, module), baseLayer},
			{configengine.LocalFile(anchor, module), configengine.LayerLocal},
		}
		for _, file := range files {
			before, captured := prior[file.path]
			if !captured {
				continue
			}
			after, err := os.ReadFile(file.path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if bytes.Equal(before, after) {
				continue
			}
			drafts = append(drafts, hubevents.ConfigChangeDrafts(eventActor, module, string(file.layer), before, after, "")...)
		}
	}
	return drafts
}

// recordConfigChanges records in the event record at boardDir the config keys under anchor that differ from prior.
func recordConfigChanges(boardDir, anchor string, baseLayer configengine.Layer, prior map[string][]byte) {
	boardengine.RecordEvents(boardDir, configChangeDrafts(anchor, baseLayer, prior)...)
}

// snapshotAnchors captures the config files under each worktree's anchor.
// A worktree whose files cannot be read is left out, so its changes record no event.
func snapshotAnchors(worktrees []fabriclayout.CodeWorktree) []anchorSnapshot {
	snapshots := make([]anchorSnapshot, 0, len(worktrees))
	for _, w := range worktrees {
		prior, err := snapshotConfig(w.Anchor)
		if err != nil {
			continue
		}
		snapshots = append(snapshots, anchorSnapshot{anchor: w.Anchor, prior: prior})
	}
	return snapshots
}

// recordAnchorChanges records in one write the keys that changed in each snapshotted worktree's files since the snapshot.
func recordAnchorChanges(boardDir string, snapshots []anchorSnapshot) {
	var drafts []hubevents.Draft
	for _, snapshot := range snapshots {
		drafts = append(drafts, configChangeDrafts(snapshot.anchor, configengine.LayerWorktree, snapshot.prior)...)
	}
	boardengine.RecordEvents(boardDir, drafts...)
}
