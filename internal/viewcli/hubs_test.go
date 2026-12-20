// hubs_test.go covers the reading of recorded and handed hubs and their runs.
// It reads them through the pages the hub view serves of them.

package viewcli

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/prkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestListHubs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	writeShortname := func(hubPath, shortname string) {
		t.Helper()
		if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hubPath), shortname); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := t.TempDir()
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	record := func(hubPath, shortname string) {
		t.Helper()
		if err := records.Record(hubregistry.Entry{HubPath: hubPath, Shortname: shortname}); err != nil {
			t.Fatal(err)
		}
	}
	newForgedHub := func(shortname string) *hubforge.Hub {
		t.Helper()
		forged := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		writeShortname(forged.Path, shortname)
		return forged
	}
	newHub := func(shortname string) string {
		t.Helper()
		return newForgedHub(shortname).Path
	}

	hubA := newHub("one")
	record(hubA, "one")
	two := newForgedHub("two")
	hubB := two.Path
	record(hubB, "two")
	haltedName := seedHaltedRun(t, two, "halted-run", stopclass.ClassOperatorStep)
	haltedPair, err := lymcwd.NamedWorktree(hubB, "halted-run")
	if err != nil {
		t.Fatal(err)
	}
	reviewName, reviewPair := seedRun(t, two, "review-run", "Review run", loomshed.NamePRReview, shedengine.Yield)
	seedPullRequest := func(pair *lymcwd.Location, seed prkit.RecordSeed) {
		t.Helper()
		prkit.SeedRecord(t, shedrun.PullRequestRecord(pair, shedrun.SelfRunID), shedrun.PullRequestRecordLock(pair, shedrun.SelfRunID), seed)
	}
	const pullRequestURL = "https://github.com/o/r/pull/7"
	// The halted run stands at Code-Review, so its record gives no item.
	seedPullRequest(haltedPair, prkit.RecordSeed{Number: 6, URL: "https://github.com/o/r/pull/6"})
	seedPullRequest(reviewPair, prkit.RecordSeed{Number: 7, URL: pullRequestURL})
	// The fourth hub's run is owned by another machine.
	// Its pushed records stand halted, while this machine's copy has moved on to run another row.
	four := newForgedHub("four")
	record(four.Path, "four")
	ownedName := seedHaltedRun(t, four, "owned-run", stopclass.ClassOperatorStep)
	ownedRecords := fabricengine.RecordsWorktreePath(four.Location, "owned-run")
	gitkit.MustRun(t, ownedRecords, "git", "add", "-A")
	gitkit.MustRun(t, ownedRecords, "git", "commit", "-m", "halted run")
	if _, err := fabricengine.CoalescePushBothAt(four.PairCodeWorktree("owned-run"), ownedRecords, fabricengine.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	gitkit.MustRun(t, ownedRecords, "git", "fetch")
	ownedPair, err := lymcwd.NamedWorktree(four.Path, "owned-run")
	if err != nil {
		t.Fatal(err)
	}
	local := &shedengine.Shed{
		Producers: []shedengine.ProducerDef{
			{Name: "Code-Review", Producer: verdictProducer(shedengine.Done)},
			{Name: "Webster", Producer: verdictProducer(shedengine.Yield)},
		},
		StatusPath:     shedrun.StatusFile(ownedPair, shedrun.SelfRunID),
		StatusLockPath: shedrun.StatusLock(ownedPair, shedrun.SelfRunID),
		LockPath:       shedrun.RunLock(ownedPair, shedrun.SelfRunID),
	}
	if _, err := local.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	owned, err := boardengine.SetOwners(fabriclayout.BoardDir(four.Path), boardengine.OwnerRequest{Machine: "oslo", Prime: true})
	if err != nil {
		t.Fatalf("SetOwners() = %+v, %v; want the root owned by oslo", owned, err)
	}
	noPrime := t.TempDir()
	if err := os.Mkdir(fabriclayout.BoltDir(noPrime), 0o755); err != nil {
		t.Fatal(err)
	}
	writeShortname(noPrime, "bad")
	record(noPrime, "bad")
	hubD := newHub("one")
	record(hubD, "one")
	// Recorded last, since a later record would drop an entry whose path does not exist.
	stale := filepath.Join(t.TempDir(), "gone")
	record(stale, "stale")
	hubC := newHub("three")
	noHub := t.TempDir()

	server := hubview.NewServer(hubview.ServerConfig{
		Token:         "secret",
		Port:          4321,
		Handed:        []string{hubC, noHub},
		ListHubs:      func(handed []string) []hubview.Hub { return listHubs(stateDir, handed, nil) },
		CheckHub:      checkHandedHub,
		HandedChanged: func([]string) error { return nil },
	})
	get := func(target string, wantStatus int) string {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321"+target, nil)
		request.AddCookie(&http.Cookie{Name: hubview.CookieName(4321), Value: "secret"})
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		body := html.UnescapeString(recorder.Body.String())
		if recorder.Code != wantStatus {
			t.Fatalf("GET %s = %d; want %d, body %s", target, recorder.Code, wantStatus, body)
		}
		return body
	}
	wantPaths := func(page, body string, held, absent []string) {
		t.Helper()
		for _, path := range held {
			if !strings.Contains(body, path) {
				t.Errorf("%s lacks the hub %s: %s", page, path, body)
			}
		}
		for _, path := range absent {
			if strings.Contains(body, path) {
				t.Errorf("%s names %s; want it left out: %s", page, path, body)
			}
		}
	}

	panel := get("/h/two/p/hubs?l=now&w=12&h=3", http.StatusOK)
	wantPaths("the hubs panel", panel, []string{hubA, hubB, hubC, hubD}, []string{stale, noHub})
	cause := "no worktree of the hub " + noPrime + " with a records sibling names a prime inside it, so its prime is unknown; " +
		"way forward: check that " + noPrime + " is a hub and that `git worktree list` succeeds in its prime worktree, " +
		"then restore a missing prime worktree or records sibling, or re-clone the hub, then reload the page"
	if !strings.Contains(panel, cause) {
		t.Errorf("the hubs panel = %s; want it to hold the cause %q", panel, cause)
	}
	for _, want := range []string{
		`<a class="inbox-count due" href="/h/two/l/now">inbox 2</a>`,
		`<span class="state-halted">halted 1</span>`,
		`<p class="run halted"><b>` + haltedName + `</b> Halted run · Code-Review · halted</p>`,
		`<a class="inbox-count" href="/h/one/l/now">inbox 0</a>`,
	} {
		if !strings.Contains(panel, want) {
			t.Errorf("the hubs panel = %s; want it to hold %q", panel, want)
		}
	}

	const inboxPanel = "/h/two/p/inbox?l=now&w=8&h=4"
	inbox := get(inboxPanel, http.StatusOK)
	pullRequestItem := `<b>` + reviewName + `</b> Review run · pull request #7 waits for your word at PR-Review` +
		` <a href="` + pullRequestURL + `" target="_blank" rel="noopener">open</a>`
	if !strings.Contains(inbox, pullRequestItem) || strings.Contains(inbox, "pull request #6") {
		t.Errorf("the inbox panel = %s; want it to hold %q and no pull request of the halted run", inbox, pullRequestItem)
	}
	seedPullRequest(reviewPair, prkit.RecordSeed{Number: 7, URL: pullRequestURL, ReviewEnded: true})
	inbox = get(inboxPanel, http.StatusOK)
	if !strings.Contains(inbox, "<b>"+haltedName+"</b>") || strings.Contains(inbox, "pull request #7") {
		t.Errorf("the inbox panel = %s; want the halted run's item and none for a pull request whose review ended", inbox)
	}

	wantPaths("the picker", get("/h/two/l/now", http.StatusOK), []string{hubA, hubD}, nil)
	wantPaths("/h/one", get("/h/one", http.StatusConflict), []string{hubA, hubD}, []string{hubB, hubC})

	const refusal = "oslo owns this run; act on it there, or run lym adopt root here to take it over"
	ownedInbox := get("/h/four/p/inbox?l=now&w=8&h=4", http.StatusOK)
	for _, want := range []string{
		"<b>" + ownedName + "</b> Halted run · operator-step at Code-Review, halt 1 there",
		"owned by oslo, pushed ",
		`<fieldset disabled title="` + refusal + `">`,
	} {
		if !strings.Contains(ownedInbox, want) {
			t.Errorf("the inbox of a run owned elsewhere = %s; want it to hold %q", ownedInbox, want)
		}
	}
	cancel := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4321/h/four/a/cancel",
		strings.NewReader(url.Values{"slug": {"owned-run"}}.Encode()))
	cancel.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cancel.Header.Set("Origin", "http://127.0.0.1:4321")
	cancel.AddCookie(&http.Cookie{Name: hubview.CookieName(4321), Value: "secret"})
	answer := httptest.NewRecorder()
	server.ServeHTTP(answer, cancel)
	if body := html.UnescapeString(answer.Body.String()); answer.Code != http.StatusUnprocessableEntity || !strings.Contains(body, refusal) {
		t.Errorf("POST cancel of a run owned elsewhere = %d, %s; want 422 with %q", answer.Code, body, refusal)
	}

	writeShortname(hubC, "two")
	wantPaths("/h/two", get("/h/two", http.StatusConflict), []string{hubB, hubC}, []string{hubA, hubD})
}

