// world_test.go declares fakeWorld, the in-memory hub the engine's tests run against.
// It supplies paths under a temp directory, a wall clock and an awake clock, and a scripted fake of every seam.

package hibernateengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/tenderengine"
)

// statusReading is one scripted answer to a tender status read, apart from the pause record's live entries.
type statusReading struct {
	sessions []tenderengine.SessionStatus
	netOps   []tenderengine.NetOpReport
	holds    []tenderengine.HeldBranch
	err      error
}

// fakeWorld is one test's hub.
// Every field the seams touch is guarded by mu, and a hook runs outside it, so a hook may call back into the world.
type fakeWorld struct {
	t           *testing.T
	mu          sync.Mutex
	requestPath string
	recordPath  string
	noticePath  string

	// wall and awake both advance on Sleep; pendingSleep makes the next Sleep move wall an hour past awake.
	wall         time.Time
	awake        time.Duration
	pendingSleep bool

	caller string
	// requester is the requester that ownRequest records, requesterExternal when unset.
	requester string
	goos      string
	systemctl bool

	// dobbyLive and dobbyLiveErr are what DobbyLive answers.
	dobbyLive    bool
	dobbyLiveErr error

	selfPID   int
	selfStart string
	alive     map[int]string

	// runs holds each slug's readings, consumed per call with the last repeated;
	// runsMissing reports a slug as having no status.
	runs        map[string][]RunStatus
	runsMissing map[string]bool
	runSlugs    []string

	// landLock holds the land lock readings, consumed per call with the last repeated; no reading is not held.
	landLock []bool
	// landLockAction is the action named as the holder of a held land lock.
	landLockAction string

	// stillBusy, refused, resumedDuringGrace and pauseErr are what the fake pause reports;
	// pauseErr is returned after the entry is added and Added is called.
	stillBusy          []string
	refused            []tenderengine.SessionNote
	resumedDuringGrace bool
	pauseErr           error
	// onPause runs after the entry is added and before Added is called.
	onPause func()
	pauses  []tenderengine.PauseRequest
	// pairPauseErr fails the pair pause of its slug.
	pairPauseErr map[string]error

	// reconcileResult and reconcileErr are what the fake reconcile answers;
	// onReconcile runs inside it, where the exemption stands.
	reconcileResult WakeReconcile
	reconcileErr    error
	onReconcile     func()
	reconcileCalls  int
	// exempted holds every entry exempted from the network gate, and exemptions counts the exemptions standing now.
	exempted   []tenderengine.EntryRef
	exemptions int
	restores   int

	// readings holds the status readings by call index, the last repeating; none reads an idle hub.
	readings    []statusReading
	statusCalls int
	// onStatus runs at the start of each status call with the call's index.
	onStatus func(call int)

	liftErr error

	sleeps  []time.Duration
	onSleep func()

	hibernateCalls int
	hibernateErr   error
	// noWake makes a successful hibernate leave the clocks alone, so no sleep is ever seen.
	noWake bool
	// notices holds every delivered notice;
	// notifyErrs fail the first calls in turn, then notifyErr fails every call after them.
	notices []string
	// onNotify runs at the start of each notify call, before the call takes the world's lock, so it may block.
	onNotify       func()
	notifyErrs     []error
	notifyErr      error
	notifyAttempts int
	start          time.Time
}

// newFakeWorld builds a Linux hub with systemctl on PATH, the prime's dobby running, and an external caller.
// Its clocks start at a fixed instant.
func newFakeWorld(t *testing.T) *fakeWorld {
	t.Helper()
	root := t.TempDir()
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &fakeWorld{
		t:           t,
		requestPath: filepath.Join(root, "hibernate", "request.json"),
		recordPath:  filepath.Join(root, "pause", pauserecord.RecordFileName),
		noticePath:  filepath.Join(root, "hibernate", "notice.txt"),
		wall:        start,
		start:       start,
		goos:        "linux",
		systemctl:   true,
		dobbyLive:   true,
		selfPID:     4242,
		selfStart:   "self-start",
		alive:       map[int]string{},
		runs:        map[string][]RunStatus{},
		runsMissing: map[string]bool{},
	}
}

// now returns the wall clock.
func (w *fakeWorld) now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.wall
}

// sleep records d, advances both clocks by it and runs onSleep.
// A pending machine sleep also moves the wall clock an hour past the awake clock.
func (w *fakeWorld) sleep(d time.Duration) {
	w.mu.Lock()
	w.sleeps = append(w.sleeps, d)
	w.wall = w.wall.Add(d)
	w.awake += d
	if w.pendingSleep {
		w.wall = w.wall.Add(time.Hour)
		w.pendingSleep = false
	}
	hook := w.onSleep
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
}

// primeDobbyLive answers dobbyLive and dobbyLiveErr.
func (w *fakeWorld) primeDobbyLive() (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dobbyLive, w.dobbyLiveErr
}

