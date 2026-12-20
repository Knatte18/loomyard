package orchengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	testRolePath         = "/orch/role.md"
	testNoteTemplatePath = "/orch/note-template.md"
)

func seedStencils(t *testing.T) string {
	t.Helper()
	return stencilkit.Seed(t)
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }

// fakeSession scripts the Session seam; event offsets are indexes into events.
type fakeSession struct {
	alive bool
	// exited makes a strand that is not alive read as exited in its pane instead of down.
	exited  bool
	events  []shuttleengine.Event
	usage   map[string]int // Turn-end message to tokens; a missing message is unknown.
	idle    bool           // Answered by SessionIdle, which the hub pause and the restart for the tenting switch read.
	idleSeq []bool         // Consumed before idle.
	// calls lists the steps the fake creel accepted in order, "send:<text>" for a post or a text inject, "clear", "reload-plugins", "skills:<list>" and "compact:<focus>", then every interrupt.
	calls        []string
	tokenAsks    []string
	onSend       func()
	onAlive      func()
	onReadEvents func()

	skillLoads  map[string]shuttleengine.SkillLoadReport    // Turn-end message to the report ClassifySkillLoad answers, else a report with every skill loaded.
	autoCompact map[string]shuttleengine.CompactionBoundary // Turn-end message to a main-chain compaction boundary CompactedSince finds through it.
	limits      map[string]shuttleengine.UsageLimit         // Turn-end message to the reading UsageLimit answers, else no limit.

	sessionState    shuttleengine.SessionState // Answered by SessionState while stateErr is nil.
	sessionStateErr error                      // Returned by every SessionState while set.
	sessionStartAt  time.Time                  // Answered by SessionState as the newest session-start time.
	sessionSinces   []time.Time                // Consumed one per SessionState call, which the watcher's per-tick session id read makes one more per tick, into the answered state's Since, the last one sticking, while it is not empty.
	sessionID       string                     // Answered by SessionState as the reading's session id.

	// interruptErrs is consumed in order by Interrupt, which answers nil once it is drained.
	interruptErrs []error
	// settle is the InterruptSettle answer.
	settle time.Duration
	// settleErr is returned by every InterruptSettle while set.
	settleErr error
	// strandNameErr is returned by every StrandName while set.
	strandNameErr error

	// switches is the turn-end message to the answer SwitchAccountOnLimit gives, else false.
	switches map[string]bool
	// switchErr is returned by every SwitchAccountOnLimit while set.
	switchErr error
	// switchAsks lists the turn-end messages SwitchAccountOnLimit was asked about.
	switchAsks []string
	// refusals is the turn-end message to the answer RefusedResume gives, else false.
	refusals map[string]bool
	// refusedAsks lists the turn-end messages RefusedResume was asked about.
	refusedAsks []string
	// refusedErr is returned by every RefusedResume while set.
	refusedErr error
	// readGUIDs lists the strand guid each ReadEvents call named.
	readGUIDs []string
	// tentingChanged is the answer TentingChanged gives, and tentingErr its error while set.
	tentingChanged bool
	tentingErr     error
	// tentingAsks counts the TentingChanged calls.
	tentingAsks int
}

func (f *fakeSession) TentingChanged(string) (bool, error) {
	f.tentingAsks++
	return f.tentingChanged, f.tentingErr
}

func (f *fakeSession) SessionState(string) (shuttleengine.RunSessionState, error) {
	if f.sessionStateErr != nil {
		return shuttleengine.RunSessionState{}, f.sessionStateErr
	}
	state := f.sessionState
	if len(f.sessionSinces) > 0 {
		state.Since = f.sessionSinces[0]
		if len(f.sessionSinces) > 1 {
			f.sessionSinces = f.sessionSinces[1:]
		}
	}
	return shuttleengine.RunSessionState{State: state, SessionStartAt: f.sessionStartAt, SessionID: f.sessionID}, nil
}

// fakeOrchStrandName is the name the fake session answers for every strand.
const fakeOrchStrandName = "tst:orch"

func (f *fakeSession) StrandName(string) (string, error) {
	if f.strandNameErr != nil {
		return "", f.strandNameErr
	}
	return fakeOrchStrandName, nil
}

func (f *fakeSession) ClassifySkillLoad(guid string, turnEnd shuttleengine.Event, skills []string) (shuttleengine.SkillLoadReport, error) {
	if report, ok := f.skillLoads[turnEnd.Message]; ok {
		return report, nil
	}
	return shuttleengine.SkillLoadReport{Verified: true, Loaded: skills}, nil
}

func (f *fakeSession) CompactedSince(guid string, turnEnd shuttleengine.Event, since time.Time) (shuttleengine.CompactionBoundary, bool, error) {
	b, ok := f.autoCompact[turnEnd.Message]
	return b, ok && b.At.After(since), nil
}

func (f *fakeSession) UsageLimit(guid string, turnEnd shuttleengine.Event) (shuttleengine.UsageLimit, error) {
	return f.limits[turnEnd.Message], nil
}

func (f *fakeSession) SwitchAccountOnLimit(guid string, turnEnd shuttleengine.Event) (bool, error) {
	f.switchAsks = append(f.switchAsks, turnEnd.Message)
	return f.switches[turnEnd.Message], f.switchErr
}

func (f *fakeSession) RefusedResume(guid string, turnEnd shuttleengine.Event) (bool, error) {
	f.refusedAsks = append(f.refusedAsks, turnEnd.Message)
	return f.refusals[turnEnd.Message], f.refusedErr
}

func (f *fakeSession) StrandPresence(string) (StrandPresence, error) {
	if f.onAlive != nil {
		f.onAlive()
	}
	switch {
	case f.alive:
		return StrandLive, nil
	case f.exited:
		return StrandExited, nil
	}
	return StrandDown, nil
}

func (f *fakeSession) ReadEvents(guid string, offset int64) ([]shuttleengine.Event, int64, error) {
	f.readGUIDs = append(f.readGUIDs, guid)
	if f.onReadEvents != nil {
		f.onReadEvents()
	}
	if offset > int64(len(f.events)) {
		offset = int64(len(f.events))
	}
	return append([]shuttleengine.Event(nil), f.events[offset:]...), int64(len(f.events)), nil
}

func (f *fakeSession) ContextTokens(guid string, ev shuttleengine.Event) (shuttleengine.ContextReading, error) {
	f.tokenAsks = append(f.tokenAsks, ev.Message)
	n, ok := f.usage[ev.Message]
	return shuttleengine.ContextReading{Tokens: n, Known: ok}, nil
}

func (f *fakeSession) SessionIdle(string) (shuttleengine.IdleProbe, error) {
	idle := f.idle
	if len(f.idleSeq) > 0 {
		idle = f.idleSeq[0]
		f.idleSeq = f.idleSeq[1:]
	}
	return shuttleengine.IdleProbe{Idle: idle}, nil
}

func (f *fakeSession) Interrupt(string) error {
	f.calls = append(f.calls, interruptCall)
	if len(f.interruptErrs) == 0 {
		return nil
	}
	err := f.interruptErrs[0]
	f.interruptErrs = f.interruptErrs[1:]
	return err
}

func (f *fakeSession) InterruptSettle(guid string) (time.Duration, error) {
	if f.settleErr != nil {
		return 0, f.settleErr
	}
	return f.settle, nil
}

