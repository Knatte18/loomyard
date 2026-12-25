// changed.go declares the changed subcommand, which lists the stencils that changed since a run started.

package stencilcli

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// changedStencil is one row of the changed listing.
type changedStencil struct {
	Name   string `json:"name"`
	ByHand bool   `json:"by_hand"`
}

// newChangedCmd builds the changed subcommand.
// loc returns the *lymcwd.Location the subcommand runs in.
func newChangedCmd(loc func() *lymcwd.Location) *cobra.Command {
	return &cobra.Command{
		Use:         "changed <slug>",
		Short:       "list the stencils whose board copies changed since a task's run started",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `changed lists each stencil whose board copy changed or went missing since the
run of the named task worktree started. "by_hand" is false for a copy lym wrote
itself, as after an update or when it seeds a removed copy again, and true for
one that was edited away from the shipped default or is still missing.

Example:
  lym stencil changed <slug>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runChanged(cmd.OutOrStdout(), loc(), args[0]))
			return nil
		},
	}
}

// runChanged prints the stencils changed since the run of slug's worktree started, and returns the exit code.
func runChanged(out io.Writer, l *lymcwd.Location, slug string) int {
	root := fabricengine.WorktreePath(l, slug)
	if _, err := os.Stat(root); err != nil {
		return output.Err(out, fmt.Sprintf("stencil: no worktree for %q: %v; way forward: pass the slug of a task whose worktree is on this machine", slug, err))
	}
	target, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		return output.Err(out, err.Error())
	}
	pins, found, err := shedrun.ReadStencilPins(target, shedrun.SelfRunID)
	if err != nil {
		return output.Err(out, err.Error())
	}
	if !found {
		return output.Err(out, fmt.Sprintf("stencil: the run of %q recorded no stencils at its start; way forward: compare one stencil with \"lym stencil diff <name>\"", slug))
	}
	changes, err := stencilstore.ChangedPins(fabriclayout.StencilsDir(l.HubPath), pins.Stencils)
	if err != nil {
		return output.Err(out, err.Error())
	}
	rows := make([]changedStencil, 0, len(changes))
	for _, change := range changes {
		rows = append(rows, changedStencil{Name: change.Name, ByHand: change.ByHand})
	}
	return output.Ok(out, map[string]any{"slug": slug, "changed": rows})
}
