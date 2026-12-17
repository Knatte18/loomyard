// runoutputs.go reads the output files of the runs in a worktree from their records.
// It reads files only, so any process may call it, and it writes nothing.

package shuttleengine

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// OutputPathsVerb is the name of the `lym loom` verb that prints the output files of the caller's run.
const OutputPathsVerb = "output-paths"

// RunOutputs names the files one run's agent is instructed to write.
type RunOutputs struct {
	// StrandName is the run's strand name, the strand guid for a record that predates the name.
	StrandName string
	// PromptPath is the absolute path of the prompt the run's agent was started with.
	PromptPath string
	// OutputFiles holds the run's output files as absolute paths, in the order the run declares them.
	OutputFiles []string
}

// ReadRunOutputs returns the output files of the run that strandName names, under the run-directory root of anchorPath.
// The newest record of that strand answers, whatever its outcome, since its agent may still write.
// When no record names the strand, it returns every running run of the newest shed step, ordered by strand name.
// So a caller outside every run still reads the outputs of the row in progress.
// A run that no shed step started is returned to its own strand alone.
// A directory that is not a run directory and a run with no record are skipped.
// An undecodable record is logged once per episode and skipped.
// It may be the caller's own, so a named strand that no readable record names then gets an error, not other runs' files.
// It returns no outputs and no error for an absent root, and when neither rule finds a run and no such error applies.
func ReadRunOutputs(cfg Config, anchorPath, strandName string) ([]RunOutputs, error) {
	root := runDirRoot(cfg, anchorPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read run dir root: %w", err)
	}

	var own, newestTied *RunState
	var tied []RunState
	var unreadable error
	for _, entry := range entries {
		if !entry.IsDir() || isManifestsDir(entry) {
			continue
		}
		runDir := filepath.Join(root, entry.Name())
		rs, found, err := loadRunState(runDir)
		if err != nil {
			unreadableFiles.Fail(runDir, "shuttle: skipping an unreadable run record", "runDir", runDir, "cause", err)
			unreadable = cmp.Or(unreadable, fmt.Errorf("read run record in %s: %w", runDir, err))
			continue
		}
		unreadableFiles.Recover(runDir, "shuttle: run record readable again", "runDir", runDir)
		if !found {
			continue
		}
		// Every record's CreatedAt is RFC 3339 in UTC, so the text orders as the times do.
		if strandName != "" && rs.StrandName == strandName && (own == nil || rs.CreatedAt > own.CreatedAt) {
			own = &rs
		}
		if rs.Outcome == runOutcomeRunning && rs.Step != nil {
			tied = append(tied, rs)
			if newestTied == nil || rs.CreatedAt > newestTied.CreatedAt {
				newestTied = &rs
			}
		}
	}

	if own != nil {
		return []RunOutputs{runOutputsOf(*own)}, nil
	}
	if strandName != "" && unreadable != nil {
		return nil, unreadable
	}
	var outputs []RunOutputs
	for _, rs := range tied {
		if *rs.Step == *newestTied.Step {
			outputs = append(outputs, runOutputsOf(rs))
		}
	}
	slices.SortFunc(outputs, func(a, b RunOutputs) int { return cmp.Compare(a.StrandName, b.StrandName) })
	return outputs, nil
}

// runOutputsOf returns the output files rs records.
// The prompt path is the run directory's start prompt, or the record's prompt file for a run that kept none.
func runOutputsOf(rs RunState) RunOutputs {
	promptPath := rs.PromptPath
	startPromptPath := filepath.Join(filepath.Dir(rs.PromptPath), startPromptFileName)
	if _, err := os.Stat(startPromptPath); err == nil {
		promptPath = startPromptPath
	}
	return RunOutputs{
		StrandName:  cmp.Or(rs.StrandName, rs.StrandGUID),
		PromptPath:  promptPath,
		OutputFiles: rs.OutputFiles,
	}
}
