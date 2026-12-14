// rundir.go owns the broker run directory and its files.
// The files are the runner's request, the prompt, the recorded strand and the recorded result.

package strandbroker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
)

// RunnerVerb is the hidden verb the broker spawns to run one brokered start or relaunch.
const RunnerVerb = "broker-run"

const (
	requestFileName = "request.json"
	promptFileName  = "prompt.txt"
	resultFileName  = "result.json"
	strandFileName  = "strand.json"
	lockSuffix      = ".lock"
)

// The gate verdicts a brokered run's result records in RunResult.GateVerdict.
const (
	GateVerdictPass = "pass"
	GateVerdictFail = "fail"
)

// RunRequest is the request file of one brokered run, which the runner reads.
type RunRequest struct {
	// Worktree is the name of the target worktree, and WorktreePath its root.
	Worktree     string `json:"worktree"`
	WorktreePath string `json:"worktreePath"`
	// Starter is the full name of the caller, which reed records as the starter of strands the runner adds.
	Starter string `json:"starter"`
	// Owner is the process owner the runner's processes register under.
	Owner string `json:"owner"`
	// Kind is the gated kind, empty for an ungated start or a relaunch.
	Kind    GatedKind `json:"kind,omitempty"`
	Spec    *Spec     `json:"spec,omitempty"`
	Attempt int       `json:"attempt,omitempty"`
	// Step and Paths are a fabric-merge run's, and Batch a webster-reset run's.
	Step  string   `json:"step,omitempty"`
	Paths []string `json:"paths,omitempty"`
	Batch int      `json:"batch,omitempty"`
	// Envelope and Report are the stop envelope and the driver's report of a loom-arbiter run.
	Envelope string       `json:"envelope,omitempty"`
	Report   string       `json:"report,omitempty"`
	Relaunch RelaunchKind `json:"relaunch,omitempty"`
	// TargetGUID is the strand a relaunch acts on.
	TargetGUID string `json:"targetGuid,omitempty"`
	// Hub is the path of the hub of the daemon that wrote the request, so a shell lists only its own hub's runs.
	Hub string `json:"hub"`
}

// RunResult is the result file of one brokered run, which the runner writes once the run ends.
type RunResult struct {
	// Outcome is how the run ended.
	Outcome string `json:"outcome"`
	// GateVerdict is the verdict of the run's gate, empty for a run with none.
	GateVerdict string `json:"gateVerdict,omitempty"`
	// Answer is what the gated kind's code answers its caller, such as a loom step's envelope.
	Answer json.RawMessage `json:"answer,omitempty"`
	// ShuttleRunDir is the run's own directory under the target worktree, which shuttle creates inside the runner.
	ShuttleRunDir string `json:"shuttleRunDir,omitempty"`
	// Error is the failure that ended the run, with its way forward.
	Error string `json:"error,omitempty"`
	// SessionID, LastAssistantMessage, APIError and DeathCause are those of an ungated run's shuttle result.
	SessionID            string `json:"sessionId,omitempty"`
	LastAssistantMessage string `json:"lastAssistantMessage,omitempty"`
	APIError             string `json:"apiError,omitempty"`
	DeathCause           string `json:"deathCause,omitempty"`
	// StartError is the text of the error of a provider that never became ready.
	// SetupScreen marks one that ended on the provider's setup or login screen.
	StartError  string `json:"startError,omitempty"`
	SetupScreen bool   `json:"setupScreen,omitempty"`
}

// RunStrand is the strand an ungated brokered run started.
type RunStrand struct {
	GUID string `json:"guid"`
	// Name is the strand's full name.
	Name string `json:"name"`
	// RunDir is the strand's shuttle run directory.
	RunDir string `json:"runDir"`
}

// RunDir returns the directory of the brokered run id, under the per-user state directory.
func RunDir(id string) (string, error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("resolve the broker run directory: %w", err)
	}
	return filepath.Join(userStateDir, lymdirs.BrokerRunDirName, id), nil
}

// WriteRunRequest writes the runner's request and the prompt under dir.
func WriteRunRequest(dir string, request RunRequest, prompt string) error {
	if err := state.WriteJSON(filepath.Join(dir, requestFileName), filepath.Join(dir, requestFileName+lockSuffix), request); err != nil {
		return fmt.Errorf("write the run request in %s: %w", dir, err)
	}
	if err := state.WriteFile(filepath.Join(dir, promptFileName), filepath.Join(dir, promptFileName+lockSuffix), []byte(prompt)); err != nil {
		return fmt.Errorf("write the run prompt in %s: %w", dir, err)
	}
	return nil
}

// ReadRunRequest reads the runner's request and the prompt under dir.
// A missing request is an error, and a missing prompt is the empty prompt of a gated start or a relaunch.
func ReadRunRequest(dir string) (RunRequest, string, error) {
	request, found, err := state.ReadJSON[RunRequest](filepath.Join(dir, requestFileName), filepath.Join(dir, requestFileName+lockSuffix))
	if err != nil {
		return RunRequest{}, "", fmt.Errorf("read the run request in %s: %w", dir, err)
	}
	if !found {
		return RunRequest{}, "", fmt.Errorf("the run directory %s holds no request; way forward: start the run again", dir)
	}
	prompt, err := os.ReadFile(filepath.Join(dir, promptFileName))
	if err != nil && !os.IsNotExist(err) {
		return RunRequest{}, "", fmt.Errorf("read the run prompt in %s: %w", dir, err)
	}
	return request, string(prompt), nil
}

// WriteRunStrand records the strand the run under dir started.
func WriteRunStrand(dir string, strand RunStrand) error {
	if err := state.WriteJSON(filepath.Join(dir, strandFileName), filepath.Join(dir, strandFileName+lockSuffix), strand); err != nil {
		return fmt.Errorf("write the run strand in %s: %w", dir, err)
	}
	return nil
}

// ReadRunStrand reads the strand the run under dir started, and reports whether one is recorded.
func ReadRunStrand(dir string) (RunStrand, bool, error) {
	strand, found, err := state.ReadJSON[RunStrand](filepath.Join(dir, strandFileName), filepath.Join(dir, strandFileName+lockSuffix))
	if err != nil {
		return RunStrand{}, false, fmt.Errorf("read the run strand in %s: %w", dir, err)
	}
	return strand, found, nil
}

// WriteRunResult records the result of the run under dir.
func WriteRunResult(dir string, result RunResult) error {
	if err := state.WriteJSON(filepath.Join(dir, resultFileName), filepath.Join(dir, resultFileName+lockSuffix), result); err != nil {
		return fmt.Errorf("write the run result in %s: %w", dir, err)
	}
	return nil
}

// ReadRunResult reads the result of the run under dir, and reports whether one is recorded.
func ReadRunResult(dir string) (RunResult, bool, error) {
	result, found, err := state.ReadJSON[RunResult](filepath.Join(dir, resultFileName), filepath.Join(dir, resultFileName+lockSuffix))
	if err != nil {
		return RunResult{}, false, fmt.Errorf("read the run result in %s: %w", dir, err)
	}
	return result, found, nil
}