func (f *fakeSession) count(prefix string) int {
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

var errBoom = errors.New("boom")

// reloadPluginsCall is the call the fake records for the plugins step.
const reloadPluginsCall = "reload-plugins"

// interruptCall is the call the fake records for an interrupt.
const interruptCall = "interrupt"

// callOf spells an inject the way fakeSession.calls records it.
func callOf(step CreelStep) string {
	switch step.Command {
	case "":
		return "send:" + step.Text
	case commandCompact:
		return "compact:" + step.Argument
	case commandLoadSkills:
		return "skills:" + strings.ReplaceAll(step.Argument, " ", ",")
	}
	return step.Command
}

type watchEnv struct {
	t     *testing.T
	w     *Watcher
	s     *fakeSession
	c     *fakeCreel
	clock *fakeClock
	paths Paths
	stDir string
	cfg   Config
	// pausePath is the pause record the watcher is told.
	pausePath string

	skills []string // The skill list the watcher reloads, set before newWatcher.

	// calls lists the restarts the watcher ran, "resume", "fresh" or "exited".
	calls []string
	// failWith, when set, is what every restart returns instead of moving the state.
	failWith error
}

func stop(msg string) shuttleengine.Event {
	return shuttleengine.Event{Kind: shuttleengine.EventStop, Message: msg}
}

func ask(msg string) shuttleengine.Event {
	return shuttleengine.Event{Kind: shuttleengine.EventAsk, Message: msg}
}

// newWatchEnv builds an idle orch state on strand s1 with threshold 1000, grace 10s, timeout 100s.
// The fake creel lands every inject at once, sent at the clock's time, until a test scripts an outcome.
func newWatchEnv(t *testing.T) *watchEnv {
	t.Helper()
	e := &watchEnv{
		t:     t,
		paths: testPaths(t),
		stDir: seedStencils(t),
		s:     &fakeSession{alive: true, idle: true, usage: map[string]int{}},
		c:     &fakeCreel{autoLand: true},
		cfg:   Config{ThresholdTokens: 1000, IdleGraceS: 10, HandoffTimeoutS: 100, CycleMode: CycleClear},
		clock: &fakeClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
	}
	e.c.clock = func() time.Time { return e.clock.now }
	e.c.onSend = func(mail bool, step CreelStep, body string) {
		switch {
		case mail:
			e.s.calls = append(e.s.calls, "send:"+body)
		default:
			e.s.calls = append(e.s.calls, callOf(step))
		}
		if e.s.onSend != nil {
			e.s.onSend()
		}
	}
	e.pausePath = filepath.Join(t.TempDir(), "pause", pauserecord.RecordFileName)
	if err := SaveState(e.paths, State{Strand: "s1", Phase: PhaseIdle}); err != nil {
		t.Fatal(err)
	}
	e.w = e.newWatcher()
	return e
}

func (e *watchEnv) newWatcher() *Watcher {
	w := NewWatcher(e.s, e.c, e.cfg, e.paths, e.stDir, e.skills, e.clock)
	w.WatchPause(PauseWatch{RecordPath: e.pausePath, Alive: func(int, string) bool { return true }})
	return w
}

// breakRoleRender rebuilds the watcher with a role path under a regular file, so every role-file render fails.
func (e *watchEnv) breakRoleRender() {
	e.t.Helper()
	blocker := filepath.Join(e.t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.paths.RolePath = filepath.Join(blocker, "role.md")
	e.w = e.newWatcher()
}

func (e *watchEnv) tick() {
	e.t.Helper()
	done, err := e.w.Tick()
	if err != nil || done {
		e.t.Fatalf("Tick = %v, %v", done, err)
	}
}

func (e *watchEnv) tickErr() error {
	e.t.Helper()
	_, err := e.w.Tick()
	if err == nil {
		e.t.Fatal("Tick: expected an error")
	}
	return err
}

func (e *watchEnv) state() State {
	e.t.Helper()
	st, err := LoadState(e.paths)
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *watchEnv) setState(mut func(*State)) {
	e.t.Helper()
	st := e.state()
	mut(&st)
	if err := SaveState(e.paths, st); err != nil {
		e.t.Fatal(err)
	}
}

// lastInjectID returns the id of the newest inject the fake creel accepted.
func (e *watchEnv) lastInjectID() int64 {
	e.t.Helper()
	if len(e.c.injects) == 0 {
		e.t.Fatal("no inject was accepted")
	}
	return e.c.injects[len(e.c.injects)-1].ID
}

// setOutcome scripts where inject id stands, ahead of the fake's own landing.
func (e *watchEnv) setOutcome(id int64, outcome CreelOutcome) {
	if e.c.outcomes == nil {
		e.c.outcomes = map[int64]CreelOutcome{}
	}
	e.c.outcomes[id] = outcome
}

// reply leaves the orch's reply to the pending note request in the watcher's mailbox.
func (e *watchEnv) reply(body string) {
	e.t.Helper()
	e.c.mailbox = append(e.c.mailbox, CreelMessage{ID: int64(100 + len(e.c.mailbox)), From: fakeOrchStrandName, ReplyTo: e.state().RequestID, Body: body})
}

// forgetLastSend rewinds the state to the instant after the newest post or inject was persisted and before creel answered it:
// the step is pending with no id.
// It returns the journal entry creel holds for that request.
func (e *watchEnv) forgetLastSend() CreelSent {
	e.t.Helper()
	var (
		lastID int64
		mail   bool
		step   CreelStep
		body   string
	)
	for _, post := range e.c.posts {
		if post.ID > lastID {
			lastID, mail, body = post.ID, true, post.Body
		}
	}
	for _, inject := range e.c.injects {
		if inject.ID > lastID {
			lastID, mail, step = inject.ID, false, inject.Step
		}
	}
	st := e.state()
	pending := PendingStep{Mail: mail, Command: step.Command, Argument: step.Argument, Text: step.Text, PersistedAt: e.clock.now}
	entry := CreelSent{ID: 900, At: e.clock.now, Mail: mail, Step: step, Subject: step.Text}
	if mail {
		pending.Text = body
		st.RequestID = 0
		entry.Subject, _, _ = strings.Cut(body, "\n")
	}
	st.Pending, st.PhaseInjected = &pending, false
	if err := SaveState(e.paths, st); err != nil {
		e.t.Fatal(err)
	}
	return entry
}

// injectHandoff makes one over-threshold turn end and ticks until the note request is posted.
func (e *watchEnv) injectHandoff() {
	e.t.Helper()
	e.s.usage["a"] = 2000
	e.s.events = append(e.s.events, stop("a"))
	e.tick()
	e.clock.advance(11 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseHandoffRequested {
		e.t.Fatalf("phase after inject = %s", st.Phase)
	}
}

func (e *watchEnv) writeHandoff() string {
	e.t.Helper()
	path := e.state().PendingHandoff
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("handoff"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return path
}

// reachClearing completes the note so the state is clearing with the clear sent.
func (e *watchEnv) reachClearing() {
	e.t.Helper()
	e.injectHandoff()
	e.finishNote()
	if st := e.state(); st.Phase != PhaseClearing {
		e.t.Fatalf("phase = %s, want clearing", st.Phase)
	}
}

// reachResuming continues from reachClearing until the resume pointer is sent:
// the plugins reload on one tick, the pointer on the next.
func (e *watchEnv) reachResuming() {
	e.t.Helper()
	e.reachClearing()
	e.tick()
	e.tick()
	if st := e.state(); st.Phase != PhaseResuming {
		e.t.Fatalf("phase = %s, want resuming", st.Phase)
	}
}

// reachReloadStep drives a clear cycle until the reload's step is queued and its inject typed.
// The skills and retry steps need the watcher told its skills first.
func (e *watchEnv) reachReloadStep(step int) {
	e.t.Helper()
	e.reachClearing()
	e.tick() // the clear typed: resuming, the plugins reload queued
	if step == ReloadStepPlugins {
		return
	}
	e.tick() // the plugins reload typed: the skills load queued, or the pointer with no skills
	if step == ReloadStepSkills || len(e.skills) == 0 {
		return
	}
	if step == ReloadStepRetry {
		e.s.skillLoads = map[string]shuttleengine.SkillLoadReport{"t1": {Verified: true, Missing: []string{"ly:board"}}}
	}
	e.endTurn("t1")
}

func (e *watchEnv) assertNoCalls() {
	e.t.Helper()
	if len(e.s.calls) != 0 {
		e.t.Fatalf("unexpected calls: %v", e.s.calls)
	}
}

// withCompaction puts the env in compact mode with the soft threshold above the hard cap.
// Only the hard cap and a request fire.
// It rebuilds the watcher.
func (e *watchEnv) withCompaction() *watchEnv {
	e.cfg.CycleMode = CycleCompact
	e.cfg.SoftThresholdTokens = 5000
	e.cfg.SoftIdleS = 60
	e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{}
	e.w = e.newWatcher()
	return e
}

// withSoftTrigger sets soft threshold 500 and soft idle 20s, and rebuilds the watcher.
func (e *watchEnv) withSoftTrigger() *watchEnv {
	e.cfg.SoftThresholdTokens, e.cfg.SoftIdleS = 500, 20
	e.w = e.newWatcher()
	return e
}

// restartStrand is the strand the restarts that withRestarts wires move the state onto.
const restartStrand = "s2"

// withRestarts tells the watcher restarts that record their calls and move the state onto restartStrand.
// A later rebuild of the watcher drops them.
func (e *watchEnv) withRestarts() *watchEnv {
	restart := func(name string) func(State) (State, error) {
		return func(st State) (State, error) {
			e.calls = append(e.calls, name)
			if e.failWith != nil {
				return st, e.failWith
			}
			next := ResetForFreshLaunch(st, restartStrand, e.clock.now)
			if err := SaveState(e.paths, next); err != nil {
				return st, err
			}
			return next, nil
		}
	}
	e.w.WatchRestart(OrchRestart{Resume: restart("resume"), Fresh: restart("fresh"), Exited: restart("exited")})
	return e
}

// stoppedAtUsageLimit ticks, ends a turn on a usage limit and ticks again.
// The watcher reads the limit at the clock's time.
// The limit states no reset time unless the fake session already scripts its limits.
func (e *watchEnv) stoppedAtUsageLimit() *watchEnv {
	e.t.Helper()
	e.tick()
	if e.s.limits == nil {
		e.s.limits = map[string]shuttleengine.UsageLimit{"limited": {Limited: true}}
	}
	e.s.usage["limited"] = 2000
	e.s.events = append(e.s.events, stop("limited"))
	e.tick()
	return e
}

// stopOnLimit scripts the orch's next turn end as a usage limit answered with switched, and appends it.
func (e *watchEnv) stopOnLimit(switched bool) {
	e.s.usage["limited"] = 2000
	e.s.limits = map[string]shuttleengine.UsageLimit{"limited": {Limited: true}}
	e.s.switches = map[string]bool{"limited": switched}
	e.s.events = append(e.s.events, stop("limited"))
}

func (e *watchEnv) compactFocus() string {
	e.t.Helper()
	focus, err := RenderCompactFocus(e.stDir)
	if err != nil {
		e.t.Fatal(err)
	}
	return focus
}

// finishNote writes the pending note and ends a turn, which ticks: the note gate passes and the next step is sent.
func (e *watchEnv) finishNote() {
	e.t.Helper()
	e.writeHandoff()
	e.endTurn("note")
}

// reachCompacting makes one over-threshold turn end and ticks until `/compact` is sent, through the note gate.
func (e *watchEnv) reachCompacting() {
	e.t.Helper()
	e.injectHandoff()
	e.finishNote()
	if st := e.state(); st.Phase != PhaseCompacting {
		e.t.Fatalf("phase = %s, want compacting", st.Phase)
	}
}

// landBoundary makes the transcript of turn end "a" hold a compaction boundary at the given time.
// No turn end follows the boundary, and the context read through "a" is tokens.
func (e *watchEnv) landBoundary(at time.Time, tokens int) {
	e.landBoundaryFollowedBy(at, tokens, 0)
}

// landBoundaryFollowedBy is landBoundary with turnEndsAfter turn ends after the boundary, "a" being the newest.
func (e *watchEnv) landBoundaryFollowedBy(at time.Time, tokens, turnEndsAfter int) {
	e.s.autoCompact["a"] = shuttleengine.CompactionBoundary{At: at, TurnEndsAfter: turnEndsAfter, ReadTurnEndAfter: turnEndsAfter > 0}
	e.s.usage["a"] = tokens
}

func (e *watchEnv) assertCompactCalls(n int) {
	e.t.Helper()
	if got := e.s.count("compact:"); got != n {
		e.t.Fatalf("compact calls = %d, want %d: %v", got, n, e.s.calls)
	}
}

// assertIdleWithHoldReleased fails unless the watcher stayed idle after taking its creel hold:
// the hold released and no note request or inject sent.
func assertIdleWithHoldReleased(t *testing.T, e *watchEnv) {
	t.Helper()
	if st := e.state(); st.Phase != PhaseIdle {
		t.Errorf("phase = %s, want idle", st.Phase)
	}
	if e.c.count("release:") != 1 || len(e.c.posts) != 0 {
		t.Errorf("releases = %d note requests = %d, want the hold released and no note requested", e.c.count("release:"), len(e.c.posts))
	}
}

const pauseGrace = 30 * time.Second

// pauseHub writes a live hub entry paused now with the given grace and caller.
func (e *watchEnv) pauseHub(caller string, grace time.Duration) {
	e.t.Helper()
	entry := pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: e.clock.now, GraceEnd: e.clock.now.Add(grace), Caller: caller}
	_, err := pauserecord.Update(e.pausePath, e.clock.now, func(r *pauserecord.Record) error {
		r.Live = append(r.Live, entry)
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// resumeHub moves every live entry to the resumed list as of now.
func (e *watchEnv) resumeHub() {
	e.t.Helper()
	_, err := pauserecord.Update(e.pausePath, e.clock.now, func(r *pauserecord.Record) error {
		for _, entry := range r.Live {
			entry.ResumedAt = e.clock.now
			r.Resumed = append(r.Resumed, entry)
		}
		r.Live = nil
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *watchEnv) pauseRecord() pauserecord.Record {
	e.t.Helper()
	record, err := pauserecord.Read(e.pausePath)
	if err != nil {
		e.t.Fatal(err)
	}
	return record
}

// orchMarker writes a network operation marker for the orch's strand beside the record.
func (e *watchEnv) orchMarker() {
	e.t.Helper()
	strand, err := agentname.Format("lym", "", agentname.RoleOrch)
	if err != nil {
		e.t.Fatal(err)
	}
	data, err := json.Marshal(pauserecord.NetOp{PID: 1, Strand: strand, Op: "fetch", StartedAt: e.clock.now})
	if err != nil {
		e.t.Fatal(err)
	}
	dir := pauserecord.NetDir(e.pausePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.json"), data, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *watchEnv) callCount(call string) int {
	n := 0
	for _, got := range e.s.calls {
		if got == call {
			n++
		}
	}
	return n
}

// orchSessions lists the orch sessions the record's live and resumed entries own.
func (e *watchEnv) orchSessions() []pauserecord.Session {
	record := e.pauseRecord()
	var sessions []pauserecord.Session
	for _, entry := range append(append([]pauserecord.Entry(nil), record.Live...), record.Resumed...) {
		sessions = append(sessions, entry.Sessions...)
	}
	return sessions
}

// assertPauseLogs checks the pause's guard logs in logs.
// wantInfo counts the "no running turn" Info lines.
// wantPicker counts the "rewind picker" Warn lines.
// Each of those lines must name s1, and the could-not-interrupt Warn must be absent.
func assertPauseLogs(t *testing.T, logs string, wantInfo, wantPicker int) {
	t.Helper()
	if got := strings.Count(logs, "the pause found no running turn on the orch pane"); got != wantInfo {
		t.Errorf("no-running-turn lines = %d; want %d; logs: %s", got, wantInfo, logs)
	}
	if got := strings.Count(logs, "the pause found the rewind picker open on the orch pane"); got != wantPicker {
		t.Errorf("rewind-picker lines = %d; want %d; logs: %s", got, wantPicker, logs)
	}
	if got := strings.Count(logs, "could not interrupt the orch"); got != 0 {
		t.Errorf("could-not-interrupt lines = %d; want 0; logs: %s", got, logs)
	}
	if wantInfo+wantPicker > 0 && !strings.Contains(logs, "s1") {
		t.Errorf("logs do not name the strand s1: %s", logs)
	}
}

// assertRefusals checks that the note request was followed by n refusals to the orch.
// Each must name the note and its template, and differ from the note request.
func (e *watchEnv) assertRefusals(n int) {
	e.t.Helper()
	bodies := e.c.postBodies(fakeOrchStrandName)
	if len(bodies) != n+1 {
		e.t.Fatalf("posts to the orch = %q, want the note request and %d refusals", bodies, n)
	}
	for _, body := range bodies[1:] {
		if body == bodies[0] {
			e.t.Errorf("refusal %q repeats the note request", body)
		}
		for _, want := range []string{e.state().PendingHandoff, e.paths.NoteTemplatePath} {
			if !strings.Contains(body, want) {
				e.t.Errorf("refusal %q must contain %q", body, want)
			}
		}
	}
}

// TestWatcher_CycleFlow drives a whole cycle tick by tick:
// the note request, the clear or the compaction, the reload and the resume.
func TestWatcher_CycleFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type cycleStep struct {
		do    func(e *watchEnv)
		phase Phase
		// sent holds the start of each call the step adds.
		sent  []string
		check func(e *watchEnv)
	}
	tick := func(e *watchEnv) { e.tick() }
	overThreshold := func(e *watchEnv) {
		e.s.usage["a"] = 2000
		e.s.events = append(e.s.events, stop("a"))
		e.tick()
	}
	pastGrace := func(e *watchEnv) {
		e.clock.advance(11 * time.Second)
		e.tick()
	}
	endTurn := func(msg string) func(e *watchEnv) {
		return func(e *watchEnv) { e.endTurn(msg) }
	}
	note := func(e *watchEnv) { e.finishNote() }
	reload := func(afterAction Phase) []cycleStep {
		return []cycleStep{
			{do: tick, phase: afterAction, sent: []string{"skills:" + strings.Join(reloadSkills, ",")}},
			{do: endTurn("skills loaded"), phase: afterAction, sent: []string{"send:"}},
			{do: endTurn("resumed"), phase: PhaseIdle},
		}
	}

	tests := []struct {
		name    string
		setup   func(t *testing.T, e *watchEnv)
		steps   []cycleStep
		trigger string
		// presence counts the presence lines in the pointer.
		presence int
	}{
		{
			name: "Clear",
			setup: func(t *testing.T, e *watchEnv) {
				e.paths.SlackPresencePath = presenceFileIn(t, slackengine.PresenceSlack)
				e.withSkills()
			},
			trigger:  TriggerHard,
			presence: 1,
			steps: append([]cycleStep{
				{do: overThreshold, phase: PhaseIdle},
				{do: pastGrace, phase: PhaseHandoffRequested, sent: []string{"send:"}},
				{do: note, phase: PhaseClearing, sent: []string{"clear"}},
				{do: tick, phase: PhaseResuming, sent: []string{reloadPluginsCall}},
			}, reload(PhaseResuming)...),
		},
		{
			name: "Compact",
			setup: func(t *testing.T, e *watchEnv) {
				e.paths.SlackPresencePath = presenceFileIn(t, slackengine.PresenceSlack)
				e.withCompaction()
				e.withSkills()
			},
			trigger:  TriggerHard,
			presence: 1,
			steps: append([]cycleStep{
				{do: overThreshold, phase: PhaseIdle},
				{do: pastGrace, phase: PhaseHandoffRequested, sent: []string{"send:"}},
				{do: note, phase: PhaseCompacting, sent: []string{"compact:"}, check: func(e *watchEnv) {
					if got, want := e.s.calls[len(e.s.calls)-1], "compact:"+e.compactFocus(); got != want {
						e.t.Errorf("compact call = %q, want %q", got, want)
					}
					if st := e.state(); st.ReadingTurnEnd == nil || st.ReadingTurnEnd.Message != "a" {
						e.t.Errorf("ReadingTurnEnd = %+v, want the turn end a", st.ReadingTurnEnd)
					}
				}},
				{do: func(e *watchEnv) {
					e.landBoundary(e.state().PhaseEnteredAt.Add(time.Second), 150)
					e.tick()
				}, phase: PhaseResuming, sent: []string{reloadPluginsCall}},
			}, reload(PhaseResuming)...),
		},
		{
			name:    "Requested",
			setup:   func(t *testing.T, e *watchEnv) {},
			trigger: TriggerRequested,
			steps: []cycleStep{
				{do: func(e *watchEnv) {
					e.s.usage["a"] = 10
					e.s.events = append(e.s.events, stop("a"))
					if err := RequestCycle(e.paths, CycleClear, e.clock.now); err != nil {
						e.t.Fatal(err)
					}
					e.tick()
				}, phase: PhaseHandoffRequested, sent: []string{"send:"}},
				{do: note, phase: PhaseClearing, sent: []string{"clear"}},
				{do: tick, phase: PhaseResuming, sent: []string{reloadPluginsCall}},
				{do: tick, phase: PhaseResuming, sent: []string{"send:"}},
				{do: endTurn("resumed"), phase: PhaseIdle},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			tt.setup(t, e)
			e.s.usage["resumed"] = 300
			// atSend holds the state saved at the moment of each call, by the call's index.
			var atSend []State
			e.s.onSend = func() { atSend = append(atSend, e.state()) }

			var handoff string
			for i, step := range tt.steps {
				before, holds := len(e.s.calls), e.c.count("hold:")
				step.do(e)
				st := e.state()
				if st.Phase != step.phase {
					t.Fatalf("step %d: phase = %s, want %s", i, st.Phase, step.phase)
				}
				added := e.s.calls[before:]
				if !slices.EqualFunc(added, step.sent, strings.HasPrefix) {
					t.Fatalf("step %d: calls = %q, want ones starting %q", i, added, step.sent)
				}
				if step.check != nil {
					step.check(e)
				}
				if st.Phase == PhaseHandoffRequested && (st.Pending != nil || st.RequestID != e.c.posts[0].ID || !st.PhaseInjected || st.PhaseStrand != "s1" || st.PhaseEventsOffset != 1) {
					t.Errorf("step %d: state = %+v, want the request's id saved and nothing pending", i, st)
				}
				if st.Phase != PhaseIdle && (tt.trigger == TriggerRequested) == st.CycleRequestedAt.IsZero() {
					t.Errorf("step %d: CycleRequestedAt = %v, want it set for a requested cycle alone", i, st.CycleRequestedAt)
				}
				if st.Phase == PhaseResuming && len(added) == 1 {
					want := ReloadStepPointer
					switch {
					case added[0] == reloadPluginsCall:
						want = ReloadStepPlugins
					case strings.HasPrefix(added[0], "skills:"):
						want = ReloadStepSkills
					}
					if e.w.reloadStep(st) != want || st.ReloadTypedAt.IsZero() && want != ReloadStepPointer {
						t.Errorf("step %d: reload step = %d typed at %v, want step %d queued", i, st.ReloadStep, st.ReloadTypedAt, want)
					}
				}
				if st.Phase == PhaseIdle {
					continue
				}
				handoff = st.PendingHandoff
				if st.CycleTrigger != tt.trigger {
					t.Errorf("step %d: trigger = %q, want %q", i, st.CycleTrigger, tt.trigger)
				}
				if got := e.c.count("hold:"); got <= holds || e.c.count("release:") != 0 {
					t.Errorf("step %d: holds = %d after %d, releases = %d; want the hold renewed and kept", i, got, holds, e.c.count("release:"))
				}
				if st.Phase != PhaseHandoffRequested && !st.RequestReadAt.IsZero() {
					t.Errorf("step %d: RequestReadAt = %v, want it cleared past the note request", i, st.RequestReadAt)
				}
				if st.Phase == PhaseResuming && (st.CycleCount != 1 || st.LastHandoff != handoff || !st.RoleRereadOwed) {
					t.Errorf("step %d: state = %+v, want the cycle counted and the role reread owed", i, st)
				}
			}

			st := e.state()
			if st.CycleCount != 1 || st.LastHandoff != handoff || st.RoleRereadOwed || e.c.count("release:") != 1 {
				t.Errorf("state = %+v, releases = %d; want one cycle, no reread owed and the hold released once", st, e.c.count("release:"))
			}
			if _, requested, err := CycleRequested(e.paths); err != nil || requested {
				t.Errorf("cycle request = %v, %v; want none left", requested, err)
			}
			if len(e.c.posts) != 1 || e.c.posts[0].Receiver != fakeOrchStrandName || !strings.Contains(e.c.posts[0].Body, handoff) {
				t.Errorf("posts = %+v, want only the note request, naming %s", e.c.posts, handoff)
			}
			pointer := e.s.calls[len(e.s.calls)-1]
			if last := e.c.injects[len(e.c.injects)-1]; last.Receiver != fakeOrchStrandName || callOf(last.Step) != pointer {
				t.Errorf("last inject = %+v, want the pointer typed into the orch", last)
			}
			if !strings.Contains(pointer, handoff) || !strings.Contains(pointer, e.paths.RolePath) || strings.Count(pointer, presenceLine) != tt.presence {
				t.Errorf("pointer = %q, want it to name %s and the role file, with the presence line %d times", pointer, handoff, tt.presence)
			}
			if first := atSend[0]; first.Phase != PhaseHandoffRequested || first.Pending == nil || !first.Pending.Mail || first.Pending.ID != 0 {
				t.Errorf("state at the note request = %+v, want it persisted pending with no id", first)
			}
			if second := atSend[1]; second.Phase == PhaseIdle || second.Pending == nil || second.Pending.Mail || second.Pending.ID != 0 {
				t.Errorf("state at the second call = %+v, want its step persisted pending with no id", second)
			}
			if _, err := os.Stat(e.paths.NoteTemplatePath); err != nil || !strings.Contains(e.c.posts[0].Body, e.paths.NoteTemplatePath) {
				t.Errorf("note request = %q, template stat = %v; want the rendered template named", e.c.posts[0].Body, err)
			}
			if st.LastContextTokens != 300 || !st.LastContextKnown || st.LastInjectionOffset != int64(len(e.s.events)) {
				t.Errorf("state = %+v, want the reading of the pointer's turn end and the events read through", st)
			}
			calls := len(e.s.calls)
			e.tick()
			if len(e.s.calls) != calls {
				t.Errorf("calls = %q, want nothing more once idle", e.s.calls[calls:])
			}
		})
	}
}

// TestWatcher_RestartFlow drives a watcher rebuilt in each cycle phase from the state it saved,
// and each restart the watcher makes of the orch.
// It is not parallel: its rows capture the process-global logger output.
//
//testtiming:keep pins the fresh restart and the refused-resume-only ask beside the restarts in each cycle phase
func TestWatcher_RestartFlow(t *testing.T) {
	tiergate.Require(t, 0)

	type restartRow struct {
		name string
		// arrange drives the watcher to the point the restart happens at.
		arrange func(e *watchEnv)
		// act makes the restart and reports whether the last tick ended the watcher.
		act       func(e *watchEnv) (done bool)
		wantDone  bool
		wantPhase Phase
		// wantSent answers the calls act adds, from the calls made before it; nil means none.
		wantSent     func(before []string) []string
		wantRestarts []string
		// holdFirst wants the creel hold as act's first creel call.
		holdFirst bool
		check     func(t *testing.T, e *watchEnv, logs string)
	}

	sends := func(calls ...string) func([]string) []string {
		return func([]string) []string { return calls }
	}
	resendsLast := func(follows ...string) func([]string) []string {
		return func(before []string) []string { return append([]string{before[len(before)-1]}, follows...) }
	}
	// rebuilt replaces the watcher with a new one over the saved state, then runs drive.
	rebuilt := func(drive func(e *watchEnv)) func(*watchEnv) bool {
		return func(e *watchEnv) bool {
			e.w = e.newWatcher()
			drive(e)
			return false
		}
	}
	tick := func(e *watchEnv) { e.tick() }
	tickDone := func(e *watchEnv) bool {
		e.t.Helper()
		done, err := e.w.Tick()
		if err != nil {
			e.t.Fatalf("Tick: %v", err)
		}
		return done
	}
	compacting := func(e *watchEnv) {
		e.withCompaction()
		e.reachCompacting()
	}

	rows := []restartRow{
		{
			name: "IdleAfterAResumeTimeoutStartsNoCycle",
			arrange: func(e *watchEnv) {
				e.reachResuming()
				e.s.usage["pre"] = 5000
				e.clock.advance(101 * time.Second)
				e.tick()
			},
			act: rebuilt(func(e *watchEnv) {
				for range 3 {
					e.clock.advance(time.Minute)
					e.tick()
				}
			}),
			wantPhase: PhaseIdle,
		},
		{
			name:    "LandedNoteRequestIsNotSentAgain",
			arrange: (*watchEnv).injectHandoff,
			act: rebuilt(func(e *watchEnv) {
				e.s.events = append(e.s.events, stop("handoff"))
				e.tick()
			}),
			wantPhase: PhaseHandoffRequested, holdFirst: true,
		},
		{
			name:      "LandedClearClearsOnceAndCountsOnce",
			arrange:   (*watchEnv).reachClearing,
			act:       rebuilt(tick),
			wantPhase: PhaseResuming, wantSent: sends(reloadPluginsCall), holdFirst: true,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if st := e.state(); st.CycleCount != 1 || e.s.count("clear") != 1 {
					t.Errorf("cycles = %d, calls = %v; want one clear counted once", st.CycleCount, e.s.calls)
				}
			},
		},
		{
			name:      "LandedResumePointerIsNotSentAgain",
			arrange:   (*watchEnv).reachResuming,
			act:       rebuilt(func(e *watchEnv) { e.endTurn("resumed") }),
			wantPhase: PhaseIdle, holdFirst: true,
		},
		{
			name: "SoftHandoffResendsTheSoftRequest",
			arrange: func(e *watchEnv) {
				e.withSoftTrigger()
				e.injectSoft(stop("a"))
				e.forgetLastSend()
			},
			act: rebuilt(func(e *watchEnv) {
				e.tick()
				e.tick()
			}),
			wantPhase: PhaseHandoffRequested, wantSent: resendsLast(), holdFirst: true,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if last := e.s.calls[len(e.s.calls)-1]; !strings.Contains(last, "defer") {
					t.Errorf("resent request = %q, want it to offer to defer", last)
				}
			},
		},
		{
			name:    "CompactWithASavedIdIsNotTypedAgain",
			arrange: compacting,
			act: rebuilt(func(e *watchEnv) {
				e.tick()
				e.tick()
			}),
			wantPhase: PhaseCompacting, holdFirst: true,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if st := e.state(); !st.PhaseInjected && st.Pending == nil {
					t.Errorf("state = %+v, want the compact still tracked", st)
				}
			},
		},
	}

	for _, turnEndsAfter := range []int{0, 2} {
		rows = append(rows, restartRow{
			name: fmt.Sprintf("CompactWithTheBoundaryReadTypesNoCompact_%dTurnEndsAfter", turnEndsAfter),
			arrange: func(e *watchEnv) {
				compacting(e)
				e.landBoundaryFollowedBy(e.state().PhaseEnteredAt.Add(time.Second), 150, turnEndsAfter)
			},
			act:       rebuilt(tick),
			wantPhase: PhaseResuming, wantSent: sends(reloadPluginsCall), holdFirst: true,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if st := e.state(); st.CycleCount != 1 || st.LastContextTokens != 150 {
					t.Errorf("state = %+v, want the completed compaction", st)
				}
			},
		})
	}

	// A pending step with no saved id is sent once when creel journaled nothing, and adopted when it did.
	unlanded := []struct {
		name      string
		reach     func(e *watchEnv)
		phase     Phase
		follows   []string
		adoptedAt Phase
	}{
		{name: "NoteRequest", reach: (*watchEnv).injectHandoff, phase: PhaseHandoffRequested, adoptedAt: PhaseHandoffRequested},
		// A resent clear is typed within the tick, so the move to resuming queues the plugins reload.
		{name: "Clear", reach: (*watchEnv).reachClearing, phase: PhaseResuming, follows: []string{reloadPluginsCall}, adoptedAt: PhaseClearing},
		{name: "ResumePointer", reach: (*watchEnv).reachResuming, phase: PhaseResuming, adoptedAt: PhaseResuming},
		{name: "Compact", reach: compacting, phase: PhaseCompacting, adoptedAt: PhaseCompacting},
	}
	for _, u := range unlanded {
		var entry CreelSent
		rows = append(rows, restartRow{
			name: "Unlanded" + u.name + "IsSentOnce",
			arrange: func(e *watchEnv) {
				u.reach(e)
				e.forgetLastSend()
			},
			act:       rebuilt(tick),
			wantPhase: u.phase, wantSent: resendsLast(u.follows...), holdFirst: true,
		}, restartRow{
			name: "Journaled" + u.name + "IsAdopted",
			arrange: func(e *watchEnv) {
				u.reach(e)
				entry = e.forgetLastSend()
				e.c.sent = []CreelSent{entry}
			},
			act:       rebuilt(tick),
			wantPhase: u.adoptedAt, holdFirst: true,
			check: func(t *testing.T, e *watchEnv, _ string) {
				st := e.state()
				if entry.Mail && (st.RequestID != entry.ID || st.Pending != nil) {
					t.Errorf("state = %+v, want the adopted post's id as the request id", st)
				}
				if !entry.Mail && (st.Pending == nil || st.Pending.ID != entry.ID) {
					t.Errorf("pending = %+v, want the adopted inject's id %d", st.Pending, entry.ID)
				}
			},
		})
	}

	// A restart at a reload step adopts that step's own journal entry, never another step's.
	reloadSteps := []int{ReloadStepPlugins, ReloadStepSkills, ReloadStepRetry, ReloadStepPointer}
	for _, step := range reloadSteps {
		var own CreelSent
		rows = append(rows, restartRow{
			name: "ReloadStepAdoptsItsOwnEntry_" + reloadStepName(step),
			arrange: func(e *watchEnv) {
				e.withSkills()
				e.reachReloadStep(step)
				catalog := map[int]CreelSent{
					ReloadStepPlugins: {Step: CreelStep{Command: commandReloadPlugins}},
					ReloadStepSkills:  {Step: CreelStep{Command: commandLoadSkills, Argument: strings.Join(reloadSkills, " ")}},
					ReloadStepRetry:   {Step: CreelStep{Command: commandLoadSkills, Argument: "ly:board"}},
					ReloadStepPointer: {Subject: e.state().PendingResume},
				}
				own = e.forgetLastSend()
				// Every other step's entry sits in the journal at the same time, and the own entry comes last.
				e.c.sent = nil
				for _, other := range reloadSteps {
					if other != step {
						entry := catalog[other]
						entry.ID, entry.At = int64(10+other+3), e.clock.now
						e.c.sent = append(e.c.sent, entry)
					}
				}
				e.c.sent = append(e.c.sent, own)
			},
			act:       rebuilt(tick),
			wantPhase: PhaseResuming, holdFirst: true,
			check: func(t *testing.T, e *watchEnv, _ string) {
				st := e.state()
				if st.Pending == nil || st.Pending.ID != own.ID || e.w.reloadStep(st) != step {
					t.Errorf("state = %+v, want step %d kept with its entry %d adopted", st, step, own.ID)
				}
			},
		})
	}

	for _, id := range []int64{0, 77} {
		rows = append(rows, restartRow{
			name: fmt.Sprintf("RemovedColorStepQueuesThePluginsStep_id%d", id),
			arrange: func(e *watchEnv) {
				e.withSkills()
				e.reachClearing()
				e.tick()
				e.setState(func(st *State) {
					st.ReloadStep, st.ReloadTypedAt = removedColorReloadStep, e.clock.now
					st.Pending = &PendingStep{Command: "color", ID: id, PersistedAt: e.clock.now}
				})
			},
			act:       rebuilt(tick),
			wantPhase: PhaseResuming, wantSent: sends(reloadPluginsCall), holdFirst: true,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if st := e.state(); st.ReloadStep != ReloadStepPlugins {
					t.Errorf("reload step = %d, want the plugins step", st.ReloadStep)
				}
			},
		})
	}

	rows = append(rows, restartRow{
		name: "RetryStepRestartNeverRetriesTwice",
		arrange: func(e *watchEnv) {
			e.withSkills()
			missing := shuttleengine.SkillLoadReport{Verified: true, Missing: []string{"ly:board"}}
			e.s.skillLoads = map[string]shuttleengine.SkillLoadReport{"t1": missing, "t2": missing}
			e.reachReloadStep(ReloadStepRetry)
		},
		act: rebuilt(func(e *watchEnv) {
			e.tick()
			e.endTurn("t2")
			// A second restart, now in the pointer step, starts no retry either.
			e.w = e.newWatcher()
			e.tick()
		}),
		wantPhase: PhaseResuming, holdFirst: true,
		wantSent: func([]string) []string { return []string{"send:"} },
		check: func(t *testing.T, e *watchEnv, _ string) {
			if st := e.state(); st.ReloadStep != ReloadStepPointer || len(st.ReloadRetry) != 0 || e.s.count("skills:ly:board") != 1 {
				t.Errorf("state = %+v, calls = %v; want the pointer step after one retry", st, e.s.calls)
			}
		},
	})

	// A usage limit that switches the account resumes the orch; one that does not is waited out.
	limitRow := func(name string, switched bool, switchErr, resumeErr error) restartRow {
		return restartRow{
			name: name,
			arrange: func(e *watchEnv) {
				e.withRestarts()
				e.failWith = resumeErr
				e.tick()
				e.stopOnLimit(switched)
				e.s.switchErr = switchErr
			},
			act:       tickDone,
			wantPhase: PhaseIdle,
		}
	}
	wantLimit := func(recorded bool, log string) func(*testing.T, *watchEnv, string) {
		return func(t *testing.T, e *watchEnv, logs string) {
			if st := e.state(); !st.UsageLimitAt.IsZero() != recorded {
				t.Errorf("usage limit recorded = %v; want %v, state %+v", !recorded, recorded, st)
			}
			if !strings.Contains(logs, log) {
				t.Errorf("logs = %q; want one naming %q", logs, log)
			}
		}
	}
	switched := limitRow("LimitWithASwitchResumesTheOrch", true, nil, nil)
	switched.wantRestarts, switched.check = []string{"resume"}, wantLimit(false, "")
	noSwitch := limitRow("LimitWithNoSwitchIsWaitedOut", false, nil, nil)
	noSwitch.check = wantLimit(true, "")
	failedSwitch := limitRow("LimitWithAFailedSwitchIsWaitedOutAndWarns", false, errors.New("account file unreadable"), nil)
	failedSwitch.check = wantLimit(true, "account file unreadable")
	failedResume := limitRow("LimitWithAFailedResumeEndsTheWatcher", true, nil, errBoom)
	failedResume.wantDone, failedResume.wantRestarts, failedResume.check = true, []string{"resume"}, wantLimit(false, "lym beam start")
	readsNewStrand := limitRow("AfterASwitchTheNewStrandIsReadAtTheSavedCursor", true, nil, nil)
	readsNewStrand.act = func(e *watchEnv) bool {
		e.tick()
		// The new strand's events file starts where the saved cursor says: at its beginning.
		e.s.events = []shuttleengine.Event{stop("answer")}
		e.tick()
		return false
	}
	readsNewStrand.wantRestarts = []string{"resume"}
	readsNewStrand.check = func(t *testing.T, e *watchEnv, _ string) {
		if got := e.s.readGUIDs[len(e.s.readGUIDs)-1]; got != restartStrand || !slices.Equal(e.s.switchAsks, []string{"limited"}) {
			t.Errorf("last read guid = %q, switch asks = %v; want %q and the one ask", got, e.s.switchAsks, restartStrand)
		}
	}
	rows = append(rows, switched, noSwitch, failedSwitch, failedResume, readsNewStrand)

	exited := []struct {
		name           string
		down           bool
		uptime         time.Duration
		exitedErr      error
		ownedElsewhere bool
		wantDone       bool
		wantRestarts   []string
		wantExit       string
	}{
		{name: "AnExitedSessionIsRelaunched", uptime: time.Hour, wantRestarts: []string{"exited"}},
		{name: "AnExitedStrandOfABeamOwnedElsewhereIsStopped", uptime: time.Hour, ownedElsewhere: true, wantDone: true, wantExit: "owned by machine there"},
		{name: "ADownStrandEndsTheWatcher", down: true, uptime: time.Hour, wantDone: true, wantExit: "strand gone"},
		{name: "ASessionEndedSoonAfterItsLaunchEndsTheWatcher", uptime: 10 * time.Second, wantDone: true, wantExit: "session ended 10s after its launch"},
		{name: "AFailedRelaunchEndsTheWatcher", uptime: time.Hour, exitedErr: errBoom, wantDone: true, wantRestarts: []string{"exited"}, wantExit: "relaunch after the session ended failed"},
	}
	for _, x := range exited {
		var stops []string
		rows = append(rows, restartRow{
			name: x.name,
			arrange: func(e *watchEnv) {
				e.withRestarts()
				e.failWith = x.exitedErr
				e.tick()
				e.setState(func(st *State) { st.LaunchedAt = e.clock.now.Add(-x.uptime) })
				e.s.alive, e.s.exited = false, !x.down
				if x.ownedElsewhere {
					e.w.WatchOwner(OwnerWatch{
						Read: func() (string, bool, error) { return "there", true, nil },
						Stop: func(guid string) error {
							stops = append(stops, guid)
							return nil
						},
					})
				}
			},
			act:          tickDone,
			wantDone:     x.wantDone,
			wantPhase:    PhaseIdle,
			wantRestarts: x.wantRestarts,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if x.ownedElsewhere && !slices.Equal(stops, []string{"s1"}) {
					t.Errorf("strand stops = %v; want the launched strand stopped once", stops)
				}
				if st := e.state(); !strings.HasPrefix(st.WatcherExit, x.wantExit) {
					t.Errorf("WatcherExit = %q; want it to start with %q", st.WatcherExit, x.wantExit)
				}
			},
		})
	}

	refused := []struct {
		name         string
		refused      bool
		refusedErr   error
		freshErr     error
		wantDone     bool
		wantRestarts []string
	}{
		{name: "ARefusedResumeStartsTheOrchFresh", refused: true, wantRestarts: []string{"fresh"}},
		{name: "AnyOtherApiErrorStartsNothing"},
		{name: "AFailedRefusedResumeAnswerStartsNothing", refused: true, refusedErr: errBoom},
		{name: "AFailedFreshStartEndsTheWatcher", refused: true, freshErr: errBoom, wantDone: true, wantRestarts: []string{"fresh"}},
	}
	for _, x := range refused {
		rows = append(rows, restartRow{
			name: x.name,
			arrange: func(e *watchEnv) {
				e.withRestarts()
				e.failWith = x.freshErr
				e.tick()
				e.s.refusals = map[string]bool{"apierror": x.refused}
				e.s.refusedErr = x.refusedErr
				e.s.events = append(e.s.events, stop("apierror"))
			},
			act:          tickDone,
			wantDone:     x.wantDone,
			wantPhase:    PhaseIdle,
			wantRestarts: x.wantRestarts,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if !slices.Equal(e.s.refusedAsks, []string{"apierror"}) || len(e.s.switchAsks) != 0 {
					t.Errorf("refused asks = %v, switch asks = %v; want the turn end asked as a refused resume alone", e.s.refusedAsks, e.s.switchAsks)
				}
				if st := e.state(); x.wantDone && !strings.HasPrefix(st.WatcherExit, "restart failed") {
					t.Errorf("WatcherExit = %q; want the failed restart recorded", st.WatcherExit)
				}
			},
		})
	}

	tenting := []struct {
		name         string
		changed      bool
		idle         bool
		compareErr   error
		resumeErr    error
		wantDone     bool
		wantRestarts []string
	}{
		{name: "ATentingChangeResumesAnIdleOrch", changed: true, idle: true, wantRestarts: []string{"resume"}},
		{name: "ATentingChangeWaitsForABusyOrch", changed: true},
		{name: "NoTentingChangeRestartsNothing", idle: true},
		{name: "AFailedTentingComparisonRestartsNothing", changed: true, idle: true, compareErr: errBoom},
		{name: "AFailedTentingResumeEndsTheWatcher", changed: true, idle: true, resumeErr: errBoom, wantDone: true, wantRestarts: []string{"resume"}},
	}
	for _, x := range tenting {
		rows = append(rows, restartRow{
			name: x.name,
			arrange: func(e *watchEnv) {
				e.withRestarts()
				e.failWith = x.resumeErr
				e.s.tentingChanged, e.s.tentingErr, e.s.idle = x.changed, x.compareErr, x.idle
			},
			act:          tickDone,
			wantDone:     x.wantDone,
			wantPhase:    PhaseIdle,
			wantRestarts: x.wantRestarts,
			check: func(t *testing.T, e *watchEnv, _ string) {
				if st := e.state(); x.wantDone && !strings.HasPrefix(st.WatcherExit, "restart for the tenting switch failed") {
					t.Errorf("WatcherExit = %q; want the failed restart recorded", st.WatcherExit)
				}
			},
		})
	}
	rows = append(rows, restartRow{
		name: "ABusyOrchIsComparedAgainOnlyAfterTheInterval",
		arrange: func(e *watchEnv) {
			e.withRestarts()
			e.s.tentingChanged, e.s.idle = true, false
			e.tick()
			e.tick()
			if e.s.tentingAsks != 1 {
				e.t.Fatalf("comparisons within the interval = %d; want 1", e.s.tentingAsks)
			}
			e.s.idle = true
			e.clock.advance(tentingCheckEvery)
		},
		act:          tickDone,
		wantPhase:    PhaseIdle,
		wantRestarts: []string{"resume"},
		check: func(t *testing.T, e *watchEnv, _ string) {
			if e.s.tentingAsks != 2 {
				t.Errorf("comparisons = %d; want 2", e.s.tentingAsks)
			}
		},
	})

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			e := newWatchEnv(t)
			tt.arrange(e)
			before, creelCalls := slices.Clone(e.s.calls), len(e.c.calls)

			if done := tt.act(e); done != tt.wantDone {
				t.Fatalf("done = %v, want %v", done, tt.wantDone)
			}

			var wantSent []string
			if tt.wantSent != nil {
				wantSent = tt.wantSent(before)
			}
			if added := e.s.calls[len(before):]; !slices.EqualFunc(added, wantSent, strings.HasPrefix) {
				t.Errorf("calls = %q, want %q", added, wantSent)
			}
			if st := e.state(); st.Phase != tt.wantPhase {
				t.Errorf("phase = %s, want %s", st.Phase, tt.wantPhase)
			}
			if !slices.Equal(e.calls, tt.wantRestarts) {
				t.Errorf("restarts = %v, want %v", e.calls, tt.wantRestarts)
			}
			if len(tt.wantRestarts) != 0 && !tt.wantDone && e.state().Strand != restartStrand {
				t.Errorf("state strand = %q, want the restart's %q", e.state().Strand, restartStrand)
			}
			if tt.holdFirst {
				if got := e.c.calls[creelCalls]; got != "hold:"+fakeOrchStrandName {
					t.Errorf("first creel call of the rebuilt watcher = %q, want the hold taken again", got)
				}
			}
			if tt.check != nil {
				tt.check(t, e, logs.String())
			}
		})
	}
}

