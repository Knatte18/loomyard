// expand.go declares the "expand" subcommand: the detail query over a type glyph, listing the type and its members.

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

// candidatesNote returns the clause an ambiguous error adds: the kind, file and lines of every declaration in candidates.
// It is empty when candidates is.
func candidatesNote(candidates []quarry.Symbol) string {
	if len(candidates) == 0 {
		return ""
	}
	declarations := make([]string, len(candidates))
	for i, candidate := range candidates {
		declarations[i] = fmt.Sprintf("%s in %s:%d-%d", candidate.Kind, candidate.File, candidate.Start, candidate.End)
	}
	return fmt.Sprintf(" (declared as %s)", strings.Join(declarations, ", "))
}

// newExpandCmd returns the "expand" subcommand, reading the resolved repository root through root at call time.
func newExpandCmd(root func() string) *cobra.Command {
	return &cobra.Command{
		Use:         "expand <glyph>",
		Short:       "report a type glyph's own head plus every member whose owner chain begins with it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see a type with all its members without reading the files they are spread over.

It emits quarry's own JSON rendering unchanged when target is found.
A type declared in several parts, such as a partial C# class, has the status "multipart":
"parts" holds every part's head in place of "head", and "members" the members of them all.
A target that is not found, is ambiguous, is rejected by the glyph grammar,
or does not name a type fails the whole invocation with a JSON error envelope and
a non-zero exit.
The error for an ambiguous target names the file and lines of each declaration.

Example:
  lym quarry expand internal/planglyph#Repo`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			target, err := repositoryGlyph(root(), args[0])
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			answer, err := planglyph.Expand(root(), target)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			if answer.Status != quarry.StatusFound && answer.Status != quarry.StatusMultipart {
				msg := fmt.Sprintf("%s: %s%s%s", args[0], answer.Status, candidatesNote(answer.Candidates), unreadFilesNote(answer.Incomplete))
				clihelp.SetExit(cmd.Context(), output.Err(out, msg))
				return nil
			}

			data, err := quarry.RenderExpandJSON(answer)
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
