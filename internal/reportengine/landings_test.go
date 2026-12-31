// landings_test.go tests the landing joins, kinds and fresh-code rule over fake parent, records and board repositories.

package reportengine

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// wantLanding is what a row expects of one landing.
type wantLanding struct {
	commit, kind, slug, tag, join, fresh string
	hand, elsewhere                      bool
	incomplete                           *bool
}

// landingExpectation is what a row expects of a report's landings.
// runLandings maps a run's tag to the commit its Landing names, empty for none;
// landingSteps maps it to its landing LLM step.
type landingExpectation struct {
	landings     []wantLanding
	runLandings  map[string]string
	landingSteps map[string]int
	findings     []string
	blames       []blameCall
}

// boolPtr returns a pointer to a bool that holds b.
func boolPtr(b bool) *bool { return &b }

var (
	finalizeDone  = []shedengine.HistoryEntry{{Producer: loomshed.NameFinalize, Outcome: shedengine.Done}}
	finalizeStuck = []shedengine.HistoryEntry{{Producer: loomshed.NameFinalize, Outcome: shedengine.Stuck}}
)

// landingCases returns the rows that pin the landing joins, kinds and fresh-code rule.
func landingCases() []computeCase {
	opts := Options{Since: at(-500), FreshDays: 3}

	tests := []struct {
		name  string
		setup func(w *world) landingExpectation
	}{
		{
			name: "a fix whose modified lines came from a landing two days earlier is fresh",
			setup: func(w *world) landingExpectation {
				w.parentCommit("L0", 0, "earlier")
				w.parentCommit("F", 48, "fix")
				w.code.preImages["F"] = map[string][]int{"a.go": {1, 2, 3, 4}}
				w.code.blames["L0 a.go"] = map[int]string{1: "L0", 2: "L0", 3: "L0", 4: "L0"}
				return landingExpectation{
					landings: []wantLanding{{commit: "L0", kind: "unmapped", fresh: "no-pre-image"}, {commit: "F", kind: "unmapped", fresh: "fresh"}},
					blames:   []blameCall{{rev: "L0", path: "a.go", lines: []int{1, 2, 3, 4}}},
				}
			},
		},
		{
			name: "a fix whose lines came from a landing ten days earlier is aged",
			setup: func(w *world) landingExpectation {
				w.parentCommit("L0", 0, "earlier")
				w.parentCommit("F", 240, "fix")
				w.code.preImages["F"] = map[string][]int{"a.go": {1, 2}}
				w.code.blames["L0 a.go"] = map[int]string{1: "L0", 2: "L0"}
				return landingExpectation{
					landings: []wantLanding{{commit: "L0", kind: "unmapped", fresh: "no-pre-image"}, {commit: "F", kind: "unmapped", fresh: "aged"}},
					blames:   []blameCall{{rev: "L0", path: "a.go", lines: []int{1, 2}}},
				}
			},
		},
		{
			name: "a fix with exactly half its lines from a recent landing is aged",
			setup: func(w *world) landingExpectation {
				w.parentCommit("L0", 0, "old")
				w.parentCommit("L1", 230, "recent")
				w.parentCommit("F", 240, "fix")
				w.code.preImages["F"] = map[string][]int{"a.go": {1, 2, 3, 4}}
				w.code.blames["L1 a.go"] = map[int]string{1: "L1", 2: "L1", 3: "L0", 4: "L0"}
				return landingExpectation{
					landings: []wantLanding{
						{commit: "L0", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "L1", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "F", kind: "unmapped", fresh: "aged"},
					},
					blames: []blameCall{{rev: "L1", path: "a.go", lines: []int{1, 2, 3, 4}}},
				}
			},
		},
		{
			name: "a fix that only adds lines, and one touching only a test file, a docs file and a markdown file, have no pre-image",
			setup: func(w *world) landingExpectation {
				w.parentCommit("F1", 10, "adds")
				w.parentCommit("F2", 20, "tests and docs")
				w.code.preImages["F2"] = map[string][]int{"a_test.go": {1}, "docs/x.go": {1}, "README.md": {2}}
				return landingExpectation{landings: []wantLanding{
					{commit: "F1", kind: "unmapped", fresh: "no-pre-image"},
					{commit: "F2", kind: "unmapped", fresh: "no-pre-image"},
				}}
			},
		},
		{
			name: "a full run whose loom history holds Finalize without a done outcome is a hand landing with one landing LLM step",
			setup: func(w *world) landingExpectation {
				w.parentCommit("T1", 50, "land")
				w.boardCommit("bd", 1, boardTask("hand", "", "chore"))
				w.exactRun("hand", "th", 100, "T1", finalizeStuck)
				return landingExpectation{
					landings:     []wantLanding{{commit: "T1", kind: "other", slug: "hand", tag: tagName("hand", "th"), join: "exact", hand: true}},
					runLandings:  map[string]string{tagName("hand", "th"): "T1"},
					landingSteps: map[string]int{tagName("hand", "th"): 1},
				}
			},
		},
		{
			name: "a partial tag with no Finalize entry joined exactly is a hand landing carrying its tag and adds no run",
			setup: func(w *world) landingExpectation {
				w.parentCommit("T1", 50, "land")
				w.boardCommit("bd", 1, boardTask("partial", "", "chore"))
				w.recordsCommit("r-tp", 99, "T1")
				w.tagOver("partial", "tp", "r-tp", at(100), seedText("tapestry"), statusText(w.t, "Plan-Write"), nil)
				return landingExpectation{landings: []wantLanding{{commit: "T1", kind: "other", slug: "partial", tag: tagName("partial", "tp"), join: "exact", hand: true}}}
			},
		},
		{
			name: "a pair not yet torn down, on a slug with no archive tag, maps through its checkpoint and board done commit and adds no run",
			setup: func(w *world) landingExpectation {
				w.boardCommit("bd1", 10, boardTask("pending", "", "feature"))
				w.checkpoint("cp1", 30, "pending")
				w.parentCommit("L1", 35, "landed")
				w.boardCommit("bd2", 40, boardTask("pending", "done", "feature"))
				return landingExpectation{landings: []wantLanding{{commit: "L1", kind: "feature", slug: "pending", join: "time"}}}
			},
		},
		{
			name: "a slug with two runs maps each landing to its own run, and a run with two checkpoints opens its window at the newer",
			setup: func(w *world) landingExpectation {
				w.boardCommit("bd1", 5, boardTask("s", "", "feature"))
				w.checkpoint("cpA", 20, "s")
				w.parentCommit("P1", 25, "before the newer checkpoint")
				w.checkpoint("cpB", 30, "s")
				w.parentCommit("P2", 35, "first landing")
				w.fullRun("s", "ts1", 100, nil, nil, nil)
				w.boardCommit("bd2", 60, boardTask("s", "done", "feature"))
				w.checkpoint("cpC", 130, "s")
				w.parentCommit("P3", 140, "second landing")
				w.boardCommit("bd3", 150, boardTask("s", "done", "feature"))
				w.fullRun("s", "ts2", 200, nil, nil, nil)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "P1", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "P2", kind: "feature", slug: "s", tag: tagName("s", "ts1"), join: "time"},
						{commit: "P3", kind: "feature", slug: "s", tag: tagName("s", "ts2"), join: "time"},
					},
					runLandings: map[string]string{tagName("s", "ts1"): "P2", tagName("s", "ts2"): "P3"},
				}
			},
		},
		{
			name: "a run with no checkpoint in its interval, and a run whose entry was never marked done after its checkpoint, get no time join",
			setup: func(w *world) landingExpectation {
				w.checkpoint("cp1", 80, "notdone")
				w.parentCommit("Q1", 90, "unclaimed")
				w.boardCommit("bd1", 85, boardTask("notdone", "", "feature"))
				w.fullRun("nocp", "t1", 100, nil, nil, nil)
				w.fullRun("notdone", "t2", 110, nil, nil, nil)
				return landingExpectation{
					landings:    []wantLanding{{commit: "Q1", kind: "unmapped", fresh: "no-pre-image"}},
					runLandings: map[string]string{tagName("nocp", "t1"): "", tagName("notdone", "t2"): ""},
				}
			},
		},
		{
			name: "a task commit on the parent branch lands its run when the pair opened before it, and nothing when the pair forked from it",
			setup: func(w *world) landingExpectation {
				w.parentCommit("A1", 20, "one")
				w.parentCommit("A2", 21, "forked from")
				w.parentCommit("A3", 40, "three")
				w.boardCommit("bd", 1, boardTask("branch", "", "feature"), boardTask("idle", "", "feature"))
				w.pairOpening("open-branch", 30, "branch")
				w.pairOpening("open-idle", 31, "idle")
				w.exactRun("idle", "ti", 90, "A2", finalizeDone)
				w.exactRun("branch", "tb", 100, "A3", finalizeDone)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "A1", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "A2", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "A3", kind: "feature", slug: "branch", tag: tagName("branch", "tb"), join: "exact"},
					},
					runLandings: map[string]string{tagName("branch", "tb"): "A3", tagName("idle", "ti"): ""},
				}
			},
		},
		{
			name: "a run whose Finalize is done but whose batten record never reaches Land done is landing-incomplete, and one that does is not",
			setup: func(w *world) landingExpectation {
				w.parentCommit("T1", 60, "one")
				w.parentCommit("T2", 61, "two")
				w.boardCommit("bd", 1, boardTask("short", "", "chore"), boardTask("whole", "", "chore"))
				w.battenRecord("b-short", 50, "short", battenStatusOf(shedengine.StateDone, ""))
				w.battenRecord("b-whole", 51, "whole", battenStatusOf(shedengine.StateDone, "",
					shedengine.HistoryEntry{Producer: battenrecipe.NameLand, Outcome: shedengine.Done}))
				w.exactRun("short", "ts", 100, "T1", finalizeDone)
				w.exactRun("whole", "tw", 101, "T2", finalizeDone)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "T1", kind: "other", slug: "short", tag: tagName("short", "ts"), join: "exact", incomplete: boolPtr(true)},
						{commit: "T2", kind: "other", slug: "whole", tag: tagName("whole", "tw"), join: "exact", incomplete: boolPtr(false)},
					},
					runLandings: map[string]string{tagName("short", "ts"): "T1", tagName("whole", "tw"): "T2"},
				}
			},
		},
		{
			name: "a task commit's trailer maps by merge parent three trailer-free commits below the tag",
			setup: func(w *world) landingExpectation {
				w.parentCommit("X", 10, "unrelated")
				w.taskCommit("T", 15)
				w.parentMerge("MG", 20, "T")
				w.boardCommit("bd", 1, boardTask("merged", "", "chore"))
				w.pairOpening("open-merged", 40, "merged")
				w.recordsCommit("r-trailer", 50, "T")
				w.pairOpening("open-other", 55, "other")
				for _, sha := range []string{"r-a", "r-b", "r-c"} {
					w.recordsCommit(sha, 60, "")
				}
				w.tagOver("merged", "tm", "r-c", at(100), seedText("tapestry"), statusJSON(w.t, shedengine.Status{History: finalizeDone}), nil)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "X", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "MG", kind: "other", slug: "merged", tag: tagName("merged", "tm"), join: "exact"},
					},
					runLandings: map[string]string{tagName("merged", "tm"): "MG"},
				}
			},
		},
		{
			name: "a task commit's trailer maps by tree to a squash commit, past more trailer-free commits than the first page reads",
			setup: func(w *world) landingExpectation {
				w.taskCommit("T", 15)
				w.code.setTree("T", "tree-shared")
				w.parentCommit("SQ", 20, "squash")
				w.code.setTree("SQ", "tree-shared")
				w.boardCommit("bd", 1, boardTask("squashed", "", "chore"))
				w.pairOpening("open-squashed", 40, "squashed")
				w.recordsCommit("r-trailer", 50, "T")
				last := "r-trailer"
				for i := 0; i < 70; i++ {
					last = "r-" + strings.Repeat("x", i+1)
					w.recordsCommit(last, 60, "")
				}
				w.tagOver("squashed", "tq", last, at(100), seedText("tapestry"), statusJSON(w.t, shedengine.Status{History: finalizeDone}), nil)
				return landingExpectation{
					landings:    []wantLanding{{commit: "SQ", kind: "other", slug: "squashed", tag: tagName("squashed", "tq"), join: "exact"}},
					runLandings: map[string]string{tagName("squashed", "tq"): "SQ"},
				}
			},
		},
		{
			name: "a commit another tagged run's exact join claimed is not taken by a time join",
			setup: func(w *world) landingExpectation {
				w.boardCommit("bd1", 1, boardTask("x", "", "chore"), boardTask("y", "", "chore"))
				w.checkpoint("cp", 40, "y")
				w.parentCommit("E", 50, "claimed by x")
				w.parentCommit("F", 55, "in y's window")
				w.boardCommit("bd2", 70, boardTask("y", "done", "chore"))
				w.exactRun("x", "tx", 100, "E", finalizeDone)
				w.fullRun("y", "ty", 110, nil, nil, nil)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "E", kind: "other", slug: "x", tag: tagName("x", "tx"), join: "exact"},
						{commit: "F", kind: "other", slug: "y", tag: tagName("y", "ty"), join: "time"},
					},
					runLandings: map[string]string{tagName("x", "tx"): "E", tagName("y", "ty"): "F"},
				}
			},
		},
		{
			name: "runs with no trailer above their pair-opening commits skip the parent's trailer below it and map through the time join",
			setup: func(w *world) landingExpectation {
				w.parentCommit("P", 5, "parent landing")
				w.parentCommit("A", 50, "a's landing")
				w.parentCommit("B", 90, "b's landing")
				w.boardCommit("bd1", 1, boardTask("a", "", "chore"), boardTask("b", "", "chore"))
				w.boardCommit("bd2", 60, boardTask("a", "done", "chore"), boardTask("b", "", "chore"))
				w.boardCommit("bd3", 95, boardTask("a", "done", "chore"), boardTask("b", "done", "chore"))
				w.recordsCommit("r-sync", 10, "P")
				w.pairOpening("open-a", 20, "a")
				w.checkpoint("cp-a", 40, "a")
				w.pairOpening("open-b", 70, "b")
				w.checkpoint("cp-b", 80, "b")
				status := statusJSON(w.t, shedengine.Status{State: shedengine.StateDone, History: finalizeDone})
				w.tagOver("a", "ta", "cp-a", at(100), seedText("darn"), status, nil)
				w.tagOver("b", "tb", "cp-b", at(110), seedText("darn"), status, nil)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "P", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "A", kind: "other", slug: "a", tag: tagName("a", "ta"), join: "time"},
						{commit: "B", kind: "other", slug: "b", tag: tagName("b", "tb"), join: "time"},
					},
					runLandings: map[string]string{tagName("a", "ta"): "A", tagName("b", "tb"): "B"},
				}
			},
		},
		{
			name: "a pair-opening commit past more trailer-free commits than the first page reads still stops the walk before the parent's trailer",
			setup: func(w *world) landingExpectation {
				w.parentCommit("P", 5, "parent landing")
				w.parentCommit("A", 50, "a's landing")
				w.boardCommit("bd1", 1, boardTask("a", "", "chore"))
				w.boardCommit("bd2", 60, boardTask("a", "done", "chore"))
				w.recordsCommit("r-sync", 10, "P")
				w.pairOpening("open-a", 20, "a")
				w.checkpoint("cp-a", 40, "a")
				last := "cp-a"
				for i := 0; i < 70; i++ {
					last = "r-" + strings.Repeat("y", i+1)
					w.recordsCommit(last, 45, "")
				}
				w.tagOver("a", "ta", last, at(100), seedText("darn"), statusJSON(w.t, shedengine.Status{State: shedengine.StateDone, History: finalizeDone}), nil)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "P", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "A", kind: "other", slug: "a", tag: tagName("a", "ta"), join: "time"},
					},
					runLandings: map[string]string{tagName("a", "ta"): "A"},
				}
			},
		},
		{
			name: "two runs whose exact joins claim one commit are both unmapped and the clash is a finding",
			setup: func(w *world) landingExpectation {
				w.parentCommit("E", 50, "claimed twice")
				w.exactRun("x", "tx", 100, "E", finalizeDone)
				w.exactRun("y", "ty", 101, "E", finalizeDone)
				return landingExpectation{
					landings:    []wantLanding{{commit: "E", kind: "unmapped", fresh: "no-pre-image"}},
					runLandings: map[string]string{tagName("x", "tx"): "", tagName("y", "ty"): ""},
					findings:    []string{tagName("x", "tx")},
				}
			},
		},
		{
			name: "labels bug, enhancement and chore give fix, feature and other, read from the last board commit before the landing even after a later commit pruned the entry",
			setup: func(w *world) landingExpectation {
				w.boardCommit("bd1", 5, boardTask("b1", "", "bug"), boardTask("b2", "", "enhancement"), boardTask("b3", "", "chore"))
				w.parentCommit("T1", 50, "one")
				w.parentCommit("T2", 51, "two")
				w.parentCommit("T3", 52, "three")
				w.boardCommit("bd2", 90)
				w.exactRun("b1", "t1", 100, "T1", finalizeDone)
				w.exactRun("b2", "t2", 101, "T2", finalizeDone)
				w.exactRun("b3", "t3", 102, "T3", finalizeDone)
				return landingExpectation{landings: []wantLanding{
					{commit: "T1", kind: "fix", slug: "b1", tag: tagName("b1", "t1"), join: "exact", fresh: "no-pre-image"},
					{commit: "T2", kind: "feature", slug: "b2", tag: tagName("b2", "t2"), join: "exact"},
					{commit: "T3", kind: "other", slug: "b3", tag: tagName("b3", "t3"), join: "exact"},
				}}
			},
		},
		{
			name: "an exact-joined landing whose slug no board commit holds is kind other with a finding naming the slug and is not blamed",
			setup: func(w *world) landingExpectation {
				w.parentCommit("T1", 50, "ghost landing")
				w.exactRun("ghost", "tg", 100, "T1", finalizeDone)
				return landingExpectation{
					landings: []wantLanding{{commit: "T1", kind: "other", slug: "ghost", tag: tagName("ghost", "tg"), join: "exact"}},
					findings: []string{"ghost"},
				}
			},
		},
		{
			name: "runs landed in one push each map to their own commit, by its trailer or by the run's index row",
			setup: func(w *world) landingExpectation {
				w.boardCommit("bd", 1, boardTask("one", "", "bug"), boardTask("two", "", "feature"), boardTask("three", "", "chore"))
				for _, sha := range []string{"T1", "T2", "T3"} {
					w.taskCommit(sha, 40)
				}
				w.parentCommit("L1", 50, landingMessage("one"))
				w.parentCommit("L2", 50, landingMessage("two"))
				w.parentCommit("L3", 50, "Land three (#3)")
				w.indexedRun("one", "t1", 100, "T1", w.indexRowText("one", "L1", 50))
				w.indexedRun("two", "t2", 101, "T2", w.indexRowText("two", "L2", 50))
				w.indexedRun("three", "t3", 102, "T3", w.indexRowText("three", "L3", 50))
				return landingExpectation{
					landings: []wantLanding{
						{commit: "L1", kind: "fix", slug: "one", tag: tagName("one", "t1"), join: "trailer", fresh: "no-pre-image"},
						{commit: "L2", kind: "feature", slug: "two", tag: tagName("two", "t2"), join: "trailer"},
						{commit: "L3", kind: "other", slug: "three", tag: tagName("three", "t3"), join: "index-row"},
					},
					runLandings: map[string]string{tagName("one", "t1"): "L1", tagName("two", "t2"): "L2", tagName("three", "t3"): "L3"},
				}
			},
		},
		{
			name: "a slug landed twice maps each trailer to the first tag after it, and a landing with no tag yet keeps its slug",
			setup: func(w *world) landingExpectation {
				w.boardCommit("bd", 1, boardTask("s", "", "chore"), boardTask("live", "", "chore"))
				w.parentCommit("L1", 50, landingMessage("s"))
				w.parentCommit("L2", 110, landingMessage("s"))
				w.parentCommit("L3", 120, landingMessage("live"))
				w.exactRun("s", "t1", 100, "", finalizeDone)
				w.exactRun("s", "t2", 130, "", finalizeDone)
				return landingExpectation{
					landings: []wantLanding{
						{commit: "L1", kind: "other", slug: "s", tag: tagName("s", "t1"), join: "trailer"},
						{commit: "L2", kind: "other", slug: "s", tag: tagName("s", "t2"), join: "trailer"},
						{commit: "L3", kind: "other", slug: "live", join: "trailer"},
					},
					runLandings: map[string]string{tagName("s", "t1"): "L1", tagName("s", "t2"): "L2"},
				}
			},
		},
		{
			name: "a run whose row names another run's landing, and one landed on another branch, are landings elsewhere that take no commit and enter no week",
			setup: func(w *world) landingExpectation {
				w.boardCommit("bd", 1, boardTask("earlier", "", "chore"), boardTask("owner", "", "chore"), boardTask("no-code", "", "chore"), boardTask("member", "", "bug"))
				w.parentCommit("L0", 40, landingMessage("earlier"))
				w.parentCommit("H", 45, "a commit made by hand")
				w.parentCommit("L1", 50, landingMessage("owner"))
				w.exactRun("cancelled", "tx", 90, "L0", finalizeStuck)
				w.exactRun("owner", "to", 100, "", finalizeDone)
				w.indexedRun("no-code", "tn", 101, "L1", w.indexRowText("no-code", "L1", 50))
				w.indexedRun("member", "tm", 102, "M1", w.indexRowText("member", "M1", 60))
				return landingExpectation{
					landings: []wantLanding{
						{commit: "L0", kind: "other", slug: "earlier", join: "trailer"},
						{commit: "H", kind: "unmapped", fresh: "no-pre-image"},
						{commit: "L1", kind: "other", slug: "owner", tag: tagName("owner", "to"), join: "trailer"},
						{commit: "L1", kind: "other", slug: "no-code", tag: tagName("no-code", "tn"), join: "index-row", elsewhere: true},
						{commit: "M1", kind: "fix", slug: "member", tag: tagName("member", "tm"), join: "index-row", elsewhere: true},
					},
					runLandings: map[string]string{tagName("cancelled", "tx"): "", tagName("owner", "to"): "L1", tagName("no-code", "tn"): "", tagName("member", "tm"): ""},
				}
			},
		},
		{
			name: "a landing committed before the since date is left out",
			setup: func(w *world) landingExpectation {
				w.parentCommit("E", -520, "before since")
				w.parentCommit("F", 10, "after since")
				return landingExpectation{landings: []wantLanding{{commit: "F", kind: "unmapped", fresh: "no-pre-image"}}}
			},
		},
	}
	var cases []computeCase
	for _, tt := range tests {
		cases = append(cases, computeCase{name: tt.name, opts: opts, world: func(w *world) func(*testing.T, Report) {
			want := tt.setup(w)
			return func(t *testing.T, report Report) {
				var got []wantLanding
				for _, landing := range report.Landings {
					got = append(got, wantLanding{
						commit: landing.Commit, kind: landing.Kind, slug: landing.Slug, tag: landing.Tag, join: landing.Join,
						fresh: landing.Fresh, hand: landing.Hand, elsewhere: landing.Elsewhere, incomplete: landing.LandIncomplete,
					})
				}
				counted, wantCounted := 0, 0
				for _, week := range report.Weeks {
					for _, count := range week.Landings {
						counted += count
					}
				}
				for _, landing := range want.landings {
					if !landing.elsewhere {
						wantCounted++
					}
				}
				if counted != wantCounted {
					t.Errorf("the weeks count %d landings; want %d, none of them elsewhere", counted, wantCounted)
				}
				if !reflect.DeepEqual(got, want.landings) {
					t.Errorf("landings = %+v\nwant %+v", got, want.landings)
				}

				for _, run := range report.Runs {
					wantCommit, listed := want.runLandings[run.Tag]
					if listed {
						gotCommit := ""
						if run.Landing != nil {
							gotCommit = run.Landing.Commit
						}
						if gotCommit != wantCommit {
							t.Errorf("run %s landing = %q; want %q", run.Tag, gotCommit, wantCommit)
						}
					}
					if steps := run.LLMSteps[LLMStepsLanding]; steps != want.landingSteps[run.Tag] {
						t.Errorf("run %s landing LLM steps = %d; want %d", run.Tag, steps, want.landingSteps[run.Tag])
					}
				}
				if len(report.Runs) != len(want.runLandings) && want.runLandings != nil {
					t.Errorf("runs = %d; want %d", len(report.Runs), len(want.runLandings))
				}

				if len(report.Findings) != len(want.findings) {
					t.Fatalf("findings = %+v; want %d", report.Findings, len(want.findings))
				}
				for i, text := range want.findings {
					if finding := report.Findings[i]; finding.Tag != text && !strings.Contains(finding.Error, text) {
						t.Errorf("finding %d = %+v; want it to name %q", i, finding, text)
					}
				}

				if len(w.code.blameCalls) != len(want.blames) || (len(want.blames) > 0 && !reflect.DeepEqual(w.code.blameCalls, want.blames)) {
					t.Errorf("blame calls = %+v; want %+v", w.code.blameCalls, want.blames)
				}
			}
		}})
	}
	return cases
}

