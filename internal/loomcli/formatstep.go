// formatstep.go builds the format step a run's verify gates and build rows run, behind the hub's `gate.format` key.

package loomcli

import (
	"context"
	"errors"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/sourceformat"
)

// formatStepOf returns the format step over the files the task branch changed since base.
// The step answers one note per language or file it left unformatted.
// It also answers one per file a formatter changed without being asked that stays changed.
// It formats with every row of the shipped table, inside the tenter the worktree's code runs inside.
// It records the formatted trees in the gate directory the worktree's green record lives in.
// It formats nothing while the hub's `gate.format` is false.
func formatStepOf(location *lymcwd.Location) func(base string) ([]string, error) {
	step := sourceformat.Step{
		Root:      location.WorktreePath(),
		GateDir:   gateslot.WaitDir(location.AnchorPath()),
		Languages: langtable.Shipped(),
		Confine:   hubgeom.CodeRunConfiner(location),
	}
	return switchedByGateFormat(fabricengine.ConfigDirs(location), func(base string) ([]string, error) {
		report, err := step.Run(context.Background(), base)
		return report.Notes, err
	})
}

// switchedByGateFormat returns format behind the `gate.format` key of the gate config over dirs.
// It loads the config at each call, so a key change reaches a running row's next arrival.
// While the key is false the step formats nothing and answers no note.
// A hub with no gate config formats, since the key is on by default;
// any other refusal of the load is returned, and nothing is formatted.
func switchedByGateFormat(dirs configengine.Dirs, format func(base string) ([]string, error)) func(base string) ([]string, error) {
	return func(base string) ([]string, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		switch {
		case errors.Is(err, gateslot.ErrConfigAbsent):
		case err != nil:
			return nil, err
		case !cfg.Format:
			return nil, nil
		}
		return format(base)
	}
}
