// entries_lostchecks.go implements lostChecksEntry, the Constructor for the "LostChecks" registry row:
// the row that halts a run whose change removes a test or adds a skip with no word of why.

package shedrecipe

import (
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// lostChecksEntry is the Constructor for the "LostChecks" registry row.
// It takes no Config key and returns the LostChecks producer over Env.LostChecks, which must be non-nil.
func lostChecksEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	if err := requireSeam("LostChecks", "LostChecks", env.LostChecks); err != nil {
		return nil, err
	}
	return loomshed.NewLostChecks(row.Name, env.LostChecks, driftengine.LoosenedCheckTrailerKey), nil
}