// TestWatcher_Triggers pins which trigger one turn end fires.
// The choice turns on the reading, the idle time, the event and a cycle request.
// An automatic trigger reads the context again before it fires, and a requested cycle does not.
func TestWatcher_Triggers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// A step advances the clock, then ticks once.
	type triggerStep struct {
		advance time.Duration
		// usage replaces the context reading of the turn end; zero leaves it.
		usage int
		// request files a clear cycle request before the tick.
		request bool
		// want is the trigger of the handoff requested by the end of this tick, empty while the watcher stays idle.
		want string
		// reading is the saved context reading, zero for an unknown one.
		reading int
		// events are appended before the tick.
		events []shuttleengine.Event
	}
	softReading := func(want string) []triggerStep {
		return []triggerStep{
			{usage: 600, reading: 600},
			{advance: 19 * time.Second, reading: 600},
			{advance: time.Second, want: want, reading: 600},
		}
	}
	tests := []struct {
		name  string
		soft  bool
		cfg   func(*Config)
		event shuttleengine.Event
		steps []triggerStep
		// asks counts the context reads over all steps.
		asks int
	}{
		{name: "BelowThreshold", event: stop("a"), asks: 1, steps: []triggerStep{
			{usage: 500, reading: 500},
			{advance: 11 * time.Second, reading: 500},
		}},
		{name: "UnknownUsage", event: stop("a"), asks: 1, steps: []triggerStep{
			{},
			{advance: 11 * time.Second},
		}},
		{name: "RequestBelowThresholdWaitsNoGrace", soft: true, event: stop("a"), asks: 1, steps: []triggerStep{
			{usage: 10, request: true, want: TriggerRequested, reading: 10},
		}},
		{name: "RequestOnAReadTurnEndTakesNoNewReading", event: stop("a"), asks: 1, steps: []triggerStep{
			{usage: 10, reading: 10},
			{advance: 11 * time.Second, request: true, want: TriggerRequested, reading: 10},
		}},
		{name: "AskAfterTheTurnEndBlocks", event: stop("a"), asks: 1, steps: []triggerStep{
			{usage: 2000, events: []shuttleengine.Event{ask("q")}, reading: 2000},
			{advance: 11 * time.Second, reading: 2000},
		}},
		{name: "NewerEventRestartsTheIdleGrace", event: stop("a"), asks: 3, steps: []triggerStep{
			{usage: 2000, reading: 2000},
			{advance: 8 * time.Second, events: []shuttleengine.Event{stop("a")}, reading: 2000},
			{advance: 5 * time.Second, reading: 2000},
			{advance: 6 * time.Second, want: TriggerHard, reading: 2000},
		}},
		{name: "SoftOnStopAfterSoftIdle", soft: true, event: stop("a"), asks: 2, steps: softReading(TriggerSoft)},
		{name: "SoftOnWaitingAfterSoftIdle", soft: true, event: waiting("a"), asks: 2, steps: softReading(TriggerSoft)},
		{name: "HardOnWaitingAfterIdleGrace", soft: true, event: waiting("a"), asks: 2, steps: []triggerStep{
			{usage: 2000, reading: 2000},
			{advance: 11 * time.Second, want: TriggerHard, reading: 2000},
		}},
		{name: "HardKeepsAnIdleGraceLongerThanSoftIdle", soft: true, cfg: func(c *Config) { c.IdleGraceS = 30 }, event: stop("a"), asks: 2, steps: []triggerStep{
			{usage: 1000, reading: 1000},
			{advance: 25 * time.Second, reading: 1000},
			{advance: 6 * time.Second, want: TriggerHard, reading: 1000},
		}},
		{name: "SoftThresholdAtHardNeverFires", cfg: func(c *Config) { c.SoftThresholdTokens = 1000 }, event: stop("a"), asks: 1, steps: []triggerStep{
			{usage: 900, reading: 900},
			{advance: time.Hour, reading: 900},
		}},
		{name: "SoftThresholdAboveHardNeverFires", cfg: func(c *Config) { c.SoftThresholdTokens = 1500 }, event: stop("a"), asks: 1, steps: []triggerStep{
			{usage: 900, reading: 900},
			{advance: time.Hour, reading: 900},
		}},
		// A transcript compacted without a turn end leaves the saved reading stale.
		{name: "StaleReadingIsRereadBeforeFiring", soft: true, cfg: func(c *Config) { c.ThresholdTokens, c.SoftThresholdTokens = 400000, 300000 }, event: stop("a"), asks: 2, steps: []triggerStep{
			{usage: 354815, reading: 354815},
			{usage: 13673, advance: 21 * time.Second, reading: 13673},
		}},
		// The reread falls below the hard cap but stays at the soft threshold: soft fires on the next tick, not this one.
		{name: "HardRereadBelowTheCapDoesNotFire", soft: true, event: stop("a"), asks: 3, steps: []triggerStep{
			{usage: 2000, reading: 2000},
			{usage: 600, advance: 21 * time.Second, reading: 600},
			{want: TriggerSoft, reading: 600},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			if tt.soft {
				e.withSoftTrigger()
			}
			if tt.cfg != nil {
				tt.cfg(&e.cfg)
				e.w = e.newWatcher()
			}
			e.s.events = []shuttleengine.Event{tt.event}
			for i, step := range tt.steps {
				if step.usage != 0 {
					e.s.usage["a"] = step.usage
				}
				e.clock.advance(step.advance)
				e.s.events = append(e.s.events, step.events...)
				if step.request {
					if err := RequestCycle(e.paths, CycleClear, e.clock.now); err != nil {
						t.Fatal(err)
					}
				}
				e.tick()
				st := e.state()
				if st.LastContextTokens != step.reading || st.LastContextKnown != (step.reading != 0) {
					t.Errorf("step %d: reading = %d known=%v, want %d", i, st.LastContextTokens, st.LastContextKnown, step.reading)
				}
				if step.want == "" {
					if st.Phase != PhaseIdle {
						t.Fatalf("step %d: phase = %s, want idle", i, st.Phase)
					}
					e.assertNoCalls()
					continue
				}
				if st.Phase != PhaseHandoffRequested || st.CycleTrigger != step.want {
					t.Fatalf("step %d: state = %+v, want a %s handoff request", i, st, step.want)
				}
				if len(e.s.calls) != 1 || strings.Contains(e.s.calls[0], "defer") != (step.want == TriggerSoft) {
					t.Errorf("step %d: calls = %v, want one %s request", i, e.s.calls, step.want)
				}
				if _, requested, err := CycleRequested(e.paths); err != nil || requested {
					t.Errorf("step %d: cycle request = %v, %v; want none left", i, requested, err)
				}
				for _, want := range []string{e.paths.NoteTemplatePath, st.PendingHandoff} {
					if !strings.Contains(e.s.calls[0], want) {
						t.Errorf("step %d: note request %q must name %q", i, e.s.calls[0], want)
					}
				}
			}
			if len(e.s.tokenAsks) != tt.asks {
				t.Errorf("context reads = %d, want %d", len(e.s.tokenAsks), tt.asks)
			}
		})
	}
}

