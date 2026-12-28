// attemptrecords_linux_test.go covers a failed attempt write, forced by a file size limit only Linux sets.
// A child of the test binary makes the limited write, so the limit binds no other write of the test process.

package sheddriver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeAttemptOperation names the child operation that writes attempt 1 under its attempts root.
const writeAttemptOperation = "write-attempt"

// limitedAttempt is the attempt the failed write and its retry both write.
var limitedAttempt = Attempt{Number: 1, PauseBefore: "Plan-Write"}

// init registers the child operation writeAttemptOperation, which writes limitedAttempt.
func init() {
	fsizekit.Register(writeAttemptOperation, func(root string) error {
		return WriteAttempt(filepath.Join(root, "1"), limitedAttempt)
	})
}

func TestListAttempts_FailedAttemptWriteListsNoAttempt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, "1")

	if got := runUnderFileSizeLimit(t, writeAttemptOperation, 8, root); got == "" {
		t.Fatal("WriteAttempt() under the file size limit = nil; want an error")
	}
	if got, err := ListAttempts(root); err != nil || len(got) != 0 {
		t.Errorf("ListAttempts() after the failed write = %+v, %v; want none, nil", got, err)
	}
	if err := WriteAttempt(dir, limitedAttempt); err != nil {
		t.Fatalf("WriteAttempt() retried = %v; want nil", err)
	}
	got, err := ListAttempts(root)
	if err != nil || len(got) != 1 || got[0].Number != 1 || got[0].Dir != dir {
		t.Errorf("ListAttempts() after the retry = %+v, %v; want attempt 1 in %s", got, err, dir)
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
