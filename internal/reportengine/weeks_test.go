// weeks_test.go tests the per-week aggregates, the absent counts, the JSON envelope and the markdown rendering.
// It runs over fake sources.

package reportengine

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/haltnote"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// floatPtr returns a pointer to a new float64 holding f.
func floatPtr(f float64) *float64 { return &f }

// weekOf returns the week labelled label of report.
func weekOf(t *testing.T, report Report, label string) Week {
	t.Helper()

	for _, week := range report.Weeks {
		if week.Week == label {
			return week
		}
	}
	t.Fatalf("report has no week %s; weeks = %+v", label, report.Weeks)
	return Week{}
}

// crashNote returns the files of a halt note of class crash that no batten change matches.
func crashNote(name string) map[string]string {
	return haltNoteFiles("", name, haltnote.Note{Producer: "Land", State: "failed", Anomaly: "crash", Reason: "died"})
}

// weekCases returns the cases that check the per-week aggregates, the absent counts and the JSON envelope.
func weekCases() []computeCase {
	running, awaiting := shedengine.StateRunning, shedengine.StateAwaiting
	awaitingAtWrite := battenStatusOf(awaiting, "", stateChange(running, awaiting, "Plan-Write", 2))

	tests := []struct {
		name string
		// by is the version the report groups by, none when empty.
		by    string
		setup func(w *world)
		check func(t *testing.T, report Report)
	}{
		{
			name: "the wake mean covers the runs holding the batten source, over every wake source each holds, and a run lacking a source is counted lacking",
			setup: func(w *world) {
				w.fullRun("a", "ta", 100, []shedengine.Status{awaitingAtWrite}, nil, mergeFiles(
					parentRoundFiles(1, true, 0, "fallback", ""),
					alignmentAttemptFiles(w.t, "a", "pr-gate", 1, "approve", "approve", "alpha")))
				w.fullRun("b", "tb", 101, []shedengine.Status{awaitingAtWrite}, nil, nil)
				w.fullRun("c", "tc", 102, nil, nil, parentRoundFiles(1, true, 0, "fallback", ""))
			},
			check: func(t *testing.T, report Report) {
				week := weekOf(t, report, "2026-W02")
				if week.Runs != 3 || week.WakeRuns != 2 || !reflect.DeepEqual(week.WakesPerRun, floatPtr(2)) {
					t.Errorf("runs, wake runs, mean = %d, %d, %s; want 3, 2, 2.00", week.Runs, week.WakeRuns, cellFloat(week.WakesPerRun))
				}
				wantWakes := map[string]map[string]int{
					SourceBatten:       {"awaiting at Plan-Write": 2},
					SourceParentReview: {"fallback": 2},
					SourceAlignment:    {"approve-superseding": 1},
				}
				if !reflect.DeepEqual(week.Wakes, wantWakes) {
					t.Errorf("wakes = %v; want %v", week.Wakes, wantWakes)
				}
				if week.Lacking[SourceParentReview] != 1 || report.Absent[SourceParentReview] != 1 {
					t.Errorf("parent-review lacking = %d, absent = %d; want 1 and 1", week.Lacking[SourceParentReview], report.Absent[SourceParentReview])
				}
				if week.Lacking[SourceLandReadyTasks] != 3 || report.Absent[SourceLandReadyTasks] != 3 {
					t.Errorf("land-ready-tasks lacking = %d, absent = %d; want 3 and 3", week.Lacking[SourceLandReadyTasks], report.Absent[SourceLandReadyTasks])
				}
			},
		},
		{
			name: "a week whose only run lacks the batten and the halt-note source has no stop classes, encoded as null, and counts it lacking",
			setup: func(w *world) {
				w.fullRun("a", "ta", 100, nil, nil, nil)
			},
			check: func(t *testing.T, report Report) {
				week := weekOf(t, report, "2026-W02")
				if week.StopClasses != nil || week.FailureClasses != nil || week.Lacking[SourceHaltNotes] != 1 || report.Absent[SourceHaltNotes] != 1 {
					t.Errorf("stop classes = %v, failure classes = %v, lacking = %d; want nil, nil and 1", week.StopClasses, week.FailureClasses, week.Lacking[SourceHaltNotes])
				}
				data, err := json.Marshal(week)
				if err != nil {
					t.Fatalf("marshal week: %v", err)
				}
				if !strings.Contains(string(data), `"stop_classes":null`) || !strings.Contains(string(data), `"failure_classes":null`) {
					t.Errorf("week JSON = %s; want stop_classes and failure_classes null", data)
				}
			},
		},
		{
			name: "the fix share is fresh over fresh plus aged, nil in a week with no fix, and the unmapped share likewise",
			setup: func(w *world) {
				w.taskCommit("T0", 0)
				w.parentMerge("M0", 0, "T0")
				w.parentCommit("F1", 10, "fresh fix")
				w.parentCommit("F2", 100, "aged fix")
				w.code.preImages["F1"] = map[string][]int{"a.go": {1}}
				w.code.preImages["F2"] = map[string][]int{"a.go": {1}}
				w.code.blames["M0 a.go"] = map[int]string{1: "M0"}
				w.code.blames["F1 a.go"] = map[int]string{1: "M0"}
				w.parentCommit("T3", 200, "feature")
				w.boardCommit("bd", 1, boardTask("f1", "", "bug"), boardTask("f2", "", "bug"), boardTask("ft", "", "feature"))
				w.exactRun("f1", "t1", 105, "F1", finalizeDone)
				w.exactRun("f2", "t2", 106, "F2", finalizeDone)
				w.exactRun("ft", "t3", 210, "T3", finalizeDone)
			},
			check: func(t *testing.T, report Report) {
				first := weekOf(t, report, "2026-W02")
				if !reflect.DeepEqual(first.FixShare, floatPtr(0.5)) || first.Fix != (FreshCounts{Fresh: 1, Aged: 1}) || first.UnmappedShare != nil || first.Unmapped != (FreshCounts{NoPreImage: 1}) {
					t.Errorf("W02 fix share = %v %+v, unmapped share = %v %+v; want 0.5 {1 1 0}, nil {0 0 1}", first.FixShare, first.Fix, first.UnmappedShare, first.Unmapped)
				}
				second := weekOf(t, report, "2026-W03")
				if second.FixShare != nil || second.Landings[LandingKindFeature] != 1 || second.Landings[LandingKindFix] != 0 {
					t.Errorf("W03 fix share = %v, landings = %v; want nil and one feature", second.FixShare, second.Landings)
				}
			},
		},
		{
			name: "a stop class seen in two runs of a week shows two stops and two runs, in each week it recurs",
			setup: func(w *world) {
				w.fullRun("a", "ta", 100, nil, nil, crashNote("loom-halt.md"))
				w.fullRun("b", "tb", 101, nil, nil, crashNote("loom-halt.md"))
				w.fullRun("c", "tc", 200, nil, nil, crashNote("loom-halt.md"))
				w.fullRun("d", "td", 201, nil, nil, crashNote("loom-halt.md"))
			},
			check: func(t *testing.T, report Report) {
				for _, label := range []string{"2026-W02", "2026-W03"} {
					week := weekOf(t, report, label)
					if want := []ClassCount{{Class: "crash", Stops: 2, Runs: 2}}; !reflect.DeepEqual(week.StopClasses, want) {
						t.Errorf("%s stop classes = %v; want %v", label, week.StopClasses, want)
					}
					if want := []ClassCount{{Class: "Land: died", Stops: 2, Runs: 2}}; !reflect.DeepEqual(week.FailureClasses, want) {
						t.Errorf("%s failure classes = %v; want %v", label, week.FailureClasses, want)
					}
				}
			},
		},
		{
			name: "a week counts its runs per recipe",
			setup: func(w *world) {
				w.fullRun("a", "ta", 100, nil, nil, nil)
				w.fullRun("b", "tb", 101, nil, nil, nil)
				w.taggedRun("c", "tc", 102, seedText("darn"), []shedengine.HistoryEntry{entryAt(loomshed.NameFinalize, at(92))}, nil)
			},
			check: func(t *testing.T, report Report) {
				week := weekOf(t, report, "2026-W02")
				if want := map[string]int{"tapestry": 2, "darn": 1}; week.Runs != 3 || !reflect.DeepEqual(week.Recipes, want) {
					t.Errorf("runs, recipes = %d, %v; want 3, %v", week.Runs, week.Recipes, want)
				}
			},
		},
		{
			name: "a run and its landing on either side of a week boundary count in different weeks, and a partial run counts in its week's partial alone",
			setup: func(w *world) {
				w.fullRun("a", "ta", 167, nil, nil, nil)
				w.parentCommit("U", 168, "landing")
				w.tag("part", "tp", at(170), seedText("darn"), "")
			},
			check: func(t *testing.T, report Report) {
				first, second := weekOf(t, report, "2026-W02"), weekOf(t, report, "2026-W03")
				if first.Runs != 1 || first.Partial != 0 || first.Landings[LandingKindUnmapped] != 0 {
					t.Errorf("W02 runs, partial, unmapped = %d, %d, %d; want 1, 0, 0", first.Runs, first.Partial, first.Landings[LandingKindUnmapped])
				}
				if second.Runs != 0 || second.Partial != 1 || second.Landings[LandingKindUnmapped] != 1 {
					t.Errorf("W03 runs, partial, unmapped = %d, %d, %d; want 0, 1, 1", second.Runs, second.Partial, second.Landings[LandingKindUnmapped])
				}
			},
		},
		{
			name: "a review segment two runs hold with 2 and 4 rounds has mean 3 and one run lacking it",
			setup: func(w *world) {
				w.fullRun("a", "ta", 100, nil, nil, reviewFiles("plan", "round-1-review.md", "round-2-review.md"))
				w.fullRun("b", "tb", 101, nil, nil, reviewFiles("plan", "round-1-review.md", "round-2-review.md", "round-3-review.md", "round-4-review.md"))
				w.fullRun("c", "tc", 102, nil, nil, nil)
			},
			check: func(t *testing.T, report Report) {
				want := &SegmentFigures{Mean: floatPtr(3), Runs: 2, Lacking: 1, Outcomes: map[string]int{"accepted": 2}}
				if got := weekOf(t, report, "2026-W02").Rounds["plan"]; !reflect.DeepEqual(got, want) {
					t.Errorf("plan rounds = %+v; want %+v", got, want)
				}
			},
		},
		{
			name: "the arbiter outcomes sum over the runs holding the source, and a run lacking it counts lacking",
			setup: func(w *world) {
				w.fullRun("a", "ta", 100, nil, nil, arbiterAttemptFiles(w.t, "a", 1, arbiterAt("Publish", "failed", 3), "verdict: resume\nreason: r\n", true))
				w.fullRun("b", "tb", 101, nil, nil, nil)
			},
			check: func(t *testing.T, report Report) {
				week := weekOf(t, report, "2026-W02")
				if want := []ArbiterOutcome{{Verdict: "resume", Count: 1, Applied: 1}}; !reflect.DeepEqual(week.Arbiter, want) {
					t.Errorf("arbiter = %v; want %v", week.Arbiter, want)
				}
				if week.Lacking[SourceArbiter] != 1 || report.Absent[SourceArbiter] != 1 {
					t.Errorf("arbiter lacking = %d, absent = %d; want 1 and 1", week.Lacking[SourceArbiter], report.Absent[SourceArbiter])
				}
			},
		},
		{
			name: "LLM steps sum per source over the week's runs, a hand landing adding to the landing source",
			setup: func(w *world) {
				goto1 := shedengine.HistoryEntry{Producer: "Plan-Write", Outcome: shedengine.OutcomeGoto}
				w.fullRun("a", "ta", 100, nil, []shedengine.HistoryEntry{goto1, goto1}, nil)
				w.parentCommit("T1", 50, "land")
				w.boardCommit("bd", 1, boardTask("b", "", "chore"))
				w.exactRun("b", "tb", 101, "T1", append([]shedengine.HistoryEntry{goto1, goto1, goto1}, finalizeStuck...))
			},
			check: func(t *testing.T, report Report) {
				if want := map[string]int{"loom": 5, "landing": 1}; !reflect.DeepEqual(weekOf(t, report, "2026-W02").LLMSteps, want) {
					t.Errorf("LLM steps = %v; want %v", weekOf(t, report, "2026-W02").LLMSteps, want)
				}
			},
		},
		{
			name: "orch settles tally the hand-backs to the parent per class, the slow ones over the chase threshold",
			setup: func(w *world) {
				handBack := func(class string, length int, handedBack time.Time) shedrun.SettleRecord {
					record := settleRecord("Plan-Write", length, "blocked", shedrun.SettlerParent, shedrun.SettleHandBack)
					record.Class, record.At = class, handedBack
					return record
				}
				classless := handBack("", 1, at(10))
				byTackler := settleRecord("Plan-Write", 1, "blocked", shedrun.SettlerTackler, shedrun.SettleRestep)
				byTackler.Class = "gate-red"
				// A step's call began well before its verdict was recorded;
				// the settle ends at the start.
				began := func(entry shedengine.HistoryEntry, started time.Time) shedengine.HistoryEntry {
					entry.StartedAt = started.Format(time.RFC3339)
					return entry
				}
				w.fullRun("a", "ta", 100, nil, []shedengine.HistoryEntry{
					stuckAt("Plan-Write", at(10)),
					began(entryAt("Plan-Write", at(10).Add(3*time.Minute)), at(10).Add(2*time.Minute)),
					stuckAt("Describe", at(11)),
					began(entryAt("Describe", at(11).Add(30*time.Minute)), at(11).Add(20*time.Minute)),
				}, map[string]string{recordPaths(w.t, "a").SettleRecords: settleFile(w.t,
					handBack("gate-red", 1, at(10).Add(time.Minute)),
					// A second hand-back at the same stop replaces the earlier one.
					handBack("gate-red", 1, at(10).Add(90*time.Second)),
					handBack("gate-red", 3, at(11).Add(5*time.Minute)),
					// The stop at the history's last entry has no later entry to move it on.
					handBack("unsettled", 5, at(12)),
					classless,
					byTackler,
				)})
				w.fullRun("b", "tb", 40, nil, []shedengine.HistoryEntry{stuckAt("Land", at(20))}, map[string]string{
					recordPaths(w.t, "b").SettleRecords: settleFile(w.t, handBack("review-stall", 1, at(20).Add(time.Minute))),
				})
			},
			check: func(t *testing.T, report Report) {
				gateMedian, stallMedian := int64(465), int64(35940)
				want := []OrchSettle{
					{Class: "gate-red", Settled: 2, OverChase: 1, MedianSeconds: &gateMedian},
					{Class: "review-stall", Settled: 1, OverChase: 1, MedianSeconds: &stallMedian},
				}
				if !reflect.DeepEqual(report.OrchSettles, want) {
					t.Errorf("OrchSettles = %+v; want %+v", report.OrchSettles, want)
				}
			},
		},
		{
			name: "runs group by lym build in the order the builds first ran, each with its own landings, and one naming no build is unknown",
			by:   GroupByLymBuild,
			setup: func(w *world) {
				onBuild := func(build string) map[string]string {
					return usageFiles(map[string]string{"a": versionedSessionText("claude", "2.1.358", build)}, "", "")
				}
				w.parentCommit("T1", 50, "land")
				w.parentCommit("U1", 60, "a landing of no run")
				w.boardCommit("bd", 1, boardTask("a", "", "chore"))
				w.exactRun("a", "ta", 99, "T1", finalizeDone)
				w.fullRun("b", "tb", 100, nil, nil, onBuild("bbb"))
				w.fullRun("c", "tc", 200, nil, nil, onBuild("aaa"))
				w.fullRun("d", "td", 201, nil, nil, onBuild("bbb"))
				w.fullRun("e", "te", 202, nil, nil, usageFiles(map[string]string{"a": "{"}, "", ""))
			},
			check: func(t *testing.T, report Report) {
				type group struct {
					version        string
					runs, landings int
				}
				var got []group
				for _, version := range report.Versions {
					landings := 0
					for _, count := range version.Landings {
						landings += count
					}
					got = append(got, group{version.Version, version.Runs, landings})
				}
				if want := []group{{"unknown", 2, 1}, {"bbb", 2, 0}, {"aaa", 1, 0}}; !slices.Equal(got, want) {
					t.Errorf("versions = %v; want %v", got, want)
				}
				if len(report.Weeks) != 2 {
					t.Errorf("weeks = %d; want the 2 a report without versions has", len(report.Weeks))
				}
				if !slices.ContainsFunc(report.Findings, func(finding Finding) bool { return strings.Contains(finding.Error, "session-a.json") }) {
					t.Errorf("findings = %v; want one naming the undecodable session-a.json", report.Findings)
				}
				if rows := sectionRows(RenderMarkdown(report), HeadingWakes, "bbb"); len(rows) != 1 || rows[0][1] != "2" {
					t.Errorf("markdown wake rows of bbb = %v; want one of 2 runs", rows)
				}
			},
		},
		{
			name: "the JSON envelope carries its eight keys and an absent wake source encodes as null",
			setup: func(w *world) {
				w.fullRun("a", "ta", 100, nil, nil, nil)
			},
			check: func(t *testing.T, report Report) {
				data, err := json.Marshal(report)
				if err != nil {
					t.Fatalf("marshal report: %v", err)
				}
				var envelope map[string]json.RawMessage
				if err := json.Unmarshal(data, &envelope); err != nil {
					t.Fatalf("unmarshal report: %v", err)
				}
				var keys []string
				for key := range envelope {
					keys = append(keys, key)
				}
				slices.Sort(keys)
				if want := []string{"absent", "findings", "landings", "orch_settles", "partial", "runs", "selection", "weeks"}; !slices.Equal(keys, want) {
					t.Errorf("envelope keys = %v; want %v", keys, want)
				}
				var runs []struct {
					Wakes map[string]json.RawMessage `json:"wakes"`
				}
				if err := json.Unmarshal(envelope["runs"], &runs); err != nil || len(runs) != 1 {
					t.Fatalf("runs = %s (%v); want one", envelope["runs"], err)
				}
				for _, source := range []string{SourceBatten, SourceParentReview, SourceAlignment, SourceLandReadyTasks} {
					if string(runs[0].Wakes[source]) != "null" {
						t.Errorf("wake source %s = %s; want null", source, runs[0].Wakes[source])
					}
				}
			},
		},
	}
	var cases []computeCase
	for _, tt := range tests {
		opts := Options{Since: at(-500), FreshDays: 3, HaltChaseMin: 10, By: tt.by}
		cases = append(cases, computeCase{name: tt.name, opts: opts, world: func(w *world) func(*testing.T, Report) {
			tt.setup(w)
			return tt.check
		}})
	}
	return cases
}

