// outputpaths.go implements the `output-paths` loom verb: the output files of the caller's run, as absolute paths.
// It arms no run, so it answers in any worktree whose agents lym started.

package loomcli

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/spf13/cobra"
)

// runOutputPaths is one run's entry in the verb's envelope.
type runOutputPaths struct {
	Strand     string       `json:"strand"`
	PromptPath string       `json:"prompt_path"`
	Outputs    []outputPath `json:"outputs"`
}

// outputPath is one output file: its file name and its absolute path.
type outputPath struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// outputPathsCmd builds the `output-paths` subcommand.
// Its output is for reading right before a write, so no path has to survive a context cycle in an agent's own words.
func (c *loomCLI) outputPathsCmd() *cobra.Command {
	return &cobra.Command{
		Use:         shuttleengine.OutputPathsVerb,
		Short:       "print the output files of the caller's run as absolute paths, by name",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `output-paths prints the files the current row's agent writes, each by its file
name with its absolute path, read from lym's own record of the run. An agent
runs it right before it writes an output file, instead of remembering the path.

Run by an agent, it prints that agent's own run. Run by anyone else, it prints
every agent run of the row in progress. Each entry of "runs" names its
"strand", its "outputs" and, as "prompt_path", the file holding the prompt the
agent started with.

It runs from any directory of the worktree or of its records sibling, takes no
arguments and changes nothing. It refuses when the worktree has no such run, and
when a strand with no readable record of its own meets a record that does not
read, since that record may be its own.

Example:
  lym loom output-paths`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			cwd, err := lymcwd.CwdFrom(cmd.Context())
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			location, err := lymcwd.ResolveInside(cwd)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(location), "shuttle")
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: output-paths: "+err.Error()+
					"; way forward: read the path in the prompt the session was started with, or fix the shuttle config the message names and run lym loom output-paths again"))
				return nil
			}
			found, err := shuttleengine.ReadRunOutputs(cfg, location.AnchorPath(), c.strandName)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: output-paths: "+err.Error()+
					"; way forward: run lym loom output-paths again, and if it still fails read the path in the prompt the session was started with"))
				return nil
			}
			if len(found) == 0 {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: output-paths: no agent run is in progress in "+location.WorktreePath()+
					"; way forward: run it from a directory of the worktree whose run writes the file, or take the path from the prompt the session was started with"))
				return nil
			}

			runs := make([]runOutputPaths, 0, len(found))
			for _, run := range found {
				entry := runOutputPaths{Strand: run.StrandName, PromptPath: run.PromptPath, Outputs: []outputPath{}}
				for _, path := range run.OutputFiles {
					entry.Outputs = append(entry.Outputs, outputPath{Name: filepath.Base(path), Path: path})
				}
				runs = append(runs, entry)
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"runs": runs}))
			return nil
		},
	}
}
