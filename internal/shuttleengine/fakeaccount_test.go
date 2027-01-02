// fakeaccount_test.go implements the test doubles for accounts:
// the usage limit, the wait for its reset, the switch to another account and the relaunch under it.

package shuttleengine

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// switchFakeEngine is a hookStateSkillEngine that also resumes sessions and reads the usage limit.
// It also switches accounts.
// A turn end whose events line is limitLine reads as the provider's usage limit.
// Prepare records every spec and launch it was given.
// A Prepare of a spec that resumes a session returns that session's id, and a later fresh one returns freshSessionID.
type switchFakeEngine struct {
	*hookStateSkillEngine

	// limitLine is the turn end line the engine reads as the usage limit.
	limitLine string
	// switchAnswers is what SwitchAccount answers, call by call, the last answer sticking; none answers false.
	switchAnswers []bool
	// onSwitch runs inside every SwitchAccount call.
	onSwitch func()
	// prepareFailAt is the Prepare call that fails, counted from one; zero fails none.
	prepareFailAt int
	// freshSessionID is the session id a fresh Prepare returns once the original launches are past.
	freshSessionID string
	// originalLaunches is how many Prepare calls are the run's own launch before any relaunch.
	// It is one for a start and zero for a Wait.
	originalLaunches int
	// checkErr is what CheckResume returns once checkErrAfter calls have succeeded.
	checkErr error
	// checkErrAfter is how many CheckResume calls succeed before checkErr applies; zero applies it to every call.
	checkErrAfter int
	// checkWarning is the warning a CheckResume call that succeeds returns.
	checkWarning string
	// held is the session a live process holds, empty for none.
	held string
	// switchErr is what SwitchAccount fails with once its call is recorded.
	switchErr error
	// carried is what CarryTranscript reports: whether it copied the transcript.
	carried bool

	mu             sync.Mutex
	checks         int
	prepared       []Spec
	launches       []Launch
	switchRunDirs  []string
	switchTurnEnds []string
}

// newSwitchFakeEngine returns an engine whose first launch is prepareLaunch and whose startup reads ready.
// It reads "STOP:limit" as the usage limit and answers the account switch with true.
func newSwitchFakeEngine(prepareLaunch Launch) *switchFakeEngine {
	inner := &skillFakeEngine{
		fakeEngine: &fakeEngine{PrepareLaunch: prepareLaunch, StartupScript: []StartupState{StartupReady}},
		Timeout:    time.Minute,
		Reports:    []SkillLoadReport{{Verified: true, Loaded: []string{"a"}}},
	}
	return &switchFakeEngine{hookStateSkillEngine: &hookStateSkillEngine{skillFakeEngine: inner}, limitLine: "STOP:limit", switchAnswers: []bool{true}, freshSessionID: "session-fresh"}
}

func (e *switchFakeEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	e.mu.Lock()
	e.prepared = append(e.prepared, spec)
	call := len(e.prepared)
	e.mu.Unlock()
	if call == e.prepareFailAt {
		return Launch{}, errors.New("switchFakeEngine: scripted Prepare failure")
	}
	launch, err := e.skillFakeEngine.Prepare(runDir, spec, cfg)
	if err != nil {
		return Launch{}, err
	}
	launch.ResumeCmd = fmt.Sprintf("resume-%d", call)
	switch {
	case spec.ResumeSessionID != "":
		launch.SessionID = spec.ResumeSessionID
	case call > e.originalLaunches:
		launch.SessionID = e.freshSessionID
	}
	if spec.SkipSkillLoadTurn {
		launch.Cmd, launch.PromptLine = fmt.Sprintf("cmd-%d", call), ""
	}
	e.mu.Lock()
	e.launches = append(e.launches, launch)
	e.mu.Unlock()
	return launch, nil
}

func (e *switchFakeEngine) CarryTranscript(string, string, string) (bool, error) {
	return e.carried, nil
}

func (e *switchFakeEngine) CheckResume(string, string, string) (string, error) {
	e.mu.Lock()
	e.checks++
	call := e.checks
	e.mu.Unlock()
	if call <= e.checkErrAfter || e.checkErr == nil {
		return e.checkWarning, nil
	}
	return "", e.checkErr
}

// SessionHolder finds process 4242 holding the held session, and none holding another.
func (e *switchFakeEngine) SessionHolder(sessionID string) (int, bool, error) {
	if e.held == "" || sessionID != e.held {
		return 0, false, nil
	}
	return 4242, true, nil
}

// limited reports whether turnEnd reads as the usage limit.
func (e *switchFakeEngine) limited(turnEnd Event) bool {
	return e.limitLine != "" && strings.TrimSpace(string(turnEnd.Raw)) == e.limitLine
}

