// main_integration_test.go tests the lym root against real git repos:
// module dispatch, trace files, the exit sweep, fabric's seams and the pause gate.
// Its tests run at tier1 per the Test Tier Purity Invariant.

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunDispatchesToBoard(t *testing.T) {
	// Not parallel, nor are its steps: it chdirs, which is process-global state.
	tiergate.Require(t, 1)
	t.Setenv("BOARD_SKIP_GIT", "1")
	cwd := t.TempDir()

	// The run resolves its working directory only inside a git repo.
	gitkit.Git(t, cwd, "init")

	// The board config is the hub's: the hub is cwd's parent.
	boardDir := fabriclayout.BoardDir(filepath.Dir(cwd))
	configDir := configengine.ConfigDir(boardDir)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("failed to create hub board config dir: %v", err)
	}
	configPath := configengine.ConfigFile(boardDir, "board")
	// The board config must be template-complete.
	// The board data dir is paths-owned, so the template keys are board.readme and board.design_prefix.
	boardConfig := "readme: Home.md\ndesign_prefix: proposal-\n"
	if err := os.WriteFile(configPath, []byte(boardConfig), 0o644); err != nil {
		t.Fatalf("failed to write hub board.yaml: %v", err)
	}
	t.Chdir(cwd)

	// The steps share the one repo and board config and are independent of each other.
	t.Run("a succeeding board command exits 0 with an ok envelope", func(t *testing.T) {
		var out bytes.Buffer
		code := run([]string{"board", "rerender"}, &out, &out)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d; output: %s", code, out.String())
		}

		envelope.RequireOK(t, out.String())
	})

	t.Run("a failing board command propagates exit 1 with an error envelope", func(t *testing.T) {
		var out bytes.Buffer
		code := run([]string{"board", "remove", `{"slug":"nope"}`}, &out, &out)
		if code != 1 {
			t.Fatalf("expected exit 1 from failing board command, got %d; output: %s", code, out.String())
		}
		if !strings.Contains(out.String(), `"ok":false`) {
			t.Fatalf("expected error JSON on out, got %q", out.String())
		}
	})
}

// traceFilenamePattern matches the durable sink's trace-file naming: "trace-<UTC timestamp>-<TraceID>-<PID>.log".
var traceFilenamePattern = regexp.MustCompile(`^trace-\d{8}T\d{6}Z-[0-9a-f]{16}-\d+\.log$`)

func TestRootHookWritesTraceFileOnNonZeroExit(t *testing.T) {
	tiergate.Require(t, 1)
	lymExe := lymbin.Build(t)

	// The spawned process resolves its working directory only inside a git repo.
	cwd := t.TempDir()
	gitkit.Git(t, cwd, "init")

	// The durable sink's cwd-anchored fallback may arm only in a worktree lym owns, which the _lym tree marks.
	lymDir := filepath.Join(cwd, lymdirs.LymDirName)
	if err := os.MkdirAll(lymDir, 0o755); err != nil {
		t.Fatalf("failed to create _lym: %v", err)
	}

	cmd := execkit.Command(lymExe, "bogus-subcommand")
	cmd.Dir = cwd
	out, runErr := cmd.CombinedOutput()

	var exitErr *exec.ExitError
	if runErr == nil {
		t.Fatalf("expected lym bogus-subcommand to exit non-zero, got exit 0; output: %s", out)
	}
	if !errors.As(runErr, &exitErr) {
		t.Fatalf("expected an *exec.ExitError from lym bogus-subcommand, got %v; output: %s", runErr, out)
	}
	if exitErr.ExitCode() == 0 {
		t.Fatalf("expected a non-zero exit code from lym bogus-subcommand, got 0; output: %s", out)
	}

	logsDir := filepath.Join(cwd, ".lym", "logs")
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v; lym output: %s", logsDir, err, out)
	}

	var traceFile string
	for _, entry := range entries {
		if traceFilenamePattern.MatchString(entry.Name()) {
			traceFile = entry.Name()
			break
		}
	}
	if traceFile == "" {
		names := make([]string, len(entries))
		for i, entry := range entries {
			names[i] = entry.Name()
		}
		t.Fatalf("no file in %q matches %s; found: %v", logsDir, traceFilenamePattern, names)
	}

	content, err := os.ReadFile(filepath.Join(logsDir, traceFile))
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", traceFile, err)
	}
	firstLine := strings.SplitN(string(content), "\n", 2)[0]
	if !strings.Contains(firstLine, "bogus-subcommand") {
		t.Errorf("trace file header line = %q; want it to name the spawned command %q", firstLine, "bogus-subcommand")
	}
	if !strings.Contains(firstLine, "trace=") {
		t.Errorf("trace file header line = %q; want a trace= field naming the trace ID", firstLine)
	}
}

