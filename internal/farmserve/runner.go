// runner.go holds the runner mode's entry point: one attempt of a tier, from the request on its input to its result.

package farmserve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// runEnvKey names the environment variable that every process of one run carries with one value,
// so the processes of a run can be told from all others.
const runEnvKey = "LYMFARM_RUN"

// RunnerOptions is what one runner works with.
type RunnerOptions struct {
	// RunDir is the run's directory, whose parent is the RAM root.
	RunDir string
	// Home is the HOME of the run's commands.
	Home string
	// Tmp is the directory the process's TMPDIR names.
	Tmp string
	// Input yields the run's request; its end afterwards ends the run.
	Input io.Reader
	// Output receives the commands' output and the guards' lines.
	Output io.Writer
	// Result receives the run's result as JSON.
	Result io.Writer
}

// RunRunner runs the one attempt that the request on opts.Input asks for and writes how it ended to opts.Result.
// An attempt that cannot run, such as one on a machine with no go on PATH, writes a result that names the refusal.
// Input that ends once the request is read ends the commands' process tree, and no result is written then.
// It returns an error, with no result written, for a request that does not decode or a run it cannot set up.
// A read of opts.Input that is still blocked when it returns stays behind.
func RunRunner(ctx context.Context, opts RunnerOptions) error {
	var request farmwire.RunRequest
	if err := json.NewDecoder(opts.Input).Decode(&request); err != nil {
		return fmt.Errorf("farmserve: decode the run request: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		// The input's end, and any failure to read it, both say that nobody waits for the run.
		_, _ = io.Copy(io.Discard, opts.Input)
		cancel()
	}()

	result, err := runRequest(ctx, opts, request)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.NewEncoder(opts.Result).Encode(result); err != nil {
		return fmt.Errorf("farmserve: write the run result: %w", err)
	}
	return nil
}

// runRequest runs request in the run directory of opts, holding the run's one slot.
func runRequest(ctx context.Context, opts RunnerOptions, request farmwire.RunRequest) (farmwire.RunResult, error) {
	path := os.Getenv("PATH")
	goBinary, err := exec.LookPath("go")
	if err != nil {
		return farmwire.RunResult{Refusal: fmt.Sprintf("farm runner: no go binary on PATH %q: %v; "+
			"way forward: install Go on the farm machine and put it on the farm server's PATH", path, err)}, nil
	}
	temp, err := lymtemp.Dir()
	if err != nil {
		return farmwire.RunResult{}, fmt.Errorf("farmserve: create the run's temp directory: %w", err)
	}
	if !strings.HasPrefix(temp, opts.Tmp+string(filepath.Separator)) {
		return farmwire.RunResult{}, fmt.Errorf("farmserve: the temp directory %s lies outside %s", temp, opts.Tmp)
	}

	tree := filepath.Join(opts.RunDir, lymdirs.FarmRunTreeName)
	pool := &gateslot.Pool{
		Dir:    filepath.Join(opts.RunDir, lymdirs.FarmRunPoolName),
		Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil },
	}
	lease, err := pool.Acquire(ctx, gateslot.Holder{Worktree: tree, Site: "farm run"})
	if err != nil {
		return farmwire.RunResult{}, fmt.Errorf("farmserve: take the run's slot: %w", err)
	}
	defer func() {
		if err := lease.Release(); err != nil {
			logger.Warn("farmserve: could not release the run's slot", "err", err)
		}
	}()

	root := filepath.Dir(opts.RunDir)
	// The caches sit in the RAM root, so runs of trees at different paths share them.
	buildEnv := []string{
		"HOME=" + opts.Home,
		"TMPDIR=" + temp,
		"PATH=" + path,
		// No go env file, of the caller's or of this machine, sets a Go setting.
		"GOENV=off",
		"GOCACHE=" + filepath.Join(root, lymdirs.FarmGoCacheDirName),
		"GOMODCACHE=" + filepath.Join(root, lymdirs.FarmGoModCacheDirName),
		runEnvKey + "=" + os.Getenv(runEnvKey),
	}
	// The runner's pid marks the processes of this run alone for the process cap.
	commandEntries := append(slices.Clone(buildEnv), gaterun.EnclosingGateEnv+"="+strconv.Itoa(os.Getpid()))

	commands := make([]gaterun.Command, len(request.Commands))
	for i, sent := range request.Commands {
		commands[i] = gaterun.Command{
			Line: sent.Line,
			Dir:  sent.Dir,
			Env:  lease.InheritEnv(replaceEnv(request.Env, commandEntries)),
		}
	}
	attempt := gaterun.Attempt{
		Tier:     request.Tier,
		Commands: commands,
		Guards: gaterun.Guards{
			PipeWaitDelay:  request.PipeWaitDelay,
			SamplePeriod:   request.SamplePeriod,
			BusyQuit:       time.Duration(request.BusyQuitSeconds) * time.Second,
			Watching:       request.Watching,
			MemoryQuit:     request.MemoryQuitBytes,
			MemoryGuarding: request.MemoryGuarding,
		},
		Timeout: time.Duration(request.TimeoutSeconds+request.GraceSeconds) * time.Second,
		Root:    tree,
	}
	if request.Prebuild {
		attempt.BuildRoot = tree
		attempt.GoBinary = goBinary
		attempt.Parallel = request.PrebuildParallel
		attempt.StoreDir = filepath.Join(root, lymdirs.FarmPrebuiltDirName)
		attempt.BuildEnv = buildEnv
		attempt.BuildFlags = buildvcs.StampFlags(buildvcs.Identity{Revision: request.Revision, Modified: request.Modified})
	}
	return wireResult(gaterun.RunAttempt(ctx, attempt, opts.Output)), nil
}

// replaceEnv returns sent without the variables that replacements names, followed by replacements.
func replaceEnv(sent, replacements []string) []string {
	replaced := map[string]bool{}
	for _, entry := range replacements {
		name, _, _ := strings.Cut(entry, "=")
		replaced[name] = true
	}
	kept := slices.DeleteFunc(slices.Clone(sent), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return replaced[name]
	})
	return append(kept, replacements...)
}

// wireResult returns the message that reports ran to the caller.
func wireResult(ran gaterun.AttemptResult) farmwire.RunResult {
	var kills []farmwire.GuardKill
	for _, kill := range ran.Stops.GuardKills {
		kills = append(kills, farmwire.GuardKill{Line: kill.Line, SlicePressure: kill.SlicePressure})
	}
	return farmwire.RunResult{
		Started:         ran.Started,
		ExitCode:        ran.ExitCode,
		GuardKills:      kills,
		ProcessCap:      ran.Stops.ProcessCap,
		MemoryCap:       ran.Stops.MemoryCap,
		TimedOut:        ran.TimedOut,
		StrayFiles:      ran.StrayLine,
		Refusal:         ran.Refusal,
		PrebuildSeconds: ran.PrebuildSeconds,
		CommandSeconds:  ran.CommandSeconds,
	}
}