// verdictProducer is a row whose every call returns the verdict it names.
type verdictProducer shedengine.Outcome

// Call implements shedengine.ShedProducer.
func (p verdictProducer) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return shedengine.Outcome(p), shedengine.OutputPointer{}, nil
}

// seedHaltedRun gives h a batten run of slug whose child halted at Code-Review with a halt of class.
// The hub's autonomy level is halts, so the class says who settles the halt.
// It returns the name the run shows under: its board entry's handle, or its slug when the entry has none.
func seedHaltedRun(t *testing.T, h *hubforge.Hub, slug string, class stopclass.Class) string {
	t.Helper()
	level := []yamlengine.KV{{Key: dobbyengine.AutonomyKey, Value: beamsetting.AutonomyHalts}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(h.Location), dobbyengine.ConfigSpec(), configengine.LayerDefault, level); err != nil {
		t.Fatal(err)
	}
	name, pair := seedRun(t, h, slug, "Halted run", "Code-Review", shedengine.Stuck)
	facts := shedengine.HaltFacts{
		Class: string(class), Settle: string(stopclass.VerdictOperator), HaltsAtRow: 1, Halt: "halt-1",
	}
	recorded, err := shedengine.RecordHaltFacts(
		shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID), 0, "Code-Review", facts)
	if err != nil || !recorded {
		t.Fatalf("RecordHaltFacts() = %v, %v; want the facts on the halt's entry", recorded, err)
	}
	return name
}

