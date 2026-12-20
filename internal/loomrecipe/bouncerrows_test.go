// bouncerrows_test.go covers the lookups over a recipe's Bouncer and Finalize rows.

package loomrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIsFinalizeRow(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		row  string
		want bool
	}{
		{loomshed.NameFinalize, true},
		{loomshed.NamePRReview, false},
		{loomshed.NameHardenBouncer, false},
		{"No-Such-Row", false},
	}
	for _, tt := range tests {
		got, err := IsFinalizeRow(tt.row)
		if err != nil || got != tt.want {
			t.Errorf("IsFinalizeRow(%q) = %v, %v; want %v, nil", tt.row, got, err, tt.want)
		}
	}
}

func TestBouncerRunSubdir(t *testing.T) {
	tiergate.Require(t, 0)
	bouncers := map[string]string{
		loomshed.NameDiscussionBouncer: "discussion",
		loomshed.NamePlanBouncer:       "plan",
		loomshed.NameCodeBouncer:       "code",
		loomshed.NameHardenBouncer:     "harden",
	}
	for row, want := range bouncers {
		got, ok, err := BouncerRunSubdir(row)
		if err != nil || !ok || got != want {
			t.Errorf("BouncerRunSubdir(%q) = %q, %v, %v; want %q, true, nil", row, got, ok, err, want)
		}
	}

	for _, row := range []string{loomshed.NameDiscussionBurlerReview, loomshed.NameDiscussionBurlerFix, loomshed.NameHardenBurlerReview, loomshed.NamePRReview, "No-Such-Row"} {
		got, ok, err := BouncerRunSubdir(row)
		if err != nil || ok || got != "" {
			t.Errorf("BouncerRunSubdir(%q) = %q, %v, %v; want empty, false, nil", row, got, ok, err)
		}
	}
}
