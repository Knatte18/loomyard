package shedadapters

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReviewRound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		reviews   []int
		fixed     []int
		wantRound int
		wantFixed int
	}{
		{"no files", nil, nil, 0, 0},
		{"one review, no fixer report", []int{1}, nil, 1, 0},
		{"three reviews, two fixer reports", []int{1, 2, 3}, []int{1, 2}, 3, 2},
		{"a gap stops the scan before later rounds", []int{1, 3}, nil, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, round := range tt.reviews {
				writeRoundFile(t, roundReviewPath(dir, round))
			}
			for _, round := range tt.fixed {
				writeRoundFile(t, roundFixerReportPath(dir, round))
			}
			if got, err := ReviewRound(dir); err != nil || got != tt.wantRound {
				t.Errorf("ReviewRound(%q) = %d, %v; want %d, nil", dir, got, err, tt.wantRound)
			}
			if got, err := FixedRound(dir); err != nil || got != tt.wantFixed {
				t.Errorf("FixedRound(%q) = %d, %v; want %d, nil", dir, got, err, tt.wantFixed)
			}
		})
	}
}

func TestResolveRound_MissingRunDirReturnsError(t *testing.T) {
	tiergate.Require(t, 0)
	dir := filepath.Join(t.TempDir(), "does-not-exist")

	got, err := ReviewRound(dir)
	if err == nil {
		t.Fatalf("ReviewRound(%q) = %d, nil; want a non-nil error", dir, got)
	}
}

//testtiming:keep pins the on-disk filename spellings the producers and stencils name, which no behavior test asserts byte for byte
func TestRoundPathHelpers_PinExactFilenameSpellings(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		fn   func(runDir string, round int) string
		want string
	}{
		{name: "verdictPath", fn: verdictPath, want: "round-5/judge/round-5-bouncer-verdict.md"},
		{name: "ledgerPath", fn: ledgerPath, want: "round-5/judge/round-5-bouncer-ledger.md"},
		{name: "FocusPath", fn: FocusPath, want: "round-5/focus/round-5-focus.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.fn("/run", 5)
			want := filepath.Join("/run", filepath.FromSlash(tt.want))
			if got != want {
				t.Errorf("%s(%q, 5) = %q; want %q", tt.name, "/run", got, want)
			}
		})
	}
}

func TestReviewRounds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		names []string
		want  RoundSummary
	}{
		{
			name:  "a focus-only round is not a round",
			names: []string{"round-1-review.md", "round-2-review.md", "round-3-focus.md"},
			want:  RoundSummary{Rounds: 2, Outcome: RoundOutcomeAccepted},
		},
		{
			name:  "circling decision wins over an escalation file",
			names: []string{"round-1-review.md", "round-2-review.md", "round-2-circling-decision.md", "round-2-escalation.md"},
			want:  RoundSummary{Rounds: 2, Outcome: RoundOutcomeCirclingDecided, EscalatedRounds: []int{2}},
		},
		{
			name:  "last round with only an escalation file",
			names: []string{"round-1-review.md", "round-2-review.md", "round-2-escalation.md"},
			want:  RoundSummary{Rounds: 2, Outcome: RoundOutcomeEscalated, EscalatedRounds: []int{2}},
		},
		{
			name:  "an earlier escalation still lands in EscalatedRounds",
			names: []string{"round-1-review.md", "round-1-escalation.md", "round-2-review.md"},
			want:  RoundSummary{Rounds: 2, Outcome: RoundOutcomeAccepted, EscalatedRounds: []int{1}},
		},
		{
			name:  "files in their round and role folders are read by base name",
			names: []string{"round-1/reviewer/round-1-review.md", "round-2/reviewer/round-2-review.md", "round-2-escalation.md"},
			want:  RoundSummary{Rounds: 2, Outcome: RoundOutcomeEscalated, EscalatedRounds: []int{2}},
		},
		{name: "empty list", want: RoundSummary{}},
		{
			name:  "unrecognised names are ignored",
			names: []string{"round-x-review.md", "notes.md", "round-1-review.md"},
			want:  RoundSummary{Rounds: 1, Outcome: RoundOutcomeAccepted},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ReviewRounds(tt.names); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ReviewRounds(%v) = %+v; want %+v", tt.names, got, tt.want)
			}
		})
	}

	outputRounds := []struct {
		path      string
		wantRound int
		wantOK    bool
	}{
		{"round-1-review.md", 1, true},
		{"round-2-circling-decision.md", 2, true},
		{"/x/round-3-review.md", 3, true},
		{"round-3-fixer-report.md", 3, true},
		{"round-0-review.md", 0, false},
		{"round-x-review.md", 0, false},
		{"notes.md", 0, false},
		{"", 0, false},
	}
	for _, tt := range outputRounds {
		if round, ok := OutputRound(tt.path); round != tt.wantRound || ok != tt.wantOK {
			t.Errorf("OutputRound(%q) = %d, %t; want %d, %t", tt.path, round, ok, tt.wantRound, tt.wantOK)
		}
	}
}
