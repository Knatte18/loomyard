// sharedbootstrap_test.go covers the bootstrap helpers in sharedbootstrap.go without a real hub or reed session.
// Tests drive a hand-populated *loomCLI receiver, bypassing wire.
// seedAndCommitBootstrap reads a real git-backed records sibling in its first step, fabricengine.ReadOrigin.
// That holds even on the record-already-found path, so no test here drives it past bootstrapStageOrigin.
// Seed-write coverage lives in loomSeedFor and bootstrapCommitPaths, two pure helpers.
// seedAndCommitBootstrap delegates to them.
// They cover the recipe, driver and param shape, and WriteSeed's idempotency.
// They also check the seed's presence in the commit pathspec.

package loomcli

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBootstrapStage_ConstantsAreDistinctAndZeroValued asserts that the stage constants are distinct,
// and that bootstrapStageNone is the zero value.
// Every stage a caller can receive is one of the declared constants.
//
//testtiming:keep pins the bootstrap stage constants being distinct with bootstrapStageNone the zero value; no behavior test asserts the enumeration
func TestBootstrapStage_ConstantsAreDistinctAndZeroValued(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if bootstrapStageNone != 0 {
		t.Errorf("bootstrapStageNone = %d; want 0 (the zero value)", bootstrapStageNone)
	}

	all := []bootstrapStage{bootstrapStageNone, bootstrapStageOrigin, bootstrapStageSeed, bootstrapStageOwnership, bootstrapStageCommit}
	seen := make(map[bootstrapStage]bool, len(all))
	for _, s := range all {
		if seen[s] {
			t.Errorf("bootstrapStage %d is declared more than once among the five constants", s)
		}
		seen[s] = true
	}
	if len(seen) != 5 {
		t.Errorf("got %d distinct bootstrapStage values; want 5", len(seen))
	}
}

// TestSeedAndCommitBootstrap_SecondCallDoesNotDivergeOnErrSeedExists asserts idempotency of seedAndCommitBootstrap.
// Calling it twice in a row against the same receiver yields the same stage and error both times.
// The second call must never surface a hard failure the first call did not already surface.
//
// The receiver has no real fabric behind it (no git repository, no records sibling).
// Both calls therefore fail at bootstrapStageOrigin, the first sub-step that needs a real fabric to proceed past.
// Observing loomshed.Seed's ErrSeedExists tolerance needs a real git repository behind c.location.
// This untagged suite must not spawn one, so that deeper coverage belongs to a tagged suite.
func TestSeedAndCommitBootstrap_SecondCallDoesNotDivergeOnErrSeedExists(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	loc := &lymcwd.Location{HubPath: dir, WorktreeName: "pair", AnchorRel: "."}
	c := &loomCLI{
		location: loc,
		shedPaths: shedbuild.ShedPaths{
			StatusPath:     filepath.Join(dir, "status.json"),
			StatusLockPath: filepath.Join(dir, "status.json.lock"),
		},
	}

	parent1, _, stage1, err1 := c.seedAndCommitBootstrap("pair", "main")
	parent2, _, stage2, err2 := c.seedAndCommitBootstrap("pair", "main")

	if stage1 != stage2 {
		t.Errorf("seedAndCommitBootstrap stage diverged across two calls: first = %d, second = %d", stage1, stage2)
	}
	if parent1 != parent2 {
		t.Errorf("seedAndCommitBootstrap parent diverged across two calls: first = %q, second = %q", parent1, parent2)
	}
	if (err1 == nil) != (err2 == nil) {
		t.Errorf("seedAndCommitBootstrap error-ness diverged across two calls: first = %v, second = %v", err1, err2)
	}
	if err2 != nil && err1 != nil && err2.Error() != err1.Error() {
		t.Errorf("seedAndCommitBootstrap's second call surfaced a different error than the first: first = %v, second = %v", err1, err2)
	}
}

