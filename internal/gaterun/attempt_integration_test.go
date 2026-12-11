//go:build !windows

// attempt_integration_test.go drives RunAttempt with shell lines in real repositories and with real go builds.

package gaterun

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cancellingWriter passes what is written to writer and then calls cancel.
type cancellingWriter struct {
	writer io.Writer
	cancel context.CancelFunc
}

// Write implements io.Writer.
func (w cancellingWriter) Write(p []byte) (int, error) {
	defer w.cancel()
	return w.writer.Write(p)
}

func TestRunAttempt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// shellEnv is the commands' environment, without a prebuilt binary the test run itself was handed.
	// It names no user bus either, so each shell starts in place:
	// systemd-run, which would otherwise start it in a scope, rewrites a `$$` in the line.
	shellEnv := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == gateslot.PrebuiltLymEnv || name == "XDG_RUNTIME_DIR" || name == "DBUS_SESSION_BUS_ADDRESS"
	})
	// buildModule writes a module of its own whose cmd/lym is mainSource and returns its root.
	buildModule := func(t *testing.T, mainSource string) string {
		t.Helper()
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "cmd", "lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string]string{"go.mod": "module attemptfixture\n\ngo 1.22\n", "cmd/lym/main.go": mainSource} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}

	const printsStamp = "package main\n\nimport \"fmt\"\n\nvar stamp string\n\nfunc main() { fmt.Print(stamp) }\n"

	tests := []struct {
		name string
		// lines are the shell lines, run in the repository root.
		lines []string
		// dir, when set, is the commands' directory in place of the root.
		dir string
		// mainSource, when set, asks for the prebuild of a module whose cmd/lym it is.
		mainSource string
		// noCommandModule asks for the prebuild of a root with no cmd/lym.
		noCommandModule bool
		buildFlags      []string
		// timeout is the attempt's bound; 0 stands for a minute.
		timeout      time.Duration
		wantExit     int
		wantTimedOut bool
		wantOutput   string
		// wantRefusal lists fragments the refusal holds; none means no refusal.
		wantRefusal []string
		// wantStray lists fragments the stray-file line holds; none means no line.
		wantStray []string
		// wantAbsent names files under the root that no command may have made.
		wantAbsent []string
		// cancelOnOutput has the caller cancel the attempt as the first output arrives.
		cancelOnOutput bool
		// guardKill has the memory guard report a kill as each command ends.
		guardKill bool
		// wantLost is whether the output notes that the prebuilt binary vanished.
		wantLost bool
	}{
		{name: "AFailedCommandThatLostThePrebuiltBinaryNotesIt", lines: []string{`rm "$` + gateslot.PrebuiltLymEnv + `"; exit 1`}, mainSource: printsStamp, wantExit: 1, wantLost: true},
		{name: "CallerCancelEndsTheAttempt", lines: []string{"echo up; sleep 30; echo late", "touch marker"}, cancelOnOutput: true, wantExit: 1, wantOutput: "up\n", wantAbsent: []string{"marker"}},
		{name: "GuardStopRunsNoFurtherCommand", lines: []string{"true", "touch marker"}, guardKill: true, wantAbsent: []string{"marker"}},
		{name: "TwoPassingCommandsRunInOrder", lines: []string{"echo first", "echo second"}, wantOutput: "first\nsecond\n"},
		{name: "FailingCommandStopsTheNext", lines: []string{"exit 3", "touch marker"}, wantExit: 3, wantAbsent: []string{"marker"}},
		{name: "TimeoutKillsTheCommand", lines: []string{"sleep 30"}, timeout: 200 * time.Millisecond, wantExit: 1, wantTimedOut: true},
		{name: "CrashSignalReadsAsItsShellCode", lines: []string{"kill -ABRT $$"}, wantExit: 134},
		{name: "NewFileUnderTheRootIsStray", lines: []string{"echo x > left.txt; echo x > ../beside.txt"}, wantStray: []string{`"left.txt"`}},
		{name: "MissingDirIsARefusal", lines: []string{"echo ran"}, dir: "/nonexistent/attempt", wantRefusal: []string{"could not start the shell for tier1 in /nonexistent/attempt"}},
		{name: "RootWithoutCommandBuildsNothing", lines: []string{`echo "[$` + gateslot.PrebuiltLymEnv + `]"`}, noCommandModule: true, wantOutput: "[]\n"},
		{name: "BrokenBuildRunsNoCommand", lines: []string{"touch marker"}, mainSource: "package main\n\nfunc main() { undefinedName() }\n", wantRefusal: []string{"cannot build lym", "undefinedName"}, wantAbsent: []string{"marker"}},
		{name: "PrebuildCarriesTheBuildFlags", lines: []string{`"$` + gateslot.PrebuiltLymEnv + `"`}, mainSource: printsStamp, buildFlags: []string{"-ldflags=-X main.stamp=caller"}, wantOutput: "caller"},
		{name: "TimeoutDuringThePrebuildIsNoRefusal", lines: []string{"touch marker"}, mainSource: printsStamp, timeout: time.Millisecond, wantExit: 1, wantTimedOut: true, wantAbsent: []string{"marker"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := filepath.Join(t.TempDir(), "repo")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			gitkit.MustRun(t, root, "git", "init")
			dir := root
			if tt.dir != "" {
				dir = tt.dir
			}
			// marker is on every process the row starts, so a survivor is found by it.
			marker := "LYM_ATTEMPT_ROW=" + root
			env := append(slices.Clone(shellEnv), marker)

			attempt := Attempt{
				Tier:       "tier1",
				Guards:     Guards{PipeWaitDelay: DefaultPipeWaitDelay},
				Timeout:    tt.timeout,
				Root:       root,
				GoBinary:   "go",
				Parallel:   1,
				BuildFlags: tt.buildFlags,
			}
			if attempt.Timeout == 0 {
				attempt.Timeout = time.Minute
			}
			if tt.mainSource != "" {
				attempt.BuildRoot = buildModule(t, tt.mainSource)
			}
			if tt.noCommandModule {
				attempt.BuildRoot = t.TempDir()
			}
			for _, line := range tt.lines {
				attempt.Commands = append(attempt.Commands, Command{Line: line, Dir: dir, Env: env})
			}

			if tt.guardKill {
				attempt.Guards.MemoryGuarding = true
				attempt.Guards.MemoryGuard = func(ctx context.Context, _ int) []GuardKill {
					<-ctx.Done()
					return []GuardKill{{Line: "the guard killed a test binary"}}
				}
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var output bytes.Buffer
			sink := io.Writer(&output)
			if tt.cancelOnOutput {
				sink = cancellingWriter{writer: &output, cancel: cancel}
			}
			result := RunAttempt(ctx, attempt, sink)

			if _, lost := gateslot.FindPrebuiltLostNotice(output.String()); lost != tt.wantLost {
				t.Errorf("RunAttempt() output = %q; want the prebuilt-lost notice %t", output.String(), tt.wantLost)
			}
			if got := len(result.Stops.GuardKills) > 0; got != tt.guardKill {
				t.Errorf("RunAttempt() guard kills = %+v; want a kill %t", result.Stops.GuardKills, tt.guardKill)
			}

			if result.ExitCode != tt.wantExit || result.TimedOut != tt.wantTimedOut {
				t.Errorf("RunAttempt() = (exit %d, timed out %t); want (%d, %t); output %q", result.ExitCode, result.TimedOut, tt.wantExit, tt.wantTimedOut, output.String())
			}
			if len(tt.wantRefusal) == 0 && result.Refusal != "" {
				t.Errorf("RunAttempt() refusal = %q; want none", result.Refusal)
			}
			for _, want := range tt.wantRefusal {
				if !strings.Contains(result.Refusal, want) {
					t.Errorf("RunAttempt() refusal = %q; want it to hold %q", result.Refusal, want)
				}
			}
			if len(tt.wantStray) == 0 && result.StrayLine != "" {
				t.Errorf("RunAttempt() stray line = %q; want none", result.StrayLine)
			}
			for _, want := range tt.wantStray {
				if !strings.Contains(result.StrayLine, want) || strings.Contains(result.StrayLine, "beside.txt") {
					t.Errorf("RunAttempt() stray line = %q; want it to name %q and no file beside the root", result.StrayLine, want)
				}
			}
			if tt.wantOutput != "" && output.String() != tt.wantOutput {
				t.Errorf("RunAttempt() output = %q; want %q", output.String(), tt.wantOutput)
			}
			for _, name := range tt.wantAbsent {
				if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
					t.Errorf("stat %s error = %v; want the file never made", name, err)
				}
			}
			survivors, err := proc.PIDsWithEnv(marker)
			if !errors.Is(err, errors.ErrUnsupported) && (err != nil || len(survivors) != 0) {
				t.Errorf("processes of the row after RunAttempt() = (%v, %v); want none", survivors, err)
			}
		})
	}
}
