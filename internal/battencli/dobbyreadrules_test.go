// dobbyreadrules_test.go tables the pure rules of a dobby's run listing.

package battencli

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDobbyReadRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("childDrives", func(t *testing.T) {
		t.Parallel()
		working := driveFacts{running: true, childRunning: true, lockHeld: true, watchesNothing: true}
		tests := []struct {
			name   string
			mutate func(f *driveFacts)
			want   bool
		}{
			{"AWorkingRunUnderAHeldLock", func(*driveFacts) {}, true},
			{"ADeadDriverWithLiveDriverRecords", func(f *driveFacts) { f.lockHeld, f.driverLive = false, true }, true},
			{"NoLockAndNoLiveDriverRecords", func(f *driveFacts) { f.lockHeld = false }, false},
			{"APassOwedByALockRecordOrAStaleMarker", func(f *driveFacts) { f.watchesNothing = false }, false},
			{"ARunThatIsNotRunning", func(f *driveFacts) { f.running = false }, false},
			{"AChildThatIsNotRunning", func(f *driveFacts) { f.childRunning = false }, false},
		}
		for _, tt := range tests {
			facts := working
			tt.mutate(&facts)
			if got := childDrives(facts); got != tt.want {
				t.Errorf("%s: childDrives(%+v) = %t; want %t", tt.name, facts, got, tt.want)
			}
		}
	})

	t.Run("countsInHubSlots", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts hubSlotFacts
			want  bool
		}{
			{"AnotherDobbysRun", hubSlotFacts{precheck: slotPrecheckOpen, ownedHere: true}, true},
			{"ADoneRunHoldingItsDriverLock", hubSlotFacts{precheck: slotPrecheckNeedsDriverLock, driverLockHeld: true, ownedHere: true}, true},
			{"ADoneRunWhoseLockIsFree", hubSlotFacts{precheck: slotPrecheckNeedsDriverLock, ownedHere: true}, false},
			{"AnOwnerElsewhereOrUnread", hubSlotFacts{precheck: slotPrecheckOpen}, false},
			{"ARunItsEntryLeavesOut", hubSlotFacts{precheck: slotPrecheckLeavesOut, ownedHere: true}, false},
			{"AParkedRunHoldingNoSlot", hubSlotFacts{precheck: slotPrecheckOpen, ownedHere: true, parkedFree: true}, false},
		}
		for _, tt := range tests {
			if got := countsInHubSlots(tt.facts); got != tt.want {
				t.Errorf("%s: countsInHubSlots(%+v) = %t; want %t", tt.name, tt.facts, got, tt.want)
			}
		}
	})

	t.Run("statusSteady", func(t *testing.T) {
		t.Parallel()
		written := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
		if !statusSteady(written, written) {
			t.Error("statusSteady(unmoved) = false; want the judgment to stand")
		}
		if statusSteady(written, written.Add(time.Nanosecond)) {
			t.Error("statusSteady(moved) = true; want the run judged again")
		}
	})

	t.Run("listingCurrent", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                 string
			alive, ignore, found bool
			pid                  int
			ticks                string
			want                 bool
		}{
			{"ALiveDobbysCurrentListing", true, false, true, 7, "t1", true},
			{"AListingOfAnotherProcess", true, false, true, 8, "t1", false},
			{"AListingOfAnEarlierStartOfThePid", true, false, true, 7, "t0", false},
			{"AnIgnoredListing", true, true, true, 7, "t1", false},
			{"ADobbyThatIsNotLive", false, false, true, 7, "t1", false},
			{"NoListing", true, false, false, 7, "t1", false},
		}
		for _, tt := range tests {
			if got := listingCurrent(tt.alive, tt.ignore, tt.found, tt.pid, 7, tt.ticks, "t1"); got != tt.want {
				t.Errorf("%s: listingCurrent() = %t; want %t", tt.name, got, tt.want)
			}
		}
	})

	t.Run("runViewFlags", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                                             string
			parked, dependencyPending, paused, reachedParent bool
			wantNoSlot, wantReached                          bool
		}{
			{name: "AParkedRunWithAPendingDependencyTakesNoSlot", parked: true, dependencyPending: true, wantNoSlot: true},
			{name: "AParkedRunWithNoneKeepsItsSlot", parked: true},
			{name: "APausedRunThatReachedItsParent", paused: true, reachedParent: true, wantReached: true},
			{name: "ARunningRunNeverReadsAsReached", reachedParent: true, dependencyPending: true},
		}
		for _, tt := range tests {
			noSlot, reached := runViewFlags(tt.parked, tt.dependencyPending, tt.paused, tt.reachedParent)
			if noSlot != tt.wantNoSlot || reached != tt.wantReached {
				t.Errorf("%s: runViewFlags() = %t, %t; want %t, %t", tt.name, noSlot, reached, tt.wantNoSlot, tt.wantReached)
			}
		}
	})
}
