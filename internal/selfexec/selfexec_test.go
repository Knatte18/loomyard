// selfexec_test.go pins when a Watcher execs onto a changed binary and when it keeps running.

package selfexec

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// statStep is one scripted stat result.
type statStep struct {
	id  identity
	err error
}

// idOf returns a successful stat result whose identity holds inode.
func idOf(inode uint64) statStep { return statStep{id: identity{inode: inode}} }

var statFailed = statStep{err: errors.New("stat failed")}

// execCall records the arguments of one exec call.
type execCall struct {
	path string
	argv []string
	env  []string
}

// TestWatcher_Check mutates the process-global logger output, so it does not run in parallel.
func TestWatcher_Check(t *testing.T) {
	tiergate.Require(t, 0)
	execFailure := errors.New("exec failed")
	tests := []struct {
		name string
		// steps[0] is the start identity; each later step answers one Check.
		steps []statStep
		// noExec stands for a platform that cannot replace a process.
		noExec   bool
		execErr  error
		wantExec int
		wantWarn int
		// replaced runs the steps through Replaced, and installed through RunsInstalled.
		// wantAnswers is then one answer per call.
		replaced, installed bool
		wantAnswers         []bool
		wantInfo            int
	}{
		{name: "an unchanged identity never execs", steps: []statStep{idOf(1), idOf(1), idOf(1)}},
		{name: "a changed identity seen once never execs", steps: []statStep{idOf(1), idOf(2)}},
		{name: "a changed identity seen on two consecutive checks execs once", steps: []statStep{idOf(1), idOf(2), idOf(2)}, wantExec: 1},
		{name: "a changed identity that flips back before the second check never execs", steps: []statStep{idOf(1), idOf(2), idOf(1), idOf(2)}},
		{name: "a failed stat between two changed checks never execs", steps: []statStep{idOf(1), idOf(2), statFailed, idOf(2)}},
		{name: "a failed exec keeps running and is not called again for that identity", steps: []statStep{idOf(1), idOf(2), idOf(2), idOf(2), idOf(2)}, execErr: execFailure, wantExec: 1, wantWarn: 1},
		{name: "a later different identity after a failed one execs again after two checks", steps: []statStep{idOf(1), idOf(2), idOf(2), idOf(3), idOf(3)}, execErr: execFailure, wantExec: 2, wantWarn: 2},
		{name: "a platform with no exec never execs", noExec: true, steps: []statStep{idOf(1), idOf(2), idOf(2)}},
		{name: "Replaced answers true on the second sighting on a platform with no exec", noExec: true, replaced: true, steps: []statStep{idOf(1), idOf(2), idOf(2)}, wantAnswers: []bool{false, true}, wantInfo: 1},
		{name: "Replaced answers false for an unchanged identity", replaced: true, steps: []statStep{idOf(1), idOf(1), idOf(1)}, wantAnswers: []bool{false, false}},
		{name: "Replaced answers false for a change seen once", replaced: true, steps: []statStep{idOf(1), idOf(2)}, wantAnswers: []bool{false}},
		{name: "Replaced answers true on the second sighting and logs once", replaced: true, steps: []statStep{idOf(1), idOf(2), idOf(2)}, wantAnswers: []bool{false, true}, wantInfo: 1},
		{name: "Replaced answers false when the change flips back", replaced: true, steps: []statStep{idOf(1), idOf(2), idOf(1), idOf(2)}, wantAnswers: []bool{false, false, false}},
		{name: "Replaced answers false when a failed stat separates two changed reads", replaced: true, steps: []statStep{idOf(1), idOf(2), statFailed, idOf(2)}, wantAnswers: []bool{false, false, false}},
		{name: "Replaced answers false when the start stat failed", replaced: true, steps: []statStep{statFailed, idOf(2), idOf(2)}, wantAnswers: []bool{false, false}},
		{name: "RunsInstalled follows each single reading", installed: true, steps: []statStep{idOf(1), idOf(1), idOf(2), statFailed, idOf(1)}, wantAnswers: []bool{true, false, false, true}},
		{name: "RunsInstalled answers false when the start stat failed", installed: true, steps: []statStep{statFailed, idOf(1)}, wantAnswers: []bool{false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.CaptureVerbose(t)
			next := 0
			stat := func(path string) (identity, error) {
				if path != "/bin/self" {
					t.Errorf("stat path = %q, want the recorded path", path)
				}
				step := tt.steps[next]
				next++
				return step.id, step.err
			}
			var calls []execCall
			exec := func(path string, argv, env []string) error {
				calls = append(calls, execCall{path, argv, env})
				return tt.execErr
			}
			w := newWatcher("/bin/self", stat, exec)
			w.noExec = tt.noExec
			var answers []bool
			var beforeCalls int
			var failedErrs []error
			for range tt.steps[1:] {
				if tt.replaced {
					answers = append(answers, w.Replaced())
					continue
				}
				if tt.installed {
					answers = append(answers, w.RunsInstalled())
					continue
				}
				w.CheckWith(func() { beforeCalls++ }, func(err error) { failedErrs = append(failedErrs, err) })
			}
			if !reflect.DeepEqual(answers, tt.wantAnswers) {
				t.Fatalf("answers = %v, want %v", answers, tt.wantAnswers)
			}
			if want := tt.steps[0].err == nil && !tt.noExec; w.CanReexec() != want {
				t.Errorf("CanReexec() = %t; want %t", w.CanReexec(), want)
			}
			if got := strings.Count(buf.String(), "the binary changed on disk"); got != tt.wantInfo+tt.wantExec {
				t.Errorf("changed-binary Info lines = %d, want %d; log:\n%s", got, tt.wantInfo+tt.wantExec, buf.String())
			}
			if len(calls) != tt.wantExec {
				t.Fatalf("exec calls = %d, want %d", len(calls), tt.wantExec)
			}
			for _, call := range calls {
				if call.path != "/bin/self" || !reflect.DeepEqual(call.argv, os.Args) || !reflect.DeepEqual(call.env, os.Environ()) {
					t.Errorf("exec call = %+v, want the recorded path, os.Args and os.Environ()", call)
				}
			}
			if beforeCalls != tt.wantExec {
				t.Errorf("beforeExec calls = %d, want %d", beforeCalls, tt.wantExec)
			}
			if len(failedErrs) != tt.wantWarn {
				t.Errorf("failed calls = %d, want %d", len(failedErrs), tt.wantWarn)
			}
			for _, err := range failedErrs {
				if !errors.Is(err, tt.execErr) {
					t.Errorf("failed error = %v, want the exec's error %v", err, tt.execErr)
				}
			}
			if got := strings.Count(buf.String(), "could not re-exec"); got != tt.wantWarn {
				t.Errorf("exec-failure Warn lines = %d, want %d; log:\n%s", got, tt.wantWarn, buf.String())
			}
		})
	}

	t.Run("Reexec execs an unchanged binary, hands a failed exec to failed, and execs nothing for an unresolved executable", func(t *testing.T) {
		execFailure := errors.New("exec failed")
		reexecs := []struct {
			name       string
			resolved   bool
			execErr    error
			wantExec   int
			wantFailed error
		}{
			{"UnchangedBinary", true, nil, 1, nil},
			{"FailedExec", true, execFailure, 1, execFailure},
			{"UnresolvedExecutable", false, nil, 0, errNoExecutable},
		}
		for _, tt := range reexecs {
			logcapture.CaptureVerbose(t)
			var calls []execCall
			w := &Watcher{}
			if tt.resolved {
				stat := func(string) (identity, error) { return identity{inode: 1}, nil }
				w = newWatcher("/bin/self", stat, func(path string, argv, env []string) error {
					calls = append(calls, execCall{path, argv, env})
					return tt.execErr
				})
			}
			var beforeCalls int
			var failedErr error
			w.Reexec(func() { beforeCalls++ }, func(err error) { failedErr = err })
			if len(calls) != tt.wantExec || beforeCalls != tt.wantExec {
				t.Errorf("%s: exec calls, beforeExec calls = %d, %d; want %d each", tt.name, len(calls), beforeCalls, tt.wantExec)
			}
			for _, call := range calls {
				if call.path != "/bin/self" || !reflect.DeepEqual(call.argv, os.Args) {
					t.Errorf("%s: exec call = %+v; want the recorded path and os.Args", tt.name, call)
				}
			}
			if !errors.Is(failedErr, tt.wantFailed) || (failedErr == nil) != (tt.wantFailed == nil) {
				t.Errorf("%s: failed error = %v; want %v", tt.name, failedErr, tt.wantFailed)
			}
		}
	})

	t.Run("execSelf under go test refuses before it can replace the test binary", func(t *testing.T) {
		err := execSelf("/nonexistent/selfexec-test-binary", os.Args, os.Environ())
		if !errors.Is(err, errUnderTest) {
			t.Fatalf("execSelf error = %v, want errUnderTest", err)
		}
	})
}
