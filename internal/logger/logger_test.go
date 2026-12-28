// logger_test.go tests how records route to stderr and the durable sink by level and verbosity.
// It also covers the LYM_LOG_LEVEL and LYM_LOG_FILE environment seams and the SetOutput test seam.
// Only TestDefaultOutput_DiscardsUnderGoTest calls t.Parallel.
// Every other test mutates process-global logger state:
// verbosity, the output writer, the durable sink, and LYM_* environment variables.

package logger

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// withCapturedOutput redirects output to a fresh buffer for the test duration.
func withCapturedOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	SetOutput(&buf)
	t.Cleanup(func() {
		SetOutput(originalOut)
	})
	return &buf
}

var originalOut = out

func TestDefaultOutput_DiscardsUnderGoTest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if DefaultOutput() != io.Discard {
		t.Errorf("DefaultOutput() = %v, want io.Discard", DefaultOutput())
	}
	if originalOut != io.Discard {
		t.Errorf("out at package init = %v, want io.Discard", originalOut)
	}
}

func TestLogging_RoutesRecordsByLevelAndVerbosity(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		emit        func(msg string, args ...any)
		verbosity   int
		showInfo    bool
		unarmedSink bool
		wantStderr  bool
		wantDurable bool
	}{
		{name: "debug at default", emit: Debug, verbosity: 0, wantStderr: false, wantDurable: false},
		{name: "debug at -v", emit: Debug, verbosity: 1, wantStderr: false, wantDurable: false},
		{name: "debug at -vv", emit: Debug, verbosity: 2, wantStderr: true, wantDurable: true},
		{name: "info at default", emit: Info, verbosity: 0, wantStderr: false, wantDurable: true},
		{name: "info at -v", emit: Info, verbosity: 1, wantStderr: true, wantDurable: true},
		{name: "info at -vv", emit: Info, verbosity: 2, wantStderr: true, wantDurable: true},
		{name: "warn at default", emit: Warn, verbosity: 0, wantStderr: true, wantDurable: true},
		{name: "warn at -v", emit: Warn, verbosity: 1, wantStderr: true, wantDurable: true},
		{name: "warn at -vv", emit: Warn, verbosity: 2, wantStderr: true, wantDurable: true},
		{name: "warn with unarmed durable sink", emit: Warn, verbosity: 0, unarmedSink: true, wantStderr: true},
		{name: "info at default once info is shown", emit: Info, verbosity: 0, showInfo: true, wantStderr: true, wantDurable: true},
		{name: "debug at -vv once info is shown", emit: Debug, verbosity: 2, showInfo: true, wantStderr: true, wantDurable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.unarmedSink {
				SetDurableSinkDir("")
			} else {
				SetDurableSinkDir(dir)
			}
			buf := withCapturedOutput(t)
			SetVerbosity(tt.verbosity)
			t.Cleanup(func() { SetVerbosity(0) })
			if tt.showInfo {
				ShowInfo()
			}
			wantTrace := "trace=" + TraceID()
			const message = "fan-out check"

			tt.emit(message)

			if tt.wantStderr {
				for _, line := range strings.Split(strings.TrimRight(buf.String(), "\n"), "\n") {
					if !strings.Contains(line, wantTrace) {
						t.Errorf("stderr line = %q; want it to contain %q", line, wantTrace)
					}
				}
				if !strings.Contains(buf.String(), message) {
					t.Errorf("stderr output = %q; want it to contain the message", buf.String())
				}
			} else if buf.Len() != 0 {
				t.Errorf("stderr output = %q; want 0 bytes", buf.String())
			}

			if tt.unarmedSink {
				return
			}
			if !tt.wantDurable {
				if files := listSinkDirFiles(t, dir); len(files) != 0 {
					t.Errorf("listSinkDirFiles(dir) = %v; want no durable sink file", files)
				}
				return
			}
			for _, line := range strings.Split(strings.TrimRight(readSoleSinkFile(t, dir), "\n"), "\n") {
				if !strings.Contains(line, wantTrace) {
					t.Errorf("durable sink line = %q; want it to contain %q", line, wantTrace)
				}
			}
			if !strings.Contains(readSoleSinkFile(t, dir), message) {
				t.Errorf("durable sink content does not contain the message")
			}
		})
	}
}

