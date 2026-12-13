// owner_test.go covers batten's owner checks over fake owner seams.
// It tests the start check and the Worktree-Teardown owner pre-flight;
// it also tests the pass exit codes of the owner refusals and the owner keys of the status envelope.

package battencli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRefuseStartOwnedElsewhere covers the owner check of a start.
// An owner elsewhere refuses, and so does an unspawned member of a beam whose beam another machine owns;
// an owner here, an absent entry and a receiver with no seams pass;
// a pull that fails refuses with its way forward, an unreadable machine name refuses keeping its own,
// and a hub with no prime owner has this machine claim it first.
func TestRefuseStartOwnedElsewhere(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	tests := []struct {
		name       string
		fake       fakeOwners
		wantErrors []string
		// wantOwner, when set, is the owner an *OwnedElsewhereError in the refusal names; a refusal with none must not be one.
		wantOwner string
		wantPulls int
		wantSets  []string
		// markerAfterPull makes the cancel marker read absent before the pull and present once it ran.
		markerAfterPull bool
		// parent is the slug the owner seams' ParentOf answers for every entry, "" keeping the fake's prime.
		parent string
	}{
		{
			name: "UnspawnedBeamMemberReadsItsBeamsOwnerElsewhere",
			fake: fakeOwners{machine: "here", owners: boardengine.Owners{
				Prime: "here",
				Entries: map[string]boardengine.OwnerEntry{
					slug: {IsTask: true},
					"b":  {Owner: "there", IsProject: true, Beam: true},
				},
			}},
			parent:     "b",
			wantErrors: []string{`"there"`, "`lym adopt b`"},
			wantOwner:  "there",
			wantPulls:  1,
		},
		{
			name:       "RootTaskOwnedElsewhereNamesRoot",
			fake:       fakeOwners{machine: "here", owners: boardengine.Owners{Prime: "there", Entries: map[string]boardengine.OwnerEntry{slug: {IsTask: true}}}},
			wantErrors: []string{`"there"`, "`lym adopt root`"},
			wantOwner:  "there",
			wantPulls:  1,
		},
		{
			name:            "CancelMarkerAppearingDuringThePullRefusesBeforeTheClaim",
			fake:            fakeOwners{machine: "here", owners: ownedBy("", "here", false)},
			wantErrors:      []string{"a cancel of some-slug is under way", "way forward"},
			wantPulls:       1,
			markerAfterPull: true,
		},
		{
			name:       "EntryOwnedElsewhereRefuses",
			fake:       fakeOwners{machine: "here", owners: ownedBy("here", "there", false)},
			wantErrors: []string{`"there"`, "`lym adopt some-beam`"},
			wantOwner:  "there",
			wantPulls:  1,
		},
		{
			name:      "EntryOwnedHerePasses",
			fake:      fakeOwners{machine: "here", owners: ownedBy("here", "here", false)},
			wantPulls: 1,
		},
		{
			name:      "AbsentEntryPasses",
			fake:      fakeOwners{machine: "here", owners: boardengine.Owners{Prime: "there"}},
			wantPulls: 1,
		},
		{
			name:       "UnreachablePullRefusesNamingTheRerun",
			fake:       fakeOwners{machine: "here", pullErr: fmt.Errorf("%w: fetch failed", boardengine.ErrOwnerOriginUnreachable)},
			wantErrors: []string{"needs origin", "lym batten run " + slug, "once origin answers"},
			wantPulls:  1,
		},
		{
			name:       "DivergedPullRefusesNamingItsDetail",
			fake:       fakeOwners{machine: "here", pullErr: errors.New("the board could not be brought up to date: diverged; run lym board sync")},
			wantErrors: []string{"diverged; run lym board sync"},
			wantPulls:  1,
		},
		{
			name:       "UnreadableMachineNameRefusesKeepingItsWayForward",
			fake:       fakeOwners{machineErr: errors.New("the machine file /cfg/machine.json does not read; way forward: run `lym machine name <name>`"), owners: ownedBy("here", "here", false)},
			wantErrors: []string{"/cfg/machine.json", "lym machine name", "lym batten run " + slug},
		},
		{
			name:      "HubWithNoPrimeOwnerClaimsItForThisMachine",
			fake:      fakeOwners{machine: "here", owners: ownedBy("", "", false)},
			wantPulls: 1,
			wantSets:  []string{"prime"},
		},
		{
			name:       "LostPrimeClaimReadsTheOtherMachinesClaim",
			fake:       fakeOwners{machine: "here", owners: ownedBy("", "", false), primeLostTo: "there"},
			wantErrors: []string{`"there"`, "`lym adopt some-beam`"},
			wantOwner:  "there",
			wantPulls:  1,
			wantSets:   []string{"prime"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := tt.fake
			seams := fake.seams()
			if tt.parent != "" {
				seams.ParentOf = func(string) (string, error) { return tt.parent, nil }
			}
			c := &battenCLI{slug: slug, owner: seams}
			if tt.markerAfterPull {
				c.guard.Marker = func() (cancelMarkerReading, error) {
					return cancelMarkerReading{Present: fake.pulls > 0, WriterAlive: true}, nil
				}
			}

			err := c.refuseStartOwnedElsewhere()

			if len(tt.wantErrors) == 0 && err != nil {
				t.Fatalf("refuseStartOwnedElsewhere() = %v; want nil", err)
			}
			if len(tt.wantErrors) > 0 && err == nil {
				t.Fatalf("refuseStartOwnedElsewhere() = nil; want a refusal carrying %q", tt.wantErrors)
			}
			for _, want := range tt.wantErrors {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refuseStartOwnedElsewhere() = %q; want it to carry %q", err.Error(), want)
				}
			}
			var owned *OwnedElsewhereError
			if isOwned := errors.As(err, &owned); isOwned != (tt.wantOwner != "") || (isOwned && owned.Owner != tt.wantOwner) {
				t.Errorf("refuseStartOwnedElsewhere() = %v; want an *OwnedElsewhereError naming owner %q only when one is set", err, tt.wantOwner)
			}
			if fake.pulls != tt.wantPulls {
				t.Errorf("pulls = %d; want %d", fake.pulls, tt.wantPulls)
			}
			if strings.Join(fake.sets, ",") != strings.Join(tt.wantSets, ",") {
				t.Errorf("owner writes = %v; want %v", fake.sets, tt.wantSets)
			}
		})
	}

	t.Run("ReceiverWithNoSeamsPasses", func(t *testing.T) {
		t.Parallel()

		if err := (&battenCLI{slug: slug}).refuseStartOwnedElsewhere(); err != nil {
			t.Errorf("refuseStartOwnedElsewhere() = %v; want nil for a receiver with no owner seams", err)
		}
	})
}

