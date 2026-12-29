// remove_test.go covers what `lym fabric remove` does with the pair for each origin reconcile, over fake seams:
// the ordinary removal, the local one that leaves origin alone, or none at all.

package fabriccli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRemover(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entry := func(state fabriclayout.EntryState, branches ...fabriclayout.BranchOutcome) fabriclayout.OriginReport {
		return fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "s", State: state}}, Branches: branches}
	}
	ownedElsewhere := &pairteardown.Request{Slug: "s", Force: true, DiscardSubmoduleWork: true, Local: true, Verdict: fabriclayout.EntryOwnedElsewhere, RefuseWhenBusy: true}
	ended := &pairteardown.Request{Slug: "s", Force: true, DiscardSubmoduleWork: true, Local: true, Verdict: fabriclayout.EntryEnded, RefuseWhenBusy: true}

	tests := []struct {
		name         string
		gone         bool
		report       fabriclayout.OriginReport
		reconcileErr error
		local        localReading
		// wantRequest is the request the teardown saw; nil when it was never called.
		wantRequest *pairteardown.Request
		wantErr     string
	}{
		{
			name:   "AnActivePairIsRemovedRemoteTooUnlessItIsBusy",
			report: entry(fabriclayout.EntryActive),
			wantRequest: &pairteardown.Request{
				Slug: "s", Force: true, DiscardSubmoduleWork: true, Remote: true, QuietWait: pairteardown.RemoveQuietWait, RefuseWhenBusy: true, QuietAtQuestion: true,
			},
		},
		{
			name:        "APairOwnedElsewhereIsRemovedHereOnly",
			report:      entry(fabriclayout.EntryOwnedElsewhere),
			wantRequest: ownedElsewhere,
		},
		{
			name:        "AGoneWorktreeTheLocalBoardGivesAnotherOwnerIsRemovedHereOnly",
			gone:        true,
			local:       localReading{ownedElsewhere: true},
			wantRequest: ownedElsewhere,
		},
		{
			name:        "AnEndedRunsPairIsRemovedHereOnly",
			report:      entry(fabriclayout.EntryEnded),
			wantRequest: ended,
		},
		{
			name:        "AGoneWorktreeTheLocalBoardReadsDoneIsRemovedHereOnly",
			gone:        true,
			local:       localReading{done: true},
			wantRequest: ended,
		},
		{
			name:         "AFailedReconcileRemovesNothing",
			reconcileErr: errors.New("origin exploded"),
			wantErr:      "origin exploded",
		},
		{
			name: "ADivergedBranchBehindAGoneAndABusyOneRemovesNothing",
			report: entry(fabriclayout.EntryStopped,
				fabriclayout.BranchOutcome{Repo: "code", Slug: "s", State: fabriclayout.BranchGone, WayForward: "WF-GONE"},
				fabriclayout.BranchOutcome{Repo: "bolt", State: fabriclayout.BranchBusy, WayForward: "WF-BUSY"},
				fabriclayout.BranchOutcome{Repo: "records", Slug: "s", State: fabriclayout.BranchDiverged, WayForward: "WF-DIVERGED"},
			),
			wantErr: "WF-DIVERGED",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var seen *pairteardown.Request
			r := remover{
				exemptAll: func() func() { return func() {} },
				gone:      func(string) (bool, error) { return tt.gone, nil },
				reconcile: func(string) (fabriclayout.OriginReport, error) { return tt.report, tt.reconcileErr },
				local:     func(string) (localReading, error) { return tt.local, nil },
				teardown: func(_ context.Context, req pairteardown.Request) (pairteardown.Result, error) {
					seen = &req
					return pairteardown.Result{}, nil
				},
			}

			_, err := r.run(context.Background(), "s", true, true)

			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("run() error = %v; want %q", err, tt.wantErr)
			}
			if !reflect.DeepEqual(seen, tt.wantRequest) {
				t.Errorf("teardown request = %+v; want %+v", seen, tt.wantRequest)
			}
		})
	}
}