// boardReadCases returns the rows that pin the bound of the landing joins' board read:
// each commit from the window's floor on that changes the board is read once, with the board in effect at the floor,
// and a commit older than that is read only to find the labels of a slug the board in effect lacks.
// The floor moves back to the opening of a time-join window that lies before it.
func boardReadCases() []readCase {
	tests := []struct {
		name string
		opts Options
		// setup returns the landings the row expects and the board reads expected per commit.
		setup func(w *world) ([]wantLanding, map[string]int)
	}{
		{
			name: "an untagged pair's checkpoint inside the window maps its landing from the board commits at the floor on",
			opts: Options{Since: at(80), FreshDays: 1},
			setup: func(w *world) ([]wantLanding, map[string]int) {
				w.boardCommit("old1", 0, boardTask("s", "", "bug"))
				w.boardCommit("old2", 10, boardTask("s", "", "bug"))
				w.boardCommit("edge", 50, boardTask("s", "", "feature"))
				w.checkpoint("cp", 85, "s")
				w.parentCommit("L", 90, "landed")
				w.boardCommit("bd1", 95, boardTask("s", "done", "feature"))
				w.boardCommit("bd2", 120, boardTask("s", "done", "feature"))
				return []wantLanding{{commit: "L", kind: "feature", slug: "s", join: "time"}}, map[string]int{"edge": 1, "bd1": 1}
			},
		},
		{
			name: "a commit that leaves the board as it was is not read, and still closes the window of an entry done before it",
			opts: Options{Since: at(80), FreshDays: 1},
			setup: func(w *world) ([]wantLanding, map[string]int) {
				w.boardCommit("edge", 50, boardTask("s", "done", "feature"))
				w.checkpoint("cp", 85, "s")
				w.boardCommit("same", 88, boardTask("s", "done", "feature"))
				w.parentCommit("L", 90, "landed")
				return []wantLanding{{commit: "L", kind: "unmapped", fresh: "no-pre-image"}}, map[string]int{"edge": 1}
			},
		},
		{
			name: "a checkpoint before the parent walk still opens its window, and a done mark after it closes the window before the landing",
			opts: Options{Since: at(200), FreshDays: 1},
			setup: func(w *world) ([]wantLanding, map[string]int) {
				w.boardCommit("b0", 50, boardTask("s", "", "feature"))
				w.pairOpening("open-s", 100, "s")
				w.checkpoint("cp", 160, "s")
				w.boardCommit("b1", 170, boardTask("s", "done", "feature"))
				w.boardCommit("b2", 175, boardTask("s", "", "feature"))
				w.parentCommit("L", 210, "landed")
				w.boardCommit("b3", 215, boardTask("s", "done", "feature"))
				w.tagOver("s", "ts", "cp", at(300), seedText("tapestry"), statusJSON(w.t, shedengine.Status{State: shedengine.StateDone, History: finalizeDone}), nil)
				return []wantLanding{{commit: "L", kind: "unmapped", fresh: "no-pre-image"}}, map[string]int{"b0": 1, "b1": 1, "b2": 1, "b3": 1}
			},
		},
		{
			name: "a checkpoint before the parent walk maps the landing inside the window its done mark closes",
			opts: Options{Since: at(200), FreshDays: 1},
			setup: func(w *world) ([]wantLanding, map[string]int) {
				w.boardCommit("b0", 50, boardTask("s", "", "feature"))
				w.pairOpening("open-s", 100, "s")
				w.checkpoint("cp", 160, "s")
				w.parentCommit("L", 210, "landed")
				w.boardCommit("b1", 215, boardTask("s", "done", "feature"))
				w.tagOver("s", "ts", "cp", at(300), seedText("tapestry"), statusJSON(w.t, shedengine.Status{State: shedengine.StateDone, History: finalizeDone}), nil)
				return []wantLanding{{commit: "L", kind: "feature", slug: "s", tag: tagName("s", "ts"), join: "time"}}, map[string]int{"b0": 1, "b1": 1}
			},
		},
		{
			name: "a quiet board, whose newest commit lies before the floor, is read at its tip alone",
			opts: Options{Since: at(200), FreshDays: 1},
			setup: func(w *world) ([]wantLanding, map[string]int) {
				w.boardCommit("b0", 10, boardTask("s", "", "feature"))
				w.parentCommit("T1", 210, "landed")
				w.exactRun("s", "ts", 300, "T1", finalizeDone)
				return []wantLanding{{commit: "T1", kind: "feature", slug: "s", tag: tagName("s", "ts"), join: "exact"}}, map[string]int{"b0": 1}
			},
		},
		{
			name: "a slug the board in effect at the floor lacks takes its labels from the older board commit that held it",
			opts: Options{Since: at(200), FreshDays: 1},
			setup: func(w *world) ([]wantLanding, map[string]int) {
				w.boardCommit("b0", 10, boardTask("s", "", "feature"))
				w.boardCommit("b1", 100)
				w.parentCommit("T1", 210, "landed")
				w.exactRun("s", "ts", 300, "T1", finalizeDone)
				return []wantLanding{{commit: "T1", kind: "feature", slug: "s", tag: tagName("s", "ts"), join: "exact"}}, map[string]int{"b0": 1, "b1": 1}
			},
		},
	}
	var cases []readCase
	for _, tt := range tests {
		cases = append(cases, readCase{name: tt.name, world: func(w *world) func(*testing.T) {
			wantLandings, wantReads := tt.setup(w)
			return func(t *testing.T) {
				report, err := Compute(w.sources(), tt.opts)
				if err != nil {
					t.Fatalf("Compute error = %v", err)
				}

				var got []wantLanding
				for _, landing := range report.Landings {
					got = append(got, wantLanding{commit: landing.Commit, kind: landing.Kind, slug: landing.Slug, tag: landing.Tag, join: landing.Join, fresh: landing.Fresh})
				}
				if !reflect.DeepEqual(got, wantLandings) {
					t.Errorf("landings = %+v\nwant %+v", got, wantLandings)
				}
				if !reflect.DeepEqual(w.board.fileReads, wantReads) {
					t.Errorf("board reads per commit = %v; want %v", w.board.fileReads, wantReads)
				}
				for _, query := range w.board.logQueries {
					if !query.Since.IsZero() && !query.FirstParent {
						t.Errorf("board walk %+v; want a first-parent walk, which stops at the first commit before the floor", query)
					}
				}
			}
		}})
	}
	return cases
}

