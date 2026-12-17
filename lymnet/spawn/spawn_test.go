package spawn_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"

	"github.com/Knatte18/lymnet/spawn"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestAStartedChildIsWaitedOnOrAdopted(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	// The test binary refuses a positional argument with exit 2.
	start := func() *exec.Cmd {
		t.Helper()
		cmd := spawn.Command(context.Background(), os.Args[0], "positional")
		if err := spawn.Start(cmd, "self"); err != nil {
			t.Fatalf("Start() = %v; want nil", err)
		}
		return cmd
	}

	waited := start()
	first, firstOK := spawn.StartTime(waited.Process.Pid)
	second, secondOK := spawn.StartTime(waited.Process.Pid)
	if !firstOK || !secondOK || first == "" || first != second {
		t.Errorf("StartTime() of a child = %q, %v then %q, %v; want one value twice", first, firstOK, second, secondOK)
	}
	err := spawn.Wait(waited, "self")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit != err || exit.ExitCode() != 2 {
		t.Errorf("Wait() = %v; want an unwrapped exit status 2", err)
	}
	if got, ok := spawn.StartTime(waited.Process.Pid); ok {
		t.Errorf("StartTime() of a waited child = %q, true; want false", got)
	}

	left := start()
	pids, err := spawn.AdoptChildren()
	if err != nil || !slices.Contains(pids, left.Process.Pid) {
		t.Errorf("AdoptChildren() = %v, %v; want the pid %d", pids, err, left.Process.Pid)
	}
}

// Not parallel: the test sets the process-wide log function.
func TestRunLogsTheStartAndTheEnd(t *testing.T) {
	tiercheck.Require(t, 1)
	var lines []map[string]any
	spawn.SetLog(func(_ string, args ...any) {
		fields := map[string]any{}
		for i := 0; i+1 < len(args); i += 2 {
			fields[args[i].(string)] = args[i+1]
		}
		lines = append(lines, fields)
	})
	t.Cleanup(func() { spawn.SetLog(func(string, ...any) {}) })

	// The test binary runs no test with the first arguments and refuses the second with exit 2.
	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"Success", []string{"-test.run=^$"}, 0},
		{"Refused", []string{"positional"}, 2},
	}
	for _, tt := range tests {
		lines = nil
		err := spawn.Run(spawn.Command(context.Background(), os.Args[0], tt.args...), "self")
		var exit *exec.ExitError
		if tt.wantExit == 0 && err != nil {
			t.Errorf("%s: Run() = %v; want nil", tt.name, err)
		}
		if tt.wantExit != 0 && (!errors.As(err, &exit) || exit != err || exit.ExitCode() != tt.wantExit) {
			t.Errorf("%s: Run() = %v; want an unwrapped exit status %d", tt.name, err, tt.wantExit)
		}
		if len(lines) != 2 {
			t.Fatalf("%s: logged %d lines; want a start and an end line", tt.name, len(lines))
		}
		for i, fields := range lines {
			if fields["what"] != "self" || fields["program"] != os.Args[0] {
				t.Errorf("%s: line %d = %v; want what %q and program %q", tt.name, i, fields, "self", os.Args[0])
			}
		}
		if lines[1]["error"] != err {
			t.Errorf("%s: end line error = %v; want %v", tt.name, lines[1]["error"], err)
		}
	}

	if !spawn.IsBusy(fmt.Errorf("start: %w", syscall.ETXTBSY)) {
		t.Error("IsBusy(wrapped ETXTBSY) = false; want true")
	}
	if spawn.IsBusy(syscall.ENOENT) {
		t.Error("IsBusy(ENOENT) = true; want false")
	}
}
