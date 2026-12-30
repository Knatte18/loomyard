// commands_integration_linux_test.go drives the built farm server's commands mode over run directories of its own.
// That mode runs one attempt of a run.

package farmlive_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// commandsDeadline bounds a commands process that hangs;
// no passing run comes near it.
const commandsDeadline = 3 * time.Minute

// newRunDirectory lays out a run directory under ramRoot, with a git repository as its tree.
func newRunDirectory(t *testing.T, ramRoot, name string) string {
	t.Helper()
	runDir := filepath.Join(ramRoot, name)
	for _, child := range []string{
		netdirs.FarmRunTreeName, netdirs.FarmRunPoolName, netdirs.FarmRunHomeName, netdirs.FarmRunTmpName,
	} {
		if err := os.MkdirAll(filepath.Join(runDir, child), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gitkit.Git(t, filepath.Join(runDir, netdirs.FarmRunTreeName), "init", "-q")
	return runDir
}

// runRequestOf returns the request of one command with line in the tree of runDir.
func runRequestOf(runDir, line string) farmwire.RunRequest {
	return farmwire.RunRequest{
		Tier:           "tier1",
		Toolchain:      farmwire.Toolchain{Language: farmwire.LanguageGo},
		Commands:       []farmwire.TierCommand{{Line: line, Dir: filepath.Join(runDir, netdirs.FarmRunTreeName)}},
		PipeWaitDelay:  10 * time.Second,
		TimeoutSeconds: int(commandsDeadline / time.Second),
		GraceSeconds:   1,
	}
}

// commandsRun is what one commands process gave: the commands' output, its own log and the run's result.
type commandsRun struct {
	output, log string
	result      farmwire.RunResult
}

// completedRun runs request through bin's commands mode over runDir, with env on top of the test's environment,
// and returns what the process gave once it has ended.
func completedRun(t *testing.T, bin, runDir string, request farmwire.RunRequest, env ...string) commandsRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), commandsDeadline)
	t.Cleanup(cancel)
	cmd := execkit.CommandContext(ctx, bin, farmwire.FarmCommand, farmserve.CommandsMode, runDir, t.TempDir())
	// The server's runner starts the commands without an enclosing run's marker.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, farmwire.GateProcessEnv+"=")
	}), env...)
	log := &bytes.Buffer{}
	cmd.Stderr = io.MultiWriter(os.Stderr, log)
	// The process gets the request on its standard input, which stays open until it has ended.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	result, resultWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { result.Close() })
	// The process writes the result to its descriptor 3.
	cmd.ExtraFiles = []*os.File{resultWriter}
	err = cmd.Start()
	resultWriter.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			stdin.Close()
			_ = cmd.Wait()
		}
	})

	if err := json.NewEncoder(stdin).Encode(request); err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	read := make(chan error, 1)
	go func() {
		_, err := io.Copy(&encoded, result)
		read <- err
	}()
	output, err := io.ReadAll(stdout)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-read; err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("commands: %v\n%s", err, output)
	}
	run := commandsRun{output: string(output), log: log.String()}
	if err := json.Unmarshal(encoded.Bytes(), &run.result); err != nil {
		t.Fatalf("decode the result %q: %v\n%s", encoded.Bytes(), err, output)
	}
	return run
}

// buildTestdataCommand builds the command in testdata/name to path, as a static binary.
func buildTestdataCommand(t *testing.T, name, path string) {
	t.Helper()
	build := execkit.Command("go", "build", "-o", path, filepath.Join("testdata", name, "main.go"))
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, output)
	}
}

// killExecutablesUnder kills every process whose executable lies under dir.
func killExecutablesUnder(t *testing.T, dir string) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	links, err := filepath.Glob("/proc/[0-9]*/exe")
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		// A process of another user, or one that has ended, has no readable link.
		target, err := os.Readlink(link)
		if err != nil || !strings.HasPrefix(target, resolved+string(filepath.Separator)) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(link))); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// spawnLine returns the last line of log that holds message.
func spawnLine(log, message string) string {
	spawn := ""
	for line := range strings.Lines(log) {
		if strings.Contains(line, message) {
			spawn = line
		}
	}
	return spawn
}

