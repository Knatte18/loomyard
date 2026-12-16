// peerruns_test.go covers the status record of the runs for peers, from the scheduler's grants to the terminal's lines.

package farmserve

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTheStatusRecordFollowsTheRunsAndRendersAsWatchRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	started := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	sched := newScheduler(3, &fakeRoot{free: 8000}, func() time.Time { return started })
	ctx, end := context.WithCancel(context.Background())
	dir := t.TempDir()
	s := &server{opts: Options{StatusDir: dir}, sched: sched, ctx: ctx}
	changed, unwatch := sched.watch()
	defer unwatch()
	kept := make(chan struct{})
	go func() {
		defer close(kept)
		s.keepPeerRuns(changed)
	}()
	t.Cleanup(func() {
		end()
		<-kept
	})
	// recorded waits until the record holds want runs, and returns them.
	recorded := func(want int) []PeerRun {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Millisecond) {
			runs, serving, err := ReadPeerRuns(filepath.Join(dir, "no record"), dir)
			if err != nil {
				t.Fatal(err)
			}
			if serving && len(runs) == want {
				return runs
			}
			if time.Now().After(deadline) {
				t.Fatalf("ReadPeerRuns() = %+v, serving %v; want %d runs of a live server", runs, serving, want)
			}
		}
	}
	lines := func(runs []PeerRun) []string { return PeerRunLines(runs, true, started.Add(time.Minute)) }

	if got := lines(recorded(0)); !slices.Equal(got, []string{"The farm server runs nothing for a peer now."}) {
		t.Errorf("PeerRunLines() of no run = %q; want the idle line", got)
	}

	neve, osl := connectionCaller("neve/LYM", 1), connectionCaller("osl46/AB", 2)
	ignore := func(farmwire.LeaseAnswer) {}
	sched.request(neve, peerShare{}, farmwire.LeaseRequest{RunID: 1, Slots: 1, Tier: "tier1", ExpectedSeconds: 240}, ignore)
	// A control character of a peer's own label never reaches the terminal.
	sched.request(osl, peerShare{}, farmwire.LeaseRequest{RunID: 2, Slots: 2, Tier: "tier2\x07", ExpectedSeconds: 30}, ignore)

	want := []string{
		"FROM   HUB  TIER   SLOT  STARTED   PROGRESS",
		"neve   LYM  tier1  1     10:00:00  1m00s of 4m00s, 25%",
		"osl46  AB   tier2  2,3   10:00:00  1m00s of 30s, 30s over",
	}
	if got := lines(recorded(2)); !slices.Equal(got, want) {
		t.Errorf("PeerRunLines() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	sched.release(neve, 1)
	recorded(1)
	sched.request(neve, peerShare{}, farmwire.LeaseRequest{RunID: 3, Slots: 1, Tier: "tier0"}, ignore)
	again := PeerRun{Peer: "neve", Hub: "LYM", Tier: "tier0", Slots: []int{1}, Started: started.UTC()}
	if got := recorded(2)[1]; !reflect.DeepEqual(got, again) {
		t.Errorf("the run granted the freed slot = %+v; want %+v", got, again)
	}

	end()
	<-kept
	recorded(0)
}

func TestReadPeerRunsDropsARecordWhoseServerIsGone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir, broken := t.TempDir(), t.TempDir()
	mustDo(t, WritePeerRuns(dir, []PeerRun{{Peer: "neve", Hub: "LYM", Tier: "tier1", Slots: []int{1}}}))
	path := filepath.Join(dir, lymdirs.FarmStatusRecordName)
	data, err := os.ReadFile(path)
	mustDo(t, err)
	var record PeerRuns
	mustDo(t, json.Unmarshal(data, &record))
	// Another process that took the pid of a killed server has another start time.
	record.ProcessStart += "0"
	data, err = json.Marshal(record)
	mustDo(t, err)
	mustDo(t, os.WriteFile(path, data, 0o644))
	mustDo(t, os.WriteFile(filepath.Join(broken, lymdirs.FarmStatusRecordName), []byte("{"), 0o644))

	runs, serving, err := ReadPeerRuns(dir, broken)

	if len(runs) != 0 || serving || err == nil || !strings.Contains(err.Error(), broken) {
		t.Errorf("ReadPeerRuns() = %+v, %v, %v; want no run, no server and the cause of the broken record", runs, serving, err)
	}
	if got := PeerRunLines(runs, serving, time.Now()); !slices.Equal(got, []string{"No farm server runs on this machine."}) {
		t.Errorf("PeerRunLines() with no server = %q; want the line that says so", got)
	}
}
