// runner_integration_linux_test.go drives an installed farm server's runner mode over run directories of its own.
// The runner starts in the namespaces the test-only mode starts a runner in.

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
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/gitstore"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// runnerDeadline bounds a runner that hangs; no passing run comes near it.
const runnerDeadline = 3 * time.Minute

// runnerProcess is one started `lym farm run` and its ends of the process's pipes.
type runnerProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	result *os.File
	// log holds what the runner wrote to its standard error, whole once finish returns.
	log *bytes.Buffer
}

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
	if _, err := gitstore.Run(t.Context(), filepath.Join(runDir, netdirs.FarmRunTreeName), nil, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	return runDir
}

// startRunner starts bin's runner mode over runDir, with env on top of the test's environment.
// The runner starts in the namespaces the test-only mode starts a runner in.
// Cleanup closes the runner's input, which ends it, and waits for it.
func startRunner(t *testing.T, bin, runDir string, env ...string) *runnerProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), runnerDeadline)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, farmwire.FarmCommand, farmserve.RunnerMode, farmserve.StandInsRunnerFlag, runDir)
	cmd.SysProcAttr = farmserve.RunnerAttributes()
	cmd.Env = append(os.Environ(), env...)
	log := &bytes.Buffer{}
	cmd.Stderr = io.MultiWriter(os.Stderr, log)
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
	return &runnerProcess{cmd: cmd, stdin: stdin, stdout: stdout, result: result, log: log}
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
		Tier:      "tier1",
		Toolchain: farmwire.Toolchain{Language: farmwire.LanguageGo},
		Commands: []farmwire.TierCommand{
			{Line: line, Dir: filepath.Join(runDir, netdirs.FarmRunTreeName)},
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
	return startRunner(t, bin, runDir, env...).complete(t, request)
}

// complete sends request to the runner and returns the run's output and its result once the runner ends.
func (r *runnerProcess) complete(t *testing.T, request farmwire.RunRequest) (string, farmwire.RunResult) {
	t.Helper()
	r.send(t, request)
	output, encoded, err := r.finish(t)
	if err != nil {
		t.Fatalf("runner: %v\n%s", err, output)
	}
	var result farmwire.RunResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatalf("decode the result %q: %v\n%s", encoded, err, output)
	}
	return string(output), result
}

// buildTestdataCommand builds the command in testdata/name to path, as a static binary.
func buildTestdataCommand(t *testing.T, name, path string) {
	t.Helper()
	build := exec.Command("go", "build", "-o", path, filepath.Join("testdata", name, "main.go"))
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, output)
	}
}

