// runner.go holds the runner mode's entry point: one attempt of a tier, from the request on its input to its result.

package farmserve

import (
	"bytes"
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

// distroPath holds the directories of the farm distribution's own programs.
// A run's PATH holds them after the toolchain's.
const distroPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// runShell is the SHELL of a run's commands.
// Tmux starts a session's first pane with SHELL or else the user's login shell,
// and a login shell such as nologin would make the pane exit at once.
// It is bash, which replaces itself with the last command of a `-c` string.
// Dash runs that command as a child and stays the pane's process.
// Tmux would then never name the command a pane runs.
const runShell = "/bin/bash"

// runLocale is the LANG of a run's commands.
// Without a UTF-8 locale tmux writes a tab in its -F output as `_`, which breaks tab-separated pane lists.
const runLocale = "C.UTF-8"

// sessionBusEnv names the variables that reach a user session bus, which no build or command of a run gets.
var sessionBusEnv = []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}

// RunnerOptions is what one runner works with.
type RunnerOptions struct {
	// RunDir is the run's directory, beside which lie the caches the run shares.
	RunDir string
	// Home is the HOME of the run's commands.
	Home string
	// Tmp is the directory the process's TMPDIR names.
	Tmp string
	// ToolchainParent holds a toolchain directory per language, each with a directory per version.
	// The request names the version it uses.
	ToolchainParent string
	// Input yields the run's request; its end afterwards ends the run.
	Input io.Reader
	// Output receives the commands' output and the guards' lines.
	Output io.Writer
	// Result receives the run's result as JSON.
	Result io.Writer
}

// runnerRequest is what a runner reads from its input: the caller's run request and what the farm adds to it.
type runnerRequest struct {
	farmwire.RunRequest
	// Dependencies are the dependencies the run's lease names, of every language of the run.
	Dependencies []farmwire.Dependency `json:"dependencies"`
}