func (e *switchFakeEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	if e.limited(turnEnd) {
		return TurnEndActivity{APIError: true, APIErrorText: "limit", UsageLimit: UsageLimit{Limited: true}}
	}
	return e.hookStateSkillEngine.TurnEndActivity(turnEnd)
}

func (e *switchFakeEngine) TurnEndUsageLimited(turnEnd Event) bool { return e.limited(turnEnd) }

func (e *switchFakeEngine) SwitchAccount(runDir string, turnEnd Event) (bool, error) {
	e.mu.Lock()
	e.switchRunDirs = append(e.switchRunDirs, runDir)
	e.switchTurnEnds = append(e.switchTurnEnds, string(turnEnd.Raw))
	call := len(e.switchRunDirs)
	onSwitch := e.onSwitch
	e.mu.Unlock()
	if onSwitch != nil {
		onSwitch()
	}
	if e.switchErr != nil {
		return false, e.switchErr
	}
	if len(e.switchAnswers) == 0 {
		return false, nil
	}
	return e.switchAnswers[min(call-1, len(e.switchAnswers)-1)], nil
}

var (
	_ AccountSwitcher     = (*switchFakeEngine)(nil)
	_ UsageLimitReader    = (*switchFakeEngine)(nil)
	_ SessionResumer      = (*switchFakeEngine)(nil)
	_ SessionHolderFinder = (*switchFakeEngine)(nil)
	_ TranscriptCarrier   = (*switchFakeEngine)(nil)
	_ SessionSignalParser = (*switchFakeEngine)(nil)
)

// roomEngine is a fakeEngine that implements LaunchRoomKeeper with scripted answers, the last sticking.
// It records how many strands reed held at each ask, and the time and expected session time of each ask.
type roomEngine struct {
	*fakeEngine

	answers []LaunchRoom
	err     error
	reed    *fakeReed
	clock   Clock
	// strandsAtAsk is the count of AddStrand calls reed had seen at each ask.
	strandsAtAsk  []int
	askedAt       []time.Time
	expectedAtAsk []time.Duration
}

// ReserveLaunchRoom records the ask and answers the next scripted answer.
func (e *roomEngine) ReserveLaunchRoom(_ Spec, expected time.Duration) (LaunchRoom, error) {
	e.strandsAtAsk = append(e.strandsAtAsk, len(e.reed.AddStrandCalls))
	e.askedAt = append(e.askedAt, e.clock.Now())
	e.expectedAtAsk = append(e.expectedAtAsk, expected)
	if e.err != nil {
		return LaunchRoom{}, e.err
	}
	answer := e.answers[min(len(e.strandsAtAsk), len(e.answers))-1]
	return answer, nil
}

// switchAccountEngine is a fakeEngine that implements AccountSwitcher with a scripted answer.
// It records the run directory and turn end each ask carried.
type switchAccountEngine struct {
	*fakeEngine

	relaunch bool
	mu       sync.Mutex
	runDirs  []string
	turnEnds []Event
}

// SwitchAccount records the ask and answers the scripted relaunch.
func (e *switchAccountEngine) SwitchAccount(runDir string, turnEnd Event) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.runDirs = append(e.runDirs, runDir)
	e.turnEnds = append(e.turnEnds, turnEnd)
	return e.relaunch, nil
}

// limitWaitEngine is a sessionFakeEngine whose usage-limit line is both an API-error turn end and a Stop event.
// A provider's usage limit is both too.
// The limit states the reset resets returns, and none when resets is nil.
// The account switch answers relaunch or switchErr.
// With signalOnly set, the usage-limit line is an API-error turn end alone, which yields no event.
type limitWaitEngine struct {
	*sessionFakeEngine

	resets     func() time.Time
	relaunch   bool
	switchErr  error
	signalOnly bool
	// parseFailures is how many reads of the events file fail before one succeeds.
	parseFailures int

	mu   sync.Mutex
	asks int
}

// newLimitWaitEngine returns a limitWaitEngine whose limit states the reset resets returns.
// Its pane starts ready and its session reads alive.
func newLimitWaitEngine(resets func() time.Time) *limitWaitEngine {
	inner := &sessionFakeEngine{
		waitingEngine:  waitingEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}},
		liveness:       LivenessAlive,
		usageLimitLine: usageLimitLine,
	}
	return &limitWaitEngine{sessionFakeEngine: inner, resets: resets}
}

func (e *limitWaitEngine) ParseEvents(data []byte) ([]Event, error) {
	e.mu.Lock()
	failing := e.parseFailures > 0
	if failing {
		e.parseFailures--
	}
	e.mu.Unlock()
	if failing {
		return nil, errors.New("events file unreadable")
	}
	var events []Event
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == usageLimitLine {
			if !e.signalOnly {
				events = append(events, Event{Kind: EventStop, Message: "usage limit", Raw: []byte(usageLimitLine)})
			}
			continue
		}
		parsed, err := e.sessionFakeEngine.ParseEvents([]byte(line))
		if err != nil {
			return nil, err
		}
		events = append(events, parsed...)
	}
	return events, nil
}

