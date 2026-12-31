// ownerplan_test.go tests the decisions of the owner write and of the adopt hold's setters over in-memory stores.
// It also tests how those writes turn a pull's skip and a push's outcome into their errors.

package boardengine

import (
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// parentOfBoxed answers the beam project boxed for its two members and the root for every other entry.
func parentOfBoxed(slug string) (string, error) {
	if slug == "away" || slug == "held" {
		return "boxed", nil
	}
	return "", nil
}

// seededOwnerStore returns an in-memory store with primeOwner as its prime owner.
// It holds alpha and beta, root tasks;
// boxed, a beam project owned by box and coloured #7d2d6b, with away and held, run-held, as its members.
// It also holds grouping, a project; beamer, an unowned beam project; and accounted, a project holding an account.
func seededOwnerStore(t *testing.T, primeOwner string) *Store {
	t.Helper()
	store := NewStore("")
	for _, fields := range []map[string]any{
		{"slug": "alpha", "title": "Alpha", "kind": "task", "labels": []string{"bug"}},
		{"slug": "beta", "title": "Beta", "kind": "task", "labels": []string{"bug"}},
		{"slug": "away", "title": "Away", "kind": "task", "labels": []string{"bug"}},
		{"slug": "held", "title": "Held", "kind": "task", "labels": []string{"bug"}, "status": RunStatus("running", "Weave")},
		{"slug": "grouping", "title": "Grouping", "kind": "project", "labels": []string{"bug"}},
		{"slug": "beamer", "title": "Beamer", "kind": "project", "labels": []string{"bug"}},
		{"slug": "boxed", "title": "Boxed", "kind": "project", "labels": []string{"bug"}},
		{"slug": "accounted", "title": "Accounted", "kind": "project", "labels": []string{"bug"}, "account": "2"},
	} {
		if _, err := store.UpsertTask(fields); err != nil {
			t.Fatalf("seed %v: %v", fields["slug"], err)
		}
	}
	for i := range store.tasks {
		// The beam flag is written by no upsert key, so the seed sets it, with the membership and owner it carries.
		switch store.tasks[i].Slug {
		case "away", "held":
			store.tasks[i].Project = "boxed"
		case "beamer":
			store.tasks[i].Beam = true
		case "boxed":
			store.tasks[i].Beam = true
			store.tasks[i].OwnerMachine = "box"
			store.tasks[i].BeamColor = "#7d2d6b"
		}
	}
	store.primeOwner = primeOwner
	return store
}

// addBeam adds the beam project slug recorded as owned by owner to store, marked done when done is set.
func addBeam(t *testing.T, store *Store, slug, owner string, done bool) {
	t.Helper()
	if _, err := store.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "project", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("upsert %s: %v", slug, err)
	}
	entry := &store.tasks[len(store.tasks)-1]
	entry.Beam, entry.OwnerMachine = true, owner
	if done {
		status := StatusDone
		entry.Status = &status
	}
}

// storeOwners returns the Owners a re-read of store's board gives.
func storeOwners(store *Store) Owners {
	owners := ownersOf(store.primeOwner, store.tasks)
	owners.Registry, owners.Holds = store.machines, store.holds
	return owners.withOpenHolds()
}

// entryOfStore returns the entry slug of store, failing the test when it holds none.
func entryOfStore(t *testing.T, store *Store, slug string) Task {
	t.Helper()
	task, found := store.GetTask(slug)
	if !found {
		t.Fatalf("store holds no entry %s", slug)
	}
	return task
}

