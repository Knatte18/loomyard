// tasksetting_integration_test.go drives TaskSettingChain over one real hub from hubforge:
// The cases cover the board's project chain of tasks under plain projects.
// They also cover beams on and off this machine, a project loop, a moved task and a slug the board lacks.

package hubgeom_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// chainPlace is what the test compares of one place of a chain.
type chainPlace struct {
	Name, Anchor, Board, Account string
	Entry, Absent                bool
	MergeTask                    bool
}

// placesOf returns the compared form of chain's places.
func placesOf(chain dobbyengine.TaskSettingChain) []chainPlace {
	var places []chainPlace
	for _, place := range chain.Places {
		places = append(places, chainPlace{Name: place.Name, Anchor: place.Anchor, Board: place.Board, Account: place.Account, Entry: place.Entry, Absent: place.Absent, MergeTask: place.MergeTask})
	}
	return places
}

// TestTaskSettingChain pins the places a per-task beam setting is looked up through, nearest first:
// up the board's project links to the root, then the prime.
// The prime reads the Bolt checkout's file in place of its worktree's.
// It also pins the walk through the worktree parents for a slug the board lacks,
// and that a beam not on this machine is passed over for beam.autonomy and stops beam.account naming the beam.
func TestTaskSettingChain(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location

	const (
		beam        = "ts-beam"
		plain       = "ts-plain"
		otherPlain  = "ts-other-plain"
		task        = "ts-task"
		unspawned   = "ts-unspawned"
		doneBeam    = "ts-done-beam"
		underDone   = "ts-under-done"
		cycleA      = "ts-cycle-a"
		cycleB      = "ts-cycle-b"
		inLoop      = "ts-in-loop"
		moved       = "ts-moved"
		offBoard    = "ts-off-board"
		danglingRef = "ts-dangling"
		mergeTask   = beam + "-merge-in"
	)
	hubforge.AddPairWith(t, h, beam, fabricengine.AddOptions{SkipPush: true})
	beamLocation, err := lymcwd.Resolve(fabricengine.WorktreePath(l, beam))
	if err != nil {
		t.Fatalf("lymcwd.Resolve(beam pair): %v", err)
	}
	// Each of these forks from the beam, so ParentOf names the beam whatever the board says.
	for _, slug := range []string{task, moved, offBoard} {
		if _, err := h.Topology.Add(beamLocation, slug, fabricengine.AddOptions{SkipPush: true}); err != nil {
			t.Fatalf("Add(%q) from the beam pair: %v", slug, err)
		}
	}
	entry := func(fields string) string { return `{` + fields + `,"title":"T","labels":["bug"]}` }
	board := `{"version":1,"entries":[` + strings.Join([]string{
		entry(`"id":0,"slug":"` + beam + `","kind":"project","beam":true`),
		entry(`"id":1,"slug":"` + plain + `","kind":"project","project":"` + beam + `","account":"2","run_settings":{"beam":{"autonomy":"halts"}}`),
		entry(`"id":2,"slug":"` + task + `","kind":"task","project":"` + plain + `"`),
		entry(`"id":3,"slug":"` + unspawned + `","kind":"task","project":"` + plain + `","account":"auto"`),
		entry(`"id":4,"slug":"` + doneBeam + `","kind":"project","beam":true,"status":"done"`),
		entry(`"id":5,"slug":"` + underDone + `","kind":"task","project":"` + doneBeam + `"`),
		entry(`"id":6,"slug":"` + cycleA + `","kind":"project","project":"` + cycleB + `"`),
		entry(`"id":7,"slug":"` + cycleB + `","kind":"project","project":"` + cycleA + `"`),
		entry(`"id":8,"slug":"` + inLoop + `","kind":"task","project":"` + cycleA + `"`),
		entry(`"id":9,"slug":"` + otherPlain + `","kind":"project"`),
		entry(`"id":10,"slug":"` + moved + `","kind":"task","project":"` + otherPlain + `"`),
		entry(`"id":11,"slug":"` + danglingRef + `","kind":"task","project":"ts-gone"`),
		entry(`"id":12,"slug":"` + mergeTask + `","kind":"task","project":"` + beam + `"`),
	}, ",") + `]}`
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}

	prime := chainPlace{Anchor: l.AnchorPath(), Board: h.BoardDir()}
	beamPlace := chainPlace{Name: beam, Anchor: fabricengine.WorktreePath(l, beam)}
	plainPlace := chainPlace{Name: plain, Account: "2", Entry: true}
	tests := []struct {
		name string
		slug string
		want []chainPlace
	}{
		{"TaskUnderAPlainProjectUnderABeamListsEachUpToThePrime", task, []chainPlace{
			{Name: task, Anchor: fabricengine.WorktreePath(l, task), Entry: true}, plainPlace, beamPlace, prime,
		}},
		{"TaskWithNoWorktreeIsItsEntryAlone", unspawned, []chainPlace{{Name: unspawned, Account: "auto", Entry: true}, plainPlace, beamPlace, prime}},
		{"DoneBeamNotOnThisMachineIsMarkedAbsent", underDone, []chainPlace{{Name: underDone, Entry: true}, {Name: doneBeam, Absent: true}, prime}},
		{"ProjectLoopEndsTheChainAtThePrime", inLoop, []chainPlace{{Name: inLoop, Entry: true}, {Name: cycleA, Entry: true}, {Name: cycleB, Entry: true}, prime}},
		{"MovedTaskReadsItsNewProjectsChain", moved, []chainPlace{{Name: moved, Anchor: fabricengine.WorktreePath(l, moved), Entry: true}, {Name: otherPlain, Entry: true}, prime}},
		{"ProjectLinkTheBoardLacksEndsTheChainAtThePrime", danglingRef, []chainPlace{{Name: danglingRef, Entry: true}, prime}},
		{"SlugTheBoardLacksWalksTheWorktreeParents", offBoard, []chainPlace{{Name: offBoard, Anchor: fabricengine.WorktreePath(l, offBoard), Entry: true}, beamPlace, prime}},
		{"MergeTaskOfABeamIsMarkedOnItsHead", mergeTask, []chainPlace{{Name: mergeTask, Entry: true, MergeTask: true}, beamPlace, prime}},
		{"EmptySlugIsThePrimeAlone", "", []chainPlace{prime}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := hubgeom.TaskSettingChain(l, tt.slug)
			if err != nil {
				t.Fatalf("TaskSettingChain(%q) error = %v; want nil", tt.slug, err)
			}
			if !reflect.DeepEqual(placesOf(got), tt.want) {
				t.Errorf("TaskSettingChain(%q) places = %+v; want %+v", tt.slug, placesOf(got), tt.want)
			}
		})
	}

	t.Run("MovedTaskKeepsItsRecordedParent", func(t *testing.T) {
		t.Parallel()
		if got, err := hubgeom.ParentOf(l, moved); err != nil || got != beam {
			t.Errorf("ParentOf(%q) = %q, %v; want %q", moved, got, err, beam)
		}
	})

	t.Run("BeamNotOnThisMachineIsPassedOverForAutonomyAndStopsTheAccount", func(t *testing.T) {
		t.Parallel()
		writeConfigFile(t, configengine.LocalFile(l.AnchorPath(), "beam"), "autonomy: full\n")
		chain, err := hubgeom.TaskSettingChain(l, underDone)
		if err != nil {
			t.Fatalf("TaskSettingChain(%q) error = %v; want nil", underDone, err)
		}
		if got, err := dobbyengine.LookupAutonomy(chain); err != nil || got != dobbyengine.AutonomyFull {
			t.Errorf("LookupAutonomy(%q) = %q, %v; want %q", underDone, got, err, dobbyengine.AutonomyFull)
		}
		_, _, err = dobbyengine.LookupAccount(chain)
		if beam, absent := dobbyengine.IsAccountBeamAbsent(err); !absent || beam != doneBeam {
			t.Errorf("LookupAccount(%q) error = %v; want the stop naming %q", underDone, err, doneBeam)
		}
	})
}

