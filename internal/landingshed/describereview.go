// describereview.go builds the Describe session's reviewer, an assistant seat that reviews the change description.
// It also builds the writer's gate entry over that review.

package landingshed

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/reviewseat"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// describeReviewStencilName is the registered name of the Describe reviewer's prompt.
const describeReviewStencilName = "landing-template-describe-review"

// DescribeReviewSeatName is the name of the Describe table's reviewer seat; its strand role is describe-review.
const DescribeReviewSeatName = "review"

// describeReviewStem names the review's files inside the told review directory.
const describeReviewStem = "describe-review"

// The first line of the reviewer's report: its verdict on the description.
const (
	DescribeReviewApproved = "# Describe review: approved"
	DescribeReviewFindings = "# Describe review: findings"
)

// describeReviewGateName labels the writer's gate entry that waits on the reviewer and hands it its findings.
const describeReviewGateName = "Describe-Review"

// describeReviewPreamble opens the findings the writer is handed.
const describeReviewPreamble = "A reviewer read your change description against the diff and the scope and reports the findings below. " +
	"Weigh each against the diff, fix the description where a finding holds, run lym loom validate-description again, and end your turn."

// ResetDescribeReview removes what an earlier Describe session recorded about its review,
// so a table started fresh releases its reviewer again and may send findings again.
// A table with no reviewer seat, and a record already absent, are no error.
func ResetDescribeReview(table seatengine.Table) error {
	return reviewseat.ResetTable(table, DescribeReviewSeatName, describeReviewStem)
}

// describeReviewSeat returns the reviewer seat of the Describe table:
// an assistant that writes its report at files.Report.
// It runs on landing.describe_review's model.
// Its budget is the sum of landing.describe_timeout_min and landing.describe_review_timeout_min.
// The first is there because its run covers its wait for the description.
// A writer that finishes within the first therefore leaves the review at least the second.
// A landing.describe_timeout_min below 1 is the budget as it stands, with nothing added.
// An empty landing.describe_review keeps it from starting, on the writer's model, with its end marker naming the key;
// writer is the writer's model choice.
// Its gate refuses a report whose first line is no verdict line.
func describeReviewSeat(cfg Config, reg modelspec.Registry, writer shuttleengine.ModelChoice, files reviewseat.Files) (seatengine.Seat, error) {
	// Zero asks for the shuttle's default and a negative value is refused at the start, so neither is added to.
	budgetMin := cfg.DescribeTimeoutMin
	if budgetMin > 0 {
		budgetMin += cfg.DescribeReviewTimeoutMin
	}
	verdicts := reviewseat.Verdicts{Approved: DescribeReviewApproved, Findings: DescribeReviewFindings}
	seat := seatengine.Seat{
		Name:        DescribeReviewSeatName,
		Stencil:     describeReviewStencilName,
		ModelChoice: writer,
		Outputs:     []string{files.Report},
		ConfigRole:  agentconfig.RoleDescriber,
		Values:      map[string]string{"ready_path": files.Ready},
		Gate:        shuttleengine.GateSpec{{Name: "Describe-Review-Report", Gate: reviewseat.ReportGate(files.Report, verdicts), Attempts: reviewseat.ReportGateAttempts}},
		Assistant:   true,
		EndMarker:   files.Marker,
		Timeout:     time.Duration(budgetMin) * time.Minute,
	}
	if cfg.DescribeReview == "" {
		seat.SkipReason = keyName(describeReviewKey) + " is empty, so no reviewer runs"
		return seat, nil
	}
	choice, err := resolveModelChoice(cfg.DescribeReview, reg)
	if err != nil {
		return seatengine.Seat{}, fmt.Errorf("%s model-spec: %w", keyName(describeReviewKey), err)
	}
	seat.ModelChoice = choice
	return seat, nil
}

// describeReviewGateEntry returns the writer's gate entry over the reviewer whose files are given.
// It releases the reviewer and holds the writer's turn end until the review has ended,
// or until timeout of unbroken waiting ran out.
// It hands the writer a review with findings once.
func describeReviewGateEntry(files reviewseat.Files, timeout time.Duration) shuttleengine.GateEntry {
	return reviewseat.GateEntry(reviewseat.Review{
		Name:       describeReviewGateName,
		Files:      files,
		Approved:   DescribeReviewApproved,
		Preamble:   describeReviewPreamble,
		Timeout:    timeout,
		TimeoutKey: keyName(describeReviewTimeoutMinKey),
		Now:        time.Now,
	})
}