func TestOwnerWritePlan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	claim := RunStatus("running", "Worktree-Create")
	tests := []struct {
		name       string
		primeOwner string
		registry   Registry
		// extra changes the seeded store before the write.
		extra        func(t *testing.T, store *Store)
		req          OwnerRequest
		wantMessage  string
		wantRecorded []string
		wantLost     map[string]string
		wantDrafts   []string
		// wantOwners maps a slug to the owner recorded for it afterwards.
		wantOwners map[string]string
		// wantRootDriven maps a slug to its root-driven mark afterwards.
		wantRootDriven map[string]bool
		wantPrime      string
		// wantStatus maps a slug to its status afterwards, "" meaning none.
		wantStatus   map[string]string
		wantRegistry Registry
		// wantErr lists texts the refusal holds;
		// a row with any leaves beamer and accounted as seeded.
		wantErr []string
	}{
		{
			name: "ABeamProjectNamedRecordsTheOwner", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}},
			wantMessage:  "board: owner neve for beamer",
			wantRecorded: []string{"beamer"}, wantOwners: map[string]string{"beamer": "neve"}, wantPrime: "neve",
		},
		{
			name: "AWriteNamingATaskRecordsNoOwner", primeOwner: "neve",
			req:       OwnerRequest{Machine: "neve", Slugs: []string{"alpha"}},
			wantPrime: "neve",
		},
		{
			name: "TakeoverChangesTheOwnerOfARunHeldEntry", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"boxed"}, Takeover: true},
			wantRecorded: []string{"boxed"}, wantOwners: map[string]string{"boxed": "neve"}, wantPrime: "neve",
		},
		{
			name: "OwnedElsewhereIsSkippedWithoutTakeover", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"boxed", "beamer"}},
			wantMessage:  "board: owner neve for boxed, beamer",
			wantRecorded: []string{"beamer"}, wantLost: map[string]string{"boxed": "box"}, wantOwners: map[string]string{"boxed": "box", "beamer": "neve"}, wantPrime: "neve",
		},
		{
			name: "AbsentEntryWritesNothing", primeOwner: "neve",
			req:       OwnerRequest{Machine: "neve", Slugs: []string{"ghost"}},
			wantPrime: "neve",
		},
		{
			name: "PrimeIsClaimedWhenNoneIsRecorded",
			req:  OwnerRequest{Machine: "neve", Prime: true}, wantMessage: "board: owner neve for prime",
			wantRecorded: []string{OwnerWritePrime}, wantPrime: "neve",
		},
		{
			name: "PrimeOwnedElsewhereIsSkippedWithoutTakeover", primeOwner: "box",
			req:      OwnerRequest{Machine: "neve", Prime: true},
			wantLost: map[string]string{OwnerWritePrime: "box"}, wantPrime: "box",
		},
		{
			name: "ClaimOnATaskWritesTheStatusAlone", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"alpha"}, Claim: claim},
			wantRecorded: []string{"alpha"}, wantOwners: map[string]string{"alpha": ""}, wantPrime: "neve", wantStatus: map[string]string{"alpha": claim},
		},
		{
			name: "ClaimOnADraftTaskLeavesItAndReportsIt", primeOwner: "neve",
			extra: func(t *testing.T, store *Store) {
				draft := StatusDraft
				if err := store.SetStatus("alpha", &draft); err != nil {
					t.Fatalf("draft alpha: %v", err)
				}
			},
			req:        OwnerRequest{Machine: "neve", Slugs: []string{"alpha"}, Claim: claim},
			wantDrafts: []string{"alpha"}, wantPrime: "neve", wantStatus: map[string]string{"alpha": StatusDraft},
		},
		{
			name: "ClaimOnATaskWhoseBeamAnotherMachineOwnsIsLostWithNoStatus", primeOwner: "neve",
			req:      OwnerRequest{Machine: "neve", Slugs: []string{"away"}, Claim: claim, ParentOf: parentOfBoxed},
			wantLost: map[string]string{"away": "box"}, wantPrime: "neve", wantStatus: map[string]string{"away": ""},
		},
		{
			name: "ClaimOnAGroupingProjectWritesNeitherOwnerNorStatus", primeOwner: "neve",
			req:        OwnerRequest{Machine: "neve", Slugs: []string{"grouping"}, Claim: claim},
			wantOwners: map[string]string{"grouping": ""}, wantPrime: "neve", wantStatus: map[string]string{"grouping": ""},
		},
		{
			name: "ClaimOnABeamProjectLands", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, Claim: claim},
			wantRecorded: []string{"beamer"}, wantOwners: map[string]string{"beamer": ""}, wantPrime: "neve", wantStatus: map[string]string{"beamer": claim},
		},
		{
			name: "ReplaceSetWithNoMatchingOwnerWritesNothing", primeOwner: "neve",
			req:       OwnerRequest{Machine: "neve", Replace: []string{"old"}},
			wantPrime: "neve",
		},
		{
			name: "ReplaceSetTakesThePrimeAndTheOpenBeamsRecordedUnderItsNames", primeOwner: "box",
			extra: func(t *testing.T, store *Store) {
				addBeam(t, store, "oldbeam", "box", false)
				addBeam(t, store, "farbeam", "far", false)
				addBeam(t, store, "shipped", "box", true)
			},
			req:          OwnerRequest{Machine: "neve", Replace: []string{"box", "", "old"}},
			wantMessage:  "board: owner neve replacing box, old",
			wantRecorded: []string{"boxed", "oldbeam", OwnerWritePrime},
			wantOwners:   map[string]string{"boxed": "neve", "oldbeam": "neve", "farbeam": "far", "shipped": "box", "beamer": ""},
			wantPrime:    "neve",
		},
		{
			name: "AnIdentityRegistersTheMachineBesideTheOwner", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Identity: machinename.Identity{ID: "id-a", Name: "neve", Former: []string{"old"}}, Slugs: []string{"beamer"}},
			wantRecorded: []string{"beamer"}, wantOwners: map[string]string{"beamer": "neve"}, wantPrime: "neve",
			wantRegistry: Registry{"id-a": {Name: "neve", Former: []string{"old"}}},
		},
		{
			name: "AnIdentityARegisteredMachinesNameIsRefused", primeOwner: "neve",
			registry: Registry{"id-b": {Name: "neve"}},
			req:      OwnerRequest{Machine: "neve", Identity: machinename.Identity{ID: "id-a", Name: "neve"}, Slugs: []string{"beamer"}},
			wantErr:  []string{"machine registration refused", `"neve"`},
		},
		{
			name: "ARootDrivenBeamFlagRecordsNoOwnerAndStandsOnThePrimesOwner", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"grouping"}, Beam: true, RootDriven: true},
			wantRecorded: []string{"grouping"}, wantOwners: map[string]string{"grouping": ""}, wantPrime: "neve",
			wantRootDriven: map[string]bool{"grouping": true},
		},
		{
			name: "TheRootDrivenFlagLeavesABeamThatIsOneAlreadySelfDriven", primeOwner: "neve",
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, Beam: true, RootDriven: true},
			wantRecorded: []string{"beamer"}, wantOwners: map[string]string{"beamer": "neve"}, wantPrime: "neve",
			wantRootDriven: map[string]bool{"beamer": false},
		},
		{
			name: "ATakeoverOfARootDrivenBeamRecordsItsOwnerAndMakesItSelfDriven", primeOwner: "box",
			extra: func(t *testing.T, store *Store) {
				addBeam(t, store, "rooted", "", false)
				store.tasks[len(store.tasks)-1].RootDriven = true
			},
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"rooted"}, Takeover: true},
			wantRecorded: []string{"rooted"}, wantOwners: map[string]string{"rooted": "neve"}, wantPrime: "box",
			wantRootDriven: map[string]bool{"rooted": false},
		},
		{
			name: "ASelfDrivenWriteTakesARootDrivenBeamOfThisMachineAndLeavesAnotherMachines", primeOwner: "neve",
			extra: func(t *testing.T, store *Store) {
				addBeam(t, store, "rooted", "", false)
				store.tasks[len(store.tasks)-1].RootDriven = true
			},
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"rooted", "boxed"}, Beam: true, SelfDriven: true},
			wantRecorded: []string{"rooted"}, wantLost: map[string]string{"boxed": "box"},
			wantOwners: map[string]string{"rooted": "neve", "boxed": "box"}, wantPrime: "neve",
			wantRootDriven: map[string]bool{"rooted": false},
		},
		{
			name: "ARootDriveClearsTheOwnerOfASelfDrivenBeamAndMarksIt", primeOwner: "neve",
			extra:        func(t *testing.T, store *Store) { addBeam(t, store, "mine", "neve", false) },
			req:          OwnerRequest{Machine: "neve", Slugs: []string{"mine", "grouping"}, RootDrive: true},
			wantMessage:  "board: make mine, grouping root-driven",
			wantRecorded: []string{"mine"}, wantOwners: map[string]string{"mine": "", "grouping": ""}, wantPrime: "neve",
			wantRootDriven: map[string]bool{"mine": true, "grouping": false},
		},
		{
			name: "ARootDriveOfABeamAnotherMachineOwnsIsLost", primeOwner: "neve",
			req:      OwnerRequest{Machine: "neve", Slugs: []string{"boxed"}, RootDrive: true},
			wantLost: map[string]string{"boxed": "box"}, wantOwners: map[string]string{"boxed": "box"}, wantPrime: "neve",
			wantRootDriven: map[string]bool{"boxed": false},
		},
		{
			name: "ARootDriveUnderAPrimeAnotherMachineOwnsStandsAndReadsAsLost", primeOwner: "box",
			extra:    func(t *testing.T, store *Store) { addBeam(t, store, "mine", "neve", false) },
			req:      OwnerRequest{Machine: "neve", Slugs: []string{"mine"}, RootDrive: true},
			wantLost: map[string]string{"mine": "box"}, wantOwners: map[string]string{"mine": ""}, wantPrime: "box",
			wantRootDriven: map[string]bool{"mine": true},
		},
		{
			name: "TheBeamFlagOverAProjectHoldingAnAccountIsRefused", primeOwner: "neve",
			req:     OwnerRequest{Machine: "neve", Slugs: []string{"accounted"}, Beam: true},
			wantErr: []string{`"accounted"`, "account", "lym board upsert", "beam.yaml"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := seededOwnerStore(t, tt.primeOwner)
			store.machines = tt.registry
			store.parentOf = tt.req.ParentOf
			if tt.extra != nil {
				tt.extra(t, store)
			}
			if tt.wantMessage != "" {
				if got := ownerWriteMessage(tt.req); got != tt.wantMessage {
					t.Errorf("ownerWriteMessage() = %q; want %q", got, tt.wantMessage)
				}
			}

			lost := map[string]string{}
			written, drafts, _, err := planOwnerWrite(store, tt.req, lost)
			if len(tt.wantErr) > 0 {
				for _, want := range tt.wantErr {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("planOwnerWrite() error = %v; want it to hold %q", err, want)
					}
				}
				for _, slug := range []string{"beamer", "accounted"} {
					if entry := entryOfStore(t, store, slug); entry.OwnerMachine != "" || entry.Beam != (slug == "beamer") {
						t.Errorf("entry %s = owner %q, beam %v after a refusal; want it as seeded", slug, entry.OwnerMachine, entry.Beam)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("planOwnerWrite() error = %v; want nil", err)
			}
			got, err := settleOwnerWrite(storeOwners(store), tt.req, written, lost)
			if err != nil {
				t.Fatalf("settleOwnerWrite() error = %v; want nil", err)
			}

			if recorded := slices.Sorted(slices.Values(got.Recorded)); !slices.Equal(recorded, tt.wantRecorded) {
				t.Errorf("Recorded = %v; want %v", recorded, tt.wantRecorded)
			}
			if !maps.Equal(got.Lost, tt.wantLost) {
				t.Errorf("Lost = %v; want %v", got.Lost, tt.wantLost)
			}
			if !slices.Equal(drafts, tt.wantDrafts) {
				t.Errorf("drafts = %v; want %v", drafts, tt.wantDrafts)
			}
			for slug, want := range tt.wantOwners {
				if owner := entryOfStore(t, store, slug).OwnerMachine; owner != want {
					t.Errorf("owner of %s = %q; want %q", slug, owner, want)
				}
			}
			for slug, want := range tt.wantRootDriven {
				if rootDriven := entryOfStore(t, store, slug).RootDriven; rootDriven != want {
					t.Errorf("root-driven mark of %s = %v; want %v", slug, rootDriven, want)
				}
			}
			if store.primeOwner != tt.wantPrime {
				t.Errorf("prime owner = %q; want %q", store.primeOwner, tt.wantPrime)
			}
			for slug, want := range tt.wantStatus {
				if status := statusText(entryOfStore(t, store, slug).Status); status != want {
					t.Errorf("status of %s = %q; want %q", slug, status, want)
				}
			}
			if tt.wantRegistry != nil && !reflect.DeepEqual(store.machines, tt.wantRegistry) {
				t.Errorf("registry = %v; want %v", store.machines, tt.wantRegistry)
			}
		})
	}

	t.Run("TheBeamFlagSetsTheRecipeAndAColourPickedOnceBesideTheOwner", func(t *testing.T) {
		t.Parallel()
		store := seededOwnerStore(t, "neve")
		var held []string
		pick := func(colors []string) string {
			held = colors
			return "#2d4f7d"
		}
		req := OwnerRequest{Machine: "neve", Slugs: []string{"grouping"}, Beam: true, BeamColor: pick}

		if written, _, _, err := planOwnerWrite(store, req, map[string]string{}); err != nil || !slices.Equal(written, []string{"grouping"}) {
			t.Fatalf("planOwnerWrite() = %v, %v; want grouping written", written, err)
		}
		grouping := entryOfStore(t, store, "grouping")
		if !grouping.Beam || grouping.OwnerMachine != "neve" || grouping.Recipe != ProjectRecipe || grouping.BeamColor != "#2d4f7d" {
			t.Errorf("grouping = beam %v, owner %q, recipe %q, colour %q; want the beam flag, neve, recipe %s and #2d4f7d", grouping.Beam, grouping.OwnerMachine, grouping.Recipe, grouping.BeamColor, ProjectRecipe)
		}
		if !slices.Equal(held, []string{"#7d2d6b"}) {
			t.Errorf("colour picker saw held = %v; want [#7d2d6b], the other open beam's colour", held)
		}

		req.BeamColor = func([]string) string { return "#ffffff" }
		if _, _, _, err := planOwnerWrite(store, req, map[string]string{}); err != nil {
			t.Fatalf("second planOwnerWrite() error = %v; want nil", err)
		}
		if color := entryOfStore(t, store, "grouping").BeamColor; color != "#2d4f7d" {
			t.Errorf("grouping colour after a second beam write = %q; want #2d4f7d kept", color)
		}
	})
}

