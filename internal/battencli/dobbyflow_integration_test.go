// dobbyflow_integration_test.go walks the dobby's reads over the runs of one hub with three pairs:
// what DobbyRuns, the dobby's view reader, HubSlots and DobbyOrphans each read of a run's records, locks and pair.

package battencli

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// dobbyFlowAlphaEntry is the board entry of the run alpha, a draft.
	dobbyFlowAlphaEntry = `{"id":0,"slug":"alpha","title":"S","kind":"task","labels":["bug"],"status":"draft"}`
	// dobbyFlowOwnedByRegisteredMachine are the board's members naming another registered machine as the prime's owner.
	dobbyFlowOwnedByRegisteredMachine = `"prime_owner":"other-machine","machines":{"0123456789abcdef0123456789abcdef":{"name":"other-machine"}},`
	// dobbyFlowRunningStatus is the status of a run in the middle of its Run-Shed row.
	dobbyFlowRunningStatus = `{"state":"running","current_producer":"Run-Shed"}`
)

func TestDobby_ReadsEveryRunStateTheHubHoldsOverOneHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyRegistered(t, &threePairHub)

	// The steps share one hub, so they do not run in parallel, and each step leaves the hub clean for the next.
	t.Run("DobbyRunsReadsTheRunsFilesLocksAndMarks", func(t *testing.T) { dobbyFlowReadsRunRows(t, h) })
	t.Run("DobbyRunsStartsThePusherOfOnlyAPairThisMachineOwns", func(t *testing.T) { dobbyFlowPusherRows(t, h) })
	t.Run("ViewReaderDrawsALiveDobbysRunsFromItsListing", func(t *testing.T) { dobbyFlowViewReader(t, h) })
	t.Run("HubSlotsCountsTheOtherDobbiesRuns", func(t *testing.T) { dobbyFlowHubSlotRows(t, h) })
	t.Run("DobbyRunsReadsWhatARunsSlotRestsOnAndWhetherItTakesOne", func(t *testing.T) { dobbyFlowParkedSlotRounds(t, h) })
	t.Run("DobbyOrphansListsOnlyAPairNoBoardEntryAndNoRunDirectoryNames", func(t *testing.T) { dobbyFlowOrphanRows(t, h) })
}

