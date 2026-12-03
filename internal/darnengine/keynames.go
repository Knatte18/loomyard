// keynames.go declares the darn.yaml key paths the package's messages cite and renders a key's full name.

package darnengine

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// WriterModel names the setting holding the model-spec the darn writer's session runs under.
var WriterModel = shuttleengine.ModelKey{Module: configModule, Key: writerKey}

// The darn.yaml key paths that messages cite.
const (
	writerKey                 = "writer"
	writerTimeoutMinKey       = "writer_timeout_min"
	writerTimeoutNoticeMinKey = "writer_timeout_notice_min"
	gateFixerKey              = "gate_fixer"
	reportDirKey              = "report_dir"
	treeScopeKey              = "tree_scope"
)

// keyName returns the full name of the darn.yaml key at path.
func keyName(path string) string {
	return configengine.KeyName(configModule, path)
}