func TestSetOwners_RefusesABadRequestBeforeTheBoard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	claim := RunStatus("running", "Worktree-Create")
	tests := []struct {
		name    string
		req     OwnerRequest
		wantErr string
	}{
		{"AnEmptyMachine", OwnerRequest{Slugs: []string{"beamer"}}, "internal/machinename"},
		{"AReplaceSetWithSlugs", OwnerRequest{Machine: "neve", Replace: []string{"box"}, Slugs: []string{"beamer"}}, "replace set"},
		{"AReplaceSetWithPrime", OwnerRequest{Machine: "neve", Replace: []string{"box"}, Prime: true}, "replace set"},
		{"AReplaceSetWithClaim", OwnerRequest{Machine: "neve", Replace: []string{"box"}, Slugs: []string{"alpha"}, Claim: claim}, "replace set"},
		{"AReplaceSetWithTakeover", OwnerRequest{Machine: "neve", Replace: []string{"box"}, Takeover: true}, "replace set"},
		{"ARootDriveWithTakeover", OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, RootDrive: true, Takeover: true}, "root-drive write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardDir := t.TempDir()

			got, err := SetOwners(boardDir, tt.req)

			if len(got.Recorded) != 0 {
				t.Errorf("SetOwners() Recorded = %v; want none", got.Recorded)
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v; want one naming %q", err, tt.wantErr)
			}
			if entries, err := os.ReadDir(boardDir); err != nil || len(entries) != 0 {
				t.Errorf("board directory holds %v, %v after a refusal; want it empty", entries, err)
			}
		})
	}
}

