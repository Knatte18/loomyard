// pause_test.go drives the pause sequence over fake pairs, a fake clock whose Sleep advances it, and a temp record.
// It also holds shared fakes.

package tenderengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakePair is a Pair whose sessions answer scripted busy readings.
type fakePair struct {
	mu       sync.Mutex
	slug     string
	sessions []SessionInfo
	// sessionsErr fails Sessions while set.
	sessionsErr error
	// busy holds each session's scripted busy answers, consumed in order with the last repeating;
	// a session with none reads idle.
	busy map[string][]bool
	dead map[string]bool
	// interruptErrs holds each session's scripted interrupt errors, consumed in order with the last repeating;
	// an empty list answers nil.
	interruptErrs map[string][]error
	sendErr       map[string]error
	// onSend runs first in Send, outside the lock;
	// a non-nil error it returns is the send's answer.
	onSend func(guid string) error
	// background holds the labels of each session whose turn ended with background work;
	// a key present reads as background.
	background map[string][]string
	// backgroundErr and paneErr fail Background and PaneRunningTurn for a key present.
	backgroundErr map[string]error
	paneErr       map[string]error
	// paneRunning is what PaneRunningTurn answers per session.
	paneRunning map[string]bool
	// states holds each session's scripted state;
	// a session with none reads idle-done.
	states map[string]shuttleengine.SessionState
	// stateErr fails State for a key present.
	stateErr map[string]error
	// conditionedErr fails SendConditioned for a key present,
	// and noTurnStart makes it land with no turn start seen.
	conditionedErr map[string]error
	noTurnStart    map[string]bool
	// onConditioned runs inside SendConditioned before it returns, outside the lock.
	onConditioned func(guid string)
	// settle is the InterruptSettle answer,
	// and settleErr fails it while set.
	settle    time.Duration
	settleErr error
	producer  string
	running   bool
	// onInterrupt runs after an interrupt is recorded, outside the lock.
	onInterrupt func(guid string)
	// onPaneRead runs after a pane reading is counted, outside the lock.
	onPaneRead func()

	interrupts []string
	sends      []string
	// conditioned holds the guids SendConditioned sent the revive line to.
	conditioned []string
	paneReads   int
}

// newPair builds a pair with one session per strand name, whose guid is "g-" and the name, and a 2 s interrupt settle.
func newPair(slug string, strands ...string) *fakePair {
	p := &fakePair{
		slug: slug, busy: map[string][]bool{}, dead: map[string]bool{}, interruptErrs: map[string][]error{}, sendErr: map[string]error{},
		background: map[string][]string{}, backgroundErr: map[string]error{}, paneErr: map[string]error{}, paneRunning: map[string]bool{},
		states: map[string]shuttleengine.SessionState{}, stateErr: map[string]error{}, conditionedErr: map[string]error{}, noTurnStart: map[string]bool{},
		settle: 2 * time.Second,
	}
	for _, strand := range strands {
		p.sessions = append(p.sessions, SessionInfo{Strand: strand, GUID: "g-" + strand, Slug: slug})
	}
	return p
}

func (p *fakePair) Slug() string                     { return p.slug }
func (p *fakePair) Sessions() ([]SessionInfo, error) { return p.sessions, p.sessionsErr }
func (p *fakePair) Running() (string, bool, error)   { return p.producer, p.running, nil }
func (p *fakePair) Live(guid string) (bool, error)   { return !p.dead[guid], nil }

// errNoReedSession is the refusal, in reed's wording, that a pair with no reed session answers Sessions with.
var errNoReedSession = fmt.Errorf("no reed session (2 strands persisted): %w", reedengine.ErrNoSession)

// errSessionsRead is a Sessions failure that is not reed's missing-session refusal.
var errSessionsRead = errors.New("reading the sessions failed")

func (p *fakePair) State(guid string) (shuttleengine.SessionState, error) {
	if err := p.stateErr[guid]; err != nil {
		return shuttleengine.SessionState{}, err
	}
	if state, scripted := p.states[guid]; scripted {
		return state, nil
	}
	return shuttleengine.SessionState{Name: shuttleengine.SessionIdleDone, Cause: shuttleengine.SessionCauseDone}, nil
}

func (p *fakePair) Busy(guid string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	answers := p.busy[guid]
	if len(answers) == 0 {
		return false, nil
	}
	if len(answers) > 1 {
		p.busy[guid] = answers[1:]
	}
	return answers[0], nil
}

func (p *fakePair) Background(guid string) ([]string, bool, error) {
	if err := p.backgroundErr[guid]; err != nil {
		return nil, false, err
	}
	labels, background := p.background[guid]
	return labels, background, nil
}

// PaneRunningTurn counts the reading in paneReads and returns guid's scripted answer and error.
func (p *fakePair) PaneRunningTurn(guid string) (bool, error) {
	p.mu.Lock()
	p.paneReads++
	running, err, hook := p.paneRunning[guid], p.paneErr[guid], p.onPaneRead
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	return running, err
}

func (p *fakePair) InterruptSettle(string) (time.Duration, error) {
	if p.settleErr != nil {
		return 0, p.settleErr
	}
	return p.settle, nil
}

// Interrupt records guid in interrupts and returns its next scripted error.
func (p *fakePair) Interrupt(guid string) error {
	p.mu.Lock()
	p.interrupts = append(p.interrupts, guid)
	var err error
	if answers := p.interruptErrs[guid]; len(answers) > 0 {
		err = answers[0]
		if len(answers) > 1 {
			p.interruptErrs[guid] = answers[1:]
		}
	}
	hook := p.onInterrupt
	p.mu.Unlock()
	if hook != nil {
		hook(guid)
	}
	return err
}

