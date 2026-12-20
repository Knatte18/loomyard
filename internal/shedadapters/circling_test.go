// circling_test.go covers the circling decision record over a temp run directory.

package shedadapters

import (
	"bytes"
	"cmp"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the decision file RecordCirclingDecision writes per decision and cause, its round and cause return values, and its refusals
func TestRecordCirclingDecision_WritesPendingFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		decision  CirclingDecision
		layout    func(t *testing.T, dir string)
		wantRound int
		wantCause EscalationCause
		wantErr   error
	}{
		{
			name:     "continue over a budget escalation on a continue verdict",
			decision: CirclingContinue,
			layout: func(t *testing.T, dir string) {
				layoutCirclingRun(t, dir, 1, "CONTINUE")
				writeEscalationRecord(t, dir, EscalationBudget)
			},
			wantRound: 1,
			wantCause: EscalationBudget,
		},
		{
			name:     "accept over a stalemate escalation record",
			decision: CirclingAccept,
			layout: func(t *testing.T, dir string) {
				layoutCirclingRun(t, dir, 1, "CONTINUE")
				writeEscalationRecord(t, dir, EscalationStalemate)
			},
			wantRound: 1,
			wantCause: EscalationStalemate,
		},
		{
			name:     "a circling verdict with no escalation record is refused",
			decision: CirclingAccept,
			layout:   func(t *testing.T, dir string) { layoutCirclingRun(t, dir, 1, "CIRCLING") },
			wantErr:  ErrNotEscalated,
		},
		{
			name:     "an escalation of an earlier round than the latest is refused",
			decision: CirclingAccept,
			layout: func(t *testing.T, dir string) {
				layoutCirclingRun(t, dir, 1, "CIRCLING")
				writeEscalationRecord(t, dir, EscalationCircling)
				layoutCirclingRun(t, dir, 2, "CONTINUE")
			},
			wantErr: ErrNotEscalated,
		},
		{name: "an empty run directory is refused", decision: CirclingAccept, layout: func(t *testing.T, dir string) {}, wantErr: ErrNotEscalated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			tt.layout(t, dir)

			round, cause, err := RecordCirclingDecision(dir, tt.decision)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("RecordCirclingDecision error = %v; want %v", err, tt.wantErr)
				}
				for n := 1; n <= 2; n++ {
					if _, err := os.Stat(circlingDecisionPath(dir, n)); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("round %d decision file stat error = %v; want not-exist", n, err)
					}
				}
				return
			}
			if err != nil || round != tt.wantRound || cause != tt.wantCause {
				t.Fatalf("RecordCirclingDecision(%q) = (%d, %q, %v); want (%d, %q, nil)", tt.decision, round, cause, err, tt.wantRound, tt.wantCause)
			}
			got, gotCause, settled, exists, err := readCirclingDecision(dir, tt.wantRound)
			if err != nil || !exists || settled || got != tt.decision || gotCause != tt.wantCause {
				t.Errorf("readCirclingDecision = (%q, %q, settled %v, exists %v, %v); want (%q, %q, false, true, nil)", got, gotCause, settled, exists, err, tt.decision, tt.wantCause)
			}

			before := mustReadFile(t, circlingDecisionPath(dir, tt.wantRound))
			if _, _, err := RecordCirclingDecision(dir, CirclingContinue); !errors.Is(err, ErrCirclingDecided) {
				t.Errorf("second RecordCirclingDecision error = %v; want ErrCirclingDecided", err)
			}
			if after := mustReadFile(t, circlingDecisionPath(dir, tt.wantRound)); !bytes.Equal(before, after) {
				t.Errorf("decision file changed: %q -> %q", before, after)
			}
		})
	}
}

