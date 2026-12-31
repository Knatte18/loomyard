// scheduler_test.go covers the farm's lease queue over a fake RAM root and clock.

package farmserve

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// fakeRoot is a RAM root gauge whose free space, size and caches the test sets.
// It is safe for concurrent reads; a test changes it only while no other goroutine uses it.
type fakeRoot struct {
	free, size int64
	freeErr    error
	// over says the caches are over their bound, until a trim or a live trim that brings them under it.
	over bool
	// pastMark says the caches are past their low mark, until a trim or a live trim.
	pastMark bool
	// liveTrimUnderBound says a live trim brings the caches under their bound; without it they stay over it.
	liveTrimUnderBound bool
	// trims counts the trims.
	trims int
	// liveTrims holds the moment each live trim kept what runs used since.
	liveTrims []time.Time
	// onTrim, when set, is called inside each trim, after the caches are no longer over their bound.
	onTrim func()
}

// pressure returns freeErr when it is set.
// Otherwise it returns a hold when the free space is under its floor beside active runs,
// or when the caches are over their bound, which also marks them past their low mark.
// With no hold, it returns whether the caches are past their low mark.
func (f *fakeRoot) pressure(active int) (rootPressure, error) {
	switch {
	case f.freeErr != nil:
		return rootPressure{}, f.freeErr
	case f.free < floorMB(f.size, active):
		return rootPressure{hold: "the free space is under its floor"}, nil
	case f.over:
		return rootPressure{hold: "the caches are over their bound", pastMark: true}, nil
	}
	return rootPressure{pastMark: f.pastMark}, nil
}

// trim counts a trim, takes the caches under their bound and their low mark, and then calls onTrim when it is set.
func (f *fakeRoot) trim(int64) {
	f.trims++
	f.over, f.pastMark = false, false
	if f.onTrim != nil {
		f.onTrim()
	}
}

// trimLive records since and takes the caches under their low mark,
// and under their bound too when liveTrimUnderBound is set.
func (f *fakeRoot) trimLive(since time.Time, _ int64) {
	f.liveTrims = append(f.liveTrims, since)
	f.pastMark = false
	if f.liveTrimUnderBound {
		f.over = false
	}
}

// inlineLiveTrims makes s run each live trim on the goroutine that starts it.
// A test then reads the live trim's effects once the call that started it returns.
func inlineLiveTrims(s *scheduler) *scheduler {
	s.background = func(trim func()) { trim() }
	return s
}

// freeMB returns free and freeErr.
func (f *fakeRoot) freeMB() (int64, error) { return f.free, f.freeErr }

// sizeMB returns size and freeErr.
func (f *fakeRoot) sizeMB() (int64, error) { return f.size, f.freeErr }

// answerLog records the answers of a scheduler in the order they came.
type answerLog struct{ answers []farmwire.LeaseAnswer }

// ask requests slots at priority as the run runID, for no peer.
func (l *answerLog) ask(s *scheduler, runID uint32, slots, priority int) {
	s.request("hub", farmwire.LeaseRequest{RunID: runID, Slots: slots, Priority: priority, ExpectedSeconds: 90}, l.take)
}

// take records answer.
func (l *answerLog) take(answer farmwire.LeaseAnswer) {
	l.answers = append(l.answers, answer)
}

// granted returns the run ids granted so far, in the order of the grants.
func (l *answerLog) granted() []uint32 {
	var ids []uint32
	for _, answer := range l.answers {
		if answer.Granted {
			ids = append(ids, answer.RunID)
		}
	}
	return ids
}