func (e *limitWaitEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	if !e.TurnEndUsageLimited(turnEnd) {
		return e.sessionFakeEngine.TurnEndActivity(turnEnd)
	}
	limit := UsageLimit{Limited: true}
	if e.resets != nil {
		limit.ResetsAt = e.resets()
	}
	return TurnEndActivity{APIError: true, APIErrorText: "usage_limit", UsageLimit: limit}
}

func (e *limitWaitEngine) SwitchAccount(string, Event) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asks++
	return e.relaunch, e.switchErr
}

// switchAsks returns the number of account switches asked for.
func (e *limitWaitEngine) switchAsks() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.asks
}

var (
	_ AccountSwitcher  = (*limitWaitEngine)(nil)
	_ UsageLimitReader = (*limitWaitEngine)(nil)
	_ ActivityReader   = (*limitWaitEngine)(nil)
)

// limitReadingEngine reads a usage limit as limitWaitEngine does and has no account switch.
type limitReadingEngine struct {
	*limitWaitEngine
}

// SwitchAccount hides limitWaitEngine's switch, so the engine does not satisfy AccountSwitcher.
func (limitReadingEngine) SwitchAccount() {}

// relaunchReed is a skillReed whose one strand is live until EndStrandProcess holds it, and gone once removed or lost.
// The strand is strand-1 until AddStrand puts another in its place.
// RelaunchStrand brings it live again and plays the launch line's load turn, as a relaunched pane would.
// onRelaunch runs after that.
type relaunchReed struct {
	*skillReed

	// endLeavesDead makes a failing EndStrandProcess leave the strand not live, as a process that already exited.
	endLeavesDead bool
	// onRelaunch runs inside every successful RelaunchStrand.
	onRelaunch func()
	// beforeRelaunch runs at the start of every RelaunchStrand, before the fake records the call.
	beforeRelaunch func()

	mu                  sync.Mutex
	guid                string
	live, held, removed bool
}

// newRelaunchReed returns a relaunchReed over skill whose strand is live.
func newRelaunchReed(skill *skillReed) *relaunchReed {
	return &relaunchReed{skillReed: skill, guid: "strand-1", live: true}
}

// loseStrand makes reed stop tracking its strand, and gives the next added one the guid strand-2.
func (r *relaunchReed) loseStrand() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removed = true
	r.AddStrandResult = reedengine.Strand{GUID: "strand-2"}
}

func (r *relaunchReed) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	strand, err := r.skillReed.AddStrand(spec)
	if err != nil {
		return strand, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.guid, r.live, r.held, r.removed = strand.GUID, true, false, false
	return strand, nil
}

func (r *relaunchReed) Status() (reedengine.StatusResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.removed {
		return reedengine.StatusResult{}, nil
	}
	return reedengine.StatusResult{Strands: []reedengine.StrandStatus{{GUID: r.guid, PaneID: "%1", Live: r.live, Held: r.held}}}, nil
}

func (r *relaunchReed) RemoveStrand(guid string, recursive bool, reason string) (reedengine.Removed, error) {
	removed, err := r.fakeReed.RemoveStrand(guid, recursive, reason)
	r.mu.Lock()
	r.removed = true
	r.mu.Unlock()
	return removed, err
}

func (r *relaunchReed) EndStrandProcess(guid string) error {
	err := r.fakeReed.EndStrandProcess(guid)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil || r.endLeavesDead {
		r.live, r.held = false, true
	}
	return err
}

func (r *relaunchReed) RelaunchStrand(guid string, spec reedengine.RelaunchSpec) error {
	if r.beforeRelaunch != nil {
		r.beforeRelaunch()
	}
	if err := r.fakeReed.RelaunchStrand(guid, spec); err != nil {
		return err
	}
	r.mu.Lock()
	r.live, r.held = true, false
	r.mu.Unlock()
	if list, ok := strings.CutPrefix(spec.Cmd, "LOAD:"); ok {
		if err := r.skillReed.playLoad(list); err != nil {
			return err
		}
	}
	if r.onRelaunch != nil {
		r.onRelaunch()
	}
	return nil
}

// stranded reports whether the strand has not been removed.
func (r *relaunchReed) stranded() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.removed
}

var _ ReedOps = (*relaunchReed)(nil)

// stopReed is a reactingReed whose status drops the strand once the strand was removed.
type stopReed struct {
	*reactingReed
}

func (r *stopReed) Status() (reedengine.StatusResult, error) {
	if len(r.RemoveStrandCalls) > 0 {
		return reedengine.StatusResult{}, nil
	}
	return r.reactingReed.Status()
}
