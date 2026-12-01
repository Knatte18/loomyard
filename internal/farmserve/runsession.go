// runsession.go carries one granted run from its tree's tar stream to its result, and ends the runner's processes.

package farmserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
)

// RunnerMode is the argument that starts the runner binary on one run directory.
const RunnerMode = "run"

// runSession is one run in its run directory. It is used for one call of run.
type runSession struct {
	dir runDir
	// runner is the binary whose runner mode runs the commands.
	runner string
	// output takes what the runner writes to its stdout.
	output io.Writer
	// freeMB yields the free space of the directory the run works in.
	freeMB func() (int64, error)
	// after waits as time.After does between two readings of the free space.
	after func(time.Duration) <-chan time.Time
	// overdueAfter waits for the runner to be overdue; nil means time.After.
	overdueAfter func(time.Duration) <-chan time.Time
	// unpack writes the tree's stream into dir; nil means the tar unpack.
	unpack func(tree io.Reader, dir string) error
	// release gives up what the run holds once its directory is gone.
	release func()
}

// run unpacks tree into the run directory, runs request there and returns the runner's result.
// It reports false when the run ended without one: the tree was refused, the runner gave none, or ctx ended.
// A tree that is an io.Closer is closed when ctx ends, which must end a blocked read of it.
// The run's processes are ended, its directory removed and release called before it returns.
func (s *runSession) run(ctx context.Context, request farmwire.RunRequest, tree io.Reader) (farmwire.RunResult, bool) {
	defer func() {
		if err := s.dir.remove(); err != nil {
			logger.Warn("farmserve: a run directory is left behind", "dir", s.dir.path, "err", err)
		}
		s.release()
	}()

	started := time.Now()
	err := s.layOutTree(ctx, request, tree)
	if ctx.Err() != nil {
		return farmwire.RunResult{}, false
	}
	if err != nil {
		logger.Warn("farmserve: a run ended before its runner", "dir", s.dir.path, "err", err)
		return farmwire.RunResult{}, false
	}
	unpacked := time.Since(started).Seconds()

	result, ok := s.runCommands(ctx, request)
	result.UnpackSeconds = unpacked
	return result, ok
}

// layOutTree unpacks tree and makes the unpacked directory a repository with the request's exclude patterns.
func (s *runSession) layOutTree(ctx context.Context, request farmwire.RunRequest, tree io.Reader) error {
	if closer, ok := tree.(io.Closer); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	unpack := s.unpack
	if unpack == nil {
		unpack = unpackTar
	}
	dir := filepath.Join(s.dir.path, lymdirs.FarmRunTreeName)
	if err := unpack(tree, dir); err != nil {
		return fmt.Errorf("unpack the tree: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// git lets a later line win, so the info/exclude lines come last, which keeps their precedence in the caller's worktree.
	return gitrepo.New(dir).InitEmpty(slices.Concat(request.ExcludesFile, request.InfoExclude))
}

// runCommands starts the runner, waits for it and ends every process of the run.
// It reports false when ctx ended or the runner gave no result.
func (s *runSession) runCommands(ctx context.Context, request farmwire.RunRequest) (farmwire.RunResult, bool) {
	resultReader, resultWriter, err := os.Pipe()
	if err != nil {
		logger.Warn("farmserve: a run has no pipe for its result", "err", err)
		return farmwire.RunResult{}, false
	}
	defer resultReader.Close()

	entry := runEnvKey + "=" + filepath.Base(s.dir.path)
	// The context never ends; it is what lets the command lead a process group of its own.
	cmd := exec.CommandContext(context.Background(), s.runner, RunnerMode, s.dir.path)
	proc.ConfigureGroupKill(cmd, func(int, error) {})
	cmd.Env = append(os.Environ(), entry)
	cmd.Stdout = s.output
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{resultWriter}
	cmd.WaitDelay = request.PipeWaitDelay
	stdin, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	resultWriter.Close()
	if err != nil {
		logger.Warn("farmserve: a run's runner did not start", "runner", s.runner, "err", err)
		return farmwire.RunResult{}, false
	}
	logger.Info("farmserve: started a run's runner", "dir", s.dir.path, "pid", cmd.Process.Pid)

	go func() {
		// The input stays open afterwards, since its end is what ends the run.
		if err := json.NewEncoder(stdin).Encode(request); err != nil {
			logger.Debug("farmserve: the runner did not take its request", "dir", s.dir.path, "err", err)
		}
	}()
	// Read from the start, so a result larger than the pipe's buffer never blocks the runner.
	encoded := make(chan []byte, 1)
	go func() {
		data, err := io.ReadAll(resultReader)
		if err != nil {
			logger.Debug("farmserve: the result pipe was not read to its end", "dir", s.dir.path, "err", err)
		}
		encoded <- data
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stopSampling := make(chan struct{})
	lowSpace := make(chan bool, 1)
	go func() { lowSpace <- watchFreeSpace(stopSampling, s.freeMB, s.after) }()

	overdueAfter := s.overdueAfter
	if overdueAfter == nil {
		overdueAfter = time.After
	}
	grace := time.Duration(request.GraceSeconds) * time.Second
	var waitErr error
	waited := false
	select {
	case waitErr = <-exited:
		waited = true
	case <-ctx.Done():
	case <-overdueAfter(time.Duration(request.TimeoutSeconds)*time.Second + 2*grace):
		logger.Warn("farmserve: a run's runner is overdue and is ended", "dir", s.dir.path)
	}
	if !waited {
		stdin.Close()
		select {
		case waitErr = <-exited:
			waited = true
		case <-time.After(grace):
		}
	}

	killRunProcesses(cmd.Process.Pid, entry)
	// A process that escaped the kill can hold the pipe open, so its read is bounded.
	if err := resultReader.SetReadDeadline(time.Now().Add(request.PipeWaitDelay)); err != nil {
		resultReader.Close()
	}
	if !waited {
		waitErr = <-exited
	}
	data := <-encoded
	close(stopSampling)
	low := <-lowSpace
	logger.Info("farmserve: a run's runner ended", "dir", s.dir.path, "err", waitErr)

	if ctx.Err() != nil {
		return farmwire.RunResult{}, false
	}
	var result farmwire.RunResult
	if err := json.Unmarshal(data, &result); err != nil {
		logger.Warn("farmserve: a run's runner gave no result", "dir", s.dir.path, "err", errors.Join(err, waitErr))
		return farmwire.RunResult{}, false
	}
	result.LowFreeSpace = low
	return result, true
}

// killRunProcesses kills the runner's process group and every process whose environment holds entry.
// The second reaches the commands, each of which runs in a process group of its own.
func killRunProcesses(group int, entry string) {
	if err := proc.SignalGroup(group, true); err != nil {
		logger.Debug("farmserve: the runner's process group was not killed", "group", group, "err", err)
	}
	pids, err := proc.PIDsWithEnv(entry)
	if err != nil {
		logger.Warn("farmserve: could not look for the run's processes", "entry", entry, "err", err)
		return
	}
	for _, pid := range pids {
		logger.Info("farmserve: killing a process the run left", "pid", pid, "entry", entry)
		if err := proc.SignalProcess(pid, true); err != nil {
			logger.Debug("farmserve: a process of the run was not killed", "pid", pid, "err", err)
		}
	}
}
