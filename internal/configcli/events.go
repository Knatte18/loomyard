// events.go records the keys a config write changed as hub events, one event per changed key.

package configcli

import (
	"bytes"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

// layerEvents addresses the hub events of one module's write to one layer file.
type layerEvents struct {
	// boardDir is the hub's board dir; empty for a worktree that belongs to no hub, which records nothing.
	boardDir string
	module   string
	layer    configengine.Layer
	why      string
}

// layerEvents returns the events of a write to module's file of layer, carrying the --why text.
func (d configDirs) layerEvents(module string, layer configengine.Layer) layerEvents {
	return layerEvents{boardDir: d.board, module: module, layer: layer, why: d.why}
}

// record records one event per key a successful write changed in the layer file at path.
// It compares the file as it now stands with before, the file as it stood ahead of the write.
// A file that did not exist reads as empty on either side.
// A write that changed nothing, or a file that cannot be read, records nothing.
func (e layerEvents) record(before fileSnapshot, path string) {
	if e.boardDir == "" {
		return
	}
	after, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return
	}
	if bytes.Equal(before.data, after) {
		return
	}
	boardengine.RecordEvents(e.boardDir,
		hubevents.ConfigChangeDrafts(hubevents.ActorFromEnv(), e.module, string(e.layer), before.data, after, e.why)...)
}