func TestBoardWrite_PullAndPushOutcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("APullThatSkipped", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name            string
			skipped         fabriclayout.BoltSkip
			wantUnreachable bool
			// wantErr is the error's text;
			// empty requires no error.
			wantErr string
		}{
			{name: "NoSkipIsNoError"},
			{name: "AFailedFetchIsUnreachable", skipped: fabriclayout.BoltSkipFetchFailed, wantUnreachable: true, wantErr: ErrOwnerOriginUnreachable.Error() + ": no route"},
			{name: "ADirtyBoardIsRefusedNamingTheDetail", skipped: fabriclayout.BoltSkipDirty, wantErr: "board: the write was refused: no route"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				err := boltSkipError(tt.skipped, "no route", "board: the write was refused")
				if errors.Is(err, ErrOwnerOriginUnreachable) != tt.wantUnreachable {
					t.Errorf("boltSkipError(%q) = %v; want unreachable = %v", tt.skipped, err, tt.wantUnreachable)
				}
				if got := errorText(err); got != tt.wantErr {
					t.Errorf("boltSkipError(%q) = %q; want %q", tt.skipped, got, tt.wantErr)
				}
			})
		}
	})

	t.Run("AFailedPush", func(t *testing.T) {
		t.Parallel()
		failed := func(class fabriclayout.PushFailureClass) error {
			return &fabricengine.PushFailedError{Record: fabriclayout.FailedPush{Repo: "bolt", Branch: "main", Class: class}, Err: errors.New("push failed")}
		}
		tests := []struct {
			name            string
			err             error
			claim           bool
			wantUnreachable bool
			wantRefused     bool
		}{
			{name: "ATransportFailureIsUnreachable", err: failed(fabriclayout.PushFailureTransport), wantUnreachable: true},
			{name: "AClaimsTransportFailureIsUnreachableAndNotRefused", err: failed(fabriclayout.PushFailureTransport), claim: true, wantUnreachable: true},
			{name: "AClaimRejectedOverAMovedRefIsRefused", err: failed(fabriclayout.PushFailureNotFastForward), claim: true, wantRefused: true},
			{name: "AnOwnerWriteRejectedOverAMovedRefIsKept", err: failed(fabriclayout.PushFailureNotFastForward)},
			{name: "AnUnclassifiedFailureIsKept", err: errors.New("push failed"), claim: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				err := ownerPushError(tt.err, tt.claim)
				if errors.Is(err, ErrOwnerOriginUnreachable) != tt.wantUnreachable || errors.Is(err, ErrClaimPushRefused) != tt.wantRefused {
					t.Errorf("ownerPushError() = %v; want unreachable = %v and refused = %v", err, tt.wantUnreachable, tt.wantRefused)
				}
				if !errors.Is(err, tt.err) {
					t.Errorf("ownerPushError() = %v; want it to wrap the push's error", err)
				}
				if kept := strings.Contains(err.Error(), "kept locally"); kept == tt.wantUnreachable {
					t.Errorf("ownerPushError() = %v; want the kept-locally text only when origin was reached", err)
				}
			})
		}
	})

	t.Run("APushThatReturned", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name            string
			attempt         int
			ahead, claim    bool
			wantRetry       bool
			wantStartPusher bool
			wantErr         string
		}{
			{name: "APushThatLandedEndsTheWrite", attempt: 1},
			{name: "AFirstPushLeftAheadIsRetried", attempt: 1, ahead: true, wantRetry: true},
			{name: "ARetryThatLandedEndsTheWrite", attempt: 2, claim: true},
			{name: "AnOwnerWriteStillAheadAfterItsRetryPushesAgain", attempt: 2, ahead: true, wantRetry: true},
			{name: "AnOwnerWriteStillAheadAfterItsLastAttemptIsRefused", attempt: ownerPushAttempts, ahead: true, wantStartPusher: true, wantErr: "lym board sync"},
			{name: "AClaimStillAheadAfterItsRetryIsLeftToTheBoardPusher", attempt: 2, ahead: true, claim: true, wantStartPusher: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				retry, startPusher, err := afterOwnerPush(tt.attempt, tt.ahead, tt.claim)
				if retry != tt.wantRetry || startPusher != tt.wantStartPusher {
					t.Errorf("afterOwnerPush(%d, %v, %v) = retry %v, start pusher %v; want %v, %v", tt.attempt, tt.ahead, tt.claim, retry, startPusher, tt.wantRetry, tt.wantStartPusher)
				}
				if got := errorText(err); (tt.wantErr == "" && got != "") || !strings.Contains(got, tt.wantErr) {
					t.Errorf("afterOwnerPush(%d, %v, %v) error = %q; want one naming %q", tt.attempt, tt.ahead, tt.claim, got, tt.wantErr)
				}
				if tt.wantErr != "" && !errors.Is(err, ErrPushDeferred) {
					t.Errorf("afterOwnerPush(%d, %v, %v) error = %v; want it to wrap ErrPushDeferred", tt.attempt, tt.ahead, tt.claim, err)
				}
			})
		}
	})
}

