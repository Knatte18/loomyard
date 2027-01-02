// fakestart_test.go implements the test doubles for a run's start:
// the startup probe, the skill-load turn and the first prompt.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// skillFakeEngine is a fakeEngine with the opt-in SkillLoader capability.
// SkillLoadMessage types "LOAD:<a,b>" for a list.
// ClassifySkillLoad answers each load turn's report from Reports in order; the last sticks once drained.
type skillFakeEngine struct {
	*fakeEngine

	Timeout time.Duration
	Reports []SkillLoadReport
	// HookState runs the start over a hookStateSkillEngine, with a SessionStart(startup) event already in the events file.
	HookState bool
	// APIErrorLine is the turn end line that the transcript marks as an API error.
	APIErrorLine string
	// Interrupted makes the engine read every turn start as interrupted by the operator.
	Interrupted bool
	// OnClassify, when set, runs after ClassifySkillLoad picked its report, once the load turn's end has been read.
	OnClassify func()
	// Draft is text the input box always holds; empty reads an empty box.
	Draft string

	mu         sync.Mutex
	classified int
}

func (e *skillFakeEngine) InputBoxText(string) (string, bool) { return e.Draft, true }

func (e *skillFakeEngine) SkillLoadMessage(skills []string) string {
	return "LOAD:" + strings.Join(skills, ",")
}

// Prepare, for a spec with skills, puts the load message on the launch line.
func (e *skillFakeEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	launch, err := e.fakeEngine.Prepare(runDir, spec, cfg)
	if err != nil {
		return launch, err
	}
	if len(spec.Skills) > 0 {
		launch.Cmd = e.SkillLoadMessage(spec.Skills)
	}
	return launch, nil
}

func (e *skillFakeEngine) ClassifySkillLoad(_ Event, _ []string) SkillLoadReport {
	e.mu.Lock()
	defer e.mu.Unlock()
	var report SkillLoadReport
	if len(e.Reports) > 0 {
		report = e.Reports[min(e.classified, len(e.Reports)-1)]
		e.classified++
	}
	if e.OnClassify != nil {
		e.OnClassify()
	}
	return report
}

func (e *skillFakeEngine) DefaultSkillLoadTimeout() time.Duration { return e.Timeout }

var _ SkillLoader = (*skillFakeEngine)(nil)

// hookStateSkillEngine is a skillFakeEngine that also reads hook state:
// the session signal parser, a live prober, and an idle reading of its own.
// A capture is idle when it starts with "IDLE".
// The pane fallback refuses a pane the test leaves busy,
// so a send of the start that goes through rests on the hook reading of the load turn's end.
type hookStateSkillEngine struct {
	*skillFakeEngine

	hooks idleEngine
}

func (e *hookStateSkillEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	return e.hooks.ParseSessionSignals(data)
}

func (e *hookStateSkillEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	return e.hooks.TurnEndActivity(turnEnd)
}

func (e *hookStateSkillEngine) ProcessLiveness(string) Liveness { return LivenessAlive }

func (e *hookStateSkillEngine) TurnStartInterrupt(SessionSignal) (time.Time, bool) {
	return time.Time{}, e.Interrupted
}

func (e *hookStateSkillEngine) IdleSession(capture string) bool {
	return e.hooks.IdleSession(capture)
}

var (
	_ SessionSignalParser = (*hookStateSkillEngine)(nil)
	_ SessionProber       = (*hookStateSkillEngine)(nil)
	_ SkillLoader         = (*hookStateSkillEngine)(nil)
	_ ActivityReader      = (*hookStateSkillEngine)(nil)
)

// skillReed is a fakeReed whose pane capture echoes the load message the launch line carried.
// As the pane does, it echoes every text pasted into it.
// It plays a scripted reaction to each "LOAD:<list>" load turn, counting turns from zero:
// a pasted one arrives through PasteSubmit and the launch-carried first one through AddStrand's Cmd.
// A turn in Hangs never ends, and one in Dies kills the strand's pane at the second Status call after the turn is played.
// A turn in none of Hangs, Dies and LateEnds appends a turn end to the run's events file at once.
type skillReed struct {
	*fakeReed

	EventsPath func() string
	Hangs      map[int]bool
	Dies       map[int]bool
	// LateEnds maps a turn to the number of Status calls before its turn end is appended.
	LateEnds map[int]int
	// TurnEnds maps a turn to the line that ends it in place of a plain turn end, such as an API error's.
	TurnEnds map[int]string
	// OpenTurns makes a hanging or late turn write its turn start at once, as a provider does while it works on the turn.
	OpenTurns bool
	// Carries maps a turn to the turn the operator starts and ends after it, in place of the load the shuttle types again.
	Carries map[int]carriedTurn
	// LoadSendErrs is consumed FIFO by each pasted "LOAD:<list>": a non-nil entry fails that send, a nil one pastes it.
	LoadSendErrs []error
	// Notifier, when set, is the runner's notifier.
	Notifier func(line string) error
	// Screen, when set, is the first line of every capture, ahead of the sent texts.
	Screen string
	// PauseFor, when set, is how long a hub pause lasts that begins PauseAfter into the start.
	PauseAfter, PauseFor time.Duration

	loads    int
	ends     int
	dead     bool
	deathIn  int
	lateEnds []lateTurnEnd
	launched []string
}

