// storedrecord_test.go covers the first-start gate for a stored decision record.

package loomcore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStoredRecordStartRefusal covers every fact combination the first-start gate tells apart.
func TestStoredRecordStartRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cause := errors.New("boom")
	noRecord := errors.New("t1 holds no record; way forward: run it as tapestry")
	const wayForward = "; way forward: fix the cause it names, then run the verb again"

	tests := []struct {
		name  string
		facts loomcore.StoredRecordFacts
		// want is the refusal's text, empty for a start that passes.
		want string
		// wantCause is an error the refusal must wrap.
		wantCause error
		// wantReadsBoard is what ReadsBoard reports for the facts.
		wantReadsBoard bool
	}{
		{
			name:  "AStartOverAnExistingStatusFilePasses",
			facts: loomcore.StoredRecordFacts{StatusExists: true, NeedsRecord: true, NoRecordRefusal: noRecord},
		},
		{
			name:  "ARecipeThatWritesItsOwnRecordPasses",
			facts: loomcore.StoredRecordFacts{NeedsRecord: false, NoRecordRefusal: noRecord},
		},
		{
			name:           "AnEntryWithAStoredRecordPasses",
			facts:          loomcore.StoredRecordFacts{NeedsRecord: true, RecordFound: true, NoRecordRefusal: noRecord},
			wantReadsBoard: true,
		},
		{
			name:           "AnEntryWithNoStoredRecordIsRefusedWithItsRenderedRefusal",
			facts:          loomcore.StoredRecordFacts{NeedsRecord: true, NoRecordRefusal: noRecord},
			want:           noRecord.Error(),
			wantCause:      noRecord,
			wantReadsBoard: true,
		},
		{
			name:           "ABoardThatDoesNotOpenIsRefusedNamingTheWayForward",
			facts:          loomcore.StoredRecordFacts{NeedsRecord: true, BoardOpenErr: cause, NoRecordRefusal: noRecord},
			want:           "loom: open the board to read the entry's stored decision record: boom" + wayForward,
			wantCause:      cause,
			wantReadsBoard: true,
		},
		{
			name:           "ABoardThatDoesNotReadIsRefusedNamingTheWayForward",
			facts:          loomcore.StoredRecordFacts{NeedsRecord: true, RecordReadErr: cause, NoRecordRefusal: noRecord},
			want:           "loom: read the entry's stored decision record: boom" + wayForward,
			wantCause:      cause,
			wantReadsBoard: true,
		},
		{
			name:      "AStatusFileThatCannotBeProbedIsRefusedNamingTheWayForward",
			facts:     loomcore.StoredRecordFacts{StatusProbeErr: cause, NeedsRecord: true, NoRecordRefusal: noRecord},
			want:      "loom: probe the run's status file: boom" + wayForward,
			wantCause: cause,
		},
		{
			name:      "ARecipeThatCannotBeJudgedIsRefusedWithTheCause",
			facts:     loomcore.StoredRecordFacts{NeedsRecordErr: cause, NoRecordRefusal: noRecord},
			want:      "boom",
			wantCause: cause,
		},
		{
			name:  "ARecipeThatCannotBeJudgedPassesOverAnExistingStatusFile",
			facts: loomcore.StoredRecordFacts{StatusExists: true, NeedsRecordErr: cause, NoRecordRefusal: noRecord},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := loomcore.StoredRecordStartRefusal(tt.facts)
			switch {
			case tt.want == "" && got != nil:
				t.Errorf("StoredRecordStartRefusal() = %q; want the start to pass", got)
			case tt.want != "" && got == nil:
				t.Errorf("StoredRecordStartRefusal() = nil; want %q", tt.want)
			case tt.want != "" && got.Error() != tt.want:
				t.Errorf("StoredRecordStartRefusal() = %q; want %q", got, tt.want)
			}
			if tt.wantCause != nil && !errors.Is(got, tt.wantCause) {
				t.Errorf("StoredRecordStartRefusal() = %v; want it to wrap %v", got, tt.wantCause)
			}
			if got := tt.facts.ReadsBoard(); got != tt.wantReadsBoard {
				t.Errorf("ReadsBoard() = %v; want %v", got, tt.wantReadsBoard)
			}
		})
	}
}
