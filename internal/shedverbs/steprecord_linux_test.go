// steprecord_linux_test.go covers a failed step envelope write, forced by a file size limit only Linux sets.

package shedverbs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeStepEnvelopeOperation names the child operation that writes step aaaa's envelope record in its steps directory.
const writeStepEnvelopeOperation = "write-step-envelope"

// init registers the child operation named by writeStepEnvelopeOperation.
func init() {
	fsizekit.Register(writeStepEnvelopeOperation, func(dir string) error {
		if _, wrote := newStepRecorder(dir, "aaaa", buildvcs.Identity{}).write([]byte(`{"ok":true,"outcome":"done"}`)); !wrote {
			return errors.New("the envelope record was not written")
		}
		return nil
	})
}

func TestStepRecorder_FailedEnvelopeWriteLeavesTheStepUnfinished(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "steps")
	newStepRecorder(dir, "aaaa", buildvcs.Identity{}).begin()

	if got := fsizekit.RunUnderLimit(t, writeStepEnvelopeOperation, 8, dir); got == "" {
		t.Fatal("write() under the file size limit reported the record written; want false")
	}
	if pid, running := RunningStepPID(dir); !running || pid != os.Getpid() {
		t.Errorf("RunningStepPID() = (%d, %v); want (%d, true)", pid, running, os.Getpid())
	}
	if last := lastStepOf(dir, buildvcs.Identity{}); last == nil || last.Finished || last.EnvelopePath != "" {
		t.Errorf("lastStepOf() = %+v; want step aaaa unfinished with no envelope path", last)
	}
}
