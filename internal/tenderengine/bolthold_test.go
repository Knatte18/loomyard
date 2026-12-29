// bolthold_test.go drives SyncBoltHold over fake pairs and a temp record.

package tenderengine

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSyncBoltHold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := newFakeClock().Now()
	entry := func(scope, caller string) pauserecord.Entry {
		return pauserecord.Entry{Scope: scope, PausedAt: now, GraceEnd: now, Caller: caller}
	}
	boltHold := func(scope string) pauserecord.Entry {
		held := entry(scope, pauserecord.BoltHoldCaller)
		held.Machine = "oslo"
		return held
	}
	boltHoldWithReason := func(scope string, sessions ...pauserecord.Session) pauserecord.Entry {
		held := boltHold(scope)
		held.HoldReason = "waits on review"
		held.Sessions = sessions
		return held
	}
	lockReadFails := errors.New("lock store unreadable")

	tests := []struct {
		name string
		live []pauserecord.Entry
		req  BoltHoldRequest
		// holdMeanwhile, when set, is the reason of a hold set on each slug after the sync read the record.
		holdMeanwhile string
		wantWritten   []string
		wantDropped   []string
		wantLive      []string
		wantErr       string
		wantHolds     []string
		// wantHoldEntries holds the live entries to check field by field, matched by scope;
		// a zero PausedAt or nil Sessions is left unchecked.
		wantHoldEntries []pauserecord.Entry
	}{
		{
			name:        "WritesAnEntryForEachHeldSlugAndNoneForAnUnheldOne",
			req:         BoltHoldRequest{Machine: "oslo", Standing: true, Hold: []string{"p1", "p2"}, Scope: []string{"p1", "p2", "p3"}},
			wantWritten: []string{"p1", "p2"},
			wantLive:    []string{"p1:bolt-hold", "p2:bolt-hold"},
		},
		{
			name:        "WritesNoneForASlugWithALiveEntryOfItsOwn",
			live:        []pauserecord.Entry{entry("p1", "EXTERNAL")},
			req:         BoltHoldRequest{Machine: "oslo", Standing: true, Hold: []string{"p1", "p2"}, Scope: []string{"p1", "p2"}},
			wantWritten: []string{"p2"},
			wantLive:    []string{"p1:EXTERNAL", "p2:bolt-hold"},
		},
		{
			name:        "DropsTheEntryOfASlugThatLeftTheHoldAndLeavesAHubEntryAndAnOperatorsEntryStanding",
			live:        []pauserecord.Entry{boltHold("p1"), boltHold("p3"), entry(pauserecord.ScopeHub, "EXTERNAL"), entry("p2", "EXTERNAL")},
			req:         BoltHoldRequest{Machine: "oslo", Standing: true, Hold: []string{"p1"}, Scope: []string{"p1", "p2", "p3"}},
			wantDropped: []string{"p3"},
			wantLive:    []string{"hub:EXTERNAL", "p1:bolt-hold", "p2:EXTERNAL"},
		},
		{
			name:        "DropsEveryBoltHoldEntryOnceTheHoldNoLongerStands",
			live:        []pauserecord.Entry{boltHold("p1"), boltHold("p2"), entry("p3", "EXTERNAL")},
			req:         BoltHoldRequest{Machine: "oslo", Hold: []string{"p1", "p2"}, Scope: []string{"p1", "p2", "p3"}},
			wantDropped: []string{"p1", "p2"},
			wantLive:    []string{"p3:EXTERNAL"},
		},
		{
			name:        "MovesABoltHoldEntryOfAnotherMachineToTheHoldsMachine",
			live:        []pauserecord.Entry{boltHold("p1")},
			req:         BoltHoldRequest{Machine: "bergen", Standing: true, Hold: []string{"p1"}, Scope: []string{"p1"}},
			wantWritten: []string{"p1"},
			wantLive:    []string{"p1:bolt-hold"},
		},
		{
			name: "ASlugHoldingItsParentLockGetsNoEntryAndItsStandingEntryIsLifted",
			live: []pauserecord.Entry{boltHold("p1")},
			req: BoltHoldRequest{
				Machine: "oslo", Standing: true, Hold: []string{"p1", "p2"}, Scope: []string{"p1", "p2"},
				HoldsParentLock: func(slug string) (bool, error) { return slug == "p1", nil },
			},
			wantWritten: []string{"p2"},
			wantDropped: []string{"p1"},
			wantLive:    []string{"p2:bolt-hold"},
		},
		{
			name: "AFailedParentLockReadLeavesThatSlugsEntriesAndIsJoinedIntoTheError",
			live: []pauserecord.Entry{boltHold("p1")},
			req: BoltHoldRequest{
				Machine: "oslo", Standing: true, Hold: []string{"p1", "p2"}, Scope: []string{"p1", "p2"},
				HoldsParentLock: func(slug string) (bool, error) {
					if slug == "p1" {
						return false, lockReadFails
					}
					return false, nil
				},
			},
			wantWritten: []string{"p2"},
			wantLive:    []string{"p1:bolt-hold", "p2:bolt-hold"},
			wantErr:     "p1",
		},
		{
			name:        "ABoltHoldEntryWithAHoldReasonBecomesAHoldEntryOnceTheHoldNoLongerStandsWhileOneWithNoReasonIsDropped",
			live:        []pauserecord.Entry{boltHoldWithReason("p1", recorded("p1", "a")), boltHold("p2")},
			req:         BoltHoldRequest{Machine: "oslo", Hold: []string{"p1", "p2"}, Scope: []string{"p1", "p2"}},
			wantDropped: []string{"p2"},
			wantHolds:   []string{"p1"},
			wantLive:    []string{"p1:dobby"},
			wantHoldEntries: []pauserecord.Entry{{
				Scope: "p1", PausedAt: now, Caller: "dobby", HoldReason: "waits on review", Sessions: []pauserecord.Session{recorded("p1", "a")},
			}},
		},
		{
			name:        "ABoltHoldEntryWithAHoldReasonBecomesAHoldEntryWhenItsSlugLeftTheHoldWhileTheHoldStands",
			live:        []pauserecord.Entry{boltHoldWithReason("p1", recorded("p1", "a"))},
			req:         BoltHoldRequest{Machine: "oslo", Standing: true, Hold: []string{"p2"}, Scope: []string{"p1", "p2"}},
			wantWritten: []string{"p2"},
			wantHolds:   []string{"p1"},
			wantLive:    []string{"p1:dobby", "p2:bolt-hold"},
			wantHoldEntries: []pauserecord.Entry{{
				Scope: "p1", PausedAt: now, Caller: "dobby", HoldReason: "waits on review", Sessions: []pauserecord.Session{recorded("p1", "a")},
			}},
		},
		{
			name:        "AHoldOfAnotherMachineMovesInPlaceKeepingItsPauseTimeSessionsAndReason",
			live:        []pauserecord.Entry{boltHoldWithReason("p1", recorded("p1", "a"))},
			req:         BoltHoldRequest{Machine: "bergen", Standing: true, Hold: []string{"p1"}, Scope: []string{"p1"}},
			wantWritten: []string{"p1"},
			wantLive:    []string{"p1:bolt-hold"},
			wantHoldEntries: []pauserecord.Entry{{
				Scope: "p1", PausedAt: now, Caller: pauserecord.BoltHoldCaller, Machine: "bergen", HoldReason: "waits on review",
				Sessions: []pauserecord.Session{recorded("p1", "a")},
			}},
		},
		{
			name:            "AHoldSetWhileTheSyncSettlesAClearedHoldBecomesAHoldEntry",
			live:            []pauserecord.Entry{boltHold("p1")},
			req:             BoltHoldRequest{Machine: "oslo", Scope: []string{"p1"}},
			holdMeanwhile:   "waits on review",
			wantHolds:       []string{"p1"},
			wantLive:        []string{"p1:dobby"},
			wantHoldEntries: []pauserecord.Entry{{Scope: "p1", PausedAt: now, Caller: "dobby", HoldReason: "waits on review"}},
		},
		{
			name:          "AHoldSetWhileTheSyncMovesTheEntryToAnotherMachineKeepsItsReason",
			live:          []pauserecord.Entry{boltHold("p1")},
			req:           BoltHoldRequest{Machine: "bergen", Standing: true, Hold: []string{"p1"}, Scope: []string{"p1"}},
			holdMeanwhile: "waits on review",
			wantWritten:   []string{"p1"},
			wantLive:      []string{"p1:bolt-hold"},
			wantHoldEntries: []pauserecord.Entry{{
				Scope: "p1", PausedAt: now, Caller: pauserecord.BoltHoldCaller, Machine: "bergen", HoldReason: "waits on review",
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, newPair("p1"), newPair("p2"), newPair("p3"))
			e.seedLive(tt.live...)
			req := tt.req
			if tt.holdMeanwhile != "" {
				// The parent lock is asked after the record was read, so a hold set there is set beside the sync.
				req.HoldsParentLock = func(slug string) (bool, error) {
					_, err := Pause(e.deps(), PauseRequest{Slug: slug, HoldReason: tt.holdMeanwhile})
					return false, err
				}
			}

			report, err := SyncBoltHold(e.deps(), req)

			if tt.wantErr == "" && err != nil {
				t.Fatalf("SyncBoltHold() error = %v; want none", err)
			}
			if tt.wantErr != "" && (err == nil || !errors.Is(err, lockReadFails) || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("SyncBoltHold() error = %v; want the lock read's error naming %s", err, tt.wantErr)
			}
			if !slices.Equal(report.Written, tt.wantWritten) || !slices.Equal(report.Dropped, tt.wantDropped) {
				t.Errorf("SyncBoltHold() = written %v, dropped %v; want %v and %v", report.Written, report.Dropped, tt.wantWritten, tt.wantDropped)
			}
			if !slices.Equal(report.Holds, tt.wantHolds) {
				t.Errorf("SyncBoltHold() holds = %v; want %v", report.Holds, tt.wantHolds)
			}
			liveEntries := e.record().Live
			for _, want := range tt.wantHoldEntries {
				i := slices.IndexFunc(liveEntries, func(got pauserecord.Entry) bool { return got.Scope == want.Scope })
				if i < 0 {
					t.Errorf("no live entry of %s; want one", want.Scope)
					continue
				}
				got := liveEntries[i]
				if got.Caller != want.Caller || got.Machine != want.Machine || got.HoldReason != want.HoldReason {
					t.Errorf("entry of %s = caller %q, machine %q, reason %q; want %q, %q, %q",
						want.Scope, got.Caller, got.Machine, got.HoldReason, want.Caller, want.Machine, want.HoldReason)
				}
				if !want.PausedAt.IsZero() && !got.PausedAt.Equal(want.PausedAt) {
					t.Errorf("entry of %s paused at %v; want %v", want.Scope, got.PausedAt, want.PausedAt)
				}
				if want.Sessions != nil && !reflect.DeepEqual(got.Sessions, want.Sessions) {
					t.Errorf("entry of %s sessions = %+v; want %+v", want.Scope, got.Sessions, want.Sessions)
				}
			}
			var live []string
			for _, entry := range liveEntries {
				live = append(live, entry.Scope+":"+entry.Caller)
				if entry.Caller == pauserecord.BoltHoldCaller && entry.Machine != tt.req.Machine {
					t.Errorf("bolt-hold entry of %s records machine %q; want %s", entry.Scope, entry.Machine, tt.req.Machine)
				}
			}
			slices.Sort(live)
			if !slices.Equal(live, tt.wantLive) {
				t.Errorf("live entries = %v; want %v", live, tt.wantLive)
			}
		})
	}
}
