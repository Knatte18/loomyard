// gateruns_test.go covers the gate-runs panel's rows over a hub's real slot pool and tier-run records.
// It also covers the page hub the panel keeps to, the progress a row shows and the group of the runs for peers.

package hubview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmserve"
)

func TestRunProgress(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		got  progress
		want progress
	}{
		{"WithinTheExpectedTime", runProgress(2*time.Minute, 4*time.Minute), progress{Text: "2m0s / 4m0s", Bar: true, Fill: 50}},
		{"PastTheExpectedTime", runProgress(5*time.Minute, 4*time.Minute), progress{Text: "5m0s / 4m0s, 1m0s over", Bar: true, Fill: 100, Over: true}},
		{"NoExpectedTime", runProgress(3*time.Minute, 0), progress{Text: "3m0s"}},
		{"Waiting", waitProgress(90 * time.Second), progress{Text: "waiting 1m30s"}},
		{"StartedAheadOfThisClock", runProgress(-3*time.Second, 4*time.Minute), progress{Text: "0s / 4m0s", Bar: true}},
		{"WaitingSinceAheadOfThisClock", waitProgress(-3 * time.Second), progress{Text: "waiting 0s"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("progress = %+v; want %+v", tt.got, tt.want)
			}
		})
	}
}

func TestGateRunsPanel_GroupsTheRunsForPeersByMachineAndHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Now()
	statusDir := t.TempDir()
	run := func(peer, hub, tier string, ago time.Duration) farmserve.PeerRun {
		return farmserve.PeerRun{Peer: peer, Hub: hub, Tier: tier, Slots: []int{1}, Started: now.Add(-ago), ExpectedSeconds: 240}
	}
	if err := farmserve.WritePeerRuns(statusDir, farmserve.PeerRuns{Connected: []string{"neve", "osl46"}, Runs: []farmserve.PeerRun{
		run("osl46", "AB", "tier1", 5*time.Minute), run("neve", "LYM", "tier2", time.Minute), run("osl46", "AB", "tier0", 2*time.Minute),
	}}); err != nil {
		t.Fatal(err)
	}
	hub := Hub{Shortname: "aa", Path: t.TempDir(), ReadPeerRuns: func() ([]farmserve.PeerRun, error) {
		status, err := farmserve.ReadPeerStatus(statusDir)
		return status.Runs, err
	}}
	render := func(height int, query url.Values) string {
		t.Helper()
		var page strings.Builder
		request := PanelRequest{Hub: hub, Hubs: []Hub{hub}, Layout: "now", Size: Size{Width: 12, Height: height}, Query: query, Now: now,
			gateRecords: new(gateslot.RunRecordReader)}
		if err := (gateRunsPanel{}).Render(&page, request); err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		return page.String()
	}

	// Each text follows the one before it: the group's head, then the rows of each machine and hub by their start.
	want := []string{
		"Runs for peers on this machine",
		"<td>neve · LYM</td><td>tier2</td>", "1m0s / 4m0s",
		"<td>osl46 · AB</td><td>tier1</td>", "5m0s / 4m0s, 1m0s over",
		"<td>osl46 · AB</td><td>tier0</td>", "2m0s / 4m0s",
	}
	for _, height := range []int{2, 4} {
		rest := render(height, nil)
		for _, text := range want {
			_, after, found := strings.Cut(rest, text)
			if !found {
				t.Fatalf("the rest of Render() at height %d = %s; want %q next", height, rest, text)
			}
			rest = after
		}
	}
	if page := render(4, url.Values{gateStatusParam: {gateEnded}}); strings.Contains(page, "osl46") {
		t.Errorf("Render() of the ended runs = %s; want no run for a peer", page)
	}
}

