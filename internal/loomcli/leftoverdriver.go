// leftoverdriver.go ends the driver sessions that a run started by an earlier lym left in reed.
// The run's driver is a process with no strand, so a strand of the driver role never drives the run.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// leftoverDriverEnder returns a function that ends every driver strand in reed, stopping its run through runner.
func leftoverDriverEnder(reed *reedengine.Engine, runner *shuttleengine.Runner) func() error {
	remove := func(guid string) error {
		_, err := reed.RemoveStrand(guid, false, "it was a driver session that an earlier lym left")
		return err
	}
	return func() error {
		return endDriverStrands(reed.Directory, runner.StopStrand, remove)
	}
}

// endDriverStrands ends every strand of the driver role that directory lists, live or not.
// stop ends a strand's session and records its run as stopped, and it may leave a dead strand in place.
// remove takes such a strand out of reed.
func endDriverStrands(directory func() ([]reedengine.DirectoryRow, error), stop, remove func(guid string) error) error {
	for _, end := range []func(guid string) error{stop, remove} {
		rows, err := directory()
		if err != nil {
			return err
		}
		for _, row := range rows {
			if !loomengine.IsDriverStrand(row.Name) {
				continue
			}
			if err := end(row.GUID); err != nil {
				return err
			}
		}
	}
	return nil
}
