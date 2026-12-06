package discussionparser

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIdentityText(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	base := recordWithOpenRisks("\nrisk text.\n\n")

	tests := []struct {
		name      string
		change    func(t *testing.T, base string) string
		wantEqual bool
	}{
		{
			name: "CarryOverBlockWrittenByWriteCarryOver",
			change: func(t *testing.T, base string) string {
				path := writeRecord(t, base)
				if err := WriteCarryOver(path, carryOverEntry("Plan-Review", "cache-key")); err != nil {
					t.Fatalf("WriteCarryOver() error = %v; want nil", err)
				}
				return readFile(t, path)
			},
			wantEqual: true,
		},
		{
			name: "AddedDecisionWrittenByAppendDecision",
			change: func(t *testing.T, base string) string {
				decisionPath, supportPath := writeFixture(t, t.TempDir(), base, "log")
				if findings, err := AppendDecision(decisionPath, supportPath, addedDecision()); err != nil || len(findings) != 0 {
					t.Fatalf("AppendDecision() = %v, %v; want no findings and nil", findings, err)
				}
				return readFile(t, decisionPath)
			},
			wantEqual: true,
		},
		{
			name: "TwoAddedDecisionsAndACarryOverBlock",
			change: func(t *testing.T, base string) string {
				decisionPath, supportPath := writeFixture(t, t.TempDir(), base, "log")
				second := addedDecision()
				second.Title = "Drop the cache"
				for _, d := range []AddedDecision{addedDecision(), second} {
					if findings, err := AppendDecision(decisionPath, supportPath, d); err != nil || len(findings) != 0 {
						t.Fatalf("AppendDecision() = %v, %v; want no findings and nil", findings, err)
					}
				}
				if err := WriteCarryOver(decisionPath, carryOverEntry("Plan-Review", "cache-key")); err != nil {
					t.Fatalf("WriteCarryOver() error = %v; want nil", err)
				}
				return readFile(t, decisionPath)
			},
			wantEqual: true,
		},
		{
			name: "TwoRulingsWrittenByWriteRuling",
			change: func(t *testing.T, base string) string {
				path := writeRecord(t, base)
				for _, ruling := range []Ruling{testRuling("arbiter-1", "keep the guard"), testRuling("parent-1", "drop the retry")} {
					if err := WriteRuling(path, ruling); err != nil {
						t.Fatalf("WriteRuling() error = %v; want nil", err)
					}
				}
				return readFile(t, path)
			},
			wantEqual: true,
		},
		{
			name: "ProseWrittenUnderARuling",
			change: func(t *testing.T, base string) string {
				path := writeRecord(t, base)
				if err := WriteRuling(path, testRuling("arbiter-1", "keep the guard")); err != nil {
					t.Fatalf("WriteRuling() error = %v; want nil", err)
				}
				return readFile(t, path) + "\nA writer's own line.\n"
			},
		},
		{
			name: "DecisionProseEdited",
			change: func(t *testing.T, base string) string {
				return strings.Replace(base, "## Decisions\n\nbody text.", "## Decisions\n\nbody text, edited.", 1)
			},
		},
		{
			name: "OpenRisksProseEdited",
			change: func(t *testing.T, base string) string {
				return strings.Replace(base, "risk text.", "risk text, edited.", 1)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			changed := tt.change(t, base)
			got := string(IdentityText([]byte(changed)))
			want := string(IdentityText([]byte(base)))
			if tt.wantEqual && got != want {
				t.Errorf("IdentityText(changed) mismatch:\n got %q\nwant %q", got, want)
			}
			if !tt.wantEqual && got == want {
				t.Errorf("IdentityText(changed) = IdentityText(base); want a different text")
			}
		})
	}
}
