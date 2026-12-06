// hubslots_test.go pins which runs hold a hub slot.
// The precheck from a run's entry and state is a table over values.
// HubSlots runs over run files and a board in a temp directory, for the leave-outs that need a read and one counted run.
// A run left out is judged before its records are read, so no repository backs the prime.

package battencli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSlotPrecheckOf_JudgesFromTheEntryAndTheState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	taskWithStatus := func(kind, status string) boardengine.Task {
		return boardengine.Task{Slug: "subject", Kind: kind, Beam: kind == boardengine.KindProject, Status: &status}
	}
	draft := taskWithStatus(boardengine.KindTask, "draft")
	done := taskWithStatus(boardengine.KindTask, "done")
	tests := []struct {
		name    string
		entry   boardengine.Task
		onBoard bool
		state   shedengine.State
		want    slotPrecheck
	}{
		{"ARunningRunOnAnOpenEntryIsOpen", draft, true, shedengine.StateRunning, slotPrecheckOpen},
		{"ARunWhoseEntryIsDoneLeavesOut", done, true, shedengine.StateRunning, slotPrecheckLeavesOut},
		{"ARunWhoseEntryIsGoneLeavesOut", boardengine.Task{}, false, shedengine.StateRunning, slotPrecheckLeavesOut},
		{"APawlRunWithoutItsLandingHoldLeavesOut", taskWithStatus(boardengine.KindProject, "running · Beam-Await"),
			true, shedengine.StateRunning, slotPrecheckLeavesOut},
		{"ACancelledRunLeavesOut", draft, true, shedengine.StateCancelled, slotPrecheckLeavesOut},
		{"ADoneRunNeedsItsDriverLock", draft, true, shedengine.StateDone, slotPrecheckNeedsDriverLock},
		{"ADoneRunWhoseEntryIsDoneLeavesOut", done, true, shedengine.StateDone, slotPrecheckLeavesOut},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := slotPrecheckOf(tt.entry, tt.onBoard, tt.state); got != tt.want {
				t.Errorf("slotPrecheckOf(%+v, %v, %v) = %v; want %v", tt.entry, tt.onBoard, tt.state, got, tt.want)
			}
		})
	}
}

func TestHubSlots_CountsARunThatHoldsASlotAndLeavesOutOneThatHoldsNone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const ownedByRegisteredMachine = `"prime_owner":"other-machine","machines":{"0123456789abcdef0123456789abcdef":{"name":"other-machine"}},`
	const draft = `{"id":0,"slug":"subject","title":"S","kind":"task","status":"draft"}`
	const running = `{"state":"running","current_producer":"Run-Shed"}`
	tests := []struct {
		name string
		// dobby is the slug of the dobby that asks, "" for the prime's; the run's parent is the prime.
		dobby string
		// entries are the board's entries, members the board's owner keys.
		entries string
		members string
		status  string
		// otherRuns is the count of other runs holding a slot the hub reports.
		otherRuns int
	}{
		{name: "ARunThatHoldsASlotCounts", dobby: "a-beam", entries: draft, status: running, otherRuns: 1},
		{name: "TheAskingDobbysOwnRunIsLeftOut", dobby: "", entries: draft, status: running},
		{name: "ARunAnotherMachineOwnsIsLeftOut", dobby: "a-beam", members: ownedByRegisteredMachine, entries: draft, status: running},
		{name: "ADoneRunWithNoHeldDriverLockIsLeftOut", dobby: "a-beam", entries: draft,
			status: `{"state":"done","current_producer":"Land"}`},
		{name: "ACancelledRunWithItsPairKeptIsLeftOut", dobby: "a-beam", entries: draft,
			status: `{"state":"cancelled","current_producer":"Run-Shed","cancel":{"remove":false,"finish":{"ended_at":"2026-12-06T09:00:00Z","remove":false}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			writeBoardHub(t, prime, "", `{"version":1,`+tt.members+`"entries":[`+tt.entries+`]}`)
			for path, content := range map[string]string{
				configengine.ConfigFile(fabriclayout.BoltDir(prime.HubPath), "beam"): dobbyengine.ConfigTemplate(),
				shedrun.SeedFile(prime, "subject"):                                   `{"recipe":"batten","driver":"go"}`,
				shedrun.StatusFile(prime, "subject"):                                 tt.status,
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create %s: %v", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			parents := NewDobbyParents(prime)
			parents.known["subject"] = ""

			got, err := HubSlots(prime, dobbyengine.Geometry{BoardDir: fabriclayout.BoardDir(prime.HubPath), Slug: tt.dobby}, parents)

			if err != nil {
				t.Fatalf("HubSlots() error = %v; want nil", err)
			}
			if want := (dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: tt.otherRuns}); got != want {
				t.Errorf("HubSlots() = %+v; want %+v", got, want)
			}
		})
	}
}