// TestWithdrawCirclingDecision pins that withdrawing a pending decision leaves the round a pending escalation,
// and that a settled decision is refused and stays.
func TestWithdrawCirclingDecision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		settled bool
		wantErr bool
		// wantPendingEscalation is whether the round awaits a decision afterwards.
		wantPendingEscalation bool
	}{
		{name: "a pending decision is moved aside", wantPendingEscalation: true},
		{name: "a settled decision is refused", settled: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			layoutCirclingRun(t, dir, 1, "CONTINUE")
			recordCirclingDecisionOverEscalation(t, dir, 1, CirclingAccept)
			if tt.settled {
				if err := settleCirclingAccept(dir, 1); err != nil {
					t.Fatalf("settleCirclingAccept() = %v; want nil", err)
				}
			}

			err := WithdrawCirclingDecision(dir, time.Now)

			if (err != nil) != tt.wantErr {
				t.Fatalf("WithdrawCirclingDecision() = %v; want an error %v", err, tt.wantErr)
			}
			round, _, pending, err := PendingEscalation(dir)
			if err != nil || pending != tt.wantPendingEscalation {
				t.Errorf("PendingEscalation() = round %d, pending %v, %v; want pending %v", round, pending, err, tt.wantPendingEscalation)
			}
		})
	}
}

// TestRecordHardCapGrant pins the one grant a segment takes at a pending escalation, its refusals,
// and that a new generation carries it.
func TestRecordHardCapGrant(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// escalate escalates round 1 before the grant, and decide records a decision on it.
		escalate bool
		decide   bool
		// granted records a grant before the one under test.
		granted bool
		// round is the escalated round, 1 when zero.
		// generation, when positive, is the generation record the grant is recorded under.
		// The grant is then carried into the next generation's run directory holding the same escalation bytes.
		round      int
		generation int
		wantErr    error
	}{
		{name: "a pending escalation takes the grant", escalate: true},
		{name: "a grant carried into a later generation raises the cap by one", escalate: true, round: 2, generation: 1},
		{name: "a second grant is refused", escalate: true, granted: true, wantErr: ErrHardCapGranted},
		{name: "a round not escalated is refused", wantErr: ErrNotEscalated},
		{name: "a decided escalation is refused", escalate: true, decide: true, wantErr: ErrNotEscalated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			wantRound := cmp.Or(tt.round, 1)
			for n := 1; n <= wantRound; n++ {
				layoutCirclingRun(t, dir, n, "CONTINUE")
			}
			if tt.escalate {
				if err := writeEscalation(dir, wantRound, EscalationBudget, "brief\n", "notice", escalationState{}); err != nil {
					t.Fatalf("writeEscalation(round %d) = %v; want nil", wantRound, err)
				}
			}
			if tt.generation > 0 {
				if err := writeGenerationRecord(dir, generationRecord{Number: tt.generation}); err != nil {
					t.Fatalf("writeGenerationRecord() = %v; want nil", err)
				}
			}
			if tt.granted {
				if _, err := RecordHardCapGrant(dir, time.Now()); err != nil {
					t.Fatalf("first RecordHardCapGrant() = %v; want nil", err)
				}
			}
			if tt.decide {
				if _, _, err := RecordCirclingDecision(dir, CirclingAccept); err != nil {
					t.Fatalf("RecordCirclingDecision() = %v; want nil", err)
				}
			}
			at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

			round, err := RecordHardCapGrant(dir, at)

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("RecordHardCapGrant() = %d, %v; want %v", round, err, tt.wantErr)
				}
				wantCap := 3
				if tt.granted {
					wantCap = 4
				}
				if granted, err := GrantedHardCap(dir, 3); err != nil || granted != wantCap {
					t.Errorf("GrantedHardCap(3) = %d, %v; want %d, the earlier grant alone", granted, err, wantCap)
				}
				return
			}
			if err != nil || round != wantRound {
				t.Fatalf("RecordHardCapGrant() = %d, %v; want %d, nil", round, err, wantRound)
			}
			nextGeneration := t.TempDir()
			if err := CarryRecords(dir, nextGeneration); err != nil {
				t.Fatalf("CarryRecords() = %v; want nil", err)
			}
			for _, runDir := range []string{dir, nextGeneration} {
				grant, found, err := ReadHardCapGrant(runDir)
				if err != nil || !found || grant.Round != wantRound || grant.At != at || grant.Escalation == "" {
					t.Errorf("ReadHardCapGrant(%s) = %+v, %v, %v; want round %d at %v over an escalation digest", runDir, grant, found, err, wantRound, at)
				}
			}
			if tt.generation == 0 {
				return
			}
			escalation, err := os.ReadFile(escalationPath(dir, wantRound))
			if err != nil {
				t.Fatalf("ReadFile(escalation) = %v; want nil", err)
			}
			if err := os.WriteFile(escalationPath(nextGeneration, wantRound), escalation, 0o644); err != nil {
				t.Fatalf("WriteFile(escalation) = %v; want nil", err)
			}
			if err := writeGenerationRecord(nextGeneration, generationRecord{Number: tt.generation + 1}); err != nil {
				t.Fatalf("writeGenerationRecord() = %v; want nil", err)
			}
			if got, err := GrantedHardCap(nextGeneration, 1); err != nil || got != 2 {
				t.Errorf("GrantedHardCap(1) = %d, %v; want 2, a carried grant raising the cap by one though the escalation bytes match", got, err)
			}
		})
	}
}

