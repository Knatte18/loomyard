// startprompt.go keeps the prompt a run was started with in its run directory.
// Only the start writes that file, while a relaunch replaces the prompt file with its own one-line text.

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
