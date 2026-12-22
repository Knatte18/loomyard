// cost_test.go tests ComputeCost over a fake records repository:
// the tags that enter a cell, a run's dollars and hours from its usage files, and the cell means and fits.
// It also tests the spend split by role and model.

package reportengine

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// costTolerance is how far a computed figure may sit from its expected value.
const costTolerance = 1e-9

// usageFiles returns the files of a run's usage directory, keyed by tree-relative path.
// It holds one session file per entry of sessions, keyed by session id.
// The run and landed-size records are included unless their text is empty.
func usageFiles(sessions map[string]string, run, landed string) map[string]string {
	dir := filepath.ToSlash(shedrun.UsageDirRel())
	files := map[string]string{}
	for id, text := range sessions {
		files[path.Join(dir, "session-"+id+".json")] = text
	}
	if run != "" {
		files[path.Join(dir, "run.json")] = run
	}
	if landed != "" {
		files[path.Join(dir, "landed.json")] = landed
	}
	return files
}

// sessionText is the text of a session record costing cost, a JSON number or null, over the span started to ended;
// a zero time leaves its stamp out.
func sessionText(cost string, started, ended time.Time) string {
	text := fmt.Sprintf(`{"session_id":"s","row":"r","role":"x","cost_usd":%s`, cost)
	if !started.IsZero() {
		text += fmt.Sprintf(`,"started":%q`, started.Format(time.RFC3339))
	}
	if !ended.IsZero() {
		text += fmt.Sprintf(`,"ended":%q`, ended.Format(time.RFC3339))
	}
	return text + "}"
}

// runText is the text of a run record.
func runText(recipe, profile string, storedRecord bool) string {
	return fmt.Sprintf(`{"recipe":%q,"profile":%q,"stored_record":%t}`, recipe, profile, storedRecord)
}

// landedText is the text of a landed-size record of added and deleted lines.
func landedText(added, deleted int) string {
	return fmt.Sprintf(`{"lines_added":%d,"lines_deleted":%d,"files_changed":1}`, added, deleted)
}

// tapestryRun adds a landed tapestry run of slug, which the timing report times over hours from startHour.
// It holds one session costing usd and a landed diff of lines changed lines, and its run record carries storedRecord.
func tapestryRun(w *world, slug string, startHour int, hours, usd float64, lines int, profile string, storedRecord bool) {
	start := at(startHour)
	finalized := start.Add(time.Duration(hours * float64(time.Hour)))
	extra := usageFiles(
		map[string]string{"a": sessionText(fmt.Sprint(usd), time.Time{}, time.Time{})},
		runText("tapestry", profile, storedRecord),
		landedText(lines-40, 40),
	)
	w.taggedRun(slug, "sha-"+slug, startHour+5, seedStartedAt(start), []shedengine.HistoryEntry{entryAt(loomshed.NameFinalize, finalized)}, extra)
}

// motifUsage is the usage files of a motif run, with one session costing usd.
// The session spans from hour 30 to hour 30 plus hours.
func motifUsage(usd string, hours int, storedRecord bool) map[string]string {
	sessions := map[string]string{"a": sessionText(usd, at(30), at(30).Add(time.Duration(hours)*time.Hour))}
	return usageFiles(sessions, runText("motif", "p", storedRecord), "")
}

// figure returns a pointer to v.
func figure(v float64) *float64 { return &v }

// sameFigure reports whether two optional figures are both absent or both within costTolerance.
func sameFigure(got, want *float64) bool {
	if got == nil || want == nil {
		return got == want
	}
	return math.Abs(*got-*want) < costTolerance
}

// sameFit reports whether two optional fits are both absent or agree in every figure.
func sameFit(got, want *CostFit) bool {
	if got == nil || want == nil {
		return got == want
	}
	return got.Runs == want.Runs &&
		math.Abs(got.Fixed-want.Fixed) < costTolerance &&
		math.Abs(got.Per100Lines-want.Per100Lines) < costTolerance &&
		math.Abs(got.Correlation-want.Correlation) < costTolerance
}

