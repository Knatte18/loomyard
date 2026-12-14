// gateruns_test.go covers the gate-runs panel's rows over a hub's real slot pool and tier-run records,
// and the progress a row shows.

package hubview

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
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

func TestGateRows_ShowTheHubsRunsInFlightAndOfTheLastDay(t *testing.T) {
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
	for _, record := range []gateslot.RunRecord{
		{Worktree: worktree("landed"), Slug: "landed", Tier: 1, GateKey: "card", Command: "go test", Outcome: "passed",
			Start: base.Add(-65 * time.Minute), End: base.Add(-time.Hour), WallSec: 300},
		{Worktree: worktree("old"), Slug: "old", Tier: 1, Command: "go test", Outcome: "passed",
			Start: base.Add(-31 * time.Hour), End: base.Add(-30 * time.Hour), WallSec: 3600},
		{Worktree: worktree("carried"), Slug: "carried", Tier: 0, Carried: true, Outcome: "passed",
			Start: base.Add(-2 * time.Hour), End: base.Add(-2 * time.Hour)},
	} {
		// A record's file is named by its write time, tier and process, so each is written at its own end.
		if _, err := gateslot.WriteRunRecord(runLog, record, []byte("log\n"), record.End); err != nil {
			t.Fatal(err)
		}
	}

	hub := Hub{Shortname: "aa", Path: hubPath}
	gate, err := readHubGate(hub)
	if err != nil {
		t.Fatalf("readHubGate() error = %v", err)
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
	for _, row := range gateRows([]hubGate{gate}, "here", now) {
		rows[row.Name] = row
	}
	if len(rows) != 4 {
		t.Errorf("gateRows() = %+v; want the rows held, waiting, onfarm and landed alone", rows)
	}
	want := map[string]struct {
		tier, host, state string
		inFlight          bool
	}{
		"held":    {"tier1", "here", gateRunning, true},
		"waiting": {"tier2", "here", gateWaiting, true},
		"onfarm":  {"tier1", "farmbox", gateRunning, true},
		"landed":  {"tier1", "here", "passed", false},
	}
	for name, w := range want {
		row, found := rows[name]
		if !found || row.Hub != "aa" || row.Tier != w.tier || row.Host != w.host || row.State != w.state || row.InFlight != w.inFlight {
			t.Errorf("row %s = %+v, found %v; want tier %s, host %s, state %s, in flight %v", name, row, found, w.tier, w.host, w.state, w.inFlight)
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
}
