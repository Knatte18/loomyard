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

// distroPath holds the directories of the farm distribution's own programs, which a run's PATH holds after Go's.
const distroPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// runShell is the SHELL of a run's commands.
// The farm's run user has no login shell.
// Tmux starts a session's first pane with SHELL or else that login shell, so the pane would exit at once.
// It is bash, which replaces itself with the last command of a `-c` string.
// Dash runs that command as a child and stays the pane's process.
// Tmux would then never name the command a pane runs.
const runShell = "/bin/bash"

// runLocale is the LANG of a run's commands.
// Without a UTF-8 locale tmux writes a tab in its -F output as `_`, which breaks tab-separated pane lists.
const runLocale = "C.UTF-8"

// sessionBusEnv names the variables that reach a user session bus, which no build or command of a run gets.
var sessionBusEnv = []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}

// runGoFlags are appended to the GOFLAGS of every build and command of a run.
// They keep module mode read-only, so no run rewrites its tree's go.mod or go.sum.
var runGoFlags = []string{"-mod=readonly"}

// RunnerOptions is what one runner works with.
type RunnerOptions struct {
	// RunDir is the run's directory, whose parent is the RAM root.
	RunDir string
	// Home is the HOME of the run's commands.
	Home string
	// Tmp is the directory the process's TMPDIR names.
	Tmp string
	// GoDir holds the Go distributions, one directory per version, of which the request names the one it uses.
	GoDir string
	// Input yields the run's request; its end afterwards ends the run.
	Input io.Reader
	// Output receives the commands' output and the guards' lines.
	Output io.Writer
	// Result receives the run's result as JSON.
	Result io.Writer
}

// RunRunner runs the one attempt that the request on opts.Input asks for and writes how it ended to opts.Result.
// An attempt that cannot run, such as one whose Go version the farm lacks, writes a result that names the refusal.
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
// Each command's environment starts from a PATH of Go's directory and the distribution's.
// It starts with runShell and runLocale too, then takes the sent entries.
// The attempt's final override set then gives it the run's settings, the run marker and the run's slot.
// It also appends runGoFlags to its GOFLAGS, so neither a sent entry nor the tier's env undoes any of these.
func runRequest(ctx context.Context, opts RunnerOptions, request farmwire.RunRequest) (farmwire.RunResult, error) {
	goBinary, refusal := findGo(opts.GoDir, request.GoVersion)
	if refusal != "" {
		return farmwire.RunResult{Refusal: refusal}, nil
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
	baseEnv := []string{
		"PATH=" + filepath.Dir(goBinary) + string(filepath.ListSeparator) + distroPath,
		"SHELL=" + runShell,
		"LANG=" + runLocale,
	}
	final := gaterun.FinalEnv{
		Set: slices.Concat(runSettings(opts.Home, temp, root),
			// This process's pid, as its PID namespace numbers it, marks the processes of this run alone for the process cap.
			[]string{gaterun.EnclosingGateEnv + "=" + strconv.Itoa(os.Getpid())},
			lease.InheritEnv(nil)),
		Unset:   sessionBusEnv,
		GoFlags: runGoFlags,
	}

	commands := make([]gaterun.Command, len(request.Commands))
	for i, sent := range request.Commands {
		commands[i] = gaterun.Command{
			Line: sent.Line,
			Dir:  sent.Dir,
			Env:  replaceEnv(baseEnv, request.Env),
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
		Timeout:      time.Duration(request.TimeoutSeconds+request.GraceSeconds) * time.Second,
		Root:         tree,
		Final:        final,
		TierOnlyLogs: true,
	}
	if request.Prebuild {
		attempt.BuildRoot = tree
		attempt.GoBinary = goBinary
		attempt.Parallel = request.PrebuildParallel
		attempt.StoreDir = filepath.Join(root, lymdirs.FarmPrebuiltDirName)
		attempt.BuildEnv = baseEnv
		attempt.BuildFlags = buildvcs.StampFlags(buildvcs.Identity{Revision: request.Revision, Modified: request.Modified})
	}
	return wireResult(gaterun.RunAttempt(ctx, attempt, opts.Output)), nil
}

// findGo returns the go binary a run of the Go version version uses.
// That is the version's distribution in goDir, or the go on PATH for an empty version.
// It returns a refusal naming the way forward when there is no such binary.
func findGo(goDir, version string) (string, string) {
	if version == "" {
		goBinary, err := exec.LookPath("go")
		if err != nil {
			return "", fmt.Sprintf("farm runner: no go binary on PATH %q: %v; "+
				"way forward: install Go on the farm machine and put it on the farm server's PATH", os.Getenv("PATH"), err)
		}
		return goBinary, ""
	}
	if !validGoVersion(version) {
		return "", fmt.Sprintf("farm runner: %q is no Go release the farm keeps; way forward: run the gate with a released Go", version)
	}
	goBinary := goBinaryOf(goDir, version)
	if _, err := os.Stat(goBinary); err != nil {
		return "", fmt.Sprintf("farm runner: the farm holds no Go %s: %v; "+
			"way forward: the farm's next connection to its caller sends it", version, err)
	}
	return goBinary, ""
}

// runSettings returns the entries a run sets over every build and command, so none points outside the run:
// HOME and the XDG directories under it, the temp directory temp, and the Go settings.
// The Go caches sit in the RAM root at root, so runs of trees at different paths share them.
// Modules come from the module cache alone, served as a file proxy, with no checksum database and no other toolchain.
func runSettings(home, temp, root string) []string {
	moduleCache := filepath.Join(root, lymdirs.FarmGoModCacheDirName)
	return []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"TMPDIR=" + temp,
		"GOTMPDIR=" + temp,
		// No go env file, of the caller's or of this machine, sets a Go setting.
		"GOENV=off",
		"GOCACHE=" + filepath.Join(root, lymdirs.FarmGoCacheDirName),
		"GOMODCACHE=" + moduleCache,
		"GOPROXY=file://" + filepath.Join(moduleCache, filepath.FromSlash(farmwire.ModuleDownloadDir)),
		"GOSUMDB=off",
		"GOTOOLCHAIN=local",
		"GOTELEMETRY=off",
	}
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
		kills = append(kills, farmwire.GuardKill{
			Line: kill.Line, SlicePressure: kill.Killed.SlicePressure,
			Binary: kill.Killed.Binary, PID: kill.Killed.PID, Dir: kill.Killed.Dir, Filter: kill.Killed.Filter, HeldMB: kill.Killed.HeldMB,
		})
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