// TestComputeCost covers the cell grouping, the landed test per recipe and the dollar and hour sources.
// It also covers the fits, the minimum, the spend splits, the spend by day and the per-run rows.
func TestComputeCost(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tag := func(slug string) string { return fabriclayout.ArchiveTagPrefix + slug + "/sha-" + slug }
	tests := []struct {
		name         string
		since        time.Time
		minRuns      int
		build        func(w *world)
		want         []CostCell
		wantFindings []string
		live         []string
		// check, when set, replaces the cells and findings assertions.
		check func(t *testing.T, got CostReport)
	}{
		{
			name:    "SizedRunsGiveTheFixedAndPer100LineFit",
			minRuns: 3,
			build: func(w *world) {
				tapestryRun(w, "a1", 10, 1.5, 15, 100, "p", false)
				tapestryRun(w, "a2", 20, 2.5, 25, 200, "p", false)
				tapestryRun(w, "a3", 30, 3.5, 35, 300, "p", false)
			},
			want: []CostCell{{
				Recipe: "tapestry", Profile: "p", Runs: 3,
				MeanUSD: figure(25), MeanHours: figure(2.5),
				USDFit:   &CostFit{Fixed: 5, Per100Lines: 10, Correlation: 1, Runs: 3},
				HoursFit: &CostFit{Fixed: 0.5, Per100Lines: 1, Correlation: 1, Runs: 3},
			}},
		},
		{
			name:    "MotifRunsWithNoLandedRecordGiveMeansFromSessionSpans",
			minRuns: 3,
			build: func(w *world) {
				for i, slug := range []string{"m1", "m2", "m3"} {
					sessions := map[string]string{
						"a": sessionText("1.0", at(30), at(31)),
						"b": sessionText("0.5", at(30).Add(30*time.Minute), at(32)),
					}
					motifRun(w, slug, 40+i, usageFiles(sessions, runText("motif", "p", false), ""))
				}
			},
			want: []CostCell{{Recipe: "motif", Profile: "p", Runs: 3, MeanUSD: figure(1.5), MeanHours: figure(2)}},
		},
		{
			name:    "SizedRunsOfOneSizeGiveMeansAndNoFit",
			minRuns: 3,
			build: func(w *world) {
				tapestryRun(w, "c1", 10, 1, 10, 100, "p", false)
				tapestryRun(w, "c2", 20, 1, 20, 100, "p", false)
				tapestryRun(w, "c3", 30, 1, 30, 100, "p", false)
			},
			want: []CostCell{{Recipe: "tapestry", Profile: "p", Runs: 3, MeanUSD: figure(20), MeanHours: figure(1)}},
		},
		{
			name:    "ATapestryRunWithAStoredRecordCountsUnderArras",
			minRuns: 1,
			build: func(w *world) {
				tapestryRun(w, "k1", 10, 1, 10, 100, "p", true)
				tapestryRun(w, "k2", 20, 2, 20, 100, "p", false)
			},
			want: []CostCell{
				{Recipe: "arras", Profile: "p", StoredRecord: true, Runs: 1, MeanUSD: figure(10), MeanHours: figure(1)},
				{Recipe: "tapestry", Profile: "p", StoredRecord: false, Runs: 1, MeanUSD: figure(20), MeanHours: figure(2)},
			},
		},
		{
			name:    "ACellUnderTheMinimumReadsTooFewRuns",
			minRuns: 3,
			build: func(w *world) {
				motifRun(w, "d1", 40, motifUsage("1.0", 1, false))
				motifRun(w, "d2", 41, motifUsage("2.0", 1, false))
			},
			want: []CostCell{{Recipe: "motif", Profile: "p", Runs: 2, Note: CostNoteTooFewRuns}},
		},
		{
			name:    "AnUnknownCostSessionLeavesHoursAlone",
			minRuns: 1,
			build: func(w *world) {
				motifRun(w, "e1", 40, motifUsage("null", 1, false))
			},
			want: []CostCell{{Recipe: "motif", Profile: "p", Runs: 1, MeanHours: figure(1)}},
		},
		{
			name:    "ARunWithNoRunRecordIsSkippedAndAFinding",
			minRuns: 1,
			build: func(w *world) {
				motifRun(w, "f1", 40, usageFiles(map[string]string{"a": sessionText("1.0", at(30), at(31))}, "", ""))
			},
			want:         []CostCell{},
			wantFindings: []string{tag("f1")},
		},
		{
			name:    "ACancelledRunWithNoLandedRecordIsLeftOut",
			minRuns: 1,
			build: func(w *world) {
				status := statusJSON(w.t, shedengine.Status{State: shedengine.StateFailed, History: historyOf("Plan-Write")})
				extra := usageFiles(map[string]string{"a": sessionText("1.0", at(30), at(31))}, runText("tapestry", "p", false), "")
				w.tagWith("g1", "sha-g1", at(40), seedText("tapestry"), status, extra)
			},
			want: []CostCell{},
		},
		{
			name:    "TheStoredRecordFlagSplitsCells",
			minRuns: 1,
			build: func(w *world) {
				motifRun(w, "h1", 40, motifUsage("1.0", 1, true))
				motifRun(w, "h2", 41, motifUsage("2.0", 1, false))
			},
			want: []CostCell{
				{Recipe: "motif", Profile: "p", StoredRecord: false, Runs: 1, MeanUSD: figure(2), MeanHours: figure(1)},
				{Recipe: "motif", Profile: "p", StoredRecord: true, Runs: 1, MeanUSD: figure(1), MeanHours: figure(1)},
			},
		},
		{
			name:    "AReviewRoundUsageRecordNeverEntersTheSum",
			minRuns: 1,
			build: func(w *world) {
				roundRecord := map[string]string{path.Join(filepath.ToSlash(loomengine.LoomReviewsDirRel()), "Code-Review", "usage.json"): `{"cost_usd":999}`}
				motifRun(w, "i1", 40, mergeFiles(motifUsage("1.5", 1, false), roundRecord))
			},
			want: []CostCell{{Recipe: "motif", Profile: "p", Runs: 1, MeanUSD: figure(1.5), MeanHours: figure(1)}},
		},
		{
			name:    "ATagBeforeTheWindowIsLeftOut",
			since:   at(50),
			minRuns: 1,
			build: func(w *world) {
				motifRun(w, "j1", 40, motifUsage("1.0", 1, false))
				motifRun(w, "j2", 60, motifUsage("2.0", 1, false))
			},
			want: []CostCell{{Recipe: "motif", Profile: "p", Runs: 1, MeanUSD: figure(2), MeanHours: figure(1)}},
		},
		{name: "SpendSplitsByRoleAndModel", minRuns: 1, build: buildRoleAndModelSpend, check: checkRoleAndModelSpend},
		{
			name: "SpendByDayAndModel", since: at(24), minRuns: 1, live: []string{"live1", "ghost"},
			build: buildSpendByDay, check: checkSpendByDay,
		},
		{
			name: "RowsPerRunOfLandedAndLiveRuns", minRuns: 1, live: []string{"ghost", "p2", "lv1"},
			build: buildRunRows, check: checkRunRows,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			tt.build(w)
			since := tt.since
			if since.IsZero() {
				since = at(0)
			}

			got, err := ComputeCost(w.sources(), CostOptions{Since: since, MinRuns: tt.minRuns, Live: tt.live})

			if err != nil {
				t.Fatalf("ComputeCost() error = %v; want nil", err)
			}
			if tt.check != nil {
				tt.check(t, got)
				return
			}
			if len(got.Cells) != len(tt.want) {
				t.Fatalf("ComputeCost() cells = %+v; want %d cells", got.Cells, len(tt.want))
			}
			for i, want := range tt.want {
				cell := got.Cells[i]
				if cell.Recipe != want.Recipe || cell.Profile != want.Profile || cell.StoredRecord != want.StoredRecord || cell.Runs != want.Runs || cell.Note != want.Note {
					t.Errorf("cell %d = %+v; want recipe %q, profile %q, stored %v, runs %d, note %q", i, cell, want.Recipe, want.Profile, want.StoredRecord, want.Runs, want.Note)
				}
				if !sameFigure(cell.MeanUSD, want.MeanUSD) || !sameFigure(cell.MeanHours, want.MeanHours) {
					t.Errorf("cell %d means = usd %v, hours %v; want usd %v, hours %v", i, deref(cell.MeanUSD), deref(cell.MeanHours), deref(want.MeanUSD), deref(want.MeanHours))
				}
				if !sameFit(cell.USDFit, want.USDFit) || !sameFit(cell.HoursFit, want.HoursFit) {
					t.Errorf("cell %d fits = usd %+v, hours %+v; want usd %+v, hours %+v", i, cell.USDFit, cell.HoursFit, want.USDFit, want.HoursFit)
				}
			}
			var gotFindings []string
			for _, finding := range got.Findings {
				gotFindings = append(gotFindings, finding.Tag)
			}
			if fmt.Sprint(gotFindings) != fmt.Sprint(tt.wantFindings) {
				t.Errorf("ComputeCost() finding tags = %v; want %v", gotFindings, tt.wantFindings)
			}
		})
	}
}