// TestWatcher_HandoffTimeoutCountsFromTheRequestRead drives a note phase whose request the orch reads at a scripted delay after its post, or never.
func TestWatcher_HandoffTimeoutCountsFromTheRequestRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// readAfter is how long after the post the orch reads the request; negative leaves it unread.
		readAfter time.Duration
	}{
		{name: "ReadAtThePost", readAfter: 0},
		{name: "ReadQueuedBehindALongTurn", readAfter: 10 * time.Minute},
		{name: "NeverRead", readAfter: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.c.unreadPosts = true
			// A read left in State by an earlier cycle must not survive the cycle start, or the phase would time out at once.
			e.setState(func(st *State) { st.RequestReadAt = e.clock.now.Add(-time.Hour) })
			e.injectHandoff()
			id, postedAt := e.state().RequestID, e.clock.now
			if tt.readAfter > 0 {
				e.clock.advance(tt.readAfter)
				e.tick()
				if st := e.state(); st.Phase != PhaseHandoffRequested {
					t.Fatalf("phase = %s before the read, want handoff-requested", st.Phase)
				}
			}
			if tt.readAfter >= 0 {
				e.c.markRead(id, postedAt.Add(tt.readAfter))
			}
			e.clock.advance(99 * time.Second)
			e.tick()
			if st := e.state(); st.Phase != PhaseHandoffRequested {
				t.Fatalf("phase = %s 99s after the read, want handoff-requested", st.Phase)
			}
			if st := e.state(); tt.readAfter >= 0 && !st.RequestReadAt.Equal(postedAt.Add(tt.readAfter)) {
				t.Errorf("RequestReadAt = %v; want %v", st.RequestReadAt, postedAt.Add(tt.readAfter))
			}
			e.clock.advance(time.Second)
			e.tick()
			st := e.state()
			if tt.readAfter < 0 {
				if st.Phase != PhaseHandoffRequested || !st.RequestReadAt.IsZero() {
					t.Errorf("state = %+v, want an unread request still waiting", st)
				}
				return
			}
			if st.Phase != PhaseIdle || st.LastAbortReason != "handoff timed out" || e.s.count("clear") != 0 || !st.RequestReadAt.IsZero() {
				t.Errorf("state = %+v calls = %v, want idle once the timeout from the read passed", st, e.s.calls)
			}
		})
	}
}

