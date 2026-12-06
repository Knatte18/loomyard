// replacedrecord_test.go covers the choice of the commit that wrote the decision record by a replace.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestNewestReplacedRecordCommit pins that the newest replace naming the record wins when it is after the snapshot.
// A replace naming another path is no base however new it is, and a replace not after the snapshot is none.
func TestNewestReplacedRecordCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		commits   []loomcore.ReplaceCommit
		want      string
		wantFound bool
	}{
		{"NoCommitFindsNothing", nil, "", false},
		{"NoCommitNamingTheRecordFindsNothing", []loomcore.ReplaceCommit{{SHA: "a", AfterSince: true}}, "", false},
		{
			"TheNewestNamingCommitWinsOverANewerReplaceOfAnotherPath",
			[]loomcore.ReplaceCommit{{SHA: "other", AfterSince: true}, {SHA: "newest", NamesRecord: true, AfterSince: true}, {SHA: "older", NamesRecord: true, AfterSince: true}},
			"newest", true,
		},
		{
			"ANewestNamingCommitNotAfterTheSnapshotFindsNothingEvenWhenAnOlderOneIsAfter",
			[]loomcore.ReplaceCommit{{SHA: "newest", NamesRecord: true}, {SHA: "older", NamesRecord: true, AfterSince: true}},
			"", false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := loomcore.NewestReplacedRecordCommit(tt.commits)
			if got != tt.want || found != tt.wantFound {
				t.Errorf("NewestReplacedRecordCommit(%+v) = %q, %v; want %q, %v", tt.commits, got, found, tt.want, tt.wantFound)
			}
		})
	}
}