// roleSessionText is the text of a session record of role and model costing cost, a JSON number or null.
// models, when not empty, is the JSON text of its models list.
func roleSessionText(role, model, cost, models string) string {
	text := fmt.Sprintf(`{"session_id":"s","row":"r","role":%q,"model":%q,"cost_usd":%s`, role, model, cost)
	if models != "" {
		text += `,"models":` + models
	}
	return text + "}"
}

// buildRoleAndModelSpend builds the landed runs of the three spend splits:
// a multi-model session's per-model costs, an unpriced session, and a cancelled run that enters no split.
// Its listed forks count under their own roles:
// the session's role keeps what its forks leave, nothing on a model only forks ran on,
// and an unknown cost on a model the forks ran on leaves the session's part unknown.
func buildRoleAndModelSpend(w *world) {
	motifRun(w, "r1", 40, usageFiles(map[string]string{
		"a": roleSessionText("writer", "opus", "3", ""),
		"b": roleSessionText("reviewer", "opus", "1", `[{"model":"opus","cost_usd":0.5},{"model":"sonnet","cost_usd":0.5}]`),
	}, runText("motif", "p", false), ""))
	motifRun(w, "r2", 41, usageFiles(map[string]string{
		"a": roleSessionText("writer", "sonnet", "2", ""),
		"b": roleSessionText("reviewer", "sonnet", "null", ""),
	}, runText("motif", "p", false), ""))
	motifRun(w, "r3", 43, usageFiles(map[string]string{
		"a": `{"session_id":"a","row":"r","role":"writer","model":"opus","input_tokens":40,"cost_usd":4,` +
			`"models":[{"model":"opus","input_tokens":30,"cost_usd":3},{"model":"sonnet","input_tokens":10,"cost_usd":1}],` +
			`"forks":[{"id":"f","role":"writer-fork","model":"opus","input_tokens":10,"cost_usd":1},` +
			`{"id":"g","role":"writer-subagent","model":"sonnet","input_tokens":10,"cost_usd":1}]}`,
		"b": `{"session_id":"b","row":"r","role":"reviewer","model":"sonnet","input_tokens":20,"cost_usd":null,` +
			`"forks":[{"id":"f","role":"reviewer-fork","model":"sonnet","input_tokens":5,"cost_usd":0.5}]}`,
	}, runText("motif", "p", false), ""))
	status := statusJSON(w.t, shedengine.Status{State: shedengine.StateFailed, History: historyOf("Plan-Write")})
	cancelled := usageFiles(map[string]string{"a": roleSessionText("writer", "opus", "100", "")}, runText("tapestry", "p", false), "")
	w.tagWith("g1", "sha-g1", at(42), seedText("tapestry"), status, cancelled)
}

