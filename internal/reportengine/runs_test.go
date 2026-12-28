// runs_test.go tests run selection and the reads each report makes over fake repositories.

package reportengine

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// wantRun is what a row expects of one full run: its tag and ISO week, and whether it holds the batten source.
// snapshots holds the history length of each batten snapshot, oldest first.
// An empty recipe expects loom.
type wantRun struct {
	tag       string
	week      string
	recipe    string
	batten    bool
	snapshots []int
}

// expectation is what a row expects of a report;
// a finding is compared by tag and file.
type expectation struct {
	runs     []wantRun
	partial  []string
	findings []Finding
}

// tagName returns the archive tag name made from slug and sha.
func tagName(slug, sha string) string {
	return fabriclayout.ArchiveTagPrefix + slug + "/" + sha
}

// Returns the report computation cases that say which tags become runs, partial runs and findings.
func selectionCases() []computeCase {
	create, runShed, land := battenrecipe.NameWorktreeCreate, battenrecipe.NameRunShed, battenrecipe.NameLand

	tests := []struct {
		name  string
		since time.Time
		setup func(w *world) expectation
	}{
		{
			name:  "no archive tags yield an empty report",
			setup: func(w *world) expectation { return expectation{} },
		},
		{
			name: "a tag with the prefix and no slug and sha segments is a finding and no run",
			setup: func(w *world) expectation {
				w.tags = append(w.tags, gitrepo.TagRef{Name: "archive/x", Commit: "unread", Committed: at(1)})
				return expectation{findings: []Finding{{Tag: "archive/x"}}}
			},
		},
		{
			name: "a slug with two tags yields two runs, each with the batten snapshots committed before its tag",
			setup: func(w *world) expectation {
				w.battenStatus("b1", 0, "reused", create)
				w.battenStatus("b2", 1, "reused", create, runShed)
				w.finishedRun("reused", "t1", 2)
				w.battenStatus("b3", 3, "reused", create)
				w.battenStatus("b4", 4, "reused", create, runShed, land)
				w.finishedRun("reused", "t2", 5)
				return expectation{runs: []wantRun{
					{tag: tagName("reused", "t1"), week: "2026-W02", batten: true, snapshots: []int{1, 2}},
					{tag: tagName("reused", "t2"), week: "2026-W02", batten: true, snapshots: []int{1, 3}},
				}}
			},
		},
		{
			name: "a batten record that opens with an empty history starts its run there, after an earlier run's record too",
			setup: func(w *world) expectation {
				opening := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: create}
				w.battenRecord("b0", 0, "reused", opening)
				w.battenStatus("b1", 1, "reused", create)
				w.battenStatus("b2", 2, "reused", create, runShed)
				w.finishedRun("reused", "t1", 3)
				w.battenRecord("b4", 4, "reused", opening)
				w.battenStatus("b5", 5, "reused", create, runShed, land)
				w.finishedRun("reused", "t2", 6)
				return expectation{runs: []wantRun{
					{tag: tagName("reused", "t1"), week: "2026-W02", batten: true, snapshots: []int{0, 1, 2}},
					{tag: tagName("reused", "t2"), week: "2026-W02", batten: true, snapshots: []int{0, 3}},
				}}
			},
		},
		{
			name: "a run batten never seeded reports the batten source absent and takes no snapshots of the earlier run",
			setup: func(w *world) expectation {
				w.battenStatus("b1", 0, "reused", create)
				w.battenStatus("b2", 1, "reused", create, runShed)
				w.finishedRun("reused", "t1", 2)
				w.finishedRun("reused", "t2", 5)
				return expectation{runs: []wantRun{
					{tag: tagName("reused", "t1"), week: "2026-W02", batten: true, snapshots: []int{1, 2}},
					{tag: tagName("reused", "t2"), week: "2026-W02"},
				}}
			},
		},
		{
			name: "a status a later commit deleted is read from the last commit that held it",
			setup: func(w *world) expectation {
				w.battenStatus("b1", 0, "gone", create)
				w.battenStatus("b2", 1, "gone", create, runShed)
				w.battenDeleted("b3", 2, "gone")
				w.finishedRun("gone", "t1", 3)
				return expectation{runs: []wantRun{{tag: tagName("gone", "t1"), week: "2026-W02", batten: true, snapshots: []int{1, 2}}}}
			},
		},
		{
			name: "a tapestry run that never finalized and a run of an unselected recipe are partial and in no run",
			setup: func(w *world) expectation {
				w.tag("parked", "t1", at(1), seedText("tapestry"), statusText(w.t, "Plan-Write", "Discussion-Write"))
				w.tag("battened", "t2", at(2), seedText("batten"), statusText(w.t, "Finalize"))
				return expectation{partial: []string{tagName("parked", "t1"), tagName("battened", "t2")}}
			},
		},
		{
			name: "a finalized darn run is a full run carrying its recipe, and an unfinalized one is partial",
			setup: func(w *world) expectation {
				w.tag("darned", "t1", at(1), seedText("darn"), statusText(w.t, "Darn-Write", "Finalize"))
				w.tag("darning", "t2", at(2), seedText("darn"), statusText(w.t, "Darn-Write"))
				return expectation{
					runs:    []wantRun{{tag: tagName("darned", "t1"), week: "2026-W02", recipe: "darn"}},
					partial: []string{tagName("darning", "t2")},
				}
			},
		},
		{
			name: "a finalized arras run is a full run carrying its recipe",
			setup: func(w *world) expectation {
				w.tag("arrased", "t1", at(1), seedText("arras"), statusText(w.t, "Record-Seed", "Finalize"))
				return expectation{runs: []wantRun{{tag: tagName("arrased", "t1"), week: "2026-W02", recipe: "arras"}}}
			},
		},
		{
			name: "a finalized hardener run is a full run carrying its recipe",
			setup: func(w *world) expectation {
				w.tag("hardened", "t1", at(1), seedText("hardener"), statusText(w.t, "Harden-Bouncer", "Finalize"))
				return expectation{runs: []wantRun{{tag: tagName("hardened", "t1"), week: "2026-W02", recipe: "hardener"}}}
			},
		},
		{
			name: "a seed or a status that does not decode is a finding and the tag is partial",
			setup: func(w *world) expectation {
				w.tag("broken", "t1", at(1), seedText("tapestry"), "{not json")
				w.tag("badseed", "t2", at(2), `{"recipe":"tapestry","driver":"rust"}`, "")
				return expectation{
					partial: []string{tagName("broken", "t1"), tagName("badseed", "t2")},
					findings: []Finding{
						{Tag: tagName("broken", "t1"), File: recordPaths(w.t, "broken").Status},
						{Tag: tagName("badseed", "t2"), File: recordPaths(w.t, "badseed").Seed},
					},
				}
			},
		},
		{
			name: "a seed and a status carrying unknown keys read and the run is full",
			setup: func(w *world) expectation {
				w.tag("newer", "t1", at(1),
					`{"recipe":"tapestry","driver":"go","added_later":1}`,
					`{"state":"done","added_later":true,"history":[{"producer":"Finalize","outcome":"done","output":"","at":"","added_later":2}]}`)
				return expectation{runs: []wantRun{{tag: tagName("newer", "t1"), week: "2026-W02"}}}
			},
		},
		{
			name:  "a tag committed before the since date is in neither runs nor partial runs",
			since: at(100),
			setup: func(w *world) expectation {
				w.finishedRun("early", "t1", 3)
				w.tag("early-partial", "t2", at(4), seedText("darn"), "")
				return expectation{}
			},
		},
		{
			name: "ISO weeks start on Monday in UTC",
			setup: func(w *world) expectation {
				sundayEnd := time.Date(2026, 1, 11, 23, 59, 59, 0, time.UTC)
				mondayStart := time.Date(2026, 1, 12, 0, 0, 0, 0, time.UTC)
				mondayEarlyEast := time.Date(2026, 1, 19, 0, 30, 0, 0, time.FixedZone("east", 2*60*60))
				for i, when := range []time.Time{sundayEnd, mondayStart, mondayEarlyEast} {
					slug := []string{"sunday", "monday", "east"}[i]
					w.tag(slug, "t"+slug, when, seedText("tapestry"), statusText(w.t, "Finalize"))
				}
				return expectation{runs: []wantRun{
					{tag: tagName("sunday", "tsunday"), week: "2026-W02"},
					{tag: tagName("monday", "tmonday"), week: "2026-W03"},
					{tag: tagName("east", "teast"), week: "2026-W03"},
				}}
			},
		},
	}
	var cases []computeCase
	for _, tt := range tests {
		cases = append(cases, computeCase{name: tt.name, opts: Options{Since: tt.since}, world: func(w *world) func(*testing.T, Report) {
			want := tt.setup(w)
			return func(t *testing.T, report Report) {
				if len(report.Runs) != len(want.runs) {
					t.Fatalf("runs = %+v; want %d", report.Runs, len(want.runs))
				}
				for i, wantRun := range want.runs {
					run := report.Runs[i]
					var snapshots []int
					for _, snapshot := range run.battenSnapshots {
						snapshots = append(snapshots, len(snapshot.History))
					}
					recipe := wantRun.recipe
					if recipe == "" {
						recipe = "tapestry"
					}
					if run.Tag != wantRun.tag || run.Week != wantRun.week || run.Recipe != recipe || run.Sources[SourceBatten] != wantRun.batten || !slices.Equal(snapshots, wantRun.snapshots) {
						t.Errorf("run %d = (%s, %s, %s, batten %v, snapshots %v); want (%s, %s, %s, batten %v, snapshots %v)",
							i, run.Tag, run.Week, run.Recipe, run.Sources[SourceBatten], snapshots, wantRun.tag, wantRun.week, recipe, wantRun.batten, wantRun.snapshots)
					}
				}

				var partial []string
				for _, p := range report.Partial {
					partial = append(partial, p.Tag)
					if p.Reason == "" {
						t.Errorf("partial run %s has no reason", p.Tag)
					}
				}
				if !slices.Equal(partial, want.partial) {
					t.Errorf("partial runs = %v; want %v", partial, want.partial)
				}

				if len(report.Findings) != len(want.findings) {
					t.Fatalf("findings = %+v; want %d", report.Findings, len(want.findings))
				}
				for i, wantFinding := range want.findings {
					if got := report.Findings[i]; got.Tag != wantFinding.Tag || got.File != wantFinding.File || got.Error == "" {
						t.Errorf("finding %d = %+v; want tag %q, file %q and an error", i, got, wantFinding.Tag, wantFinding.File)
					}
				}
			}
		}})
	}
	return cases
}