func TestShortenWarnings_PrintsOneLinePerFaultUntilWholeWarningsReturn(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	SetDurableSinkDir(dir)
	SetOutput(originalOut)
	SetVerbosity(0)
	t.Cleanup(func() {
		SetOutput(originalOut)
		SetDurableSinkDir("")
	})
	var short bytes.Buffer
	assertShort := func(when, want string) {
		t.Helper()
		if got := short.String(); got != want {
			t.Errorf("short form %s = %q; want %q", when, got, want)
		}
		short.Reset()
	}

	// The bubble's clock stands still while this goroutine runs, so no held warning is printed by its delay.
	synctest.Test(t, func(t *testing.T) {
		end := ShortenWarnings(&short)
		Info("not shown")
		Warn("disk is full", "hub", "alpha")
		Warn("disk is full", "hub", "beta")
		end()
		assertShort("after end", "warning: disk is full (hubs alpha and beta); -v prints the whole text\n")

		Warn("clock is off")
		assertShort("once ended", "warning: clock is off; -v prints the whole text\n")

		ShortenWarnings(&short)
		Error("held until the form ends")
		PrintWholeWarnings()
		assertShort("at its end", "error: held until the form ends; -v prints the whole text\n")
		Warn("whole again")
		assertShort("after its end", "")
	})

	redirected := withCapturedOutput(t)
	ShortenWarnings(&short)
	Warn("to the redirected output")
	assertShort("over a redirected output", "")
	if got := redirected.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, "to the redirected output") {
		t.Errorf("redirected output = %q; want the whole record", got)
	}

	durable := readSoleSinkFile(t, dir)
	for _, want := range []string{"not shown", "hub=alpha", "hub=beta", "clock is off", "held until the form ends", "whole again", "to the redirected output"} {
		if !strings.Contains(durable, want) {
			t.Errorf("durable sink = %q; want it to contain %q", durable, want)
		}
	}
}

func TestConfigureFromEnv_LogLevel(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name     string
		level    string
		wantInfo bool
	}{
		{name: "unset leaves the default untouched", level: "", wantInfo: false},
		{name: "info raises the threshold", level: "info", wantInfo: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := withCapturedOutput(t)
			SetVerbosity(0)
			t.Cleanup(func() { SetVerbosity(0) })
			if tt.level == "" {
				t.Setenv("LYM_LOG_LEVEL", "")
				os.Unsetenv("LYM_LOG_LEVEL")
			} else {
				t.Setenv("LYM_LOG_LEVEL", tt.level)
			}

			configureFromEnv()
			Info("info via LYM_LOG_LEVEL")

			if got := strings.Contains(buf.String(), "info via LYM_LOG_LEVEL"); got != tt.wantInfo {
				t.Errorf("Info emitted = %v with LYM_LOG_LEVEL=%q (output %q); want %v", got, tt.level, buf.String(), tt.wantInfo)
			}
		})
	}
}

func TestConfigureFromEnv_LogFileRedirectsOutput(t *testing.T) {
	tiergate.Require(t, 0)
	SetVerbosity(1)
	t.Cleanup(func() {
		SetVerbosity(0)
		SetOutput(originalOut)
	})

	path := t.TempDir() + "/reed-trace.log"
	t.Setenv("LYM_LOG_FILE", path)

	configureFromEnv()
	Warn("warn routed to LYM_LOG_FILE")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read LYM_LOG_FILE: %v", err)
	}
	if !strings.Contains(string(data), "warn routed to LYM_LOG_FILE") {
		t.Errorf("file content = %q; want it to contain the Warn message", string(data))
	}
}

func TestConfigureFromEnv_UnopenableLogFileFallsBackToStderr(t *testing.T) {
	tiergate.Require(t, 0)
	buf := withCapturedOutput(t)
	SetVerbosity(1)
	t.Cleanup(func() { SetVerbosity(0) })

	// A path under a directory that does not exist can never be opened.
	t.Setenv("LYM_LOG_FILE", t.TempDir()+"/no-such-dir/reed-trace.log")

	configureFromEnv()
	Warn("still goes to the captured sink")

	if !strings.Contains(buf.String(), "still goes to the captured sink") {
		t.Errorf("output = %q; want the pre-existing sink to keep receiving log lines when LYM_LOG_FILE cannot be opened", buf.String())
	}
}

//testtiming:keep pins one sink file and one truncation marker under concurrent first writers, which the serial size-cap test does not exercise
func TestWriteDurable_ConcurrentWarnCallsProduceOneFileAndOneTruncationMarker(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	SetDurableSinkDir(dir)
	withCapturedOutput(t)
	SetVerbosity(0)
	t.Cleanup(func() { SetVerbosity(0) })

	const goroutines = 20
	payload := strings.Repeat("x", 512*1024)

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 2; j++ {
				Warn("concurrent warn", "goroutine", n, "iteration", j, "payload", payload)
			}
		}(i)
	}
	wg.Wait()

	files := listSinkDirFiles(t, dir)
	if len(files) != 1 {
		t.Fatalf("listSinkDirFiles(dir) = %v; want exactly one sink file even under concurrent first-write races", files)
	}

	if got := countMarkerLines([]byte(readSoleSinkFile(t, dir))); got != 1 {
		t.Errorf("countMarkerLines(data) = %d; want exactly 1 truncation marker line even under concurrent writers crossing the cap", got)
	}
}
