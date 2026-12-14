// hostmerge.go runs a tented session's merge step on the host through the strand broker.

package creelcli

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/strandbroker"
)

// RunHostMerge runs one merge step in the worktree at location on the host and waits for its end.
// step is one of the merge steps of the layout, and paths are those of a stage step.
// answer is the host's JSON, and refusal the text of a step that failed, empty for one that did not.
// err is a failure to run the step at all.
func RunHostMerge(location *lymcwd.Location, step string, paths []string) (answer []byte, refusal string, err error) {
	dirs := fabricengine.ConfigDirs(location)
	reedCfg, err := reedengine.LoadConfig(dirs, "reed")
	if err != nil {
		return nil, "", err
	}
	shuttleCfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		return nil, "", err
	}
	reedGeom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return nil, "", err
	}
	access, err := shuttleengines.Access(shuttleengines.AccessSpec{
		ReedConfig:    reedCfg,
		ReedGeometry:  reedGeom,
		ShuttleConfig: shuttleCfg,
		Dirs:          dirs,
		Broker:        BrokerDial(location),
	})
	if err != nil {
		return nil, "", err
	}
	result, err := access.Runner.RunKindWith(string(strandbroker.KindFabricMerge), location.WorktreeName, shuttleengine.GatedArgs{Step: step, Paths: paths})
	if err != nil {
		return nil, "", err
	}
	return result.Answer, result.Error, nil
}