// isAlive reports whether alive holds pid with the start time start.
func (w *fakeWorld) isAlive(pid int, start string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	got, ok := w.alive[pid]
	return ok && got == start
}

// runStatus answers the slug's next reading, the last repeating.
// A slug in runsMissing, or with no reading, has no status.
func (w *fakeWorld) runStatus(slug string) (RunStatus, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	readings := w.runs[slug]
	if w.runsMissing[slug] || len(readings) == 0 {
		return RunStatus{}, false, nil
	}
	if len(readings) > 1 {
		w.runs[slug] = readings[1:]
	}
	return readings[0], true, nil
}

// listRunSlugs answers runSlugs, or the sorted slugs of runs when runSlugs is nil.
func (w *fakeWorld) listRunSlugs() ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.runSlugs != nil {
		return append([]string(nil), w.runSlugs...), nil
	}
	var slugs []string
	for slug := range w.runs {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	return slugs, nil
}

// landLockHeld answers the next land lock reading, the last repeating, with landLockAction.
// With no reading the lock is not held and no action is named.
func (w *fakeWorld) landLockHeld() (bool, string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.landLock) == 0 {
		return false, "", nil
	}
	held := w.landLock[0]
	if len(w.landLock) > 1 {
		w.landLock = w.landLock[1:]
	}
	return held, w.landLockAction, nil
}

// pause adds an entry with the PauseCaller label unless one of the scope is live, runs onPause, then calls Added.
// The scope is the request's slug, or the hub when it names none;
// a pair pause fails with the pairPauseErr of its slug and adds no entry.
func (w *fakeWorld) pause(req tenderengine.PauseRequest) (tenderengine.PauseReport, error) {
	scope := pauserecord.ScopeHub
	if req.Slug != "" {
		scope = req.Slug
	}
	w.mu.Lock()
	w.pauses = append(w.pauses, req)
	pauseErr, hook := w.pauseErr, w.onPause
	if req.Slug != "" {
		pauseErr, hook = w.pairPauseErr[req.Slug], nil
		if pauseErr != nil {
			w.mu.Unlock()
			return tenderengine.PauseReport{Scope: scope}, pauseErr
		}
	}
	report := tenderengine.PauseReport{
		Scope:              scope,
		StillBusy:          append([]string{}, w.stillBusy...),
		Refused:            append([]tenderengine.SessionNote{}, w.refused...),
		ResumedDuringGrace: w.resumedDuringGrace,
	}
	w.mu.Unlock()

	now := w.now()
	var entry pauserecord.Entry
	_, err := pauserecord.Update(w.recordPath, now, func(record *pauserecord.Record) error {
		for _, live := range record.Live {
			if live.Scope == scope {
				report.AlreadyPaused = true
				return nil
			}
		}
		caller := PauseCaller
		if req.Caller != "" {
			caller = req.Caller
		}
		entry = pauserecord.Entry{Scope: scope, PausedAt: now, GraceEnd: now.Add(req.Grace), Caller: caller, Sessions: []pauserecord.Session{}}
		record.Live = append(record.Live, entry)
		return nil
	})
	if err != nil {
		return report, err
	}
	if hook != nil {
		hook()
	}
	if !report.AlreadyPaused && req.Added != nil {
		if err := req.Added(entry); err != nil {
			return report, fmt.Errorf("pause: report the added entry: %w", err)
		}
	}
	return report, pauseErr
}

// tenderStatus answers the call's status reading with the record's live entries, running onStatus first.
func (w *fakeWorld) tenderStatus() (tenderengine.StatusReport, error) {
	w.mu.Lock()
	call := w.statusCalls
	w.statusCalls++
	hook := w.onStatus
	w.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	var reading statusReading
	w.mu.Lock()
	if len(w.readings) > 0 {
		reading = w.readings[min(call, len(w.readings)-1)]
	}
	w.mu.Unlock()
	if reading.err != nil {
		return tenderengine.StatusReport{}, reading.err
	}
	record, err := pauserecord.Read(w.recordPath)
	if err != nil {
		return tenderengine.StatusReport{}, err
	}
	report := tenderengine.StatusReport{Live: record.Live, Sessions: reading.sessions, NetOps: reading.netOps}
	report.Holds.Held = reading.holds
	return report, nil
}

// lift performs a real lift by identity on the world's record, unless a lift error is set.
func (w *fakeWorld) lift(ref tenderengine.EntryRef) (tenderengine.ResumeReport, error) {
	w.mu.Lock()
	liftErr := w.liftErr
	w.mu.Unlock()
	if liftErr != nil {
		return tenderengine.ResumeReport{}, liftErr
	}
	return tenderengine.Lift(tenderengine.Deps{RecordPath: w.recordPath, Now: w.now, Sleep: w.sleep}, ref)
}

