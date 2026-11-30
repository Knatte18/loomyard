// hubslots_integration_test.go pins HubSlots: the hub's cap from the prime's stack and the other dobbies' runs it counts.

package battencli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHubSlots(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const ownedByRegisteredMachine = `"prime_owner":"other-machine","machines":{"0123456789abcdef0123456789abcdef":{"name":"other-machine"}},`
	tests := []struct {
		name string
		// dobby is the slug of the dobby that asks, "" for the prime's; the run's parent is the prime.
		dobby string
		// entries are the board's entries, members the board's owner keys.
		entries string
		members string
		// primeLayer, when set, is the prime's own beam.yaml.
		primeLayer string
		// done puts the run in state done, and driverHeld holds its driver lock.
		done, driverHeld bool
		want             dobbyengine.HubSlots
	}{
		{name: "AnotherDobbysRunCounts", dobby: "a-beam",
			entries: `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
		{name: "TheAskingDobbysOwnRunIsLeftOut", dobby: "",
			entries: `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "ARunWhoseEntryIsDoneIsLeftOut", dobby: "a-beam",
			entries: `{"id":0,"slug":"subject","title":"S","kind":"task","status":"done"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "ARunWhoseEntryIsGoneIsLeftOut", dobby: "a-beam",
			want: dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "ARunAnotherMachineOwnsIsLeftOut", dobby: "a-beam", members: ownedByRegisteredMachine,
			entries: `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "ThePrimesOwnLayerSetsTheCap", dobby: "a-beam", primeLayer: "hub_max_runs: 5\n",
			entries: `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 5, OtherRuns: 1}},
		{name: "APawlRunWithoutItsLandingHoldIsLeftOut", dobby: "a-beam",
			entries: `{"id":0,"slug":"subject","title":"S","kind":"project","beam":true,"status":"running · Beam-Await"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "ADoneRunWithNoHeldDriverLockIsLeftOut", dobby: "a-beam", done: true,
			entries: `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "ADoneRunHoldingItsDriverLockCounts", dobby: "a-beam", done: true, driverHeld: true,
			entries: `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`,
			want:    dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			hubforge.AddPair(t, h, "subject")
			files := map[string]string{
				shedrun.SeedFile(h.Location, "subject"):   `{"recipe":"batten","driver":"go"}`,
				shedrun.StatusFile(h.Location, "subject"): `{"state":"running","current_producer":"Run-Shed"}`,
			}
			if tt.done {
				files[shedrun.StatusFile(h.Location, "subject")] = `{"state":"done","current_producer":"Land"}`
			}
			if tt.primeLayer != "" {
				files[configengine.ConfigFile(h.Location.AnchorPath(), "beam")] = tt.primeLayer
			}
			for path, content := range files {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create %s: %v", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			writeHubBoard(t, h, `{"version":1,`+tt.members+`"entries":[`+tt.entries+`]}`)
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

			got, err := HubSlots(h.Location, dobbyengine.Geometry{BoardDir: h.BoardDir(), Slug: tt.dobby}, NewDobbyParents(h.Location))

			if err != nil {
				t.Fatalf("HubSlots() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("HubSlots() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