func TestScheduler(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	started := time.Unix(100, 0)
	clock := func() time.Time { return started }
	schedulerOf := func(slots int, free int64, freeErr error) *scheduler {
		return inlineLiveTrims(newScheduler(slots, &fakeRoot{free: free, size: 16384, freeErr: freeErr}, clock))
	}
	checkGrants := func(t *testing.T, log *answerLog, want ...uint32) {
		t.Helper()
		if got := log.granted(); !slices.Equal(got, want) {
			t.Errorf("granted runs = %v; want %v", got, want)
		}
	}

	for _, tt := range []struct {
		name  string
		facts pressureFacts
		// under says floorPressure decides the pressure; cachePressure decides it otherwise.
		under bool
		want  rootPressure
	}{
		{"FreeSpaceUnderTheFloorHolds", pressureFacts{freeMB: 4095, sizeMB: 32768}, true,
			rootPressure{hold: "the RAM root has 4095 MB free of 32768 MB, under its floor of 4096 MB", pastMark: true, shortMB: 1}},
		{"EachActiveRunRaisesTheFloor", pressureFacts{freeMB: 6000, sizeMB: 32768, active: 2}, true,
			rootPressure{hold: "the RAM root has 6000 MB free of 32768 MB, under its floor of 6144 MB", pastMark: true, shortMB: 144}},
		{"ActiveRunsRaiseTheFloorToHalfTheRootAtMost", pressureFacts{freeMB: 5000, sizeMB: 10000, active: 9}, false, rootPressure{}},
		{"WhatRunsOnDiskMayStillWriteRaisesTheFloor", pressureFacts{freeMB: 6000, sizeMB: 32768, promisedMB: 2000}, true,
			rootPressure{hold: "the RAM root has 6000 MB free of 32768 MB, under its floor of 6096 MB", pastMark: true, shortMB: 96}},
		{"CachesOverTheirBoundHold", pressureFacts{freeMB: 4096, heldMB: 101, boundMB: 100}, false,
			rootPressure{hold: "the caches hold 101 MB, over their bound of 100 MB", pastMark: true}},
		{"ADiskRootOverItsBoundHolds", pressureFacts{disk: true, freeMB: 90000, sizeMB: 100000, heldMB: 101, boundMB: 100}, false,
			rootPressure{hold: "the disk root holds 101 MB with the files of its runs, over its bound of 100 MB", pastMark: true}},
		{"CachesPastTheirLowMarkMarkALiveTrim", pressureFacts{freeMB: 8000, heldMB: 81, boundMB: 100}, false,
			rootPressure{pastMark: true}},
		{"CachesAtTheirLowMarkDoNotWeigh", pressureFacts{freeMB: 8000, heldMB: 80, boundMB: 100}, false, rootPressure{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, under := floorPressure(tt.facts)
			if under != tt.under {
				t.Fatalf("floorPressure(%+v) applies = %v; want %v", tt.facts, under, tt.under)
			}
			if !under {
				got = cachePressure(tt.facts)
			}
			if got != tt.want {
				t.Errorf("pressure of %+v = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}

	for _, tt := range []struct {
		facts tempFacts
		want  bool
	}{
		{tempFacts{freeMB: 5632, sizeMB: 16384}, true},
		{tempFacts{freeMB: 5631, sizeMB: 16384}, false},
		{tempFacts{freeMB: 7000, sizeMB: 16384, promisedMB: 1536}, false},
		{tempFacts{freeMB: 6000, sizeMB: 16384, active: 1}, false},
		// A root smaller than its floor never takes any.
		{tempFacts{freeMB: 64, sizeMB: 64}, false},
	} {
		if got := tempFits(tt.facts); got != tt.want {
			t.Errorf("tempFits(%+v) = %v; want %v", tt.facts, got, tt.want)
		}
	}

	held := measurement{pressure: rootPressure{hold: "full"}}
	for _, tt := range []struct {
		name  string
		facts weighFacts
		// wantRefusal is how the refusal starts, "" for none.
		wantHold, wantRefusal     string
		wantConsumed, wantChecked bool
	}{
		{"ATrimmingSchedulerKeepsItsHold", weighFacts{trimming: true, hold: "trim: x", trimmed: true}, "trim: x", "", false, false},
		{"AnUnreadableMeasurementRefuses", weighFacts{measured: measurement{err: errors.New("gone")}}, "",
			"the farm has no usable RAM root: gone", true, false},
		{"NoPressureGrants", weighFacts{trimmed: true}, "", "", true, false},
		{"PressureOnAFirstPassHoldsForATrim", weighFacts{measured: held},
			"trim: full; new runs wait for a trim to lift it, a live one beside the runs or a full one once the active runs end",
			"", true, false},
		{"PressureAfterATrimIsChecked", weighFacts{measured: held, trimmed: true}, "", "", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, consumed, checked := weighRoot(tt.facts)
			if got.hold != tt.wantHold || !strings.HasPrefix(got.refusal, tt.wantRefusal) || (tt.wantRefusal == "") != (got.refusal == "") {
				t.Errorf("weighRoot() = %+v; want hold %q and a refusal starting %q", got, tt.wantHold, tt.wantRefusal)
			}
			if consumed != tt.wantConsumed || checked != tt.wantChecked {
				t.Errorf("weighRoot() consumed, check due = %v, %v; want %v, %v", consumed, checked, tt.wantConsumed, tt.wantChecked)
			}
		})
	}

	for _, tt := range []struct {
		name  string
		facts busyFacts
		// want is what the refusal holds, none for a grant.
		want []string
	}{
		{"FreeSpaceBackAtTheFloorGrants", busyFacts{freeMB: 4096}, nil},
		{"AFarmUsersBusyRefusalNamesTheCacheDirectories", busyFacts{freeMB: 4000, sizeMB: 16384},
			[]string{"busy: the farm's RAM root has 4000 MB free of 16384 MB", "remove the cache directories"}},
		{"AnOwnUsersBusyRefusalRestartsTheServer", busyFacts{freeMB: 4000, sizeMB: 16384, ownUser: true},
			[]string{"busy: the farm's RAM root has 4000 MB free of 16384 MB", "end the farm server on that machine"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := busyAfterTrim(tt.facts)
			if got.hold != "" || (len(tt.want) == 0) != (got.refusal == "") {
				t.Errorf("busyAfterTrim(%+v) = %+v; want no hold and a refusal holding %q", tt.facts, got, tt.want)
			}
			for _, want := range tt.want {
				if !strings.Contains(got.refusal, want) {
					t.Errorf("busyAfterTrim(%+v) refusal = %q; want it to hold %q", tt.facts, got.refusal, want)
				}
			}
		})
	}

	for _, tt := range []struct {
		name string
		// begin starts the hold for reason, and returns its idle signal and what ends it.
		begin func(s *scheduler, reason string) (idle <-chan struct{}, end func())
	}{
		{"AnUpdateHoldsEveryNewGrantUntilItEndsWhateverHoldEndedBefore", (*scheduler).holdForUpdate},
		{"APauseHoldsEveryNewGrantUntilItEndsWhateverHoldEndedBefore", (*scheduler).pause},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, log := schedulerOf(1, 8000, nil), &answerLog{}
			log.ask(s, 1, 1, 0)

			_, endEarlier := tt.begin(s, "an earlier hold")
			idle, end := tt.begin(s, "a held farm")
			endEarlier()
			log.ask(s, 2, 1, 0)

			select {
			case <-idle:
				t.Fatal("the hold was told the farm is idle while run 1 held its slot")
			default:
			}
			s.release("hub", 1)
			select {
			case <-idle:
			default:
				t.Error("the hold was not told the farm is idle once run 1 released its slot")
			}
			checkGrants(t, log, 1)
			if hold := s.report("").Hold; hold != "a held farm" {
				t.Errorf("hold = %q; want the reason given", hold)
			}

			end()

			checkGrants(t, log, 1, 2)
			if hold := s.report("").Hold; hold != "" {
				t.Errorf("hold once it ended = %q; want none", hold)
			}
		})
	}

	t.Run("ATrimOfTheDiskRootWaitsForTheRunsOnDiskAlone", func(t *testing.T) {
		t.Parallel()
		ram, disk := &fakeRoot{free: 8000, size: 16384}, &fakeRoot{free: 90000, size: 100000}
		s, log := inlineLiveTrims(newScheduler(4, ram, clock)), &answerLog{}
		s.useDisk(disk)
		on := func(runID uint32, storage farmwire.Storage) {
			s.request("hub", farmwire.LeaseRequest{RunID: runID, Slots: 1, Storage: storage}, log.take)
		}
		on(1, farmwire.StorageRAM)
		on(2, farmwire.StorageDisk)
		disk.over = true

		on(3, farmwire.StorageDisk)

		checkGrants(t, log, 1, 2)
		if disk.trims != 0 || len(disk.liveTrims) != 1 {
			t.Errorf("disk trims, live trims beside a run on disk = %d, %d; want 0 and 1", disk.trims, len(disk.liveTrims))
		}
		s.release("hub", 2)
		checkGrants(t, log, 1, 2, 3)
		if disk.trims != 1 || ram.trims != 0 || len(ram.liveTrims) != 0 {
			t.Errorf("trims of the disk and RAM root = %d, %d, live RAM trims %d; want 1, 0 and 0", disk.trims, ram.trims, len(ram.liveTrims))
		}
		oldest, _ := s.use(s.ram)
		if running, _ := s.use(s.disk); oldest.IsZero() || running.IsZero() {
			t.Errorf("use() of the RAM and disk root = %v, %v; want a run on each", oldest, running)
		}
	})

	const landing = farmwire.LockHolderPriority
	type asked struct {
		caller          string
		slots, priority int
	}
	for _, tt := range []struct {
		name string
		// requests are the requests in the order they arrive, the first as run 1, to a pool of 2 slots.
		requests []asked
		// cancelled is the run whose request is cancelled once all arrived, 0 for none.
		cancelled uint32
		// want are the runs in the order they are granted, each once the one before it ended.
		want []uint32
	}{
		{"ASecondRequestWaitsForTheRelease", []asked{{"a/hub", 2, 0}, {"b/hub", 2, 0}}, 0, []uint32{1, 2}},
		{"AHigherPriorityPassesAnEarlierRequest", []asked{{"a/hub", 2, 0}, {"a/hub", 2, 0}, {"a/hub", 2, 1}}, 0, []uint32{1, 3, 2}},
		{"NoLaterRequestOfAHigherPriorityPassesAWaitingWholePoolRequest",
			[]asked{{"a/hub", 1, 0}, {"a/hub", 0, 0}, {"a/hub", 2, 0}, {"a/hub", 2, 1}, {"a/hub", 2, 1}}, 0, []uint32{1, 2, 4, 5, 3}},
		{"NoLaterRequestOfAnotherPeerPassesAWaitingWholePoolRequest",
			[]asked{{"a/hub", 1, 0}, {"a/hub", 0, 0}, {"b/hub", 1, 1}}, 0, []uint32{1, 2, 3}},
		{"ALandingPassesAWaitingWholePoolRequest",
			[]asked{{"a/hub", 2, 0}, {"a/hub", 0, 0}, {"b/hub", 2, 1}, {"b/hub", 2, landing}}, 0, []uint32{1, 4, 2, 3}},
		{"ACancelledWholePoolRequestLeavesTheOthersInTheOrderOfTheirPriority",
			[]asked{{"a/hub", 2, 0}, {"a/hub", 2, 0}, {"a/hub", 0, 0}, {"a/hub", 2, 1}}, 3, []uint32{1, 4, 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, log := schedulerOf(2, 8000, nil), &answerLog{}
			for i, request := range tt.requests {
				s.request(request.caller, farmwire.LeaseRequest{RunID: uint32(i + 1), Slots: request.slots, Priority: request.priority}, log.take)
			}
			if tt.cancelled != 0 {
				s.cancel(tt.requests[tt.cancelled-1].caller, tt.cancelled)
			}

			for i, id := range tt.want {
				checkGrants(t, log, tt.want[:i+1]...)
				s.release(tt.requests[id-1].caller, id)
			}
		})
	}

	t.Run("AWholePoolRunHasTheFarmAloneUntilItEndsAndEveryPeerIsTold", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(2, 8000, nil), &answerLog{}
		s.request("a/hub", farmwire.LeaseRequest{RunID: 1, Slots: 1}, log.take)
		s.request("b/bench", farmwire.LeaseRequest{RunID: 2, Tier: "tier2", ExpectedSeconds: 90}, log.take)
		want := farmwire.AloneRun{Peer: "b", Hub: "bench", Tier: "tier2", Waiting: true, Since: started, ExpectedSeconds: 90}
		if got := s.report("a").Alone; got == nil || *got != want {
			t.Errorf("report(a).Alone while the run waits = %+v; want %+v", got, want)
		}

		s.release("a/hub", 1)
		s.resize(4)
		s.request("a/hub", farmwire.LeaseRequest{RunID: 3, Slots: 1, Priority: landing}, log.take)

		checkGrants(t, log, 1, 2)
		want.Waiting = false
		if got := s.report("a"); got.Alone == nil || *got.Alone != want || got.Slots != 0 {
			t.Errorf("report(a) = %+v with %+v alone; want no free slot and %+v alone", got, got.Alone, want)
		}
		s.release("b/bench", 2)
		checkGrants(t, log, 1, 2, 3)
		if got := s.report("a").Alone; got != nil {
			t.Errorf("report(a).Alone once the run ended = %+v; want none", got)
		}
	})

	for _, tt := range []struct {
		name  string
		slots int
	}{{"NoSlotCountAsksForEverySlot", 0}, {"ACountAboveTheFarmsIsClamped", 5}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, log := schedulerOf(2, 8000, nil), &answerLog{}

			log.ask(s, 1, tt.slots, 0)

			want := farmwire.LeaseAnswer{RunID: 1, Granted: true, Slots: 2, Alone: tt.slots == 0}
			if len(log.answers) != 1 || !reflect.DeepEqual(log.answers[0], want) {
				t.Errorf("answers = %+v; want %+v", log.answers, want)
			}
		})
	}

	for _, tt := range []struct {
		name      string
		free      int64
		freeErr   error
		want      []string
		wantTrims int
	}{
		{"FreeSpaceShortAfterATrimAnswersBusy", 4000, nil,
			[]string{"busy", "4000 MB free of 16384 MB after a trim", "gocache", "gomodcache"}, 1},
		{"AnUnreadableRootRefuses", 0, errors.New("no RAM root at /srv/lf"), []string{"RAM root at /srv/lf", "way forward"}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := &fakeRoot{free: tt.free, size: 16384, freeErr: tt.freeErr}
			s, log := inlineLiveTrims(newScheduler(2, root, clock)), &answerLog{}

			log.ask(s, 1, 1, 0)

			if len(log.answers) != 1 || log.answers[0].Granted {
				t.Fatalf("answers = %+v; want one refusal", log.answers)
			}
			for _, want := range tt.want {
				if !strings.Contains(log.answers[0].Refusal, want) {
					t.Errorf("refusal = %q; want it to hold %q", log.answers[0].Refusal, want)
				}
			}
			if root.trims != tt.wantTrims {
				t.Errorf("trims = %d; want %d", root.trims, tt.wantTrims)
			}
			if report := s.report(""); len(report.Holders) != 0 || report.Hold != "" {
				t.Errorf("report = %+v; want no holder and no hold", report)
			}
		})
	}

	t.Run("SpaceForOneRunGrantsTheSecondOnlyOnceTheFirstEnds", func(t *testing.T) {
		t.Parallel()
		root := &fakeRoot{free: 5000, size: 16384}
		s, log := inlineLiveTrims(newScheduler(2, root, clock)), &answerLog{}
		log.ask(s, 1, 2, 0)
		log.ask(s, 2, 1, 0)
		log.ask(s, 3, 1, 0)

		s.release("hub", 1)

		checkGrants(t, log, 1, 2)
		if hold := s.report("").Hold; !strings.HasPrefix(hold, "trim: the free space is under its floor") {
			t.Errorf("hold = %q; want a trim hold for the free space", hold)
		}

		s.release("hub", 2)

		checkGrants(t, log, 1, 2, 3)
		if hold := s.report("").Hold; hold != "" || root.trims != 0 {
			t.Errorf("hold = %q after %d trims; want no hold and no trim", hold, root.trims)
		}
	})

	for _, tt := range []struct {
		name               string
		liveTrimUnderBound bool
		// wantGranted and wantHeld are the grants and whether a trim hold stands while run 1 holds its slot.
		wantGranted []uint32
		wantHeld    bool
		// wantTrims is how many trims ran once run 1 ended.
		wantTrims int
	}{
		{"AGrantOverTheBoundThatALiveTrimCannotLiftWaitsForTheHoldersAndATrim", false, []uint32{1}, true, 1},
		{"ALiveTrimThatBringsTheCachesUnderTheirBoundGrantsBeforeTheRunsEnd", true, []uint32{1, 2}, false, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := &fakeRoot{free: 8000, liveTrimUnderBound: tt.liveTrimUnderBound}
			s, log := inlineLiveTrims(newScheduler(2, root, clock)), &answerLog{}
			log.ask(s, 1, 1, 0)
			root.over = true

			log.ask(s, 2, 1, 0)

			checkGrants(t, log, tt.wantGranted...)
			hold := s.report("").Hold
			if held := strings.HasPrefix(hold, "trim: the caches are over their bound"); held != tt.wantHeld || (!held && hold != "") {
				t.Errorf("hold = %q; want a trim hold for the caches: %v", hold, tt.wantHeld)
			}
			if root.trims != 0 || len(root.liveTrims) != 1 {
				t.Errorf("trims = %d and live trims = %v while run 1 holds its slot; want none and one", root.trims, root.liveTrims)
			}

			s.release("hub", 1)

			checkGrants(t, log, 1, 2)
			if hold := s.report("").Hold; hold != "" || root.trims != tt.wantTrims {
				t.Errorf("hold = %q after %d trims; want no hold and %d trims", hold, root.trims, tt.wantTrims)
			}
		})
	}

	t.Run("CachesPastTheirLowMarkAreTrimmedLiveWhileRunsKeepStarting", func(t *testing.T) {
		t.Parallel()
		root := &fakeRoot{free: 8000}
		s, log := inlineLiveTrims(newScheduler(2, root, func() time.Time { return started.Add(time.Minute) })), &answerLog{}
		log.ask(s, 1, 1, 0)
		root.pastMark = true

		log.ask(s, 2, 1, 0)

		checkGrants(t, log, 1, 2)
		// Both runs were granted a minute after started, so the live trim keeps what was used since then.
		if want := []time.Time{started.Add(time.Minute)}; !slices.Equal(root.liveTrims, want) || root.trims != 0 {
			t.Errorf("live trims = %v after %d trims; want %v and no trim", root.liveTrims, root.trims, want)
		}
	})

	t.Run("ARequestDuringATrimIsHeldAndStartsNoSecondTrim", func(t *testing.T) {
		t.Parallel()
		root := &fakeRoot{free: 8000}
		s, log := inlineLiveTrims(newScheduler(2, root, clock)), &answerLog{}
		log.ask(s, 1, 1, 0)
		root.over = true
		log.ask(s, 2, 1, 0)
		root.onTrim = func() {
			log.ask(s, 3, 1, 0)
			if got := log.granted(); !slices.Equal(got, []uint32{1}) {
				t.Errorf("granted runs during the trim = %v; want [1]", got)
			}
			if hold := s.report("").Hold; !strings.HasPrefix(hold, "trim: ") {
				t.Errorf("hold during the trim = %q; want a trim hold", hold)
			}
		}

		s.release("hub", 1)

		checkGrants(t, log, 1, 2, 3)
		if root.trims != 1 {
			t.Errorf("trims = %d; want 1", root.trims)
		}
	})

	t.Run("ATrimsMarkLastsOnlyForTheQueueItRanFor", func(t *testing.T) {
		t.Parallel()
		root := &fakeRoot{free: 8000}
		s, log := inlineLiveTrims(newScheduler(2, root, clock)), &answerLog{}
		log.ask(s, 1, 1, 0)
		root.over = true
		log.ask(s, 2, 1, 0)
		// The held request is cancelled while the trim runs, and the caches are over their bound again after it.
		root.onTrim = func() {
			root.onTrim = nil
			s.cancel("hub", 2)
			root.over = true
		}
		s.release("hub", 1)

		log.ask(s, 3, 1, 0)

		checkGrants(t, log, 1, 3)
		if root.trims != 2 {
			t.Errorf("trims = %d; want a second trim for the request that found the caches over their bound", root.trims)
		}
	})

	t.Run("ACancelledQueuedRequestIsNeverGranted", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		s.cancel("hub", 2)
		s.release("hub", 1)

		checkGrants(t, log, 1)
		if len(log.answers) != 1 {
			t.Errorf("answers = %+v; want none for the cancelled request", log.answers)
		}
	})

	t.Run("CancellingAGrantedRunFreesItsSlots", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		s.cancel("hub", 1)

		checkGrants(t, log, 1, 2)
	})

	t.Run("TheReportListsHoldersAndQueuedRequests", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		got := s.report("")

		want := farmwire.QueueHolder{RunID: 1, Since: started, Slots: 1, ExpectedSeconds: 90}
		if got.Slots != 1 || got.Pool != 1 || len(got.Holders) != 1 || got.Holders[0] != want || len(got.Queued) != 1 {
			t.Errorf("report() = %+v; want 1 slot, a pool of 1, the holder %+v and one queued request", got, want)
		}
		if got.RAMRootMB != 16384 || got.RAMRootFreeMB != 8000 {
			t.Errorf("report() RAM root = %d MB with %d MB free; want 16384 MB with 8000 MB free", got.RAMRootMB, got.RAMRootFreeMB)
		}
	})

	t.Run("ARaisedPoolGrantsTheRequestThatWaited", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)
		checkGrants(t, log, 1)

		s.resize(2)

		checkGrants(t, log, 1, 2)
		if pool := s.pool(); pool != 2 {
			t.Errorf("pool() = %d; want 2", pool)
		}
	})

	t.Run("AnEmptyPoolGrantsNoQueuedRequestUntilItGrowsAgain", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(1, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		s.resize(0)
		s.release("hub", 1)

		checkGrants(t, log, 1)
		s.resize(1)
		checkGrants(t, log, 1, 2)
	})

	t.Run("APeersReportNeverCountsLessThanNoFreeSlot", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(2, 8000, nil), &answerLog{}
		s.request("b/hub", farmwire.LeaseRequest{RunID: 1, Slots: 2}, log.take)

		s.resize(1)

		if got := s.report("a"); got.Slots != 0 {
			t.Errorf("report(a).Slots = %d; want 0 for a pool below the slots b holds", got.Slots)
		}
	})

	t.Run("ALoweredPoolLeavesGrantedRunsTheirSlotsAndGrantsNothingNewUntilTheyEnd", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(2, 8000, nil), &answerLog{}
		log.ask(s, 1, 1, 0)
		log.ask(s, 2, 1, 0)

		s.resize(1)
		log.ask(s, 3, 1, 0)

		checkGrants(t, log, 1, 2)
		if got := s.report(""); got.Pool != 1 || len(got.Holders) != 2 || len(got.Queued) != 1 {
			t.Errorf("report() = %+v; want a pool of 1, both granted runs held and run 3 queued", got)
		}
		s.release("hub", 1)
		checkGrants(t, log, 1, 2)
		s.release("hub", 2)
		checkGrants(t, log, 1, 2, 3)
	})

	t.Run("AQueuedRequestForMoreThanALoweredPoolIsClippedAndStillGranted", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(3, 8000, nil), &answerLog{}
		log.ask(s, 1, 3, 0)
		log.ask(s, 2, 3, 0)

		s.resize(2)
		s.release("hub", 1)

		want := farmwire.LeaseAnswer{RunID: 2, Granted: true, Slots: 2}
		if len(log.answers) != 2 || !reflect.DeepEqual(log.answers[1], want) {
			t.Errorf("answers = %+v; want run 2 granted the lowered pool's 2 slots", log.answers)
		}
	})

	t.Run("APeersReportHoldsItsOwnRunsAndTheSlotsOtherPeersLeaveFree", func(t *testing.T) {
		t.Parallel()
		s, log := schedulerOf(2, 8000, nil), &answerLog{}
		s.request("b/hub", farmwire.LeaseRequest{RunID: 1, Slots: 1}, log.take)
		s.request("a/hub", farmwire.LeaseRequest{RunID: 2, Slots: 1}, log.take)

		got := s.report("a")

		if got.Slots != 1 || got.Pool != 2 || len(got.Holders) != 1 || got.Holders[0].RunID != 2 || len(got.Queued) != 0 {
			t.Errorf("report(a) = %+v; want one free slot, the farm's pool of 2 and only a's holder of run 2", got)
		}
	})
}