// TestRecordInScopeContinue pins the pending continue an in-scope ruling records, and its refusals, which write nothing.
func TestRecordInScopeContinue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	review := decisionReviewContent(reviewFixtureFinding{"D1", "LOW", "decision"}, reviewFixtureFinding{"F1", "BLOCKING", "design"})
	tests := []struct {
		name string
		// cause is the round's escalation cause, empty for a round that is not escalated.
		cause EscalationCause
		ids   []string
		// review replaces the round's review text.
		review string
		// decided puts a decision file in place before the ruling.
		decided bool
		// fixerReport is the round's fixer-report, none when empty.
		fixerReport string
		wantErr     error
		// wantMsg is the text of a refusal that has no sentinel.
		wantMsg string
	}{
		{name: "RulesADecisionFindingInScope", cause: EscalationDecision, ids: []string{"D1"}},
		{name: "AnotherCauseIsRefused", cause: EscalationBudget, ids: []string{"D1"}, wantErr: ErrInScopeCause},
		{name: "AFindingOfAnotherClassIsRefused", cause: EscalationDecision, ids: []string{"D1", "F1"}, wantErr: ErrInScopeFinding},
		{
			name: "RulesADesignFindingTheFixerHandedToTheParentInScope", cause: EscalationDecision, ids: []string{"D1", "F1"},
			fixerReport: "---\ndispositions:\n  - id: F1\n    disposition: to-parent\n    reason: no fix round builds it\n---\n",
		},
		{name: "AnIdTheReviewLacksIsRefused", cause: EscalationDecision, ids: []string{"D9"}, wantErr: ErrInScopeFinding},
		{name: "ARoundNotEscalatedIsRefused", ids: []string{"D1"}, wantErr: ErrNotEscalated},
		{name: "AnUnparseableReviewIsRefused", cause: EscalationDecision, review: "no frontmatter\n", ids: []string{"D1"}, wantMsg: "parse round 1's review"},
		{name: "ASecondDecisionIsRefused", cause: EscalationDecision, decided: true, ids: []string{"D1"}, wantErr: ErrCirclingDecided},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(roundReviewPath(dir, 1), []byte(cmp.Or(tt.review, review)), 0o644); err != nil {
				t.Fatalf("WriteFile(review) = %v; want nil", err)
			}
			if tt.fixerReport != "" {
				if err := os.WriteFile(roundFixerReportPath(dir, 1), []byte(tt.fixerReport), 0o644); err != nil {
					t.Fatalf("WriteFile(fixer report) = %v; want nil", err)
				}
			}
			if tt.cause != "" {
				if err := writeEscalation(dir, 1, tt.cause, "brief\n", "notice", escalationState{}); err != nil {
					t.Fatalf("writeEscalation() = %v; want nil", err)
				}
			}
			earlier := ""
			if tt.decided {
				earlier = "earlier decision\n"
				if err := os.WriteFile(circlingDecisionPath(dir, 1), []byte(earlier), 0o644); err != nil {
					t.Fatalf("WriteFile(decision) = %v; want nil", err)
				}
			}

			round, recordedCause, err := RecordInScopeContinue(dir, tt.ids)
			if tt.wantErr != nil || tt.wantMsg != "" {
				if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) || !strings.Contains(err.Error(), tt.wantMsg) {
					t.Errorf("RecordInScopeContinue(%v) error = %v; want %v %q", tt.ids, err, tt.wantErr, tt.wantMsg)
				}
				got, readErr := os.ReadFile(circlingDecisionPath(dir, 1))
				if string(got) != earlier || (readErr == nil) != tt.decided {
					t.Errorf("decision file = %q, %v; want %q, present %v", got, readErr, earlier, tt.decided)
				}
				return
			}
			if err != nil || round != 1 || recordedCause != tt.cause {
				t.Fatalf("RecordInScopeContinue(%v) = %d, %q, %v; want 1, %q, nil", tt.ids, round, recordedCause, err, tt.cause)
			}
			decision, cause, settled, exists, err := readCirclingDecision(dir, 1)
			if err != nil || !exists || settled || decision != CirclingContinue || cause != tt.cause {
				t.Errorf("decision file = %q, %q, settled %v, exists %v, %v; want a pending continue with cause %q", decision, cause, settled, exists, err, tt.cause)
			}
			if got, err := InScopeFindings(dir, 1); err != nil || !slices.Equal(got, tt.ids) {
				t.Errorf("InScopeFindings() = %v, %v; want %v", got, err, tt.ids)
			}
		})
	}
}

