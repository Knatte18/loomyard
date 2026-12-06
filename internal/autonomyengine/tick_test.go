// tick_test.go pins the tick record's freshness bound and its absent reading.

package autonomyengine_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTickRecord_FreshUntilStaleAfter(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	paths := autonomyengine.PathsAt(t.TempDir())
	if _, found, err := autonomyengine.ReadTick(paths); err != nil || found {
		t.Fatalf("ReadTick(absent) = (_, %v, %v); want (_, false, nil)", found, err)
	}

	written := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	if err := autonomyengine.WriteTick(paths, written); err != nil {
		t.Fatalf("WriteTick: %v", err)
	}
	record, found, err := autonomyengine.ReadTick(paths)
	if err != nil || !found {
		t.Fatalf("ReadTick = (_, %v, %v); want (_, true, nil)", found, err)
	}
	if !record.At.Equal(written) {
		t.Errorf("ReadTick().At = %v; want %v", record.At, written)
	}

	tests := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"JustWritten", written, true},
		{"OneSecondBeforeStaleAfter", written.Add(5*time.Minute - time.Second), true},
		{"AtStaleAfter", written.Add(5 * time.Minute), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := record.FreshAt(tt.now); got != tt.want {
				t.Errorf("FreshAt(%v) = %v; want %v", tt.now, got, tt.want)
			}
		})
	}
}