// RunRunner runs the one attempt that the request on opts.Input asks for and writes how it ended to opts.Result.
// An attempt that cannot run, such as one whose toolchain the farm lacks, writes a result that names the refusal.
// Input that ends once the request is read ends the commands' process tree, and no result is written then.
// It returns an error, with no result written, for a request that does not decode or a run it cannot set up.
// A read of opts.Input that is still blocked when it returns stays behind.
func RunRunner(ctx context.Context, opts RunnerOptions) error {
	var request runnerRequest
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
// Each command's environment starts from a PATH.
// It holds the toolchain's directory, each extra toolchain's and the distribution's.
// It starts with runShell and runLocale too, then takes the sent entries, and then the command's own.
// The attempt's final override set then gives it these:
// the run's settings, the settings of its language and of each extra toolchain's, the run marker and the run's slot.
// The settings include those each language's dependency kind returns as it readies the run, before its first command.
// It also appends those languages' flags to its GOFLAGS, so neither a sent entry nor the tier's env undoes any of these.
// A prebuild, which builds lym, runs only for a language that prebuilds.
// A request that names a build key copies the tree into the run directory once its first command, the build, passed.
func runRequest(ctx context.Context, opts RunnerOptions, request runnerRequest) (farmwire.RunResult, error) {
	lang, binary, refusal := findToolchain(opts.ToolchainParent, request.Toolchain)
	if refusal != "" {
		return farmwire.RunResult{Refusal: refusal}, nil
	}
	type extraToolchain struct {
		lang   *language
		binary string
	}
	var extras []extraToolchain
	for _, toolchain := range request.ExtraToolchains {
		extraLang, extraBinary, refusal := findToolchain(opts.ToolchainParent, toolchain)
		if refusal != "" {
			return farmwire.RunResult{Refusal: refusal}, nil
		}
		extras = append(extras, extraToolchain{lang: extraLang, binary: extraBinary})
	}
	if request.Prebuild && !lang.prebuilds() {
		return farmwire.RunResult{Refusal: fmt.Sprintf("farm runner: a prebuild builds lym with go, and the run's language is %s; "+
			"way forward: turn the tier's prebuilt lym off", request.Toolchain.Language)}, nil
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
	pathDirs := []string{filepath.Dir(binary)}
	languageSettings := lang.runSettings(opts.Home, temp, root, binary)
	goFlags := lang.goFlags()
	for _, extra := range extras {
		pathDirs = append(pathDirs, filepath.Dir(extra.binary))
		languageSettings = append(languageSettings, extra.lang.runSettings(opts.Home, temp, root, extra.binary)...)
		goFlags = append(goFlags, extra.lang.goFlags()...)
	}
	prepared := []*language{lang}
	for _, extra := range extras {
		prepared = append(prepared, extra.lang)
	}
	for _, preparedLang := range prepared {
		var dependencies []farmwire.Dependency
		for _, dependency := range request.Dependencies {
			if dependency.LanguageIn(lang.name) == preparedLang.name {
				dependencies = append(dependencies, dependency)
			}
		}
		settings, err := preparedLang.prepareRun(temp, root, dependencies)
		if err != nil {
			return farmwire.RunResult{}, fmt.Errorf("farmserve: prepare the run's %s dependencies: %w", preparedLang.name, err)
		}
		languageSettings = append(languageSettings, settings...)
	}
	baseEnv := []string{
		"PATH=" + strings.Join(append(pathDirs, distroPath), string(filepath.ListSeparator)),
		"SHELL=" + runShell,
		"LANG=" + runLocale,
	}
	runSettings := []string{gaterun.EnclosingGateEnv + "=" + strconv.Itoa(os.Getpid()), farmwire.RunEnv + "=1"}
	if request.AsksForJUnitFile() {
		runSettings = append(runSettings, farmwire.JUnitFileEnv+"="+junitFilePath(opts.RunDir))
		if request.ResultsConfig != nil {
			config, refusal, err := writeResultsConfig(opts.RunDir, *request.ResultsConfig)
			if refusal != "" || err != nil {
				return farmwire.RunResult{Refusal: refusal}, err
			}
			runSettings = append(runSettings, farmwire.ResultsConfigEnv+"="+config)
		}
	}
	final := gaterun.FinalEnv{
		Set: slices.Concat(homeSettings(opts.Home, temp), languageSettings,
			// This process's pid, as its PID namespace numbers it, marks the processes of this run alone for the process cap.
			runSettings,
			lease.InheritEnv(nil)),
		// A sent GOTMPDIR would win over the run's TMPDIR and could point outside the run.
		Unset:   append(slices.Clone(sessionBusEnv), "GOTMPDIR"),
		GoFlags: goFlags,
	}

	commands := make([]gaterun.Command, len(request.Commands))
	for i, sent := range request.Commands {
		commands[i] = gaterun.Command{
			Line: sent.Line,
			Dir:  sent.Dir,
			Env:  replaceEnv(replaceEnv(baseEnv, request.Env), sent.Env),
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
		store := prebuiltStoreDir(root)
		// The store's lock lies beside it and is taken before the store is made.
		if err := os.MkdirAll(filepath.Dir(store), 0o755); err != nil {
			return farmwire.RunResult{}, fmt.Errorf("farmserve: create the prebuilt binaries' directory: %w", err)
		}
		attempt.BuildRoot = tree
		attempt.GoBinary = binary
		attempt.Parallel = request.PrebuildParallel
		attempt.StoreDir = store
		attempt.BuildEnv = baseEnv
		attempt.BuildFlags = buildvcs.StampFlags(buildvcs.Identity{Revision: request.Revision, Modified: request.Modified})
	}
	if request.BuildKey != "" {
		// The server keeps the copy once the run ends, so later runs of the key start from the build's output.
		attempt.FirstPassed = func() { keepBuiltTree(tree, opts.RunDir) }
	}
	result := wireResult(gaterun.RunAttempt(ctx, attempt, opts.Output))
	patterns := []string{lang.toolchain.crashReportPattern()}
	for _, extra := range extras {
		patterns = append(patterns, extra.lang.toolchain.crashReportPattern())
	}
	result.CrashReports = copyCrashReportsToOutput(opts.Output, temp, patterns)
	result.ExtraToolchains = request.ExtraToolchains
	return result, nil
}

// maxCrashReportBytes bounds the bytes of one crash report that the runner copies into a run's output.
const maxCrashReportBytes = 256 << 10

// maxCrashReports bounds the crash reports of one run that the runner copies and names.
// The run's result travels as one frame, which too many names would overflow.
const maxCrashReports = 16

// copyCrashReportsToOutput copies into output the crash reports below temp that patterns match.
// It returns the copied reports' names.
// An empty pattern matches none.
// It takes the first maxCrashReports matches, and a line in output counts those it leaves out.
// A report's copy opens and closes with a line naming it, and one longer than maxCrashReportBytes is cut there.
// A report that cannot be read, or is no regular file, is named with the reason in place of its text.
func copyCrashReportsToOutput(output io.Writer, temp string, patterns []string) []string {
	var paths []string
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		matches, err := filepath.Glob(filepath.Join(temp, pattern))
		if err != nil {
			panic(fmt.Sprintf("farmserve: the crash report pattern %q is malformed: %v", pattern, err))
		}
		paths = append(paths, matches...)
	}
	leftOut := max(len(paths)-maxCrashReports, 0)
	var names []string
	for _, path := range paths[:len(paths)-leftOut] {
		name := filepath.Base(path)
		names = append(names, name)
		logger.Warn("farmserve: a crashed runtime of the run wrote a crash report", "report", name)
		if _, err := output.Write(crashReportText(path, name)); err != nil {
			logger.Warn("farmserve: a crash report did not reach the run's output", "report", name, "err", err)
		}
	}
	if leftOut > 0 {
		logger.Warn("farmserve: left crash reports of the run out of its output", "count", leftOut)
		if _, err := fmt.Fprintf(output, "farm runner: crash reports left out past the first %d: %d\n", maxCrashReports, leftOut); err != nil {
			logger.Warn("farmserve: the count of left out crash reports did not reach the run's output", "err", err)
		}
	}
	return names
}

// crashReportText returns the copy of the crash report at path, named name, that the run's output gets.
func crashReportText(path, name string) []byte {
	var text bytes.Buffer
	fmt.Fprintf(&text, "farm runner: the crash report %s a crashed runtime of the run wrote:\n", name)
	writeCrashReportBody(&text, path, name)
	fmt.Fprintf(&text, "farm runner: end of the crash report %s\n", name)
	return text.Bytes()
}

// writeCrashReportBody writes into text the content of the crash report at path, named name, or why it is left out.
// It opens a regular file alone: the run's code owns the directory, and opening a FIFO blocks until a writer comes.
func writeCrashReportBody(text *bytes.Buffer, path, name string) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		fmt.Fprintf(text, "farm runner: the crash report %s is not a regular file\n", name)
		return
	}
	var file *os.File
	if err == nil {
		file, err = os.Open(path)
	}
	if err != nil {
		fmt.Fprintf(text, "farm runner: the crash report %s cannot be read: %v\n", name, err)
		return
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxCrashReportBytes+1))
	cut := len(content) > maxCrashReportBytes
	if cut {
		content = content[:maxCrashReportBytes]
	}
	text.Write(content)
	if len(content) > 0 && content[len(content)-1] != '\n' {
		text.WriteByte('\n')
	}
	switch {
	case err != nil:
		fmt.Fprintf(text, "farm runner: the crash report %s could not be read whole: %v\n", name, err)
	case cut:
		fmt.Fprintf(text, "farm runner: the crash report %s is cut at %d bytes\n", name, maxCrashReportBytes)
	}
}

