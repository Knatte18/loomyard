// entries_nochangecheck.go implements noChangeCheckEntry, the Constructor for the "NoChangeCheck" registry row:
// the row that halts a run whose task branch changes a repository path.

package shedrecipe

import (
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// noChangeCheckEntry is the Constructor for the "NoChangeCheck" registry row.
// It takes no Config key and returns the NoChangeCheck producer over Env.TaskChangedPaths, which must be non-nil.
func noChangeCheckEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	if err := requireSeam("NoChangeCheck", "TaskChangedPaths", env.TaskChangedPaths); err != nil {
		return nil, err
	}
	return loomshed.NewNoChangeCheck(row.Name, env.TaskChangedPaths), nil
}