// TestNoStoredRecordStartRefusal pins the first start's refusal of an entry with no stored record, filled in.
// Both of its ways forward must run as typed: the batten pair's cancel and re-run, and any other pair's re-seed.
func TestNoStoredRecordStartRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := noStoredRecordStartRefusal("t1", "/hub/t1/_lym/shed/self/seed.json", "go", "main").Error()

	want := `loom: t1 runs the jacquard recipe, which builds from a stored decision record, and it holds none; ` +
		`way forward: run the task as tapestry, which discusses it first. ` +
		`For a pair batten made, from the hub's prime worktree: "lym batten cancel t1 --remove", ` +
		`"lym board upsert '{"slug":"t1","recipe":"tapestry"}'", "lym board set-status '{"slug":"t1","status":null}'", ` +
		`then "lym batten run t1". ` +
		`For any other pair, from its task worktree: "rm '/hub/t1/_lym/shed/self/seed.json'", ` +
		`"lym shed seed self --recipe tapestry --driver go --param parent=main", then "lym loom start"`
	if got != want {
		t.Errorf("noStoredRecordStartRefusal() = %q; want %q", got, want)
	}
}

// TestLoomSeedFor_WriteSeedIsIdempotent asserts that loomSeedFor's shape carries RecipeTapestry and the given driver.
// It also asserts that writing that shape a second time leaves the seed unchanged.
// The same parent, driver, location and run-id are used both times.
// That idempotency is what makes a crashed-and-resumed bootstrap safe to re-run.
func TestLoomSeedFor_WriteSeedIsIdempotent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	loc := &lymcwd.Location{HubPath: dir, WorktreeName: "pair", AnchorRel: "."}

	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, loomSeedFor(shedrun.RecipeTapestry, "main", shedrun.DriverGo)); err != nil {
		t.Fatalf("first WriteSeed(...) = %v; want nil", err)
	}
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, loomSeedFor(shedrun.RecipeTapestry, "main", shedrun.DriverGo)); err != nil {
		t.Errorf("second WriteSeed(...) = %v; want nil (idempotent against a byte-identical seed)", err)
	}

	seed, found, err := shedrun.ReadSeed(loc, shedrun.SelfRunID)
	if err != nil {
		t.Fatalf("ReadSeed(...) = %v; want nil", err)
	}
	if !found {
		t.Fatal("ReadSeed(...) found = false; want true")
	}
	if seed.Recipe != shedrun.RecipeTapestry {
		t.Errorf("ReadSeed(...).Recipe = %q; want %q", seed.Recipe, shedrun.RecipeTapestry)
	}
	if seed.Driver != shedrun.DriverGo {
		t.Errorf("ReadSeed(...).Driver = %q; want %q", seed.Driver, shedrun.DriverGo)
	}
	// The seed carries a single "parent" param matching the given parent.
	if want := map[string]string{"parent": "main"}; !reflect.DeepEqual(seed.Params, want) {
		t.Errorf("ReadSeed(...).Params = %v; want %v", seed.Params, want)
	}
}

// TestResolveSeedDriver covers resolveSeedDriver: an unseeded worktree takes the resolved shed.driver_kind,
// and a recorded seed's driver wins over it.
func TestResolveSeedDriver(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		existing shedrun.Seed
		found    bool
		kind     string
		want     string
	}{
		{"Unseeded_DefaultsToLLM", shedrun.Seed{}, false, shedrun.DriverLLM, shedrun.DriverLLM},
		{"AlreadySeededGo_Preserved", shedrun.Seed{Driver: shedrun.DriverGo}, true, shedrun.DriverLLM, shedrun.DriverGo},
		{"AlreadySeededLLM_Preserved", shedrun.Seed{Driver: shedrun.DriverLLM}, true, shedrun.DriverGo, shedrun.DriverLLM},
		{"UnseededGoKind_TakesGo", shedrun.Seed{}, false, shedrun.DriverGo, shedrun.DriverGo},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveSeedDriver(tt.existing, tt.found, tt.kind)
			if got != tt.want {
				t.Errorf("resolveSeedDriver(%+v, %v, %q) = %q; want %q", tt.existing, tt.found, tt.kind, got, tt.want)
			}
			// A recorded driver survives this step's write: the seed built from the result carries it.
			if seed := loomSeedFor(shedrun.RecipeTapestry, "main", got); seed.Driver != tt.want {
				t.Errorf("loomSeedFor(%q, %q).Driver = %q; want %q", "main", got, seed.Driver, tt.want)
			}
		})
	}
}