// errorText returns err's text, "" for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// holdAt is the time every hold of the hold tests is written at.
var holdAt = time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)

// heldBy returns an adopt hold of machine over subjects, each with prior owner old.
func heldBy(machine string, subjects ...string) Hold {
	hold := Hold{Kind: HoldKindAdopt, Machine: machine, At: holdAt}
	for _, subject := range subjects {
		hold.Subjects = append(hold.Subjects, HoldSubject{Subject: subject, PriorOwner: "old"})
	}
	return hold
}

func TestAdoptPlan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	here := machinename.Identity{ID: "id-a", Name: "neve"}
	adopt := func(takeHold bool, slugs ...string) AdoptRequest {
		return AdoptRequest{Machine: here.Name, Identity: here, Slugs: slugs, TakeHold: takeHold, Now: holdAt, ParentOf: parentOfBoxed}
	}
	ownFixHold := Hold{
		Kind: HoldKindAdoptFix, Machine: "neve", At: holdAt, FixTask: "fix-1", FixMachine: "neve",
		Subjects: []HoldSubject{{Subject: "beamer", PriorOwner: "neve", Tries: 2}, {Subject: "boxed", PriorOwner: "box"}},
	}
	theirFixHold := heldBy("osl46", "beamer")
	theirFixHold.Kind, theirFixHold.FixTask = HoldKindAdoptFix, "fix-1"
	theirFixHold.Subjects[0].Tries = 1

	tests := []struct {
		name string
		// landed marks the entry boxed done before the adopt, and pruned removes it from the board.
		landed   bool
		pruned   bool
		holds    []Hold
		registry Registry
		req      AdoptRequest
		// wantErr lists texts the refusal holds;
		// a refusal leaves the holds as they stood.
		wantErr     []string
		wantMachine string
		// wantNotErr is a text the refusal must not hold.
		wantNotErr   string
		wantHold     Hold
		wantKept     bool
		wantRecorded []string
		wantRegistry Registry
	}{
		{
			name: "NoHoldWritesTheHoldTheOwnersAndTheRegistry",
			req:  adopt(false, "boxed", "beamer"),
			wantHold: Hold{Kind: HoldKindAdopt, Machine: "neve", At: holdAt,
				Subjects: []HoldSubject{{Subject: "boxed", PriorOwner: "box"}, {Subject: "beamer", PriorOwner: "neve"}}},
			wantRecorded: []string{"boxed", "beamer"},
			wantRegistry: Registry{"id-a": {Name: "neve"}},
		},
		{
			name:  "ThisMachinesSameSetHoldStaysWithItsKindFixTaskAndTries",
			holds: []Hold{ownFixHold}, req: adopt(false, "boxed", "beamer"),
			wantHold: ownFixHold, wantKept: true, wantRecorded: []string{"boxed", "beamer"},
		},
		{
			name:  "ThisMachinesOverlappingOtherSetHoldRefusesNamingItsSubjects",
			holds: []Hold{heldBy("neve", "beamer", "boxed")}, req: adopt(false, "beamer"),
			wantErr: []string{"`lym adopt beamer boxed` first"},
		},
		{
			name:  "ThisMachinesDisjointOtherSetHoldRefusesNamingItsSubjects",
			holds: []Hold{heldBy("neve", "boxed")}, req: adopt(false, "beamer"),
			wantErr: []string{"`lym adopt boxed` first"},
		},
		{
			name:  "AnotherMachinesHoldRefusesNamingItsMachineAndTimeAndNoTakeHoldFlag",
			holds: []Hold{heldBy("osl46", "beamer")}, req: adopt(false, "beamer"),
			wantErr: []string{"osl46", "2026-11-17T09:00:00Z"}, wantMachine: "osl46", wantNotErr: "take-hold",
		},
		{
			name:  "TakeHoldRewritesTheHoldToThisMachineKeepingKindTaskTriesAndPriorOwners",
			holds: []Hold{theirFixHold}, req: adopt(true, "beamer"),
			wantHold: Hold{Kind: HoldKindAdoptFix, Machine: "neve", At: holdAt, FixTask: "fix-1", FixMachine: "osl46",
				Subjects: []HoldSubject{{Subject: "beamer", PriorOwner: "old", Tries: 1}}},
			wantRecorded: []string{"beamer"},
		},
		{
			name:  "TakeHoldOverAnotherSetRefusesNamingTheHoldsSubjectsAndTheTakeHoldRerun",
			holds: []Hold{heldBy("osl46", "beamer", "boxed")}, req: adopt(true, "beamer"),
			wantErr: []string{"lym adopt --take-hold beamer boxed"}, wantMachine: "osl46",
		},
		{
			name: "ALandedSubjectIsNoPartOfThisMachinesHold", landed: true,
			holds: []Hold{ownFixHold}, req: adopt(false, "beamer"),
			wantHold: Hold{Kind: HoldKindAdoptFix, Machine: "neve", At: holdAt, FixTask: "fix-1", FixMachine: "neve",
				Subjects: []HoldSubject{{Subject: "beamer", PriorOwner: "neve", Tries: 2}}},
			wantKept: true, wantRecorded: []string{"beamer"},
		},
		{
			name: "APrunedSubjectIsNoPartOfThisMachinesHold", pruned: true,
			holds: []Hold{heldBy("neve", "beamer", "boxed")}, req: adopt(false, "beamer"),
			wantHold: heldBy("neve", "beamer"), wantKept: true, wantRecorded: []string{"beamer"},
		},
		{
			name: "TakeHoldLeavesOutALandedSubject", landed: true,
			holds: []Hold{heldBy("osl46", "boxed", "beamer")}, req: adopt(true, "beamer"),
			wantHold: heldBy("neve", "beamer"), wantRecorded: []string{"beamer"},
		},
		{
			name: "AHoldWhoseEverySubjectLandedGivesWayToANewOne", landed: true,
			holds: []Hold{heldBy("neve", "boxed")}, req: adopt(false, "beamer"),
			wantHold:     Hold{Kind: HoldKindAdopt, Machine: "neve", At: holdAt, Subjects: []HoldSubject{{Subject: "beamer", PriorOwner: "neve"}}},
			wantRecorded: []string{"beamer"},
		},
		{
			name: "AnotherMachinesHoldWhoseEverySubjectLandedStillRefusesAPlainAdopt", landed: true,
			holds: []Hold{heldBy("osl46", "boxed")}, req: adopt(false, "beamer"),
			wantErr: []string{"osl46"}, wantMachine: "osl46", wantNotErr: "take-hold",
		},
		{
			name:     "ARefusedRegistrationWritesNothing",
			registry: Registry{"id-b": {Name: "neve"}}, req: adopt(false, "beamer"),
			wantErr: []string{"machine registration refused"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := seededOwnerStore(t, "neve")
			store.parentOf = tt.req.ParentOf
			store.holds = slices.Clone(tt.holds)
			store.machines = tt.registry
			if tt.landed {
				done := StatusDone
				store.tasks[slices.IndexFunc(store.tasks, func(task Task) bool { return task.Slug == "boxed" })].Status = &done
			}
			if tt.pruned {
				store.tasks = slices.DeleteFunc(store.tasks, func(task Task) bool { return task.Slug == "boxed" })
			}
			subjects := adoptSubjects(tt.req)

			written, kept, _, err := planAdopt(store, tt.req, subjects)

			if len(tt.wantErr) > 0 {
				for _, want := range tt.wantErr {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("planAdopt() error = %v; want it to hold %q", err, want)
					}
				}
				if tt.wantNotErr != "" && err != nil && strings.Contains(err.Error(), tt.wantNotErr) {
					t.Errorf("planAdopt() error = %v; want no mention of %q", err, tt.wantNotErr)
				}
				var refusal *HoldRefusal
				if tt.wantMachine != "" && (!errors.As(err, &refusal) || refusal.Machine != tt.wantMachine) {
					t.Errorf("planAdopt() error = %v; want a *HoldRefusal naming %s", err, tt.wantMachine)
				}
				if !reflect.DeepEqual(store.holds, tt.holds) {
					t.Errorf("holds = %+v after a refusal; want %+v", store.holds, tt.holds)
				}
				return
			}
			if err != nil {
				t.Fatalf("planAdopt() error = %v; want nil", err)
			}
			got, err := settleAdopt(storeOwners(store), here, subjects, written, kept)
			if err != nil {
				t.Fatalf("settleAdopt() error = %v; want nil", err)
			}
			if !reflect.DeepEqual(got.Hold, tt.wantHold) || got.Kept != tt.wantKept {
				t.Errorf("settleAdopt() = hold %+v, kept %v; want %+v, %v", got.Hold, got.Kept, tt.wantHold, tt.wantKept)
			}
			if !slices.Equal(got.Recorded, tt.wantRecorded) {
				t.Errorf("Recorded = %v; want %v", got.Recorded, tt.wantRecorded)
			}
			for _, slug := range tt.wantRecorded {
				if owner := entryOfStore(t, store, slug).OwnerMachine; owner != "neve" {
					t.Errorf("owner of %s = %q; want neve", slug, owner)
				}
			}
			if tt.wantRegistry != nil && !reflect.DeepEqual(store.machines, tt.wantRegistry) {
				t.Errorf("registry = %v; want %v", store.machines, tt.wantRegistry)
			}
			if _, again, changed, err := planAdopt(store, tt.req, subjects); err != nil || !again || changed {
				t.Errorf("planAdopt() again = kept %v, changed %v, %v; want true, false, nil", again, changed, err)
			}
		})
	}
}

