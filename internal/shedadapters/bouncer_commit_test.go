// bouncer_commit_test.go covers BouncerConfig.CarryOver at a converged settle, and Commit under a cancelled context.
// Those seams let a segment whose round producer runs no git still have its reviewed artifacts
// approved and committed by the loop owner.

package shedadapters

import (
	"context"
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

// TestBouncer_ConvergedSettle_CallsCarryOverBeforeApproveAndCommit pins that a CONVERGED round calls the seam once.
// The seam receives the round's open MEDIUM-or-worse and unlabelled findings, sorted by key.
// Each finding carries the ledger rounds its key was open in, with an "unlabelled" label where the ledger has none.
// Paths are anchor-relative and slash-separated.
// A round with no such finding calls the seam with an empty list.
func TestBouncer_ConvergedSettle_CallsCarryOverBeforeApproveAndCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		earlier []evidenceEntry
		judged  []evidenceEntry
		want    []discussionparser.CarryOverFinding
	}{
		{
			name: "findings are filtered, labelled and given their ledger rounds",
			earlier: []evidenceEntry{
				{"alpha", "open", "design", "MEDIUM"},
				{"delta", "open", "", ""},
			},
			judged: []evidenceEntry{
				{"eps", "open", "design", ""},
				{"alpha", "open", "design", "MEDIUM"},
				{"beta", "open", "scope", "MEDIUM"},
				{"gamma", "open", "design", "LOW"},
				{"delta", "open", "", ""},
				{"zeta", "resolved", "design", "MEDIUM"},
			},
			want: []discussionparser.CarryOverFinding{
				{Key: "alpha", Class: "design", Severity: "MEDIUM", Rounds: []int{1, 2}},
				{Key: "beta", Class: "scope", Severity: "MEDIUM", Rounds: []int{2}},
				{Key: "delta", Class: "unlabelled", Severity: "unlabelled", Rounds: []int{1, 2}},
				{Key: "eps", Class: "design", Severity: "unlabelled", Rounds: []int{2}},
			},
		},
		{
			name:   "a round with nothing to carry over passes an empty list",
			judged: []evidenceEntry{{"gamma", "open", "design", "LOW"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var log seamLog
			recorder := carryOverRecorder{log: &log}
			cfg := newBouncerFixture(t, withNestedRunDir()).Config
			recorder.install(&cfg)
			cfg.Approve = log.approve(nil)
			cfg.Commit = log.commit(nil)
			cfg.Shuttle = judgeFakeShuttle(2, bouncerVerdictContent("CONVERGED"), evidenceLedgerContent(2, tt.judged...), true)
			b, err := NewBouncer(cfg)
			if err != nil {
				t.Fatalf("NewBouncer(...) error = %v; want nil", err)
			}
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{
				{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: evidenceLedgerContent(1, tt.earlier...)},
				{round: 2, report: bouncerReport(2)},
			})

			shedfake.RequireOutcome(t, b, shedengine.Done)
			if want := []string{"carry-over", "approve", "commit"}; !slices.Equal(log.calls, want) {
				t.Errorf("seam calls = %v; want %v", log.calls, want)
			}
			want := discussionparser.CarryOver{
				Segment:         "Plan-Review",
				Round:           2,
				Closing:         discussionparser.CarryOverConverged,
				ReviewPath:      "run/round-2-report.md",
				FixerReportPath: "run/round-2-fixer-report.md",
				Findings:        tt.want,
			}
			if len(recorder.entries) != 1 || !reflect.DeepEqual(recorder.entries[0], want) {
				t.Errorf("carry-over entries = %+v; want [%+v]", recorder.entries, want)
			}
		})
	}
}

// TestBouncer_ConvergedSettle_CarryOverFailureBlocksTheSettle pins that a failed carry-over returns an error.
// The error names its cause, is never Stuck, and neither Approve nor Commit runs.
// The failure is either the seam's own error or a run directory outside the anchor.
// The check on the run directory fails before the seam is called.
func TestBouncer_ConvergedSettle_CarryOverFailureBlocksTheSettle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	sentinel := errors.New("record malformed")
	tests := []struct {
		name          string
		seamErr       error
		outsideAnchor bool
		wantCause     string
		wantSeamCalls []string
	}{
		{name: "the seam fails", seamErr: sentinel, wantCause: sentinel.Error(), wantSeamCalls: []string{"carry-over"}},
		{name: "the run directory lies outside the anchor", outsideAnchor: true, wantCause: "does not lie under the anchor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var log seamLog
			recorder := carryOverRecorder{log: &log, err: tt.seamErr}
			cfg := newBouncerFixture(t, withNestedRunDir()).Config
			recorder.install(&cfg)
			if tt.outsideAnchor {
				cfg.AnchorPath = t.TempDir()
			}
			cfg.Approve = log.approve(nil)
			cfg.Commit = log.commit(nil)
			cfg.Shuttle = judgeFakeShuttle(1, bouncerVerdictContent("CONVERGED"), bouncerLedgerContent(1), true)
			b, err := NewBouncer(cfg)
			if err != nil {
				t.Fatalf("NewBouncer(...) error = %v; want nil", err)
			}
			layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})

			outcome, ptr, err := b.Call(context.Background())
			if err == nil {
				t.Fatalf("Call() error = nil; want the carry-over failure")
			}
			if tt.seamErr != nil && !errors.Is(err, tt.seamErr) {
				t.Errorf("Call() error = %v; want errors.Is(err, %v)", err, tt.seamErr)
			}
			for _, want := range []string{tt.wantCause, "way forward:", "lym loom start"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Call() error = %q; want it to contain %q", err, want)
				}
			}
			if outcome != "" || !reflect.DeepEqual(ptr, shedengine.OutputPointer{}) {
				t.Errorf("Call() = (%q, %+v); want an empty outcome and pointer alongside the error", outcome, ptr)
			}
			if !slices.Equal(log.calls, tt.wantSeamCalls) {
				t.Errorf("seam calls = %v; want %v", log.calls, tt.wantSeamCalls)
			}
		})
	}
}

// TestBouncer_Commit_CancelledContextStillCommits pins that a cancelled context still runs Commit.
// The commit's own result, not a cancellation error, governs the return:
// leaving approved work uncommitted because an operator pressed Ctrl-C is the dirt this seam exists to prevent.
//
// This case calls b.settle directly.
// The entry check of b.Call rejects an already-cancelled context before any round is resolved.
//
//testtiming:keep pins that an already-cancelled context still commits an approved verdict, which no Call-driven test can reach
func TestBouncer_Commit_CancelledContextStillCommits(t *testing.T) {
	tiergate.Require(t, 0)
	var log seamLog
	cfg := newBouncerFixture(t).Config
	cfg.Shuttle = &shedfake.Shuttle{}
	cfg.Commit = log.commit(nil)
	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{
		round:   1,
		report:  bouncerReport(1),
		verdict: bouncerVerdictContent("CONVERGED"),
		ledger:  bouncerLedgerContent(1),
	}})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	outcome, _, err := b.settle(ctx, 1, false)
	if err != nil || outcome != shedengine.Done {
		t.Fatalf("settle() = %q, %v; want Done and nil (a parsed verdict survives cancellation)", outcome, err)
	}
	if !slices.Equal(log.calls, []string{"commit"}) {
		t.Errorf("seam calls = %v; want [commit]", log.calls)
	}
}
