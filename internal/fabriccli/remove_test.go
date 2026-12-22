// remove_test.go covers the remover's wiring over fake seams.
// It pins the gate exemption around the call order.
// It also pins the request the verdict hands the teardown and the settling of a pair already gone.
// And it pins that a refused read stops the removal before the teardown.

package fabriccli

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRemover(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ordinary := pairteardown.Request{Slug: "s", Force: true, Remote: true, QuietWait: pairteardown.RemoveQuietWait, RefuseWhenBusy: true, QuietAtQuestion: true}
	endedReport := fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "s", State: fabriclayout.EntryEnded}}}
	nothingLeft := fmt.Errorf("%w: nothing of %q remains", fabricengine.ErrPairNotFound, "s")

	tests := []struct {
		name   string
		gone   bool
		report fabriclayout.OriginReport
		// reconcileErr and localErr are the errors of the two reads that come before the teardown.
		reconcileErr, localErr error
		// teardownErr is the teardown's error.
		teardownErr error
		// settled and settleErr are what the settling of a pending-teardown record answers.
		settled   bool
		settleErr error
		// wantCalls are the seam calls between the exemption and its restore, in order.
		wantCalls []string
		// wantRequest is the request the teardown saw.
		wantRequest  pairteardown.Request
		wantErr      string
		wantRemoteBy string
		// wantSteps are the removal's steps; nil leaves them unchecked.
		wantSteps []string
	}{
		{
			name:        "NothingLeftWithAPendingRecordSettlesIt",
			gone:        true,
			teardownErr: nothingLeft,
			settled:     true,
			wantCalls:   []string{"gone", "local", "teardown", "settle"},
			wantRequest: ordinary,
			wantSteps:   []string{fabriclayout.RemoveStepPendingTeardown},
		},
		{
			name:        "NothingLeftWithNoPendingRecordIsRefusedAsPairNotFound",
			gone:        true,
			teardownErr: nothingLeft,
			wantCalls:   []string{"gone", "local", "teardown", "settle"},
			wantRequest: ordinary,
			wantErr:     "nothing of \"s\" remains",
		},
		{
			name:        "AFailedSettlingNamesTheRerun",
			gone:        true,
			teardownErr: nothingLeft,
			settleErr:   errors.New("tag push refused"),
			wantCalls:   []string{"gone", "local", "teardown", "settle"},
			wantRequest: ordinary,
			wantErr:     "tag push refused; fix the cause it names, then run lym fabric remove s --remote again",
		},
		{
			name:         "EndedVerdictRunsTheLocalRequestAndNamesTheDroppedRemote",
			report:       endedReport,
			wantCalls:    []string{"gone", "reconcile", "teardown"},
			wantRequest:  pairteardown.Request{Slug: "s", Force: true, Local: true, Verdict: fabriclayout.EntryEnded, RefuseWhenBusy: true},
			wantRemoteBy: "the origin reconcile read the entry ended, so the removal was local and --remote was dropped",
		},
		{
			name:         "ReconcileErrorRefusesWithNoTeardown",
			reconcileErr: errors.New("reconcile exploded"),
			wantCalls:    []string{"gone", "reconcile"},
			wantErr:      "reconcile exploded",
		},
		{
			name:      "LocalReadErrorRefusesWithNoTeardown",
			gone:      true,
			localErr:  errors.New("board unreadable"),
			wantCalls: []string{"gone", "local"},
			wantErr:   "board unreadable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var calls []string
			var seen pairteardown.Request
			r := remover{
				exemptAll: func() func() {
					calls = append(calls, "exempt")
					return func() { calls = append(calls, "restore") }
				},
				gone: func(string) (bool, error) {
					calls = append(calls, "gone")
					return tt.gone, nil
				},
				reconcile: func(string) (fabriclayout.OriginReport, error) {
					calls = append(calls, "reconcile")
					return tt.report, tt.reconcileErr
				},
				local: func(string) (localReading, error) {
					calls = append(calls, "local")
					return localReading{}, tt.localErr
				},
				teardown: func(_ context.Context, req pairteardown.Request) (pairteardown.Result, error) {
					calls = append(calls, "teardown")
					seen = req
					return pairteardown.Result{}, tt.teardownErr
				},
				settle: func(_, rerun string) (fabriclayout.RemoveResult, bool, error) {
					calls = append(calls, "settle")
					if want := "lym fabric remove s --remote"; rerun != want {
						t.Errorf("settle re-run = %q, want %q", rerun, want)
					}
					var settledResult fabriclayout.RemoveResult
					if tt.settled {
						settledResult.Steps = []string{fabriclayout.RemoveStepPendingTeardown}
					}
					return settledResult, tt.settled, tt.settleErr
				},
			}

			res, err := r.run(context.Background(), "s", true, true)

			wantCalls := append(append([]string{"exempt"}, tt.wantCalls...), "restore")
			if strings.Join(calls, ",") != strings.Join(wantCalls, ",") {
				t.Errorf("calls = %v, want %v", calls, wantCalls)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("run() error = %v, want one containing %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Errorf("run() error = %v, want none", err)
			}
			if !reflect.DeepEqual(seen, tt.wantRequest) {
				t.Errorf("teardown request = %+v, want %+v", seen, tt.wantRequest)
			}
			if got := res.Removal.RemoteSkippedReason; got != tt.wantRemoteBy {
				t.Errorf("RemoteSkippedReason = %q, want %q", got, tt.wantRemoteBy)
			}
			if tt.wantSteps != nil && !reflect.DeepEqual(res.Removal.Steps, tt.wantSteps) {
				t.Errorf("Steps = %v, want %v", res.Removal.Steps, tt.wantSteps)
			}
		})
	}
}