// checkRoleAndModelSpend checks the shares, means and order of the three spend splits.
// It also checks that the one model with sessions of unknown cost, and no other, gives a warning naming it.
func checkRoleAndModelSpend(t *testing.T, got CostReport) {
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "model sonnet:") {
		t.Errorf("ComputeCost() Warnings = %q; want one, naming sonnet", got.Warnings)
	}
	splits := []struct {
		name string
		got  []CostShare
		want []CostShare
	}{
		{"ByRole", got.ByRole, []CostShare{
			{Role: "writer", Runs: 3, CostUSD: 7, Share: figure(7 / 10.5), MeanUSD: 7.0 / 3},
			{Role: "reviewer", Runs: 3, CostUSD: 1, Share: figure(1 / 10.5), MeanUSD: 1.0 / 3, UnpricedSessions: 2},
			{Role: "writer-fork", Runs: 1, CostUSD: 1, Share: figure(1 / 10.5), MeanUSD: 1},
			{Role: "writer-subagent", Runs: 1, CostUSD: 1, Share: figure(1 / 10.5), MeanUSD: 1},
			{Role: "reviewer-fork", Runs: 1, CostUSD: 0.5, Share: figure(0.5 / 10.5), MeanUSD: 0.5},
		}},
		{"ByModel", got.ByModel, []CostShare{
			{Model: "opus", Runs: 2, CostUSD: 6.5, Share: figure(6.5 / 10.5), MeanUSD: 3.25},
			{Model: "sonnet", Runs: 3, CostUSD: 4, Share: figure(4 / 10.5), MeanUSD: 4.0 / 3, UnpricedSessions: 2},
		}},
		{"ByRoleModel", got.ByRoleModel, []CostShare{
			{Role: "writer", Model: "opus", Runs: 2, CostUSD: 5, Share: figure(5 / 10.5), MeanUSD: 2.5},
			{Role: "writer", Model: "sonnet", Runs: 1, CostUSD: 2, Share: figure(2 / 10.5), MeanUSD: 2},
			{Role: "writer-fork", Model: "opus", Runs: 1, CostUSD: 1, Share: figure(1 / 10.5), MeanUSD: 1},
			{Role: "writer-subagent", Model: "sonnet", Runs: 1, CostUSD: 1, Share: figure(1 / 10.5), MeanUSD: 1},
			{Role: "reviewer", Model: "opus", Runs: 1, CostUSD: 0.5, Share: figure(0.5 / 10.5), MeanUSD: 0.5},
			{Role: "reviewer", Model: "sonnet", Runs: 3, CostUSD: 0.5, Share: figure(0.5 / 10.5), MeanUSD: 0.5 / 3, UnpricedSessions: 2},
			{Role: "reviewer-fork", Model: "sonnet", Runs: 1, CostUSD: 0.5, Share: figure(0.5 / 10.5), MeanUSD: 0.5},
		}},
	}
	for _, split := range splits {
		if len(split.got) != len(split.want) {
			t.Errorf("ComputeCost() %s = %+v; want %d groups", split.name, split.got, len(split.want))
			continue
		}
		for i, want := range split.want {
			share := split.got[i]
			same := share.Role == want.Role && share.Model == want.Model && share.Runs == want.Runs &&
				share.UnpricedSessions == want.UnpricedSessions &&
				math.Abs(share.CostUSD-want.CostUSD) < costTolerance &&
				math.Abs(share.MeanUSD-want.MeanUSD) < costTolerance &&
				sameFigure(share.Share, want.Share)
			if !same {
				t.Errorf("%s[%d] = %+v (share %s); want %+v (share %s)", split.name, i, share, deref(share.Share), want, deref(want.Share))
			}
		}
	}
}