// mustReadFile reads path or fails the test.
func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return content
}

func TestReadCirclingDecision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		content string
		// wantInScopeErr expects InScopeFindings to refuse the same file.
		wantInScopeErr bool
	}{
		{name: "no cause", content: "---\nround: 1\ndecision: accept\nsettled: false\n---\n"},
		{name: "round disagrees with filename", content: "---\nround: 2\ndecision: accept\nsettled: false\n---\n"},
		{name: "unknown decision", content: "---\nround: 1\ndecision: maybe\nsettled: false\n---\n"},
		{name: "unknown cause", content: "---\nround: 1\ndecision: accept\ncause: weather\nsettled: false\n---\n"},
		{name: "settled continue", content: "---\nround: 1\ndecision: continue\nsettled: true\n---\n"},
		{name: "no frontmatter", content: "accept\n", wantInScopeErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(circlingDecisionPath(dir, 1), []byte(tt.content), 0o644); err != nil {
				t.Fatalf("WriteFile = %v; want nil", err)
			}

			got, cause, _, exists, err := readCirclingDecision(dir, 1)
			if err == nil || !exists || got != "" || cause != "" {
				t.Errorf("readCirclingDecision = (%q, %q, exists %v, %v); want a refusal of a present file", got, cause, exists, err)
			}
			if _, err := InScopeFindings(dir, 1); tt.wantInScopeErr && err == nil {
				t.Error("InScopeFindings() error = nil; want one")
			}
		})
	}
}

// escalationRecord is a well-formed round-1 escalation record.
const escalationRecord = "---\nround: 1\ncause: budget\n---\nbrief\n"

