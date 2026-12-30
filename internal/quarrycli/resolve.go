// resolve.go declares the "resolve" subcommand: the check that a copied spelling names something real.

package quarrycli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/quarry/quarry"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/planglyph"
)

// unreadFilesNote returns the clause a not_found error adds when files could not be read whole and may declare the name.
// It is empty when files is.
func unreadFilesNote(files []string) string {
	if len(files) == 0 {
		return ""
	}
	return fmt.Sprintf(" (quarry could not read %s whole, so it may be declared there)", strings.Join(files, ", "))
}

// newResolveCmd returns the "resolve" subcommand, reading the resolved repository root through root at call time.
func newResolveCmd(root func() string) *cobra.Command {
	return &cobra.Command{
		Use:         "resolve <glyph>...",
		Short:       "check whether one or more copied glyph spellings name something real",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to check that a glyph names something real before relying on it.

It answers each glyph separately, in argument order, with quarry's own JSON
rendering, unchanged.
A glyph that is not found, ambiguous, or rejected by the grammar gets its own answer
(carrying "status", or "error" and "reason" for a grammar rejection) and makes the exit non-zero,
but every answer is still printed.
A "not_found" answer with "incomplete" is no proof that the name is free:
it lists files that could not be read whole and may declare it.
The {"ok":false,...} envelope appears only when quarry could not answer at all,
or a glyph holds an absolute path outside the worktree.

Example:
  lym quarry resolve internal/planglyph#Validate internal/planglyph#Repo`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			targets, err := repositoryGlyphs(root(), args)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			results, err := planglyph.Resolve(root(), targets)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			rendered := make([][]byte, 0, len(results))
			negative := false
			for _, r := range results {
				data, err := quarry.RenderResolveJSON(r)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
				rendered = append(rendered, data)
				if r.Rejected() || (r.Status != quarry.StatusFound && r.Status != quarry.StatusMultipart) {
					negative = true
				}
			}

			for _, data := range rendered {
				if _, err := out.Write(data); err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
			}
			if negative {
				clihelp.SetExit(cmd.Context(), 1)
			}
			return nil
		},
	}
}
