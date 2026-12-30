// undo.go implements the `undo` loom verb: it puts tracked files of the caller's worktree back as HEAD holds them.

package loomcli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/spf13/cobra"
)

// undoCmd builds the `undo` subcommand.
func (c *loomCLI) undoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   verifytree.UndoVerb + " <file>...",
		Short: "put tracked files of this worktree back as the last commit holds them",
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceRole,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		Long: `Can be used to throw away the uncommitted changes of a file, or to bring back a tracked file that was deleted.

It writes each file as HEAD holds it. Every uncommitted change of those files
is lost, staged ones included, and no other file changes. The index stays as it
is, so follow it with "git add -- <file>", or a change staged earlier is still
committed.

A relative path is read from the directory the command runs in. It refuses a
path outside this worktree, a directory, a submodule and a file HEAD does not
hold, and then writes none of the files. "restored" lists the files by their
path from the worktree root.

It runs from the worktree's anchored directory or any directory below it.

Example:
  lym loom undo internal/tide/table.go
  git add -- internal/tide/table.go`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			restored, err := undoFiles(cmd, args)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: undo: "+err.Error()))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"restored": restored}))
			return nil
		},
	}
}

// undoFiles puts the files that args name back and returns their printable paths from the worktree root.
func undoFiles(cmd *cobra.Command, args []string) ([]string, error) {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return nil, err
	}
	location, err := lymcwd.ResolveWithin(cwd)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(args))
	restored := make([]string, len(args))
	for i, arg := range args {
		if paths[i], err = loomcore.UndoPath(location.WorktreePath(), cwd, arg); err != nil {
			return nil, err
		}
		restored[i] = printablePath(paths[i])
	}
	err = fabricengine.RestoreHeadFiles(location, paths)
	var refused *gitrepo.HeadFileError
	if errors.As(err, &refused) {
		return nil, loomcore.UndoRefusal(refused.Path, undoObstacle(refused.Obstacle))
	}
	if err != nil {
		return nil, fmt.Errorf("%w; way forward: fix what the message names, then run the command again", err)
	}
	return restored, nil
}

// undoObstacle returns the undo's own name for obstacle.
func undoObstacle(obstacle gitrepo.HeadFileObstacle) loomcore.UndoObstacle {
	switch obstacle {
	case gitrepo.HeadFileDirectory:
		return loomcore.UndoDirectory
	case gitrepo.HeadFileSubmodule:
		return loomcore.UndoSubmodule
	case gitrepo.HeadFileBehindLink:
		return loomcore.UndoBehindLink
	}
	return loomcore.UndoAbsent
}
