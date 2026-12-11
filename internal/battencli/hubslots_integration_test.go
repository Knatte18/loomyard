// hubslots_integration_test.go pins HubSlots over a hub with the run's pair:
// the hub's cap from the prime's stack, the other dobbies' runs it counts, and the parked runs it leaves out.

package battencli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHubSlots(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const draft = `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`
	// Every row's run is driven by the prime's dobby and read by the dobby of the beam a-beam.
	tests := []struct {
		name string
		// entries are the board's entries.
		entries string
		// primeLayer, when set, is the prime's own beam.yaml, the Bolt checkout's file.
		primeLayer string
		// done puts the run in state done, and driverHeld holds its driver lock.
		done, driverHeld bool
		// parked commits a park mark in the run's pair, and childDriverHeld holds the pair's driver lock.
		parked, childDriverHeld bool
		want                    dobbyengine.HubSlots
	}{
		{name: "AParkedRunWithADependencyPendingIsLeftOut", parked: true, childDriverHeld: true,
			entries: `{"id":0,"slug":"dep","title":"D","kind":"task","status":"draft"},` +
				`{"id":1,"slug":"subject","title":"S","kind":"task","status":"draft","depends_on":["dep"]}`,
			want: dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "AParkedRunNothingResumesIsLeftOut", parked: true, entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "AParkedRunWhoseChildDriverLockIsHeldCounts", parked: true, childDriverHeld: true, entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
		{name: "AnotherDobbysRunCounts", entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
		{name: "TheBoltFileSetsTheCap", primeLayer: "hub_max_runs: 5\n", entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 5, OtherRuns: 1}},
		{name: "ADoneRunHoldingItsDriverLockCounts", done: true, driverHeld: true, entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := copyRegistered(t, &subjectHub)
			files := map[string]string{
				shedrun.SeedFile(h.Location, "subject"):   `{"recipe":"batten","driver":"go"}`,
				shedrun.StatusFile(h.Location, "subject"): `{"state":"running","current_producer":"Run-Shed"}`,
			}
			if tt.done {
				files[shedrun.StatusFile(h.Location, "subject")] = `{"state":"done","current_producer":"Land"}`
			}
			if tt.primeLayer != "" {
				files[configengine.ConfigFile(h.BoardDir(), "beam")] = tt.primeLayer
			}
			for path, content := range files {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create %s: %v", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			writeHubBoard(t, h, `{"version":1,"entries":[`+tt.entries+`]}`)
			pair, err := lymcwd.NamedWorktree(h.Path, "subject")
			if err != nil {
				t.Fatalf("resolve the pair: %v", err)
			}
			if tt.parked {
				// A park mark is read only for a pair whose child run is running.
				childStatus := shedrun.StatusFile(pair, shedrun.SelfRunID)
				if err := os.MkdirAll(filepath.Dir(childStatus), 0o755); err != nil {
					t.Fatalf("create %s: %v", filepath.Dir(childStatus), err)
				}
				if err := os.WriteFile(childStatus, []byte(`{"state":"running","current_producer":"Dependency-Await"}`), 0o644); err != nil {
					t.Fatalf("write %s: %v", childStatus, err)
				}
				err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(pair), loomengine.PlanAheadRecordLockPath(pair),
					func(record loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
						record.Parked = loomshed.NameAheadAwait
						return record, nil
					})
				if err != nil {
					t.Fatalf("write the park mark: %v", err)
				}
				rel := loomengine.PlanAheadRecordRel()
				if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), pair, []string{rel}, "test: park the run", fabricengine.EnvSyncOptions()); err != nil {
					t.Fatalf("commit the park mark: %v", err)
				}
			}
			if tt.childDriverHeld {
				holdLock(t, shedrun.DriverLock(pair, shedrun.SelfRunID))
			}
			if tt.driverHeld {
				path := shedrun.DriverLock(h.Location, "subject")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create the directory of %s: %v", path, err)
				}
				held, err := lock.AcquireWriteLock(path)
				if err != nil {
					t.Fatalf("hold %s: %v", path, err)
				}
				t.Cleanup(func() {
					if err := held.Release(); err != nil {
						t.Errorf("release %s: %v", path, err)
					}
				})
			}

			got, err := HubSlots(h.Location, dobbyengine.Geometry{BoardDir: h.BoardDir(), Slug: "a-beam"}, NewDobbyParents(h.Location))

			if err != nil {
				t.Fatalf("HubSlots() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("HubSlots() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
