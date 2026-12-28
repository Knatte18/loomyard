// glyphs.go declares the "glyphs" subcommand: the flat index of glyph spellings.

package quarrycli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/quarry/quarry"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/planglyph"
)

// newGlyphsCmd returns the "glyphs" subcommand, reading the resolved repository root through root at call time.
func newGlyphsCmd(root func() string) *cobra.Command {
	var text bool
	cmd := &cobra.Command{
		Use:         "glyphs <dir>",
		Short:       "list every glyph under a repository-relative directory, flat and depth-first",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to get the exact glyph spellings of a directory's symbols instead of composing them.

dir is a repository-relative directory, with "" and "." both the root. It emits
quarry's own JSON rendering unchanged, under its frozen preset (depth all,
symbols on). A plan's targets copy these spellings verbatim.

With --text it emits quarry's own text view instead, one line per symbol ("<file>:<start>-<end> <kind> <id>", followed by "[incomplete] <path>" lines when present).
Use it before any line filter such as grep: a line carries one whole symbol,
so the filter drops symbols rather than single JSON fields.
The glyph to copy from a line is its last field, the id.

Examples:
  lym quarry glyphs internal/planglyph
  lym quarry glyphs --text internal/planglyph | grep -v _test.go`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			target, err := repositoryPath(root(), args[0])
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			answer, err := planglyph.Glyphs(root(), target)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			var data []byte
			if text {
				data = []byte(quarry.RenderGlyphsText(answer))
			} else {
				data, err = quarry.RenderGlyphsJSON(answer)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
			}
			if _, err := out.Write(data); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&text, "text", false, "emit quarry's one-line-per-symbol text view instead of JSON")
	return cmd
}
