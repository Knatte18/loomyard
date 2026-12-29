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

	farmFault := gateslot.Unjudged{Cause: gateslot.CauseFarmFault, Named: "tier1 (not run)"}.Line()
	crash := gateslot.Unjudged{Cause: gateslot.CauseRunnerCrash, Named: "tier1 (exit 134, SIGABRT)"}.Line()
	timeout := gateslot.TierTimeoutLine("tier2", 30*time.Minute)
	loneBudget := gateslot.BudgetLine([]string{"example.com/m/slow"}, nil, nil, false)
	loneBudgetBehind := gateslot.BudgetLine([]string{"example.com/m/slow"}, nil, []string{"example.com/m/slow"}, false)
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
		// wantMerges is how often the gate asks for a merge of the parent, which is refused here.
		wantMerges int
	}{
		{name: "a config refusal line is terminal", log: gateslot.Unjudged{Cause: gateslot.CauseConfigRefused, Named: `scope "newer"`}.Line(), exit: "1", farmLimit: time.Hour, wantTerminal: true, wantFindings: `scope "newer"`, wantRuns: 1},
		{name: "a timeout is not terminal", log: timeout, exit: "1", farmLimit: time.Hour, wantFindings: "timed out", wantRuns: 1},
		{name: "a timeout beside a lone budget finding is terminal and named as a timeout", log: timeout + "\n" + loneBudget, exit: "1", farmLimit: time.Hour, wantTerminal: true, wantFindings: "timed out", wantRuns: 1},
		{name: "a lone budget finding behind its baseline asks for the parent's merge", log: loneBudgetBehind, exit: "1", farmLimit: time.Hour, wantTerminal: true, wantFindings: "example.com/m/slow", wantRuns: 1, wantMerges: 1},
		{name: "a runner crash beside such a finding asks for that merge too", log: crash + "\n" + loneBudgetBehind, exit: "134", farmLimit: time.Hour, wantTerminal: true, wantFindings: "tier1 (exit 134, SIGABRT)", wantRuns: 1, wantMerges: 1},
		{name: "a runner crash line is terminal", log: crash, exit: "134", farmLimit: time.Hour, wantTerminal: true, wantFindings: "tier1 (exit 134, SIGABRT)", wantRuns: 1},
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

			merges := 0
			mergeParent := func(context.Context) (string, string, error) {
				merges++
				return "", "the parent stays where it is", nil
			}

			got, err := NewVerifyGate(worktree, worktree, verifyDir, "Code-Burler gate", func() (string, error) { return command, nil }, nil, nil, nil, nil, farmWait, goComments, VerifyBudget{}, mergeParent, false)()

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
			if merges != tt.wantMerges {
				t.Errorf("the gate asked for %d parent merges; want %d", merges, tt.wantMerges)
			}
		})
	}
}