// lateTurnEnd is a turn end waiting for statusLeft more Status calls before it is appended.
// A raw one is appended as the line stands, with no turn start before it.
type lateTurnEnd struct {
	line       string
	statusLeft int
	raw        bool
}

// carriedTurn is a turn the operator starts after startAfter Status calls and ends after endAfter.
// The count starts once the turn it follows is played, and startup takes the first Status call.
// A startAfter of 2 therefore lands the turn start in the first call made while the load is awaited.
type carriedTurn struct {
	startAfter, endAfter int
}

func (r *skillReed) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	strand, err := r.fakeReed.AddStrand(spec)
	if err != nil {
		return strand, err
	}
	if list, ok := strings.CutPrefix(spec.Cmd, "LOAD:"); ok {
		r.launched = append(r.launched, spec.Cmd)
		if err := r.playLoad(list); err != nil {
			return reedengine.Strand{}, err
		}
	}
	return strand, nil
}

func (r *skillReed) PasteSubmit(guid, text string, submit bool) error {
	if strings.HasPrefix(text, "LOAD:") && len(r.LoadSendErrs) > 0 {
		scripted := r.LoadSendErrs[0]
		r.LoadSendErrs = r.LoadSendErrs[1:]
		if scripted != nil {
			return scripted
		}
	}
	if err := r.fakeReed.PasteSubmit(guid, text, submit); err != nil {
		return err
	}
	list, ok := strings.CutPrefix(text, "LOAD:")
	if !ok {
		return nil
	}
	return r.playLoad(list)
}

// playLoad plays the reaction to one load turn for list, pasted or carried on the launch line.
// A turn in Dies kills the pane at the second Status call after it,
// so a launch-carried one dies while its load is awaited, not during startup.
func (r *skillReed) playLoad(list string) error {
	turn := r.loads
	r.loads++
	if r.Dies[turn] {
		r.deathIn = 2
		return nil
	}
	wait, late := r.LateEnds[turn]
	if r.OpenTurns && (late || r.Hangs[turn]) {
		if err := r.appendEvents("START\n"); err != nil {
			return err
		}
	}
	if r.Hangs[turn] {
		return nil
	}
	line := "STOP:loaded " + list
	if end, scripted := r.TurnEnds[turn]; scripted {
		line = end
	}
	if carried, ok := r.Carries[turn]; ok {
		r.lateEnds = append(r.lateEnds,
			lateTurnEnd{line: "START\n", statusLeft: carried.startAfter, raw: true},
			lateTurnEnd{line: "STOP:carried on\n", statusLeft: carried.endAfter, raw: true},
		)
	}
	if late {
		r.lateEnds = append(r.lateEnds, lateTurnEnd{line: line, statusLeft: wait})
		return nil
	}
	return r.appendTurnEnd(line)
}

// appendTurnEnd appends a turn start and then line to the run's events file, and counts the turn end.
func (r *skillReed) appendTurnEnd(line string) error {
	// A real turn's hooks write its start before its end, which the hook fold needs to read the pane idle afterwards.
	if err := r.appendEvents("START\n" + line + "\n"); err != nil {
		return err
	}
	r.ends++
	return nil
}