// sessionRecordText is the JSON text of record, so a test gives each session its own id, row, stamps and token counts.
func sessionRecordText(t *testing.T, record shedrun.SessionUsageRecord) string {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("encode session record %s: %v", record.SessionID, err)
	}
	return string(data)
}

// stampAt is the usage stamp of the time hours, and empty for hour zero.
func stampAt(hours int) string {
	if hours == 0 {
		return ""
	}
	return at(hours).Format(time.RFC3339)
}

// buildSpendByDay builds every kind of run whose usage reads: landed runs, a cancelled run and a live branch.
// The branch repeats one session id.
// The sessions include one of unknown cost, one dated before the window and one with no stamp.
func buildSpendByDay(w *world) {
	record := func(id, model string, cost *float64, started, ended int) shedrun.SessionUsageRecord {
		return shedrun.SessionUsageRecord{
			SessionID: id, Row: "r", Role: "writer", Model: model, Engine: "claude",
			CostUSD: cost, Started: stampAt(started), Ended: stampAt(ended),
		}
	}
	files := func(recipe string, records ...shedrun.SessionUsageRecord) map[string]string {
		sessions := map[string]string{}
		for _, session := range records {
			sessions[session.SessionID] = sessionRecordText(w.t, session)
		}
		return usageFiles(sessions, runText(recipe, "p", false), "")
	}
	repeated := record("a", "opus", figure(2), 0, 30)
	motifRun(w, "l1", 60, files("motif",
		repeated,
		func() shedrun.SessionUsageRecord {
			session := record("b", "opus", figure(1.5), 0, 52)
			session.Models = []shedrun.ModelUsage{{Model: "opus", CostUSD: figure(1)}, {Model: "sonnet", CostUSD: figure(0.5)}}
			return session
		}(),
	))
	motifRun(w, "l2", 61, files("motif",
		record("c", "sonnet", figure(3), 0, 53),
		record("d", "opus", nil, 0, 31),
		record("e", "opus", figure(9), 0, 5),
		record("f", "opus", figure(4), 0, 0),
	))
	cancelled := statusJSON(w.t, shedengine.Status{State: shedengine.StateFailed, History: historyOf("Plan-Write")})
	w.tagWith("x1", "sha-x1", at(62), seedText("tapestry"), cancelled, files("tapestry", record("g", "opus", figure(1), 55, 0)))
	w.pairBranch("live1", "pb-live1", at(63), "", "", files("tapestry", repeated, record("h", "sonnet", figure(0.25), 0, 70)))
}

