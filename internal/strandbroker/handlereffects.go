// handlereffects.go carries out the effects of an admitted end, start, relaunch or sandbox action.

package strandbroker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// runSandbox runs the admitted sandbox row for the action's starter and answers the child's status and outputs.
// It waits for the child's end.
// ctx's end asks the child to end first, and the answer is then an error.
// The child runs on when the caller's connection drops, so a write it started lands.
func runSandbox(ctx context.Context, action Action) (Answer, error) {
	result, err := sandboxhub.Run(ctx, action.Starter, *action.Sandbox)
	if err != nil {
		return Answer{}, err
	}
	return Answer{Sandbox: &SandboxAnswer{
		ExitStatus: result.ExitStatus, Stdout: result.Stdout, Stderr: result.Stderr, StdoutCut: result.StdoutCut, StderrCut: result.StderrCut,
	}}, nil
}

// runWide reports whether the action ends every strand of a worktree, not one named strand.
func runWide(action Action) bool {
	return action.Target.GUID == ""
}

// endedNames lists the full name of every strand an end action removes.
func endedNames(action Action) []string {
	if !runWide(action) {
		return []string{action.Target.Name}
	}
	names := make([]string, 0, len(action.Strands))
	for _, strand := range action.Strands {
		names = append(names, strand.Name)
	}
	return names
}

// end removes the strands of the action from the target worktree's reed.
// The engine takes each pane from the strand's identity record.
// A strand with no live binding is therefore removed and no pane is killed.
// A run-wide end then ends the run's registered processes and its tmux session.
func (h *Handler) end(action Action) error {
	location, err := lymcwd.NamedWorktree(h.deps.HubPath, action.Worktree.Name)
	if err != nil {
		return err
	}
	engine, runner, err := h.deps.Wire(location)
	if err != nil {
		return fmt.Errorf("strand broker: wire the reed engine of %s: %w", action.Worktree.Name, err)
	}
	engine.TakePanesFromRecords()
	targets := action.Strands
	if !runWide(action) {
		targets = []StrandTarget{action.Target}
	}
	for _, target := range targets {
		if err := runner.StopStrand(target.GUID); err != nil {
			return fmt.Errorf("strand broker: stop %s: %w", target.Name, err)
		}
		listed, err := strandListed(engine, target.GUID)
		if err != nil {
			return err
		}
		if !listed {
			continue
		}
		if _, err := engine.RemoveStrand(target.GUID, false); err != nil {
			return fmt.Errorf("strand broker: remove %s: %w", target.Name, err)
		}
	}
	if !runWide(action) {
		return nil
	}
	if _, err := runproc.End(fabriclayout.RunProcDir(h.deps.HubPath), action.Owner, os.Getpid()); err != nil {
		return fmt.Errorf("strand broker: end the processes of %s: %w", action.Owner, err)
	}
	if _, err := engine.Down(); err != nil {
		return fmt.Errorf("strand broker: end the session of %s: %w", action.Worktree.Name, err)
	}
	return nil
}

// strandListed reports whether the engine's session still lists the strand.
func strandListed(engine *reedengine.Engine, guid string) (bool, error) {
	status, err := engine.Status()
	if errors.Is(err, reedengine.ErrNoSession) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("strand broker: read the strands of reed's session: %w", err)
	}
	return slices.ContainsFunc(status.Strands, func(strand reedengine.StrandStatus) bool { return strand.GUID == guid }), nil
}

// spawnRunner writes the run's request and prompt under a new run directory and starts the detached host runner over it.
// The runner's argv names only that directory.
// The caller's name reaches it as the strand-name environment value.
// Reed therefore records the caller as the starter of the strands the runner adds.
// It answers the run's id and the target's shuttle run root, since the run's own directory is created inside the runner.
func (h *Handler) spawnRunner(action Action, prompt string) (Answer, error) {
	id, err := newRunID()
	if err != nil {
		return Answer{}, err
	}
	dir, err := RunDir(id)
	if err != nil {
		return Answer{}, err
	}
	location, err := lymcwd.NamedWorktree(h.deps.HubPath, action.Worktree.Name)
	if err != nil {
		return Answer{}, err
	}
	root, err := h.shuttleRunRoot(action.Worktree)
	if err != nil {
		return Answer{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Answer{}, fmt.Errorf("strand broker: create the run directory %s: %w", dir, err)
	}
	request := RunRequest{
		Worktree: action.Worktree.Name, WorktreePath: action.Worktree.Path, Starter: action.Starter, Owner: action.Owner,
		Kind: action.Gated, Spec: action.Spec, Attempt: action.Attempt, Relaunch: action.Relaunch,
		Step: action.Step, Paths: action.Paths, Batch: action.Batch,
		Envelope: action.Envelope, Report: action.Report,
		TargetGUID: action.Target.GUID, Hub: h.deps.HubPath,
	}
	if err := WriteRunRequest(dir, request, prompt); err != nil {
		return Answer{}, err
	}
	binary, err := selfexec.LymBinary()
	if err != nil {
		return Answer{}, fmt.Errorf("strand broker: resolve the lym binary: %w", err)
	}
	argv := []string{binary, "loom", RunnerVerb, dir}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = location.AnchorPath()
	cmd.Env = append(os.Environ(), agentname.StrandNameEnv+"="+action.Starter)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return Answer{}, fmt.Errorf("strand broker: start the runner of run %s: %w", id, err)
	}
	logger.Info("strand broker: started a host runner", "run", id, "worktree", action.Worktree.Name, "starter", action.Starter, "pid", cmd.Process.Pid)
	proc.Reap(cmd)
	record := runproc.ChildRecord(cmd.Process.Pid, runproc.RoleBrokerRunner, argv)
	if err := runproc.Register(fabriclayout.RunProcDir(h.deps.HubPath), action.Owner, record); err != nil {
		_ = cmd.Process.Kill()
		return Answer{}, fmt.Errorf("strand broker: register the runner of run %s: %w", id, err)
	}
	return Answer{RunID: id, ShuttleRunDir: root}, nil
}

// newRunID returns a 128-bit random hex identifier that names one brokered run.
func newRunID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("strand broker: mint a run id: %w", err)
	}
	return hex.EncodeToString(b), nil
}
