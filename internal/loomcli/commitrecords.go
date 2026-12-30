// commitrecords.go implements the `commit-records` loom verb: it commits the run's records and starts the pair's pusher.
// It also holds the park of a driver, which commits the same records:
// no transition commit can capture a stop report written after the run's last step.

package loomcli

import (
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// commitRecordsMessage is the commit subject the verb lands under.
const commitRecordsMessage = "loom: commit run records"

// commitRecordsVerb commits the run's records over d and starts the pair's pusher, which pushes them.
// It reports a JSON envelope and returns the exit code.
// A mid-merge sibling is a success with committed false and a skipped reason, and starts no pusher.
// When the records are committed or already clean, the envelope is ok:
// its committed field says whether the commit made one, and pusher_started whether a pusher started.
// A clean tree is not an error: it adds no commit, and the pusher still starts.
func commitRecordsVerb(out io.Writer, d commitStatusDeps) int {
	active, err := d.MergeActive()
	if err != nil {
		return output.Err(out, "loom: commit-records: probe merge state: "+err.Error()+"; way forward: transient, re-run lym loom commit-records")
	}
	if active {
		return output.Ok(out, map[string]any{
			"committed": false,
			"skipped":   "the task's run records sibling is mid-merge; conclude the merge and run commit-records again",
		})
	}
	committed, err := d.Commit(commitRecordsMessage)
	if err != nil {
		return output.Err(out, "loom: commit-records: commit failed: "+err.Error()+"; way forward: transient, re-run lym loom commit-records")
	}
	return output.Ok(out, map[string]any{"committed": committed, "pusher_started": d.StartPush()})
}

// writeParkMarker writes the driver park marker at markerPath, holding reportPath, creating its directory.
// A concurrent reader never sees the marker without the whole path.
func writeParkMarker(markerPath, reportPath string) error {
	if err := os.MkdirAll(filepath.Dir(markerPath), 0o755); err != nil {
		return err
	}
	return fsx.AtomicWriteInExistingDir(markerPath, []byte(reportPath), 0o644)
}

// commitAndPark commits the run's records over d, then writes the park marker at markerPath holding reportPath.
// The marker is written whatever the commit's outcome, because the driver parks either way.
// It returns the exit code and prints the envelope to out.
func commitAndPark(out io.Writer, d commitStatusDeps, markerPath, reportPath string) int {
	code := commitRecordsVerb(out, d)
	if err := writeParkMarker(markerPath, reportPath); err != nil {
		code = output.Err(out, "loom: write park marker "+markerPath+": "+err.Error()+"; way forward: fix the file or directory the message names, then run \""+retryResume+"\"")
	}
	return code
}

// commitRecordsCmd builds the `commit-records` subcommand.
func (c *loomCLI) commitRecordsCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "commit-records",
		Short:       "commit the run's records and start the pair's pusher: status, reviews, friction notes and drive reports",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to save a run's uncommitted records, such as before resuming a batten run whose teardown refused them.
Run it in a task worktree. It commits the run's records and starts the pair's pusher,
which pushes them to origin. The records are the status file, the review round record,
the friction notes under _lym/loom/friction/ and the drive reports under _lym/shed/<slug>/drive-reports/.
A tree with nothing to commit succeeds without adding a commit.
The envelope's pusher_started tells whether a pusher started.

Example:
  lym loom commit-records`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clihelp.SetExit(cmd.Context(), commitRecordsVerb(cmd.OutOrStdout(), loomCommitStatusDeps(c.location, c.runID)))
			return nil
		},
	}
}
