// readsfamily_gather_test.go holds the in-flight runs step of the reads family's pair hub test.
// It drives the landing deps' runs reader over the hub's board, its pairs' origin records and their status files.

package loomcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
)

// readsGatherRunsStep pins what the landing deps' runs reader makes of each run the board of h holds.
// A run's slug, parent branch, rows, current row, running state and history come from its pair's records.
// Its last review row comes from its recipe.
// A run with no worktree, origin record or status file on this machine is left out.
// The pair no-origin stands for the run with no origin record.
// The pair peer stands for the run with no status file, and after it gets a paused status file for a paused run.
// An action of the board holds the landing of peer alone.
// It replaces the hub's board entries.
func readsGatherRunsStep(t *testing.T, hub *hubforge.Hub) {
	const (
		running  = hubforge.TemplatePairSlug
		noOrigin = "no-origin"
		peer     = "peer"
	)
	prime, err := lymcwd.ResolveWorktree(hub.PrimeWorktree())
	if err != nil {
		t.Fatalf("ResolveWorktree(prime) error = %v; want nil", err)
	}
	origin, found, err := fabricengine.ReadOriginFor(hub.Location, running)
	if err != nil || !found || origin.ParentBranch == "" {
		t.Fatalf("ReadOriginFor(%s) = %+v, %v, %v; want the pair's origin record naming a parent branch", running, origin, found, err)
	}
	history := []shedengine.HistoryEntry{
		{Producer: "Preflight", Outcome: shedengine.Done, StartedAt: "2026-11-30T12:00:00Z", At: "2026-11-30T12:01:00Z"},
		{Producer: "Darn", Outcome: shedengine.Done, StartedAt: "2026-11-30T12:01:00Z", At: "2026-11-30T12:09:00Z"},
	}
	writeStatus := func(slug string, state shedengine.State) {
		t.Helper()
		pair, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree(%s) error = %v; want nil", slug, err)
		}
		content, err := json.Marshal(shedengine.Status{State: state, CurrentProducer: "Describe", History: history})
		if err != nil {
			t.Fatalf("Marshal(status) error = %v; want nil", err)
		}
		writeStatusFixture(t, shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), string(content))
	}
	writeStatus(running, shedengine.StateRunning)
	writeStatus(noOrigin, shedengine.StateRunning)
	// The no-origin pair carries a status file too, so only its missing origin record leaves it out.
	// An earlier step of the hub may have removed that record already.
	if err := os.Remove(fabricengine.OriginRecordPathFor(prime, noOrigin)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("remove the origin record: %v", err)
	}
	var entries []string
	for i, slug := range []string{running, peer, noOrigin, "noworktree"} {
		entries = append(entries, fmt.Sprintf(`{"id":%d,"slug":%q,"kind":"task","labels":["bug"],"recipe":%q,"status":"running · Describe"}`, i+1, slug, shedrun.RecipeDarn))
	}
	entries = append(entries, fmt.Sprintf(`{"id":5,"slug":"deploy","kind":"action","script":"deploy","holds":[%q],"status":"draft"}`, peer))
	boardkit.WriteBoard(t, hub.BoardDir(), entries...)
	rows, err := loomrecipe.RowNames(shedrun.RecipeDarn)
	if err != nil {
		t.Fatalf("RowNames(darn) error = %v; want nil", err)
	}

	deps := seamDeps(prime, shedrun.RecipeTapestry, "main", "main")
	run := func(slug string, isRunning bool) landingshed.GatherRun {
		return landingshed.GatherRun{Slug: slug, ParentBranch: origin.ParentBranch, Rows: rows, Current: "Describe", LastReviewRow: "Code-Burler-Fix", Running: isRunning, Held: slug == peer, History: history}
	}

	got, err := deps.Gather.Runs()

	if err != nil {
		t.Fatalf("Gather.Runs() error = %v; want nil", err)
	}
	if want := []landingshed.GatherRun{run(running, true)}; !reflect.DeepEqual(got, want) {
		t.Errorf("Gather.Runs() before the peer has a status file = %+v; want %+v", got, want)
	}

	writeStatus(peer, shedengine.StatePaused)

	got, err = deps.Gather.Runs()

	if err != nil {
		t.Fatalf("Gather.Runs() error = %v; want nil", err)
	}
	if want := []landingshed.GatherRun{run(running, true), run(peer, false)}; !reflect.DeepEqual(got, want) {
		t.Errorf("Gather.Runs() with the peer paused = %+v; want %+v", got, want)
	}
}
