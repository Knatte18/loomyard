// fixers_test.go tests ComputeFixers and ComputeSlugFixers over a fake records repository:
// the tags that enter the window, a run's tally per row from its kept fixer records, the total, and the findings,
// and the per-slug tally over tags and records branches.

package reportengine

import (
	"path"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fixerRecordsFile returns the tree-relative path of the records file of entry under the row visit directory visit.
func fixerRecordsFile(visit, entry string) string {
	return path.Join(filepath.ToSlash(shedrun.KeptGateFixerDirRel()), visit, entry, "records.json")
}

// TestComputeFixers covers the window's per-row tallies, total and findings, and the per-slug tally.
func TestComputeFixers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// world builds the row's world and returns the row's check.
		world func(w *world) func(t *testing.T)
	}{
		{"TagsInTheWindowTallyPerRowAndInTotal", windowFixers},
		{"NamedSlugsTallyOverTagsAndRecordsBranches", slugFixers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.world(newWorld(t))(t)
		})
	}
}

// windowFixers builds tagged runs with kept fixer records and checks ComputeFixers over them.
func windowFixers(w *world) func(t *testing.T) {
	darn := `[
		{"strandGuid":"a","spawnedAt":"2026-11-25T10:00:00Z","status":"done","endedAt":"2026-11-25T10:10:00Z","verdict":"passed"},
		{"strandGuid":"b","spawnedAt":"2026-11-25T11:00:00Z","status":"dead","deadReason":"timeout","endedAt":"2026-11-25T11:30:00Z","verdict":"handed-back"}
	]`
	darnLater := `[{"strandGuid":"c","spawnedAt":"2026-11-25T12:00:00Z","status":"dead","deadReason":"asking","endedAt":"2026-11-25T12:05:00Z","verdict":"terminal"}]`
	plan := `[
		{"strandGuid":"d","spawnedAt":"2026-11-25T09:00:00Z","status":"dead","deadReason":"interrupted","endedAt":"2026-11-25T09:02:00Z"},
		{"strandGuid":"e","spawnedAt":"2026-11-25T09:03:00Z","verdict":"pending"}
	]`
	w.tagWith("fixed", "sha-fixed", at(10), "", "", map[string]string{
		fixerRecordsFile("Darn-Write-3-0", "verify"): darn,
		fixerRecordsFile("Darn-Write-5-0", "verify"): darnLater,
		fixerRecordsFile("Plan-Write-2-0", "plan"):   plan,
	})
	w.tagWith("broken", "sha-broken", at(20), "", "", map[string]string{
		fixerRecordsFile("Darn-Write-1-0", "verify"): `{"strandGuid":`,
		fixerRecordsFile("loose", "verify"):          `[]`,
	})
	w.tagWith("quiet", "sha-quiet", at(30), "", "", nil)
	w.tagWith("early", "sha-early", at(-500), "", "", map[string]string{
		fixerRecordsFile("Darn-Write-1-0", "verify"): darnLater,
	})

	return func(t *testing.T) {
		since := at(0).Truncate(24 * time.Hour)
		got, err := ComputeFixers(w.sources(), FixerOptions{Since: since})
		if err != nil {
			t.Fatalf("ComputeFixers() error = %v", err)
		}

		fixedTag := fabriclayout.ArchiveTagPrefix + "fixed/sha-fixed"
		wantRuns := []FixerRun{
			{Tag: fixedTag, Slug: "fixed", Committed: at(10), Row: "Darn-Write", FixerTally: FixerTally{
				Episodes: 3, Dead: 2, Done: 1, Timeouts: 1, Passed: 1, HandedBack: 1, Terminal: 1, Seconds: 45 * 60, Timed: 3,
			}},
			{Tag: fixedTag, Slug: "fixed", Committed: at(10), Row: "Plan-Write", FixerTally: FixerTally{
				Episodes: 2, Dead: 1, Interrupted: 1, Running: 1, Pending: 1, Seconds: 2 * 60, Timed: 1,
			}},
		}
		if !reflect.DeepEqual(got.Runs, wantRuns) {
			t.Errorf("ComputeFixers().Runs = %+v; want %+v", got.Runs, wantRuns)
		}
		wantTotal := FixerTally{Episodes: 5, Done: 1, Dead: 3, Timeouts: 1, Interrupted: 1, Running: 1, Passed: 1, HandedBack: 1, Pending: 1, Terminal: 1, Seconds: 47 * 60, Timed: 4}
		if got.Total != wantTotal {
			t.Errorf("ComputeFixers().Total = %+v; want %+v", got.Total, wantTotal)
		}
		if got.Selection.Runs != 3 {
			t.Errorf("ComputeFixers().Selection.Runs = %d; want 3, the tags in the window", got.Selection.Runs)
		}
		brokenTag := fabriclayout.ArchiveTagPrefix + "broken/sha-broken"
		wantFindings := []Finding{
			{Tag: brokenTag, File: fixerRecordsFile("Darn-Write-1-0", "verify"), Error: "gatefixer: fixer records do not decode: unexpected end of JSON input"},
			{Tag: brokenTag, File: path.Join(filepath.ToSlash(shedrun.KeptGateFixerDirRel()), "loose"), Error: "the directory names no row visit: expected <row>-<history>-<repeats>"},
		}
		if !reflect.DeepEqual(got.Findings, wantFindings) {
			t.Errorf("ComputeFixers().Findings = %+v; want %+v", got.Findings, wantFindings)
		}
	}
}

