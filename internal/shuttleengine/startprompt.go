// startprompt.go keeps the prompt a run was started with in its run directory.
// Only the start writes that file, while a relaunch replaces the prompt file with its own one-line text.
// It also reads whether a run's deferred prompt line has started a turn, for a caller that does not wait on the run.

package shuttleengine

import (
	"fmt"
	"os"
	"path/filepath"
)

// startPromptFileName is the file in a run directory that holds the start prompt.
const startPromptFileName = "start-prompt.md"

// prepareStart prepares the launch of a new run in runDir and keeps spec's prompt there.
func (r *Runner) prepareStart(engine Engine, runDir string, spec Spec) (Launch, error) {
	launch, err := r.prepareLaunch(engine, runDir, spec)
	if err != nil {
		return Launch{}, err
	}
	if err := os.WriteFile(filepath.Join(runDir, startPromptFileName), []byte(spec.Prompt), 0o644); err != nil {
		return Launch{}, fmt.Errorf("shuttle: write the start prompt: %w", err)
	}
	return launch, nil
}

// PromptTaken reports whether the deferred prompt line of the run of strand guid has started a turn.
// A provider can drop a line the start read as submitted.
// A caller that does not wait on the run reads through PromptTaken whether the run took its task.
// A run whose prompt rode on its launch line, with no deferred line, reads as taken.
// So does a run on an engine that parses no session signals, since nothing then shows the line's turn.
// A guid no run record names, an events file that does not read and one that ends before the prompt's offset fail.
func (r *Runner) PromptTaken(guid string) (bool, error) {
	if r.toldErr != nil {
		return false, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return false, err
	}
	if state.PromptLine == "" {
		return true, nil
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return false, err
	}
	parser, parses := engine.(SessionSignalParser)
	if !parses {
		return true, nil
	}
	events, err := os.ReadFile(state.EventsPath)
	if err != nil {
		return false, fmt.Errorf("shuttle: read the events of strand %q for its prompt's turn: %w", guid, err)
	}
	if state.PromptOffset > int64(len(events)) {
		return false, fmt.Errorf("shuttle: the events of strand %q end before its prompt's offset %d", guid, state.PromptOffset)
	}
	return turnStartMatchedIn(parser, events[state.PromptOffset:], promptTurnMatch(state.PromptLine)), nil
}