//testtiming:keep pins that no type the landing joiner reaches holds a whole board entry, which TestReportReads never asserts
//lym:seam internal/reportengine#landingJoiner
//lym:seam internal/reportengine#landingClaim
//lym:seam internal/reportengine#boardHistory
//lym:seam internal/reportengine#commitSpan
//lym:seam internal/reportengine#labelSpan
//lym:seam internal/gitrepo#LogCommit
//lym:seam internal/boardengine#Task
//lym:seam internal/reportengine#boardStates
//lym:seam internal/boardengine#EntryState
func TestLandingJoiner_HoldsNoWholeBoardEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	entry := reflect.TypeFor[boardengine.Task]()
	read := map[reflect.Type]bool{reflect.TypeFor[Sources](): true, reflect.TypeFor[Options](): true, reflect.TypeFor[Report](): true}
	if path, held := typePathTo(reflect.TypeFor[landingJoiner](), entry, read); held {
		t.Errorf("landingJoiner holds %v through %s; want no whole board entry held", entry, path)
	}
}

// typePathTo returns the field path by which a value of type from holds a value of type target.
// It returns false when from holds none.
// A value holds another through pointers, slices, arrays, maps and struct fields, but not through an interface.
// A type in seen, other than target, counts as holding none,
// and the call adds the types it examines to seen.
func typePathTo(from, target reflect.Type, seen map[reflect.Type]bool) (string, bool) {
	if from == target {
		return from.String(), true
	}
	if seen[from] {
		return "", false
	}
	seen[from] = true
	switch from.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return typePathTo(from.Elem(), target, seen)
	case reflect.Map:
		if path, held := typePathTo(from.Key(), target, seen); held {
			return path, true
		}
		return typePathTo(from.Elem(), target, seen)
	case reflect.Struct:
		for i := range from.NumField() {
			field := from.Field(i)
			if path, held := typePathTo(field.Type, target, seen); held {
				return from.Name() + "." + field.Name + " → " + path, true
			}
		}
	}
	return "", false
}