// storeHolding returns an in-memory store with a copy of holds, whose board holds the open beams beamer and boxed.
func storeHolding(t *testing.T, holds []Hold) *Store {
	t.Helper()
	store := NewStore("")
	addBeam(t, store, "beamer", "neve", false)
	addBeam(t, store, "boxed", "neve", false)
	store.holds = slices.Clone(holds)
	return store
}

func TestHoldSetterPlans(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	here := machinename.Identity{ID: "id-a", Name: "neve"}

	t.Run("FixHold", func(t *testing.T) {
		t.Parallel()
		own := heldBy("neve", "beamer", "boxed")
		tests := []struct {
			name  string
			holds []Hold
			// wantErr is a text the refusal holds;
			// empty requires the rewrite.
			wantErr     string
			wantMachine string
		}{
			{name: "NoHoldIsRefusedWithTheAdoptThatWritesOne", wantErr: "lym adopt beamer"},
			{name: "AnotherMachinesHoldIsRefusedNamingIt", holds: []Hold{heldBy("osl46", "beamer")}, wantErr: "osl46", wantMachine: "osl46"},
			{name: "ThisMachinesHoldBecomesAnAdoptFixHoldWithItsTries", holds: []Hold{own}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				store := storeHolding(t, tt.holds)

				want, changed, err := planFixHold(store, here, "fix-7", map[string]int{"beamer": 2})

				if tt.wantErr != "" {
					var refusal *HoldRefusal
					if !errors.As(err, &refusal) || refusal.Machine != tt.wantMachine || !strings.Contains(err.Error(), tt.wantErr) {
						t.Errorf("planFixHold() error = %v; want a *HoldRefusal naming machine %q and %q", err, tt.wantMachine, tt.wantErr)
					}
					return
				}
				wantHold := Hold{Kind: HoldKindAdoptFix, Machine: "neve", At: holdAt, FixTask: "fix-7", FixMachine: "neve",
					Subjects: []HoldSubject{{Subject: "beamer", PriorOwner: "old", Tries: 2}, {Subject: "boxed", PriorOwner: "old"}}}
				if err != nil || !changed || !reflect.DeepEqual(want, wantHold) || !reflect.DeepEqual(store.holds, []Hold{wantHold}) {
					t.Errorf("planFixHold() = %+v, %v, %v with holds %+v; want %+v written", want, changed, err, store.holds, wantHold)
				}
				if _, changed, err := planFixHold(store, here, "fix-7", map[string]int{"beamer": 2}); err != nil || changed {
					t.Errorf("planFixHold() again = changed %v, %v; want no change", changed, err)
				}
			})
		}
	})

	t.Run("ClearHold", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name         string
			holds        []Hold
			wantSubjects []string
			wantCleared  bool
			wantMachine  string
			wantHolds    []Hold
		}{
			{name: "NoHoldStandingClearsNothing"},
			{name: "ThisMachinesHoldIsRemoved", holds: []Hold{heldBy("neve", "beamer")}, wantSubjects: []string{"beamer"}, wantCleared: true},
			{name: "AnotherMachinesHoldIsRefusedNamingItAndLeft", holds: []Hold{heldBy("osl46", "beamer")}, wantMachine: "osl46", wantHolds: []Hold{heldBy("osl46", "beamer")}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				store := storeHolding(t, tt.holds)

				subjects, cleared, err := planClearHold(store, here)

				var refusal *HoldRefusal
				if refused := errors.As(err, &refusal); refused != (tt.wantMachine != "") || (refused && refusal.Machine != tt.wantMachine) {
					t.Errorf("planClearHold() error = %v; want a refusal naming %q", err, tt.wantMachine)
				}
				if cleared != tt.wantCleared || !slices.Equal(subjects, tt.wantSubjects) || !reflect.DeepEqual(store.holds, tt.wantHolds) {
					t.Errorf("planClearHold() = %v, %v with holds %+v; want %v, %v with %+v", subjects, cleared, store.holds, tt.wantSubjects, tt.wantCleared, tt.wantHolds)
				}
			})
		}
	})
}