func TestRunnerMode(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	bin := farmstart.Install(t)

	t.Run("ACommandGetsTheRunsEnvironmentOverTheSentOne", func(t *testing.T) {
		t.Parallel()
		ramRoot := t.TempDir()
		runDir := newRunDirectory(t, ramRoot, "ab12")
		goBinary, err := exec.LookPath("go")
		if err != nil {
			t.Fatal(err)
		}
		// The sent PATH replaces the runner's base PATH, and `env` needs /usr/bin.
		sentPath := filepath.Dir(goBinary) + ":/usr/bin:/bin"
		// The shell's parent is the runner's commands process, whose pid marks the run's processes.
		line := `env; echo "PPID=$PPID"; if [ -e /proc/$$/fd/3 ]; then echo fd3-open; fi; ` +
			`echo "PARENT_MARKS=$(tr '\0' '\n' </proc/$PPID/environ | grep -c '^LYM_GATE_TEST_PID=')"; ` +
			`cat "$LYM_RESULTS_CONFIG_FILE"`
		// The runner's own environment stands in for the caller's session, which no command sees.
		// Its run marker stands in for that of an enclosing run, which the commands process must not carry.
		runner := startRunner(t, bin, runDir, "SESSION_ONLY=1", "LYM_LOG_LEVEL=info", "LYM_GATE_TEST_PID=1")

		request := runRequestOf(runDir, line,
			"HOME=/elsewhere", "GOCACHE=/elsewhere", "LYM_GATE_TEST_PID=1", "SENT_ONLY=kept", "REPLACED=run",
			"GOFLAGS=-count=1 -trimpath", "XDG_RUNTIME_DIR=/run/user/1000", "GOTMPDIR=/elsewhere", "PATH="+sentPath,
			farmwire.JUnitFileEnv+"=/elsewhere", farmwire.ResultsConfigEnv+"=/elsewhere")
		request.ResultsFormat = farmwire.ResultsJUnit
		// The farm writes the results config file beside the JUnit file, its placeholder replaced by that file's path.
		request.ResultsConfig = &farmwire.ResultsConfig{Name: "results.cfg", Text: "RESULTS_CONFIG_JUNIT=" + farmwire.JUnitFilePlaceholder + "\n"}
		// The command's own entries replace the run's, and the run's settings still win over both.
		request.Commands[0].Env = []string{"REPLACED=command", "HOME=/command"}
		output, result := runner.complete(t, request)

		if result.ExitCode != 0 {
			t.Fatalf("run = exit %d, output %q; want exit 0", result.ExitCode, output)
		}
		vars := map[string]string{}
		for entry := range strings.Lines(output) {
			name, value, _ := strings.Cut(strings.TrimSuffix(entry, "\n"), "=")
			vars[name] = value
		}
		home := filepath.Join(runDir, "home")
		moduleCache := filepath.Join(ramRoot, "gomodcache")
		want := map[string]string{
			"HOME":                    home,
			farmwire.JUnitFileEnv:     filepath.Join(runDir, netdirs.FarmRunTmpName, "junit.xml"),
			farmwire.ResultsConfigEnv: filepath.Join(runDir, netdirs.FarmRunTmpName, "results.cfg"),
			"RESULTS_CONFIG_JUNIT":    filepath.Join(runDir, netdirs.FarmRunTmpName, "junit.xml"),
			"XDG_CONFIG_HOME":         filepath.Join(home, ".config"),
			"XDG_CACHE_HOME":          filepath.Join(home, ".cache"),
			"XDG_DATA_HOME":           filepath.Join(home, ".local", "share"),
			"XDG_STATE_HOME":          filepath.Join(home, ".local", "state"),
			"GOENV":                   "off",
			"GOCACHE":                 filepath.Join(ramRoot, "gocache"),
			"GOMODCACHE":              moduleCache,
			"GOPROXY":                 "file://" + filepath.Join(moduleCache, "cache", "download"),
			"GOSUMDB":                 "off",
			"GOTOOLCHAIN":             "local",
			"GOTELEMETRY":             "off",
			"GOFLAGS":                 "-count=1 -trimpath -mod=readonly",
			"PATH":                    sentPath,
			"SHELL":                   "/bin/bash",
			"LANG":                    "C.UTF-8",
			"LYM_GATE_TEST_PID":       vars["PPID"],
			"SENT_ONLY":               "kept",
			"REPLACED":                "command",
			"PARENT_MARKS":            "0",
		}
		for name, value := range want {
			if got, set := vars[name]; !set || got != value {
				t.Errorf("%s = %q (set %t); want %q", name, got, set, value)
			}
		}
		for _, name := range []string{"SESSION_ONLY", "XDG_RUNTIME_DIR", "GOTMPDIR", "fd3-open"} {
			if _, set := vars[name]; set {
				t.Errorf("the command's output holds %s; want none", name)
			}
		}
		if vars["LYM_GATE_TEST_PID"] == "1" {
			t.Errorf("LYM_GATE_TEST_PID = the sent 1; want the run's own marker")
		}
		if under := filepath.Join(runDir, "tmp") + "/"; !strings.HasPrefix(vars["TMPDIR"], under) {
			t.Errorf("TMPDIR = %q; want a path under %s", vars["TMPDIR"], under)
		}
		if under := filepath.Join(runDir, "pool") + "/"; !strings.HasPrefix(vars["LYM_GATE_SLOT"], under) || !strings.HasSuffix(vars["LYM_GATE_SLOT"], ".lock") {
			t.Errorf("LYM_GATE_SLOT = %q; want a lock under %s", vars["LYM_GATE_SLOT"], under)
		}

		if log := runner.log.String(); strings.Contains(log, "SENT_ONLY") {
			t.Errorf("the runner's log holds the command's output:\n%s", log)
		}
	})

	t.Run("TheFilterAndTheCoreLimitBoundEveryCommand", func(t *testing.T) {
		t.Parallel()
		runDir := newRunDirectory(t, t.TempDir(), "ab12")
		buildTestdataCommand(t, "seccompprobe", filepath.Join(runDir, netdirs.FarmRunTreeName, "probe"))
		// /proc/self/limits names the soft and the hard limit in bytes, which `ulimit -c` would round to blocks.
		line := `ulimit -c 0; echo "ulimit=$?"; awk '/^Max core file size/ {print "core=" $5 " " $6}' /proc/self/limits; ./probe`

		output, result := completedRun(t, bin, runDir, runRequestOf(runDir, line))

		ulimitLine, rest, _ := strings.Cut(output, "\n")
		coreLine, probeLines, _ := strings.Cut(rest, "\n")
		wantProbe := "vsock=refused\nio_uring_setup=refused\nprlimit64-with-old=refused\n" +
			"prlimit64-skip=allowed\nprlimit64-read=allowed\n"
		if runtime.GOARCH == "amd64" {
			wantProbe += "x32=refused\n"
		}
		wantProbe += "core-limit-kept=true\n"
		if result.ExitCode != 0 || probeLines != wantProbe {
			t.Errorf("run = exit %d, probe output %q; want exit 0 and %q", result.ExitCode, probeLines, wantProbe)
		}

		t.Run("TheCoreLimitStillReadsOneAfterACommandSetsItToZero", func(t *testing.T) {
			// A shell that ran `ulimit -c 0` may have handed this test a hard limit of 0, which no unprivileged runner raises.
			var own syscall.Rlimit
			if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &own); err != nil {
				t.Fatal(err)
			}
			if own.Max < 1 {
				t.Skip("needs a hard core file size limit of at least 1, which this test's own limit of 0 denies the runner")
			}
			if ulimitLine != "ulimit=0" || coreLine != "core=1 1" {
				t.Errorf("after ulimit -c 0: %q, %q; want ulimit=0 and core=1 1", ulimitLine, coreLine)
			}
		})
	})

	t.Run("TwoRunsUnderOneRAMRootShareTheBuildCache", func(t *testing.T) {
		t.Parallel()
		ramRoot := t.TempDir()
		// build compiles a package with no imports in a run of its own and returns what go printed.
		build := func(name string) string {
			runDir := newRunDirectory(t, ramRoot, name)
			tree := filepath.Join(runDir, netdirs.FarmRunTreeName)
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

	t.Run("AFailingCommandsExitCode", func(t *testing.T) {
		t.Parallel()
		runDir := newRunDirectory(t, t.TempDir(), "ab12")

		output, result := completedRun(t, bin, runDir, runRequestOf(runDir, "exit 7"))

		if !result.Started || result.ExitCode != 7 || result.Refusal != "" {
			t.Errorf("result = %+v; want a started command that exited 7 and no refusal\n%s", result, output)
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

		if !strings.Contains(result.Refusal, "no go program") || !strings.Contains(result.Refusal, empty) {
			t.Errorf("Refusal = %q; want it to name the missing go and the PATH %s", result.Refusal, empty)
		}
		marker := filepath.Join(runDir, netdirs.FarmRunTreeName, "marker")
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
