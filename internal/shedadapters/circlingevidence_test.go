package shedadapters

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCirclingEvidence(t *testing.T) {
	tiergate.Require(t, 0)
	gating := func(key, status string) evidenceEntry {
		return evidenceEntry{key, status, "design", "MEDIUM"}
	}

	tests := []struct {
		name  string
		setup func(t *testing.T, dir string)
		want  string
	}{
		{
			name: "gating key open in rounds 1 and 3, resolved in 2, is evidence",
			setup: func(t *testing.T, dir string) {
				writeEvidenceLedger(t, dir, 1, gating("alpha", "open"))
				writeEvidenceLedger(t, dir, 2, gating("alpha", "resolved"))
				writeEvidenceLedger(t, dir, 3, gating("alpha", "open"))
			},
			want: "[alpha]",
		},
		{
			name: "unchanged gating and blocking scope keys open in 2 and 3 are evidence, sorted",
			setup: func(t *testing.T, dir string) {
				scope := evidenceEntry{"zeta", "open", "scope", "BLOCKING"}
				writeEvidenceLedger(t, dir, 2, scope, gating("alpha", "open"))
				writeEvidenceLedger(t, dir, 3, scope, gating("alpha", "open"))
			},
			want: "[alpha zeta]",
		},
		{
			name: "non-gating recurring key is not evidence",
			setup: func(t *testing.T, dir string) {
				low := evidenceEntry{"alpha", "open", "design", "LOW"}
				writeEvidenceLedger(t, dir, 2, low)
				writeEvidenceLedger(t, dir, 3, low)
			},
			want: "[]",
		},
		{
			name: "new gating keys only at round 3 are not evidence",
			setup: func(t *testing.T, dir string) {
				writeEvidenceLedger(t, dir, 1, gating("old", "open"))
				writeEvidenceLedger(t, dir, 2, gating("old", "resolved"))
				writeEvidenceLedger(t, dir, 3, gating("n1", "open"), gating("n2", "open"), gating("n3", "open"))
			},
			want: "[]",
		},
		{
			name: "key resolved in ledger 3 is not evidence",
			setup: func(t *testing.T, dir string) {
				writeEvidenceLedger(t, dir, 2, gating("alpha", "open"))
				writeEvidenceLedger(t, dir, 3, gating("alpha", "resolved"))
			},
			want: "[]",
		},
		{
			name: "missing ledger 3 gives none",
			setup: func(t *testing.T, dir string) {
				writeEvidenceLedger(t, dir, 1, gating("alpha", "open"))
				writeEvidenceLedger(t, dir, 2, gating("alpha", "open"))
			},
			want: "[]",
		},
		{
			name: "unparseable earlier ledger contributes no rounds",
			setup: func(t *testing.T, dir string) {
				if err := os.WriteFile(ledgerPath(dir, 2), []byte("not a ledger"), 0o644); err != nil {
					t.Fatalf("WriteFile = %v; want nil", err)
				}
				writeEvidenceLedger(t, dir, 3, gating("alpha", "open"))
			},
			want: "[]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.setup(t, dir)
			got := fmt.Sprint(circlingEvidence(dir, 3))
			if got != tt.want {
				t.Errorf("circlingEvidence(dir, 3) = %s; want %s", got, tt.want)
			}
		})
	}
}
