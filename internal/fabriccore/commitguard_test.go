// commitguard_test.go tests which merge state refuses a commit.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCommitGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		recordExists bool
		probes       fabriccore.ForeignProbes
		want         fabriccore.CommitRefusal
	}{
		{"NoStateAllowsTheCommit", false, fabriccore.ForeignProbes{}, fabriccore.CommitRefusalNone},
		{"AMergeRecordRefuses", true, fabriccore.ForeignProbes{}, fabriccore.CommitRefusalMergeInProgress},
		{"ARecordWinsOverForeignState", true, fabriccore.ForeignProbes{CodeMergeHead: true}, fabriccore.CommitRefusalMergeInProgress},
		{"ACodeMergeHeadIsForeign", false, fabriccore.ForeignProbes{CodeMergeHead: true}, fabriccore.CommitRefusalForeignMergeState},
		{"CodeConflictedPathsAreForeign", false, fabriccore.ForeignProbes{CodeConflicted: []string{"a.txt"}}, fabriccore.CommitRefusalForeignMergeState},
		{"ARecordsMergeHeadIsForeign", false, fabriccore.ForeignProbes{RecordsMergeHead: true}, fabriccore.CommitRefusalForeignMergeState},
		{"RecordsConflictedPathsAreForeign", false, fabriccore.ForeignProbes{RecordsConflicted: []string{"b.md"}}, fabriccore.CommitRefusalForeignMergeState},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.CommitGuard(tt.recordExists, tt.probes); got != tt.want {
				t.Errorf("CommitGuard(%v, %+v) = %q; want %q", tt.recordExists, tt.probes, got, tt.want)
			}
		})
	}
}
