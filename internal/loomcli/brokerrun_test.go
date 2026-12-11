// brokerrun_test.go covers the hidden broker-run verb's record of a result for a run that ends before its kind runs.

package loomcli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestWebsterRunResult_RecordsTheGateVerdict asserts that a webster run records its gate's verdict in its result.
// A run with no gate records none.
func TestWebsterRunResult_RecordsTheGateVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		gate *shuttleengine.GateOutcome
		want string
	}{
		{"NoGate", nil, ""},
		{"GatePassed", &shuttleengine.GateOutcome{Passed: true}, "pass"},
		{"GateFailed", &shuttleengine.GateOutcome{Passed: false}, "fail"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := websterRunResult(websterengine.RunResult{Outcome: "done", Gate: tt.gate}, []byte(`{}`))
			if got.GateVerdict != tt.want {
				t.Errorf("websterRunResult(gate %v).GateVerdict = %q; want %q", tt.gate, got.GateVerdict, tt.want)
			}
			if got.Outcome != "done" {
				t.Errorf("websterRunResult().Outcome = %q; want %q", got.Outcome, "done")
			}
		})
	}
}

// TestBrokerRunCmd_RecordsAResultForEveryEnd asserts that the runner writes a failed result naming the cause.
// It does so whenever the run ends before its kind runs.
// So a joined caller never reads a run that ended with no result.
// It does not run in parallel since it sets XDG_STATE_HOME.
func TestBrokerRunCmd_RecordsAResultForEveryEnd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	tests := []struct {
		name      string
		writeRun  func(t *testing.T, dir string)
		wantInErr string
	}{
		{
			name: "UnresolvedWorktree",
			writeRun: func(t *testing.T, dir string) {
				request := strandbroker.RunRequest{Worktree: "no-such-worktree", Hub: filepath.Join(t.TempDir(), "no-such-hub")}
				if err := strandbroker.WriteRunRequest(dir, request, ""); err != nil {
					t.Fatalf("WriteRunRequest: %v", err)
				}
			},
			wantInErr: `"no-such-worktree"`,
		},
		{
			name:      "MissingRequest",
			writeRun:  func(t *testing.T, dir string) {},
			wantInErr: "holds no request",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.writeRun(t, dir)

			var out bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), t.TempDir(), &out, []string{strandbroker.RunnerVerb, dir}); code != 0 {
				t.Fatalf("loom %s exit = %d, output %q; want 0 once the result is written", strandbroker.RunnerVerb, code, out.String())
			}
			result, found, err := strandbroker.ReadRunResult(dir)
			if err != nil || !found {
				t.Fatalf("ReadRunResult() = found %v, err %v; want a recorded result", found, err)
			}
			if result.Outcome != "failed" {
				t.Errorf("result.Outcome = %q; want %q", result.Outcome, "failed")
			}
			if !strings.Contains(result.Error, tt.wantInErr) {
				t.Errorf("result.Error = %q; want it to contain %q", result.Error, tt.wantInErr)
			}
		})
	}
}
