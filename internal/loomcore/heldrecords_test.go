// heldrecords_test.go covers which records commit a new landing holds back.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOldestHeldRecords pins that an earlier records commit stays held while origin lacks it.
// The current records commit must also descend from it.
func TestOldestHeldRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		facts loomcore.HeldRecordsFacts
		want  string
	}{
		{"NoStandingLandingHoldsTheCurrentCommit", loomcore.HeldRecordsFacts{Records: "r2"}, "r2"},
		{"AnEarlierCommitTheCurrentOneDescendsFromStaysHeldWithNoUpstream", loomcore.HeldRecordsFacts{Records: "r2", Earlier: "r1", EarlierIsAncestorOfRecords: true}, "r1"},
		{"AnEarlierCommitOriginLacksStaysHeld", loomcore.HeldRecordsFacts{Records: "r2", Earlier: "r1", EarlierIsAncestorOfRecords: true, UpstreamTracked: true}, "r1"},
		{"AnEarlierCommitOriginHoldsIsLetGo", loomcore.HeldRecordsFacts{Records: "r2", Earlier: "r1", EarlierIsAncestorOfRecords: true, UpstreamTracked: true, EarlierOnOrigin: true}, "r2"},
		{"AnEarlierCommitTheCurrentOneDoesNotDescendFromIsLetGo", loomcore.HeldRecordsFacts{Records: "r2", Earlier: "r1", UpstreamTracked: true}, "r2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.OldestHeldRecords(tt.facts); got != tt.want {
				t.Errorf("OldestHeldRecords(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}
