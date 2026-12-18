// tacklerrecords_linux_test.go covers a failed tackler attempt write, forced by a file size limit only Linux sets.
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

// writeTacklerAttemptOperation names the child operation that writes attempt 1 under its tackler directory.
const writeTacklerAttemptOperation = "write-tackler-attempt"

// limitedTacklerAttempt is the attempt the failed write and its retry both write.
var limitedTacklerAttempt = TacklerAttempt{Number: 1, PauseBefore: "Plan-Write"}

func init() {
	fsizekit.Register(writeTacklerAttemptOperation, func(tacklerDir string) error {
		return WriteTacklerAttempt(filepath.Join(tacklerDir, "1"), limitedTacklerAttempt)
	})
}

// TestListTacklerAttempts_FailedAttemptWriteListsNoAttempt fails an attempt record's write part-way.
// The listing that follows reads no attempt and no error, and lists the attempt once its write is retried.
func TestListTacklerAttempts_FailedAttemptWriteListsNoAttempt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tacklerDir := t.TempDir()
	dir := filepath.Join(tacklerDir, "1")

	if got := runUnderFileSizeLimit(t, writeTacklerAttemptOperation, 8, tacklerDir); got == "" {
		t.Fatal("WriteTacklerAttempt() under the file size limit = nil; want an error")
	}
	if got, err := ListTacklerAttempts(tacklerDir); err != nil || len(got) != 0 {
		t.Errorf("ListTacklerAttempts() after the failed write = %+v, %v; want none, nil", got, err)
	}
	if err := WriteTacklerAttempt(dir, limitedTacklerAttempt); err != nil {
		t.Fatalf("WriteTacklerAttempt() retried = %v; want nil", err)
	}
	got, err := ListTacklerAttempts(tacklerDir)
	if err != nil || len(got) != 1 || got[0].Number != 1 || got[0].Dir != dir {
		t.Errorf("ListTacklerAttempts() after the retry = %+v, %v; want attempt 1 in %s", got, err, dir)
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