func TestWatcher_HandoffTimeoutHoldsWhileTheReadLookupFails(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	e := newWatchEnv(t)
	e.c.unreadPosts = true
	e.injectHandoff()
	id, postedAt := e.state().RequestID, e.clock.now
	e.c.markRead(id, postedAt)
	e.clock.advance(200 * time.Second)
	e.c.failNext("mailreadat", errBoom)
	e.tick()
	st := e.state()
	if st.Phase != PhaseHandoffRequested || st.Stuck != errBoom.Error() || !st.StuckByCreel || !st.RequestReadAt.IsZero() {
		t.Fatalf("state = %+v, want the phase held and the lookup failure shown in Stuck", st)
	}
	e.tick()
	st = e.state()
	if st.Phase != PhaseIdle || st.LastAbortReason != "handoff timed out" {
		t.Errorf("state = %+v, want idle once the lookup answered a read past the timeout", st)
	}
}

func TestWatcher_HandoffTimeoutDiscountsAHubPauseAfterTheRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	e := newWatchEnv(t)
	e.injectHandoff()
	e.clock.advance(40 * time.Second)
	e.pauseHub("", pauseGrace)
	e.clock.advance(50 * time.Second)
	e.resumeHub()
	// 110s have passed since the read, 50s of them paused.
	e.clock.advance(20 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseHandoffRequested {
		t.Fatalf("phase = %s, want handoff-requested with 60s unpaused since the read", st.Phase)
	}
	e.clock.advance(40 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "handoff timed out" {
		t.Errorf("state = %+v, want idle once 100s unpaused passed since the read", st)
	}
}

func TestWatcher_ConfirmedClearRemovesOnlyASatisfiedClearRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name        string
		mode        string
		wantPending bool
	}{
		{"clear request made during the cycle is removed", CycleClear, false},
		{"compact request made during the cycle stays pending", CycleCompact, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.reachClearing()
			if err := RequestCycle(e.paths, c.mode, e.clock.Now()); err != nil {
				t.Fatal(err)
			}
			e.tick()
			if st := e.state(); st.Phase != PhaseResuming {
				t.Fatalf("phase = %s, want resuming", st.Phase)
			}
			if _, pending, _ := CycleRequested(e.paths); pending != c.wantPending {
				t.Errorf("request pending = %v, want %v", pending, c.wantPending)
			}
			if !c.wantPending {
				return
			}
			// The kept request runs at the next idle: the reload finishes, then it starts its own requested cycle.
			e.tick()
			e.s.usage["resumed"] = 300
			e.endTurn("resumed")
			if st := e.state(); st.Phase != PhaseIdle {
				t.Fatalf("phase = %s, want idle after the reload", st.Phase)
			}
			e.endTurn("next")
			if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerRequested || st.CycleMode != c.mode {
				t.Errorf("state = %+v, want the kept %s request to start its own requested cycle", st, c.mode)
			}
		})
	}
}

// TestWatcher_ClearingTimeoutNeverTypesWhileBusy pins that a clear creel has not typed is waited for however long that lasts.
// Its stall reason shows in State.Stuck, and it is queued again only after creel expired it.
func TestWatcher_ClearingTimeoutNeverTypesWhileBusy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	e := newWatchEnv(t)
	e.reachClearing()
	e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelQueued})
	e.tick()
	e.clock.advance(101 * time.Second)
	e.tick()
	e.tick()
	st := e.state()
	if st.Phase != PhaseClearing || e.s.count("clear") != 1 {
		t.Fatalf("phase = %s calls = %v, want one clear still waiting for the busy orch", st.Phase, e.s.calls)
	}

	e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelExpired, Stall: "the orch is busy"})
	e.tick()
	if st := e.state(); st.Phase != PhaseClearing || st.Stuck != "the orch is busy" || e.s.count("clear") != 2 {
		t.Fatalf("state = %+v calls = %v, want the clear queued again with the stall shown", st, e.s.calls)
	}
	e.tick()
	st = e.state()
	if st.Phase != PhaseResuming || st.CycleCount != 1 || st.Stuck != "" || e.s.count(reloadPluginsCall) != 1 {
		t.Fatalf("state = %+v calls = %v", st, e.s.calls)
	}
	e.tick()
	if e.s.count("send:") != 2 {
		t.Fatalf("calls = %v", e.s.calls)
	}
}

func TestWatcher_ResumeTurnNeverEndingReturnsIdleUnknown(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// outcome scripts the pointer inject's outcome, none when it stays landed.
		outcome *CreelOutcome
	}{
		{"a landed pointer whose turn never ends", nil},
		{"an unconfirmed pointer keeps waiting for its turn end", &CreelOutcome{State: CreelUnconfirmed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.reachResuming()
			if tt.outcome != nil {
				e.setOutcome(e.lastInjectID(), *tt.outcome)
			}
			e.clock.advance(50 * time.Second)
			e.tick()
			if st := e.state(); st.Phase != PhaseResuming {
				t.Fatalf("phase = %s, want resuming while the turn has not ended", st.Phase)
			}
			e.clock.advance(51 * time.Second)
			e.tick()
			st := e.state()
			if st.Phase != PhaseIdle || st.LastAbortReason != "resume timed out" || st.LastContextKnown || !st.RoleRereadOwed {
				t.Fatalf("state = %+v, want idle after the timeout with the role reread still owed", st)
			}
		})
	}
}

// TestWatcher_LaunchRereadSettlesOnlyWhenTheLaunchedSessionAnswers pins which idle turn end settles a launch's reread.
func TestWatcher_LaunchRereadSettlesOnlyWhenTheLaunchedSessionAnswers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// onLaunch seeds the owed reread as handed by the launch, else as owed by a clear or compaction.
		onLaunch bool
		// after is how long after the launch the turn ends.
		after   time.Duration
		limited bool
		want    bool
	}{
		{"a turn end after the launch settles it", true, time.Second, false, false},
		{"a turn end at the launch, as the skill-load turn's, keeps it", true, 0, false, true},
		{"a usage-limited turn end keeps it", true, time.Second, true, true},
		{"a reread a cycle owes is not settled by an idle turn end", false, time.Second, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			launchedAt := e.clock.now
			e.setState(func(st *State) {
				st.LaunchedAt, st.RoleRereadOwed, st.RoleRereadOnLaunch = launchedAt, true, tt.onLaunch
			})
			if tt.limited {
				e.s.limits = map[string]shuttleengine.UsageLimit{"turn": {Limited: true}}
			}
			e.s.events = append(e.s.events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "turn", At: launchedAt.Add(tt.after)})
			e.tick()
			if st := e.state(); st.RoleRereadOwed != tt.want || st.RoleRereadOnLaunch != (tt.want && tt.onLaunch) {
				t.Errorf("RoleRereadOwed = %v, RoleRereadOnLaunch = %v; want %v and %v", st.RoleRereadOwed, st.RoleRereadOnLaunch, tt.want, tt.want && tt.onLaunch)
			}
		})
	}
}

func TestWatcher_PreClearTurnEndNeverReadNorCyclesAgain(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.reachClearing()
	e.s.usage["pre"] = 5000
	// The stray turn end predates the clear's sending record.
	e.s.events = append(e.s.events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "pre", At: e.clock.now.Add(-10 * time.Second)})
	e.tick() // clearing: the clear typed, moves to resuming past the stray turn end.
	if e.state().Phase != PhaseResuming {
		t.Fatalf("phase = %s", e.state().Phase)
	}
	e.clock.advance(101 * time.Second)
	e.tick() // the pointer follows the plugins step
	sends := e.s.count("send:")
	for i := 0; i < 3; i++ {
		e.clock.advance(60 * time.Second)
		e.tick()
	}
	for _, m := range e.s.tokenAsks {
		if m == "pre" {
			t.Error("the pre-clear turn end must not yield a usage reading")
		}
	}
	if e.s.count("send:") != sends || e.state().Phase != PhaseIdle {
		t.Fatalf("second cycle started: calls = %v phase = %s", e.s.calls, e.state().Phase)
	}
	if st := e.state(); st.LastInjectionOffset != int64(len(e.s.events)) {
		t.Errorf("LastInjectionOffset = %d, want %d", st.LastInjectionOffset, len(e.s.events))
	}
}

func TestWatcher_AbortedHandoffNoRetryUntilLaterTurnEnd(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.injectHandoff()
	e.s.events = append(e.s.events, stop("handoff")) // no file was written
	e.tick()
	e.clock.advance(101 * time.Second)
	e.tick()
	if e.state().Phase != PhaseIdle {
		t.Fatalf("phase = %s", e.state().Phase)
	}
	sends := e.s.count("send:")
	for i := 0; i < 3; i++ {
		e.clock.advance(30 * time.Second)
		e.tick()
	}
	if e.s.count("send:") != sends {
		t.Fatalf("retried without a new turn end: %v", e.s.calls)
	}
	e.s.usage["b"] = 2000
	e.s.events = append(e.s.events, stop("b"))
	e.tick()
	e.clock.advance(11 * time.Second)
	e.tick()
	if e.s.count("send:") != sends+1 {
		t.Fatalf("a later turn end should retry: %v", e.s.calls)
	}
}

func TestWatcher_EveryAbortReturnPersistsCursor(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		abort func(e *watchEnv)
	}{
		{"ask during the handoff", func(e *watchEnv) {
			e.s.events = append(e.s.events, stop("chatter"), ask("which?"))
			e.tick()
		}},
		{"handoff timeout", func(e *watchEnv) {
			e.s.events = append(e.s.events, stop("handoff"))
			e.clock.advance(101 * time.Second)
			e.tick()
		}},
		{"resume render failure", func(e *watchEnv) {
			breakStencil(e.t, e.stDir, resumeStencilName)
			e.finishNote()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newWatchEnv(t)
			e.injectHandoff()
			tt.abort(e)
			st := e.state()
			if st.Phase != PhaseIdle || st.LastAbortReason == "" || e.s.count("clear") != 0 {
				t.Fatalf("state = %+v calls = %v, want idle with a reason and nothing cleared", st, e.s.calls)
			}
			if st.LastInjectionOffset != int64(len(e.s.events)) {
				t.Errorf("LastInjectionOffset = %d, want %d", st.LastInjectionOffset, len(e.s.events))
			}
		})
	}
}

func breakStencil(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(stencilstore.Path(dir, name), []byte("line one\nline two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWatcher_FailingHandoffRenderChangesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	if err := os.WriteFile(stencilstore.Path(e.stDir, handoffStencilName), []byte("{{.nope}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.s.usage["a"] = 2000
	e.s.events = []shuttleengine.Event{stop("a")}
	if err := RequestCycle(e.paths, CycleClear, e.clock.now); err != nil {
		t.Fatal(err)
	}
	e.tick()
	e.clock.advance(11 * time.Second)
	e.tickErr()
	e.assertNoCalls()
	if e.state().Phase != PhaseIdle || e.c.count("hold:") != 0 {
		t.Errorf("phase = %s holds = %d, want idle and no hold taken", e.state().Phase, e.c.count("hold:"))
	}
	if _, requested, _ := CycleRequested(e.paths); !requested {
		t.Error("cycle request should be kept")
	}
}

var reloadSkills = []string{"scribe:prose", "ly:board"}

// withSkills makes the watcher reload reloadSkills.
func (e *watchEnv) withSkills() {
	e.skills = reloadSkills
	e.w = e.newWatcher()
}

// callsAfter returns the calls made after the first call with prefix.
func (e *watchEnv) callsAfter(prefix string) []string {
	e.t.Helper()
	for i, c := range e.s.calls {
		if strings.HasPrefix(c, prefix) {
			return e.s.calls[i+1:]
		}
	}
	e.t.Fatalf("no call with prefix %q in %v", prefix, e.s.calls)
	return nil
}

// endTurn reads one turn end stamped two seconds past the clock, after any step sent so far, and ticks.
func (e *watchEnv) endTurn(msg string) {
	e.t.Helper()
	e.s.events = append(e.s.events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: msg, At: e.clock.now.Add(2 * time.Second)})
	e.tick()
}

// reloadSkillsCall is the call that loads every one of reloadSkills in one turn.
var reloadSkillsCall = "skills:" + strings.Join(reloadSkills, ",")

// TestWatcher_SkillSkipCauses does not call t.Parallel: it asserts on the logger output,
// which is process-global.
func TestWatcher_SkillSkipCauses(t *testing.T) {
	tiergate.Require(t, 0)
	verified := func(unknown, missing []string) shuttleengine.SkillLoadReport {
		return shuttleengine.SkillLoadReport{Verified: true, Unknown: unknown, Missing: missing}
	}
	tests := []struct {
		name      string
		loads     map[string]shuttleengine.SkillLoadReport
		timeout   bool     // the last load turn queued never ends and passes its timeout
		endTurns  []string // turn ends read before the timeout and the pointer's
		wantSkill []string // the skills calls after the plugins reload
		wantSkips int      // the skill skipped warnings
		wantLogs  []string // fragments the log must hold
	}{
		{
			name:      "unknown skill is skipped with no retry",
			loads:     map[string]shuttleengine.SkillLoadReport{"t1": verified([]string{"scribe:prose"}, nil)},
			endTurns:  []string{"t1"},
			wantSkill: []string{reloadSkillsCall},
			wantSkips: 1,
			wantLogs:  []string{"skill=scribe:prose", "cause=unknown"},
		},
		{
			name:      "missing skill is retried once, naming only it",
			loads:     map[string]shuttleengine.SkillLoadReport{"t1": verified(nil, []string{"ly:board"})},
			endTurns:  []string{"t1", "t2"},
			wantSkill: []string{reloadSkillsCall, "skills:ly:board"},
		},
		{
			name: "skill still missing after the retry is skipped",
			loads: map[string]shuttleengine.SkillLoadReport{
				"t1": verified(nil, []string{"ly:board"}),
				"t2": verified(nil, []string{"ly:board"}),
			},
			endTurns:  []string{"t1", "t2"},
			wantSkill: []string{reloadSkillsCall, "skills:ly:board"},
			wantSkips: 1,
			wantLogs:  []string{"skill=ly:board", "cause=\"not loaded\""},
		},
		{
			name:      "unverified turn goes straight to the pointer",
			loads:     map[string]shuttleengine.SkillLoadReport{"t1": {}},
			endTurns:  []string{"t1"},
			wantSkill: []string{reloadSkillsCall},
			wantLogs:  []string{"skill load unverified"},
		},
		{
			name:      "silent skills turn is skipped at the timeout with no retry",
			timeout:   true,
			wantSkill: []string{reloadSkillsCall},
			wantSkips: len(reloadSkills),
			wantLogs:  []string{"cause=timeout"},
		},
		{
			name:      "silent retry turn skips only the retry skills with no second retry",
			loads:     map[string]shuttleengine.SkillLoadReport{"t1": verified(nil, []string{"ly:board"})},
			endTurns:  []string{"t1"},
			timeout:   true,
			wantSkill: []string{reloadSkillsCall, "skills:ly:board"},
			wantSkips: 1,
			wantLogs:  []string{"skill=ly:board", "cause=timeout"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.Capture(t)
			e := newWatchEnv(t)
			e.withSkills()
			e.s.skillLoads = tt.loads
			e.reachClearing()
			e.tick() // clear typed, plugins queued
			e.tick() // plugins typed, skills queued
			for _, turn := range tt.endTurns {
				e.endTurn(turn)
			}
			if tt.timeout {
				e.clock.advance(101 * time.Second)
				e.tick() // the silent turn's skills are skipped, the pointer queued on the same tick
			}
			if st := e.state(); st.Phase != PhaseResuming || st.ReloadStep != ReloadStepPointer || len(st.ReloadRetry) != 0 {
				t.Fatalf("state = %+v, want the pointer step with nothing left to retry", st)
			}
			e.endTurn("resumed")
			got := e.callsAfter(reloadPluginsCall)
			if len(got) != len(tt.wantSkill)+1 {
				t.Fatalf("calls after the plugins reload = %v, want %v and a pointer", got, tt.wantSkill)
			}
			for i, want := range tt.wantSkill {
				if got[i] != want {
					t.Errorf("call %d = %q, want %q", i, got[i], want)
				}
			}
			if pointer := got[len(got)-1]; !strings.HasPrefix(pointer, "send:") {
				t.Errorf("last call = %q, want the pointer", pointer)
			}
			if st := e.state(); st.Phase != PhaseIdle {
				t.Errorf("phase = %s, want idle", st.Phase)
			}
			if got := strings.Count(buf.String(), "skill skipped"); got != tt.wantSkips {
				t.Errorf("skill skipped warnings = %d, want %d; log:\n%s", got, tt.wantSkips, buf.String())
			}
			for _, want := range tt.wantLogs {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("log lacks %q; log:\n%s", want, buf.String())
				}
			}
		})
	}
}

// reloadStepOf returns the normalised reload step st is in.
func (e *watchEnv) reloadStepOf(st State) int {
	return e.w.reloadStep(st)
}

func TestWatcher_ReloadReadsAnUnreadableStepAsThePointer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		step  int
		retry []string
	}{
		{name: "old per-skill index past the skills step", step: 1},
		{name: "retry step with an empty retry list", step: ReloadStepRetry},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.withSkills()
			e.reachClearing()
			e.tick() // clear typed, plugins queued
			e.setState(func(st *State) {
				st.ReloadStep, st.ReloadRetry, st.ReloadTypedAt, st.Pending = tt.step, tt.retry, time.Time{}, nil
			})
			e.w = e.newWatcher()
			e.tick()
			got := e.callsAfter("clear")
			if len(got) != 2 || !strings.HasPrefix(got[1], "send:") {
				t.Fatalf("calls after clear = %v, want the pointer sent after the persisted step", got)
			}
		})
	}
}