// checkSpendByDay checks the spend per day and model, the unpriced session and the undated count.
func checkSpendByDay(t *testing.T, got CostReport) {
	wantDays := []CostDay{
		{Date: "2026-01-06", CostUSD: 2, Models: []CostDayModel{{Model: "opus", CostUSD: 2}}, UnpricedSessions: 1},
		{Date: "2026-01-07", CostUSD: 5.75, Models: []CostDayModel{{Model: "sonnet", CostUSD: 3.75}, {Model: "opus", CostUSD: 2}}},
	}
	if !reflect.DeepEqual(got.Days, wantDays) {
		t.Errorf("ComputeCost() days = %+v; want %+v", got.Days, wantDays)
	}
	if len(got.Unpriced) != 1 {
		t.Fatalf("ComputeCost() unpriced = %+v; want the one session of unknown cost", got.Unpriced)
	}
	unpriced := got.Unpriced[0]
	if unpriced.Slug != "l2" || unpriced.Day != "2026-01-06" || unpriced.Session.SessionID != "d" ||
		unpriced.Session.Engine != "claude" || unpriced.Session.Model != "opus" {
		t.Errorf("ComputeCost() unpriced[0] = %+v; want slug l2, day 2026-01-06, session d on claude and opus", unpriced)
	}
	if got.Undated != 1 {
		t.Errorf("ComputeCost() undated = %d; want 1", got.Undated)
	}
}

// countOf returns a pointer to the token count n.
func countOf(n int64) *int64 { return &n }

// buildRunRows builds two landed runs and a live run with a branch.
// The landed runs hold a session of unknown cost and one with no row or no start.
func buildRunRows(w *world) {
	usage := func(recipeText, landed string, records ...shedrun.SessionUsageRecord) map[string]string {
		sessions := map[string]string{}
		for _, session := range records {
			sessions[session.SessionID] = sessionRecordText(w.t, session)
		}
		return usageFiles(sessions, recipeText, landed)
	}
	finalizedAfter := func(startHour int, hours int) []shedengine.HistoryEntry {
		return []shedengine.HistoryEntry{entryAt(loomshed.NameFinalize, at(startHour).Add(time.Duration(hours)*time.Hour))}
	}

	first := usage(runText("tapestry", "p", false), landedText(120, 30),
		shedrun.SessionUsageRecord{SessionID: "a", Row: "Code-Write", Started: stampAt(12), InputTokens: countOf(7)},
		shedrun.SessionUsageRecord{SessionID: "b", Row: "Plan-Write", Started: stampAt(11), CostUSD: figure(1.5),
			InputTokens: countOf(100), CacheWriteTokens: countOf(10), CacheReadTokens: countOf(20), OutputTokens: countOf(5)},
		shedrun.SessionUsageRecord{SessionID: "c", Row: "Plan-Write", Started: stampAt(10), CostUSD: figure(0.5),
			InputTokens: countOf(50), OutputTokens: countOf(15)},
	)
	w.taggedRun("p1", "sha-p1", 15, seedStartedAt(at(10)), finalizedAfter(10, 2), first)
	second := usage(runText("tapestry", "p", false), landedText(10, 5),
		shedrun.SessionUsageRecord{SessionID: "d", Row: "Finalize", Started: stampAt(20), CostUSD: figure(3), InputTokens: countOf(1)},
		shedrun.SessionUsageRecord{SessionID: "e", CostUSD: figure(1)},
	)
	w.taggedRun("p2", "sha-p2", 25, seedStartedAt(at(20)), finalizedAfter(20, 1), second)
	w.pairBranch("lv1", "pb-lv1", at(63), "", "", usage(runText("tapestry", "q", false), "",
		shedrun.SessionUsageRecord{SessionID: "f", Row: "Plan-Write", Started: stampAt(60), CostUSD: figure(0.25), OutputTokens: countOf(9)}))
}