// writeConfigFile writes document at path, creating its directory.
func writeConfigFile(t *testing.T, path, document string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

// TestTaskSettingChain_Errors pins the failures the chain names the slug for:
// a present worktree whose recorded anchor is unusable, and a board that does not read.
func TestTaskSettingChain_Errors(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	const (
		badAnchor = "ts-bad-anchor"
		unread    = "ts-unread"
	)
	if err := os.MkdirAll(fabricengine.WorktreePath(l, badAnchor), 0o755); err != nil {
		t.Fatalf("MkdirAll(worktree of %q): %v", badAnchor, err)
	}
	recordsSibling := h.PairRecordsSibling(badAnchor)
	if err := os.MkdirAll(recordsSibling, 0o755); err != nil {
		t.Fatalf("MkdirAll(records of %q): %v", badAnchor, err)
	}
	if err := os.WriteFile(filepath.Join(recordsSibling, lymcwd.AnchorFileName), []byte("../escape\n"), 0o644); err != nil {
		t.Fatalf("write the anchor record of %q: %v", badAnchor, err)
	}

	t.Run("APresentWorktreeWithAnUnusableAnchorNamesTheSlug", func(t *testing.T) {
		_, err := hubgeom.TaskSettingChain(l, badAnchor)
		if err == nil || !strings.Contains(err.Error(), badAnchor) {
			t.Errorf("TaskSettingChain(%q) error = %v; want one naming the slug", badAnchor, err)
		}
	})
	t.Run("AnUnreadableBoardNamesTheSlug", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte("{not json"), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		_, err := hubgeom.TaskSettingChain(l, unread)
		if err == nil || !strings.Contains(err.Error(), unread) {
			t.Errorf("TaskSettingChain(%q) error = %v; want one naming the slug", unread, err)
		}
	})
}
