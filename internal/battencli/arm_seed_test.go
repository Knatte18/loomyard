// arm_seed_test.go covers arm's gated auto-seed, its refusals of a seeded run and the loop's registration.
// The tests drive each one against a hand-built location, with no git repository behind it.
// The seed I/O is plain filesystem access, so the file stays Tier-1.

package battencli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// listRunRecords returns the process records of slug's run under loc's hub.
func listRunRecords(t *testing.T, loc *lymcwd.Location, slug string) []runproc.Record {
	t.Helper()
	records, err := runproc.List(fabriclayout.RunProcDir(loc.HubPath), slug)
	if err != nil {
		t.Fatalf("runproc.List(%q) = %v; want nil", slug, err)
	}
	return records
}

func TestBattenLoopSpec_OnStartRegistersTheLoop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "code", AnchorRel: "."}

	battenLoopSpec(loc, "some-slug").OnStart()

	records := listRunRecords(t, loc, "some-slug")
	if len(records) != 1 || records[0].Role != runproc.RoleLoop || records[0].PID != os.Getpid() {
		t.Errorf("records = %+v; want one loop record of the test's pid", records)
	}
}

func TestArmSeed_NoSeedGivesTheListingRefusal_SeedPresentWithNoStatusGivesFoundFalse(t *testing.T) {
	tiergate.Require(t, 0)
	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "code", AnchorRel: "."}
	c := &battenCLI{}

	// Read-only verbs must create no state, a rule that is easy to lose in a refactor of arm.
	for _, verb := range []string{"status", "pause"} {
		err := c.armSeed(loc, "unseeded-slug", verb)
		if err == nil {
			t.Fatalf("armSeed(%q) over an unseeded run-id = nil; want the listing refusal", verb)
		}
		if !strings.Contains(err.Error(), `lym batten run <slug>`) {
			t.Errorf("armSeed(%q) error = %q; want it to name \"lym batten run <slug>\" as the remedy", verb, err.Error())
		}
		if _, found, readErr := shedrun.ReadSeed(loc, "unseeded-slug"); readErr != nil || found {
			t.Errorf("ReadSeed after a %q refusal = (found=%v, err=%v); want (false, nil) -- nothing written", verb, found, readErr)
		}
		if entries, listErr := shedrun.List(loc); listErr != nil || len(entries) != 0 {
			t.Errorf("List after a %q refusal = (%v, %v); want (empty, nil) -- no run directory was created", verb, entries, listErr)
		}
	}

	// A seeded run-id with no status.json yet is a different, later question from an unseeded one.
	// battenPreRun answers it by seeding the status, which armSeed never does.
	// The seed stands in for the one a prior "lym batten run" would leave.
	if err := shedrun.WriteSeed(loc, "seeded-slug", shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("shedrun.WriteSeed = %v; want nil", err)
	}
	if err := c.armSeed(loc, "seeded-slug", "status"); err != nil {
		t.Fatalf("armSeed(\"status\") over a seeded run-id = %v; want nil -- the seed exists, so armSeed itself takes no action", err)
	}
	if _, err := os.Stat(shedrun.StatusFile(loc, "seeded-slug")); !os.IsNotExist(err) {
		t.Fatalf("status.json exists at %q after armSeed alone; want it absent -- that is battenPreRun's own seed-when-absent job, not armSeed's", filepath.Dir(shedrun.StatusFile(loc, "seeded-slug")))
	}
}

func TestRefuseAdoptedSeed(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		seed       shedrun.Seed
		wantSubstr string
	}{
		{
			name: "a_batten_seed_is_left_alone",
			seed: shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo},
		},
		{
			name: "a_batten_seed_of_an_older_lym_recording_a_child_driver_is_left_alone",
			seed: shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo, Params: map[string]string{"child_driver": "llm"}},
		},
		{
			name:       "a_loom_seed_is_refused_naming_the_verb_that_would_honour_it",
			seed:       shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo},
			wantSubstr: `already seeded with recipe "tapestry"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := refuseAdoptedSeed(tt.seed, "some-slug")
			if tt.wantSubstr == "" {
				if err != nil {
					t.Fatalf("refuseAdoptedSeed(...) = %v; want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("refuseAdoptedSeed(...) = nil; want a refusal containing %q", tt.wantSubstr)
			}
			if !strings.Contains(err.Error(), tt.wantSubstr) {
				t.Errorf("refuseAdoptedSeed(...) = %q; want it to contain %q", err.Error(), tt.wantSubstr)
			}
		})
	}
}
