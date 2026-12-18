// escalationfacts_test.go covers ReadEscalationFacts over a populated run directory.
// The directory holds real review, ledger, escalation, fixer report and circling decision files.

package shedadapters

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// factsReviewBase is the modification time every facts fixture gives a review, so a report's age is set against it.
var factsReviewBase = time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)

// factsFindings are the findings of the review each facts fixture writes: two BLOCKING and one LOW.
func factsFindings() []reviewFixtureFinding {
	return []reviewFixtureFinding{{"F1", "BLOCKING", "design"}, {"F2", "LOW", "design"}, {"F3", "BLOCKING", "design"}}
}

// factsLedger holds two open BLOCKING entries, one of them of class decision.
// It also holds a resolved BLOCKING entry and an open LOW one.
func factsLedger() []evidenceEntry {
	return []evidenceEntry{
		{"alpha", "open", "design", "BLOCKING"},
		{"beta", "open", "decision", "BLOCKING"},
		{"gamma", "resolved", "design", "BLOCKING"},
		{"low", "open", "design", "LOW"},
	}
}

const (
	// factsReportDefersF1 defers the BLOCKING finding F1 and fixes the BLOCKING finding F3.
	factsReportDefersF1 = "---\ndispositions:\n" +
		"  - id: F1\n    disposition: deferred\n    reason: needs the other module first\n" +
		"  - id: F3\n    disposition: fixed\n---\nprose\n"
	// factsReportDefersF1AndF2 defers F1 and the LOW finding F2.
	factsReportDefersF1AndF2 = "---\ndispositions:\n" +
		"  - id: F1\n    disposition: deferred\n    reason: needs the other module first\n" +
		"  - id: F2\n    disposition: deferred\n    reason: not worth a round\n---\nprose\n"
	// factsReportNeverSpawned is a report the engine writes for a fixer it never spawned.
	factsReportNeverSpawned = "---\nspawned: false\ndispositions:\n" +
		"  - id: F1\n    disposition: deferred\n    reason: needs the other module first\n---\nprose\n"
)

// writeFactsFile writes content to path.
func writeFactsFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// writeFactsRound writes round's review and ledger and its escalation record.
func writeFactsRound(t *testing.T, dir string, round int, cause EscalationCause, state escalationState) {
	t.Helper()
	writeFactsFile(t, roundReviewPath(dir, round), decisionReviewContent(factsFindings()...))
	writeEvidenceLedger(t, dir, round, factsLedger()...)
	if err := writeEscalation(dir, round, cause, "brief\n", "notice", state); err != nil {
		t.Fatalf("writeEscalation(round %d) = %v; want nil", round, err)
	}
}

// writeFactsFixerReport writes round's fixer report modified age after the round's review.
func writeFactsFixerReport(t *testing.T, dir string, round int, content string, age time.Duration) {
	t.Helper()
	reportPath := roundFixerReportPath(dir, round)
	writeFactsFile(t, reportPath, content)
	for path, modified := range map[string]time.Time{roundReviewPath(dir, round): factsReviewBase, reportPath: factsReviewBase.Add(age)} {
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatalf("Chtimes(%s) = %v; want nil", path, err)
		}
	}
}

