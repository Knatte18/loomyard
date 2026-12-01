// runner_integration_linux_test.go drives the built farm server's runner mode over run directories of its own.
// The runner starts in the namespaces the non-root mode starts a runner in.

package farmserve_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runnerDeadline bounds a runner that hangs; no passing run comes near it.
const runnerDeadline = 3 * time.Minute

// runnerProcess is one started `lymfarm run` and its ends of the process's pipes.
type runnerProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	result *os.File
}

// newRunDirectory lays out a run directory under ramRoot, with a git repository as its tree.
func newRunDirectory(t *testing.T, ramRoot, name string) string {
	t.Helper()
	runDir := filepath.Join(ramRoot, name)
	for _, child := range []string{
		lymdirs.FarmRunTreeName, lymdirs.FarmRunPoolName, lymdirs.FarmRunHomeName, lymdirs.FarmRunTmpName,
	} {
		if err := os.MkdirAll(filepath.Join(runDir, child), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gitkit.Git(t, filepath.Join(runDir, lymdirs.FarmRunTreeName), "init", "-q")
	return runDir
}

// startRunner starts bin's runner mode over runDir, with env on top of the test's environment.
// The runner starts in the namespaces the non-root mode starts a runner in.
// Cleanup closes the runner's input, which ends it, and waits for it.
func startRunner(t *testing.T, bin, runDir string, env ...string) *runnerProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), runnerDeadline)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, farmserve.RunnerMode, runDir)
	cmd.SysProcAttr = farmserve.RunnerAttributes()
	cmd.Env = append(os.Environ(), env...)
	cmd.Stderr = os.Stderr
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
	return &runnerProcess{cmd: cmd, stdin: stdin, stdout: stdout, result: result}
}

// send writes request to the runner's input and leaves the input open.
func (r *runnerProcess) send(t *testing.T, request farmwire.RunRequest) {
	t.Helper()
	if err := json.NewEncoder(r.stdin).Encode(request); err != nil {
		t.Fatal(err)
	}
}

// finish reads the runner's output and result to their ends and waits for it.
func (r *runnerProcess) finish(t *testing.T) (output, result []byte, waitErr error) {
	t.Helper()
	var resultBytes bytes.Buffer
	read := make(chan error, 1)
	go func() {
		_, err := io.Copy(&resultBytes, r.result)
		read <- err
	}()
	output, err := io.ReadAll(r.stdout)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-read; err != nil {
		t.Fatal(err)
	}
	waitErr = r.cmd.Wait()
	return output, resultBytes.Bytes(), waitErr
}

// runRequestOf returns the request of one command with line in the tree of runDir, sent with env.
func runRequestOf(runDir, line string, env ...string) farmwire.RunRequest {
	return farmwire.RunRequest{
		Tier: "tier1",
		Commands: []farmwire.TierCommand{
			{Line: line, Dir: filepath.Join(runDir, lymdirs.FarmRunTreeName)},
		},
		Env:            env,
		PipeWaitDelay:  10 * time.Second,
		TimeoutSeconds: int(runnerDeadline / time.Second),
		GraceSeconds:   1,
	}
}

// completedRun runs request through a runner over runDir and returns its output and its result.
func completedRun(t *testing.T, bin, runDir string, request farmwire.RunRequest, env ...string) (string, farmwire.RunResult) {
	t.Helper()
	runner := startRunner(t, bin, runDir, env...)
	runner.send(t, request)
	output, encoded, err := runner.finish(t)
	if err != nil {
		t.Fatalf("runner: %v\n%s", err, output)
	}
	var result farmwire.RunResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatalf("decode the result %q: %v\n%s", encoded, err, output)
	}
	return string(output), result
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

