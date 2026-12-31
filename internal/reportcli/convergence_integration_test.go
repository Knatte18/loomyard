// convergence_integration_test.go covers the convergence, timing, stretch, cost and landed reports.
// Its fixture hub is anchored in a subdirectory.
// It covers the prime-only refusals and the empty report before any tag.
// It also covers each report of one finished run, seeded the way a landing leaves it.

package reportcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// marshalStatus returns status as JSON text.
func marshalStatus(t *testing.T, status shedengine.Status) string {
	t.Helper()
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	return string(data)
}

func TestReportVerbs_RefuseOutsideThePrimeThenReportTheSeededRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend", Pairs: []string{hubforge.TemplatePairSlug}})
	slug := hubforge.TemplatePairSlug
	prime := h.Location.AnchorPath()
	pair := filepath.Join(h.PairCodeWorktree(slug), h.Anchor)

	// The seeded run's stamps lie an hour apart and end an hour before the test starts.
	// They fall inside the timing verb's default window.
	testStart := time.Now().UTC().Truncate(time.Second)
	runStart := testStart.Add(-3 * time.Hour)
	stamp := func(hours int) string { return runStart.Add(time.Duration(hours) * time.Hour).Format(time.RFC3339) }

	runVerb := func(verb, cwd string, args ...string) (string, int) {
		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), cwd, &out, append([]string{verb}, args...))
		return out.String(), code
	}
	run := func(cwd string, args ...string) (string, int) { return runVerb("convergence", cwd, args...) }
	primeName, err := fabricengine.PrimeName(h.Location)
	if err != nil {
		t.Fatalf("prime name: %v", err)
	}
	recordsRoot, err := fabricengine.RecordsRepoRoot(h.Location)
	if err != nil {
		t.Fatalf("records repo root: %v", err)
	}

	out, code := run(recordsRoot)
	if code != 1 {
		t.Errorf("from the prime's records-side worktree: exit %d, output %s; want a refusal with exit 1", code, out)
	}
	envelope.RequireErr(t, out, "prime")

	out, code = run(pair)
	if code != 1 {
		t.Errorf("from the pair's worktree: exit %d, output %s; want a refusal with exit 1", code, out)
	}
	envelope.RequireErr(t, out, primeName)

	out, code = run(prime)
	empty := envelope.RequireOK(t, out)
	if runs, _ := empty.Raw["runs"].([]any); code != 0 || len(runs) != 0 {
		t.Fatalf("from the prime before any tag: exit %d, runs %v; want exit 0 and no runs", code, empty.Raw["runs"])
	}

	// The board entry and the batten record come first: both must be committed no later than the task commit and the tag.
	board, err := boardengine.OpenHub(h.Path)
	if err != nil {
		t.Fatalf("open the hub board: %v", err)
	}
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed the board entry: %v", err)
	}
	if gitkit.GitStatusPorcelain(t, h.BoardDir()) != "" {
		gitkit.Git(t, h.BoardDir(), "add", "-A")
		gitkit.Git(t, h.BoardDir(), "commit", "-m", "board: seed the entry")
	}

	battenStatus := shedengine.Status{State: shedengine.StateDone, CurrentProducer: battenrecipe.NameWorktreeTeardown, History: []shedengine.HistoryEntry{
		{Producer: battenrecipe.NameWorktreeCreate, Outcome: shedengine.Done, At: stamp(0)},
		{Producer: battenrecipe.NameLand, Outcome: shedengine.Done, At: stamp(2)},
	}}
	filekit.Write(t, shedrun.StatusFile(h.Location, slug), marshalStatus(t, battenStatus))
	if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location, []string{shedrun.StatusRel(h.Location, slug)}, "test: batten record", fabricengine.SyncOptions{SkipPush: true}); err != nil || !committed {
		t.Fatalf("commit the batten record: committed=%v err=%v", committed, err)
	}

	pairCode := h.PairCodeWorktree(slug)
	filekit.Write(t, filepath.Join(pairCode, "fixed.txt"), "fixed\n")
	gitkit.Git(t, pairCode, "add", "fixed.txt")
	gitkit.Git(t, pairCode, "commit", "-m", "fix: repair the thing")
	taskCommit := gitkit.Git(t, pairCode, "rev-parse", "HEAD")

	pairLocation, err := lymcwd.Resolve(pair)
	if err != nil {
		t.Fatalf("resolve the pair: %v", err)
	}
	loomStatus := shedengine.Status{State: shedengine.StateDone, History: []shedengine.HistoryEntry{{Producer: loomshed.NameFinalize, Outcome: shedengine.Done, At: stamp(1)}}}
	filekit.Write(t, shedrun.SeedFile(pairLocation, slug), fmt.Sprintf(`{"recipe":%q,"driver":"go","started_at":%q}`, shedrun.RecipeTapestry, stamp(0)))
	filekit.Write(t, shedrun.StatusFile(pairLocation, slug), marshalStatus(t, loomStatus))
	filekit.Write(t, loomengine.DiscussionDecisionRecord(pairLocation), "# Decision record\n\n## Decisions\n\n### Added after Discussion (alice): a call with no date\n")
	usageDir := shedrun.UsageDir(pairLocation)
	filekit.Write(t, filepath.Join(usageDir, "run.json"), fmt.Sprintf(`{"recipe":%q,"profile":"light","stored_record":false}`, shedrun.RecipeTapestry))
	filekit.Write(t, filepath.Join(usageDir, "landed.json"), `{"lines_added":1,"lines_deleted":0,"files_changed":1}`)
	filekit.Write(t, filepath.Join(usageDir, "session-a.json"), fmt.Sprintf(`{"session_id":"a","row":"r","role":"x","cost_usd":2,"started":%q,"ended":%q}`, stamp(0), stamp(1)))
	fabric, err := fabricengine.Open(pairLocation)
	if err != nil {
		t.Fatalf("open the pair's fabric: %v", err)
	}
	finished := []string{shedrun.SeedRel(pairLocation, slug), shedrun.StatusRel(pairLocation, slug), loomengine.DiscussionDecisionRecordRel(), shedrun.UsageDirRel()}
	if _, err := fabric.Commit(fabriclayout.ScopedPathspec(h.Anchor, finished), "records: the finished run", nil, fabricengine.SyncOptions{SkipPush: true}); err != nil {
		t.Fatalf("commit the finished run: %v", err)
	}

	pairRecords := h.PairRecordsSibling(slug)
	tipSHA := gitkit.Git(t, pairRecords, "rev-parse", "HEAD")
	gitkit.Git(t, pairRecords, "tag", fabriclayout.ArchiveTagPrefix+slug+"/"+tipSHA[:12], tipSHA)
	gitkit.Git(t, h.PrimeWorktree(), "merge", "--ff-only", taskCommit)

	before := time.Now().UTC()
	out, code = run(prime, "--fresh-days", "1")
	after := time.Now().UTC()
	report := envelope.RequireOK(t, out)
	if code != 0 {
		t.Fatalf("report from the prime: exit %d, output %s", code, out)
	}

	selection, _ := report.Raw["selection"].(map[string]any)
	wantSinces := map[string]bool{}
	for _, day := range []time.Time{before, after} {
		date := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		wantSinces[date.AddDate(0, 0, -84).Format(time.RFC3339)] = true
	}
	if since, _ := selection["since"].(string); !wantSinces[since] {
		t.Errorf("selection.since = %q; want one of %v", since, wantSinces)
	}

	runs, _ := report.Raw["runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("runs = %v; want the one seeded run", report.Raw["runs"])
	}
	row, _ := runs[0].(map[string]any)
	if sources, _ := row["sources"].(map[string]any); sources[reportengine.SourceBatten] != true {
		t.Errorf("run sources = %v; want the batten source present", row["sources"])
	}

	var landed []map[string]any
	landings, _ := report.Raw["landings"].([]any)
	for _, item := range landings {
		landing, _ := item.(map[string]any)
		if landing["slug"] == slug {
			landed = append(landed, landing)
		}
	}
	if len(landed) != 1 || landed[0]["kind"] != reportengine.LandingKindFix || landed[0]["join"] != reportengine.JoinExact || landed[0]["commit"] != taskCommit {
		t.Errorf("landings of %s = %v; want one fix joined exactly to %s", slug, landed, taskCommit)
	}
	if mapped, _ := row["landing"].(map[string]any); mapped["commit"] != taskCommit {
		t.Errorf("run landing = %v; want commit %s", row["landing"], taskCommit)
	}

	findings, _ := report.Raw["findings"].([]any)
	if len(findings) != 1 || !strings.Contains(fmt.Sprint(findings[0]), filepath.ToSlash(loomengine.DiscussionDecisionRecordRel())) {
		t.Errorf("findings = %v; want exactly one, naming the decision record", findings)
	}

	out, code = run(prime, "--fresh-days", "1", "--format", "markdown")
	if code != 0 {
		t.Fatalf("markdown report: exit %d, output %s", code, out)
	}
	for _, heading := range []string{reportengine.HeadingWakes, reportengine.HeadingStops, reportengine.HeadingFreshFixes, reportengine.HeadingRounds} {
		if !strings.Contains(out, heading) {
			t.Errorf("markdown report lacks the heading %q:\n%s", heading, out)
		}
	}

	out, code = runVerb("timing", pair)
	if code != 1 {
		t.Errorf("timing from the pair's worktree: exit %d, output %s; want a refusal with exit 1", code, out)
	}
	envelope.RequireErr(t, out, primeName)
	envelope.RequireErr(t, out, "lym report timing")

	// A resumed hub pause stands in for sleep when the machine's journal cannot be read here.
	primeLocation, err := lymcwd.Resolve(prime)
	if err != nil {
		t.Fatalf("resolve the prime: %v", err)
	}
	pause, err := hubgeom.PauseGeometry(primeLocation)
	if err != nil {
		t.Fatalf("pause geometry: %v", err)
	}
	filekit.Write(t, pause.RecordPath, fmt.Sprintf(`{"resumed":[{"scope":"hub","paused_at":%q,"resumed_at":%q}]}`,
		testStart.Add(-2*time.Hour).Format(time.RFC3339), testStart.Add(-time.Hour).Format(time.RFC3339)))

	out, code = runVerb("timing", prime)
	timing := envelope.RequireOK(t, out)
	if code != 0 {
		t.Fatalf("timing from the prime: exit %d, output %s", code, out)
	}
	timedRuns, _ := timing.Raw["runs"].([]any)
	if len(timedRuns) != 1 {
		t.Fatalf("timing runs = %v; want the one landed run", timing.Raw["runs"])
	}
	timed, _ := timedRuns[0].(map[string]any)
	if timed["tag"] != fabriclayout.ArchiveTagPrefix+slug+"/"+tipSHA[:12] || timed["state"] != reportengine.RunStateLanded {
		t.Errorf("timing run = %v; want the landed run under the seeded archive tag", timed)
	}
	if phases, _ := timed["phases"].(map[string]any); len(phases) == 0 {
		t.Errorf("timing run phases = %v; want a phases object", timed["phases"])
	}
	// Either the journal was read, or the seeded hub pause stands in for it:
	// a wrong pause record path would report no recorded pause.
	note, _ := timing.Raw["sleep_note"].(string)
	journalRead := strings.HasPrefix(note, "Machine sleep, read from") || strings.HasPrefix(note, "No machine sleep is subtracted")
	if !journalRead && !strings.Contains(note, "recorded pauses stand in") {
		t.Errorf("timing sleep_note = %q; want a journal reading or the seeded hub pause standing in", note)
	}
	for _, finding := range timing.Raw["findings"].([]any) {
		if text := fmt.Sprint(finding); strings.Contains(text, fabriclayout.RecordsBranchName(slug)) && strings.Contains(text, "abandoned") {
			t.Errorf("timing finding %v names the live pair's records branch as abandoned", finding)
		}
	}

	out, code = runVerb("timing", prime, "--since", "2999-01-01")
	future := envelope.RequireOK(t, out)
	futureRuns, _ := future.Raw["runs"].([]any)
	futureBuckets, _ := future.Raw["buckets"].([]any)
	if code != 0 || len(futureRuns) != 0 || len(futureBuckets) != 0 {
		t.Errorf("timing --since 2999-01-01: exit %d, runs %v, buckets %v; want exit 0 and neither", code, future.Raw["runs"], future.Raw["buckets"])
	}

	out, code = runVerb("timing", prime, "--format", "markdown")
	if code != 0 {
		t.Fatalf("timing markdown: exit %d, output %s", code, out)
	}
	for _, heading := range []string{reportengine.HeadingTimingRuns, reportengine.HeadingTimingPhases, reportengine.HeadingTimingBuckets, reportengine.HeadingTimingSettlers} {
		if !strings.Contains(out, heading) {
			t.Errorf("timing markdown lacks the heading %q:\n%s", heading, out)
		}
	}

	// Unlike the other verbs, stretch reads the prime's records from the pair's worktree too.
	// The dobby starts on a build this repository lacks, and then on a modified one of a commit it holds.
	filekit.Write(t, filepath.Join(hubgeom.DobbyBeamDir(primeLocation), dobbyengine.LogFileName), strings.Join([]string{
		stamp(0) + " " + dobbyengine.StartLine(false, 1, strings.Repeat("0", 40), false),
		stamp(1) + " heartbeat: " + slug + " running Weave",
		stamp(2) + " " + dobbyengine.StartLine(true, 1, taskCommit, true),
	}, "\n")+"\n")
	out, code = runVerb("stretch", pair, "--since", "5h")
	stretched := envelope.RequireOK(t, out)
	stretch, _ := stretched.Raw["stretch"].(map[string]any)
	stretchRuns, _ := stretch["runs"].([]any)
	if code != 0 || len(stretchRuns) != 1 {
		t.Fatalf("stretch: exit %d, runs %v; want exit 0 and the one seeded run", code, stretch["runs"])
	}
	if listed, _ := stretchRuns[0].(map[string]any); listed["slug"] != slug || listed["state"] != reportengine.RunStateLanded {
		t.Errorf("stretch run = %v; want %s landed", listed, slug)
	}
	inFlight := 0
	hours, _ := stretch["hours"].([]any)
	for _, item := range hours {
		if hour, _ := item.(map[string]any); hour["runs_in_flight"] == 1.0 {
			inFlight++
		}
	}
	if inFlight != 1 {
		t.Errorf("stretch hours with a run in flight = %d; want the one of the seeded heartbeat", inFlight)
	}
	if stretch["build"] != taskCommit[:12]+"-modified" {
		t.Errorf("stretch build = %v; want the one the dobby last started on, %s-modified", stretch["build"], taskCommit[:12])
	}

	out, code = runVerb("cost", prime)
	cost := envelope.RequireOK(t, out)
	cells, _ := cost.Raw["cells"].([]any)
	costFindings, _ := cost.Raw["findings"].([]any)
	if code != 0 || len(cells) != 1 {
		t.Fatalf("cost: exit %d, cells %v; want exit 0 and one cell", code, cost.Raw["cells"])
	}
	if len(costFindings) != 1 || !strings.Contains(fmt.Sprint(costFindings[0]), filepath.ToSlash(loomengine.DiscussionDecisionRecordRel())) {
		t.Errorf("cost findings = %v; want exactly the timing's one, naming the decision record", costFindings)
	}
	if cell, _ := cells[0].(map[string]any); cell["recipe"] != shedrun.RecipeTapestry || cell["runs"] != 1.0 {
		t.Errorf("cost cell = %v; want the one %s run", cells[0], shedrun.RecipeTapestry)
	}

	out, code = runVerb("landed", prime, "--slug", slug)
	listing := envelope.RequireOK(t, out)
	landedRuns, _ := listing.Raw["runs"].([]any)
	if code != 0 || len(landedRuns) != 1 {
		t.Fatalf("landed: exit %d, runs %v; want exit 0 and the one seeded run", code, listing.Raw["runs"])
	}
	if listed, _ := landedRuns[0].(map[string]any); listed["state"] != landedStateDerived || listed["landing_commit"] != taskCommit {
		t.Errorf("landed run = %v; want state %q and landing commit %s", listed, landedStateDerived, taskCommit)
	}
}
