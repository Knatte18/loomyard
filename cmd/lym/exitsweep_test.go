// exitsweep_test.go covers the exit hook: its arm-gated sweep, its trace sharing and its choice of bounds.
// Every case uses t.TempDir() fixtures and a redirected sink, so nothing arms a cwd-anchored sink.
// The logger's sink directory and output are process-global state, so no test here runs in parallel.

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loggerconfig"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const exitSweepDeadPID = 999999999

// redirectSink points the sink at a fresh temp dir, captures the stderr half, and restores both on cleanup.
func redirectSink(t *testing.T) (dir string, warnings *bytes.Buffer) {
	t.Helper()
	dir = t.TempDir()
	warnings = &bytes.Buffer{}
	logger.SetOutput(warnings)
	logger.SetDurableSinkDir(dir)
	t.Cleanup(func() {
		logger.SetDurableSinkDir("")
		logger.SetOutput(logger.DefaultOutput())
	})
	return dir, warnings
}

// seedAgedDeadTrace writes a dead-pid trace last active 15 days ago and returns its path.
func seedAgedDeadTrace(t *testing.T, dir string) string {
	t.Helper()
	ts := time.Now().Add(-15 * 24 * time.Hour)
	path := filepath.Join(dir, fmt.Sprintf("trace-%s-%016x-%d.log", ts.UTC().Format("20060102T150405Z"), 1, exitSweepDeadPID))
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, ts, ts); err != nil {
		t.Fatalf("Chtimes(%s) = %v", path, err)
	}
	return path
}

// writeLoggerYAML writes content as the logger config file under anchor.
func writeLoggerYAML(t *testing.T, anchor, content string) {
	t.Helper()
	path := loggerconfig.ConfigPath(anchor)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// countFiles returns the number of files in dir whose names match pattern.
func countFiles(t *testing.T, dir, pattern string) int {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatalf("Glob(%s) = %v", pattern, err)
	}
	return len(matches)
}

const invalidLoggerYAML = "trace_retention_count: 0\ntrace_retention_days: 14\n"

func TestNotifyExitAndSweep(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		code       int
		infoRecord bool
		// justSwept makes a due sweep of the directory before the aged trace appears.
		justSwept  bool
		sharedName string
		wantSwept  bool
		// wantOwn and wantShared count this process's own trace files and the shared ones left in the dir.
		wantOwn, wantShared int
	}{
		{name: "zero code without a record does not sweep"},
		{name: "non-zero code arms and sweeps", code: 1, wantSwept: true, wantOwn: 1},
		{name: "zero code after an info record sweeps", infoRecord: true, wantSwept: true, wantOwn: 1},
		{name: "a sweep within the hour is not repeated", code: 1, justSwept: true, wantOwn: 1},
		{name: "a repeated command that succeeds shares its trace", infoRecord: true, sharedName: "batten-step-a", wantSwept: true, wantShared: 1},
		{name: "a repeated command that fails keeps its own trace", code: 1, sharedName: "batten-step-a", wantSwept: true, wantOwn: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := redirectSink(t)
			if tt.justSwept {
				if err := logger.SweepIfDue(dir, logger.DefaultRetentionBounds); err != nil {
					t.Fatalf("SweepIfDue(%s) = %v", dir, err)
				}
			}
			aged := seedAgedDeadTrace(t, dir)
			if tt.infoRecord {
				logger.Info("exit sweep test record")
			}

			notifyExitAndSweep(tt.code, tt.sharedName)

			_, err := os.Stat(aged)
			if tt.wantSwept && !os.IsNotExist(err) {
				t.Errorf("aged trace stat err = %v; want it deleted", err)
			}
			if !tt.wantSwept && err != nil {
				t.Errorf("aged trace = %v; want it to survive with no sweep due", err)
			}
			if got := countFiles(t, dir, fmt.Sprintf("trace-*-%d.log", os.Getpid())); got != tt.wantOwn {
				t.Errorf("dir holds %d trace files of this process; want %d", got, tt.wantOwn)
			}
			if got := countFiles(t, dir, "trace-shared-*.log"); got != tt.wantShared {
				t.Errorf("dir holds %d shared trace files; want %d", got, tt.wantShared)
			}
		})
	}
}

func TestSharedTraceName(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"batten", "step", "--until-stop", "some-slug"}, "batten-step-some-slug"},
		{[]string{"loom", "pusher", "--worktree", "/some/worktree"}, "loom-pusher"},
		{[]string{"fabric", "remote-teardown", "--slug", "some-slug"}, "fabric-remote-teardown"},
		{[]string{"board", "triage", "start", `{"notes":[]}`}, "board-triage-start"},
		{[]string{"board", "intake", "start"}, "board-intake-start"},
		{[]string{"loom", "step"}, ""},
		{[]string{"no-such-command"}, ""},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			root := newRoot()
			if cmd, rest, err := root.Find(tt.args); err == nil {
				if err := cmd.ParseFlags(rest); err != nil {
					t.Fatalf("ParseFlags(%v) = %v", rest, err)
				}
			}
			if got := sharedTraceName(root, tt.args); got != tt.want {
				t.Errorf("sharedTraceName(%v) = %q; want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestExitSweepBounds(t *testing.T) {
	tiergate.Require(t, 0)
	defaults := logger.DefaultRetentionBounds()
	tests := []struct {
		name string
		// yaml is the logger.yaml content written under the anchor; empty writes none.
		yaml       string
		redirected bool
		want       logger.RetentionBounds
		wantWarns  int
	}{
		{"redirected sink ignores the config", invalidLoggerYAML, true, defaults, 0},
		{"valid config wins", "trace_retention_count: 7\ntrace_retention_days: 3\n", false, logger.RetentionBounds{Count: 7, MaxAge: 3 * 24 * time.Hour}, 0},
		{"invalid config warns once and defaults", invalidLoggerYAML, false, defaults, 1},
		{"anchor without _lym defaults silently", "", false, defaults, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, warnings := redirectSink(t)
			anchor := t.TempDir()
			if tt.yaml != "" {
				writeLoggerYAML(t, anchor, tt.yaml)
			} else if _, err := os.Stat(filepath.Join(anchor, lymdirs.LymDirName)); err == nil {
				t.Fatalf("fixture anchor unexpectedly holds %s", lymdirs.LymDirName)
			}

			got := exitSweepBounds(logger.SinkArmState{Armed: true, Redirected: tt.redirected, Dir: t.TempDir(), AnchorPath: anchor})

			if got != tt.want {
				t.Errorf("bounds = %+v; want %+v", got, tt.want)
			}
			if n := strings.Count(warnings.String(), "level=WARN"); n != tt.wantWarns {
				t.Errorf("Warn records = %d; want %d; stderr = %q", n, tt.wantWarns, warnings.String())
			}
			if tt.wantWarns == 0 && warnings.Len() != 0 {
				t.Errorf("stderr = %q; want no Warn", warnings.String())
			}
			if tt.wantWarns > 0 && !strings.Contains(warnings.String(), loggerconfig.ConfigPath(anchor)) {
				t.Errorf("stderr = %q; want it to name %q", warnings.String(), loggerconfig.ConfigPath(anchor))
			}
		})
	}
}