func TestRunnerMode(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.BuildFarm(t)

	t.Run("ACommandGetsTheRunsEnvironmentOverTheSentOne", func(t *testing.T) {
		t.Parallel()
		ramRoot := t.TempDir()
		runDir := newRunDirectory(t, ramRoot, "ab12")
		// The shell's parent is the runner's commands process, whose pid marks the run's processes.
		line := `printf '%s\n' "$HOME" "$TMPDIR" "$GOCACHE" "$GOMODCACHE" "$PATH" "$GOENV" ` +
			`"$LYM_GATE_TEST_PID" "$PPID" "$LYM_GATE_SLOT" "$SENT_ONLY"; if [ -e /proc/$$/fd/3 ]; then echo fd3-open; fi`

		output, result := completedRun(t, bin, runDir, runRequestOf(runDir, line,
			"HOME=/elsewhere", "GOCACHE=/elsewhere", "PATH=/elsewhere", "LYM_GATE_TEST_PID=1", "SENT_ONLY=kept"))

		got := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
		if result.ExitCode != 0 || len(got) != 10 {
			t.Fatalf("run = exit %d, output %q; want exit 0 and ten lines", result.ExitCode, output)
		}
		want := map[int]string{
			0: filepath.Join(runDir, "home"),
			2: filepath.Join(ramRoot, "gocache"),
			3: filepath.Join(ramRoot, "gomodcache"),
			4: os.Getenv("PATH"),
			5: "off",
			6: got[7],
			9: "kept",
		}
		for line, value := range want {
			if got[line] != value {
				t.Errorf("output line %d = %q; want %q", line, got[line], value)
			}
		}
		if under := filepath.Join(runDir, "tmp") + "/"; !strings.HasPrefix(got[1], under) {
			t.Errorf("TMPDIR = %q; want a path under %s", got[1], under)
		}
		if under := filepath.Join(runDir, "pool") + "/"; !strings.HasPrefix(got[8], under) || !strings.HasSuffix(got[8], ".lock") {
			t.Errorf("LYM_GATE_SLOT = %q; want a lock under %s", got[8], under)
		}
	})

	t.Run("TwoRunsUnderOneRAMRootShareTheBuildCache", func(t *testing.T) {
		t.Parallel()
		ramRoot := t.TempDir()
		// build compiles a package with no imports in a run of its own and returns what go printed.
		build := func(name string) string {
			runDir := newRunDirectory(t, ramRoot, name)
			tree := filepath.Join(runDir, lymdirs.FarmRunTreeName)
			for file, content := range map[string]string{
				"go.mod": "module farmrun.test\n\ngo 1.22\n",
				"two.go": "package two\n\nfunc Two() int { return 2 }\n",
			} {
				if err := os.WriteFile(filepath.Join(tree, file), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			output, result := completedRun(t, bin, runDir, runRequestOf(runDir, "go build -trimpath -x ."))
			if result.ExitCode != 0 {
				t.Fatalf("build in %s = exit %d\n%s", name, result.ExitCode, output)
			}
			return output
		}

		first, second := build("ab12"), build("cd34")

		const compileStep = "/compile -o "
		if !strings.Contains(first, compileStep) {
			t.Errorf("first build ran no compile step:\n%s", first)
		}
		if strings.Contains(second, compileStep) {
			t.Errorf("second build ran a compile step:\n%s", second)
		}
	})

	t.Run("TheResultCarriesWhatTheAttemptFound", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name         string
			line         string
			samplePeriod time.Duration
			// guard, when set, turns a guard on in the request.
			guard func(*farmwire.RunRequest)
			// quits names the binary a watchdog line of the output must name, empty for a row that wants no such line.
			quits string
			holds func(farmwire.RunResult) bool
		}{
			// Each guard acts on test binaries alone, which it tells by the .test suffix of the executable,
			// so a copy of the shell under such a name is one.
			{
				name: "AMemoryGuardKill",
				line: `cp "$(command -v sh)" "$TMPDIR/hog.test" && mkfifo "$TMPDIR/hold" && ` +
					`"$TMPDIR/hog.test" -c 'read -r line <>"$TMPDIR/hold"'`,
				guard: func(r *farmwire.RunRequest) { r.MemoryGuarding, r.MemoryQuitBytes = true, 1 },
				holds: func(r farmwire.RunResult) bool {
					return r.ExitCode != 0 && len(r.GuardKills) == 1 && strings.Contains(r.GuardKills[0].Line, "hog.test")
				},
			},
			{
				name: "ACPUWatchdogQuit",
				line: `cp "$(command -v sh)" "$TMPDIR/busy.test" && "$TMPDIR/busy.test" -c 'while :; do :; done'`,
				// One sample then covers the whole busy window, so any one in which the loop got its core quits it.
				samplePeriod: time.Second,
				guard:        func(r *farmwire.RunRequest) { r.Watching, r.BusyQuitSeconds = true, 1 },
				quits:        "busy.test",
				holds: func(r farmwire.RunResult) bool {
					return r.ExitCode != 0 && !r.TimedOut
				},
			},
			{
				name: "AFailingCommandsExitCode",
				line: "exit 7",
				holds: func(r farmwire.RunResult) bool {
					return r.Started && r.ExitCode == 7 && r.Refusal == ""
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
				name: "TheProcessCap",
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
				t.Parallel()
				runDir := newRunDirectory(t, t.TempDir(), "ab12")
				// A row that fails may leave its binary running, which no server is here to end.
				t.Cleanup(func() { killExecutablesUnder(t, runDir) })
				request := runRequestOf(runDir, tt.line)
				request.SamplePeriod = tt.samplePeriod
				if tt.guard != nil {
					tt.guard(&request)
				}

				output, result := completedRun(t, bin, runDir, request)

				if !tt.holds(result) {
					t.Errorf("result = %+v\n%s", result, output)
				}
				if _, quit := gateslot.FindWatchdogQuit(output); tt.quits != "" && (!quit || !strings.Contains(output, tt.quits)) {
					t.Errorf("output holds no watchdog line naming %s:\n%s", tt.quits, output)
				}
			})
		}
	})

	t.Run("ClosedInputEndsTheCommandsAndWritesNoResult", func(t *testing.T) {
		t.Parallel()
		runDir := newRunDirectory(t, t.TempDir(), "ab12")
		runner := startRunner(t, bin, runDir)
		// The sleep runs under a path of its own, by which the test finds it in its process table.
		runner.send(t, runRequestOf(runDir,
			`cp "$(command -v sh)" "$TMPDIR/held" && echo "$TMPDIR/held" && "$TMPDIR/held" -c 'sleep 600; true' & wait`))
		stdout := bufio.NewReader(runner.stdout)
		line, err := stdout.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		held := farmserve.StartedAs(strings.TrimSpace(line))
		runner.stdout = io.NopCloser(stdout)
		farmserve.WaitUntil(t, "the sleep's start", func() bool { return len(farmkit.ProcessesWhere(t, held)) > 0 })

		runner.stdin.Close()
		output, result, err := runner.finish(t)

		if err != nil || len(result) != 0 {
			t.Errorf("runner = %v, result %q; want exit 0 and no result\n%s", err, result, output)
		}
		// The runner's end ends its PID namespace, so nothing of the run outlives the wait for it.
		if pids := farmkit.ProcessesWhere(t, held); len(pids) != 0 {
			t.Errorf("the command's sleep, pids %v, still runs", pids)
		}
	})

	t.Run("TheInitReapsAnOrphanOfTheCommand", func(t *testing.T) {
		t.Parallel()
		runDir := newRunDirectory(t, t.TempDir(), "ab12")
		// The subshell ends at once, so the inner shell is an orphan the runner's init adopts.
		// A zombie keeps its /proc entry, so the entry's end shows the init reaped it.
		line := `(sh -c 'echo $$ >"$TMPDIR/orphan"' &); until [ -s "$TMPDIR/orphan" ]; do :; done; ` +
			`pid=$(cat "$TMPDIR/orphan"); tries=0; ` +
			`while [ -e "/proc/$pid" ] && [ $tries -lt 200 ]; do tries=$((tries + 1)); sleep 0.05; done; ` +
			`if [ -e "/proc/$pid" ]; then echo orphan=left; else echo orphan=reaped; fi`

		output, result := completedRun(t, bin, runDir, runRequestOf(runDir, line))

		if result.ExitCode != 0 || strings.TrimSpace(output) != "orphan=reaped" {
			t.Errorf("run = exit %d, output %q; want exit 0 and orphan=reaped", result.ExitCode, output)
		}
	})

	t.Run("AMachineWithNoGoRefusesBeforeRunningAnything", func(t *testing.T) {
		t.Parallel()
		runDir := newRunDirectory(t, t.TempDir(), "ab12")
		empty := t.TempDir()

		_, result := completedRun(t, bin, runDir, runRequestOf(runDir, "echo made >marker"), "PATH="+empty)

		if !strings.Contains(result.Refusal, "no go binary") || !strings.Contains(result.Refusal, empty) {
			t.Errorf("Refusal = %q; want it to name the missing go and the PATH %s", result.Refusal, empty)
		}
		marker := filepath.Join(runDir, lymdirs.FarmRunTreeName, "marker")
		if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of the command's marker = %v; want no such file", err)
		}
	})

	t.Run("ARequestThatDoesNotDecodeExits1WithNoResult", func(t *testing.T) {
		t.Parallel()
		runner := startRunner(t, bin, newRunDirectory(t, t.TempDir(), "ab12"))
		if _, err := io.WriteString(runner.stdin, "{"); err != nil {
			t.Fatal(err)
		}
		runner.stdin.Close()

		_, result, err := runner.finish(t)

		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(result) != 0 {
			t.Errorf("runner = %v, result %q; want exit 1 and no result", err, result)
		}
	})
}
