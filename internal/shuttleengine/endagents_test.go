// endagents_test.go covers the clearing of a directory's agents over hand-written run records and a reed double.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEndAgentsUnder_StopsEndedAgentsAndRefusesARunningOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	live := []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}
	tests := []struct {
		name        string
		outcome     string
		strands     []reedengine.StrandStatus
		elsewhere   bool
		statusErr   error
		wantRemoved string
		wantErr     error
		unreadable  bool
	}{
		{name: "RunningAgentRefuses", outcome: runOutcomeRunning, strands: live, wantErr: ErrAgentLives},
		{name: "EndedRunsLiveAgentIsStopped", outcome: "timeout", strands: live, wantRemoved: "strand-1"},
		{name: "DeadAgentIsLeft", outcome: runOutcomeRunning, strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1"}}},
		{name: "UntrackedAgentIsLeft", outcome: runOutcomeRunning},
		{name: "AgentOfASiblingDirectoryIsLeft", outcome: runOutcomeRunning, strands: live, elsewhere: true},
		{name: "UnansweredStatusRefuses", outcome: "timeout", statusErr: errReedDown, wantErr: errReedDown},
		{name: "UnreadableRecordRefuses", outcome: runOutcomeRunning, strands: live, unreadable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: tt.strands}}, StatusErr: tt.statusErr}
			fx := newFixture(t, reed, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
			segment := filepath.Join(fx.RunRoot, "reviews", "code")
			output := filepath.Join(segment, "round-1", "judge", "verdict.md")
			if tt.elsewhere {
				output = filepath.Join(segment+"-2", "round-1", "judge", "verdict.md")
			}
			seedAttachRun(t, fx.RunRoot, "run-1", seedAttachRunOpts{
				strandGUID: "strand-1", outputFiles: []string{output}, outcome: tt.outcome, includeOutcome: true,
			})

			runDir := filepath.Join(fx.RunRoot, "run-1")
			if tt.unreadable {
				if err := os.WriteFile(filepath.Join(runDir, runStateFileName), []byte("{"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			err := fx.Runner.EndAgentsUnder(segment)
			switch {
			case tt.unreadable:
				if err == nil || !strings.Contains(err.Error(), runDir) {
					t.Errorf("EndAgentsUnder() = %v; want an error naming %s", err, runDir)
				}
			case !errors.Is(err, tt.wantErr):
				t.Errorf("EndAgentsUnder() = %v; want %v", err, tt.wantErr)
			}
			var removed []string
			for _, call := range reed.RemoveStrandCalls {
				removed = append(removed, call.GUID)
			}
			if got := strings.Join(removed, ","); got != tt.wantRemoved {
				t.Errorf("removed strands = %q; want %q", got, tt.wantRemoved)
			}
		})
	}
}

// errReedDown is the scripted failure of a reed that does not answer.
var errReedDown = errors.New("reed down")
