// runrecordarchive.go builds the seam that moves Weaver's run record out of the way when a plan is written afresh.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// runRecordArchiver returns the seam that moves the run record of the run at geom into dest.
// A batch agent's pane can outlive its step.
// The seam therefore first leaves no live agent that writes a report, and moves nothing while one still runs.
func runRecordArchiver(runner *shuttleengine.Runner, geom weaverengine.Geometry) func(dest string) error {
	return func(dest string) error {
		if err := runner.EndAgentsUnder(geom.ReportsDir); err != nil {
			return err
		}
		return weaverengine.ArchiveRunRecord(geom, dest)
	}
}
