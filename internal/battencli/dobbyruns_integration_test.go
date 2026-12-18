// dobbyruns_integration_test.go pins what DobbyRuns reads of a run:
// its history, reason, kept cancel, hand-over mark, owner, Bolt hold, pause hold, network wait, park and driving child.
// It also pins where DobbyViewReader takes the runs from, and that the view names it:
// a live dobby's listing record while the live dobby wrote it and the reader does not ignore it, else the run files.
// Each case runs its statuses and board over its own hubforge hub.

package battencli

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDobbyRuns_ReadsTheKeptCancelTheHandOverMarkTheOwnerAndTheBoltHold(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const history = `"error":"waits on the child","history":[{"producer":"Seed-Child","outcome":"done"},{"producer":"Run-Shed","outcome":"stuck","repeats":2}]`
	const running = `{"state":"running","current_producer":"Run-Shed",` + history + `}`
	const keptCancel = `{"state":"cancelled","current_producer":"Run-Shed",` + history + `,"cancel":{"started_at":"2026-11-15T09:00:00Z",` +
		`"machine":"other-machine","remove":false,"finish":{"ended_at":"2026-11-15T09:30:00Z","remove":false}}}`
	const entry = `{"id":0,"slug":"subject","title":"S","kind":"task","labels":["bug"],"status":"draft"}`
	const ownedByRegisteredMachine = `"prime_owner":"other-machine","machines":{"0123456789abcdef0123456789abcdef":{"name":"other-machine"}},`
	const adoptHold = `"holds":[{"kind":"adopt","machine":"other-machine","at":"2026-11-17T09:00:00Z","subjects":[]}],`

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
	// told is the history and reason every status carries, with change applied.
	told := func(change reading) reading {
		change.historyLen, change.lastRepeats, change.reason = 2, 2, "waits on the child"
		return change
	}
	tests := []struct {
		name     string
		status   string
		members  string
		markMade bool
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
		{name: "HandedOverRunOwnedByAnotherRegisteredMachineReadsMarkedAndElsewhere", status: running, members: ownedByRegisteredMachine, markMade: true,
			want: told(reading{handOverMarked: true, ownedElsewhere: true})},
		{name: "RunUnderABoltHoldReadsHeld", status: running, members: adoptHold,
			want: told(reading{boltHeld: true})},
		{name: "RunCoveredByALivePauseWithAHoldReadsCoveredSincePausedWithTheHold", status: running, livePause: true,
			want: told(reading{covered: true, pausedSince: "2026-11-16T08:00:00Z", pauseHold: true})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := copyRegistered(t, &subjectHub)
			for path, content := range map[string]string{shedrun.SeedFile(h.Location, "subject"): `{"recipe":"batten","driver":"go"}`, shedrun.StatusFile(h.Location, "subject"): tt.status} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create %s: %v", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			writeHubBoard(t, h, `{"version":1,`+tt.members+`"entries":[`+entry+`]}`)
			if tt.markMade {
				mark := fabriclayout.HandOverMark{Machine: "other-machine", At: "2026-11-15T09:00:00Z", Written: time.Date(2026, 11, 15, 9, 5, 0, 0, time.UTC)}
				if err := fabricengine.WriteHandOverMark(h.Path, "subject", mark); err != nil {
					t.Fatalf("write the hand-over mark: %v", err)
				}
			}
			if tt.waitAt != "" {
				recordPath := shedrun.DriveWaitRecord(h.Location, "subject")
				if err := state.WriteJSON(recordPath, recordPath+".lock", sheddriver.DriveWait{Producer: tt.waitAt, Class: "git-transport"}); err != nil {
					t.Fatalf("write the wait record: %v", err)
				}
			}
			if tt.driverHeld {
				holdLock(t, shedrun.DriverLock(h.Location, "subject"))
			}
			if tt.pairStatus != "" || tt.pairWaitAt != "" {
				pair, err := lymcwd.NamedWorktree(h.Path, "subject")
				if err != nil {
					t.Fatalf("resolve the pair: %v", err)
				}
				if tt.pairStatus != "" {
					statusPath := shedrun.StatusFile(pair, shedrun.SelfRunID)
					if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
						t.Fatalf("create %s: %v", filepath.Dir(statusPath), err)
					}
					if err := os.WriteFile(statusPath, []byte(tt.pairStatus), 0o644); err != nil {
						t.Fatalf("write %s: %v", statusPath, err)
					}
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
					r.Live = append(r.Live, pauserecord.Entry{Scope: "subject", PausedAt: pausedAt, HoldReason: "waits on review"})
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
			if len(views) != 1 || views[0].Slug != "subject" {
				t.Fatalf("DobbyRuns() = %+v; want the run subject alone", views)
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

// TestDobbyRuns_ReadsWhatAParkedRunsSlotRestsOn reads a pending dependency off the entry's current depends_on.
// It reads no slot for a parked run that waits on one.
// It reads the child driver lock of a parked run only.
// It reads a running run's child as driving under its held driver lock, or under the run lock an llm driver's step holds.
// That holds only while no parent lock record names its run and its batten-watched marker is in step.
func TestDobbyRuns_ReadsWhatAParkedRunsSlotRestsOn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	type reading struct {
		parked, dependencyPending, noSlot, childDriverLockHeld, childDriving bool
	}
	// working is the run whose pair the copied template already holds.
	const working = hubforge.TemplatePairSlug
	runs := []struct {
		slug            string
		parked          bool
		childDriverHeld bool
		// childRunHeld holds the child's run lock, as a step of its llm driver does.
		childRunHeld bool
		// lockNamed writes a parent lock record naming the run's child.
		lockNamed bool
		// staleMarker writes a batten-watched marker no orch strand accounts for.
		staleMarker bool
	}{
		{slug: "waiting", parked: true, childDriverHeld: true},
		{slug: "ready", parked: true},
		{slug: working, childDriverHeld: true},
		{slug: "landing", childDriverHeld: true, lockNamed: true},
		{slug: "unsynced", childDriverHeld: true, staleMarker: true},
		{slug: "stepping", childRunHeld: true},
	}
	h := copyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{working}})
	// The board holds the dependency as the entry's current depends_on, which the run's own records do not name.
	writeHubBoard(t, h, `{"version":1,"entries":[`+
		`{"id":0,"slug":"dep","title":"D","kind":"task","labels":["bug"],"status":"draft"},`+
		`{"id":1,"slug":"waiting","title":"W","kind":"task","labels":["bug"],"status":"running · Ahead-Await","depends_on":["dep"]},`+
		`{"id":2,"slug":"ready","title":"R","kind":"task","labels":["bug"],"status":"running · Ahead-Await"},`+
		`{"id":3,"slug":"`+working+`","title":"K","kind":"task","labels":["bug"],"status":"running · Webster"},`+
		`{"id":4,"slug":"landing","title":"L","kind":"task","labels":["bug"],"status":"running · Webster"},`+
		`{"id":5,"slug":"unsynced","title":"U","kind":"task","labels":["bug"],"status":"running · Webster"},`+
		`{"id":6,"slug":"stepping","title":"S","kind":"task","labels":["bug"],"status":"running · Webster"}]}`)
	for _, run := range runs {
		if run.slug != working {
			hubforge.AddPair(t, h, run.slug)
		}
		pair, err := lymcwd.NamedWorktree(h.Path, run.slug)
		if err != nil {
			t.Fatalf("resolve the pair: %v", err)
		}
		for path, content := range map[string]string{
			shedrun.SeedFile(h.Location, run.slug):      `{"recipe":"batten","driver":"go"}`,
			shedrun.StatusFile(h.Location, run.slug):    `{"state":"running","current_producer":"Run-Shed"}`,
			shedrun.StatusFile(pair, shedrun.SelfRunID): `{"state":"running","current_producer":"Ahead-Await"}`,
		} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("create %s: %v", filepath.Dir(path), err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
		}
		if run.childDriverHeld {
			holdLock(t, shedrun.DriverLock(pair, shedrun.SelfRunID))
		}
		if run.childRunHeld {
			holdLock(t, shedrun.RunLock(pair, shedrun.SelfRunID))
		}
		if run.lockNamed {
			store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(h.Path))}
			owner := parentlock.Owner{Slug: run.slug, Pair: pair.WorktreePath(), RunID: shedrun.SelfRunID, PID: os.Getpid()}
			if attempt, err := store.TryAcquire("main", owner); err != nil || !attempt.Granted {
				t.Fatalf("TryAcquire() = %+v, %v; want the parent lock granted", attempt, err)
			}
		}
		if run.staleMarker {
			marker := shedrun.BattenWatchedMarker(pair, shedrun.SelfRunID)
			if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
				t.Fatalf("create %s: %v", filepath.Dir(marker), err)
			}
			if err := os.WriteFile(marker, shedrun.BattenWatchedContent(4242, BattenDir(h.Location, run.slug), battenrecipe.NameRunShed), 0o644); err != nil {
				t.Fatalf("write %s: %v", marker, err)
			}
		}
		if !run.parked {
			continue
		}
		err = loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(pair), loomengine.PlanAheadRecordLockPath(pair),
			func(record loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
				record.Parked = loomshed.NameAheadAwait
				return record, nil
			})
		if err != nil {
			t.Fatalf("write the park mark: %v", err)
		}
		rel := loomengine.PlanAheadRecordRel()
		if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), pair, []string{rel}, "test: park the run", fabricengine.EnvSyncOptions()); err != nil {
			t.Fatalf("commit the park mark: %v", err)
		}
	}
	noPusher := func(runpusher.Target) (bool, error) { return false, nil }

	views, err := DobbyRuns(h.Location, dobbyengine.Geometry{BoardDir: h.BoardDir()}, NewDobbyParents(h.Location), filepath.Join(t.TempDir(), "pause.json"), noPusher)

	if err != nil {
		t.Fatalf("DobbyRuns() error = %v; want nil", err)
	}
	got := map[string]reading{}
	for _, view := range views {
		got[view.Slug] = reading{view.Run == runfsm.Parked, view.DependencyPending, view.NoSlot, view.ChildDriverLockHeld, view.ChildDriving}
	}
	want := map[string]reading{
		"waiting":  {parked: true, dependencyPending: true, noSlot: true, childDriverLockHeld: true},
		"ready":    {parked: true},
		working:    {childDriving: true},
		"landing":  {},
		"unsynced": {},
		"stepping": {childDriving: true},
	}
	if !maps.Equal(got, want) {
		t.Errorf("DobbyRuns() readings = %+v; want %+v", got, want)
	}
}