// reconcile answers the world's scripted reconcile, running onReconcile first.
func (w *fakeWorld) reconcile() (WakeReconcile, error) {
	w.mu.Lock()
	w.reconcileCalls++
	hook, result, err := w.onReconcile, w.reconcileResult, w.reconcileErr
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
	return result, err
}

// exemptNetwork records the exemption and returns the function that ends it.
func (w *fakeWorld) exemptNetwork(ref tenderengine.EntryRef) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.exempted = append(w.exempted, ref)
	w.exemptions++
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.exemptions--
		w.restores++
	}
}

// hibernate counts the call and answers hibernateErr.
// Unless noWake is set, the next sleep after a successful call is a machine sleep.
func (w *fakeWorld) hibernate() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hibernateCalls++
	if w.hibernateErr != nil {
		return w.hibernateErr
	}
	w.pendingSleep = !w.noWake
	return nil
}

// hibernates returns the number of hibernate calls.
func (w *fakeWorld) hibernates() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hibernateCalls
}

// pauseCount returns the number of pause calls.
func (w *fakeWorld) pauseCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.pauses)
}

// noticeList returns a copy of the delivered notices.
func (w *fakeWorld) noticeList() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.notices...)
}

// sleepList returns a copy of the durations slept.
func (w *fakeWorld) sleepList() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]time.Duration(nil), w.sleeps...)
}

// elapsed returns how far the wall clock has moved since the world was built.
func (w *fakeWorld) elapsed() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.wall.Sub(w.start)
}

// notify delivers line unless notifyErrs or notifyErr fails the call, running onNotify first.
func (w *fakeWorld) notify(line string) error {
	if hook := w.onNotify; hook != nil {
		hook()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.notifyAttempts++
	if len(w.notifyErrs) > 0 {
		err := w.notifyErrs[0]
		w.notifyErrs = w.notifyErrs[1:]
		return err
	}
	if w.notifyErr != nil {
		return w.notifyErr
	}
	w.notices = append(w.notices, line)
	return nil
}

// awakeClock returns the awake clock.
func (w *fakeWorld) awakeClock() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.awake
}

// deps returns the engine's dependencies, each backed by the world.
func (w *fakeWorld) deps() Deps {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Deps{
		RequestPath: w.requestPath,
		Caller:      w.caller,
		GOOS:        w.goos,
		LookPath: func(file string) (string, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if !w.systemctl {
				return "", errors.New("not found")
			}
			return "/usr/bin/" + file, nil
		},
		DobbyLive:     w.primeDobbyLive,
		SelfPID:       w.selfPID,
		SelfStart:     w.selfStart,
		Alive:         w.isAlive,
		RunStatus:     w.runStatus,
		RunSlugs:      w.listRunSlugs,
		LandLockHeld:  w.landLockHeld,
		Pause:         w.pause,
		TenderStatus:  w.tenderStatus,
		Lift:          w.lift,
		Reconcile:     w.reconcile,
		ExemptNetwork: w.exemptNetwork,
		Hibernate:     w.hibernate,
		Notify:        w.notify,
		NoticePath:    w.noticePath,
		Now:           w.now,
		Sleep:         w.sleep,
		Awake:         w.awakeClock,
	}
}

// ownRequest returns a waiting request the world's own process carries.
// It resumes on wake, so the wake rows pin the lift; the rows that keep the pause clear it.
func (w *fakeWorld) ownRequest(trigger Trigger, slug string) Request {
	requester := w.requester
	if requester == "" {
		requester = requesterExternal
	}
	return Request{Trigger: trigger, Slug: slug, Requester: requester, RequestedAt: w.now(), DaemonPID: w.selfPID, DaemonStart: w.selfStart, ResumeOnWake: true, Phase: PhaseWaiting}
}

// seed writes r as the request file.
func (w *fakeWorld) seed(r Request) {
	w.t.Helper()
	err := updateRequest(w.requestPath, func(Request, bool) (Request, error) { return r, nil })
	if err != nil {
		w.t.Fatal(err)
	}
}

// request reads the request file, which the test expects to exist.
func (w *fakeWorld) request() Request {
	w.t.Helper()
	r, found, err := readRequest(w.requestPath)
	if err != nil || !found {
		w.t.Fatalf("read the request: found %v, err %v", found, err)
	}
	return r
}

// liveEntries lists the pause record's live entries.
func (w *fakeWorld) liveEntries() []pauserecord.Entry {
	w.t.Helper()
	record, err := pauserecord.Read(w.recordPath)
	if err != nil {
		w.t.Fatal(err)
	}
	return record.Live
}

// addHubEntry adds a live hub entry as another caller would have, paused at the world's wall clock.
func (w *fakeWorld) addHubEntry(caller string) pauserecord.Entry {
	w.t.Helper()
	now := w.now()
	entry := pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: now, GraceEnd: now, Caller: caller, Sessions: []pauserecord.Session{}}
	_, err := pauserecord.Update(w.recordPath, now, func(record *pauserecord.Record) error {
		record.Live = append(record.Live, entry)
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return entry
}
