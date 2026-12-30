// cli.go builds the cobra command tree for the quarry module: toc, glyphs, resolve, expand, move, reencode and probe.
// A bare "lym quarry" listing and the probe need no git repository.
//
// quarrycli is a named deviation from the package-naming rule in the package doc of internal/clihelp:
// its kernel is internal/planglyph, not quarryengine.

package quarrycli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/lymnet/lymrelease"
)

// Command returns the cobra command tree for the quarry module.
func Command() *cobra.Command {
	var root, scratchLink string
	// location stays nil outside a hub.
	var location *lymcwd.Location

	cmd := &cobra.Command{
		Use:   lymrelease.ProbeGroup,
		Short: "query the repository's glyph alphabet -- the planner's only source of glyph spellings",
		Long: `quarry answers four read-only repository queries against the current worktree's own
glyph alphabet: glyphs, resolve, toc and expand. Every answer is quarry's own
rendering, emitted verbatim -- these verbs never re-shape, filter, or re-key an
answer, and none of them takes a repository-path flag, so a copied spelling is
always from the tree the plan validator resolves against.

Paths, alone or in a glyph, are repository-relative. An absolute path inside the
worktree is taken too, and read as the relative one.

move is no query: it moves a declaration or a span of lines to another file, or
within one, byte for byte, so a block is never retyped to move it.

reencode is no query: it converts a file to UTF-8 from the encoding you name, so
a file the edit tools refuse for its encoding is never retyped.

The internal verb probe is no query: it checks the binary and answers with a JSON
envelope.

Examples:
  lym quarry glyphs internal/planglyph
  lym quarry resolve internal/planglyph#Validate
  lym quarry toc internal/planglyph
  lym quarry expand internal/planglyph#Repo
  lym quarry move internal/planglyph#Validate internal/planglyph/validate.go
  lym quarry reencode docs/history.md --from windows-1252`,
		RunE: clihelp.GroupRunE,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Name() == lymrelease.ProbeGroup || cmd.Name() == lymrelease.ProbeVerb {
				return nil
			}

			ctx := cmd.Context()

			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				output.Err(cmd.OutOrStdout(), fmt.Sprintf("failed to get working directory: %v", err))
				clihelp.Abort(ctx, 1)
				return nil
			}

			loc, mode, err := preflight.ResolveMode(cwd)
			if err != nil {
				output.Err(cmd.OutOrStdout(), err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}

			// loc is nil in standalone mode, so it is read only on the hub branch.
			anchor := cwd
			if mode == preflight.ModeHub {
				location = loc
				root = loc.WorktreePath()
				anchor = loc.AnchorPath()
			} else {
				root = cwd
			}
			scratchLink = fabricengine.ScratchLinkPath(anchor)
			return nil
		},
	}

	rootFn := func() string { return root }
	scratchLinkFn := func() string { return scratchLink }
	locationFn := func() *lymcwd.Location { return location }

	cmd.AddCommand(newTOCCmd(rootFn), newGlyphsCmd(rootFn), newResolveCmd(rootFn), newExpandCmd(rootFn),
		newMoveCmd(rootFn, scratchLinkFn, locationFn), newReencodeCmd(rootFn, scratchLinkFn, locationFn), newProbeCmd())
	return cmd
}
