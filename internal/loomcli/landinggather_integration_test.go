// landinggather_integration_test.go drives the reader of the in-flight runs over a real hub:
// its board, its pairs' origin records and their run status files.

package loomcli

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestGatherRuns pins what the reader makes of each run the board holds.
// A run's slug, parent branch, rows, current row, running state and history come from its pair's records.
// Its last review row comes from its recipe.
// A run with no worktree, origin record or status file on this machine is left out.
func TestGatherRuns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	const running = hubforge.TemplatePairSlug
	prime, err := lymcwd.ResolveWorktree(hub.PrimeWorktree())
	if err != nil {
		t.Fatalf("ResolveWorktree(prime) error = %v; want nil", err)
	}
	history := []shedengine.HistoryEntry{
		{Producer: "Preflight", Outcome: shedengine.Done, StartedAt: "2026-11-30T12:00:00Z", At: "2026-11-30T12:01:00Z"},
		{Producer: "Darn", Outcome: shedengine.Done, StartedAt: "2026-11-30T12:01:00Z", At: "2026-11-30T12:09:00Z"},
	}
	pairs := map[string]*lymcwd.Location{}
	for _, slug := range []string{running, "paused", "nostatus", "noorigin"} {
		if slug != running {
			hubforge.AddPair(t, hub, slug)
		}
		pair, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree(%s) error = %v; want nil", slug, err)
		}
		pairs[slug] = pair
		if err := fabricengine.WriteOrigin(fabricengine.NewMutations(""), prime, slug, fabriclayout.Origin{ParentBranch: "release"}); err != nil {
			t.Fatalf("WriteOrigin(%s) = %v; want nil", slug, err)
		}
		if slug == "nostatus" {
			continue
		}
		status := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Describe", History: history}
		if slug == "paused" {
			status.State = shedengine.StatePaused
		}
		content, err := json.Marshal(status)
		if err != nil {
			t.Fatalf("Marshal(status) error = %v; want nil", err)
		}
		writeStatusFile(t, pair, string(content))
	}
	if err := os.Remove(fabricengine.OriginRecordPathFor(prime, "noorigin")); err != nil {
		t.Fatalf("remove the origin record: %v", err)
	}
	var entries []string
	for i, slug := range []string{running, "paused", "nostatus", "noorigin", "noworktree"} {
		entries = append(entries, fmt.Sprintf(`{"id":%d,"slug":%q,"kind":"task","labels":["bug"],"recipe":%q,"status":"running · Describe"}`, i+1, slug, shedrun.RecipeDarn))
	}
	boardkit.WriteBoard(t, hub.BoardDir(), entries...)
	rows, err := loomrecipe.RowNames(shedrun.RecipeDarn)
	if err != nil {
		t.Fatalf("RowNames(darn) error = %v; want nil", err)
	}

	got, err := gatherRuns(prime)()

	if err != nil {
		t.Fatalf("gatherRuns() error = %v; want nil", err)
	}
	run := func(slug string, isRunning bool) landingshed.GatherRun {
		return landingshed.GatherRun{Slug: slug, ParentBranch: "release", Rows: rows, Current: "Describe", LastReviewRow: "Code-Burler-Fix", Running: isRunning, History: history}
	}
	if want := []landingshed.GatherRun{run(running, true), run("paused", false)}; !reflect.DeepEqual(got, want) {
		t.Errorf("gatherRuns() = %+v; want %+v", got, want)
	}
	// A run left out for a missing record is no failed read, which the reader would warn about.
	for _, slug := range []string{"nostatus", "noorigin", "noworktree"} {
		if _, found, err := readGatherRun(prime, boardengine.Task{Slug: slug, Recipe: shedrun.RecipeDarn}); found || err != nil {
			t.Errorf("readGatherRun(%s) found = %t, error = %v; want not found and no error", slug, found, err)
		}
	}
}