func TestGateRows_ShowTheHubsRunsInFlightAndTheFailuresThatStand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hubPath := t.TempDir()
	worktree := func(name string) string { return filepath.Join(hubPath, name) }
	gateDir := gateslot.Dir(fabriclayout.BoltDir(hubPath))
	var slots atomic.Int64
	slots.Store(2)
	pool := &gateslot.Pool{
		Dir:    gateDir,
		Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: int(slots.Load())}, nil },
		Poll:   5 * time.Millisecond,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	held, err := pool.Acquire(ctx, gateslot.Holder{Worktree: filepath.Join(worktree("held"), "anchor"), Site: "test", Tier: "tier1", GateKey: "card"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Release() })
	crashed, err := pool.Acquire(ctx, gateslot.Holder{Worktree: worktree("crashed"), Site: "test", Tier: "tier0"})
	if err != nil {
		t.Fatal(err)
	}
	// Moving the second holder's record to a slot no process locks leaves it as a holder that died leaves its record.
	if err := os.Rename(filepath.Join(gateDir, "slot-2.yaml"), filepath.Join(gateDir, "slot-3.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := crashed.Release(); err != nil {
		t.Fatal(err)
	}

	slots.Store(1)
	waitCtx, stopWaiting := context.WithCancel(ctx)
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		if lease, err := pool.Acquire(waitCtx, gateslot.Holder{Worktree: worktree("waiting"), Site: "test", Tier: "tier2"}); err == nil {
			_ = lease.Release()
		}
	}()
	t.Cleanup(func() {
		stopWaiting()
		<-waitDone
	})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if waiters, err := pool.Waiters(); err == nil && len(waiters) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the waiter's queue ticket never showed")
		}
	}

	base := time.Now()
	runLog := gateslot.RunLogDir(gateDir)
	// The records of each worktree, oldest first; those of one call share its id.
	records := []gateslot.RunRecord{
		{Slug: "broken", CallID: "1", GateKey: "finalize", Outcome: "failed"},
		{Slug: "gone", CallID: "2", GateKey: "finalize", Outcome: "failed"},
		{Slug: "mended", CallID: "3", GateKey: "finalize", Outcome: "failed"},
		{Slug: "mended", CallID: "4", GateKey: "finalize", Outcome: "passed"},
		{Slug: "carried", CallID: "5", GateKey: "finalize", Outcome: "failed"},
		{Slug: "carried", CallID: "6", GateKey: "finalize", Outcome: "passed", Carried: true},
		{Slug: "picked", CallID: "7", GateKey: "finalize", Outcome: "failed", HandPicked: true},
		{Slug: "flags", CallID: "8", Outcome: "failed"},
		{Slug: "guarded", CallID: "9", GateKey: "finalize", Outcome: "failed"},
		{Slug: "guarded", CallID: "9", GateKey: "finalize", Outcome: "passed", GuardStep: true},
		{Slug: "rerun", CallID: "10", GateKey: "finalize", Outcome: "failed", RunnerCrash: "SIGABRT"},
		{Slug: "rerun", CallID: "10", GateKey: "finalize", Outcome: "passed", Rerun: true},
		{Slug: "cancelled", CallID: "11", GateKey: "finalize", Outcome: "passed"},
		{Slug: "cancelled", CallID: "12", GateKey: "finalize", Outcome: "failed", Abandoned: true},
		{Slug: "blocked", CallID: "13", GateKey: "finalize", Outcome: "failed", BlockedBy: "build.log"},
		{Slug: "landed", CallID: "14", Tier: 1, GateKey: "card", Outcome: "passed"},
	}
	wantStanding := []string{"blocked", "guarded", "broken"}
	wantEnded := []string{"landed", "blocked", "cancelled", "cancelled", "rerun", "rerun", "guarded", "guarded", "flags", "picked",
		"carried", "mended", "mended", "gone", "broken"}
	for index, record := range records {
		record.Worktree, record.Command = worktree(record.Slug), "go test"
		record.Start = base.Add(-time.Duration(len(records)-index) * 2 * time.Hour)
		record.End, record.WallSec = record.Start.Add(5*time.Minute), 300
		if record.Slug != "gone" {
			if err := os.MkdirAll(record.Worktree, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		// A record's file is named by its write time, tier and process, so each is written at its own end.
		if _, err := gateslot.WriteRunRecord(runLog, record, []byte("log\n"), record.End); err != nil {
			t.Fatal(err)
		}
	}

	hub := Hub{Shortname: "aa", Path: hubPath, ReadHeader: func() (HeaderFacts, error) { return HeaderFacts{}, nil }}
	otherPath := t.TempDir()
	server := NewServer(ServerConfig{Token: "secret", Port: 4321, ListHubs: func([]string) []Hub {
		return []Hub{hub, {Shortname: "bb", Path: otherPath}}
	}})
	gate, err := readHubGate(hub)
	if err != nil {
		t.Fatalf("readHubGate() error = %v", err)
	}
	if gate.records, err = readGateRecords(hub, server.gateRecordReader(hub)); err != nil {
		t.Fatalf("readGateRecords() error = %v", err)
	}
	if gate.farm != nil {
		t.Fatalf("readHubGate() farm = %+v; want none while no farm listener runs", gate.farm)
	}
	now := time.Now()
	// The hub runs no farm listener, so its queue is given as the panel reads a listener's:
	// one run of this hub's and one of another hub's.
	gate.farm = &farmQueue{Host: "farmbox", Running: []farmEntry{
		{Worktree: worktree("onfarm"), Tier: "tier1", Since: now.Add(-time.Minute), Expected: 2 * time.Minute},
		{Worktree: "/elsewhere/hub/theirs", Tier: "tier1", Since: now.Add(-time.Minute)},
	}}

	rows := map[string]gateRow{}
	failures := map[string]gateRow{}
	var standing, ended []string
	for _, row := range gateRows(gate, "here", now, "") {
		if row.InFlight {
			rows[row.Name] = row
		} else {
			failures[row.Name] = row
			standing = append(standing, row.Name)
		}
	}
	for _, row := range endedGateRows(gate, "here") {
		ended = append(ended, row.Name)
	}
	if row := failures["broken"]; row.Tier != "tier0" || row.Host != "here" || row.State != gateFailed {
		t.Errorf("row broken = %+v; want tier tier0, host here, state %s", row, gateFailed)
	}
	if row := failures["blocked"]; row.State != gateBlocked {
		t.Errorf("row blocked = %+v; want state %s", row, gateBlocked)
	}
	if !slices.Equal(standing, wantStanding) {
		t.Errorf("gateRows() failures = %v; want %v, those no later run of their gate cleared", standing, wantStanding)
	}
	if len(rows) != 3 {
		t.Errorf("gateRows() in flight = %+v; want the rows held, waiting and onfarm alone", rows)
	}
	if !slices.Equal(ended, wantEnded) {
		t.Errorf("endedGateRows() = %v; want %v, every run but the carried one, newest first", ended, wantEnded)
	}
	want := map[string]struct {
		tier, host, state string
	}{
		"held":    {"tier1", "here", gateRunning},
		"waiting": {"tier2", "here", gateWaiting},
		"onfarm":  {"tier1", "farmbox", gateRunning},
	}
	for name, w := range want {
		row, found := rows[name]
		if !found || row.Tier != w.tier || row.Host != w.host || row.State != w.state {
			t.Errorf("row %s = %+v, found %v; want tier %s, host %s, state %s", name, row, found, w.tier, w.host, w.state)
		}
	}
	if got := rows["onfarm"].Progress; got != (progress{Text: "1m0s / 2m0s", Bar: true, Fill: 50}) {
		t.Errorf("farm run's progress = %+v; want half its expected two minutes", got)
	}
	if got := rows["held"].Progress; !got.Bar || got.Over || len(got.Text) < len(" / 5m0s") || got.Text[len(got.Text)-len(" / 5m0s"):] != " / 5m0s" {
		t.Errorf("held run's progress = %+v; want a bar against the five minutes the landed run took", got)
	}
	if got := rows["waiting"].Progress; got.Bar || len(got.Text) < len("waiting ") || got.Text[:len("waiting ")] != "waiting " {
		t.Errorf("waiting run's progress = %+v; want its wait alone", got)
	}

	// The panel of this hub leaves out the runs of another hub the page lists.
	theirs := gateslot.RunRecord{Worktree: filepath.Join(otherPath, "theirs"), Slug: "theirs", Tier: 0, Command: "go test",
		Outcome: "failed", Start: base.Add(-2 * time.Minute), End: base.Add(-time.Minute), WallSec: 60}
	if _, err := gateslot.WriteRunRecord(gateslot.RunLogDir(gateslot.Dir(fabriclayout.BoltDir(otherPath))), theirs, []byte("log\n"), theirs.End); err != nil {
		t.Fatal(err)
	}
	get := func(target string) string {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, Origin(4321)+target, nil)
		request.AddCookie(&http.Cookie{Name: CookieName(4321), Value: "secret"})
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, %s; want 200", target, recorder.Code, recorder.Body)
		}
		return recorder.Body.String()
	}
	const panelTarget, headerTarget = "/h/aa/p/gate-runs?l=now&w=12&h=3", "/h/aa/header"
	if page := get(panelTarget); !strings.Contains(page, "<td>broken</td>") || strings.Contains(page, "theirs") {
		t.Errorf("GET the panel = %s; want this hub's broken run and none of the other hub's", page)
	}

	// Files that can no longer be read show whether a refresh opens them again.
	// Windows and root still read a file of mode 0, so the check binds neither.
	files, err := filepath.Glob(filepath.Join(runLog, "*.json"))
	if err != nil || len(files) != len(records) {
		t.Fatalf("Glob() = %v, %v; want the %d records", files, err, len(records))
	}
	for _, file := range files {
		permkit.Chmod(t, file, 0)
	}
	if page := get(panelTarget); !strings.Contains(page, "<td>broken</td>") {
		t.Errorf("GET the panel again = %s; want the broken run as decoded before", page)
	}

	// A run log that cannot be listed shows its cause wherever the records are read.
	if err := os.RemoveAll(runLog); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const unlisted = "list gate run records"
	if page := get(panelTarget); !strings.Contains(page, unlisted) {
		t.Errorf("GET the panel over an unreadable run log = %s; want it to hold %q", page, unlisted)
	}
	if page := get(headerTarget); !strings.Contains(page, "1 waiting") || strings.Contains(page, unlisted) {
		t.Errorf("GET the header over an unreadable run log = %s; want the one waiter, and the records left unread", page)
	}

	request := PanelRequest{Hub: hub, Layout: "now", Query: url.Values{gateStatusParam: {gateEnded}, gatePageParam: {"2"}}}
	shown, links := endedPage(request, make([]gateRow, gateEndedPageSize+1))
	if want := []hubsFilterLink{{Label: "newer", URL: "/h/aa/l/now?gate-page=1&gate-status=ended"}}; len(shown) != 1 || !slices.Equal(links, want) {
		t.Errorf("endedPage() of the second page = %d rows, links %v; want the 1 row past the first page and %v", len(shown), links, want)
	}
}
