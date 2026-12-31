// peerruns_test.go covers the status record of the connected peers and their runs, up to the terminal's lines.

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

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestTheStatusRecordFollowsThePeersAndRunsAndRendersAsWatchLines(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	started := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	sched := newScheduler(3, &fakeRoot{free: 8000}, func() time.Time { return started })
	ctx, end := context.WithCancel(context.Background())
	dir := t.TempDir()
	// The server runs release 20 and refused release 30.
	opts := options(t, t.TempDir())
	opts.StatusDir = dir
	opts.BuildID = storeRelease(t, releaseDirs(opts.InstallDir).ReleaseDir(), netkit.Signer(1), 20, "own lym")
	refused := farmwire.ReleaseRefusal{Serial: 30, Build: strings.Repeat("b", 64), Cause: "its probe failed"}
	mustDo(t, writeUpdateRecord(opts.InstallDir, func(record *updateRecord) {
		record.refuseRelease(refused.Build, refused.Serial, refused.Cause)
	}))
	s := &server{
		opts: opts, sched: sched, links: newPeerLinks(), ctx: ctx, updates: &updater{releases: newReleaseStore(opts)},
	}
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
	// recorded waits until the record holds want runs and the connected peers, and returns its status.
	recorded := func(want int, connected ...string) PeerStatus {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Millisecond) {
			status, err := ReadPeerStatus(filepath.Join(dir, "no record"), dir)
			if err != nil {
				t.Fatal(err)
			}
			if status.Serving && len(status.Runs) == want && slices.Equal(status.Connected, connected) {
				return status
			}
			if time.Now().After(deadline) {
				t.Fatalf("ReadPeerStatus() = %+v; want %d runs and the connected peers %q of a live server", status, want, connected)
			}
		}
	}
	lines := func(status PeerStatus) []string { return WatchLines(status, nil, "", false, started.Add(time.Minute)) }

	idle := []string{"The farm is running.", "No machine is connected.", "Nothing runs for another machine now."}
	if got := lines(recorded(0)); !slices.Equal(got, idle) {
		t.Errorf("WatchLines() with no peer and no run = %q; want %q", got, idle)
	}

	// Neve has a connection for each of two hubs, and stays connected until both ended.
	endOsl, endNeve, endNeveToo := s.links.begin("osl46"), s.links.begin("neve"), s.links.begin("neve")
	recorded(0, "neve", "osl46")

	callerOf := func(peer, hub string, count int) string {
		return connectionCaller(pairingKey(farmwire.Pairing{Peer: peer, Hub: hub, Origin: "https://example.invalid/hub.git"}), count)
	}
	neve, osl := callerOf("neve", "LYM", 1), callerOf("osl46", "AB", 2)
	ignore := func(farmwire.LeaseAnswer) {}
	sched.request(neve, farmwire.LeaseRequest{RunID: 1, Slots: 1, Tier: "tier1", ExpectedSeconds: 240}, ignore)
	// A control character of a peer's own label never reaches the terminal.
	sched.request(osl, farmwire.LeaseRequest{RunID: 2, Slots: 2, Tier: "tier2\x07", ExpectedSeconds: 30}, ignore)

	want := []string{
		"The farm is running.",
		"Connected machines: neve, osl46",
		"FROM   HUB  TIER   SLOT  STARTED   PROGRESS",
		"neve   LYM  tier1  1     10:00:00  1m00s of 4m00s, 25%",
		"osl46  AB   tier2  2,3   10:00:00  1m00s of 30s, 30s over",
	}
	if got := lines(recorded(2, "neve", "osl46")); !slices.Equal(got, want) {
		t.Errorf("WatchLines() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	sched.release(neve, 1)
	endNeve()
	endOsl()
	recorded(1, "neve")
	sched.request(neve, farmwire.LeaseRequest{RunID: 3, Slots: 1, Tier: "tier0"}, ignore)
	again := PeerRun{Peer: "neve", Hub: "LYM", Tier: "tier0", Slots: []int{1}, Started: started.UTC()}
	if got := recorded(2, "neve").Runs[1]; !reflect.DeepEqual(got, again) {
		t.Errorf("the run granted the freed slot = %+v; want %+v", got, again)
	}
	endNeveToo()
	recorded(2)

	sched.release(neve, 3)
	sched.release(osl, 2)
	recorded(0)
	sched.request(osl, farmwire.LeaseRequest{RunID: 4, Tier: "tier2", ExpectedSeconds: 240}, ignore)
	wantAlone := "The tier2 run of hub AB from osl46 has the farm alone, so every other run waits; it is expected to end at 10:04:00."
	if got := lines(recorded(1)); !slices.Contains(got, wantAlone) {
		t.Errorf("WatchLines() with a run that has the farm alone = %q; want the line %q", got, wantAlone)
	}

	end()
	<-kept
	if got := recorded(0).Refused; !slices.Equal(got, []farmwire.ReleaseRefusal{refused}) {
		t.Errorf("the refused releases once the server ended = %+v; want %+v", got, refused)
	}
	if record, _, err := readPeerRuns(dir); err != nil || record.Release != 20 {
		t.Errorf("the running release once the server ended = %d, %v; want 20", record.Release, err)
	}
}

func TestTheFarmWindowSaysWhetherTheFarmRunsWhenItsServerIsGoneOrItsRecordIsBroken(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	dir, broken := t.TempDir(), t.TempDir()
	mustDo(t, WritePeerRuns(dir, PeerRuns{
		Connected: []string{"neve"}, Runs: []PeerRun{{Peer: "neve", Hub: "LYM", Tier: "tier1", Slots: []int{1}}},
	}))
	path := filepath.Join(dir, netdirs.FarmStatusRecordName)
	data, err := os.ReadFile(path)
	mustDo(t, err)
	var record PeerRuns
	mustDo(t, json.Unmarshal(data, &record))
	// Another process that took the pid of a killed server has another start time.
	record.ProcessStart += "0"
	data, err = json.Marshal(record)
	mustDo(t, err)
	mustDo(t, os.WriteFile(path, data, 0o644))
	mustDo(t, os.WriteFile(filepath.Join(broken, netdirs.FarmStatusRecordName), []byte("{"), 0o644))

	gone, goneErr := ReadPeerStatus(dir)
	unread, err := ReadPeerStatus(dir, broken)

	if !reflect.DeepEqual(gone, PeerStatus{}) || goneErr != nil {
		t.Errorf("ReadPeerStatus() of a dead server = %+v, %v; want the zero status", gone, goneErr)
	}
	const missing = "This machine has not joined."
	want := []string{
		"The farm is not running: no farm server runs on this machine. Keep this window open: closing it stops the farm.",
		missing,
	}
	if got := WatchLines(gone, goneErr, missing, true, time.Now()); !slices.Equal(got, want) {
		t.Errorf("WatchLines() with no server = %q; want %q", got, want)
	}
	if !reflect.DeepEqual(unread, PeerStatus{}) || err == nil || !strings.Contains(err.Error(), broken) {
		t.Fatalf("ReadPeerStatus() = %+v, %v; want the zero status and the cause of the broken record", unread, err)
	}
	want = []string{"The farm's state cannot be read. Keep this window open: closing it stops the farm.", err.Error()}
	if got := WatchLines(unread, err, missing, true, time.Now()); !slices.Equal(got, want) {
		t.Errorf("WatchLines() of a broken record = %q; want %q", got, want)
	}
}
