// steprecord_linux_test.go covers a failed step envelope write, forced by a file size limit only Linux sets.
// A child of the test binary makes the limited write, so the limit binds no other write of the test process.

package shedverbs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeStepEnvelopeOperation names the child operation that writes step aaaa's envelope record in its steps directory.
const writeStepEnvelopeOperation = "write-step-envelope"

func init() {
	fsizekit.Register(writeStepEnvelopeOperation, func(dir string) error {
		if _, wrote := newStepRecorder(dir, "aaaa", buildvcs.Identity{}).write([]byte(`{"ok":true,"outcome":"done"}`)); !wrote {
			return errors.New("the envelope record was not written")
		}
		return nil
	})
}

// TestStepRecorder_FailedEnvelopeWriteLeavesTheStepUnfinished fails a step's envelope record write part-way.
// The step still reads as running with this process's pid, and the last step reads as unfinished.
func TestStepRecorder_FailedEnvelopeWriteLeavesTheStepUnfinished(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "steps")
	newStepRecorder(dir, "aaaa", buildvcs.Identity{}).begin()

	if got := runUnderFileSizeLimit(t, writeStepEnvelopeOperation, 8, dir); got == "" {
		t.Fatal("write() under the file size limit reported the record written; want false")
	}
	if pid, running := RunningStepPID(dir); !running || pid != os.Getpid() {
		t.Errorf("RunningStepPID() = (%d, %v); want (%d, true)", pid, running, os.Getpid())
	}
	if last := lastStepOf(dir, buildvcs.Identity{}); last == nil || last.Finished || last.EnvelopePath != "" {
		t.Errorf("lastStepOf() = %+v; want step aaaa unfinished with no envelope path", last)
	}
}

// runUnderFileSizeLimit runs the operation registered as name on dir in a child of the test binary.
// The child runs under a file size limit of limitBytes.
// It returns the text of the error the operation returned, empty for nil.
func runUnderFileSizeLimit(t *testing.T, name string, limitBytes uint64, dir string) string {
	t.Helper()
	cmd := execkit.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), fsizekit.ChildEnviron(name, limitBytes, dir)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child running %s under a %d-byte file size limit: %v\n%s", name, limitBytes, err, stderr.String())
	}
	return string(out)
}