// seedRun gives h a batten run of slug, titled title, whose child stopped at row on verdict.
// A yield records no verdict, so the child stays running at row, and a stuck verdict blocks it there.
// The pair is not pushed: the view reads origin only for a run owned elsewhere, whose test pushes it itself.
// It returns the run's name and task worktree.
// The name is the board entry's handle, or the slug when the entry has none.
func seedRun(t *testing.T, h *hubforge.Hub, slug, title, row string, verdict shedengine.Outcome) (string, *lymcwd.Location) {
	t.Helper()
	board, err := boardengine.OpenHub(h.Path)
	if err != nil {
		t.Fatal(err)
	}
	task, err := board.UpsertTask(map[string]any{"slug": slug, "title": title, "kind": "task", "labels": []string{"bug"}})
	if err != nil {
		t.Fatal(err)
	}
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatal(err)
	}
	if err := shedrun.WriteSeed(h.Location, slug, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatal(err)
	}
	// runRow seeds the status of the run runID in l and drives a shed of the one row over it.
	runRow := func(l *lymcwd.Location, runID, row string, verdict shedengine.Outcome) {
		t.Helper()
		statusPath, statusLock := shedrun.StatusFile(l, runID), shedrun.StatusLock(l, runID)
		if err := loomshed.Seed(statusPath, statusLock, slug, "main"); err != nil {
			t.Fatal(err)
		}
		shed := &shedengine.Shed{
			Producers:  []shedengine.ProducerDef{{Name: row, Producer: verdictProducer(verdict)}},
			StatusPath: statusPath, StatusLockPath: statusLock, LockPath: shedrun.RunLock(l, runID),
		}
		if _, err := shed.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// A yield records no verdict, so batten's run stays running at its row.
	runRow(h.Location, slug, "Run-Shed", shedengine.Yield)
	runRow(pair, shedrun.SelfRunID, row, verdict)
	if task.Handle != "" {
		return task.Handle, pair
	}
	return slug, pair
}