// TestDobbyRuns_StartsThePusherOfOnlyAPairThisMachineOwns asks for the pusher of an owned run's pair and of no other.
// A read-only listing lists the owned run and acts on none.
func TestDobbyRuns_StartsThePusherOfOnlyAPairThisMachineOwns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const entry = `{"id":0,"slug":"subject","title":"S","kind":"task","labels":["bug"],"status":"draft"}`
	const ownedByRegisteredMachine = `"prime_owner":"other-machine","machines":{"0123456789abcdef0123456789abcdef":{"name":"other-machine"}},`

	tests := []struct {
		name     string
		members  string
		markMade bool
		// readOnly lists the run through readDobbyRuns, which takes no pusher at all.
		readOnly bool
		want     []string
	}{
		{name: "RunOwnedHereStartsThePusherOfItsPair", want: []string{"subject/subject"}},
		{name: "ReadOnlyListingOfARunOwnedHereStartsNone", readOnly: true},
		{name: "RunOwnedByAnotherMachineStartsNone", members: ownedByRegisteredMachine, markMade: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := copyRegistered(t, &subjectHub)
			for path, content := range map[string]string{
				shedrun.SeedFile(h.Location, "subject"):   `{"recipe":"batten","driver":"go"}`,
				shedrun.StatusFile(h.Location, "subject"): `{"state":"running","current_producer":"Run-Shed"}`,
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create %s: %v", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			writeHubBoard(t, h, `{"version":1,`+tt.members+`"entries":[`+entry+`]}`)
			if tt.markMade {
				mark := fabriclayout.HandOverMark{Machine: "other-machine", At: "2026-11-15T09:00:00Z", Written: time.Date(2026, 11, 15, 9, 5, 0, 0, time.UTC)}
				if err := fabricengine.WriteHandOverMark(h.Path, "subject", mark); err != nil {
					t.Fatalf("write the hand-over mark: %v", err)
				}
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
			if len(views) != 1 || views[0].Slug != "subject" {
				t.Errorf("listed runs = %+v; want the run subject alone", views)
			}
			if !slices.Equal(started, tt.want) {
				t.Errorf("pushers asked for = %q; want %q", started, tt.want)
			}
		})
	}
}

// TestDobbyViewReader_DrawsALiveDobbysRunsFromItsListing reads the prime's dobby's runs over one listing record.
// The record names a run no run file holds, so only a read that draws from the record shows it,
// and a read that falls back to the run files shows the one run file the hub holds.
// Each view names which of the two it listed from, and a drawn one the record's write time.
func TestDobbyViewReader_DrawsALiveDobbysRunsFromItsListing(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const entry = `{"id":0,"slug":"subject","title":"S","kind":"task","labels":["bug"],"status":"draft"}`
	const dobbyPID, dobbyTicks = 4242, "ticks-1"
	h := copyRegistered(t, &subjectHub)
	for path, content := range map[string]string{
		shedrun.SeedFile(h.Location, "subject"):   `{"recipe":"batten","driver":"go"}`,
		shedrun.StatusFile(h.Location, "subject"): `{"state":"running","current_producer":"Run-Shed"}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	writeHubBoard(t, h, `{"version":1,"entries":[`+entry+`]}`)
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
	wantFromFiles := []string{"subject"}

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