// Send takes only the resume line as text, and records each guid it delivers to in sends.
func (p *fakePair) Send(guid, text string) error {
	p.mu.Lock()
	hook := p.onSend
	p.mu.Unlock()
	if hook != nil {
		if err := hook(guid); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.sendErr[guid]; err != nil {
		return err
	}
	if text != pauserecord.ResumeLine {
		return fmt.Errorf("sent %q; want the resume line", text)
	}
	p.sends = append(p.sends, guid)
	return nil
}

// SendConditioned takes only the revive line as text, records guid in conditioned
// and reports whether the send landed with a turn start seen.
func (p *fakePair) SendConditioned(guid, text string, want shuttleengine.SendCondition) (bool, error) {
	p.mu.Lock()
	err, noTurnStart, hook := p.conditionedErr[guid], p.noTurnStart[guid], p.onConditioned
	if text != ReviveLine {
		err = fmt.Errorf("sent %q; want the revive line", text)
	} else {
		p.conditioned = append(p.conditioned, guid)
	}
	p.mu.Unlock()
	if hook != nil {
		hook(guid)
	}
	return err == nil && !noTurnStart, err
}

// fakeClock is a clock whose Sleep advances it at once.
type fakeClock struct {
	mu      sync.Mutex
	start   time.Time
	now     time.Time
	onSleep func()
}

// newFakeClock returns a clock standing at a fixed start time.
func newFakeClock() *fakeClock {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &fakeClock{start: start, now: start}
}

// Now returns the clock's current time.
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep advances the clock by d at once, then runs onSleep when set.
func (c *fakeClock) Sleep(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	hook := c.onSleep
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
}

// elapsed returns how far the clock has advanced from its start.
func (c *fakeClock) elapsed() time.Duration { return c.Now().Sub(c.start) }

// env is one test's world: pairs, a record, a clock and the told holds.
type env struct {
	t           *testing.T
	path        string
	clock       *fakeClock
	pairs       []*fakePair
	netOps      []pauserecord.NetOp
	locks       []parentlock.Entry
	watcherLive bool
	caller      string
	// prime is the prime's pair, left out of the deps when nil.
	prime *fakePair
	// processes and processErr are what the process reading answers.
	processes  []proc.Process
	processErr error
	hubPath    string
	executable string
	// orchStrand is the orch strand the prime's state records.
	orchStrand string
	// creel is the fake creel journal of tender's prime orch revive injects.
	creel fakeCreel
	// beamOrchs are the beams' orchs beside the prime's.
	beamOrchs []*beamOrch
	// pushedPairs, primePushes and boardSyncs record the spawns a lift made.
	pushedPairs []string
	primePushes int
	boardSyncs  int
	// pushPairErr is what the pair push seam answers when set.
	pushPairErr error
	// pushOwed holds the pairs with commits origin lacks;
	// a nil map with a nil pushOwedErr leaves the seam unset.
	pushOwed    map[string]bool
	pushOwedErr error
	// owners and ownersErr are what the owners reading answers; a nil owners leaves the seam unset.
	owners    []PairOwner
	ownersErr error
	// boltHold and boltHoldErr are what the Bolt hold reading answers;
	// a nil boltHold with no error leaves the seam unset.
	boltHold    *BoltHoldState
	boltHoldErr error
	// runProcs and runProcsErr are what the owner-record reading answers.
	runProcs    map[string][]runproc.Record
	runProcsErr error
	// worktrees and worktreesErr are what the registered-worktree reading answers.
	worktrees    []string
	worktreesErr error
}

// primeOrchName is the agent name the test world gives the prime's orch.
const primeOrchName = "lym:orch"

// beamOrch is a beam's orch in the test world:
// its strand guid and agent name, the pair holding its session, its watcher and its own creel journal.
type beamOrch struct {
	strand, name string
	pair         *fakePair
	watcherLive  bool
	creel        fakeCreel
}

// fakeCreel is a stand-in for the creel journal of tender's orch revive injects, safe for concurrent revives.
type fakeCreel struct {
	mu sync.Mutex
	// lines holds each line injected, in order.
	lines []string
	// nextID is the id of the last inject made.
	nextID int64
	// pendingID is the id of the inject standing with no outcome, zero when none.
	pendingID int64
	// pendingErr and injectErr are what the matching seam answers when set.
	pendingErr, injectErr error
}

// injected returns the lines injected so far.
func (c *fakeCreel) injected() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.lines)
}

// pending reports whether an inject stands with no outcome.
func (c *fakeCreel) pending() (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pendingID != 0, c.pendingErr
}

// inject records line as injected and answers the new inject's id.
func (c *fakeCreel) inject(line string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.injectErr != nil {
		return 0, c.injectErr
	}
	c.lines = append(c.lines, line)
	c.nextID++
	c.pendingID = c.nextID
	return c.nextID, nil
}

// settle gives the standing inject an outcome.
func (c *fakeCreel) settle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingID = 0
}

// newEnv returns a test world over pairs, with a record path in a temporary directory and a fake clock.
func newEnv(t *testing.T, pairs ...*fakePair) *env {
	t.Helper()
	return &env{t: t, path: filepath.Join(t.TempDir(), "pause", pauserecord.RecordFileName), clock: newFakeClock(), pairs: pairs}
}