func TestRunDispatchesToConfigReconcile(t *testing.T) {
	tiergate.Require(t, 1)
	// config reconcile needs a git repo with a _lym/config.
	cwd := t.TempDir()

	gitkit.Git(t, cwd, "init")

	lymDir := filepath.Join(cwd, lymdirs.LymDirName)
	if err := os.MkdirAll(lymDir, 0o755); err != nil {
		t.Fatalf("failed to create _lym: %v", err)
	}
	configDir := configengine.ConfigDir(cwd)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("failed to create _lym/config: %v", err)
	}
	t.Chdir(cwd)

	var out bytes.Buffer
	code := run([]string{"config", "reconcile"}, &out, &out)
	if code != 0 {
		t.Fatalf("expected exit 0 for config reconcile, got %d; output: %s", code, out.String())
	}

	envelope.RequireOK(t, out.String())
}

// exitSweepFixture is a git repo that carries _lym/, so the cwd-anchored sink may arm.
// It also holds a .lym/logs directory pre-seeded with dead-pid traces.
type exitSweepFixture struct {
	cwd    string
	logs   string
	seeded []string // file names, newest mtime first
}

// newExitSweepFixture returns a fixture with dead-pid traces whose mtimes are staggered by whole days.
// It has a logger.yaml holding loggerYAML only when loggerYAML is non-empty.
func newExitSweepFixture(t *testing.T, loggerYAML string) exitSweepFixture {
	t.Helper()
	cwd := t.TempDir()
	gitkit.Git(t, cwd, "init")
	if err := os.MkdirAll(configengine.ConfigDir(cwd), 0o755); err != nil {
		t.Fatalf("failed to create _lym/config: %v", err)
	}
	if loggerYAML != "" {
		if err := os.WriteFile(configengine.ConfigFile(cwd, "logger"), []byte(loggerYAML), 0o644); err != nil {
			t.Fatalf("failed to write logger.yaml: %v", err)
		}
	}
	logs := filepath.Join(cwd, ".lym", "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatalf("failed to create logs dir: %v", err)
	}
	fx := exitSweepFixture{cwd: cwd, logs: logs}
	for i := 1; i <= 4; i++ {
		mtime := time.Now().Add(-time.Duration(i) * 24 * time.Hour)
		name := fmt.Sprintf("trace-%s-%016x-999999999.log", mtime.UTC().Format("20060102T150405Z"), i)
		path := filepath.Join(logs, name)
		if err := os.WriteFile(path, []byte("seeded"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatalf("Chtimes(%s) = %v", path, err)
		}
		fx.seeded = append(fx.seeded, name)
	}
	return fx
}

// run executes lym in the fixture and returns its exit code and combined output.
func (fx exitSweepFixture) run(t *testing.T, lymExe string, args ...string) (int, string) {
	t.Helper()
	out, code, err := lymbin.Run(lymExe, fx.cwd, time.Minute, args...)
	if err != nil {
		t.Fatalf("lym %v: %v", args, err)
	}
	return code, out
}

// logNames lists the names of the trace files in the fixture's logs directory.
func (fx exitSweepFixture) logNames(t *testing.T) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(fx.logs)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", fx.logs, err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		if traceFilenamePattern.MatchString(e.Name()) {
			names[e.Name()] = true
		}
	}
	return names
}

