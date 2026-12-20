// bouncer_circling_test.go covers what a pending accept of a CIRCLING round writes before it settles.

package shedadapters

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBouncer_Circling_AcceptCallsCarryOverBeforeSettling pins the CarryOver seam call for a pending accept.
// The call passes CarryOverAccepted while the decision is still unsettled.
// A failing seam leaves it unsettled and unapproved, so the re-call retries the write.
func TestBouncer_Circling_AcceptCallsCarryOverBeforeSettling(t *testing.T) {
	tiergate.Require(t, 0)
	seams := &circlingSeams{}
	recorder := &carryOverRecorder{err: errors.New("record malformed")}
	var settledAtCall []bool
	b, cfg, _ := layoutCirclingBouncer(t, 2, 2, func(cfg *BouncerConfig) {
		seams.install(cfg)
		recorder.install(cfg)
	}, func(dir string) {
		writeEvidenceLedger(t, dir, 1, evidenceEntry{"alpha", "open", "design", "MEDIUM"})
		writeEvidenceLedger(t, dir, 2, evidenceEntry{"alpha", "open", "design", "MEDIUM"}, evidenceEntry{"beta", "open", "design", "BLOCKING"})
	})
	recorder.onCall = func() {
		_, _, settled, _, err := readCirclingDecision(cfg.RunDir, 2)
		settledAtCall = append(settledAtCall, err != nil || settled)
	}
	recordCirclingDecisionOverEscalation(t, cfg.RunDir, 2, CirclingAccept)

	if _, _, err := b.Call(t.Context()); !errors.Is(err, recorder.err) {
		t.Fatalf("Call() error = %v; want the carry-over failure", err)
	}
	if _, _, settled, _, err := readCirclingDecision(cfg.RunDir, 2); err != nil || settled {
		t.Errorf("readCirclingDecision settled = %v, err = %v; want the accept still pending", settled, err)
	}
	if len(seams.order) != 0 {
		t.Errorf("seams ran %v; want none after a failed carry-over", seams.order)
	}

	recorder.err = nil
	shedfake.RequireOutcome(t, b, shedengine.Done)
	if want := []bool{false, false}; !slices.Equal(settledAtCall, want) {
		t.Errorf("decision settled at each seam call = %v; want %v", settledAtCall, want)
	}
	if len(recorder.entries) != 2 {
		t.Fatalf("carry-over seam called %d times; want 2 (the failed call and its retry)", len(recorder.entries))
	}
	want := discussionparser.CarryOver{
		Segment:         "Plan-Review",
		Round:           2,
		Closing:         discussionparser.CarryOverAccepted,
		ReviewPath:      "run/round-2-report.md",
		FixerReportPath: "run/round-2-fixer-report.md",
		Findings: []discussionparser.CarryOverFinding{
			{Key: "alpha", Class: "design", Severity: "MEDIUM", Rounds: []int{1, 2}},
			{Key: "beta", Class: "design", Severity: "BLOCKING", Rounds: []int{2}},
		},
	}
	if !reflect.DeepEqual(recorder.entries[1], want) {
		t.Errorf("carry-over entry = %+v; want %+v", recorder.entries[1], want)
	}
	if got := strings.Join(seams.order, ","); got != "approve,commit" {
		t.Errorf("seam order = %q; want approve,commit", got)
	}
}
