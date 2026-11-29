// pendingteardown_test.go covers the list of pending-teardown records against a hub directory with no git.

package fabricengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPendingTeardowns covers the list of remote teardowns whose child ended before its job did.
// A hub's record is listed with what finishes it.
// A record whose lock a process holds exclusive belongs to a running teardown and is not listed.
func TestPendingTeardowns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("AHubWithNoRecordListsNone", func(t *testing.T) {
		t.Parallel()
		got, err := PendingTeardowns(t.TempDir())
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("PendingTeardowns() = (%v, %v); want an empty, non-nil list", got, err)
		}
	})

	t.Run("ARecordWhoseLockIsHeldIsNotListed", func(t *testing.T) {
		t.Parallel()
		hub := t.TempDir()
		handedAt := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
		for _, slug := range []string{"ended", "running"} {
			if err := writePendingTeardown(hub, fabriccore.TeardownJob{Kind: fabriccore.TeardownKindRemove, Slug: slug}, handedAt); err != nil {
				t.Fatalf("writePendingTeardown(%s) error = %v; want nil", slug, err)
			}
		}
		held, acquired, err := lock.TryAcquireWriteLock(fabriclayout.TeardownLockPath(hub, "running"))
		if err != nil || !acquired {
			t.Fatalf("TryAcquireWriteLock() = (%v, %v); want (true, nil)", acquired, err)
		}
		t.Cleanup(func() { _ = held.Release() })

		got, err := PendingTeardowns(hub)

		if err != nil {
			t.Fatalf("PendingTeardowns() error = %v; want nil", err)
		}
		if len(got) != 1 || got[0].Slug != "ended" || got[0].Kind != "remove" || !got[0].HandedAt.Equal(handedAt) ||
			got[0].WayForward != "run `lym fabric remove ended --remote` again" {
			t.Errorf("PendingTeardowns() = %+v; want the record of ended alone, with its removal as the way forward", got)
		}
	})
}
