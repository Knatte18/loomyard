// describereview_test.go — tier0 unit tests for the Describe table's reviewer seat.

package landingshed

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDescribeTable_ReviewerSeat(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		cfg        Config
		wantModel  string
		wantSkip   string
		wantEffort string
		// wantLeadTimeout is the lead's own limit; zero leaves it the table's.
		wantLeadTimeout                   time.Duration
		wantReviewTimeout, wantTableLimit time.Duration
	}{
		{
			name:              "AConfiguredReviewerRunsOnItsOwnModel",
			cfg:               Config{Describe: "claude:sonnet[effort=high]", DescribeTimeoutMin: 30, DescribeReview: "claude:opus[effort=medium]", DescribeReviewTimeoutMin: 12},
			wantModel:         "opus",
			wantEffort:        "medium",
			wantLeadTimeout:   42 * time.Minute,
			wantReviewTimeout: 42 * time.Minute,
			wantTableLimit:    30 * time.Minute,
		},
		{
			name:              "AnEmptyReviewerKeyKeepsTheReviewerFromStarting",
			cfg:               Config{Describe: "claude:sonnet[effort=high]", DescribeTimeoutMin: 30, DescribeReviewTimeoutMin: 12},
			wantModel:         "sonnet",
			wantEffort:        "high",
			wantSkip:          "landing.describe_review is empty, so no reviewer runs",
			wantReviewTimeout: 42 * time.Minute,
			wantTableLimit:    30 * time.Minute,
		},
		{
			name:       "AnUnsetWriterBudgetLeavesBothRunsTheShuttleDefault",
			cfg:        Config{Describe: "claude:sonnet[effort=high]", DescribeReview: "claude:opus[effort=medium]", DescribeReviewTimeoutMin: 12},
			wantModel:  "opus",
			wantEffort: "medium",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := newDescribeInputs(t)
			table, err := DescribeTable(in, tt.cfg, modelspec.Registry{})
			if err != nil {
				t.Fatalf("DescribeTable() = _, %v; want nil error", err)
			}
			if err := table.Validate(in.StencilsDir, ""); err != nil {
				t.Fatalf("table.Validate() = %v; want nil", err)
			}
			requireDescribeLead(t, table, in.DescriptionPath)

			reviewer := table.Seats[1]
			wantReport := "/x/.lym/landing/describe-review/describe-review.md"
			wantMarker := "/x/.lym/landing/describe-review/describe-review.end"
			wantReady := "/x/.lym/landing/describe-review/describe-review.ready"
			if !reviewer.Assistant || reviewer.EndMarker != wantMarker || !slices.Equal(reviewer.Outputs, []string{wantReport}) || reviewer.Values["ready_path"] != wantReady {
				t.Errorf("reviewer assistant/marker/outputs/ready = %v/%q/%v/%q; want true/%q/[%s]/%q", reviewer.Assistant, reviewer.EndMarker, reviewer.Outputs, reviewer.Values["ready_path"], wantMarker, wantReport, wantReady)
			}
			if reviewer.Stencil != "landing-template-describe-review" || reviewer.Timeout != tt.wantReviewTimeout {
				t.Errorf("reviewer stencil/timeout = %q/%v; want landing-template-describe-review and %v", reviewer.Stencil, reviewer.Timeout, tt.wantReviewTimeout)
			}
			if len(reviewer.Gate) != 1 || reviewer.Gate[0].Name != "Describe-Review-Report" {
				t.Errorf("reviewer gate = %+v; want the one Describe-Review-Report entry", reviewer.Gate)
			}
			if lead := table.Chair(); lead.Timeout != tt.wantLeadTimeout || table.Timeout != tt.wantTableLimit {
				t.Errorf("lead timeout, table timeout = %v, %v; want %v, %v", lead.Timeout, table.Timeout, tt.wantLeadTimeout, tt.wantTableLimit)
			}
			if reviewer.Model != tt.wantModel || reviewer.Effort != tt.wantEffort || reviewer.SkipReason != tt.wantSkip {
				t.Errorf("reviewer model/effort/skip = %q/%q/%q; want %q/%q/%q", reviewer.Model, reviewer.Effort, reviewer.SkipReason, tt.wantModel, tt.wantEffort, tt.wantSkip)
			}
			if !slices.Contains(table.Chair().Inputs, wantReport) {
				t.Errorf("lead inputs = %v; want them to hold the reviewer's report %s", table.Chair().Inputs, wantReport)
			}
			if len(table.Gate) != 1 || table.Gate[0].Name != "Describe-Review" || !table.Gate[0].PassOnCap || table.Gate[0].Final == nil {
				t.Errorf("table gate = %+v; want the one Describe-Review entry, passing on its cap, with a Final closure", table.Gate)
			}
		})
	}
}
