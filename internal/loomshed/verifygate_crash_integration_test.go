// verifygate_crash_integration_test.go covers the Terminal flag NewVerifyGate sets on a failed verify,
// and its wait for a farm that gives no verdict, over a real scratch repo and real shell processes.

package loomshed

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestVerifyGate_TerminalOnlyWhenNoTestJudgedTheCode(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	farmFault := gateslot.FarmFaultLine("tier1 (not run)")
	tests := []struct {
		name string
		log  string
		exit string
		// farmLimit is the limit of the gate's farm wait.
		farmLimit time.Duration
		// farmBackAfter is the pause after which the command passes, 0 for never.
		farmBackAfter int
		wantPassed    bool
		wantTerminal  bool
		wantFindings  string
		wantWaited    time.Duration
		wantRuns      int
	}{
		{name: "a runner crash line is terminal", log: gateslot.RunnerCrashLine("tier1 (exit 134, SIGABRT)"), exit: "134", farmLimit: time.Hour, wantTerminal: true, wantFindings: "tier1 (exit 134, SIGABRT)", wantRuns: 1},
		{name: "a missing toolchain line is terminal", log: "lym gate test: missing toolchain: build of rust (exit 127, cargo not found); way forward: install it", exit: "127", farmLimit: time.Hour, wantTerminal: true, wantFindings: "build of rust (exit 127, cargo not found)", wantRuns: 1},
		{name: "a gate call that ended on its own error is terminal", log: `{"error":"the farm on septim takes no run of this hub","ok":false}`, exit: "1", farmLimit: time.Hour, wantTerminal: true, wantFindings: "the farm on septim takes no run of this hub", wantRuns: 1},
		{name: "a gate call that refused its scope is not terminal", log: `{"error":"no such package","ok":false,"scope_refused":true}`, exit: "1", farmLimit: time.Hour, wantFindings: "no such package", wantRuns: 1},
		{name: "a plain failure is not terminal", log: "FAIL", exit: "3", farmLimit: time.Hour, wantFindings: "exit code 3", wantRuns: 1},
		{name: "a farm that takes runs again within the limit is waited out", log: farmFault, exit: "1", farmLimit: time.Hour, farmBackAfter: 2, wantPassed: true, wantWaited: 6 * time.Minute, wantRuns: 3},
		{name: "a farm that gives no verdict past the limit is terminal", log: farmFault, exit: "1", farmLimit: 5 * time.Minute, wantTerminal: true, wantFindings: "tier1 (not run)", wantWaited: 5 * time.Minute, wantRuns: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree, verifyDir, told := newScratchRepo(t), t.TempDir(), t.TempDir()
			logPath, exitCodePath := filepath.Join(told, "gate.log"), filepath.Join(told, "exit-code")
			filekit.Write(t, logPath, tt.log+"\n")
			filekit.Write(t, exitCodePath, tt.exit)
			command := "cat '" + filepath.ToSlash(logPath) + "'; exit $(cat '" + filepath.ToSlash(exitCodePath) + "')"
			pauses := 0
			farmWait := &verifytree.FarmWait{Limit: tt.farmLimit, Sleep: func(context.Context, time.Duration) error {
				if pauses++; pauses == tt.farmBackAfter {
					filekit.Write(t, exitCodePath, "0")
				}
				return nil
			}}

			got, err := NewVerifyGate(worktree, worktree, verifyDir, "Code-Burler gate", func() (string, error) { return command, nil }, nil, nil, nil, nil, farmWait, goComments, VerifyBudget{}, nil, false)()

			if err != nil {
				t.Fatalf("gate() error = %v; want nil", err)
			}
			if got.Passed != tt.wantPassed || got.Terminal != tt.wantTerminal || got.Waited != tt.wantWaited {
				t.Errorf("gate() = passed %v, terminal %v, waited %s; want %v, %v, %s", got.Passed, got.Terminal, got.Waited, tt.wantPassed, tt.wantTerminal, tt.wantWaited)
			}
			if !strings.Contains(got.Findings, tt.wantFindings) {
				t.Errorf("gate() findings = %q; want %q in them", got.Findings, tt.wantFindings)
			}
			if runs := len(verifyLogs(t, verifyDir)); runs != tt.wantRuns {
				t.Errorf("the command ran %d times; want %d", runs, tt.wantRuns)
			}
		})
	}
}