// readCase is one row of the reads a report makes.
// Its `world` fills the given world and returns the check that computes the report and reads the fakes' counters.
type readCase struct {
	name  string
	world func(w *world) func(t *testing.T)
}

func TestReportReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	timing := readCase{name: "the timing report times landed and in-flight runs over one walk of the records branch", world: func(w *world) func(*testing.T) {
		w.battenStatus("bl", 1, "landed", battenrecipe.NameWorktreeCreate)
		w.finishedRun("landed", "t1", 2)
		w.battenStatus("bf", 190, "flight", battenrecipe.NameWorktreeCreate)
		status := statusJSON(w.t, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: loomshed.NamePreflight})
		w.pairBranch("flight", "pf1", at(199), seedStartedAt(at(190)), status, nil)

		return func(t *testing.T) {
			got, err := ComputeTiming(w.sources(), TimingOptions{Since: at(0), By: BucketDay, Live: []string{"flight"}})
			if err != nil {
				t.Fatalf("ComputeTiming error = %v", err)
			}

			if len(got.Runs) != 2 {
				t.Fatalf("runs = %+v; want the landed and the in-flight run", got.Runs)
			}
			walks := 0
			for _, query := range w.repo.logQueries {
				if query.PathPrefix != "" {
					walks++
				}
			}
			if walks != 1 {
				t.Errorf("walks of the records branch = %d; want 1", walks)
			}
		}
	}}
	for _, tt := range append(append(battenReadCases(), boardReadCases()...), timing) {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.world(newWorld(t))(t)
		})
	}
}

