// fmtverb.go implements the `fmt` loom verb and the registry of the formatter behind each formatter kind.
// The verb rewrites named source files in place to their language's canonical formatting.
// It gives an agent a way to fix a file's formatting that needs no formatter binary.

package loomcli

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// formatters maps each formatter kind to the in-process code that formats a source file's bytes.
// A kind that ships no formatter maps to nil.
var formatters = map[langtable.FormatterKind]func(source []byte) ([]byte, error){
	langtable.FormatterNone:     nil,
	langtable.FormatterGoFormat: format.Source,
}

// formatRewrite is one named file that passed every check, with its formatted form.
type formatRewrite struct {
	// resolved is the file's path with symlinks resolved, the path a write goes to.
	resolved string
	// named is the path as the caller wrote it.
	named string
	// formatted is the file's formatted form.
	formatted []byte
	// changed is whether formatted differs from the file's bytes.
	changed bool
}

// planFormat checks and formats every path before the caller writes any.
// A relative path resolves against cwd.
// A path passes when its symlink-resolved form lies strictly inside the symlink-resolved root.
// Its extension must also be a source extension of a row of languages whose formatter kind ships a formatter,
// and the file must read and parse.
// A passing path yields a formatRewrite.
// Every other path yields one refused entry, `<path as named>: <reason>`;
// an extension no row holds and a row that ships no formatter are named in the reason.
func planFormat(languages langtable.Table, root, cwd string, paths []string) (rewrites []formatRewrite, refused []string) {
	resolvedRoot, rootErr := filepath.EvalSymlinks(root)
	for _, named := range paths {
		if rootErr != nil {
			refused = append(refused, fmt.Sprintf("%s: resolve worktree root: %v", named, rootErr))
			continue
		}
		joined := named
		if !filepath.IsAbs(joined) {
			joined = filepath.Join(cwd, joined)
		}
		resolved, err := filepath.EvalSymlinks(joined)
		if errors.Is(err, fs.ErrNotExist) {
			refused = append(refused, named+": no such file")
			continue
		}
		if err != nil {
			refused = append(refused, fmt.Sprintf("%s: %v", named, err))
			continue
		}
		if !strictlyInside(resolvedRoot, resolved) {
			refused = append(refused, named+": outside this worktree")
			continue
		}
		extension := filepath.Ext(resolved)
		if extension == "" {
			refused = append(refused, fmt.Sprintf("%s: has no extension, so no language row holds it and lym ships no formatter for it", named))
			continue
		}
		row, ok := languages.RowOfSourceExtension(extension)
		if !ok {
			refused = append(refused, fmt.Sprintf("%s: no language row holds the extension %q, so lym ships no formatter for it", named, extension))
			continue
		}
		formatSource := formatters[row.Plan.Formatter]
		if formatSource == nil {
			refused = append(refused, fmt.Sprintf("%s: lym ships no formatter for the %s language", named, row.Name))
			continue
		}
		source, err := os.ReadFile(resolved)
		if err != nil {
			refused = append(refused, fmt.Sprintf("%s: %v", named, err))
			continue
		}
		formatted, err := formatSource(source)
		if err != nil {
			refused = append(refused, fmt.Sprintf("%s: does not parse: %v", named, err))
			continue
		}
		rewrites = append(rewrites, formatRewrite{
			resolved:  resolved,
			named:     named,
			formatted: formatted,
			changed:   !bytes.Equal(formatted, source),
		})
	}
	return rewrites, refused
}

// strictlyInside reports whether path lies below root, never equal to it.
func strictlyInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// fmtCmd builds the `fmt` subcommand.
// It rewrites only source files the caller names inside its own worktree, and only to their formatter's form.
// It refuses a file of a language lym ships no formatter for.
// It runs no binary.
func (c *loomCLI) fmtCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "fmt <file>...",
		Short:       "rewrite named source files in place to their language's canonical formatting",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `fmt rewrites each named source file in place to its language's canonical
formatting, in-process, with no formatter binary. The file's extension picks
its language row, and the row's formatter kind picks the formatter: lym ships
one for Go, its go/format form. It is the sanctioned way to fix the formatting
internal/testkit/gofmt_test.go fails. It runs from the worktree's anchored
directory, any directory below it, or anywhere in the worktree's records
sibling, and from each it formats files of the same worktree. A relative path
resolves against the current directory. Every file is checked and formatted
before any is written: one path that does not exist, lies outside the
worktree, is of a language lym ships no formatter for or does not parse
refuses the whole call and writes nothing, and the refusal names the worktree.
The envelope's "changed" lists the files it rewrote; a file already formatted
is left untouched and unreported.

Example:
  lym loom fmt internal/x/y.go
  lym loom fmt a.go b.go`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			if len(args) == 0 {
				clihelp.SetExit(cmd.Context(), output.Err(out, `loom fmt: name at least one source file; way forward: run "lym loom fmt <file>..." with the files to format`))
				return nil
			}

			rewrites, refused := planFormat(langtable.Shipped(), c.env.WorktreeRoot, c.cwd, args)
			if len(refused) > 0 {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, fmt.Sprintf(`loom fmt: refused a named file; way forward: name only files inside the worktree %s, of a language lym ships a formatter for, that parse, then re-run "lym loom fmt"`, c.env.WorktreeRoot), map[string]any{
					"refused": refused,
				}))
				return nil
			}

			changed := []string{}
			for _, rewrite := range rewrites {
				if !rewrite.changed {
					continue
				}
				if err := os.WriteFile(rewrite.resolved, rewrite.formatted, 0o644); err != nil {
					clihelp.SetExit(cmd.Context(), output.ErrFields(out, `loom fmt: write failed; way forward: re-run "lym loom fmt" with the same files once the write error is fixed; a formatted file is left untouched`, map[string]any{
						"written": changed,
						"failed":  fmt.Sprintf("%s: %v", rewrite.named, err),
					}))
					return nil
				}
				changed = append(changed, rewrite.named)
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"changed": changed,
			}))
			return nil
		},
	}
}