// findToolchain returns the language of toolchain and the program a run of toolchain uses.
// A named version uses the program of its distribution in its language's toolchain directory under parent.
// An empty version uses the language's program on PATH.
// It returns a refusal naming the way forward when there is no such program.
func findToolchain(parent string, toolchain farmwire.Toolchain) (*language, string, string) {
	lang, ok := languageOf(toolchain.Language)
	if !ok {
		return nil, "", fmt.Sprintf("farm runner: %q is no language the farm runs; way forward: run the gate with a lym of the farm's build", toolchain.Language)
	}
	if toolchain.Version == "" {
		binary, err := exec.LookPath(lang.pathProgram())
		if err != nil {
			return nil, "", fmt.Sprintf("farm runner: no %s program on PATH %q: %v; "+
				"way forward: install it on the farm machine and put it on the farm server's PATH", lang.pathProgram(), os.Getenv("PATH"), err)
		}
		return lang, binary, ""
	}
	if !lang.validVersion(toolchain.Version) {
		return nil, "", fmt.Sprintf("farm runner: %q is no %s release the farm keeps; way forward: run the gate with a released toolchain",
			toolchain.Version, toolchain.Language)
	}
	binary := lang.binaryIn(filepath.Join(toolchainDir(parent, toolchain.Language), toolchain.Version))
	if _, err := os.Stat(binary); err != nil {
		return nil, "", fmt.Sprintf("farm runner: the farm holds no %s %s: %v; "+
			"way forward: the farm's next connection to its caller sends it", toolchain.Language, toolchain.Version, err)
	}
	return lang, binary, ""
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