func TestHoldSettles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	here := machinename.Identity{ID: "id-a", Name: "neve"}
	registry := Registry{"id-a": {Name: "neve"}}
	own := heldBy("neve", "beamer", "boxed")
	ownFix := own
	ownFix.Kind, ownFix.FixTask, ownFix.FixMachine = HoldKindAdoptFix, "fix-7", "neve"
	ownersWith := func(beamerOwner string, holds ...Hold) Owners {
		return Owners{
			Prime:    "neve",
			Entries:  map[string]OwnerEntry{"beamer": {IsProject: true, Beam: true, Owner: beamerOwner}, "boxed": {IsProject: true, Beam: true, Owner: "neve"}},
			Registry: registry,
			Holds:    holds,
		}
	}
	adopt := func(owners Owners) error {
		_, err := settleAdopt(owners, here, []string{"beamer", "boxed"}, []string{"beamer", "boxed"}, false)
		return err
	}
	fix := func(owners Owners) error {
		_, err := settleFixHold(owners, here, ownFix)
		return err
	}
	clearHold := func(owners Owners) error {
		return settleClearHold(owners, here, []string{"beamer", "boxed"})
	}

	tests := []struct {
		name   string
		settle func(Owners) error
		owners Owners
		// wantRefused requires a *HoldRefusal naming wantMachine, with OwnStands wantOwnStands and holding wantText.
		wantRefused   bool
		wantMachine   string
		wantOwnStands bool
		wantText      string
	}{
		{name: "AnAdoptWhoseHoldStands", settle: adopt, owners: ownersWith("neve", own)},
		{name: "AnAdoptWhoseRaceAnotherMachineWonRefusesNamingTheWinner", settle: adopt, owners: ownersWith("osl46", heldBy("osl46", "beamer")),
			wantRefused: true, wantMachine: "osl46", wantText: "osl46"},
		{name: "AnAdoptWhoseSubjectAnotherMachineOwnsRefusesNamingIt", settle: adopt, owners: ownersWith("osl46", own),
			wantRefused: true, wantMachine: "osl46", wantOwnStands: true, wantText: "owns beamer"},
		{name: "AnAdoptWhoseHoldIsGoneRefusesWithTheAdopt", settle: adopt, owners: ownersWith("neve"),
			wantRefused: true, wantText: "lym adopt beamer boxed"},
		{name: "AFixHoldStandingAsWritten", settle: fix, owners: ownersWith("neve", ownFix)},
		{name: "AFixHoldATakeHoldBeatRefusesNamingTheOtherMachine", settle: fix, owners: ownersWith("neve", heldBy("osl46", "beamer", "boxed")),
			wantRefused: true, wantMachine: "osl46", wantText: "osl46"},
		{name: "AFixHoldWhoseReplayLostTheHoldRefusesNamingBothSubjects", settle: fix, owners: ownersWith("neve"),
			wantRefused: true, wantText: "lym adopt beamer boxed"},
		{name: "AClearThatLanded", settle: clearHold, owners: ownersWith("neve")},
		{name: "AClearATakeHoldBeatRefusesNamingTheOtherMachine", settle: clearHold, owners: ownersWith("neve", heldBy("osl46", "beamer", "boxed")),
			wantRefused: true, wantMachine: "osl46", wantText: "osl46"},
		{name: "AClearWhoseReplayLostTheRemovalRefusesWithTheHoldStanding", settle: clearHold, owners: ownersWith("neve", ownFix),
			wantRefused: true, wantOwnStands: true, wantText: "lym adopt beamer boxed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.settle(tt.owners)

			if !tt.wantRefused {
				if err != nil {
					t.Errorf("settle error = %v; want nil", err)
				}
				return
			}
			var refusal *HoldRefusal
			if !errors.As(err, &refusal) {
				t.Fatalf("settle error = %v; want a *HoldRefusal", err)
			}
			if refusal.Machine != tt.wantMachine || refusal.OwnStands != tt.wantOwnStands || !strings.Contains(refusal.Error(), tt.wantText) {
				t.Errorf("refusal = %+v; want machine %q, own stands %v and the text %q", refusal, tt.wantMachine, tt.wantOwnStands, tt.wantText)
			}
		})
	}
}
