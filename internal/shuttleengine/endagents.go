// endagents.go clears a directory of the agents that write in it, before the directory is moved.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// ErrAgentLives marks a refusal to touch a directory that a running agent still writes in.
var ErrAgentLives = errors.New("an agent still writes there")

// EndAgentsUnder leaves no live agent of a run whose output files lie under dir, an absolute path.
// An agent whose run ended is stopped.
// One whose run is still under way is left alone, and the answer is then an ErrAgentLives.
// A run record that does not read is an error too, since where its agent writes is then unknown.
func (r *Runner) EndAgentsUnder(dir string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	runDirs, err := RunDirs(runDirRoot(r.cfg, r.anchorPath))
	if err != nil {
		return fmt.Errorf("shuttle: list the runs that write under %s: %w", dir, err)
	}
	var writers []attachCandidate
	for _, runDir := range runDirs {
		state, found, err := loadRunState(runDir)
		if err != nil {
			return fmt.Errorf("shuttle: read the run record in %s: %w; whether its agent writes under %s is unknown; way forward: end its strand if one is live, then remove %s and run the row again",
				runDir, err, dir, runDir)
		}
		if found && writesUnder(state, dir) {
			writers = append(writers, attachCandidate{runDir: runDir, state: state})
		}
	}
	if len(writers) == 0 {
		return nil
	}

	status, err := r.reed.Status()
	if err != nil {
		return fmt.Errorf("shuttle: reed status: %w — check \"lym reed status\"", err)
	}
	var ended []attachCandidate
	for _, writer := range writers {
		strand, tracked := strandStatusByGUID(status.Strands, writer.state.StrandGUID)
		if !tracked {
			continue
		}
		if writer.state.Outcome != runOutcomeRunning {
			ended = append(ended, writer)
			continue
		}
		if relaunching, _ := writer.state.relaunching(r.clock.Now(), relaunchBound(r.cfg)); strand.Live || relaunching {
			return fmt.Errorf("shuttle: %w: strand %s of run %s writes under %s; way forward: wait until it ends, or run \"lym reed remove %s\"",
				ErrAgentLives, writer.state.StrandGUID, writer.runDir, dir, writer.state.StrandGUID)
		}
	}
	return r.removeLiveStrands(ended, status.Strands)
}

// removeLiveStrands removes the strand of each ended run whose pane strands lists as live.
func (r *Runner) removeLiveStrands(ended []attachCandidate, strands []reedengine.StrandStatus) error {
	for _, run := range ended {
		if strand, _ := strandStatusByGUID(strands, run.state.StrandGUID); !strand.Live {
			continue
		}
		if err := r.stopRecorded(run.runDir, run.state.StrandGUID, false, "its run had ended, and the directory it wrote in is about to move"); err != nil {
			return fmt.Errorf("shuttle: stop the strand %s of the ended run %s: %w; way forward: run \"lym reed remove %s\"",
				run.state.StrandGUID, run.runDir, err, run.state.StrandGUID)
		}
	}
	return nil
}

// writesUnder reports whether the run state records has an output file under dir.
func writesUnder(state RunState, dir string) bool {
	prefix := filepath.Clean(dir) + string(os.PathSeparator)
	for _, file := range state.OutputFiles {
		if strings.HasPrefix(filepath.Clean(file), prefix) {
			return true
		}
	}
	return false
}