// battenReadExpectation is what a row expects of the one run in the window.
// snapshots holds the history length of each batten snapshot, and reads the reads per commit of slug's status file.
// walks holds the lower time bound of each walk of the records branch for status files, in order.
// A zero time is a walk of the whole history.
type battenReadExpectation struct {
	slug      string
	snapshots []int
	reads     map[string]int
	walks     []time.Time
}

// Returns the cases that pin the bound of the batten source's read.
// A run's status file is read once at each commit of its span and at the commit before its seed.
// It is read nowhere else, however far back the walk of the records branch reaches for the seed.
// A walk stops at the run's earlier tag or, with none, a margin before its seed stamp;
// only a run with neither can walk the whole history.
func battenReadCases() []readCase {
	create, runShed, land := battenrecipe.NameWorktreeCreate, battenrecipe.NameRunShed, battenrecipe.NameLand

	tests := []struct {
		name  string
		setup func(w *world) battenReadExpectation
	}{
		{
			name: "a reused slug's run in the window reads its span and the status before its seed, and none of the earlier run's",
			setup: func(w *world) battenReadExpectation {
				w.battenStatus("b0", 0, "reused", create)
				w.battenStatus("b1", 1, "reused", create, runShed)
				w.battenStatus("b2", 2, "reused", create, runShed, land)
				w.finishedRun("reused", "t1", 3)
				w.recordsCommit("gap", 200, "")
				w.battenStatus("b300", 300, "reused", create)
				w.battenStatus("b301", 301, "reused", create, runShed)
				w.battenStatus("b302", 302, "reused", create, runShed, land)
				w.finishedRun("reused", "t2", 303)
				return battenReadExpectation{
					slug:      "reused",
					snapshots: []int{1, 2, 3},
					reads:     map[string]int{"b0": 0, "b1": 0, "b2": 0, "gap": 1, "b300": 1, "b301": 1, "b302": 1},
					walks:     []time.Time{at(82)},
				}
			},
		},
		{
			name: "a run whose seed lies before the walk's first lookback widens the walk by doubling it and reads its span once",
			setup: func(w *world) battenReadExpectation {
				w.battenStatus("l0", 0, "long", create)
				w.battenStatus("l270", 270, "long", create, runShed)
				w.finishedRun("long", "t1", 300)
				return battenReadExpectation{
					slug:      "long",
					snapshots: []int{1, 2},
					reads:     map[string]int{"l0": 1, "l270": 1},
					walks:     []time.Time{at(82), at(-86)},
				}
			},
		},
		{
			name: "a run with no earlier tag and no batten status stops widening a week before its seed stamp",
			setup: func(w *world) battenReadExpectation {
				w.tag("bare", "t1", at(300), seedStartedAt(at(240)), statusText(w.t, "Plan-Write", "Finalize"))
				return battenReadExpectation{reads: map[string]int{}, walks: []time.Time{at(82), at(72)}}
			},
		},
		{
			name: "a reused slug's run with no status after its earlier tag widens the walk only back to that tag",
			setup: func(w *world) battenReadExpectation {
				w.battenStatus("b0", 0, "reused", create)
				w.finishedRun("reused", "t1", 3)
				w.finishedRun("reused", "t2", 300)
				return battenReadExpectation{slug: "reused", reads: map[string]int{"b0": 0}, walks: []time.Time{at(82), at(3)}}
			},
		},
	}
	var cases []readCase
	for _, tt := range tests {
		cases = append(cases, readCase{name: tt.name, world: func(w *world) func(*testing.T) {
			want := tt.setup(w)
			return func(t *testing.T) {
				report, err := Compute(w.sources(), Options{Since: at(250)})
				if err != nil {
					t.Fatalf("Compute error = %v", err)
				}

				if len(report.Runs) != 1 {
					t.Fatalf("runs = %+v; want the one run in the window", report.Runs)
				}
				var snapshots []int
				for _, snapshot := range report.Runs[0].battenSnapshots {
					snapshots = append(snapshots, len(snapshot.History))
				}
				if !slices.Equal(snapshots, want.snapshots) {
					t.Errorf("snapshots = %v; want %v", snapshots, want.snapshots)
				}
				for sha, wantReads := range want.reads {
					if got := w.repo.pathReads[sha+":"+recordPaths(t, want.slug).Status]; got != wantReads {
						t.Errorf("status reads at %s = %d; want %d", sha, got, wantReads)
					}
				}

				var walks []time.Time
				for _, query := range w.repo.logQueries {
					if query.PathPrefix == "" {
						continue
					}
					if !query.FirstParent {
						t.Errorf("records walk %+v; want a first-parent walk, which stops at the first commit before its floor", query)
					}
					walks = append(walks, query.Since)
				}
				if !slices.EqualFunc(walks, want.walks, time.Time.Equal) {
					t.Errorf("records walks from %v; want from %v", walks, want.walks)
				}
			}
		}})
	}
	return cases
}
