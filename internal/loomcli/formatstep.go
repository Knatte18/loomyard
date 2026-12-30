// formatstep.go builds the format step for a run's code-writing rows.
// The step removes unused imports, then formats, each behind its own key of the hub's gate config.

package loomcli

import (
	"context"
	"errors"
	"io"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/unusedimports"
)

// importBuildSite labels the build that checks a removal of unused imports, in the log and the gate slot it holds.
const importBuildSite = "unused imports build"

// formatStepOf returns the format step over the files the task branch changed since base.
// The step answers one note per thing it left undone, such as a language or file left unformatted.
// It works with every shipped language.
// A gate's pass carries over to each tree the step makes without changing a string literal.
// It removes unused imports only while the hub's `gate.unused_imports.remove` is true,
// and it formats nothing while the hub's `gate.format` is false.
// Its programs run in the worktree's gate tent while the hub's `tent.gates` is true.
func formatStepOf(location *lymcwd.Location) func(ctx context.Context, base string) ([]string, error) {
	gateDir := gateslot.WaitDir(location.AnchorPath())
	format := func(ctx context.Context, base string) ([]string, error) {
		tent, err := hubgeom.GateTent(location)
		if err != nil {
			return nil, err
		}
		report, err := sourceformat.Step{
			Root:      location.WorktreePath(),
			GateDir:   gateDir,
			Languages: langtable.Shipped(),
			Tent:      tent,
		}.Run(ctx, base)
		return report.Notes, err
	}
	removeImports := func(ctx context.Context, cfg gateslot.Config, base string) ([]string, error) {
		tent, err := hubgeom.GateTent(location)
		if err != nil {
			return nil, err
		}
		// Two steps of one command are told apart by dir, so each takes its default dir before they are compared.
		cfg = cfg.WithDefaultDir(location.AnchorRel)
		return unusedimports.Step{
			Root:      location.WorktreePath(),
			GateDir:   gateDir,
			Languages: langtable.Shipped(),
			Tent:      tent,
			Leave:     cfg.UnusedImports.Leaves,
			Builds:    cfg.LanguageBuilds,
			Build: func(ctx context.Context, step gateslot.BuildStep, out io.Writer) error {
				return gatecli.BuildWorktree(ctx, location, cfg, step, importBuildSite, out)
			},
		}.Run(ctx, base)
	}
	return switchedByGateConfig(fabricengine.ConfigDirs(location), removeImports, format)
}

// switchedByGateConfig returns the step that runs removeImports and then format, each behind its key of the gate config.
// The removal comes first, so the formatter sees the files as they land.
// A change of a key in the config over dirs reaches a running row's next run of the step.
// While a key is false its part does nothing and answers no note.
// A hub with no gate config formats and removes no import, as the keys' defaults say.
// A failed removal does not stop the formatting.
func switchedByGateConfig(dirs configengine.Dirs, removeImports func(ctx context.Context, cfg gateslot.Config, base string) ([]string, error), format func(ctx context.Context, base string) ([]string, error)) func(ctx context.Context, base string) ([]string, error) {
	return func(ctx context.Context, base string) ([]string, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		absent := errors.Is(err, gateslot.ErrConfigAbsent)
		if err != nil && !absent {
			return nil, err
		}
		var notes []string
		var removeErr, formatErr error
		if !absent && cfg.UnusedImports.Remove {
			notes, removeErr = removeImports(ctx, cfg, base)
		}
		if absent || cfg.Format {
			var formatNotes []string
			formatNotes, formatErr = format(ctx, base)
			notes = append(notes, formatNotes...)
		}
		return notes, errors.Join(removeErr, formatErr)
	}
}