// sectionRows returns the cell rows of the table under heading, up to the next heading, whose first cell is week.
func sectionRows(markdown, heading, week string) [][]string {
	_, after, _ := strings.Cut(markdown, heading+"\n")
	section, _, _ := strings.Cut(after, "\n## ")
	var rows [][]string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| "+week+" |") {
			continue
		}
		cells := strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "| "), " |"), " | ")
		rows = append(rows, cells)
	}
	return rows
}

// cellFloat returns the table cell for value: `no data` when value is nil, otherwise value with two decimals.
func cellFloat(value *float64) string {
	if value == nil {
		return "no data"
	}
	return fmt.Sprintf("%.2f", *value)
}

func TestRenderMarkdown(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	running, awaiting := shedengine.StateRunning, shedengine.StateAwaiting

	awaitingAtWrite := battenStatusOf(awaiting, "", stateChange(running, awaiting, "Plan-Write", 2))

	w := newWorld(t)
	w.fullRun("a", "ta", 100, []shedengine.Status{awaitingAtWrite}, nil,
		mergeFiles(
			parentRoundFiles(1, true, 0, "fallback", ""),
			alignmentAttemptFiles(w.t, "a", "pr-gate", 1, "approve", "approve", "alpha"),
			crashNote("loom-halt.md"),
			reviewFiles("plan", "round-1-review.md", "round-2-review.md")))
	w.fullRun("b", "tb", 200, []shedengine.Status{awaitingAtWrite}, nil, reviewFiles("plan", "round-1-review.md", "round-2-review.md", "round-3-review.md", "round-4-review.md"))
	w.parentCommit("U1", 50, "first landing")
	w.parentCommit("U1b", 200, "second landing")
	w.parentCommit("U2", 210, "fix")
	w.code.preImages["U2"] = map[string][]int{"a.go": {1}}
	w.code.blames["U1b a.go"] = map[int]string{1: "U1b"}

	report, err := Compute(w.sources(), Options{Since: at(-500), FreshDays: 3})
	if err != nil {
		t.Fatalf("Compute error = %v", err)
	}
	markdown := RenderMarkdown(report)

	for _, want := range [][]string{
		{"2026-W02", "1", "tapestry 1", "1", "3.00"},
		{"2026-W03", "1", "tapestry 1", "1", "1.00"},
	} {
		wakes := sectionRows(markdown, HeadingWakes, want[0])
		if len(wakes) != 1 || !slices.Equal(wakes[0][:5], want) {
			t.Errorf("%s wake rows = %v; want one starting %v", want[0], wakes, want)
		}
	}

	// The run of the second week holds no halt note, and its recorded halt is a stop all the same.
	wantStops := map[string][][]string{
		"2026-W02": {
			{"2026-W02", "stop", "awaiting", "1", "1"},
			{"2026-W02", "stop", "crash", "1", "1"},
			{"2026-W02", "failure", "Land: died", "1", "1"},
		},
		"2026-W03": {{"2026-W03", "stop", "awaiting", "1", "1"}},
	}
	for _, week := range report.Weeks {
		fresh := sectionRows(markdown, HeadingFreshFixes, week.Week)
		wantFresh := []string{
			week.Week, fmt.Sprint(week.Landings[LandingKindFix]), fmt.Sprint(week.Landings[LandingKindFeature]), fmt.Sprint(week.Landings[LandingKindOther]), fmt.Sprint(week.Landings[LandingKindUnmapped]),
			fmt.Sprint(week.Hand), cellFloat(week.FixShare),
		}
		if len(fresh) != 1 || !slices.Equal(fresh[0][:7], wantFresh) || fresh[0][8] != cellFloat(week.UnmappedShare) {
			t.Errorf("%s fresh-fix rows = %v; want one starting %v and unmapped share %s", week.Week, fresh, wantFresh, cellFloat(week.UnmappedShare))
		}

		rounds := sectionRows(markdown, HeadingRounds, week.Week)
		wantRounds := []string{week.Week, "plan", cellFloat(week.Rounds["plan"].Mean), fmt.Sprint(week.Rounds["plan"].Runs), fmt.Sprint(week.Rounds["plan"].Lacking)}
		if !slices.ContainsFunc(rounds, func(row []string) bool { return slices.Equal(row[:5], wantRounds) }) {
			t.Errorf("%s round rows = %v; want one starting %v", week.Week, rounds, wantRounds)
		}

		stops := sectionRows(markdown, HeadingStops, week.Week)
		if !reflect.DeepEqual(stops, wantStops[week.Week]) {
			t.Errorf("%s stop rows = %v; want %v", week.Week, stops, wantStops[week.Week])
		}
	}

	nilShares := 0
	for _, week := range report.Weeks {
		if week.FixShare == nil {
			nilShares++
		}
	}
	if nilShares == 0 || !strings.Contains(markdown, "no data") {
		t.Errorf("no week has a nil fix share rendered as no data:\n%s", markdown)
	}
}