// TestPendingCirclingDecision pins PendingCirclingDecision over each layout of the latest round.
// It pins PendingEscalation and DecidedEscalation over the same layouts.
func TestPendingCirclingDecision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// decisionFile is the round-1 decision file's content; empty leaves it absent.
		decisionFile string
		// escalationFile is the round-1 escalation record's content; empty leaves it absent.
		escalationFile string
		// noRound leaves the run directory without any round.
		noRound     bool
		want        bool
		wantErrPath bool
		// wantEscalation is PendingEscalation's pending result; wantEscalationMalformed is its error instead.
		wantEscalation          bool
		wantEscalationMalformed bool
		// wantCause is PendingEscalationCause's cause; empty where nothing is pending.
		wantCause EscalationCause
		// wantDecided is DecidedEscalation's result, whose error is expected exactly where wantEscalationMalformed is.
		wantDecided bool
	}{
		{name: "no round", noRound: true},
		{name: "no decision file"},
		{name: "pending accept", decisionFile: "---\nround: 1\ndecision: accept\ncause: circling\nsettled: false\n---\n", want: true},
		{name: "pending continue", decisionFile: "---\nround: 1\ndecision: continue\ncause: budget\nsettled: false\n---\n", want: true},
		{name: "settled accept", decisionFile: "---\nround: 1\ndecision: accept\ncause: circling\nsettled: true\n---\n"},
		{name: "malformed decision file names its path", decisionFile: "accept\n", wantErrPath: true},
		{name: "escalated with no decision", escalationFile: escalationRecord, wantEscalation: true, wantCause: EscalationBudget},
		{name: "escalation record of another round", escalationFile: "---\nround: 9\ncause: circling\n---\nbrief\n", wantEscalationMalformed: true},
		{name: "escalation with an unknown cause", escalationFile: "---\nround: 1\ncause: bogus\n---\nbrief\n", wantEscalationMalformed: true},
		{
			name:           "escalated with a pending decision",
			escalationFile: escalationRecord,
			decisionFile:   "---\nround: 1\ndecision: accept\ncause: budget\nsettled: false\n---\n",
			want:           true,
			wantDecided:    true,
		},
		{
			name:           "escalated with a settled decision",
			escalationFile: escalationRecord,
			decisionFile:   "---\nround: 1\ndecision: accept\ncause: budget\nsettled: true\n---\n",
			wantDecided:    true,
		},
		{name: "malformed escalation record", escalationFile: "not frontmatter\n", wantEscalationMalformed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if !tt.noRound {
				layoutCirclingRun(t, dir, 1, "CIRCLING")
			}
			if tt.decisionFile != "" {
				if err := os.WriteFile(circlingDecisionPath(dir, 1), []byte(tt.decisionFile), 0o644); err != nil {
					t.Fatalf("WriteFile = %v; want nil", err)
				}
			}

			if tt.escalationFile != "" {
				if err := os.WriteFile(escalationPath(dir, 1), []byte(tt.escalationFile), 0o644); err != nil {
					t.Fatalf("WriteFile = %v; want nil", err)
				}
			}

			round, brief, pending, escErr := PendingEscalation(dir)
			if tt.wantEscalationMalformed {
				if !errors.Is(escErr, ErrEscalationMalformed) || pending {
					t.Errorf("PendingEscalation = (%v, %v); want an error wrapping ErrEscalationMalformed and not pending", pending, escErr)
				}
			} else if escErr != nil || pending != tt.wantEscalation {
				t.Errorf("PendingEscalation = (%v, %v); want (%v, nil)", pending, escErr, tt.wantEscalation)
			} else if pending && (round != 1 || brief != escalationPath(dir, 1)) {
				t.Errorf("PendingEscalation round, brief = %d, %q; want 1, %q", round, brief, escalationPath(dir, 1))
			}

			cause, causeBrief, causePending, causeErr := PendingEscalationCause(dir)
			if causePending != pending || causeBrief != brief || (causeErr == nil) != (escErr == nil) || (escErr != nil && causeErr.Error() != escErr.Error()) {
				t.Errorf("PendingEscalationCause = (%q, %v, %v); want pending, brief and error as PendingEscalation's (%q, %v, %v)", causeBrief, causePending, causeErr, brief, pending, escErr)
			}
			if cause != tt.wantCause {
				t.Errorf("PendingEscalationCause cause = %q; want %q", cause, tt.wantCause)
			}

			decided, decidedErr := DecidedEscalation(dir)
			if decided != tt.wantDecided || (decidedErr != nil) != tt.wantEscalationMalformed {
				t.Errorf("DecidedEscalation = (%v, %v); want (%v, an error %v)", decided, decidedErr, tt.wantDecided, tt.wantEscalationMalformed)
			}

			got, err := PendingCirclingDecision(dir)
			if tt.wantErrPath {
				if err == nil || !strings.Contains(err.Error(), circlingDecisionPath(dir, 1)) {
					t.Fatalf("PendingCirclingDecision error = %v; want one naming %s", err, circlingDecisionPath(dir, 1))
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("PendingCirclingDecision = (%v, %v); want (%v, nil)", got, err, tt.want)
			}
		})
	}
}