// TestReadEscalationFacts pins each fact of the latest round's escalation, read from the files of the run directory.
// An input that does not read is named in Unreadable, and a malformed decision file is an error.
func TestReadEscalationFacts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	standard := func(edit func(*EscalationFacts)) EscalationFacts {
		facts := EscalationFacts{
			Round:        1,
			Cause:        EscalationBudget,
			OpenBlocking: []string{"alpha", "beta"},
		}
		if edit != nil {
			edit(&facts)
		}
		return facts
	}
	deferredF1 := []DeferredFinding{{ID: "F1", Summary: "question F1 is open", Reason: "needs the other module first"}}
	// escalatedSecondRound writes an escalated round 2 over a round 1 holding the given decision.
	escalatedSecondRound := func(t *testing.T, dir string, cause EscalationCause, automatic bool) {
		writeFactsFile(t, roundReviewPath(dir, 1), "review\n")
		if err := createCirclingDecision(dir, 1, CirclingContinue, cause, automatic, nil); err != nil {
			t.Fatalf("createCirclingDecision(round 1) = %v; want nil", err)
		}
		writeFactsRound(t, dir, 2, EscalationBudget, escalationState{})
	}
	tests := []struct {
		name   string
		layout func(t *testing.T, dir string)
		// wantErr expects an error from the read.
		wantErr   bool
		wantFound bool
		want      EscalationFacts
		// wantUnreadable lists text Unreadable must hold; none means Unreadable must be empty.
		wantUnreadable []string
	}{
		{
			name: "a current report deferring a BLOCKING finding lists it",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFixerReport(t, dir, 1, factsReportDefersF1, time.Hour)
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.Deferred = deferredF1 }),
		},
		{
			name:      "a missing report defers nothing",
			layout:    func(t *testing.T, dir string) { writeFactsRound(t, dir, 1, EscalationBudget, escalationState{}) },
			wantFound: true,
			want:      standard(nil),
		},
		{
			name: "a report older than the review defers nothing",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFixerReport(t, dir, 1, factsReportDefersF1, -time.Hour)
			},
			wantFound: true,
			want:      standard(nil),
		},
		{
			name: "a deferred finding that is not BLOCKING is left out",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFixerReport(t, dir, 1, factsReportDefersF1AndF2, time.Hour)
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.Deferred = deferredF1 }),
		},
		{
			name: "an unparseable report defers nothing",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFixerReport(t, dir, 1, "no frontmatter\n", time.Hour)
			},
			wantFound: true,
			want:      standard(nil),
		},
		{
			name: "a report the engine wrote for a fixer never spawned defers nothing",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFixerReport(t, dir, 1, factsReportNeverSpawned, time.Hour)
			},
			wantFound: true,
			want:      standard(nil),
		},
		{
			name:      "an earlier parent continue with cause budget spends the continue",
			layout:    func(t *testing.T, dir string) { escalatedSecondRound(t, dir, EscalationBudget, false) },
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.Round = 2; f.ContinueSpent = true }),
		},
		{
			name:      "an earlier automatic continue does not spend the continue",
			layout:    func(t *testing.T, dir string) { escalatedSecondRound(t, dir, EscalationBudget, true) },
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.Round = 2 }),
		},
		{
			name:      "an earlier parent continue with cause circling does not spend the continue",
			layout:    func(t *testing.T, dir string) { escalatedSecondRound(t, dir, EscalationCircling, false) },
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.Round = 2 }),
		},
		{
			name: "a recorded decision on the round is reported",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				if err := createCirclingDecision(dir, 1, CirclingAccept, EscalationBudget, false, nil); err != nil {
					t.Fatalf("createCirclingDecision(round 1) = %v; want nil", err)
				}
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.Decision = CirclingAccept }),
		},
		{
			name: "an unreadable ledger is named and leaves no open entries",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFile(t, ledgerPath(dir, 1), "not a ledger\n")
			},
			wantFound:      true,
			want:           standard(func(f *EscalationFacts) { f.OpenBlocking = nil }),
			wantUnreadable: []string{"parse ledger of round 1"},
		},
		{
			name: "a missing ledger is named",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				if err := os.Remove(ledgerPath(dir, 1)); err != nil {
					t.Fatalf("Remove(ledger) = %v; want nil", err)
				}
			},
			wantFound:      true,
			want:           standard(func(f *EscalationFacts) { f.OpenBlocking = nil }),
			wantUnreadable: []string{"read ledger of round 1"},
		},
		{
			name: "an unparseable review is named and defers nothing",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFile(t, roundReviewPath(dir, 1), "review\n")
				writeFactsFixerReport(t, dir, 1, factsReportDefersF1, time.Hour)
			},
			wantFound:      true,
			want:           standard(nil),
			wantUnreadable: []string{"parse review of round 1"},
		},
		{
			name: "a record marked unreadable is named",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{unreadable: true})
			},
			wantFound:      true,
			want:           standard(nil),
			wantUnreadable: []string{"an input it could not read"},
		},
		{
			name: "a record marked live red reports the red gate",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{liveRed: true})
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.LiveRed = true }),
		},
		{
			name: "a record an older build marked as the operator's alone reads at the hard cap",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFile(t, escalationPath(dir, 1), "---\nround: 1\ncause: budget\nunreadable: false\nlive_red: false\nawaits_operator: true\n---\nbrief\n")
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.AtHardCap = true }),
		},
		{
			name: "a grant recorded over the round's escalation is granted here",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				if _, err := RecordHardCapGrant(dir, time.Now()); err != nil {
					t.Fatalf("RecordHardCapGrant() = %v; want nil", err)
				}
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.GrantRound = 1 }),
		},
		{
			name: "a grant recorded over an escalation since rewritten is carried",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				if _, err := RecordHardCapGrant(dir, time.Now()); err != nil {
					t.Fatalf("RecordHardCapGrant() = %v; want nil", err)
				}
				if err := writeEscalation(dir, 1, EscalationBudget, "another brief\n", "notice", escalationState{}); err != nil {
					t.Fatalf("writeEscalation(round 1) = %v; want nil", err)
				}
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.GrantRound = 1; f.GrantCarried = true }),
		},
		{
			name: "a grant recorded in an earlier generation is carried over the same escalation bytes",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				if err := writeGenerationRecord(dir, generationRecord{Number: 1}); err != nil {
					t.Fatalf("writeGenerationRecord() = %v; want nil", err)
				}
				if _, err := RecordHardCapGrant(dir, time.Now()); err != nil {
					t.Fatalf("RecordHardCapGrant() = %v; want nil", err)
				}
				if err := writeGenerationRecord(dir, generationRecord{Number: 2}); err != nil {
					t.Fatalf("writeGenerationRecord() = %v; want nil", err)
				}
			},
			wantFound: true,
			want:      standard(func(f *EscalationFacts) { f.GrantRound = 1; f.GrantCarried = true }),
		},
		{
			name: "a record without the input marks reads as unread",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFile(t, escalationPath(dir, 1), "---\nround: 1\ncause: budget\n---\nbrief\n")
			},
			wantFound:      true,
			want:           standard(nil),
			wantUnreadable: []string{"predates its input marks"},
		},
		{
			name: "an earlier decision that does not read is named",
			layout: func(t *testing.T, dir string) {
				writeFactsFile(t, roundReviewPath(dir, 1), "review\n")
				writeFactsFile(t, circlingDecisionPath(dir, 1), "accept\n")
				writeFactsRound(t, dir, 2, EscalationBudget, escalationState{})
			},
			wantFound:      true,
			want:           standard(func(f *EscalationFacts) { f.Round = 2 }),
			wantUnreadable: []string{"circling decision"},
		},
		{
			name: "a round with no escalation record is not found",
			layout: func(t *testing.T, dir string) {
				writeFactsFile(t, roundReviewPath(dir, 1), decisionReviewContent(factsFindings()...))
				writeEvidenceLedger(t, dir, 1, factsLedger()...)
			},
		},
		{
			name:   "a run directory with no round is not found",
			layout: func(t *testing.T, dir string) {},
		},
		{
			name: "a malformed decision file is an error",
			layout: func(t *testing.T, dir string) {
				writeFactsRound(t, dir, 1, EscalationBudget, escalationState{})
				writeFactsFile(t, circlingDecisionPath(dir, 1), "accept\n")
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			tt.layout(t, dir)

			got, found, err := ReadEscalationFacts(dir)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ReadEscalationFacts() error = nil; want one")
				}
				return
			}
			if err != nil || found != tt.wantFound {
				t.Fatalf("ReadEscalationFacts() = (found %v, %v); want (found %v, nil)", found, err, tt.wantFound)
			}
			for _, text := range tt.wantUnreadable {
				if !strings.Contains(got.Unreadable, text) {
					t.Errorf("Unreadable = %q; want it to hold %q", got.Unreadable, text)
				}
			}
			if len(tt.wantUnreadable) == 0 && got.Unreadable != "" {
				t.Errorf("Unreadable = %q; want empty", got.Unreadable)
			}
			got.Unreadable = ""

			want := tt.want
			if tt.wantFound {
				want.ReviewPath = roundReviewPath(dir, want.Round)
				want.LedgerPath = ledgerPath(dir, want.Round)
				want.FixerReportPath = roundFixerReportPath(dir, want.Round)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ReadEscalationFacts() = %+v; want %+v", got, want)
			}
		})
	}
}