// TestOwnerPreflight_TeardownResume covers a resume at Worktree-Teardown whose task worktree is gone.
// It runs no origin reconcile.
// It resumes when the local board shows the run owned here;
// when it shows another owner, it refuses naming the owner and the adopt, with no wait for origin.
// A resume at another row with its pair gone still runs the reconcile;
// so does a Worktree-Teardown resume with its pair present.
func TestOwnerPreflight_TeardownResume(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name          string
		producer      string
		owners        boardengine.Owners
		wantErrors    []string
		wantReconcile bool
		// pairPresent creates the task worktree before the call.
		pairPresent bool
	}{
		{
			name:     "OwnedHereResumes",
			producer: battenrecipe.NameWorktreeTeardown,
			owners:   ownedBy("here", "here", true),
		},
		{
			name:     "UnownedResumes",
			producer: battenrecipe.NameWorktreeTeardown,
			owners:   ownedBy("here", "", true),
		},
		{
			name:          "TeardownWithPairPresentRunsTheReconcile",
			producer:      battenrecipe.NameWorktreeTeardown,
			owners:        ownedBy("here", "here", true),
			wantReconcile: true,
			pairPresent:   true,
		},
		{
			name:       "OwnedElsewhereRefusesNamingTheAdopt",
			producer:   battenrecipe.NameWorktreeTeardown,
			owners:     ownedBy("here", "there", true),
			wantErrors: []string{`"there"`, "`lym adopt some-beam`"},
		},
		{
			name:          "OtherRowRunsTheReconcile",
			producer:      battenrecipe.NameLand,
			owners:        ownedBy("here", "here", true),
			wantReconcile: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			if tt.pairPresent {
				// A directory whose .git holds HEAD, objects and refs is a worktree root to lymcwd.ResolveWorktree.
				gitDir := filepath.Join(fabricengine.WorktreePath(c.location, c.slug), ".git")
				for _, sub := range []string{"objects", "refs"} {
					if err := os.MkdirAll(filepath.Join(gitDir, sub), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			fake := fakeOwners{machine: "here", owners: tt.owners}
			c.owner = fake.seams()
			reconciled := false
			c.reconcile = func(string) (fabriclayout.OriginReport, error) {
				reconciled = true
				return fabriclayout.OriginReport{}, nil
			}

			err := c.ownerPreflight(true, shedengine.Status{CurrentProducer: tt.producer})

			if len(tt.wantErrors) == 0 && err != nil {
				t.Fatalf("ownerPreflight() = %v; want nil", err)
			}
			if len(tt.wantErrors) > 0 {
				var owned *OwnedElsewhereError
				if !errors.As(err, &owned) {
					t.Fatalf("ownerPreflight() = %v; want an *OwnedElsewhereError", err)
				}
				for _, want := range tt.wantErrors {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("ownerPreflight() = %q; want it to carry %q", err.Error(), want)
					}
				}
				if strings.Contains(err.Error(), "once origin answers") {
					t.Errorf("ownerPreflight() = %q; want no re-run once origin answers, since a re-run skips the reconcile again", err.Error())
				}
			}
			if reconciled != tt.wantReconcile {
				t.Errorf("reconcile ran = %v; want %v", reconciled, tt.wantReconcile)
			}
		})
	}
}

