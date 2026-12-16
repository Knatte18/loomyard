// formatstep.go builds the format step a run's code-writing rows run.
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
// It works with every row of the shipped table, and its programs run inside the tenter the worktree's code runs inside.
// It records the trees it makes in the gate directory the worktree's green record lives in.
// A gate's pass therefore carries over to them.
// It removes unused imports only while the hub's `gate.unused_imports.remove` is true,
// and it formats nothing while the hub's `gate.format` is false.
func formatStepOf(location *lymcwd.Location) func(ctx context.Context, base string) ([]string, error) {
	gateDir := gateslot.WaitDir(location.AnchorPath())
	formatting := sourceformat.Step{
		Root:      location.WorktreePath(),
		GateDir:   gateDir,
		Languages: langtable.Shipped(),
		Confine:   hubgeom.CodeRunConfiner(location),
	}
	format := func(ctx context.Context, base string) ([]string, error) {
		report, err := formatting.Run(ctx, base)
		return report.Notes, err
	}
	removeImports := func(ctx context.Context, cfg gateslot.Config, base string) ([]string, error) {
		removal := unusedimports.Step{
			Root:      location.WorktreePath(),
			GateDir:   gateDir,
			Languages: langtable.Shipped(),
			Confine:   hubgeom.CodeRunConfiner(location),
			Leave:     cfg.UnusedImports.Leaves,
		}
		if cfg.Build.Command != "" {
			removal.Build = func(ctx context.Context, out io.Writer) error {
				return gatecli.BuildWorktree(ctx, location, cfg, importBuildSite, out)
			}
		}
		return removal.Run(ctx, base)
	}
	return switchedByGateConfig(fabricengine.ConfigDirs(location), removeImports, format)
}

// switchedByGateConfig returns the step that runs removeImports and then format, each behind its key of the gate config.
// The removal comes first, so the formatter sees the files as they land.
// The config over dirs is loaded at each call, so a key change reaches a running row's next run of the step.
// While a key is false its part does nothing and answers no note.
// A hub with no gate config formats and removes no import, as the keys' defaults say;
// any other refusal of the load is returned, and nothing runs.
// A failed removal is returned beside what the formatting answers, which runs all the same.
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
