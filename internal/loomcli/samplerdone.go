// samplerdone.go implements the `sampler-done` loom verb: the operator's flag that ends a sampler run's build.
// The verb only writes the done flag into the Sampler-Session row's record, at the row's current entry stamp.

package loomcli

import (
	"io"
	"strings"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/spf13/cobra"
)

// samplerDoneDeps carries the injected seams through which the sampler-done verb reads and writes.
type samplerDoneDeps struct {
	// row answers the name of the recipe's SamplerSession row, and false when the recipe has none.
	row func() (string, bool, error)
	// currentRow answers the status file's current producer, empty when the run has no status file.
	currentRow func() (string, error)
	// recordPath and recordLockPath are the Sampler-Session row's record and its lock.
	recordPath     string
	recordLockPath string
	// stamp answers the row's current entry stamp.
	stamp func() (int, error)
	// dirty answers the task worktree's uncommitted paths.
	dirty func() ([]string, error)
}

// samplerDoneVerb sets the done flag of the Sampler-Session row's record to the row's current entry stamp.
// It reports a JSON envelope naming that stamp, and it returns the exit code.
// A repeat call writes the same stamp again.
// The verb only writes the flag.
func samplerDoneVerb(out io.Writer, deps samplerDoneDeps) int {
	const verb, row = "sampler-done", loomshed.NameSamplerSession
	if code, refused := refuseAwayFrom(out, verb, verbRow{
		name:     row,
		without:  "there is no session to end; way forward: none is needed, since the run's build ends on its own rows",
		inRecipe: deps.row,
		current:  deps.currentRow,
	}); refused {
		return code
	}

	record, found, err := samplerengine.ReadRecord(deps.recordPath, deps.recordLockPath)
	if err != nil {
		return rowVerbFailure(out, verb, "read the sampler record", err)
	}
	if !found || record.StrandGUID == "" {
		return output.Err(out, "loom: sampler-done: the "+row+" row has recorded no session, so there is no build to end; way forward: wait until the "+row+" row has started its session, then run lym loom sampler-done again; when the row halted because its session could not start, fix what its halt reason names and run lym loom resume, or end the run with lym batten cancel <slug>")
	}

	dirty, err := deps.dirty()
	if err != nil {
		return rowVerbFailure(out, verb, "read the task worktree's uncommitted paths", err)
	}
	if len(dirty) > 0 {
		return output.Err(out, "loom: sampler-done: the task worktree has uncommitted paths: "+strings.Join(dirty, ", ")+"; way forward: commit the work, or discard what the operator does not keep, then run lym loom sampler-done again")
	}

	stamp, err := deps.stamp()
	if err != nil {
		return rowVerbFailure(out, verb, "read the row's entry stamp", err)
	}
	if err := samplerengine.UpdateRecord(deps.recordPath, deps.recordLockPath, func(stored *samplerengine.Record) { stored.DoneStamp = stamp }); err != nil {
		return rowVerbFailure(out, verb, "write the sampler record", err)
	}
	return output.Ok(out, map[string]any{
		"done":  true,
		"stamp": stamp,
		"note":  "the run ends " + row + " on a clean worktree and goes on to the Code-Review perch or Describe",
	})
}

// samplerDoneCmd builds the `sampler-done` subcommand.
func (c *loomCLI) samplerDoneCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "sampler-done",
		Short:       "end a sampler run's build, so the run goes on to its review and description",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `sampler-done sets the run's done flag in its Sampler-Session record. The
operator, or the sampler agent when the operator asks it to, runs it in the task
worktree once the work is committed. The Sampler-Session row then ends the
session and the run goes on through the Code-Review perch, when it is on, and
Describe. It takes no arguments, and is refused until the row has started its
session and while the run stands at another row or the worktree has uncommitted
paths.

Example:
  lym loom sampler-done`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			code := samplerDoneVerb(cmd.OutOrStdout(), samplerDoneDeps{
				row:            func() (string, bool, error) { return loomrecipe.EngineRow(c.recipe, samplerSessionEngine) },
				currentRow:     func() (string, error) { return currentRunRow(c.location) },
				recordPath:     shedrun.SamplerRecord(c.location, shedrun.SelfRunID),
				recordLockPath: shedrun.SamplerRecordLock(c.location, shedrun.SelfRunID),
				stamp:          samplerStamp(c.location, shedrun.SelfRunID, c.recipe, loomshed.NameSamplerSession),
				dirty:          func() ([]string, error) { return verifytree.DirtyPaths(c.location.WorktreePath()) },
			})
			clihelp.SetExit(cmd.Context(), code)
			return nil
		},
	}
}
