// cost_test.go tests ComputeCost over a fake records repository:
// the tags that enter a cell, a run's dollars and hours from its usage files, and the cell means and fits.
// It also tests the spend split by role and model.

package reportengine

import (
	"fmt"
	"math"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// costTolerance is how far a computed figure may sit from its expected value.
const costTolerance = 1e-9

// usageFiles returns the files of a run's usage directory, keyed by anchor-relative path.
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

// sessionText returns the text of a session record costing cost, a JSON number or null,
// over the span started to ended;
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

// versionedSessionText returns the text of a session record of engine on version, recorded by the lym build build.
// The session costs one dollar.
func versionedSessionText(engine, version, build string) string {
	return fmt.Sprintf(`{"session_id":"s","row":"r","role":"x","cost_usd":1,"engine":%q,"engine_version":%q,"lym_build":%q}`, engine, version, build)
}

// runText returns the text of a run record.
func runText(recipe, profile string, storedRecord bool) string {
	return fmt.Sprintf(`{"recipe":%q,"profile":%q,"stored_record":%t}`, recipe, profile, storedRecord)
}

// landedText returns the text of a landed-size record of added and deleted lines.
func landedText(added, deleted int) string {
	return fmt.Sprintf(`{"lines_added":%d,"lines_deleted":%d,"files_changed":1}`, added, deleted)
}

// tapestryRun adds a landed tapestry run of slug, started at startHour and finalized hours later.
// It holds one session costing usd and a landed diff of lines changed lines,
// and its run record carries storedRecord.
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

// motifUsage returns the usage files of a motif run, with one session costing usd.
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

func TestComputeCost(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tag := func(slug string) string { return fabriclayout.ArchiveTagPrefix + slug + "/sha-" + slug }
	tests := []struct {
		name         string
		since        time.Time
		minRuns      int
		by           string
		build        func(w *world)
		want         []CostCell
		wantFindings []string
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
		{
			// The run's wait record does not decode, so its hours may count waits; a pair still open gives no finding.
			name:    "AFindingOfTheTimingBehindTheHoursIsReported",
			minRuns: 1,
			build: func(w *world) {
				waits := map[string]string{path.Join(filepath.ToSlash(loomengine.LoomDurableDirRel()), landingwait.FileName): "{"}
				usage := usageFiles(map[string]string{"a": sessionText("10", time.Time{}, time.Time{})}, runText("tapestry", "p", false), landedText(60, 40))
				w.taggedRun("n1", "sha-n1", 15, seedStartedAt(at(10)), []shedengine.HistoryEntry{entryAt(loomshed.NameFinalize, at(11))}, mergeFiles(usage, waits))
				status := statusJSON(w.t, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: loomshed.NamePreflight})
				w.pairBranch("open", "p1", at(198), seedStartedAt(at(198)), status, nil)
			},
			want:         []CostCell{{Recipe: "tapestry", Profile: "p", Runs: 1, MeanUSD: figure(10), MeanHours: figure(1)}},
			wantFindings: []string{tag("n1")},
		},
		{
			name:    "EngineVersionsSplitACellInTheOrderTheyFirstRan",
			minRuns: 1,
			by:      GroupByEngineVersion,
			build: func(w *world) {
				run := func(slug string, hour int, sessions map[string]string) {
					motifRun(w, slug, hour, usageFiles(sessions, runText("motif", "p", false), ""))
				}
				older, newer := versionedSessionText("claude", "2.1.99", "b"), versionedSessionText("claude", "2.1.100", "b")
				run("v1", 40, map[string]string{"a": older})
				run("v2", 41, map[string]string{"a": sessionText("3", time.Time{}, time.Time{})})
				run("v3", 42, map[string]string{"a": newer, "b": newer, "c": sessionText("1", time.Time{}, time.Time{})})
				run("v4", 43, map[string]string{"a": versionedSessionText("codex", "0.164.0", "b"), "b": newer})
				run("v5", 44, map[string]string{"a": older, "b": older})
			},
			want: []CostCell{
				{Recipe: "motif", Profile: "p", Version: "claude 2.1.99", Runs: 2, MeanUSD: figure(1.5)},
				{Recipe: "motif", Profile: "p", Version: "unknown", Runs: 1, MeanUSD: figure(3)},
				{Recipe: "motif", Profile: "p", Version: "claude 2.1.100", Runs: 1, MeanUSD: figure(3)},
				{Recipe: "motif", Profile: "p", Version: "claude 2.1.100 + codex 0.164.0", Runs: 1, MeanUSD: figure(2)},
			},
		},
		{name: "SpendSplitsByRoleAndModel", minRuns: 1, build: buildRoleAndModelSpend, check: checkRoleAndModelSpend},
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

			got, err := ComputeCost(w.sources(), CostOptions{Since: since, MinRuns: tt.minRuns, By: tt.by})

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
				if cell.Recipe != want.Recipe || cell.Profile != want.Profile || cell.StoredRecord != want.StoredRecord || cell.Version != want.Version || cell.Runs != want.Runs || cell.Note != want.Note {
					t.Errorf("cell %d = %+v; want recipe %q, profile %q, stored %v, version %q, runs %d, note %q", i, cell, want.Recipe, want.Profile, want.StoredRecord, want.Version, want.Runs, want.Note)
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

// roleSessionText returns the text of a session record of role and model costing cost, a JSON number or null.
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

// deref returns an optional figure as text, nil as "none".
func deref(figure *float64) string {
	if figure == nil {
		return "none"
	}
	return fmt.Sprint(*figure)
}
