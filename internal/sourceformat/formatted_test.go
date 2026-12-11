// formatted_test.go covers the formatted-trees record: what it names as formatted into a tree, and what it keeps.

package sourceformat_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTreesFormattedInto(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	record := func(t *testing.T, gateDir, from, to string) {
		t.Helper()
		if err := sourceformat.RecordFormatted(gateDir, from, to, now); err != nil {
			t.Fatalf("RecordFormatted(%s, %s): %v", from, to, err)
		}
	}

	t.Run("FollowsEveryFormatStepBackFromTheTree", func(t *testing.T) {
		t.Parallel()
		gateDir := t.TempDir()
		record(t, gateDir, "t1", "t2")
		record(t, gateDir, "t2", "t3")
		record(t, gateDir, "x", "y")
		if got, want := sourceformat.TreesFormattedInto(gateDir, "t3"), []string{"t2", "t1"}; !slices.Equal(got, want) {
			t.Errorf("TreesFormattedInto(t3) = %v; want %v", got, want)
		}
		if got := sourceformat.TreesFormattedInto(gateDir, "t1"); got != nil {
			t.Errorf("TreesFormattedInto(t1) = %v; want nil, since no step made t1", got)
		}
	})

	t.Run("AnAbsentRecordNamesNone", func(t *testing.T) {
		t.Parallel()
		if got := sourceformat.TreesFormattedInto(filepath.Join(t.TempDir(), "absent"), "t"); got != nil {
			t.Errorf("TreesFormattedInto over an absent record = %v; want nil", got)
		}
	})

	t.Run("KeepsTheFiftyPairsWrittenLast", func(t *testing.T) {
		t.Parallel()
		gateDir := t.TempDir()
		for i := range 51 {
			record(t, gateDir, fmt.Sprintf("from-%d", i), fmt.Sprintf("to-%d", i))
		}
		if got := sourceformat.TreesFormattedInto(gateDir, "to-0"); got != nil {
			t.Errorf("TreesFormattedInto(to-0) = %v; want nil, since the first pair was dropped", got)
		}
		if got, want := sourceformat.TreesFormattedInto(gateDir, "to-50"), []string{"from-50"}; !slices.Equal(got, want) {
			t.Errorf("TreesFormattedInto(to-50) = %v; want %v", got, want)
		}
	})
}
