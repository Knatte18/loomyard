// moverecord_test.go covers the read and removal of the move record.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMoveRecord_ReadAndRemove(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	weft := filepath.Join(t.TempDir(), "beam-weft")

	if _, found, err := fabricengine.ReadMoveRecord(weft); err != nil || found {
		t.Fatalf("ReadMoveRecord(no record) = (found %v, %v); want not found", found, err)
	}
	if _, err := os.Stat(fabriclayout.RecordsLockDirPath(weft)); !os.IsNotExist(err) {
		t.Errorf("reading an absent record created the lock directory (stat error %v); want nothing created", err)
	}

	want := fabriclayout.MoveRecord{A: "a", B: "b", Kind: fabriclayout.MoveKindIntegrate, U: "abc123", PID: 42}
	writeMoveRecord(t, weft, want)
	got, found, err := fabricengine.ReadMoveRecord(weft)
	if err != nil || !found || got != want {
		t.Errorf("ReadMoveRecord = (%+v, %v, %v); want (%+v, true, nil)", got, found, err, want)
	}

	if err := fabricengine.RemoveMoveRecord(weft); err != nil {
		t.Fatalf("RemoveMoveRecord: %v", err)
	}
	if _, found, err := fabricengine.ReadMoveRecord(weft); err != nil || found {
		t.Errorf("ReadMoveRecord after removal = (found %v, %v); want not found", found, err)
	}
	if err := fabricengine.RemoveMoveRecord(weft); err != nil {
		t.Errorf("RemoveMoveRecord of an absent record = %v; want nil", err)
	}
}
