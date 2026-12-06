// holdwrite_integration_test.go covers the adopt hold's setters over a real board repository and a bare origin.
// It adds a second clone for the writes another machine pushes first.

package boardengine

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireHoldRefusal returns err as the *HoldRefusal it must be.
func requireHoldRefusal(t *testing.T, err error) *HoldRefusal {
	t.Helper()
	var refusal *HoldRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error = %v; want a *HoldRefusal", err)
	}
	return refusal
}

// TestHoldWrites drives the hold setters through their pull, commit and push.
// It covers an adopt with its fix and clear, a plain hold write, and two clones racing for one beam.
// It also covers a rejected push replayed onto origin, and the writes another clone plants before a setter's push.
// Which hold stands and what a setter refuses are tested over in-memory stores.
func TestHoldWrites(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	installReplayers()

	at := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	here := machinename.Identity{ID: "id-a", Name: "neve"}
	there := machinename.Identity{ID: "id-b", Name: "osl46"}
	adopt := func(identity machinename.Identity, slugs ...string) AdoptRequest {
		return AdoptRequest{Machine: identity.Name, Identity: identity, Slugs: slugs, Now: at, ParentOf: parentOfBoxed}
	}
	takeHold := func(identity machinename.Identity, slugs ...string) AdoptRequest {
		req := adopt(identity, slugs...)
		req.TakeHold = true
		return req
	}
	// planted stores a hook that runs write from the second clone once, before the next hold setter over f's board pushes.
	planted := func(t *testing.T, f *ownerFixture, write func()) {
		t.Helper()
		holdSetterBeforePushHooks.Store(f.boardDir, write)
		t.Cleanup(func() { holdSetterBeforePushHooks.Delete(f.boardDir) })
	}
	mustAdopt := func(t *testing.T, f *ownerFixture, req AdoptRequest) AdoptWrite {
		t.Helper()
		got, err := WriteAdopt(f.boardDir, req)
		if err != nil {
			t.Fatalf("WriteAdopt() error = %v; want nil", err)
		}
		return got
	}
	wantOriginHolder := func(t *testing.T, f *ownerFixture, machine string) {
		t.Helper()
		holds := f.originOwners(t).Holds
		if len(holds) != 1 || holds[0].Machine != machine {
			t.Errorf("origin holds = %+v; want the one hold of %s", holds, machine)
		}
	}

	t.Run("FixHoldRejectedOverATakeHoldRefusesNamingTheOtherMachine", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "neve")
		mustAdopt(t, f, adopt(here, "beamer"))
		planted(t, f, func() {
			if _, err := WriteAdopt(f.otherDir, takeHold(there, "beamer")); err != nil {
				t.Errorf("second clone take-hold WriteAdopt() error = %v; want nil", err)
			}
		})

		_, err := FixHold(f.boardDir, here, "fix-7", map[string]int{"beamer": 1})
		if refusal := requireHoldRefusal(t, err); refusal.Machine != "osl46" {
			t.Errorf("FixHold() error = %v; want it to name osl46", refusal)
		}
		wantOriginHolder(t, f, "osl46")
	})

	t.Run("ClearHoldWhoseReplayLostItsRemovalRefuses", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "neve")
		mustAdopt(t, f, adopt(here, "beamer"))
		planted(t, f, func() {
			if _, err := FixHold(f.otherDir, here, "fix-9", map[string]int{"beamer": 5}); err != nil {
				t.Errorf("second clone FixHold() error = %v; want nil", err)
			}
		})

		cleared, err := ClearHold(f.boardDir, here)
		if refusal := requireHoldRefusal(t, err); refusal.Machine != "" || !refusal.OwnStands || cleared {
			t.Errorf("ClearHold() = %v, %v; want false and a refusal naming no machine with this machine's hold standing", cleared, refusal)
		}
		wantOriginHolder(t, f, "neve")
	})

	t.Run("AnAdoptItsFixItsClearAndAPlainHoldEachLandOnOriginBeforeTheyReturn", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "neve")

		got := mustAdopt(t, f, adopt(here, "boxed", "beamer"))
		wantSubjects := []HoldSubject{{Subject: "boxed", PriorOwner: "box"}, {Subject: "beamer", PriorOwner: "neve"}}
		if got.Kept || got.Hold.Machine != "neve" || got.Hold.Kind != HoldKindAdopt || !slices.Equal(got.Hold.Subjects, wantSubjects) {
			t.Errorf("WriteAdopt() Hold = %+v, Kept %v; want a new adopt hold of neve over %v", got.Hold, got.Kept, wantSubjects)
		}
		origin := f.originOwners(t)
		if origin.Entries["boxed"].Owner != "neve" || origin.Entries["beamer"].Owner != "neve" {
			t.Errorf("origin owners = boxed %q, beamer %q; want neve for both", origin.Entries["boxed"].Owner, origin.Entries["beamer"].Owner)
		}
		if len(origin.Holds) != 1 || !slices.Equal(origin.Holds[0].Subjects, wantSubjects) {
			t.Errorf("origin holds = %+v; want the one hold over %v", origin.Holds, wantSubjects)
		}
		if want := (Registry{"id-a": {Name: "neve"}}); !reflect.DeepEqual(origin.Registry, want) {
			t.Errorf("origin registry = %v; want %v", origin.Registry, want)
		}
		if count := gitkit.Git(t, f.bare, "rev-list", "--count", f.seedHead+"..main"); count != "1" {
			t.Errorf("commits on origin since the seed = %s; want 1, the hold, the owners and the registry in one commit", count)
		}

		fixed, err := FixHold(f.boardDir, here, "fix-7", map[string]int{"beamer": 2})
		if err != nil {
			t.Fatalf("FixHold() error = %v; want nil", err)
		}
		wantFixed := []HoldSubject{{Subject: "boxed", PriorOwner: "box"}, {Subject: "beamer", PriorOwner: "neve", Tries: 2}}
		for name, hold := range map[string]Hold{"returned": fixed, "origin": f.originOwners(t).Holds[0]} {
			if hold.Kind != HoldKindAdoptFix || hold.FixTask != "fix-7" || hold.FixMachine != "neve" || hold.Machine != "neve" || !slices.Equal(hold.Subjects, wantFixed) {
				t.Errorf("%s hold = %+v; want neve's adopt-fix hold of fix-7 over %v", name, hold, wantFixed)
			}
		}

		if cleared, err := ClearHold(f.boardDir, here); err != nil || !cleared {
			t.Fatalf("ClearHold() = %v, %v; want true, nil", cleared, err)
		}
		if holds := f.originOwners(t).Holds; len(holds) != 0 {
			t.Errorf("origin holds = %+v; want none", holds)
		}
		if cleared, err := ClearHold(f.boardDir, here); err != nil || cleared {
			t.Errorf("ClearHold() again = %v, %v; want false, nil when no hold stands", cleared, err)
		}

		hold := Hold{Kind: HoldKindAdopt, Machine: "osl46", At: at, Subjects: []HoldSubject{{Subject: "boxed", PriorOwner: "box"}}}
		written, err := WriteHold(f.boardDir, hold)
		if err != nil || !written.Wrote || written.Standing != nil {
			t.Fatalf("WriteHold() = %+v, %v; want Wrote with no Standing", written, err)
		}
		holds := f.originOwners(t).Holds
		if len(holds) != 1 || holds[0].Kind != hold.Kind || holds[0].Machine != hold.Machine ||
			!reflect.DeepEqual(holds[0].Subjects, hold.Subjects) || !holds[0].At.Equal(at) {
			t.Errorf("origin holds = %+v; want the written hold %+v", holds, hold)
		}
		head := gitkit.RevParse(t, f.bare, "main")
		if written, err := WriteHold(f.boardDir, hold); err != nil || written.Wrote || written.Standing != nil {
			t.Fatalf("WriteHold() again = %+v, %v; want nothing written and no Standing", written, err)
		}
		if after := gitkit.RevParse(t, f.bare, "main"); after != head {
			t.Errorf("origin head = %s after a repeat; want it to stay %s", after, head)
		}
		ownHold := hold
		ownHold.Machine = "neve"
		if written, err := WriteHold(f.boardDir, ownHold); err != nil || written.Wrote || written.Standing == nil || written.Standing.Machine != "osl46" {
			t.Fatalf("WriteHold() over osl46's hold = %+v, %v; want nothing written and osl46's hold in Standing", written, err)
		}
		if after := gitkit.RevParse(t, f.bare, "main"); after != head {
			t.Errorf("origin head = %s after a write over another machine's hold; want it to stay %s", after, head)
		}

		_, err = WriteAdopt(f.boardDir, adopt(here, "beamer"))
		if refusal := requireHoldRefusal(t, err); refusal.Machine != "osl46" {
			t.Errorf("WriteAdopt() over osl46's hold error = %v; want it to name osl46", refusal)
		}
		if after := gitkit.RevParse(t, f.bare, "main"); after != head {
			t.Errorf("origin head = %s after a refused adopt; want it to stay %s", after, head)
		}
	})

	t.Run("TwoClonesAdoptingTheSameBeamEndWithOneOwnerAndTheLoserRefusesNamingTheWinner", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "neve")
		req := adopt(here, "beamer")
		req.BeforePush = func() {
			if _, err := WriteAdopt(f.otherDir, adopt(there, "beamer")); err != nil {
				t.Errorf("second clone WriteAdopt() error = %v; want nil", err)
			}
		}

		_, err := WriteAdopt(f.boardDir, req)
		refusal := requireHoldRefusal(t, err)
		if refusal.Machine != "osl46" {
			t.Errorf("WriteAdopt() error = %v; want it to name the winner osl46", refusal)
		}
		wantOriginHolder(t, f, "osl46")
		if owner := f.originOwners(t).Entries["beamer"].Owner; owner != "osl46" {
			t.Errorf("origin owner of beamer = %q; want the winner osl46", owner)
		}
	})

	t.Run("ARejectedPushMeetingNoNewHoldReplaysAndLands", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "neve")
		req := adopt(here, "beamer")
		req.BeforePush = func() {
			f.pushFromOther(t, func(store *Store) {
				for i := range store.tasks {
					if store.tasks[i].Slug == "beta" {
						store.tasks[i].Brief = "changed elsewhere"
					}
				}
			})
		}

		got := mustAdopt(t, f, req)
		if got.Hold.Machine != "neve" || !slices.Equal(got.Recorded, []string{"beamer"}) {
			t.Errorf("WriteAdopt() = %+v; want neve's hold and beamer recorded", got)
		}
		origin := f.originOwners(t)
		if origin.Entries["beamer"].Owner != "neve" || len(origin.Holds) != 1 {
			t.Errorf("origin beamer owner %q, holds %+v; want neve and the one hold", origin.Entries["beamer"].Owner, origin.Holds)
		}
		if board := gitkit.Git(t, f.bare, "show", "main:board.json"); !strings.Contains(board, "changed elsewhere") {
			t.Errorf("origin board.json lost the other clone's change")
		}
	})
}