// deps returns the dependencies that read and change this test world.
func (e *env) deps() Deps {
	var pairs []Pair
	for _, p := range e.pairs {
		pairs = append(pairs, p)
	}
	deps := Deps{
		RecordPath: e.path,
		Pairs:      pairs,
		Processes:  func() ([]proc.Process, error) { return e.processes, e.processErr },
		RunProcs:   func() (map[string][]runproc.Record, error) { return e.runProcs, e.runProcsErr },
		Worktrees:  func() ([]string, error) { return e.worktrees, e.worktreesErr },
		HubPath:    e.hubPath,
		Executable: e.executable,
		Orchs:      e.orchs,
		PushPair: func(slug string) error {
			e.pushedPairs = append(e.pushedPairs, slug)
			return e.pushPairErr
		},
		PushPrimeRecords: func() error {
			e.primePushes++
			return nil
		},
		SyncBoardIfOwed: func() error {
			e.boardSyncs++
			return nil
		},
		NetOps:    func() ([]pauserecord.NetOp, error) { return e.netOps, nil },
		Locks:     func() ([]parentlock.Entry, error) { return e.locks, nil },
		Caller:    e.caller,
		Shortname: "lym",
		Now:       e.clock.Now,
		Sleep:     e.clock.Sleep,
	}
	if e.owners != nil || e.ownersErr != nil {
		deps.Owners = func() ([]PairOwner, error) { return e.owners, e.ownersErr }
	}
	if e.pushOwed != nil || e.pushOwedErr != nil {
		deps.PushOwed = func(slug string) (bool, error) { return e.pushOwed[slug], e.pushOwedErr }
	}
	if e.boltHold != nil || e.boltHoldErr != nil {
		deps.BoltHold = func() (BoltHoldState, error) {
			if e.boltHold == nil {
				return BoltHoldState{}, e.boltHoldErr
			}
			return *e.boltHold, e.boltHoldErr
		}
	}
	// A nil *fakePair in the interface would read as a prime.
	if e.prime != nil {
		deps.Prime = e.prime
	}
	return deps
}

// orchs lists the orchs of the test world: the prime's when it records a strand, then each beam's.
func (e *env) orchs() ([]Orch, error) {
	var orchs []Orch
	if e.orchStrand != "" {
		orch := Orch{Strand: e.orchStrand, Name: primeOrchName, WatcherLive: func() bool { return e.watcherLive }, RevivePending: e.creel.pending, InjectRevive: e.creel.inject}
		// A nil *fakePair in the interface would read as a pair.
		if e.prime != nil {
			orch.Pair = e.prime
		}
		orchs = append(orchs, orch)
	}
	for _, beam := range e.beamOrchs {
		orchs = append(orchs, Orch{Strand: beam.strand, Name: beam.name, Pair: beam.pair, WatcherLive: func() bool { return beam.watcherLive }, RevivePending: beam.creel.pending, InjectRevive: beam.creel.inject})
	}
	return orchs, nil
}