// TestPreflightRunOwner_RemoveFollowUp pins that a resume refusal naming `lym fabric remove` ends in the follow-up.
// The follow-up is the step that settles the run's batten record, in place of the re-run.
// A refusal naming no removal is returned unchanged.
func TestPreflightRunOwner_RemoveFollowUp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	record := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: battenrecipe.NameRunShed}
	tests := []struct {
		name       string
		wayForward string
		// wantFollowUp reports whether the refusal must end in the text of `BattenFollowUp` in place of the re-run.
		wantFollowUp bool
	}{
		{name: "BranchNamingTheRemovalEndsInTheFollowUp", wayForward: "run `lym fabric remove some-slug` to clear the gone branch", wantFollowUp: true},
		{name: "BranchNamingNoRemovalIsUnchanged", wayForward: "reset it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			// A .git directory tells hubgeom the receiver's location is the prime, which the owner pause read needs.
			if err := os.MkdirAll(filepath.Join(c.location.WorktreePath(), ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, record); err != nil {
				t.Fatalf("write the status file: %v", err)
			}
			c.reconcile = func(string) (fabriclayout.OriginReport, error) {
				return fabriclayout.OriginReport{
					Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: tt.wayForward}},
					Branches: []fabriclayout.BranchOutcome{{Branch: "some-slug-records", Repo: "records", Slug: slug, State: fabriclayout.BranchDiverged, WayForward: tt.wayForward}},
				}, nil
			}

			err := c.preflightRunOwner()

			if err == nil {
				t.Fatal("preflightRunOwner() = nil; want the stopped refusal")
			}
			ending := resumeReentry(slug)
			if tt.wantFollowUp {
				ending = pairteardown.BattenFollowUp(slug, record, true)
			}
			want := fmt.Sprintf("battencli: cannot resume %q: branch some-slug-records is diverged against origin; %s; %s", slug, tt.wayForward, ending)
			if err.Error() != want {
				t.Errorf("preflightRunOwner() = %q; want %q", err.Error(), want)
			}
		})
	}
}