// dobbyFlowReadsRunRows reads the run alpha under each state a reading of DobbyRuns tells apart.
// Each row's cleanup removes the records and locks it writes.
func dobbyFlowReadsRunRows(t *testing.T, h *hubforge.Hub) {
	const history = `"error":"waits on the child","history":[{"producer":"Seed-Child","outcome":"done"},{"producer":"Run-Shed","outcome":"stuck","repeats":2}]`
	const running = `{"state":"running","current_producer":"Run-Shed",` + history + `}`
	const keptCancel = `{"state":"cancelled","current_producer":"Run-Shed",` + history + `,"cancel":{"started_at":"2026-11-15T09:00:00Z",` +
		`"machine":"other-machine","remove":false,"finish":{"ended_at":"2026-11-15T09:30:00Z","remove":false}}}`
	const adoptHold = `"holds":[{"kind":"adopt","machine":"other-machine","at":"2026-11-17T09:00:00Z","subjects":[]}],`

	// reading is the part of a run's view a row compares.
	type reading struct {
		pairKept       bool
		keptSince      string
		handOverMarked bool
		ownedElsewhere bool
		boltHeld       bool
		historyLen     int
		lastRepeats    int
		reason         string
		waiting        bool
		waitDied       bool
		waitProducer   string
		covered        bool
		pausedSince    string
		pauseHold      bool
	}
	// told returns change with the history and reason every status carries.
	told := func(change reading) reading {
		change.historyLen, change.lastRepeats, change.reason = 2, 2, "waits on the child"
		return change
	}
	tests := []struct {
		name     string
		status   string
		members  string
		markMade bool
		// takenBack puts a takeover entry of this machine, later than the mark, into the run's status on origin.
		takenBack bool
		// livePause writes a live pause entry of the run's own scope with a hold reason into the pause record.
		livePause bool
		// waitAt, when set, is the row of a wait record batten's driver left in the prime.
		// driverHeld holds that driver's lock.
		waitAt     string
		driverHeld bool
		// pairStatus and pairWaitAt are the status and wait record of the child run in the pair, whose driver lock is held.
		pairStatus string
		pairWaitAt string
		want       reading
	}{
		{name: "PairWaitRecordUnderItsDriverReadsWaiting", status: running, pairWaitAt: "Finalize",
			want: told(reading{waiting: true, waitProducer: "Finalize"})},
		{name: "PairFailedOnTheNetworkWithNoRecordYetReadsWaiting", status: running,
			pairStatus: `{"state":"failed","current_producer":"PR-Review","transient":"git-transport"}`,
			want:       told(reading{waiting: true, waitProducer: "PR-Review"})},
		{name: "BattenRunWaitingUnderItsDriverReadsWaiting", status: running, waitAt: "Land", driverHeld: true,
			want: told(reading{waiting: true, waitProducer: "Land"})},
		{name: "BattenWaitRecordWithNoDriverReadsDied", status: running, waitAt: "Land",
			want: told(reading{waitDied: true, waitProducer: "Land"})},
		{name: "RunningRunWithNoneOfThemReadsNone", status: running, want: told(reading{})},
		{name: "CancelledWithKeepAndFinishReadsKeptSinceTheFinish", status: keptCancel,
			want: told(reading{pairKept: true, keptSince: "2026-11-15T09:30:00Z"})},
		{name: "HandedOverRunOwnedByAnotherRegisteredMachineReadsMarkedAndElsewhere", status: running, members: dobbyFlowOwnedByRegisteredMachine, markMade: true,
			want: told(reading{handOverMarked: true, ownedElsewhere: true})},
		{name: "RunTakenBackSinceItsMarkReadsUnmarked", status: running, markMade: true, takenBack: true, want: told(reading{})},
		{name: "RunUnderABoltHoldReadsHeld", status: running, members: adoptHold,
			want: told(reading{boltHeld: true})},
		{name: "RunCoveredByALivePauseWithAHoldReadsCoveredSincePausedWithTheHold", status: running, livePause: true,
			want: told(reading{covered: true, pausedSince: "2026-11-16T08:00:00Z", pauseHold: true})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dobbyFlowForgetRunAtCleanup(t, h, "alpha")
			dobbyFlowWriteRun(t, h, "alpha", tt.status)
			writeHubBoard(t, h, `{"version":1,`+tt.members+`"entries":[`+dobbyFlowAlphaEntry+`]}`)
			if tt.markMade {
				dobbyFlowWriteHandOverMark(t, h, "alpha")
			}
			if tt.takenBack {
				dobbyFlowTakeBack(t, h, "alpha")
			}
			if tt.waitAt != "" {
				recordPath := shedrun.DriveWaitRecord(h.Location, "alpha")
				if err := state.WriteJSON(recordPath, recordPath+".lock", sheddriver.DriveWait{Producer: tt.waitAt, Class: "git-transport"}); err != nil {
					t.Fatalf("write the wait record: %v", err)
				}
			}
			if tt.driverHeld {
				holdLock(t, shedrun.DriverLock(h.Location, "alpha"))
			}
			if tt.pairStatus != "" || tt.pairWaitAt != "" {
				pair := dobbyFlowPair(t, h, "alpha")
				if tt.pairStatus != "" {
					filekit.Write(t, shedrun.StatusFile(pair, shedrun.SelfRunID), tt.pairStatus)
				}
				if tt.pairWaitAt != "" {
					recordPath := shedrun.DriveWaitRecord(pair, shedrun.SelfRunID)
					if err := state.WriteJSON(recordPath, recordPath+".lock", sheddriver.DriveWait{Producer: tt.pairWaitAt, Class: "git-transport"}); err != nil {
						t.Fatalf("write the pair's wait record: %v", err)
					}
				}
				holdLock(t, shedrun.DriverLock(pair, shedrun.SelfRunID))
			}

			pausePath := filepath.Join(t.TempDir(), "pause.json")
			if tt.livePause {
				pausedAt := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
				_, err := pauserecord.Update(pausePath, pausedAt, func(r *pauserecord.Record) error {
					r.Live = append(r.Live, pauserecord.Entry{Scope: "alpha", PausedAt: pausedAt, HoldReason: "waits on review"})
					return nil
				})
				if err != nil {
					t.Fatalf("write the pause record: %v", err)
				}
			}

			views, err := DobbyRuns(h.Location, dobbyengine.Geometry{BoardDir: h.BoardDir()}, NewDobbyParents(h.Location), pausePath, runpusher.StartIfAhead)

			if err != nil {
				t.Fatalf("DobbyRuns() error = %v; want nil", err)
			}
			if len(views) != 1 || views[0].Slug != "alpha" {
				t.Fatalf("DobbyRuns() = %+v; want the run alpha alone", views)
			}
			got := reading{pairKept: views[0].PairKept, handOverMarked: views[0].HandOverMarked, ownedElsewhere: views[0].OwnedElsewhere, boltHeld: views[0].BoltHeld,
				historyLen: views[0].HistoryLen, lastRepeats: views[0].LastRepeats, reason: views[0].Error,
				waiting: views[0].Waiting, waitDied: views[0].WaitDied, waitProducer: views[0].WaitProducer,
				covered: views[0].Covered, pauseHold: views[0].PauseHold}
			if !views[0].KeptSince.IsZero() {
				got.keptSince = views[0].KeptSince.UTC().Format(time.RFC3339)
			}
			if !views[0].PausedSince.IsZero() {
				got.pausedSince = views[0].PausedSince.UTC().Format(time.RFC3339)
			}
			if got != tt.want {
				t.Errorf("DobbyRuns() reading = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// dobbyFlowPusherRows asks for the pusher of the run alpha's pair under each owner a listing reads.
// A read-only listing lists the owned run and acts on none, and keeps a stale hand-over mark.
func dobbyFlowPusherRows(t *testing.T, h *hubforge.Hub) {
	tests := []struct {
		name     string
		members  string
		markMade bool
		// takenBack puts a takeover entry of this machine, later than the mark, into the run's status on origin.
		takenBack bool
		// readOnly lists the run through readDobbyRuns, which takes no pusher.
		readOnly bool
		want     []string
	}{
		{name: "RunOwnedHereStartsThePusherOfItsPair", want: []string{"alpha/alpha"}},
		{name: "ReadOnlyListingOfARunOwnedHereStartsNone", readOnly: true},
		{name: "RunOwnedByAnotherMachineStartsNone", members: dobbyFlowOwnedByRegisteredMachine, markMade: true},
		{name: "ReadOnlyListingOfARunTakenBackKeepsItsMark", markMade: true, takenBack: true, readOnly: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dobbyFlowForgetRunAtCleanup(t, h, "alpha")
			dobbyFlowWriteRun(t, h, "alpha", dobbyFlowRunningStatus)
			writeHubBoard(t, h, `{"version":1,`+tt.members+`"entries":[`+dobbyFlowAlphaEntry+`]}`)
			if tt.markMade {
				dobbyFlowWriteHandOverMark(t, h, "alpha")
			}
			if tt.takenBack {
				dobbyFlowTakeBack(t, h, "alpha")
			}
			var started []string
			start := func(target runpusher.Target) (bool, error) {
				started = append(started, target.Location.WorktreeName+"/"+target.Slug)
				return false, nil
			}

			geom, pausePath := dobbyengine.Geometry{BoardDir: h.BoardDir()}, filepath.Join(t.TempDir(), "pause.json")

			var views []dobbyengine.RunView
			var err error
			if tt.readOnly {
				views, err = readDobbyRuns(h.Location, geom, NewDobbyParents(h.Location), pausePath)
			} else {
				views, err = DobbyRuns(h.Location, geom, NewDobbyParents(h.Location), pausePath, start)
			}

			if err != nil {
				t.Fatalf("listing the runs error = %v; want nil", err)
			}
			if len(views) != 1 || views[0].Slug != "alpha" {
				t.Fatalf("listed runs = %+v; want the run alpha alone", views)
			}
			if want := tt.markMade && !tt.takenBack; views[0].HandOverMarked != want {
				t.Errorf("HandOverMarked = %v; want %v", views[0].HandOverMarked, want)
			}
			if !slices.Equal(started, tt.want) {
				t.Errorf("pushers asked for = %q; want %q", started, tt.want)
			}
			if _, marked, err := fabricengine.ReadHandOverMark(h.Path, "alpha"); err != nil || marked != tt.markMade {
				t.Errorf("ReadHandOverMark() after the listing = found %v, %v; want found %v", marked, err, tt.markMade)
			}
		})
	}
}

// dobbyFlowViewReader reads the prime's dobby's runs over one listing record.
// The record names a run no run file holds, so only a read that draws from the record shows it,
// and a read that falls back to the run files shows the one run file the hub holds.
// Each view names which of the two it listed from, and a drawn one the record's write time.
func dobbyFlowViewReader(t *testing.T, h *hubforge.Hub) {
	const dobbyPID, dobbyTicks = 4242, "ticks-1"
	dobbyFlowForgetRunAtCleanup(t, h, "alpha")
	t.Cleanup(func() {
		if err := os.RemoveAll(shedrun.ScratchDir(h.Location, "listed-only")); err != nil {
			t.Errorf("RemoveAll(the scratch directory of listed-only) = %v; want nil", err)
		}
	})
	dobbyFlowWriteRun(t, h, "alpha", dobbyFlowRunningStatus)
	writeHubBoard(t, h, `{"version":1,"entries":[`+dobbyFlowAlphaEntry+`]}`)
	geom, err := hubgeom.DobbyGeometry(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry() error = %v; want nil", err)
	}
	if err := dobbyengine.UpdateState(geom.StatePath, func(s *dobbyengine.State) error {
		s.PID, s.StartTicks = dobbyPID, dobbyTicks
		return nil
	}); err != nil {
		t.Fatalf("write the state record: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Remove(geom.StatePath); err != nil && !os.IsNotExist(err) {
			t.Errorf("Remove(the dobby state record) = %v; want nil", err)
		}
	})
	listed := dobbyengine.RunView{
		Slug: "listed-only", State: "running", Producer: "Plan",
		Verdict: runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonPushOwed, PushOwedError: "dial tcp: i/o timeout"},
	}
	writtenAt := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	writeListing := func(pid int, ticks string) {
		t.Helper()
		listing := dobbyengine.Listing{PID: pid, StartTicks: ticks, WrittenAt: writtenAt, Runs: []dobbyengine.RunView{listed}}
		if err := state.WriteJSON(geom.ListingPath, geom.ListingPath+".lock", listing); err != nil {
			t.Fatalf("write the listing record: %v", err)
		}
	}
	writeListing(dobbyPID, dobbyTicks)
	reader, err := NewDobbyViewReader(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("NewDobbyViewReader() error = %v; want nil", err)
	}
	readSlugs := func() []string {
		t.Helper()
		view, err := reader.Read(time.Now())
		if err != nil {
			t.Fatalf("Read() error = %v; want nil", err)
		}
		if view.RunsFrom != dobbyengine.RunsFromBuilt || !view.RunsListedAt.IsZero() {
			t.Errorf("Read() over the run files lists from %q at %v; want %q at the zero time", view.RunsFrom, view.RunsListedAt, dobbyengine.RunsFromBuilt)
		}
		var slugs []string
		for _, run := range view.Runs {
			slugs = append(slugs, run.Slug)
		}
		return slugs
	}
	wantFromFiles := []string{"alpha"}

	if got := readSlugs(); !slices.Equal(got, wantFromFiles) {
		t.Errorf("Read() runs of a dobby that is not live = %q; want %q, read from the run files", got, wantFromFiles)
	}

	held, err := lock.AcquireWriteLock(geom.LockPath)
	if err != nil {
		t.Fatalf("hold the dobby's lock: %v", err)
	}
	t.Cleanup(func() { _ = held.Release() })
	driverLockPath := shedrun.DriverLock(h.Location, "listed-only")
	if err := os.MkdirAll(filepath.Dir(driverLockPath), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(driverLockPath), err)
	}
	driverHeld, err := lock.AcquireWriteLock(driverLockPath)
	if err != nil {
		t.Fatalf("hold the driver lock of the listed run: %v", err)
	}
	t.Cleanup(func() { _ = driverHeld.Release() })
	want := []dobbyengine.ViewRun{{Slug: "listed-only", State: "running", Producer: "Plan", PassInFlight: true, PushOwed: true, PushOwedError: "dial tcp: i/o timeout"}}
	view, err := reader.Read(time.Now())
	if err != nil {
		t.Fatalf("Read() error = %v; want nil", err)
	}
	if diff := cmp.Diff(want, view.Runs); diff != "" {
		t.Errorf("Read() runs of a live dobby mismatch (-want +got):\n%s", diff)
	}
	if view.RunsFrom != dobbyengine.RunsFromSaved || !view.RunsListedAt.Equal(writtenAt) {
		t.Errorf("Read() of a live dobby lists from %q at %v; want %q at %v", view.RunsFrom, view.RunsListedAt, dobbyengine.RunsFromSaved, writtenAt)
	}

	// The overview's view draws a listing that looks unchanged from its last read until the refresh is due.
	heldView, start := &heldDobbyView{reader: reader}, time.Now()
	checkHeld := func(after time.Duration, want string) {
		t.Helper()
		view, err := heldView.read(start.Add(after))
		if err != nil || len(view.Runs) != 1 || view.Runs[0].Slug != want {
			t.Errorf("held view %v after the first read = %+v, %v; want the one run %s", after, view.Runs, err, want)
		}
	}
	checkHeld(0, "listed-only")
	listedAs, err := os.Stat(geom.ListingPath)
	if err != nil {
		t.Fatalf("Stat(the listing record) = %v; want nil", err)
	}
	listed.Slug = "listed-next"
	writeListing(dobbyPID, dobbyTicks)
	if err := os.Chtimes(geom.ListingPath, listedAs.ModTime(), listedAs.ModTime()); err != nil {
		t.Fatalf("Chtimes(the listing record) = %v; want nil", err)
	}
	checkHeld(overviewRefresh-time.Second, "listed-only")
	checkHeld(overviewRefresh, "listed-next")
	listed.Slug = "listed-only"
	writeListing(dobbyPID, dobbyTicks)
	checkHeld(overviewRefresh+time.Second, "listed-only")

	reader.IgnoreSavedListing()
	if got := readSlugs(); !slices.Equal(got, wantFromFiles) {
		t.Errorf("Read() runs of a live dobby by a reader that ignores its listing = %q; want %q, read from the run files", got, wantFromFiles)
	}
	reader, err = NewDobbyViewReader(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("NewDobbyViewReader() error = %v; want nil", err)
	}

	writeListing(dobbyPID+1, dobbyTicks)
	if got := readSlugs(); !slices.Equal(got, wantFromFiles) {
		t.Errorf("Read() runs of a live dobby over a listing another process wrote = %q; want %q, read from the run files", got, wantFromFiles)
	}
	writeListing(dobbyPID, "ticks-0")
	if got := readSlugs(); !slices.Equal(got, wantFromFiles) {
		t.Errorf("Read() runs of a live dobby over a listing an earlier start wrote = %q; want %q, read from the run files", got, wantFromFiles)
	}
	if err := os.WriteFile(geom.ListingPath, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write %s: %v", geom.ListingPath, err)
	}
	if got := readSlugs(); !slices.Equal(got, wantFromFiles) {
		t.Errorf("Read() runs of a live dobby over an undecodable listing = %q; want %q, read from the run files", got, wantFromFiles)
	}
	if err := os.Remove(geom.ListingPath); err != nil {
		t.Fatalf("remove the listing record: %v", err)
	}
	if got := readSlugs(); !slices.Equal(got, wantFromFiles) {
		t.Errorf("Read() runs of a live dobby with no listing = %q; want %q, read from the run files", got, wantFromFiles)
	}
}

// dobbyFlowHubSlotRows reads the hub's cap and the count of the other dobbies' runs, over the run alpha of each row.
// Every run is driven by the prime's dobby and read by the dobby of the beam a-beam.
// Each row's cleanup clears its park mark and puts back the beam.yaml it overwrote.
func dobbyFlowHubSlotRows(t *testing.T, h *hubforge.Hub) {
	const draft = `{"id":0,"slug":"alpha","title":"S","kind":"task","status":"draft"}`
	tests := []struct {
		name string
		// entries are the board's entries.
		entries string
		// otherHubs is the board's record of the other hubs' entries, empty for none.
		otherHubs string
		// primeLayer, when set, is the prime's own beam.yaml, the Bolt checkout's file.
		primeLayer string
		// parked commits a park mark in the run's pair, and childDriverHeld holds the pair's driver lock.
		parked, childDriverHeld bool
		// statusUnreadable makes the run's own status a directory.
		statusUnreadable bool
		want             dobbyengine.HubSlots
	}{
		{name: "AParkedRunWithADependencyPendingIsLeftOut", parked: true, childDriverHeld: true,
			entries: `{"id":0,"slug":"dep","title":"D","kind":"task","status":"draft"},` +
				`{"id":1,"slug":"alpha","title":"S","kind":"task","status":"draft","depends_on":["dep"]}`,
			want: dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "AParkedRunWhoseWaitOnAnotherHubIsRecordedDoneCounts", parked: true, childDriverHeld: true,
			entries:   `{"id":0,"slug":"alpha","title":"S","kind":"task","status":"draft","depends_on":["ten:landed"]}`,
			otherHubs: `"ten:landed":{"handle":"T3","state":"done"}`,
			want:      dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
		{name: "AParkedRunNothingResumesIsLeftOut", parked: true, entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8}},
		{name: "AParkedRunWhoseChildDriverLockIsHeldCounts", parked: true, childDriverHeld: true, entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
		{name: "AnotherDobbysRunCounts", entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
		{name: "AnotherDobbysRunWhoseStatusDoesNotReadCounts", statusUnreadable: true, entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 8, OtherRuns: 1}},
		{name: "TheBoltFileSetsTheCap", primeLayer: "hub_max_runs: 5\n", entries: draft,
			want: dobbyengine.HubSlots{MaxRuns: 5, OtherRuns: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dobbyFlowForgetRunAtCleanup(t, h, "alpha")
			dobbyFlowWriteRun(t, h, "alpha", dobbyFlowRunningStatus)
			if tt.statusUnreadable {
				dobbyFlowMakeStatusUnreadable(t, h, "alpha")
			}
			if tt.primeLayer != "" {
				layerPath := configengine.ConfigFile(h.BoardDir(), "beam")
				seeded, err := os.ReadFile(layerPath)
				if err != nil {
					t.Fatalf("read %s: %v", layerPath, err)
				}
				filekit.Write(t, layerPath, tt.primeLayer)
				t.Cleanup(func() { filekit.Write(t, layerPath, string(seeded)) })
			}
			writeHubBoard(t, h, `{"version":1,"foreign_waits":{`+tt.otherHubs+`},"entries":[`+tt.entries+`]}`)
			pair := dobbyFlowPair(t, h, "alpha")
			if tt.parked {
				// A park mark is read only for a pair whose child run is running.
				filekit.Write(t, shedrun.StatusFile(pair, shedrun.SelfRunID), `{"state":"running","current_producer":"Dependency-Await"}`)
				dobbyFlowParkAtCleanup(t, pair)
			}
			if tt.childDriverHeld {
				holdLock(t, shedrun.DriverLock(pair, shedrun.SelfRunID))
			}

			got, err := HubSlots(h.Location, dobbyengine.Geometry{BoardDir: h.BoardDir(), Slug: "a-beam"}, NewDobbyParents(h.Location))

			if err != nil {
				t.Fatalf("HubSlots() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("HubSlots() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// dobbyFlowParkedSlotRounds reads what a parked run's slot and a running run's child rest on.
// It reads a pending dependency off the entry's current depends_on.
// It reads the child driver lock of a parked run only.
// It reads a running run's child as driving under its held driver lock, or under the run lock a step holds.
// That holds only while no parent lock record names its run and its batten-watched marker is in step.
// It reads a run on a detached HEAD as listed, and as set aside when no landing's marker stands.
// It reads no code tip wait for a landing's run whose marked branch holds a tip that origin lacks.
// It reads a run whose child status does not read as set aside, and one whose own status does not read as unread.
// A parked run whose driver lock does not read takes a slot, and another failed read hides no held driver lock.
func dobbyFlowParkedSlotRounds(t *testing.T, h *hubforge.Hub) {
	// reading is the part of a run's view a round compares.
	// takesSlot is whether the run alone holds the next task back under a beam.max_runs of one.
	// namesRemoved is whether the run's refusal says that it waits on the removed project gone.
	type reading struct {
		parked, dependencyPending, childDriverLockHeld, childDriving, unread, setAside, codeTipWait, takesSlot, namesRemoved bool
	}
	// role is the state a round sets one run up in, and the reading it wants of that run.
	type role struct {
		parked          bool
		childDriverHeld bool
		// childRunHeld holds the child's run lock, as a step of the child does.
		childRunHeld bool
		// lockNamed writes a parent lock record naming the run's child.
		lockNamed bool
		// staleMarker writes a batten-watched marker no orch strand accounts for.
		staleMarker bool
		// recipeUnreadable makes the run's child-recipe record a directory, so the run does not read.
		recipeUnreadable bool
		// childStatusUnreadable makes the child's status a directory, so the run cannot be judged.
		childStatusUnreadable bool
		// statusUnreadable makes the run's own status a directory.
		statusUnreadable bool
		// unreadableLock, when set, names the lock file of the run that is made a directory.
		unreadableLock func(prime, pair *lymcwd.Location) string
		// detached puts the pair on a detached HEAD that lacks the code tip the run's last transition names.
		// marked leaves the marker a landing writes beside it.
		detached, marked bool
		// unpushedTip commits on the pair's code branch before the detach, so origin lacks the tip the transition names.
		unpushedTip bool
		want        reading
	}
	rounds := []struct {
		name  string
		board string
		roles map[string]role
	}{
		{
			name: "ParkedRunsAndAWorkingRun",
			// The board holds the dependency as the entry's current depends_on, which the run's own records do not name.
			board: `{"version":1,"foreign_waits":{"ten:landed":{"handle":"T3","state":"done"}},"entries":[` +
				`{"id":0,"slug":"dep","title":"D","kind":"task","labels":["bug"],"status":"draft"},` +
				`{"id":1,"slug":"alpha","title":"W","kind":"task","labels":["bug"],"status":"running · Ahead-Await","depends_on":["dep"]},` +
				`{"id":2,"slug":"beta","title":"R","kind":"task","labels":["bug"],"status":"running · Ahead-Await","depends_on":["ten:landed"]},` +
				`{"id":3,"slug":"gamma","title":"K","kind":"task","labels":["bug"],"status":"running · Weaver"}]}`,
			roles: map[string]role{
				"alpha": {parked: true, childDriverHeld: true, want: reading{parked: true, dependencyPending: true, childDriverLockHeld: true}},
				"beta":  {parked: true, want: reading{parked: true}},
				"gamma": {childDriverHeld: true, want: reading{childDriving: true, takesSlot: true}},
			},
		},
		{
			name: "ParkedRunsWithALockThatDoesNotRead",
			board: `{"version":1,"entries":[` +
				`{"id":0,"slug":"alpha","title":"D","kind":"task","labels":["bug"],"status":"running · Ahead-Await"},` +
				`{"id":1,"slug":"beta","title":"C","kind":"task","labels":["bug"],"status":"running · Ahead-Await"},` +
				`{"id":2,"slug":"gamma","title":"L","kind":"task","labels":["bug"],"status":"running · Ahead-Await"}]}`,
			roles: map[string]role{
				"alpha": {parked: true, want: reading{parked: true, unread: true, takesSlot: true},
					unreadableLock: func(prime, _ *lymcwd.Location) string { return shedrun.DriverLock(prime, "alpha") }},
				"beta": {parked: true, want: reading{parked: true, unread: true, takesSlot: true},
					unreadableLock: func(_, pair *lymcwd.Location) string { return shedrun.DriverLock(pair, shedrun.SelfRunID) }},
				"gamma": {parked: true, childDriverHeld: true, want: reading{parked: true, childDriverLockHeld: true, unread: true, takesSlot: true},
					unreadableLock: func(prime, _ *lymcwd.Location) string { return shedrun.LoopLock(prime, "gamma") }},
			},
		},
		{
			name: "RunsBarredByALockRecordOrAMarkerAndAStepAtWork",
			board: `{"version":1,"entries":[` +
				`{"id":0,"slug":"alpha","title":"L","kind":"task","labels":["bug"],"status":"running · Weaver"},` +
				`{"id":1,"slug":"beta","title":"U","kind":"task","labels":["bug"],"status":"running · Weaver"},` +
				`{"id":2,"slug":"gamma","title":"S","kind":"task","labels":["bug"],"status":"running · Weaver"}]}`,
			roles: map[string]role{
				"alpha": {childDriverHeld: true, lockNamed: true, want: reading{takesSlot: true}},
				"beta":  {childDriverHeld: true, staleMarker: true, want: reading{takesSlot: true}},
				"gamma": {childRunHeld: true, want: reading{childDriving: true, takesSlot: true}},
			},
		},
		{
			name: "AParkedRunThatDoesNotReadAndWaitsOnADependency",
			board: `{"version":1,"entries":[` +
				`{"id":0,"slug":"dep","title":"D","kind":"task","labels":["bug"],"status":"draft"},` +
				`{"id":1,"slug":"alpha","title":"W","kind":"task","labels":["bug"],"status":"running · Ahead-Await","depends_on":["dep"]}]}`,
			roles: map[string]role{
				"alpha": {parked: true, childDriverHeld: true, recipeUnreadable: true,
					want: reading{parked: true, dependencyPending: true, childDriverLockHeld: true, unread: true}},
			},
		},
		{
			name: "AParkedRunThatWaitsOnARemovedProject",
			board: `{"version":1,"entries":[` +
				`{"id":0,"slug":"alpha","title":"W","kind":"task","labels":["bug"],"status":"running · Ahead-Await","depends_on":["gone"]}]}`,
			roles: map[string]role{
				"alpha": {parked: true, want: reading{parked: true, dependencyPending: true, namesRemoved: true}},
			},
		},
		{
			name: "RunsOnADetachedHeadStayListed",
			board: `{"version":1,"entries":[` +
				`{"id":0,"slug":"alpha","title":"L","kind":"task","labels":["bug"],"status":"landing · Finalize"},` +
				`{"id":1,"slug":"beta","title":"U","kind":"task","labels":["bug"],"status":"running · Weaver"},` +
				`{"id":2,"slug":"gamma","title":"O","kind":"task","labels":["bug"],"status":"landing · Finalize"}]}`,
			roles: map[string]role{
				"alpha": {childDriverHeld: true, detached: true, marked: true, want: reading{childDriving: true, takesSlot: true}},
				"beta":  {childDriverHeld: true, detached: true, want: reading{childDriving: true, setAside: true, takesSlot: true}},
				"gamma": {childDriverHeld: true, detached: true, marked: true, unpushedTip: true, want: reading{childDriving: true, takesSlot: true}},
			},
		},
		{
			name: "RunsWithAStatusThatDoesNotReadStayListed",
			board: `{"version":1,"entries":[` +
				`{"id":0,"slug":"alpha","title":"C","kind":"task","labels":["bug"],"status":"running · Weaver"},` +
				`{"id":1,"slug":"beta","title":"S","kind":"task","labels":["bug"],"status":"running · Weaver"}]}`,
			roles: map[string]role{
				"alpha": {childStatusUnreadable: true, want: reading{setAside: true, takesSlot: true}},
				"beta":  {statusUnreadable: true, want: reading{unread: true, takesSlot: true}},
			},
		},
	}
	noPusher := func(runpusher.Target) (bool, error) { return false, nil }
	takesSlot := func(run dobbyengine.RunView) bool {
		noStatus := ""
		view := dobbyengine.BuildView(dobbyengine.ViewInput{
			Worktree: "prime", Config: dobbyengine.Config{MaxRuns: 1}, Runs: []dobbyengine.RunView{run},
			Tasks:  []dobbyengine.TaskView{{Slug: "next", Kind: "task", Status: &noStatus, Parent: "prime"}},
			Covers: func(string) bool { return false },
		})
		return len(view.Waiting) == 1 && view.Waiting[0].AtMaxRuns
	}
	namesRemoved := func(run dobbyengine.RunView) bool {
		refusal := run.Verdict.Refusal(run.Slug, "the verb")
		return refusal != nil && strings.Contains(refusal.Error(), "waits on gone, which was removed from the board without landing")
	}
	for _, round := range rounds {
		t.Run(round.name, func(t *testing.T) {
			// The lock records are released last of the cleanups, after the held locks, the park marks and the run files.
			parentLocks := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(h.Path))}
			t.Cleanup(func() {
				if _, err := parentLocks.ReleaseAll(); err != nil {
					t.Errorf("release the parent lock records: %v", err)
				}
			})
			writeHubBoard(t, h, round.board)
			for slug, run := range round.roles {
				dobbyFlowForgetRunAtCleanup(t, h, slug)
				pair := dobbyFlowPair(t, h, slug)
				dobbyFlowWriteRun(t, h, slug, dobbyFlowRunningStatus)
				if run.statusUnreadable {
					dobbyFlowMakeStatusUnreadable(t, h, slug)
				}
				if childStatus := shedrun.StatusFile(pair, shedrun.SelfRunID); run.childStatusUnreadable {
					if err := os.MkdirAll(childStatus, 0o755); err != nil {
						t.Fatalf("MkdirAll(the child status) = %v; want nil", err)
					}
				} else {
					filekit.Write(t, childStatus, `{"state":"running","current_producer":"Ahead-Await"}`)
				}
				if run.unpushedTip {
					code := pair.WorktreePath()
					pushed := gitkit.RevParse(t, code, "HEAD")
					gitkit.Git(t, code, "commit", "--allow-empty", "-m", "a tip not pushed yet")
					t.Cleanup(func() { gitkit.Git(t, code, "reset", "--hard", pushed) })
				}
				if run.detached {
					dobbyFlowDetach(t, h, slug, run.marked)
				}
				if run.childDriverHeld {
					holdLock(t, shedrun.DriverLock(pair, shedrun.SelfRunID))
				}
				if run.childRunHeld {
					holdLock(t, shedrun.RunLock(pair, shedrun.SelfRunID))
				}
				if run.lockNamed {
					owner := parentlock.Owner{Slug: slug, Pair: pair.WorktreePath(), RunID: shedrun.SelfRunID, PID: os.Getpid()}
					if attempt, err := parentLocks.TryAcquire("main", owner); err != nil || !attempt.Granted {
						t.Fatalf("TryAcquire() = %+v, %v; want the parent lock granted", attempt, err)
					}
				}
				if run.staleMarker {
					marker := shedrun.BattenWatchedMarker(pair, shedrun.SelfRunID)
					filekit.Write(t, marker, string(shedrun.BattenWatchedContent(shedrun.BattenWatch{PID: 4242, ScratchDir: BattenDir(h.Location, slug), Producer: battenrecipe.NameRunShed})))
				}
				if run.parked {
					dobbyFlowParkAtCleanup(t, pair)
				}
				if run.recipeUnreadable {
					if err := os.MkdirAll(shedrun.ChildRecipeFile(h.Location, slug), 0o755); err != nil {
						t.Fatalf("MkdirAll(the child recipe) = %v; want nil", err)
					}
				}
				if run.unreadableLock != nil {
					path := run.unreadableLock(h.Location, pair)
					if err := os.RemoveAll(path); err != nil {
						t.Fatalf("RemoveAll(%q) = %v; want nil", path, err)
					}
					if err := os.MkdirAll(path, 0o755); err != nil {
						t.Fatalf("MkdirAll(%q) = %v; want nil", path, err)
					}
					t.Cleanup(func() {
						if err := os.RemoveAll(path); err != nil {
							t.Errorf("RemoveAll(%q) = %v; want nil", path, err)
						}
					})
				}
			}

			views, err := DobbyRuns(h.Location, dobbyengine.Geometry{BoardDir: h.BoardDir()}, NewDobbyParents(h.Location), filepath.Join(t.TempDir(), "pause.json"), noPusher)

			if err != nil {
				t.Fatalf("DobbyRuns() error = %v; want nil", err)
			}
			got := map[string]reading{}
			for _, view := range views {
				got[view.Slug] = reading{view.Run == runfsm.Parked, view.DependencyPending, view.ChildDriverLockHeld, view.ChildDriving, view.Unread != "", view.SetAside != "", view.Verdict.Reason == runfsm.ReasonCodeTip, takesSlot(view), namesRemoved(view)}
			}
			want := map[string]reading{}
			for slug, run := range round.roles {
				want[slug] = run.want
			}
			if !maps.Equal(got, want) {
				t.Errorf("DobbyRuns() readings = %+v; want %+v", got, want)
			}
		})
	}
}

// dobbyFlowOrphanRows lists the orphan pairs of the hub.
// Alpha has a board entry and beta a run directory, so gamma, which neither names, is the one listed.
// h must hold no run directory for gamma when it is passed in.
func dobbyFlowOrphanRows(t *testing.T, h *hubforge.Hub) {
	// Claude Code makes an isolated subagent's worktree on a branch of its own; it is no pair.
	gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "-b", "worktree-agent-1", filepath.Join(h.PrimeWorktree(), ".claude", "worktrees", "agent-1"))
	writeHubBoard(t, h, `{"version":1,"entries":[`+dobbyFlowAlphaEntry+`]}`)
	if err := os.MkdirAll(shedrun.RunDir(h.Location, "beta"), 0o755); err != nil {
		t.Fatalf("create the run directory: %v", err)
	}
	tests := []struct {
		name            string
		registerProcess bool
		wantProcessLive bool
	}{
		{"NoProcessRegistered", false, false},
		{"ProcessRegisteredUnderTheSlug", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.registerProcess {
				if err := runproc.Register(fabriclayout.RunProcDir(h.Path), "gamma", runproc.SelfRecord(runproc.RoleBatten)); err != nil {
					t.Fatalf("register a process under the orphan: %v", err)
				}
			}

			got, err := DobbyOrphans(h.Location, h.BoardDir())

			if err != nil {
				t.Fatalf("DobbyOrphans() error = %v; want nil", err)
			}
			if len(got) != 1 || got[0].Slug != "gamma" {
				t.Fatalf("DobbyOrphans() = %+v; want the pair named gamma alone", got)
			}
			if got[0].LastCommit.IsZero() {
				t.Error("DobbyOrphans() LastCommit = the zero time; want the newer tip's commit time")
			}
			if got[0].ProcessLive != tt.wantProcessLive {
				t.Errorf("DobbyOrphans() ProcessLive = %v; want %v", got[0].ProcessLive, tt.wantProcessLive)
			}
		})
	}
}
