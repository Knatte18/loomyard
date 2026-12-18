// specverb.go holds Command, the constructor of a verb that prints one deployed spec as markdown.
// It also holds HubOfCwd, the hub resolver such a verb takes.

package specverb

import (
	"context"
	"fmt"
	"io"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/spf13/cobra"
)

// HubOfCwd returns the hub that holds the cwd carried by ctx.
func HubOfCwd(ctx context.Context) (string, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return "", err
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return "", fmt.Errorf("%w; way forward: run it inside a worktree of the hub", err)
	}
	return location.HubPath, nil
}

// Command returns a verb named use that prints the hub's copy of the spec specName as markdown, not JSON.
// hubPath resolves the hub whose specs directory holds the copy from the command's context.
// Its error, a failed read and a failed write print as the JSON error envelope and exit nonzero.
// The verb takes no arguments and writes nothing.
func Command(use, short, long, specName string, hubPath func(ctx context.Context) (string, error)) *cobra.Command {
	return &cobra.Command{
		Use:         use,
		Short:       short,
		Long:        long,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Args:        cobra.NoArgs,
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, _ []string) int {
			hub, err := hubPath(ctx)
			if err != nil {
				return output.Err(out, err.Error())
			}
			text, err := stencilstore.Read(fabriclayout.SpecsDir(hub), specName)
			if err != nil {
				return output.Err(out, err.Error())
			}
			if _, err := out.Write(text); err != nil {
				return output.Err(out, err.Error())
			}
			return 0
		}),
	}
}
