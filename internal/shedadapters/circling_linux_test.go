// circling_linux_test.go covers circling decision writes that fail part-way, under a file size limit only Linux sets.
// A child of the test binary makes each limited write, so the limit binds no other write of the test process.

package shedadapters

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// circlingWriteLimitBytes is a file size limit below the length of every rendered decision file.
const circlingWriteLimitBytes = 8

// The operations the circling test runs in a child under the file size limit, each on round 1 of the run directory.
const (
	recordCirclingAcceptOperation = "record-circling-accept"
	settleCirclingAcceptOperation = "settle-circling-accept"
)

func init() {
	fsizekit.Register(recordCirclingAcceptOperation, func(dir string) error {
		_, _, err := RecordCirclingDecision(dir, CirclingAccept)
		return err
	})
	fsizekit.Register(settleCirclingAcceptOperation, func(dir string) error { return settleCirclingAccept(dir, 1) })
}

// TestCirclingDecision_FailedWriteLeavesTheRoundDecidable fails a decision write part-way, then a settle.
// The round still awaits a decision after the first, and still holds its pending accept after the second;
// each write succeeds when retried.
func TestCirclingDecision_FailedWriteLeavesTheRoundDecidable(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := t.TempDir()
	layoutCirclingRun(t, dir, 1, "CIRCLING")
	writeEscalationRecord(t, dir, EscalationCircling)

	if got := runUnderFileSizeLimit(t, recordCirclingAcceptOperation, circlingWriteLimitBytes, dir); got == "" {
		t.Fatal("RecordCirclingDecision() under the file size limit = nil; want an error")
	}
	if round, _, pending, err := PendingEscalation(dir); err != nil || !pending || round != 1 {
		t.Errorf("PendingEscalation() after the failed write = (%d, pending %v, %v); want (1, true, nil)", round, pending, err)
	}
	if _, _, err := RecordCirclingDecision(dir, CirclingAccept); err != nil {
		t.Fatalf("RecordCirclingDecision() retried = %v; want nil", err)
	}

	if got := runUnderFileSizeLimit(t, settleCirclingAcceptOperation, circlingWriteLimitBytes, dir); got == "" {
		t.Fatal("settleCirclingAccept() under the file size limit = nil; want an error")
	}
	decision, _, settled, exists, err := readCirclingDecision(dir, 1)
	if err != nil || !exists || settled || decision != CirclingAccept {
		t.Errorf("readCirclingDecision() after the failed settle = (%q, settled %v, exists %v, %v); want (%q, false, true, nil)", decision, settled, exists, err, CirclingAccept)
	}
	if err := settleCirclingAccept(dir, 1); err != nil {
		t.Errorf("settleCirclingAccept() retried = %v; want nil", err)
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