func TestExitSweep_ConfiguredCountKeepsNewestSeededTraces(t *testing.T) {
	tiergate.Require(t, 1)
	lymExe := lymbin.Build(t)
	fx := newExitSweepFixture(t, "trace_retention_count: 2\ntrace_retention_days: 14\n")

	code, out := fx.run(t, lymExe, "bogus-subcommand")
	if code == 0 {
		t.Fatalf("expected non-zero exit; output: %s", out)
	}

	names := fx.logNames(t)
	if len(names) != 3 {
		t.Fatalf("logs dir holds %v; want this process's own trace plus two seeded", names)
	}
	for _, kept := range fx.seeded[:2] {
		if !names[kept] {
			t.Errorf("newest seeded trace %s was deleted; logs: %v", kept, names)
		}
	}
	for _, gone := range fx.seeded[2:] {
		if names[gone] {
			t.Errorf("older seeded trace %s survived; logs: %v", gone, names)
		}
	}
}

func TestExitSweep_InvalidConfigWarnsAndKeepsExitCode(t *testing.T) {
	tiergate.Require(t, 1)
	lymExe := lymbin.Build(t)
	baseline := newExitSweepFixture(t, "")
	wantCode, _ := baseline.run(t, lymExe, "bogus-subcommand")

	fx := newExitSweepFixture(t, "trace_retention_count: 0\ntrace_retention_days: 14\n")
	code, out := fx.run(t, lymExe, "bogus-subcommand")

	if code != wantCode {
		t.Errorf("exit code = %d; want %d (the code without any logger.yaml)", code, wantCode)
	}
	warns := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "logger.yaml") && strings.Contains(line, "trace_retention_count") {
			warns++
		}
	}
	if warns != 1 {
		t.Errorf("Warn lines naming logger.yaml and trace_retention_count = %d; want 1; output: %s", warns, out)
	}
	names := fx.logNames(t)
	for _, seeded := range fx.seeded {
		if !names[seeded] {
			t.Errorf("seeded trace %s was deleted under the default bounds; logs: %v", seeded, names)
		}
	}
}

func TestExitSweep_QuietZeroExitNeitherArmsNorSweeps(t *testing.T) {
	tiergate.Require(t, 1)
	lymExe := lymbin.Build(t)
	for name, loggerYAML := range map[string]string{
		"absent":  "",
		"invalid": "trace_retention_count: 0\ntrace_retention_days: 14\n",
	} {
		t.Run(name, func(t *testing.T) {
			fx := newExitSweepFixture(t, loggerYAML)

			code, out := fx.run(t, lymExe, "--help")
			if code != 0 {
				t.Fatalf("lym --help exit code = %d; output: %s", code, out)
			}
			if strings.Contains(out, "level=WARN") {
				t.Errorf("output carries a Warn; want none: %s", out)
			}
			names := fx.logNames(t)
			if len(names) != len(fx.seeded) {
				t.Errorf("logs dir holds %v; want exactly the seeded traces", names)
			}
			for _, seeded := range fx.seeded {
				if !names[seeded] {
					t.Errorf("seeded trace %s missing; logs: %v", seeded, names)
				}
			}
		})
	}
}