//testtiming:keep pins the auto-reload path's skip of a mark after the boundary and its typing of a mark with other text
func TestWatcher_HookDeliveredPointerIsSkippedAndAnythingElseIsTyped(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// mark returns the mark written before the reload starts, and false for none.
		mark      func(baseline, boundary time.Time, pointer string) (ResumeMark, bool)
		wantTyped bool
		// slack sets the machine's presence to slack, so the rendered pointer carries the presence line.
		slack bool
	}{
		{"a mark after the boundary holding the pointer skips it", func(_, boundary time.Time, pointer string) (ResumeMark, bool) {
			return ResumeMark{At: boundary.Add(time.Second), Text: pointer}, true
		}, false, false},
		{"a mark the hook stamped before the boundary was written skips it", func(_, boundary time.Time, pointer string) (ResumeMark, bool) {
			return ResumeMark{At: boundary.Add(-30 * time.Millisecond), Text: pointer}, true
		}, false, false},
		{"no mark types the pointer", func(time.Time, time.Time, string) (ResumeMark, bool) { return ResumeMark{}, false }, true, false},
		{"a mark older than the previous baseline types the pointer", func(baseline, _ time.Time, pointer string) (ResumeMark, bool) {
			return ResumeMark{At: baseline.Add(-time.Second), Text: pointer}, true
		}, true, false},
		{"a mark with other text types the pointer", func(_, boundary time.Time, _ string) (ResumeMark, bool) {
			return ResumeMark{At: boundary.Add(time.Second), Text: "something else"}, true
		}, true, false},
		{"presence slack types the rendered pointer with the presence line", func(time.Time, time.Time, string) (ResumeMark, bool) { return ResumeMark{}, false }, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.withSkills()
			if tt.slack {
				e.paths.SlackPresencePath = presenceFileIn(t, slackengine.PresenceSlack)
			}
			baseline := e.clock.now.Add(-time.Minute)
			e.setState(func(st *State) { st.CompactionBaseline = baseline })
			e.w = e.newWatcher()
			boundary := e.clock.now.Add(time.Second)
			e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{"a": freshBoundary(boundary)}
			e.s.usage["a"] = 100
			pointer, err := RenderReloadPrompt(e.stDir, e.paths.RolePath)
			if err != nil {
				t.Fatal(err)
			}
			if tt.slack {
				pointer += presenceLine
			}
			if mark, ok := tt.mark(baseline, boundary, pointer); ok {
				if err := WriteResumeMark(e.paths, mark); err != nil {
					t.Fatal(err)
				}
			}
			e.endTurn("a") // the boundary is read and the reload starts: the plugins queued
			e.tick()       // the plugins typed: the skills load queued
			e.endTurn("skills loaded")

			wantCalls := []string{reloadPluginsCall, reloadSkillsCall}
			if tt.wantTyped {
				wantCalls = append(wantCalls, "send:"+pointer)
				if st := e.state(); st.Phase != PhaseResuming {
					t.Fatalf("phase = %s, want resuming until a turn end", st.Phase)
				}
				e.endTurn("resumed")
			}
			if !slices.Equal(e.s.calls, wantCalls) {
				t.Errorf("calls = %q, want %q", e.s.calls, wantCalls)
			}
			if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "" || !st.PointerMarkSince.IsZero() {
				t.Errorf("state = %+v, want idle with no abort reason and no pointer mark bound", st)
			}
			if _, found, err := ReadResumeMark(e.paths); err != nil || found {
				t.Errorf("mark found = %v, %v after the reload ended; want none", found, err)
			}
		})
	}
}

func TestWatcher_AutoCompactionReloadsPluginsSkillsThenPointer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	e := newWatchEnv(t)
	e.withSkills()
	boundary := e.clock.now.Add(time.Second)
	e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{"a": freshBoundary(boundary)}
	e.s.usage["a"] = 100
	e.endTurn("a")
	if st := e.state(); st.Phase != PhaseResuming || !st.CompactionBaseline.Equal(boundary) || st.ReloadStep != ReloadStepPlugins {
		t.Fatalf("state = %+v, want resuming at the plugins step with the baseline at the boundary", st)
	}
	if got := e.c.count("hold:"); got != 1 {
		t.Fatalf("holds = %d, want the hold taken when the reload started", got)
	}
	if role, err := os.ReadFile(e.paths.RolePath); err != nil || !strings.Contains(string(role), "Decision for <slug>:") {
		t.Errorf("role file = %q, %v; want it rendered", role, err)
	}
	e.tick() // the plugins typed: the skills load queued
	if st := e.state(); st.Phase != PhaseResuming || st.ReloadStep != ReloadStepSkills {
		t.Fatalf("state = %+v, want the skills step after the plugins", st)
	}
	if got := e.c.count("hold:"); got != 2 || e.c.count("release:") != 0 {
		t.Errorf("holds = %d releases = %d, want the hold renewed through the steps and kept", got, e.c.count("release:"))
	}
	e.endTurn("skills loaded")
	e.endTurn("resumed")
	if got := e.s.calls; len(got) != 3 || !slices.Equal(got[:2], []string{reloadPluginsCall, reloadSkillsCall}) {
		t.Fatalf("calls = %v, want the plugins reload, the skills load, then the pointer", got)
	}
	pointer := e.s.calls[len(e.s.calls)-1]
	if !strings.Contains(pointer, e.paths.RolePath) || strings.Contains(pointer, "note") {
		t.Errorf("pointer = %q, want the role file and no note", pointer)
	}
	if st := e.state(); st.Phase != PhaseIdle {
		t.Errorf("phase = %s, want idle", st.Phase)
	}
	if got := e.c.count("release:"); got != 1 {
		t.Errorf("releases = %d, want the hold released when the reload ended", got)
	}
	e.endTurn("later") // the same boundary again: no second reload
	e.tick()
	if len(e.s.calls) != 3 {
		t.Errorf("a handled boundary reloaded twice: %v", e.s.calls)
	}
}

func TestWatcher_AutoCompactionBoundaryAtOrBeforeBaselineTriggersNothing(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.withSkills()
	e.setState(func(st *State) { st.CompactionBaseline = e.clock.now })
	e.w = e.newWatcher()
	e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{"a": freshBoundary(e.clock.now)}
	e.s.usage["a"] = 100
	e.endTurn("a")
	e.tick()
	e.assertNoCalls()
	if st := e.state(); st.Phase != PhaseIdle {
		t.Errorf("phase = %s", st.Phase)
	}
}

// freshBoundary is a compaction boundary with exactly one turn end after it, the one being read.
func freshBoundary(at time.Time) shuttleengine.CompactionBoundary {
	return shuttleengine.CompactionBoundary{At: at, TurnEndsAfter: 1, ReadTurnEndAfter: true}
}

func TestWatcher_AutoCompactionReloadGoesIdleWhenTheRoleRenderFails(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	e := newWatchEnv(t)
	e.breakRoleRender()
	e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{"a": freshBoundary(e.clock.now.Add(time.Second))}
	e.s.usage["a"] = 100
	e.endTurn("a")
	st := e.state()
	if want := "role file failed to render"; st.Phase != PhaseIdle || !strings.HasPrefix(st.LastAbortReason, want) || !st.RoleRereadOwed {
		t.Fatalf("state = %+v, want idle with the reason %q and the role reread owed for the compaction", st, want)
	}
	e.tick()
	if got := e.state(); got.Phase != PhaseIdle {
		t.Errorf("phase = %s, want idle: a later tick without a new turn end must not retry the reload", got.Phase)
	}
	e.assertNoCalls()
}

func TestWatcher_AutoCompactionReloadsOnlyAFreshBoundary(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		run  func(t *testing.T, e *watchEnv, boundary time.Time)
	}{
		{"stale boundary on an old cursor moves the baseline and types nothing", func(t *testing.T, e *watchEnv, boundary time.Time) {
			e.s.events = []shuttleengine.Event{stop("a"), stop("b")}
			e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{"b": {At: boundary, TurnEndsAfter: 2, ReadTurnEndAfter: true}}
			e.w = e.newWatcher()
			e.tick()
			e.assertNoCalls()
			if st := e.state(); st.Phase != PhaseIdle || !st.CompactionBaseline.Equal(boundary) {
				t.Fatalf("state = %+v, want idle with the baseline at the boundary", st)
			}
		}},
		{"unread later turn end waits, then the tick that reads it reloads", func(t *testing.T, e *watchEnv, boundary time.Time) {
			e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{
				"a": {At: boundary, TurnEndsAfter: 1},
				"b": freshBoundary(boundary),
			}
			e.endTurn("a")
			e.assertNoCalls()
			if st := e.state(); !st.CompactionBaseline.IsZero() {
				t.Fatalf("baseline = %v, want it left where it was", st.CompactionBaseline)
			}
			e.endTurn("b")
			if st := e.state(); st.Phase != PhaseResuming || st.ReloadStep != ReloadStepPlugins {
				t.Fatalf("state = %+v, want the reload entered at its plugins step", st)
			}
		}},
		{"no later turn end types nothing and keeps the baseline", func(t *testing.T, e *watchEnv, boundary time.Time) {
			e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{"a": {At: boundary}}
			e.endTurn("a")
			e.assertNoCalls()
			if st := e.state(); !st.CompactionBaseline.IsZero() {
				t.Fatalf("baseline = %v, want it left where it was", st.CompactionBaseline)
			}
		}},
		{"boundary held by a refused hold found stale by the next turn end types nothing", func(t *testing.T, e *watchEnv, boundary time.Time) {
			e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{
				"a": freshBoundary(boundary),
				"b": {At: boundary, TurnEndsAfter: 2, ReadTurnEndAfter: true},
			}
			e.c.failNext("hold", errBoom)
			e.endTurn("a")
			e.assertNoCalls()
			if st := e.state(); st.Phase != PhaseIdle || !st.StuckByCreel || !st.RoleRereadOwed {
				t.Fatalf("state = %+v, want idle with the refused hold recorded and the role reread owed", st)
			}
			e.endTurn("b")
			e.tick()
			e.assertNoCalls()
			if st := e.state(); !st.CompactionBaseline.Equal(boundary) {
				t.Fatalf("baseline = %v, want the boundary", st.CompactionBaseline)
			}
		}},
		{"boundary held for the old strand never reloads the new one", func(t *testing.T, e *watchEnv, boundary time.Time) {
			e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{"a": freshBoundary(boundary)}
			e.c.failNext("hold", errBoom)
			e.endTurn("a")
			e.setState(func(st *State) {
				st.Strand = "s2"
				st.LastInjectionOffset = int64(len(e.s.events))
			})
			e.tick()
			e.assertNoCalls()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.withSkills()
			e.s.usage["a"], e.s.usage["b"] = 100, 100
			c.run(t, e, e.clock.now.Add(time.Second))
		})
	}
}

func TestWatcher_ClearRendersRoleFileBeforeResume(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.injectHandoff()
	e.finishNote()
	if e.s.count("clear") != 1 {
		t.Fatalf("calls = %v; want the clear sent", e.s.calls)
	}
	if role, err := os.ReadFile(e.paths.RolePath); err != nil || !strings.Contains(string(role), "Decision for <slug>:") {
		t.Errorf("role file = %q, %v; want it rendered before the resume pointer", role, err)
	}
	if !strings.Contains(e.state().PendingResume, e.paths.RolePath) {
		t.Errorf("resume pointer %q must name the role file", e.state().PendingResume)
	}
}