// appendEvents appends text to the run's events file, creating the file when it is missing.
func (r *skillReed) appendEvents(text string) error {
	f, err := os.OpenFile(r.EventsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(text)
	return err
}

func (r *skillReed) Status() (reedengine.StatusResult, error) {
	if r.deathIn > 0 {
		r.deathIn--
		r.dead = r.deathIn == 0
	}
	pending := r.lateEnds[:0]
	for _, late := range r.lateEnds {
		late.statusLeft--
		if late.statusLeft > 0 {
			pending = append(pending, late)
			continue
		}
		appendLate := r.appendTurnEnd
		if late.raw {
			appendLate = r.appendEvents
		}
		if err := appendLate(late.line); err != nil {
			return reedengine.StatusResult{}, err
		}
	}
	r.lateEnds = pending
	status, err := r.fakeReed.Status()
	if err != nil || !r.dead {
		return status, err
	}
	strands := append([]reedengine.StrandStatus(nil), status.Strands...)
	for i := range strands {
		strands[i].Live = false
	}
	status.Strands = strands
	return status, nil
}

func (r *skillReed) CapturePane(guid string) (string, error) {
	r.fakeReed.mu.Lock()
	defer r.fakeReed.mu.Unlock()
	var b strings.Builder
	if r.Screen != "" {
		b.WriteString(r.Screen + "\n")
	}
	for _, text := range r.launched {
		b.WriteString(text + "\n")
	}
	for _, call := range r.fakeReed.PasteSubmitCalls {
		b.WriteString(call.Text + "\n")
	}
	return b.String(), nil
}

var _ ReedOps = (*skillReed)(nil)

// scriptedIdleEngine is a startSendEngine whose pane reads busy for the first busyReads idle readings and idle after.
// onRead runs before each reading is answered, with the reading's number counted from one.
type scriptedIdleEngine struct {
	*startSendEngine

	busyReads int
	onRead    func(read int)
	reads     int
}

func (e *scriptedIdleEngine) IdleSession(string) bool {
	e.reads++
	if e.onRead != nil {
		e.onRead(e.reads)
	}
	return e.reads > e.busyReads
}

// startupCheckEngine is a fakeEngine that counts its checks after startup.
type startupCheckEngine struct {
	*fakeEngine
	checks atomic.Int32
}

// CheckAfterStartup counts one check.
func (e *startupCheckEngine) CheckAfterStartup() {
	e.checks.Add(1)
}

// startSendEngine is skillFakeEngine with a scripted idle reading, a scripted input box and session signals;
// so start's sends can be made busy or unlandable.
// IdleSession answers idle for every capture, InputBoxText answers box and runs onRead first;
// "START" is a turn start.
type startSendEngine struct {
	*skillFakeEngine

	idle bool
	// idleWhen, when set, answers the idle reading in place of idle.
	idleWhen func() bool
	box      string
	onRead   func()
}

func (e *startSendEngine) IdleSession(string) bool {
	if e.idleWhen != nil {
		return e.idleWhen()
	}
	return e.idle
}
func (e *startSendEngine) SubmitSettle() time.Duration { return 100 * time.Millisecond }
func (e *startSendEngine) InputBoxText(string) (text string, ok bool) {
	if e.onRead != nil {
		e.onRead()
	}
	return e.box, true
}
func (e *startSendEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "START" {
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart})
		}
	}
	return signals, len(data)
}

var _ SessionSignalParser = (*startSendEngine)(nil)

// styledStartSendEngine is a startSendEngine whose box reading judges a styled capture, which it takes as plain as it is.
type styledStartSendEngine struct {
	*startSendEngine
}

func (e *styledStartSendEngine) PlainBoxCapture(styled string) string { return styled }

var _ StyledBoxReader = (*styledStartSendEngine)(nil)

// pasteLoadReed is a skillReed that runs onPaste before each paste is recorded.
type pasteLoadReed struct {
	*skillReed

	onPaste func(text string)
}

func (r *pasteLoadReed) PasteSubmit(guid, text string, submit bool) error {
	if r.onPaste != nil {
		r.onPaste(text)
	}
	return r.skillReed.PasteSubmit(guid, text, submit)
}

// keyTimesReed records the clock time of every SendKey call.
type keyTimesReed struct {
	*fakeReed
	clock Clock
	times []time.Time
}

func (r *keyTimesReed) SendKey(guid, key string) error {
	r.times = append(r.times, r.clock.Now())
	return r.fakeReed.SendKey(guid, key)
}

var _ ReedOps = (*keyTimesReed)(nil)

// brokenRunRecordReed is a skillReed that, once a load turn is pasted, replaces run.json with a non-empty directory,
// so the next save of the record fails.
type brokenRunRecordReed struct {
	*skillReed
}

func (r *brokenRunRecordReed) PasteSubmit(guid, text string, submit bool) error {
	if err := r.skillReed.PasteSubmit(guid, text, submit); err != nil {
		return err
	}
	if !strings.HasPrefix(text, "LOAD:") {
		return nil
	}
	record := filepath.Join(filepath.Dir(filepath.Dir(r.EventsPath())), runStateFileName)
	if err := os.Remove(record); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(record, "blocker"), 0o755); err != nil {
		return err
	}
	return nil
}

// captureReed is a skillReed whose captures a row scripts.
// A non-empty styled is what CapturePaneStyled answers.
// A plain capture fails once the clock has reached a non-zero failFrom.
type captureReed struct {
	*skillReed
	styled   string
	clock    Clock
	failFrom time.Time
}

func (r *captureReed) CapturePane(guid string) (string, error) {
	if !r.failFrom.IsZero() && !r.clock.Now().Before(r.failFrom) {
		return "", errors.New("pane gone")
	}
	return r.skillReed.CapturePane(guid)
}

func (r *captureReed) CapturePaneStyled(guid string) (string, error) {
	if r.styled != "" {
		return r.styled, nil
	}
	return r.skillReed.CapturePaneStyled(guid)
}

// promptTurnStartReed is a skillReed whose pasted prompt starts a turn when turnStarts is set.
// The turn start is what a provider's hook records on submit.
type promptTurnStartReed struct {
	*skillReed
	prompt     string
	turnStarts bool
}

func (r *promptTurnStartReed) PasteSubmit(guid, text string, submit bool) error {
	if err := r.skillReed.PasteSubmit(guid, text, submit); err != nil {
		return err
	}
	if r.turnStarts && text == r.prompt {
		return r.appendEvents("START\n")
	}
	return nil
}
