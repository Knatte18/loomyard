// toc.go declares the "toc" subcommand: the structure query over a repository-relative path.

package quarrycli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/quarry/quarry"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/planglyph"
)

// newTOCCmd returns the "toc" subcommand, reading the resolved repository root through root at call time.
func newTOCCmd(root func() string) *cobra.Command {
	return &cobra.Command{
		Use:         "toc <path>",
		Short:       "report the table-of-contents structure under a repository-relative path",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `toc answers a table-of-contents query for path -- a repository-relative directory or
file path, with "" and "." both meaning the repository root -- and emits quarry's
own JSON rendering unchanged.

Example:
  lym quarry toc internal/planglyph`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			target, err := repositoryPath(root(), args[0])
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			answer, err := planglyph.TOC(root(), target)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			data, err := quarry.RenderJSON(answer)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			if _, err := out.Write(data); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
			}
			return nil
		},
	}
}