// record returns the pause record on disk.
func (e *env) record() pauserecord.Record {
	e.t.Helper()
	record, err := pauserecord.Read(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	return record
}

// pause pauses slug with the given grace and returns the report.
func (e *env) pause(slug string, grace time.Duration) PauseReport {
	e.t.Helper()
	report, err := Pause(e.deps(), PauseRequest{Slug: slug, Grace: grace})
	if err != nil {
		e.t.Fatal(err)
	}
	return report
}

// resume resumes slug and returns the report and error.
func (e *env) resume(slug string) (ResumeReport, error) {
	e.t.Helper()
	return Resume(e.deps(), ResumeRequest{Slug: slug})
}

// interrupts lists the guids every pair was interrupted on, in pair order.
func (e *env) interrupts() []string {
	var guids []string
	for _, p := range e.pairs {
		guids = append(guids, p.interrupts...)
	}
	return guids
}

// seedLive writes the entries as the record's live ones.
func (e *env) seedLive(entries ...pauserecord.Entry) {
	e.t.Helper()
	_, err := pauserecord.Update(e.path, e.clock.Now(), func(r *pauserecord.Record) error {
		r.Live = entries
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// hubEntry returns a hub-scope entry with caller "EXTERNAL" that owns sessions,
// paused at the time at and with its grace ending then.
func hubEntry(at time.Time, sessions ...pauserecord.Session) pauserecord.Entry {
	return pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: at, GraceEnd: at, Caller: "EXTERNAL", Sessions: sessions}
}

// recorded returns the record's session for strand of the pair slug, whose guid is "g-" and the strand name.
func recorded(slug, strand string) pauserecord.Session {
	return pauserecord.Session{Strand: strand, GUID: "g-" + strand, Slug: slug}
}

func TestPause(t *testing.T) {
	tiergate.Require(t, 0)
	orchStrand, err := agentname.Format("lym", "", agentname.RoleOrch)
	if err != nil {
		t.Fatal(err)
	}
	beamOrchStrand, err := agentname.Format("lym", "b", agentname.RoleOrch)
	if err != nil {
		t.Fatal(err)
	}
	foreignOrchStrand, err := agentname.Format("own", "b", agentname.RoleOrch)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"the entry is on disk and the session recorded in it before the first Esc", func(t *testing.T) {
			p := newPair("p1", "a")
			// The readings are the grace's probe, the step's check, then the one after the Esc.
			p.busy["g-a"] = []bool{true, true, false}
			e := newEnv(t, p)
			var atEsc pauserecord.Record
			p.onInterrupt = func(string) { atEsc = e.record() }

			report := e.pause("", 0)

			if len(atEsc.Live) != 1 || !reflect.DeepEqual(atEsc.Live[0].Sessions, []pauserecord.Session{recorded("p1", "a")}) {
				t.Errorf("record at the first Esc = %+v; want the hub entry owning the session", atEsc)
			}
			if !reflect.DeepEqual(report.Interrupted, []string{"a"}) || report.Scope != pauserecord.ScopeHub || len(p.interrupts) != 1 {
				t.Errorf("report = %+v with %d Esc; want scope hub and a interrupted by the first Esc alone", report, len(p.interrupts))
			}
		}},
		{"a pair with no reed session is skipped and the pause goes on to the other pairs", func(t *testing.T) {
			gone := newPair("p1")
			gone.sessionsErr = errNoReedSession
			p := newPair("p2", "b")
			// The readings are the grace's probe, the step's check, then the one after the Esc.
			p.busy["g-b"] = []bool{true, true, false}
			e := newEnv(t, gone, p)

			report := e.pause("", 0)

			wantSkipped := []SessionNote{{Slug: "p1", Reason: "no reed session, so no running turn: " + errNoReedSession.Error()}}
			if !reflect.DeepEqual(report.Skipped, wantSkipped) {
				t.Errorf("skipped = %+v; want %+v", report.Skipped, wantSkipped)
			}
			if !reflect.DeepEqual(report.Interrupted, []string{"b"}) || len(e.record().Live) != 1 {
				t.Errorf("interrupted %v with live entries %+v; want b interrupted under the one hub entry", report.Interrupted, e.record().Live)
			}
		}},
		{"a sessions error other than no reed session fails the pause and lists the pair under no skipped", func(t *testing.T) {
			broken := newPair("p1")
			broken.sessionsErr = errSessionsRead
			e := newEnv(t, broken)

			report, err := Pause(e.deps(), PauseRequest{})

			if !errors.Is(err, errSessionsRead) || len(report.Skipped) != 0 {
				t.Errorf("Pause() = %+v, %v; want the sessions error and nothing skipped", report, err)
			}
		}},
		{"Added is called once with the added entry, before any Esc and before the grace, and not for a repeated pause", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			e := newEnv(t, p)
			var got []pauserecord.Entry
			var recordAtCall pauserecord.Record
			var interruptsAtCall int
			var elapsedAtCall time.Duration
			added := func(entry pauserecord.Entry) error {
				got = append(got, entry)
				recordAtCall, interruptsAtCall, elapsedAtCall = e.record(), len(p.interrupts), e.clock.elapsed()
				return nil
			}

			first, err := Pause(e.deps(), PauseRequest{Grace: 10 * time.Second, Added: added})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Pause(e.deps(), PauseRequest{Added: added}); err != nil {
				t.Fatal(err)
			}

			if len(got) != 1 || got[0].Scope != pauserecord.ScopeHub || !got[0].PausedAt.Equal(first.PausedAt) {
				t.Fatalf("added entries = %+v; want the one hub entry the first pause added", got)
			}
			if len(recordAtCall.Live) != 1 || !recordAtCall.Live[0].PausedAt.Equal(got[0].PausedAt) || interruptsAtCall != 0 || elapsedAtCall != 0 {
				t.Errorf("at the call: record %+v, %d Esc, clock %s; want the entry recorded, no Esc and the clock unmoved", recordAtCall, interruptsAtCall, elapsedAtCall)
			}
		}},
		{"an Added error ends the pause before any Esc and leaves the entry live", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			e := newEnv(t, p)
			boom := errors.New("boom")

			_, err := Pause(e.deps(), PauseRequest{Added: func(pauserecord.Entry) error { return boom }})

			if !errors.Is(err, boom) || len(p.interrupts) != 0 {
				t.Errorf("err %v, interrupts %v; want the wrapped error and no Esc", err, p.interrupts)
			}
			if live := e.record().Live; len(live) != 1 {
				t.Errorf("live entries = %+v; want the entry still live", live)
			}
		}},
		{"the grace waits for a busy session and never past the grace end", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			// The session stays busy through both keys,
			// and the row pins the clock at the grace.
			p.settle = 0
			e := newEnv(t, p)

			e.pause("", 10*time.Second)

			if got := e.clock.elapsed(); got != 10*time.Second {
				t.Errorf("clock ran %s; want the whole 10s grace", got)
			}
		}},
		{"the grace waits for a covered network operation and ends when it finishes", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.netOps = []pauserecord.NetOp{{Op: "fetch", Slug: "p1", Strand: "a"}}
			e.clock.onSleep = func() {
				if e.clock.elapsed() >= 3*time.Second {
					e.netOps = nil
				}
			}

			report := e.pause("", 10*time.Second)

			if got := e.clock.elapsed(); got != 3*time.Second || len(report.NetOps) != 0 {
				t.Errorf("clock ran %s with net ops %+v; want 3s and none left", got, report.NetOps)
			}
		}},
		{"busy sessions are interrupted at most twice, share each settle and are reported still busy", func(t *testing.T) {
			pa := newPair("p1", "a")
			pb := newPair("p2", "b")
			pa.busy["g-a"], pb.busy["g-b"] = []bool{true}, []bool{true}
			pa.paneRunning["g-a"], pb.paneRunning["g-b"] = true, true
			e := newEnv(t, pa, pb)
			var keyTimes, paneTimes []time.Duration
			hookInterrupt := func(string) { keyTimes = append(keyTimes, e.clock.elapsed()) }
			hookPane := func() { paneTimes = append(paneTimes, e.clock.elapsed()) }
			pa.onInterrupt, pb.onInterrupt = hookInterrupt, hookInterrupt
			pa.onPaneRead, pb.onPaneRead = hookPane, hookPane

			report := e.pause("", 0)

			if got := e.interrupts(); !reflect.DeepEqual(got, []string{"g-a", "g-a", "g-b", "g-b"}) || !reflect.DeepEqual(report.StillBusy, []string{"a", "b"}) || len(report.Interrupted) != 0 {
				t.Errorf("interrupts %v and report %+v; want two Esc each and both still busy", got, report)
			}
			// The keys of a pass share one settle: [first a, first b, second a, second b], then the pane reads.
			wantKeys := []time.Duration{0, 0, 2 * time.Second, 2 * time.Second}
			if !reflect.DeepEqual(keyTimes, wantKeys) {
				t.Errorf("key times = %v; want %v, each second key one settle after the first", keyTimes, wantKeys)
			}
			if want := []time.Duration{4 * time.Second, 4 * time.Second}; !reflect.DeepEqual(paneTimes, want) {
				t.Errorf("pane read times = %v; want %v, one settle after the second keys", paneTimes, want)
			}
			if got := e.clock.elapsed(); got != 4*time.Second {
				t.Errorf("clock ran %s; want exactly 2 settles", got)
			}
		}},
		{"a session whose settle fails is logged at Warn and adds nothing to the settle, and none waits when every settle fails", func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			pa := newPair("p1", "a")
			pb := newPair("p2", "b")
			pa.busy["g-a"], pb.busy["g-b"] = []bool{true}, []bool{true}
			pa.paneRunning["g-a"], pb.paneRunning["g-b"] = true, true
			pb.settleErr = errors.New("no such run")
			e := newEnv(t, pa, pb)

			e.pause("", 0)

			if got := e.clock.elapsed(); got != 4*time.Second {
				t.Errorf("clock ran %s; want exactly 2s once per pass from the resolved settle", got)
			}
			if got := strings.Count(logs.String(), "interrupt settle unreadable"); got != 2 {
				t.Errorf("settle Warn lines = %d; want one per pass; logs: %s", got, logs.String())
			}
			if !strings.Contains(logs.String(), "strand=b") || strings.Contains(logs.String(), "strand=a") {
				t.Errorf("logs = %s; want the Warn to name strand b alone", logs.String())
			}

			pa = newPair("p1", "a")
			pa.busy["g-a"] = []bool{true}
			pa.paneRunning["g-a"] = true
			pa.settleErr = errors.New("no such run")
			e = newEnv(t, pa)

			e.pause("", 0)

			if got := e.clock.elapsed(); got != 0 {
				t.Errorf("clock ran %s with every settle failing; want it unmoved", got)
			}
		}},
		{"a second Esc whose settle leaves no running turn on the pane is interrupted", func(t *testing.T) {
			p := newPair("p1", "a")
			// The readings are the grace's probe, the check before each Esc, then the one after the second.
			p.busy["g-a"] = []bool{true, true, true, false}
			e := newEnv(t, p)

			report := e.pause("", 0)

			if len(p.interrupts) != 2 || !reflect.DeepEqual(report.Interrupted, []string{"a"}) || len(report.StillBusy) != 0 {
				t.Errorf("interrupts %v and report %+v; want two Esc and a interrupted", p.interrupts, report)
			}
		}},
		{"a guarded second Esc that finds no running turn ends interrupted", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			p.interruptErrs["g-a"] = []error{nil, fmt.Errorf("%w: strand g-a", shuttleengine.ErrNoRunningTurn)}
			e := newEnv(t, p)

			report := e.pause("", 0)

			if len(p.interrupts) != 2 || !reflect.DeepEqual(report.Interrupted, []string{"a"}) || p.paneReads != 0 {
				t.Errorf("interrupts %v, pane reads %d and report %+v; want two Esc, a interrupted and no pane reading", p.interrupts, p.paneReads, report)
			}
		}},
		{"an open rewind picker found by the guarded second Esc is refused", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			p.interruptErrs["g-a"] = []error{nil, fmt.Errorf("%w: strand g-a: one interrupt key closed it", shuttleengine.ErrRewindPickerOpen)}
			e := newEnv(t, p)

			report := e.pause("", 0)

			if len(p.interrupts) != 2 || len(report.Refused) != 1 || !strings.Contains(report.Refused[0].Reason, "rewind picker was open") {
				t.Errorf("interrupts %v and report %+v; want two Esc and a refused for the picker", p.interrupts, report)
			}
		}},
		{"a running state whose first guarded Esc finds no running turn is no_running_turn and stays recorded", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			p.interruptErrs["g-a"] = []error{fmt.Errorf("%w: strand g-a", shuttleengine.ErrNoRunningTurn)}
			e := newEnv(t, p)

			report := e.pause("", 0)

			if len(p.interrupts) != 1 || !reflect.DeepEqual(report.NoRunningTurn, []string{"a"}) || len(report.Interrupted)+len(report.AlreadyIdle) != 0 {
				t.Errorf("interrupts %v and report %+v; want one Esc and a no_running_turn", p.interrupts, report)
			}
			if live := e.record().Live; len(live) != 1 || !reflect.DeepEqual(live[0].Sessions, []pauserecord.Session{recorded("p1", "a")}) {
				t.Errorf("live entries = %+v; want the session still recorded", live)
			}
		}},
		{"a turn the pane does not show at either Esc or after the second is turn_not_shown alone and stays recorded", func(t *testing.T) {
			notShown := fmt.Errorf("%w (strand g-a)", shuttleengine.ErrTurnNotShown)
			for _, errs := range [][]error{{notShown}, {nil, notShown}, {nil, nil}} {
				p := newPair("p1", "a")
				p.busy["g-a"] = []bool{true}
				p.interruptErrs["g-a"] = errs
				e := newEnv(t, p)

				report := e.pause("", 0)

				if len(p.interrupts) != len(errs) || !reflect.DeepEqual(report.TurnNotShown, []string{"a"}) ||
					len(report.NoRunningTurn)+len(report.Interrupted)+len(report.AlreadyIdle)+len(report.Refused) != 0 {
					t.Errorf("interrupts %v and report %+v; want %d Esc and a turn_not_shown alone", p.interrupts, report, len(errs))
				}
				if live := e.record().Live; len(live) != 1 || !reflect.DeepEqual(live[0].Sessions, []pauserecord.Session{recorded("p1", "a")}) {
					t.Errorf("live entries = %+v; want the session still recorded", live)
				}
			}
		}},
		{"a background session holds no grace, gets no Esc, is not recorded and is listed with its tasks", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{false}
			p.background["g-a"] = []string{"sleep 600", "lym loom step"}
			e := newEnv(t, p)

			report := e.pause("", 10*time.Second)

			want := []BackgroundSession{{Strand: "a", Slug: "p1", Tasks: []string{"sleep 600", "lym loom step"}}}
			if !reflect.DeepEqual(report.Background, want) || len(p.interrupts) != 0 || e.clock.elapsed() != 0 {
				t.Errorf("report %+v, interrupts %v, clock %s; want the background listed, no Esc and no grace", report, p.interrupts, e.clock.elapsed())
			}
			if live := e.record().Live; len(live) != 1 || len(live[0].Sessions) != 0 {
				t.Errorf("live entries = %+v; want one with no sessions", live)
			}
		}},
		{"an open rewind picker found by the guarded Esc is refused with its message", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			p.interruptErrs["g-a"] = []error{fmt.Errorf("%w: strand g-a: one interrupt key closed it", shuttleengine.ErrRewindPickerOpen)}
			e := newEnv(t, p)

			report := e.pause("", 0)

			if len(p.interrupts) != 1 || len(report.Refused) != 1 || !strings.Contains(report.Refused[0].Reason, "rewind picker was open") {
				t.Errorf("interrupts %v and report %+v; want one Esc and a refused for the picker", p.interrupts, report)
			}
		}},
		{"a failed guard capture is refused", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			p.interruptErrs["g-a"] = []error{errors.New("shuttle: capture strand \"g-a\"'s pane before the interrupt: boom")}
			e := newEnv(t, p)

			report := e.pause("", 0)

			if len(report.Refused) != 1 || !strings.Contains(report.Refused[0].Reason, "boom") {
				t.Errorf("report = %+v; want a refused naming the capture failure", report)
			}
		}},
		{"a resume during the settle sends no second Esc", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			e := newEnv(t, p)
			p.onInterrupt = func(string) {
				e.clock.onSleep = func() {
					if _, err := e.resume(""); err != nil {
						t.Error(err)
					}
				}
			}

			report := e.pause("", 0)

			if len(p.interrupts) != 1 || !report.ResumedDuringGrace {
				t.Errorf("interrupts %v, resumed during grace %v; want one Esc and the flag", p.interrupts, report.ResumedDuringGrace)
			}
		}},
		{"a failed background or pane reading is refused with its prefix", func(t *testing.T) {
			p := newPair("p1", "a", "b")
			boom := errors.New("boom")
			p.busy["g-a"], p.busy["g-b"] = []bool{false}, []bool{true}
			p.backgroundErr["g-a"] = boom
			p.paneErr["g-b"] = boom
			e := newEnv(t, p)

			report := e.pause("", 0)

			if !reflect.DeepEqual(p.interrupts, []string{"g-b", "g-b"}) || len(report.Refused) != 2 {
				t.Fatalf("interrupts %v and report %+v; want only b interrupted, twice, and two refused", p.interrupts, report)
			}
			if got := report.Refused[0]; got.Strand != "a" || !strings.HasPrefix(got.Reason, "background reading failed: ") {
				t.Errorf("first refusal = %+v; want a's background reading", got)
			}
			if got := report.Refused[1]; got.Strand != "b" || !strings.HasPrefix(got.Reason, "pane reading failed: ") {
				t.Errorf("second refusal = %+v; want b's pane reading", got)
			}
		}},
		{"the caller's own strand is skipped", func(t *testing.T) {
			p := newPair("p1", "a", "b")
			p.busy["g-a"], p.busy["g-b"] = []bool{true}, []bool{true, false}
			e := newEnv(t, p)
			e.caller = "a"

			report := e.pause("", 0)

			if !reflect.DeepEqual(p.interrupts, []string{"g-b"}) || len(report.Skipped) != 1 || report.Skipped[0].Strand != "a" {
				t.Errorf("interrupts %v and skipped %+v; want only b interrupted and a skipped", p.interrupts, report.Skipped)
			}
		}},
		{"nothing running writes the entry with empty lists", func(t *testing.T) {
			e := newEnv(t)
			e.caller = "ignored"

			report := e.pause("", 0)

			record := e.record()
			if len(record.Live) != 1 || record.Live[0].Caller != "ignored" || len(record.Live[0].Sessions) != 0 {
				t.Errorf("record = %+v; want one entry with no sessions", record)
			}
			if len(report.Interrupted)+len(report.StillBusy)+len(report.GoProducers)+len(report.NetOps) != 0 {
				t.Errorf("report = %+v; want empty lists", report)
			}
		}},
		{"a repeated pause adds no entry and interrupts only sessions busy now", func(t *testing.T) {
			p := newPair("p1", "a", "b")
			p.busy["g-a"], p.busy["g-b"] = []bool{true, true, false}, []bool{false}
			e := newEnv(t, p)
			e.pause("", 0)

			p.busy["g-a"], p.busy["g-b"] = []bool{false}, []bool{true, true, false}
			report := e.pause("", 0)

			if !report.AlreadyPaused || len(e.record().Live) != 1 {
				t.Errorf("already paused %v, live entries %d; want a repeat that adds none", report.AlreadyPaused, len(e.record().Live))
			}
			if want := []string{"g-a", "g-b"}; !reflect.DeepEqual(p.interrupts, want) {
				t.Errorf("interrupts = %v; want %v, one per pause", p.interrupts, want)
			}
		}},
		{"a request's Caller labels the added entry and adds none over a live entry of the scope", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)

			first, err := Pause(e.deps(), PauseRequest{Slug: "p1", Caller: "first"})
			if err != nil {
				t.Fatal(err)
			}
			if record := e.record(); first.AlreadyPaused || len(record.Live) != 1 || record.Live[0].Caller != "first" {
				t.Errorf("record = %+v, already paused %v; want one entry carrying the request's caller", record, first.AlreadyPaused)
			}

			second, err := Pause(e.deps(), PauseRequest{Slug: "p1", Caller: "other"})
			if err != nil {
				t.Fatal(err)
			}
			if record := e.record(); !second.AlreadyPaused || len(record.Live) != 1 || record.Live[0].Caller != "first" {
				t.Errorf("record = %+v, already paused %v; want the standing entry kept and none added", record, second.AlreadyPaused)
			}
		}},
		{"a pause with no lym reason over a lym entry clears its reason, and one with a reason keeps the standing one", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			lymReason := func(reason string) string {
				if _, err := Pause(e.deps(), PauseRequest{Slug: "p1", LymReason: reason}); err != nil {
					t.Fatal(err)
				}
				return e.record().Live[0].LymReason
			}

			lymReason("origin moved")
			if got := lymReason("the wake stopped it"); got != "origin moved" {
				t.Errorf("lym reason after a second lym pause = %q; want %q", got, "origin moved")
			}
			if got := lymReason(""); got != "" {
				t.Errorf("lym reason after a plain pause = %q; want none", got)
			}
		}},
		{"a hold of a slug with no entry writes one live entry carrying the reason", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))

			report, err := Pause(e.deps(), PauseRequest{Slug: "p1", HoldReason: "waits on review"})

			live := e.record().Live
			if err != nil || report.AlreadyPaused || len(live) != 1 || live[0].Scope != "p1" || live[0].HoldReason != "waits on review" {
				t.Errorf("report %+v, err %v, live %+v; want one live p1 entry carrying the reason", report, err, live)
			}
		}},
		{"a hold over a live entry of the slug sets the reason on it, adds none and reports already paused", func(t *testing.T) {
			now := newFakeClock().Now()
			tests := []struct {
				name  string
				entry pauserecord.Entry
			}{
				{"an operator's slug pause", pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL"}},
				{"a bolt-hold entry", pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: pauserecord.BoltHoldCaller, Machine: "oslo"}},
			}
			for _, tc := range tests {
				e := newEnv(t, newPair("p1"))
				e.seedLive(tc.entry)

				report, err := Pause(e.deps(), PauseRequest{Slug: "p1", HoldReason: "waits on review", Caller: "other"})

				live := e.record().Live
				if err != nil || !report.AlreadyPaused || len(live) != 1 {
					t.Fatalf("%s: report %+v, err %v, live %+v; want one entry and already paused", tc.name, report, err, live)
				}
				if live[0].HoldReason != "waits on review" || live[0].Caller != tc.entry.Caller || live[0].Machine != tc.entry.Machine || !live[0].PausedAt.Equal(now) {
					t.Errorf("%s: live entry = %+v; want the reason set and caller %q, machine %q and pause time kept", tc.name, live[0], tc.entry.Caller, tc.entry.Machine)
				}
			}
		}},
		{"a hold with no slug is refused and writes no entry", func(t *testing.T) {
			e := newEnv(t, newPair("p1", "a"))

			_, err := Pause(e.deps(), PauseRequest{HoldReason: "waits on review"})

			if !errors.Is(err, holdNeedsSlugRefusal) {
				t.Errorf("err = %v; want holdNeedsSlugRefusal", err)
			}
			if live := e.record().Live; len(live) != 0 {
				t.Errorf("live entries = %+v; want none", live)
			}
		}},
		{"an entry resumed during the grace sends no Esc and the report says so", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			e := newEnv(t, p)
			e.clock.onSleep = func() {
				if _, err := e.resume(""); err != nil {
					t.Error(err)
				}
			}

			report := e.pause("", 10*time.Second)

			if len(p.interrupts) != 0 || !report.ResumedDuringGrace {
				t.Errorf("interrupts %v, resumed during grace %v; want no Esc and the flag", p.interrupts, report.ResumedDuringGrace)
			}
		}},
		{"a slug pause under a live hub entry owns only the sessions no entry owns", func(t *testing.T) {
			p := newPair("p1", "a", "b")
			p.busy["g-a"], p.busy["g-b"] = []bool{true}, []bool{true, false}
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))

			report := e.pause("p1", 0)

			if !reflect.DeepEqual(p.interrupts, []string{"g-b"}) || len(report.Skipped) != 1 || report.Skipped[0].Strand != "a" {
				t.Errorf("interrupts %v and skipped %+v; want b interrupted and a skipped as owned", p.interrupts, report.Skipped)
			}
			var slugOwned []pauserecord.Session
			for _, entry := range e.record().Live {
				if entry.Scope == "p1" {
					slugOwned = entry.Sessions
				}
			}
			if !reflect.DeepEqual(slugOwned, []pauserecord.Session{recorded("p1", "b")}) {
				t.Errorf("slug entry sessions = %+v; want only b", slugOwned)
			}
		}},
		{"a pane refusal is reported as refused", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			p.interruptErrs["g-a"] = []error{fmt.Errorf("%w: strand g-a", shuttleengine.ErrPaneNotReady)}
			e := newEnv(t, p)

			report := e.pause("", 0)

			if len(report.Refused) != 1 || report.Refused[0].Strand != "a" || len(report.StillBusy) != 0 {
				t.Errorf("report = %+v; want a refused", report)
			}
		}},
		{"the report names network operations, held branches, waiters, Go producers and the slug-only holds", func(t *testing.T) {
			world := func() *env {
				p2 := newPair("p2")
				p2.producer, p2.running = "Plan-Write", true
				e := newEnv(t, newPair("p1", "a"), p2)
				e.netOps = []pauserecord.NetOp{
					{Op: "fetch", Strand: "x", Slug: "p1"},
					{Op: "push", Strand: "y", Slug: "p2", UnderParentLock: true},
				}
				base := e.clock.Now()
				e.locks = []parentlock.Entry{{
					Record: parentlock.Record{Branch: "main", Owner: parentlock.Owner{Slug: "p1"}},
					Waiters: []parentlock.Ticket{
						{Owner: parentlock.Owner{Slug: "p3"}, QueuedAt: base.Add(2 * time.Second)},
						{Owner: parentlock.Owner{Slug: "p2"}, QueuedAt: base.Add(time.Second)},
					},
				}}
				return e
			}

			report := world().pause("", 0)

			wantNet := []NetOpReport{{Op: "fetch", Strand: "x", Slug: "p1"}, {Op: "push", Strand: "y", Slug: "p2", UnderParentLock: true}}
			if !reflect.DeepEqual(report.NetOps, wantNet) {
				t.Errorf("net ops = %+v; want %+v", report.NetOps, wantNet)
			}
			wantHolds := holdReport{
				Held:    []HeldBranch{{Branch: "main", Slug: "p1", Queued: []string{"p2", "p3"}}},
				Waiting: []WaitingRun{{Slug: "p2", Branch: "main", Behind: []string{"p3"}}, {Slug: "p3", Branch: "main", Behind: []string{}}},
			}
			if !reflect.DeepEqual(report.Holds, wantHolds) {
				t.Errorf("holds = %+v; want %+v", report.Holds, wantHolds)
			}
			if want := []GoProducer{{Slug: "p2", Producer: "Plan-Write"}}; !reflect.DeepEqual(report.GoProducers, want) {
				t.Errorf("go producers = %+v; want %+v", report.GoProducers, want)
			}

			slugOnly := world().pause("p1", 0)
			if len(slugOnly.Holds.Waiting) != 0 || len(slugOnly.NetOps) != 1 || len(slugOnly.GoProducers) != 0 {
				t.Errorf("slug pause report = %+v; want p1's holds and operations only", slugOnly)
			}
		}},
		{"the report names the orch's case under a hub entry and none under a slug entry", func(t *testing.T) {
			cases := []struct {
				caller          string
				watcherLive     bool
				beamWatcherLive bool
				slug            string
				want            OrchCase
			}{
				{orchStrand, true, false, "", OrchRanPause},
				{beamOrchStrand, false, false, "", OrchRanPause},
				{foreignOrchStrand, true, false, "", OrchDelegated},
				{"", true, false, "", OrchDelegated},
				{"", false, true, "", OrchDelegated},
				{"", false, false, "", OrchNotInterrupted},
				{"", true, true, "p1", ""},
			}
			for _, tc := range cases {
				e := newEnv(t, newPair("p1"))
				e.caller, e.watcherLive = tc.caller, tc.watcherLive
				e.orchStrand = "g-orch"
				e.beamOrchs = []*beamOrch{{strand: "g-beam", name: beamOrchStrand, watcherLive: tc.beamWatcherLive}}
				if got := e.pause(tc.slug, 0).Orch; got != tc.want {
					t.Errorf("caller %q, watcher %v, beam watcher %v, slug %q: orch case = %q; want %q", tc.caller, tc.watcherLive, tc.beamWatcherLive, tc.slug, got, tc.want)
				}
			}
		}},
		{"a run another machine owns is refused naming it, with no entry written and no intent recorded", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			recordCalls := 0

			_, err := Pause(e.deps(), PauseRequest{
				Slug:   "p1",
				Owner:  func() (string, string, error) { return "other", "beam", nil },
				Record: func(string, pauserecord.HoldLift) error { recordCalls++; return nil },
			})

			if err == nil || !strings.Contains(err.Error(), "machine other") || !strings.Contains(err.Error(), `"lym adopt beam"`) {
				t.Errorf("err = %v; want a refusal naming the owner and lym adopt", err)
			}
			if live := e.record().Live; len(live) != 0 || recordCalls != 0 {
				t.Errorf("live entries %+v, Record calls %d; want none of either", live, recordCalls)
			}
		}},
		{"Record is called once the entry is on disk with its hold, which a plain pause keeps and a new hold replaces whole", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			type hold struct {
				reason string
				lift   pauserecord.HoldLift
			}
			var liveAtCall []int
			var recorded []hold
			record := func(holdReason string, lift pauserecord.HoldLift) error {
				liveAtCall = append(liveAtCall, len(e.record().Live))
				recorded = append(recorded, hold{holdReason, lift})
				return nil
			}
			untilLanded := hold{"waits on other", pauserecord.HoldLift{Landed: "other"}}
			unnamed := hold{reason: "waits on review"}

			for _, next := range []hold{{}, untilLanded, {}, unnamed} {
				if _, err := Pause(e.deps(), PauseRequest{Slug: "p1", HoldReason: next.reason, HoldLift: next.lift, Record: record}); err != nil {
					t.Fatal(err)
				}
			}

			if !reflect.DeepEqual(liveAtCall, []int{1, 1, 1, 1}) {
				t.Errorf("live entries at each Record call = %v; want the entry on disk every time", liveAtCall)
			}
			if want := []hold{{}, untilLanded, untilLanded, unnamed}; !reflect.DeepEqual(recorded, want) {
				t.Errorf("holds given to Record = %+v; want %+v", recorded, want)
			}
		}},
		{"a Record error ends the pause before any Esc with its way forward and leaves the entry live", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			e := newEnv(t, p)
			boom := errors.New("boom")

			_, err := Pause(e.deps(), PauseRequest{Slug: "p1", Record: func(string, pauserecord.HoldLift) error { return boom }})

			if !errors.Is(err, boom) || !strings.Contains(err.Error(), `fix the cause, then run "lym tender pause p1" again`) {
				t.Errorf("err = %v; want the wrapped error with its way forward", err)
			}
			if live := e.record().Live; len(live) != 1 || len(p.interrupts) != 0 {
				t.Errorf("live entries %+v, interrupts %v; want the entry live and no Esc", live, p.interrupts)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestPause_RacingResumeLeavesADecodableRecord(t *testing.T) {
	tiergate.Require(t, 0)
	p := newPair("p1", "a")
	p.busy["g-a"] = []bool{true}
	e := newEnv(t, p)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := Pause(e.deps(), PauseRequest{}); err != nil {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		for {
			report, err := e.resume("")
			if err != nil {
				t.Error(err)
				return
			}
			if len(report.Resumed) > 0 {
				return
			}
		}
	}()
	wg.Wait()

	record := e.record()
	if len(record.Live) != 0 || len(record.Resumed) != 1 {
		t.Errorf("record = %+v; want the one entry resumed", record)
	}
	if len(p.interrupts) > maxInterrupts {
		t.Errorf("interrupts = %v; want at most %d", p.interrupts, maxInterrupts)
	}
}