func TestWatcher_FailingRenderAbortsWithoutClear(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name    string
		stencil string
		content string
		// breakRole fails the role render instead of the stencil, which stays as shipped.
		breakRole bool
		// wantReason is the abort reason's prefix, which names the failing source.
		wantReason string
	}{
		{name: "resume", stencil: resumeStencilName, content: "line one\nline two\n", wantReason: "resume stencil " + resumeStencilName},
		{name: "role file", breakRole: true, wantReason: "role file failed to render"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			if c.breakRole {
				e.breakRoleRender()
			}
			e.injectHandoff()
			if !c.breakRole {
				if err := os.WriteFile(stencilstore.Path(e.stDir, c.stencil), []byte(c.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			e.finishNote()
			st := e.state()
			if st.Phase != PhaseIdle || e.s.count("clear") != 0 || !strings.HasPrefix(st.LastAbortReason, c.wantReason) {
				t.Fatalf("state = %+v calls = %v", st, e.s.calls)
			}
		})
	}
}

func TestWatcher_HandoffSendErrorResendsSamePathOnce(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.c.failNext("post", errBoom)
	e.s.usage["a"] = 2000
	e.s.events = []shuttleengine.Event{stop("a")}
	e.tick()
	e.clock.advance(11 * time.Second)
	e.tick()
	st := e.state()
	if st.Phase != PhaseHandoffRequested || st.Pending == nil || st.Pending.ID != 0 || st.Stuck != errBoom.Error() || !st.StuckByCreel {
		t.Fatalf("state = %+v, want the request pending with no id and the failure recorded", st)
	}
	if len(e.s.calls) != 0 {
		t.Fatalf("calls = %v, want nothing accepted by the failed call", e.s.calls)
	}
	e.tick()
	e.tick()
	if len(e.s.calls) != 1 || !strings.Contains(e.s.calls[0], st.PendingHandoff) {
		t.Fatalf("calls = %v, want the same request posted once, naming %s", e.s.calls, st.PendingHandoff)
	}
	if st := e.state(); st.Pending != nil || st.RequestID == 0 || st.Stuck != "" {
		t.Errorf("state = %+v, want the request's id saved and the failure cleared", st)
	}
}

func TestWatcher_ResumeSendErrorResendsOnce(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.reachClearing()
	e.tick() // clear typed, plugins queued
	e.c.failNext("inject", errBoom)
	e.tick() // plugins typed, the pointer's inject fails
	if st := e.state(); st.Pending == nil || st.Pending.ID != 0 || e.s.count("send:") != 1 {
		t.Fatalf("state = %+v calls = %v, want the pointer pending with no id", st, e.s.calls)
	}
	e.tick()
	e.tick()
	if e.s.count("send:") != 2 || e.s.calls[len(e.s.calls)-1] != "send:"+e.state().PendingResume {
		t.Fatalf("calls = %v, want the pointer sent once", e.s.calls)
	}
}

// TestWatcher_PhaseForDifferentStrandIsReset pins the reset of a phase that belongs to another strand:
// it withdraws, releases the old hold and clears the noticed mark of an entry whose resume line it withdrew,
// and a reset whose withdraw fails saves no reset and runs again on the next tick.
func TestWatcher_PhaseForDifferentStrandIsReset(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		run  func(t *testing.T, e *watchEnv)
	}{
		{"the reset withdraws, releases the old hold and clears the mark of an entry whose resume line was withdrawn", func(t *testing.T, e *watchEnv) {
			e.noticedResumedEntry()
			e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
			e.tick()
			st := e.state()
			if st.Phase != PhaseIdle || !strings.Contains(st.LastAbortReason, "resuming") || st.Pending != nil || st.RequestID != 0 {
				t.Fatalf("state = %+v", st)
			}
			if e.c.count("withdraw:") != 1 || e.c.count("release:") != 1 {
				t.Errorf("creel calls = %v, want one withdraw and one release", e.c.calls)
			}
			// The cleared mark has the watcher post the withdrawn line again on the same tick, and mark it noticed once more.
			if bodies := e.c.postBodies(fakeOrchStrandName); !slices.Equal(bodies, []string{pauserecord.ResumeLine}) {
				t.Errorf("posts to the orch = %v, want the resume line posted again", bodies)
			}
			if sessions := e.orchSessions(); len(sessions) != 1 || !sessions[0].ResumeNoticed {
				t.Errorf("orch sessions = %+v, want the line noticed again", sessions)
			}
		}},
		{"an entry is left alone when the withdrawn message is not the resume line", func(t *testing.T, e *watchEnv) {
			e.noticedResumedEntry()
			e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: "some other mail"}}
			e.tick()
			if st := e.state(); st.Phase != PhaseIdle {
				t.Fatalf("state = %+v", st)
			}
			if sessions := e.orchSessions(); len(sessions) != 1 || !sessions[0].ResumeNoticed {
				t.Errorf("orch sessions = %+v, want the mark kept", sessions)
			}
			e.assertNoCalls()
		}},
		{"a reset whose mark clear fails after the withdraw removed the resume line still clears the mark on the next tick", func(t *testing.T, e *watchEnv) {
			e.noticedResumedEntry()
			e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
			lock := e.pausePath + ".lock"
			if err := os.Remove(lock); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(lock, 0o755); err != nil {
				t.Fatal(err)
			}
			e.tickErr()
			if st := e.state(); st.Phase != PhaseResuming || !st.ResumeLineWithdrawn {
				t.Fatalf("state = %+v, want the phase kept and the withdrawn line recorded", st)
			}
			if err := os.Remove(lock); err != nil {
				t.Fatal(err)
			}
			e.c.withdrawn = nil
			e.tick()
			if st := e.state(); st.Phase != PhaseIdle || st.ResumeLineWithdrawn {
				t.Fatalf("state = %+v, want the reset done and the record cleared", st)
			}
			if bodies := e.c.postBodies(fakeOrchStrandName); !slices.Equal(bodies, []string{pauserecord.ResumeLine}) {
				t.Errorf("posts to the orch = %v, want the resume line posted again", bodies)
			}
		}},
		{"a reset whose withdraw fails saves no reset and runs again on the next tick", func(t *testing.T, e *watchEnv) {
			e.c.failNext("withdraw", errBoom)
			e.tick()
			st := e.state()
			if st.Phase != PhaseResuming || st.PhaseStrand != "old" || st.Stuck != errBoom.Error() || !st.StuckByCreel {
				t.Fatalf("state = %+v, want the phase kept with the failure recorded", st)
			}
			e.tick()
			if st := e.state(); st.Phase != PhaseIdle || st.Stuck != "" || e.c.count("withdraw:") != 2 {
				t.Fatalf("state = %+v creel calls = %v, want the reset run again and the failure cleared", st, e.c.calls)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.setState(func(s *State) {
				s.Phase = PhaseResuming
				s.PhaseStrand = "old"
				s.PendingResume = "resume"
				s.Pending = &PendingStep{Command: "clear", ID: 9}
				s.RequestID = 4
			})
			tt.run(t, e)
		})
	}
}

// noticedResumedEntry records a resumed hub entry that owns the orch s1 and has noticed its resume line.
func (e *watchEnv) noticedResumedEntry() {
	e.t.Helper()
	entry := pauserecord.Entry{
		Scope: pauserecord.ScopeHub, PausedAt: e.clock.now.Add(-time.Minute), ResumedAt: e.clock.now,
		Sessions: []pauserecord.Session{{GUID: "s1", Orch: true, ResumeNoticed: true}},
	}
	if _, err := pauserecord.Update(e.pausePath, e.clock.now, func(r *pauserecord.Record) error {
		r.Resumed = append(r.Resumed, entry)
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

func TestWatcher_StrandGoneIsDone(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.s.alive = false
	done, err := e.w.Tick()
	if err != nil || !done {
		t.Fatalf("Tick = %v, %v", done, err)
	}
	if e.state().WatcherExit == "" {
		t.Error("WatcherExit should be recorded")
	}
}

func TestWatcher_StrandReboundMidTickIsNotOverwritten(t *testing.T) {
	tiergate.Require(t, 0)
	e := newWatchEnv(t)
	e.s.alive = false
	e.s.onAlive = func() {
		e.setState(func(s *State) { s.Strand = "s2" })
	}
	done, err := e.w.Tick()
	if err != nil || done {
		t.Fatalf("Tick = %v, %v; want false, nil", done, err)
	}
	if st := e.state(); st.Strand != "s2" || st.WatcherExit != "" {
		t.Fatalf("the rebound state was overwritten: %+v", st)
	}

	e.s.alive, e.s.onAlive = true, nil
	e.tick()
	if e.w.strand != "s2" {
		t.Errorf("watcher strand = %q; want s2", e.w.strand)
	}

	t.Run("a session id read for a rebound strand is not written", func(t *testing.T) {
		e := newWatchEnv(t)
		e.setState(func(s *State) { s.SessionID = "launch-id" })
		e.s.sessionID = "other-id"
		e.s.onAlive = func() {
			e.setState(func(s *State) { s.Strand, s.SessionID = "s2", "" })
		}
		done, err := e.w.Tick()
		if err != nil || done {
			t.Fatalf("Tick = %v, %v; want false, nil", done, err)
		}
		if st := e.state(); st.Strand != "s2" || st.SessionID != "" {
			t.Errorf("the rebound state was overwritten: strand %q, session id %q; want s2 and empty", st.Strand, st.SessionID)
		}
	})
}

func TestWatcher_RecordsTheSessionIDItReads(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		recorded  string
		read      string
		readErr   error
		want      string
		wantTouch bool
		// wantMark is the exit-relaunch mark after the tick, from a state seeded with it set.
		wantMark bool
	}{
		{name: "a reading naming a new id records it and drops the exit-relaunch mark", recorded: "launch-id", read: "post-clear-id", want: "post-clear-id", wantTouch: true},
		{name: "a first fill keeps the mark", read: "launch-id", want: "launch-id", wantTouch: true, wantMark: true},
		{name: "an unchanged id writes nothing", recorded: "same-id", read: "same-id", want: "same-id", wantMark: true},
		{name: "a reading naming no id keeps the recorded one", recorded: "post-clear-id", want: "post-clear-id", wantMark: true},
		{name: "an unreadable reading keeps the id and the tick goes on", recorded: "launch-id", readErr: errBoom, want: "launch-id", wantMark: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newWatchEnv(t)
			e.setState(func(s *State) { s.SessionID, s.ExitRelaunch = tt.recorded, true })
			past := e.clock.now.Add(-time.Hour)
			if err := os.Chtimes(e.paths.StatePath, past, past); err != nil {
				t.Fatal(err)
			}
			e.s.sessionID, e.s.sessionStateErr = tt.read, tt.readErr

			done, err := e.w.Tick()
			if err != nil || done {
				t.Fatalf("Tick = %v, %v; want false, nil", done, err)
			}
			if got := e.state(); got.SessionID != tt.want || got.ExitRelaunch != tt.wantMark {
				t.Errorf("SessionID, ExitRelaunch = %q, %v; want %q, %v", got.SessionID, got.ExitRelaunch, tt.want, tt.wantMark)
			}
			info, err := os.Stat(e.paths.StatePath)
			if err != nil {
				t.Fatal(err)
			}
			if touched := !info.ModTime().Equal(past); touched != tt.wantTouch {
				t.Errorf("state file rewritten = %v; want %v", touched, tt.wantTouch)
			}
		})
	}
}

func waiting(msg string) shuttleengine.Event {
	return shuttleengine.Event{Kind: shuttleengine.EventWaiting, Message: msg}
}

// injectSoft reads one turn end ev at a soft-range reading and ticks past orch.soft_idle_s.
// It requires a soft handoff request.
func (e *watchEnv) injectSoft(ev shuttleengine.Event) {
	e.t.Helper()
	e.s.usage[ev.Message] = 600
	e.s.events = append(e.s.events, ev)
	e.tick()
	e.clock.advance(19 * time.Second)
	e.tick()
	e.assertNoCalls()
	e.clock.advance(time.Second)
	e.tick()
	st := e.state()
	if st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerSoft {
		e.t.Fatalf("state = %+v, want a soft handoff request", st)
	}
}

// TestWatcher_SoftDefer pins which reply to a soft request defers the cycle.
// A deferral needs a fresh turn end and the soft idle before another attempt.
func TestWatcher_SoftDefer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name string
		// compact runs the compact mode's soft request instead of the clear mode's.
		compact bool
		reply   string
		// noted writes the note and ends the turn with the reply.
		noted     bool
		wantPhase Phase
	}{
		{name: "DeferReturnsToIdle", reply: "defer", wantPhase: PhaseIdle},
		{name: "DeferAmongOtherTextDoesNotDefer", reply: "defer, but first a note", wantPhase: PhaseHandoffRequested},
		{name: "DeferWithTheNoteWrittenProceedsToClearing", reply: "defer", noted: true, wantPhase: PhaseClearing},
		{name: "CompactModeHonoursDefer", compact: true, reply: "defer", wantPhase: PhaseIdle},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t).withSoftTrigger()
			if tt.compact {
				e.withCompaction()
				e.cfg.SoftThresholdTokens, e.cfg.ThresholdTokens, e.cfg.SoftIdleS = 500, 5000, 20
				e.w = e.newWatcher()
			}
			e.injectSoft(stop("a"))
			if tt.noted {
				e.writeHandoff()
			}
			e.reply(tt.reply)
			if tt.noted {
				e.endTurn("note")
			} else {
				e.tick()
			}
			st := e.state()
			deferred := tt.wantPhase == PhaseIdle
			if st.Phase != tt.wantPhase || st.LastDeferral.IsZero() == deferred || (st.LastAbortReason == "deferred") != deferred {
				t.Fatalf("state = %+v, want %s with a deferral recorded = %v", st, tt.wantPhase, deferred)
			}
			e.assertCompactCalls(0)
			if !deferred {
				return
			}
			if !st.LastDeferral.Equal(e.clock.Now()) {
				t.Errorf("LastDeferral = %v, want the reply's read at %v", st.LastDeferral, e.clock.Now())
			}
			sends := e.s.count("send:")
			e.clock.advance(time.Hour)
			e.tick()
			if e.s.count("send:") != sends {
				t.Fatalf("a soft request was re-sent with no turn end after the deferral: calls = %v", e.s.calls)
			}
			e.s.usage["b"] = 600
			e.s.events = append(e.s.events, stop("b"))
			e.tick()
			e.clock.advance(19 * time.Second)
			e.tick()
			if e.s.count("send:") != sends {
				t.Fatalf("soft attempt before soft_idle_s after the new turn end: %v", e.s.calls)
			}
			e.clock.advance(time.Second)
			e.tick()
			if e.s.count("send:") != sends+1 || e.state().CycleTrigger != TriggerSoft {
				t.Fatalf("calls = %v state = %+v", e.s.calls, e.state())
			}
		})
	}
}

// TestWatcher_DeferRefusedInHardAndRequestedCycles pins that the orch hears by mail that its defer was refused,
// and that the refusal neither ends the cycle nor restarts the handoff timeout.
func TestWatcher_DeferRefusedInHardAndRequestedCycles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("hard", func(t *testing.T) {
		e := newWatchEnv(t)
		e.injectHandoff()
		e.reply("defer")
		e.tick()
		e.assertRefusals(1)
		if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerHard {
			t.Fatalf("state = %+v", st)
		}
		e.clock.advance(101 * time.Second)
		e.tick()
		if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "handoff timed out" || !st.LastDeferral.IsZero() {
			t.Fatalf("state = %+v", st)
		}
	})
	t.Run("requested", func(t *testing.T) {
		e := newWatchEnv(t)
		e.s.usage["a"] = 10
		e.s.events = []shuttleengine.Event{stop("a")}
		if err := RequestCycle(e.paths, CycleClear, e.clock.now); err != nil {
			t.Fatal(err)
		}
		e.tick()
		e.clock.advance(11 * time.Second)
		e.tick()
		e.reply("defer")
		e.tick()
		e.assertRefusals(1)
		if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerRequested {
			t.Fatalf("state = %+v", st)
		}
		e.clock.advance(101 * time.Second)
		e.tick()
		if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "handoff timed out" || !st.LastDeferral.IsZero() {
			t.Fatalf("state = %+v", st)
		}
	})
}

// TestWatcher_NoteReplyGate pins the note gate: it passes at a tick where the newest event read since the phase began is a turn end and the requested note exists and is not empty, whatever the orch replied.
func TestWatcher_NoteReplyGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// eventWithoutTurnEnd is an event of a kind that ends no turn, such as a turn start.
	eventWithoutTurnEnd := shuttleengine.Event{Kind: shuttleengine.EventWaiting + 1, Message: "turn start"}
	tests := []struct {
		name string
		// arrange leaves the note, the events and the mailbox in the state the row gates.
		arrange func(e *watchEnv, path string)
		// wantPhase is the phase after the row's last tick.
		wantPhase Phase
	}{
		{"ANoteWrittenWithNoTurnEndReadKeepsThePhase", func(e *watchEnv, path string) {
			e.writeHandoff()
			e.tick()
		}, PhaseHandoffRequested},
		{"ATurnEndWithAnEmptyNoteKeepsThePhase", func(e *watchEnv, path string) {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				e.t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				e.t.Fatal(err)
			}
			e.endTurn("note")
		}, PhaseHandoffRequested},
		{"ATurnEndWithNoNoteKeepsThePhase", func(e *watchEnv, path string) { e.endTurn("note") }, PhaseHandoffRequested},
		{"ATurnStartReadAfterTheTurnEndKeepsThePhase", func(e *watchEnv, path string) {
			e.endTurn("note")
			e.writeHandoff()
			e.s.events = append(e.s.events, eventWithoutTurnEnd)
			e.tick()
		}, PhaseHandoffRequested},
		{"AWrittenReplyWithTheNoteWrittenAndNoTurnEndKeepsThePhaseAndIsRead", func(e *watchEnv, path string) {
			e.writeHandoff()
			e.reply("written " + path)
			e.tick()
			if len(e.c.mailbox) != 0 {
				e.t.Errorf("mailbox = %+v, want the reply read", e.c.mailbox)
			}
		}, PhaseHandoffRequested},
		{"ANoteWrittenThenATurnEndMovesOnToClearing", func(e *watchEnv, path string) { e.finishNote() }, PhaseClearing},
		{"ATurnEndReadWhileTheNoteWasMissingPassesAtANewWatchersFirstTick", func(e *watchEnv, path string) {
			e.endTurn("note")
			e.writeHandoff()
			e.w = e.newWatcher()
			e.tick()
		}, PhaseClearing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.injectHandoff()
			tt.arrange(e, e.state().PendingHandoff)
			st := e.state()
			if st.Phase != tt.wantPhase {
				t.Fatalf("phase = %s, want %s; calls = %v", st.Phase, tt.wantPhase, e.s.calls)
			}
			if clears := e.s.count("clear"); (tt.wantPhase == PhaseClearing) != (clears == 1) {
				t.Errorf("clear calls = %d, want one exactly when the gate passed", clears)
			}
		})
	}
}