// checkRunRows checks the per-run rows: the latest landed run first, rows ordered by their first session start,
// and the live runs, which leave out a slug equal to a landed run's and keep one with no branch.
func checkRunRows(t *testing.T, got CostReport) {
	wantRuns := []RunCost{
		{
			Slug: "p2", Tag: fabriclayout.ArchiveTagPrefix + "p2/sha-p2", Recipe: "tapestry", Profile: "p",
			CostUSD: figure(4), KnownUSD: 4, Hours: figure(1), Sized: true, LinesAdded: 10, LinesDeleted: 5,
			Rows: []RunCostRow{
				{Row: "Finalize", KnownUSD: 3, InputTokens: 1, Sessions: []shedrun.SessionUsageRecord{
					{SessionID: "d", Row: "Finalize", Started: stampAt(20), CostUSD: figure(3), InputTokens: countOf(1)}}},
				{Row: "", KnownUSD: 1, Sessions: []shedrun.SessionUsageRecord{{SessionID: "e", CostUSD: figure(1)}}},
			},
		},
		{
			Slug: "p1", Tag: fabriclayout.ArchiveTagPrefix + "p1/sha-p1", Recipe: "tapestry", Profile: "p",
			KnownUSD: 2, UnpricedSessions: 1, Hours: figure(2), Sized: true, LinesAdded: 120, LinesDeleted: 30,
			Rows: []RunCostRow{
				{Row: "Plan-Write", KnownUSD: 2, InputTokens: 150, CacheWriteTokens: 10, CacheReadTokens: 20, OutputTokens: 20,
					Sessions: []shedrun.SessionUsageRecord{
						{SessionID: "c", Row: "Plan-Write", Started: stampAt(10), CostUSD: figure(0.5), InputTokens: countOf(50), OutputTokens: countOf(15)},
						{SessionID: "b", Row: "Plan-Write", Started: stampAt(11), CostUSD: figure(1.5), InputTokens: countOf(100),
							CacheWriteTokens: countOf(10), CacheReadTokens: countOf(20), OutputTokens: countOf(5)},
					}},
				{Row: "Code-Write", UnpricedSessions: 1, InputTokens: 7, Sessions: []shedrun.SessionUsageRecord{
					{SessionID: "a", Row: "Code-Write", Started: stampAt(12), InputTokens: countOf(7)}}},
			},
		},
	}
	wantLanded := []time.Time{at(25), at(15)}
	if len(got.Runs) != len(wantRuns) {
		t.Fatalf("ComputeCost() runs = %+v; want %d runs", got.Runs, len(wantRuns))
	}
	for i, want := range wantRuns {
		run := got.Runs[i]
		if !run.Landed.Equal(wantLanded[i]) {
			t.Errorf("runs[%d].Landed = %v; want %v", i, run.Landed, wantLanded[i])
		}
		run.Landed = time.Time{}
		if !reflect.DeepEqual(run, want) {
			t.Errorf("runs[%d] = %+v; want %+v", i, run, want)
		}
	}

	wantLive := []RunCost{
		{
			Slug: "lv1", Recipe: "tapestry", Profile: "q", CostUSD: figure(0.25), KnownUSD: 0.25,
			Rows: []RunCostRow{{Row: "Plan-Write", KnownUSD: 0.25, OutputTokens: 9, Sessions: []shedrun.SessionUsageRecord{
				{SessionID: "f", Row: "Plan-Write", Started: stampAt(60), CostUSD: figure(0.25), OutputTokens: countOf(9)}}}},
		},
		{Slug: "ghost", Rows: []RunCostRow{}},
	}
	if !reflect.DeepEqual(got.Live, wantLive) {
		t.Errorf("ComputeCost() live = %+v; want %+v", got.Live, wantLive)
	}
}

// deref spells an optional figure for a failure message, nil as "none".
func deref(figure *float64) string {
	if figure == nil {
		return "none"
	}
	return fmt.Sprint(*figure)
}