// TestResolveSeedRecipe covers resolveSeedRecipe's read-through: an unseeded worktree takes loom,
// and a recorded recipe is preserved.
// The read-through keeps `lym loom start` from writing a recipe over an existing seed.
func TestResolveSeedRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		existing shedrun.Seed
		found    bool
		want     string
	}{
		{"Unseeded_DefaultsToLoom", shedrun.Seed{}, false, shedrun.RecipeTapestry},
		{"AlreadySeededLoom_Preserved", shedrun.Seed{Recipe: shedrun.RecipeTapestry}, true, shedrun.RecipeTapestry},
		{"AlreadySeededDarn_Preserved", shedrun.Seed{Recipe: shedrun.RecipeDarn}, true, shedrun.RecipeDarn},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveSeedRecipe(tt.existing, tt.found)
			if got != tt.want {
				t.Errorf("resolveSeedRecipe(%+v, %v) = %q; want %q", tt.existing, tt.found, got, tt.want)
			}
			if seed := loomSeedFor(got, "main", shedrun.DriverGo); seed.Recipe != tt.want {
				t.Errorf("loomSeedFor(%q, ...).Recipe = %q; want %q", got, seed.Recipe, tt.want)
			}
		})
	}
}

// TestBootstrapCommitPaths asserts the pathspec that seedAndCommitBootstrap commits.
// The status file, the seed and the origin record are always committed,
// so a crashed-and-resumed bootstrap's seed self-heals into the fabric.
// The friction directory is committed only when it holds tracked or untracked content,
// and the stencil pins record only when it is on disk.
func TestBootstrapCommitPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// The pathspecs are anchor-relative, so they do not depend on which hub a row's location names.
	shapeLoc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "task-slug", AnchorRel: "."}
	base := []string{
		shedrun.StatusRel(shapeLoc, shedrun.SelfRunID),
		shedrun.SeedRel(shapeLoc, shedrun.SelfRunID),
		fabriclayout.OriginRecordRel(),
	}
	friction := loomengine.LoomFrictionDirRel()
	pins := shedrun.StencilPinsRel(shapeLoc, shedrun.SelfRunID)
	tests := []struct {
		name         string
		withFriction bool
		// withPinsRecord writes the run's stencil pins record before the call.
		withPinsRecord bool
		want           []string
	}{
		{"NoFrictionDirectory", false, false, base},
		{"FrictionDirectoryHasContent", true, false, append(append([]string{}, base...), friction)},
		{"StencilPinsRecordOnDisk", false, true, append(append([]string{}, base...), pins)},
		{"FrictionDirectoryAndStencilPins", true, true, append(append([]string{}, base...), friction, pins)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "task-slug", AnchorRel: "."}
			if tt.withPinsRecord {
				if err := shedrun.WriteStencilPins(loc, shedrun.SelfRunID, shedrun.StencilPins{Stencils: map[string]string{"loom-one": "aaaa"}}); err != nil {
					t.Fatalf("WriteStencilPins() error: %v", err)
				}
			}
			if got := bootstrapCommitPaths(loc, tt.withFriction); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("bootstrapCommitPaths(loc, %v) = %v; want %v", tt.withFriction, got, tt.want)
			}
		})
	}
}

// TestRunUsageRecord asserts the identity record of a run.
// An entry's own profile wins; an entry naming none takes the recipe's default.
// A discussed entry starts from its stored record, and an absent entry records neither profile nor stored record.
func TestRunUsageRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name           string
		entry          boardengine.Task
		found          bool
		defaultProfile string
		want           shedrun.RunUsageRecord
	}{
		{"EntryWithItsOwnProfile", boardengine.Task{Profile: "fast"}, true, "careful", shedrun.RunUsageRecord{Recipe: "tapestry", Profile: "fast"}},
		{"EntryWithNoProfileTakesTheDefault", boardengine.Task{}, true, "careful", shedrun.RunUsageRecord{Recipe: "tapestry", Profile: "careful"}},
		{"DiscussedEntryStartsFromAStoredRecord", boardengine.Task{Discussed: true}, true, "", shedrun.RunUsageRecord{Recipe: "tapestry", StoredRecord: true}},
		{"AbsentEntryRecordsNoProfile", boardengine.Task{Profile: "fast", Discussed: true}, false, "careful", shedrun.RunUsageRecord{Recipe: "tapestry"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runUsageRecord("tapestry", tt.entry, tt.found, tt.defaultProfile); got != tt.want {
				t.Errorf("runUsageRecord(%+v, %v, %q) = %+v; want %+v", tt.entry, tt.found, tt.defaultProfile, got, tt.want)
			}
		})
	}
}
