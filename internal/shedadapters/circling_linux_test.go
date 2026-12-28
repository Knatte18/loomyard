// circling_linux_test.go covers circling decision writes that fail part-way, under a file size limit only Linux sets.
// A child of the test binary makes each limited write, so the limit binds no other write of the test process.

package shedadapters

import (
	"testing"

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

// init registers the operations the circling test runs in a child under the file size limit.
func init() {
	fsizekit.Register(recordCirclingAcceptOperation, func(dir string) error {
		_, _, err := RecordCirclingDecision(dir, CirclingAccept)
		return err
	})
	fsizekit.Register(settleCirclingAcceptOperation, func(dir string) error { return settleCirclingAccept(dir, 1) })
}

func TestCirclingDecision_FailedWriteLeavesTheRoundDecidable(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := t.TempDir()
	layoutCirclingRun(t, dir, 1, "CIRCLING")
	writeEscalationRecord(t, dir, EscalationCircling)

	if got := fsizekit.RunUnderLimit(t, recordCirclingAcceptOperation, circlingWriteLimitBytes, dir); got == "" {
		t.Fatal("RecordCirclingDecision() under the file size limit = nil; want an error")
	}
	if round, _, pending, err := PendingEscalation(dir); err != nil || !pending || round != 1 {
		t.Errorf("PendingEscalation() after the failed write = (%d, pending %v, %v); want (1, true, nil)", round, pending, err)
	}
	if _, _, err := RecordCirclingDecision(dir, CirclingAccept); err != nil {
		t.Fatalf("RecordCirclingDecision() retried = %v; want nil", err)
	}

	if got := fsizekit.RunUnderLimit(t, settleCirclingAcceptOperation, circlingWriteLimitBytes, dir); got == "" {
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
