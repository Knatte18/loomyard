// conclude_test.go tables the decision of what a half of a round returns, over facts built by hand.

package burlerengine

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestConcludeHalf pins the precedence of a half's endings:
// the result shape, the error, the reads still due and the fork audit's answer for each.
func TestConcludeHalf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boom := errors.New("boom")
	writingFork := &shuttleengine.ForkAudit{Forks: []shuttleengine.ForkReport{{TranscriptPath: "t1", ReportReturned: true, WriteCalls: 1}}}
	oneFork := &shuttleengine.ForkAudit{Forks: []shuttleengine.ForkReport{{TranscriptPath: "t1", ReportReturned: true}}, Target: &shuttleengine.ForkTarget{}}
	keepOnly := []conclusionRead{readKeepAssistReports}

	tests := []struct {
		name  string
		facts conclusionFacts
		// want is the conclusion without its error.
		want conclusion
		// wantErr is text the error must contain, empty for no error; wantErrIs lists what it must wrap.
		wantErr   string
		wantErrIs []error
	}{
		{
			name:      "a seat not stopped outranks a chair not started",
			facts:     conclusionFacts{RunErr: boom, SeatNotStopped: true, NotStarted: true},
			want:      conclusion{Shape: shapeShared},
			wantErr:   "boom",
			wantErrIs: []error{ErrHalfNotStopped, boom},
		},
		{
			name:  "a chair not started is no error",
			facts: conclusionFacts{RunErr: boom, NotStarted: true},
			want:  conclusion{Shape: shapeNotStarted},
		},
		{
			name:  "unmet requirements under a fix fan are the twill refusal",
			facts: conclusionFacts{Fix: true, FixFan: true, RunErr: boom, RequirementsUnmet: true},
			want:  conclusion{Shape: shapeEmpty, TwillRefusal: true},
		},
		{
			name:      "a single fixer's unmet requirements keep the shuttle run wrap",
			facts:     conclusionFacts{Fix: true, RunErr: boom, RequirementsUnmet: true},
			want:      conclusion{Shape: shapeEmpty},
			wantErr:   "burler: shuttle run: boom",
			wantErrIs: []error{boom},
		},
		{
			name:      "another run error is wrapped",
			facts:     conclusionFacts{RunErr: boom},
			want:      conclusion{Shape: shapeEmpty},
			wantErr:   "burler: shuttle run: boom",
			wantErrIs: []error{boom},
		},
		{
			name: "a review not done still keeps the assist reports",
			want: conclusion{Shape: shapeShared, Reads: keepOnly},
		},
		{
			name:    "a failed review gate names its reason",
			facts:   conclusionFacts{Done: true, GateFailed: true, GateReason: "spent", GateFindings: "ids uncovered"},
			want:    conclusion{Shape: shapeFull, Reads: keepOnly},
			wantErr: "its review gate failed, so the round has no verdict: spent",
		},
		{
			name:    "a failed review gate with no reason names its findings",
			facts:   conclusionFacts{Done: true, GateFailed: true, GateFindings: "ids uncovered"},
			want:    conclusion{Shape: shapeFull, Reads: keepOnly},
			wantErr: "its review gate failed, so the round has no verdict: ids uncovered",
		},
		{
			name:  "a passing review is accepted after the assist reports",
			facts: conclusionFacts{Done: true},
			want:  conclusion{Shape: shapeFull, Reads: []conclusionRead{readKeepAssistReports, readAcceptReview}},
		},
		{
			name:  "a fix not done reads nothing",
			facts: conclusionFacts{Fix: true},
			want:  conclusion{Shape: shapeShared},
		},
		{
			name:    "a fork violation outranks a failed gate",
			facts:   conclusionFacts{Fix: true, FixFan: true, Done: true, GateFailed: true, Audit: writingFork, LensCount: 1},
			want:    conclusion{Shape: shapeFull, AuditRan: true, Forks: 1, Warnings: []string{"the target was not compared: its git state was not recorded before the forks started"}},
			wantErr: `burler: twill fixer fork "t1" attempted 1 write/edit tool call(s)`,
		},
		{
			name:  "a fork count other than the lens count is a warning",
			facts: conclusionFacts{Fix: true, FixFan: true, Done: true, Audit: oneFork, LensCount: 2},
			want:  conclusion{Shape: shapeFull, AuditRan: true, Forks: 1, Warnings: []string{"twill fixer spawned 1 fork(s) for 2 lens(es)"}, Reads: []conclusionRead{readAcceptedReview}},
		},
		{
			name:  "a missing fork audit is a zero-forks warning",
			facts: conclusionFacts{Fix: true, FixFan: true, Done: true, LensCount: 2},
			want:  conclusion{Shape: shapeFull, AuditRan: true, Warnings: []string{"twill fixer spawned 0 fork(s) for 2 lens(es)"}, Reads: []conclusionRead{readAcceptedReview}},
		},
		{
			name:  "a failed fix gate is no error",
			facts: conclusionFacts{Fix: true, Done: true, GateFailed: true, GateReason: "spent"},
			want:  conclusion{Shape: shapeFull},
		},
		{
			name:  "a passing fix checks the accepted review",
			facts: conclusionFacts{Fix: true, Done: true},
			want:  conclusion{Shape: shapeFull, Reads: []conclusionRead{readAcceptedReview}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := concludeHalf(tt.facts)

			switch {
			case tt.wantErr == "" && got.Err != nil:
				t.Errorf("concludeHalf() error = %v; want nil", got.Err)
			case tt.wantErr != "" && (got.Err == nil || !strings.Contains(got.Err.Error(), tt.wantErr)):
				t.Errorf("concludeHalf() error = %v; want it to contain %q", got.Err, tt.wantErr)
			}
			for _, want := range tt.wantErrIs {
				if !errors.Is(got.Err, want) {
					t.Errorf("concludeHalf() error = %v; want it to wrap %v", got.Err, want)
				}
			}
			got.Err = nil
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("concludeHalf() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