// TestPassExitCode asserts the exit code a pass returns for each refusal.
// A refusal of a run another machine owns that the pre-run reaches exits 77, wrapped or not.
// A covered run exits 78.
// A continue pass of a run dobby may not continue exits 79.
// A pass whose catch-up could not reach origin exits 80.
// One whose catch-up's board push stayed deferred exits 83, and one whose catch-up failed otherwise exits 81.
// Any other error exits 1.
// A claim the Worktree-Create row loses is not a row here.
// No pre-run wraps it, and its stop ends in the driver's own envelope.
func TestPassExitCode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	elsewhereReport := fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryOwnedElsewhere, Owner: "there"}}}
	tests := []struct {
		name string
		err  func() error
		want int
	}{
		{"ResumeVerdictOwnedElsewhere", func() error { return resumeRefusal(slug, elsewhereReport) }, dobbyengine.PassExitOwnedElsewhere},
		{"StartOwnedElsewhere", func() error {
			fake := fakeOwners{machine: "here", owners: ownedBy("here", "there", false)}
			return (&battenCLI{slug: slug, owner: fake.seams()}).refuseStartOwnedElsewhere()
		}, dobbyengine.PassExitOwnedElsewhere},
		{"ResumeWithOriginUnreachableAndLocalBoardElsewhere", func() error {
			fake := fakeOwners{machine: "here", owners: ownedBy("here", "there", true)}
			return (&battenCLI{slug: slug, owner: fake.seams()}).refuseOwnedElsewhereOnLocalBoard("")
		}, dobbyengine.PassExitOwnedElsewhere},
		{"WrappedOwnedElsewhere", func() error { return fmt.Errorf("outer: %w", ownedElsewhereFor(slug, "there", "some-beam")) }, dobbyengine.PassExitOwnedElsewhere},
		{"Covered", func() error { return &coveredRefusal{err: errors.New("pause: held")} }, dobbyengine.PassExitCovered},
		{"ContinueRefused", func() error { return fmt.Errorf("outer: %w", &continueRefusal{reason: "no state", slug: slug}) }, dobbyengine.PassExitContinueRefused},
		{"CatchUpOriginUnreachable", func() error {
			return fmt.Errorf("outer: %w", &catchUpRefusal{text: "origin is unreachable", err: fmt.Errorf("pull: %w", dobbyengine.ErrOriginUnreachable)})
		}, dobbyengine.PassExitOriginWait},
		{"CatchUpBoardPushDeferred", func() error {
			return fmt.Errorf("outer: %w", &catchUpRefusal{text: "the catch-up failed", err: fmt.Errorf("register: %w", boardengine.ErrPushDeferred)})
		}, dobbyengine.PassExitBoardPushDeferred},
		{"CatchUpFailedOtherwise", func() error {
			return fmt.Errorf("outer: %w", &catchUpRefusal{text: "the catch-up failed", err: errors.New("push refused")})
		}, dobbyengine.PassExitCatchUpRefused},
		{"PlainError", func() error { return errors.New("boom") }, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.err()
			if err == nil {
				t.Fatal("the refusal source returned nil; want a refusal")
			}
			if got := passExitCode(err); got != tt.want {
				t.Errorf("passExitCode(%v) = %d; want %d", err, got, tt.want)
			}
		})
	}
}

// TestBattenStatus_CarriesTheOwner asserts the status envelope carries owner_machine, the slug's effective owner.
// It also carries owned_here, whether this machine holds the slug.
// Neither field appears for an unreadable board or a receiver with no owner seams.
func TestBattenStatus_CarriesTheOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		fake      *fakeOwners
		wantOwner any
		wantHere  any
	}{
		{name: "OwnedHere", fake: &fakeOwners{machine: "here", owners: ownedBy("here", "here", true)}, wantOwner: "here", wantHere: true},
		{name: "OwnedElsewhere", fake: &fakeOwners{machine: "here", owners: ownedBy("here", "there", true)}, wantOwner: "there", wantHere: false},
		{name: "UnreadableBoardAddsNeither", fake: &fakeOwners{machine: "here", readErr: errors.New("board.json is corrupt")}},
		{name: "NoSeamsAddsNeither"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newFakeReceiver(t, nil)
			if tt.fake != nil {
				c.owner = tt.fake.seams()
			}

			extras, err := c.battenStatusExtras(shedengine.Status{State: shedengine.StateRunning})

			if err != nil {
				t.Fatalf("battenStatusExtras() error = %v; want nil", err)
			}
			if got := extras["owner_machine"]; got != tt.wantOwner {
				t.Errorf("owner_machine = %v; want %v", got, tt.wantOwner)
			}
			if got := extras["owned_here"]; got != tt.wantHere {
				t.Errorf("owned_here = %v; want %v", got, tt.wantHere)
			}
		})
	}
}
