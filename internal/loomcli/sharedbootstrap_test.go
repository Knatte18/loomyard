// sharedbootstrap_test.go covers the bootstrap helpers in sharedbootstrap.go without a real hub or reed session:
// the seed a run records, the refusal of a first start that holds no stored record, and a run's identity record.

package loomcli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoomSeedFor asserts that the seed a run records carries the given recipe and driver and a single parent param.
func TestLoomSeedFor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := loomSeedFor(shedrun.RecipeTapestry, "main", shedrun.DriverGo)

	want := shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo, Params: map[string]string{"parent": "main"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loomSeedFor() = %+v; want %+v", got, want)
	}
}

// TestNoStoredRecordStartRefusal pins the first start's refusal of an entry with no stored record, filled in.
// Both of its ways forward must run as typed: the batten pair's cancel and re-run, and any other pair's re-seed.
func TestNoStoredRecordStartRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := noStoredRecordStartRefusal("t1", "/hub/t1/_lym/shed/self/seed.json", "go", "main").Error()

	want := `loom: t1 runs the arras recipe, which builds from a stored decision record, and it holds none; ` +
		`way forward: run the task as motif, which discusses it first. ` +
		`For a pair batten made, from the hub's prime worktree: "lym batten cancel t1 --remove", ` +
		`"lym board upsert '{"slug":"t1","recipe":"motif"}'" ` +
		`(a bug or enhancement entry also needs "motif_reason":"<reason>" in that payload), ` +
		`"lym board set-status '{"slug":"t1","status":null}'", ` +
		`then "lym batten run t1". ` +
		`For any other pair, from its task worktree: "rm '/hub/t1/_lym/shed/self/seed.json'", ` +
		`"lym shed seed self --recipe motif --driver go --param parent=main", then "lym loom start"`
	if got != want {
		t.Errorf("noStoredRecordStartRefusal() = %q; want %q", got, want)
	}
}

// TestRunUsageRecord asserts the identity record of a run.
// A found entry records the profile its run takes.
// A discussed entry starts from its stored record, and an absent entry records neither profile nor stored record.
func TestRunUsageRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		entry   boardengine.Task
		found   bool
		profile string
		want    shedrun.RunUsageRecord
	}{
		{"EntryRecordsTheProfileItsRunTakes", boardengine.Task{}, true, "careful", shedrun.RunUsageRecord{Recipe: "tapestry", Profile: "careful"}},
		{"DiscussedEntryStartsFromAStoredRecord", boardengine.Task{Discussed: true}, true, "light", shedrun.RunUsageRecord{Recipe: "tapestry", Profile: "light", StoredRecord: true}},
		{"AbsentEntryRecordsNoProfile", boardengine.Task{Profile: "fast", Discussed: true}, false, "fast", shedrun.RunUsageRecord{Recipe: "tapestry"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runUsageRecord("tapestry", tt.entry, tt.found, tt.profile); got != tt.want {
				t.Errorf("runUsageRecord(%+v, %v, %q) = %+v; want %+v", tt.entry, tt.found, tt.profile, got, tt.want)
			}
		})
	}
}