// slugFixers builds a slug's tag and records branch and checks ComputeSlugFixers over them.
func slugFixers(w *world) func(t *testing.T) {
	// The landed run kept a and b; its later records branch keeps them again, b now handed back, beside c.
	landed := `[
		{"strandGuid":"a","spawnedAt":"2026-01-05T10:00:00Z","status":"done","endedAt":"2026-01-05T10:10:00Z","verdict":"passed"},
		{"strandGuid":"b","spawnedAt":"2026-01-05T11:00:00Z"}
	]`
	inFlight := `[
		{"strandGuid":"a","spawnedAt":"2026-01-05T10:00:00Z","status":"done","endedAt":"2026-01-05T10:10:00Z","verdict":"passed"},
		{"strandGuid":"b","spawnedAt":"2026-01-05T11:00:00Z","status":"dead","deadReason":"timeout","endedAt":"2026-01-05T11:30:00Z","verdict":"handed-back"},
		{"strandGuid":"c","spawnedAt":"2026-01-05T12:00:00Z","status":"done","endedAt":"2026-01-05T12:05:00Z","verdict":"passed"}
	]`
	// An episode spawned before the start time is dropped.
	early := `[{"strandGuid":"d","spawnedAt":"2026-01-01T09:00:00Z","status":"done","endedAt":"2026-01-01T09:05:00Z"}]`
	w.tagWith("kept", "sha-kept", at(13), "", "", map[string]string{
		fixerRecordsFile("Darn-Write-3-0", "verify"): landed,
		fixerRecordsFile("Plan-Write-1-0", "plan"):   early,
	})
	w.pairBranch("kept", "sha-kept-branch", at(14), "", "", map[string]string{
		fixerRecordsFile("Darn-Write-3-0", "verify"): inFlight,
		fixerRecordsFile("Darn-Write-4-0", "verify"): `{"strandGuid":`,
	})
	// A slug the caller does not name is not read.
	w.tagWith("other", "sha-other", at(13), "", "", map[string]string{
		fixerRecordsFile("Darn-Write-1-0", "verify"): landed,
	})

	return func(t *testing.T) {
		src := w.sources()
		got, findings, err := ComputeSlugFixers(src.Records, src.Tags, src.Branches, []string{"kept"}, at(0))
		if err != nil {
			t.Fatalf("ComputeSlugFixers() error = %v", err)
		}
		want := []SlugFixers{{Slug: "kept", Row: "Darn-Write", FixerTally: FixerTally{
			Episodes: 3, Done: 2, Dead: 1, Timeouts: 1, Passed: 2, HandedBack: 1, Seconds: 45 * 60, Timed: 3,
		}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("ComputeSlugFixers() = %+v; want %+v", got, want)
		}
		wantFindings := []Finding{
			{Tag: fabriclayout.RecordsBranchName("kept"), File: fixerRecordsFile("Darn-Write-4-0", "verify"), Error: "gatefixer: fixer records do not decode: unexpected end of JSON input"},
		}
		if !reflect.DeepEqual(findings, wantFindings) {
			t.Errorf("ComputeSlugFixers() findings = %+v; want %+v", findings, wantFindings)
		}
	}
}