func TestBinary_RunsFabricVerbsWithTheSeamsInstalled(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// Only the binary installs the seams, since the root skips the installs in a test process.
	lymExe := lymbin.Build(t)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// A verb's stencil seed pass can commit to the board and start its detached pusher.
	testmain.KillPushersOnCleanup(t, hub.Path)
	runFabric := func(verb string) string {
		t.Helper()
		// A strand's name would make the binary refuse the verb as an agent's own.
		out, code, err := lymbin.RunWithEnv(lymExe, hub.PrimeWorktree(), []string{agentname.StrandNameEnv + "="}, time.Minute, "fabric", verb)
		if err != nil || code != 0 {
			t.Fatalf("lym fabric %s = exit %d, %v; output: %s", verb, code, err, out)
		}
		return out
	}

	// The binary carries no build channel, so in a hub of no test run a read-only verb works and writes nothing.
	tip := gitkit.RevParse(t, hub.BoardDir(), "HEAD")
	status := gitkit.GitStatusPorcelain(t, hub.BoardDir())
	out, code, err := lymbin.RunWithEnv(lymExe, hub.PrimeWorktree(), []string{lymtemp.TestHubsEnv + "=", agentname.StrandNameEnv + "="}, time.Minute, "loom", "lint-comments")
	if err != nil || code != 0 {
		t.Fatalf("lym loom lint-comments of an unstamped build = exit %d, %v; output: %s", code, err, out)
	}
	if got := gitkit.RevParse(t, hub.BoardDir(), "HEAD"); got != tip {
		t.Errorf("board head after an unstamped build's lint = %s; want %s", got, tip)
	}
	if got := gitkit.GitStatusPorcelain(t, hub.BoardDir()); got != status {
		t.Errorf("board changes after an unstamped build's lint = %q; want %q", got, status)
	}
	instructions := filepath.Join(hub.PrimeWorktree(), "CLAUDE.local.md")
	if _, err := os.Stat(instructions); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat %s after an unstamped build's lint = %v; want it absent", instructions, err)
	}

	// A pull refuses a process with no run-records paths.
	if out := runFabric("pull"); strings.Contains(out, "run_record_paths") {
		t.Errorf("lym fabric pull printed a run_record_paths refusal; output: %s", out)
	}

	workspace := fabricengine.HubWorkspacePath(hub.Location)
	if err := os.Remove(workspace); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// A reconcile writes the workspace file only through an installed builder, which alone adds its tasks.
	out = runFabric("reconcile")
	content, err := os.ReadFile(workspace)
	if err != nil {
		t.Fatalf("read the workspace file after reconcile: %v; output: %s", err, out)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(content, &members); err != nil {
		t.Fatalf("parse %s: %v", workspace, err)
	}
	if _, found := members["tasks"]; !found {
		t.Errorf("workspace file holds no tasks member; content: %s", content)
	}
}

func TestInstallPauseGate_HoldsOnlyARunsOwnVerbs(t *testing.T) {
	// Not parallel, nor are its rows: it installs a process-global gate and sets the environment.
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")
	t.Setenv(pauserecord.RunProcessEnv, "")
	sentinel := pauserecord.Geometry{RecordPath: filepath.Join(t.TempDir(), pauserecord.RecordFileName)}
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{Geometry: sentinel}))

	tests := []struct {
		args        []string
		wantCovered bool
	}{
		{[]string{"board", "get"}, false},
		{[]string{"machine", "name"}, false},
		{[]string{"beam", "start"}, false},
		{[]string{"loom", "step"}, true},
		{[]string{"beam", "dobby"}, true},
	}
	root := newRoot()
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, "_"), func(t *testing.T) {
			t.Setenv(pauserecord.RunProcessEnv, "")
			hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			geometry, err := hubgeom.PauseGeometry(hub.Location)
			if err != nil {
				t.Fatal(err)
			}
			hubEntry := pauserecord.Entry{Scope: pauserecord.ScopeHub, Caller: "EXTERNAL", PausedAt: time.Now()}
			if _, err := pauserecord.Update(geometry.RecordPath, time.Now(), func(r *pauserecord.Record) error {
				r.Live = []pauserecord.Entry{hubEntry}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			cmd, _, err := root.Find(tt.args)
			if err != nil {
				t.Fatalf("Find(%q): %v", tt.args, err)
			}
			cmd.SetContext(lymcwd.WithCwd(t.Context(), hub.PrimeWorktree()))

			installPauseGate(cmd)

			if got := pauserecord.GateCovered(); got != tt.wantCovered {
				t.Errorf("GateCovered() after installPauseGate(%q) = %v; want %v", tt.args, got, tt.wantCovered)
			}
		})
	}
}