func TestWatcher_StepOutcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("an expired step inject is queued again and its stall shows until the step advances", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.reachClearing()
		e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelExpired, Stall: "the input box holds a draft"})
		e.tick()
		if st := e.state(); st.Phase != PhaseClearing || st.Stuck != "the input box holds a draft" || st.StuckByCreel || e.s.count("clear") != 2 {
			t.Fatalf("state = %+v calls = %v, want the clear queued again with the stall shown", st, e.s.calls)
		}
		e.tick()
		if st := e.state(); st.Phase != PhaseResuming || st.Stuck != "" {
			t.Fatalf("state = %+v, want the step advanced with the stall cleared", st)
		}
	})

	t.Run("an unconfirmed plugins inject advances the reload", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.reachClearing()
		e.tick() // the clear typed, the plugins queued
		e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelUnconfirmed})
		e.tick()
		if st := e.state(); st.Phase != PhaseResuming || e.reloadStepOf(st) != ReloadStepPointer {
			t.Fatalf("state = %+v, want the pointer step after an unconfirmed plugins reload", st)
		}
	})

	t.Run("an unconfirmed clear moves to resuming", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.reachClearing()
		e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelUnconfirmed})
		e.tick()
		if st := e.state(); st.Phase != PhaseResuming || st.CycleCount != 1 {
			t.Fatalf("state = %+v", st)
		}
	})

	t.Run("a plugins inject that keeps expiring is skipped at the timeout from its first queueing", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.reachClearing()
		e.tick() // the clear typed, the plugins queued
		if st := e.state(); st.ReloadStep != ReloadStepPlugins {
			t.Fatalf("state = %+v, want the plugins step", st)
		}
		e.c.autoLand = false
		for range 3 {
			e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelExpired, Stall: "the orch is busy"})
			e.clock.advance(30 * time.Second)
			e.tick()
			if st := e.state(); st.ReloadStep != ReloadStepPlugins || st.Stuck != "the orch is busy" {
				t.Fatalf("state = %+v, want the plugins step still queued with the stall shown", st)
			}
		}
		e.clock.advance(11 * time.Second)
		e.tick()
		if st := e.state(); st.Phase != PhaseResuming || e.reloadStepOf(st) != ReloadStepPointer || st.Stuck != "" {
			t.Fatalf("state = %+v, want the plugins step skipped at its timeout with the stall cleared", st)
		}
	})

	t.Run("a withdrawn inject returns to idle and releases the hold", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.reachClearing()
		e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelWithdrawnState})
		injects := len(e.c.injects)
		e.tick()
		if st := e.state(); st.Phase != PhaseIdle || e.c.count("release:") != 1 || len(e.c.injects) != injects {
			t.Fatalf("state = %+v creel calls = %v, want idle, one release and nothing queued again", st, e.c.calls)
		}
	})

	t.Run("a stale reason left in an idle state file is cleared by the first tick", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		raw, err := json.Marshal(State{Strand: "s1", Phase: PhaseIdle, Stuck: "a turn is running"})
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		fields["stuck_by_hold"] = true
		raw, err = json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(e.paths.StatePath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		e.tick()
		if st := e.state(); st.Stuck != "" || st.StuckByCreel {
			t.Fatalf("state = %+v, want the stale reason cleared", st)
		}
	})
}

func TestWatcher_CycleHold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a cycle spanning a hub pause keeps renewing its hold", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.injectHandoff()
		e.pauseHub("EXTERNAL", pauseGrace)
		holds, calls := e.c.count("hold:"), len(e.s.calls)
		for range 3 {
			e.tick()
		}
		if got := e.c.count("hold:"); got != holds+3 {
			t.Fatalf("holds = %d, want the hold renewed on each of the three held ticks (%d)", got, holds+3)
		}
		if len(e.s.calls) != calls || e.c.count("release:") != 0 {
			t.Errorf("calls = %v releases = %d, want the cycle held without a step or a release", e.s.calls, e.c.count("release:"))
		}
	})

	t.Run("a refused hold starts no cycle and is tried again", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.c.failNext("hold", errBoom)
		e.s.usage["a"] = 2000
		e.s.events = []shuttleengine.Event{stop("a")}
		e.tick()
		e.clock.advance(11 * time.Second)
		e.tick()
		if st := e.state(); st.Phase != PhaseIdle || len(e.c.posts) != 0 || st.Stuck != errBoom.Error() {
			t.Fatalf("state = %+v posts = %v, want no cycle started and the refusal shown", st, e.c.posts)
		}
		e.tick()
		if st := e.state(); st.Phase != PhaseHandoffRequested || len(e.c.posts) != 1 || st.Stuck != "" {
			t.Fatalf("state = %+v posts = %v, want the cycle started on the retry", st, e.c.posts)
		}
	})

	t.Run("a state reset to idle on another strand before the step is queued queues nothing", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.reachClearing()
		e.setState(func(st *State) { st.Pending = nil })
		injects := len(e.c.injects)
		e.s.onReadEvents = func() {
			if err := SaveState(e.paths, State{Strand: "s2", Phase: PhaseIdle}); err != nil {
				t.Error(err)
			}
		}
		e.tick()
		if len(e.c.injects) != injects || len(e.c.posts) != 1 {
			t.Errorf("injects = %v posts = %v, want nothing queued", e.c.injects, e.c.posts)
		}
		if st := e.state(); st.Strand != "s2" || st.Phase != PhaseIdle || st.Pending != nil {
			t.Errorf("state = %+v, want the reset kept as it was written", st)
		}
	})
}

// TestWatcher_CreelFailuresHoldTheCycle does not call t.Parallel: it asserts on the logger output,
// which is process-global.
func TestWatcher_CreelFailuresHoldTheCycle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("a failing call holds the cycle, logs once per change and never counts toward the tick-error cap", func(t *testing.T) {
		buf := logcapture.Capture(t)
		e := newWatchEnv(t)
		e.injectHandoff()
		for range maxConsecutiveTickErrors + 5 {
			e.c.failNext("hold", errBoom)
			e.tick()
		}
		if st := e.state(); st.Phase != PhaseHandoffRequested || st.Stuck != errBoom.Error() || !st.StuckByCreel {
			t.Fatalf("state = %+v, want the cycle held with the failure shown", st)
		}
		if got := strings.Count(buf.String(), "a creel call failed"); got != 1 {
			t.Errorf("failure logged %d times for one error, want once; log:\n%s", got, buf.String())
		}
		e.c.failNext("hold", errors.New("creel: the daemon is gone"))
		e.tick()
		if got := strings.Count(buf.String(), "a creel call failed"); got != 2 {
			t.Errorf("failure logged %d times after the error changed, want 2", got)
		}
	})

	t.Run("a sender-resolution refusal of the hold shows in Stuck", func(t *testing.T) {
		e := newWatchEnv(t)
		e.injectHandoff()
		refusal := errors.New("creel: the sender cannot be resolved; run it from the orch's strand")
		e.c.failNext("hold", refusal)
		e.tick()
		if st := e.state(); st.Stuck != refusal.Error() || !st.StuckByCreel {
			t.Fatalf("state = %+v, want the refusal shown", st)
		}
	})

	t.Run("a release that fails at the return to idle still returns to idle, and the next good tick clears it", func(t *testing.T) {
		e := newWatchEnv(t)
		e.injectHandoff()
		e.clock.advance(101 * time.Second)
		e.c.failNext("release", errBoom)
		e.tick()
		if st := e.state(); st.Phase != PhaseIdle || st.Stuck != errBoom.Error() || !st.StuckByCreel {
			t.Fatalf("state = %+v, want idle with the failed release recorded", st)
		}
		e.tick()
		if st := e.state(); st.Stuck != "" || st.StuckByCreel {
			t.Fatalf("state = %+v, want the failure cleared by a tick whose creel calls succeeded", st)
		}
	})

	t.Run("a recorded fresh-launch failure is retried on every tick, holding back every post, inject and hold until both calls succeed", func(t *testing.T) {
		e := newWatchEnv(t)
		e.setState(func(s *State) { s.FreshLaunchFailure = "withdraw after the fresh launch: boom" })
		releaseErr := errors.New("creel: release refused")

		e.c.failNext("withdraw", errBoom)
		e.tick()
		st := e.state()
		if st.FreshLaunchFailure == "" || st.Stuck != errBoom.Error() || st.StuckByCreel {
			t.Fatalf("state = %+v, want the failure kept and shown in Stuck without StuckByCreel", st)
		}
		e.c.failNext("release", releaseErr)
		e.tick()
		st = e.state()
		if st.FreshLaunchFailure == "" || st.Stuck != releaseErr.Error() || st.StuckByCreel {
			t.Fatalf("state = %+v, want the failure kept and rewritten with the release error", st)
		}
		if len(e.c.injects) != 0 || len(e.c.posts) != 0 || e.c.count("hold:") != 0 {
			t.Fatalf("injects = %+v posts = %+v calls = %v, want nothing posted, queued or held while the failure stands", e.c.injects, e.c.posts, e.c.calls)
		}

		e.tick()
		st = e.state()
		if st.FreshLaunchFailure != "" || st.Stuck != "" || st.StuckByCreel {
			t.Fatalf("state = %+v, want the failure and Stuck cleared once both calls succeeded", st)
		}
		if e.c.count("withdraw:") != 3 || e.c.count("release:") != 3 {
			t.Errorf("creel calls = %v, want a withdraw and a release on each of three ticks", e.c.calls)
		}
		lastWithdraw := -1
		for i, call := range e.c.calls {
			if call == "withdraw:"+fakeOrchStrandName {
				lastWithdraw = i
			}
		}
		firstInject := slices.IndexFunc(e.c.calls, func(call string) bool { return strings.HasPrefix(call, "inject:") })
		if firstInject != -1 && firstInject < lastWithdraw {
			t.Errorf("creel calls = %v, want no inject before the retry's withdraw succeeded", e.c.calls)
		}
	})

	t.Run("a retry whose withdraw removes a resume line clears that entry's noticed mark", func(t *testing.T) {
		e := newWatchEnv(t)
		e.noticedResumedEntry()
		e.setState(func(s *State) { s.FreshLaunchFailure = "release after the fresh launch: boom" })
		e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
		e.tick()
		if st := e.state(); st.FreshLaunchFailure != "" {
			t.Fatalf("state = %+v, want the failure cleared", st)
		}
		if bodies := e.c.postBodies(fakeOrchStrandName); !slices.Equal(bodies, []string{pauserecord.ResumeLine}) {
			t.Errorf("posts to the orch = %v, want the withdrawn resume line posted again", bodies)
		}
	})

	t.Run("a read acknowledgement that fails after the handler moved the phase keeps the phase and acts on the reply once", func(t *testing.T) {
		e := newWatchEnv(t).withSoftTrigger()
		e.injectSoft(stop("a"))
		e.reply("defer")
		e.c.failNext("acknowledge", errBoom)
		e.tick()
		st := e.state()
		if st.Phase != PhaseIdle || st.LastAbortReason != "deferred" || st.Stuck != errBoom.Error() || !st.StuckByCreel {
			t.Fatalf("state = %+v, want the phase the handler moved to kept with the failure shown", st)
		}
		deferredAt := st.LastDeferral
		e.clock.advance(time.Second)
		e.tick()
		e.tick()
		st = e.state()
		if st.Phase != PhaseIdle || !st.LastDeferral.Equal(deferredAt) {
			t.Errorf("state = %+v, want the deferral recorded once at %s", st, deferredAt)
		}
		if st.Stuck != "" || st.StuckByCreel {
			t.Errorf("state = %+v, want the failure cleared once the read was acknowledged", st)
		}
	})

	t.Run("a withdraw that removes a resume line whose mark clear fails is retried until the mark clears", func(t *testing.T) {
		e := newWatchEnv(t)
		e.noticedResumedEntry()
		e.setState(func(s *State) { s.FreshLaunchFailure = "release after the fresh launch: boom" })
		e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
		lock := e.pausePath + ".lock"
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		e.tick()
		st := e.state()
		if st.FreshLaunchFailure == "" || st.Stuck == "" || st.StuckByCreel || !st.ResumeLineWithdrawn {
			t.Fatalf("state = %+v, want the failure kept, shown in Stuck and the withdrawn line recorded", st)
		}
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		e.c.withdrawn = nil
		e.tick()
		if st := e.state(); st.FreshLaunchFailure != "" || st.ResumeLineWithdrawn {
			t.Fatalf("state = %+v, want the failure cleared once the mark clear succeeded", st)
		}
		if bodies := e.c.postBodies(fakeOrchStrandName); !slices.Equal(bodies, []string{pauserecord.ResumeLine}) {
			t.Errorf("posts to the orch = %v, want the withdrawn resume line posted again", bodies)
		}
	})

	t.Run("an inject creel journaled but answered with an error is adopted on the next tick", func(t *testing.T) {
		e := newWatchEnv(t)
		e.injectHandoff()
		e.writeHandoff()
		e.s.events = append(e.s.events, stop("note"))
		e.c.journalFails = []error{errBoom}
		e.tick()
		st := e.state()
		if st.Phase != PhaseClearing || st.Pending == nil || st.Pending.ID != 0 || st.Stuck != errBoom.Error() {
			t.Fatalf("state = %+v, want the clear pending with no id", st)
		}
		if len(e.c.sent) != 1 {
			t.Fatalf("sent = %+v, want the journaled clear", e.c.sent)
		}
		e.tick()
		st = e.state()
		if st.Pending == nil || st.Pending.ID != e.c.sent[0].ID || st.Stuck != "" {
			t.Fatalf("state = %+v, want the journaled clear adopted", st)
		}
		if len(e.c.injects) != 0 || e.s.count("clear") != 0 {
			t.Errorf("injects = %+v calls = %v, want nothing injected", e.c.injects, e.s.calls)
		}
	})
}

func TestWatcher_TurnEndCountsOnlyAfterSending(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	steps := []int{ReloadStepSkills, ReloadStepRetry, ReloadStepPointer}
	for _, step := range steps {
		t.Run(reloadStepName(step), func(t *testing.T) {
			t.Parallel()
			e := newWatchEnv(t)
			e.withSkills()
			e.reachReloadStep(step)
			id := e.lastInjectID()
			sending := e.clock.now.Add(10 * time.Second)
			// Not yet sent: an operator turn ending between the queueing and the sending confirms nothing.
			e.setOutcome(id, CreelOutcome{State: CreelQueued})
			e.s.events = append(e.s.events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "operator", At: e.clock.now.Add(5 * time.Second)})
			e.tick()
			e.setOutcome(id, CreelOutcome{State: CreelInjected, SendingAt: sending})
			e.tick()
			// A turn end stamped in the second of the sending record, and one with no time, confirm nothing.
			e.s.events = append(e.s.events,
				shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "same second", At: sending.Add(500 * time.Millisecond)},
				shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "no time"})
			e.tick()
			st := e.state()
			if st.Phase != PhaseResuming || e.reloadStepOf(st) != step {
				t.Fatalf("state = %+v, want the %s step still waiting", st, reloadStepName(step))
			}
			// A turn end a second later confirms it.
			e.s.events = append(e.s.events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "answer", At: sending.Add(time.Second)})
			e.tick()
			st = e.state()
			if step == ReloadStepPointer {
				if st.Phase != PhaseIdle {
					t.Fatalf("state = %+v, want idle after the pointer's turn end", st)
				}
				return
			}
			if e.reloadStepOf(st) == step && st.Pending != nil && st.Pending.ID == id {
				t.Fatalf("state = %+v, want the %s step settled by the turn end after its sending", st, reloadStepName(step))
			}
		})
	}
}
