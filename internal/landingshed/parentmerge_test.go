// parentmerge_test.go covers the branch point rule and the aligned-tip write over a merge record in a temp directory.

package landingshed_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBranchPoint pins that a merge record's merged tip wins over the merge base.
// It also pins that no record and an undecodable one read the merge base, whose own error is returned.
func TestBranchPoint(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	errBase := errors.New("no merge base")
	tests := []struct {
		name   string
		record *landingshed.MergeRecord
		// raw is written as the record's content when set.
		raw     string
		base    string
		baseErr error
		want    string
		wantErr error
	}{
		{name: "NoRecordReadsTheMergeBase", base: "base", want: "base"},
		{name: "ARecordWithAMergedTipWins", record: &landingshed.MergeRecord{MergedTip: "tip"}, base: "base", want: "tip"},
		{name: "ARecordWithNoMergedTipReadsTheMergeBase", record: &landingshed.MergeRecord{}, base: "base", want: "base"},
		{name: "AnUndecodableRecordReadsTheMergeBase", raw: "merged_tip: [", base: "base", want: "base"},
		{name: "TheMergeBaseErrorIsReturned", baseErr: errBase, wantErr: errBase},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "merge-record.yaml")
			if tt.record != nil {
				if err := landingshed.WriteMergeRecord(path, *tt.record); err != nil {
					t.Fatal(err)
				}
			}
			if tt.raw != "" {
				if err := os.WriteFile(path, []byte(tt.raw), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := landingshed.BranchPoint(path, func() (string, error) { return tt.base, tt.baseErr })
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("BranchPoint() = %q, %v; want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// TestSetAlignedTip pins that the aligned tip is set with every other field kept, and that an absent record is refused.
func TestSetAlignedTip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	path := filepath.Join(t.TempDir(), "merge-record.yaml")
	if err := landingshed.SetAlignedTip(path, "tip"); err == nil {
		t.Errorf("SetAlignedTip() with no record = nil; want an error")
	}
	if err := landingshed.WriteMergeRecord(path, landingshed.MergeRecord{ParentBranch: "main", MergedTip: "tip"}); err != nil {
		t.Fatal(err)
	}
	if err := landingshed.SetAlignedTip(path, "tip"); err != nil {
		t.Fatalf("SetAlignedTip() = %v; want nil", err)
	}
	got, found, err := landingshed.ReadMergeRecord(path)
	want := landingshed.MergeRecord{ParentBranch: "main", MergedTip: "tip", AlignedTip: "tip"}
	if err != nil || !found || got.ParentBranch != want.ParentBranch || got.MergedTip != want.MergedTip || got.AlignedTip != want.AlignedTip {
		t.Errorf("ReadMergeRecord() = %+v, %v, %v; want %+v", got, found, err, want)
	}
}