func TestTheCommandsModeRunsTheGatesOwnAttempt(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()
	bin := lymbin.Build(t)

	t.Run("TheSpawnLineNamesTheTierAndNeitherTheTreeNorTheCommand", func(t *testing.T) {
		t.Parallel()
		runDir := newRunDirectory(t, t.TempDir(), "ab12")

		run := completedRun(t, bin, runDir, runRequestOf(runDir, "echo command-marker"), "LYM_LOG_LEVEL=info")

		spawn := spawnLine(run.log, "spawning tier command")
		if !strings.Contains(spawn, "tier1") || strings.Contains(spawn, runDir) || strings.Contains(spawn, "command-marker") {
			t.Errorf("the spawn line = %q; want one that names tier1 and neither the tree nor the command", spawn)
		}
	})

	t.Run("APrebuildBuildsLymWithTheRunsOwnSettings", func(t *testing.T) {
		t.Parallel()
		ramRoot := t.TempDir()
		runDir := newRunDirectory(t, ramRoot, "ab12")
		tree := filepath.Join(runDir, netdirs.FarmRunTreeName)
		// The package imports nothing, since the run's module proxy holds no module.
		if err := os.MkdirAll(filepath.Join(tree, "cmd", "lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		for file, content := range map[string]string{
			"go.mod":          "module farmrun.test\n\ngo 1.22\n",
			"cmd/lym/main.go": "package main\n\nfunc main() {}\n",
		} {
			if err := os.WriteFile(filepath.Join(tree, file), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		goBinary, err := exec.LookPath("go")
		if err != nil {
			t.Fatal(err)
		}
		request := runRequestOf(runDir, `echo "prebuilt=$LYM_PREBUILT_LYM"`)
		request.Prebuild, request.PrebuildParallel, request.Revision = true, 1, "abc123"

		run := completedRun(t, bin, runDir, request, "LYM_LOG_LEVEL=info")

		if run.result.ExitCode != 0 || run.result.Refusal != "" {
			t.Fatalf("run = %+v, output %q; want exit 0 and no refusal", run.result, run.output)
		}
		store := filepath.Join(ramRoot, netdirs.FarmPrebuiltDirName, netdirs.FarmPrebuiltStoreName)
		if want := "prebuilt=" + store + "/lym-"; !strings.HasPrefix(run.output, want) {
			t.Errorf("output = %q; want it to start with %q", run.output, want)
		}
		// Only the run's own settings give the build a cache, since the build's environment holds no HOME.
		if entries, err := os.ReadDir(filepath.Join(ramRoot, netdirs.FarmGoCacheDirName)); err != nil || len(entries) == 0 {
			t.Errorf("the Go cache in the RAM root = %v, %v; want the build's entries", entries, err)
		}
		spawn := spawnLine(run.log, "spawning go build of lym")
		if !strings.Contains(spawn, "tier1") || strings.Contains(spawn, runDir) || strings.Contains(spawn, goBinary) {
			t.Errorf("the build's spawn line = %q; want one that names tier1 and neither the tree nor the go binary", spawn)
		}
	})

	t.Run("TheResultCarriesWhatTheAttemptFound", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// program, when set, names a command under testdata that the row builds into the run's tree as <program>.test.
			program      string
			line         string
			samplePeriod time.Duration
			// guard, when set, turns a guard on in the request.
			guard func(*farmwire.RunRequest)
			// quits names the binary a watchdog line of the output must name, empty for a row that wants no such line.
			quits string
			holds func(farmwire.RunResult) bool
			// skipInsideFarmRun, when set, is why the row cannot judge its code inside a farm run.
			skipInsideFarmRun string
		}{
			// Each guard acts on test binaries alone, which it tells by the .test suffix of the executable,
			// so a copy of the shell under such a name is one.
			{
				name: "AMemoryGuardKill",
				line: `cp "$(command -v sh)" "$TMPDIR/hog.test" && mkfifo "$TMPDIR/hold" && ` +
					`"$TMPDIR/hog.test" -c 'read -r line <>"$TMPDIR/hold"'`,
				guard: func(r *farmwire.RunRequest) { r.MemoryGuarding, r.MemoryQuitBytes = true, 1 },
				holds: func(r farmwire.RunResult) bool {
					// The guard reads the binary's memory and its directory in the tree before it kills it.
					return r.ExitCode != 0 && len(r.GuardKills) == 1 && strings.Contains(r.GuardKills[0].Line, "hog.test") && r.GuardKills[0].Binary == "hog.test" &&
						len(r.MemoryPeaks) == 1 && len(r.MemoryPeaks[0].DirsMB) == 1 && r.MemoryPeaks[0].TreeMB > 0
				},
			},
			{
				name: "ACPUWatchdogQuit",
				// The spinner keeps a thread busy on each processor Go may use.
				program: "busyspin",
				line:    "./busyspin.test",
				// A sample in which the spinner held a core covers the whole busy window.
				// On a loaded machine the CPU time of several samples adds up to it.
				samplePeriod: time.Second,
				guard:        func(r *farmwire.RunRequest) { r.Watching, r.BusyQuitSeconds = true, 1 },
				quits:        "busyspin.test",
				holds: func(r farmwire.RunResult) bool {
					return r.ExitCode != 0 && !r.TimedOut
				},
			},
			{
				name: "AStrayFile",
				line: "echo made >left-behind.txt",
				holds: func(r farmwire.RunResult) bool {
					return r.ExitCode == 0 && strings.Contains(r.StrayFiles, "left-behind.txt")
				},
			},
			{
				name:              "TheProcessCap",
				skipInsideFarmRun: "the farm run's own process cap bounds the processes this row forks, so the cap under test is not the one that ends them",
				// Each process is a forked shell that blocks on a pipe nobody writes.
				// This many separate programs would hold gigabytes before the cap ends them.
				line: `mkfifo "$TMPDIR/hold" && exec 3<>"$TMPDIR/hold" && ` +
					`for i in $(seq 1100); do (read -r line <&3) & done; wait`,
				samplePeriod: 50 * time.Millisecond,
				holds: func(r farmwire.RunResult) bool {
					return r.ExitCode != 0 && strings.Contains(r.ProcessCap, "over the cap of")
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if tt.skipInsideFarmRun != "" {
					farmkit.SkipInsideFarmRun(t, tt.skipInsideFarmRun)
				}
				t.Parallel()
				runDir := newRunDirectory(t, t.TempDir(), "ab12")
				// A row that fails may leave its binary running, which no server is here to end.
				t.Cleanup(func() { killExecutablesUnder(t, runDir) })
				if tt.program != "" {
					buildTestdataCommand(t, tt.program, filepath.Join(runDir, netdirs.FarmRunTreeName, tt.program+".test"))
				}
				request := runRequestOf(runDir, tt.line)
				request.SamplePeriod = tt.samplePeriod
				if tt.guard != nil {
					tt.guard(&request)
				}

				run := completedRun(t, bin, runDir, request)

				if !tt.holds(run.result) {
					t.Errorf("result = %+v\n%s", run.result, run.output)
				}
				if _, quit := gateslot.FindWatchdogQuit(run.output); tt.quits != "" && (!quit || !strings.Contains(run.output, tt.quits)) {
					t.Errorf("output holds no watchdog line naming %s:\n%s", tt.quits, run.output)
				}
			})
		}
	})

	t.Run("AResultTooLargeForAFrameEndsTheRunWithNoResult", func(t *testing.T) {
		t.Parallel()
		farm := farmkit.ConnectFarm(t, lymbin.InstallFarm(t, bin), 1, lymbin.StartFarm, lymbin.FarmServerAt)
		connected, _, err := farmlisten.ReadState(farm.Paths)
		if err != nil {
			t.Fatal(err)
		}
		lease := farmkit.LeaseThrough(t, farm.Paths)
		// The memory guard's line of its kill names the whole test filter of the binary it killed.
		request := farmkit.CommandRequest(lease.Answer().Tree, `cp /bin/sh "$TMPDIR/m.test"; "$TMPDIR/m.test" -c 'sleep 600; true' m -test.run="$(head -c 70000 /dev/zero | tr '\0' a)"`)
		request.TimeoutSeconds, request.GraceSeconds = 600, 5
		request.MemoryGuarding, request.MemoryQuitBytes = true, 1

		got := farmkit.OutcomeOf(t, farmkit.RunOn(lease, request, farmkit.NoTree))

		if got.OK || got.Err != nil {
			t.Errorf("Run() = %+v; want no result and no error", got)
		}
		again := farmkit.OutcomeOf(t, farmkit.RunOn(farmkit.LeaseThrough(t, farm.Paths), farmkit.CommandRequest("/", "true"), farmkit.NoTree))
		record, _, err := farmlisten.ReadState(farm.Paths)
		if err != nil || len(record.Farms) != 1 || !record.Farms[0].Since.Equal(connected.Farms[0].Since) || !again.OK {
			t.Errorf("state = %+v, %v, a later run %+v; want the same connection, which runs on", record, err, again)
		}
	})
}
