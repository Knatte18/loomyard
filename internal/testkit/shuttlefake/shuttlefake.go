// Package shuttlefake fakes the two seams a shuttle consumer is built over:
// shuttleengine.Engine and shuttleengine.ReedOps.
//
// Engine is inert until a field or func override scripts it, and records what Prepare was handed.
// Reed keeps a strand table, so a test sees the liveness a real reed would report.
// Neither fake asserts anything or takes a testing.TB; a test reads the recorded fields and asserts itself.
// SignalEngine is the kit's opt-in signal-reading engine.
// Engine implements no session-signal reading.
// Nor does it resume a session; ResumeEngine is the kit's opt-in engine that does.
// The kit also holds a golden of a Claude reading in neutral types, TokencountRunReads.
//
// The import cycle forbids this kit in internal/shuttleengine's own tests.
package shuttlefake

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Engine is a shuttleengine.Engine whose every answer is inert unless scripted.
// Startup answers StartupReady by default; set StartupFn for another state.
// Every pane reads idle with an empty input box, so a paste lands at once.
// Fields are read after the run under test has returned; the fake locks only its own writes.
type Engine struct {
	mu sync.Mutex

	// PrepareLaunch is the Launch Prepare returns when PrepareFn is nil and PrepareErr is nil.
	// The zero value answers a canned launch command and session id.
	PrepareLaunch *shuttleengine.Launch
	PrepareErr    error
	// PrepareCalls counts Prepare calls, and LastSpec and LastPrompt hold the latest call's Spec and its Prompt.
	PrepareCalls int
	LastSpec     shuttleengine.Spec
	LastPrompt   string

	// Events and EventsErr are what ParseEvents answers when ParseEventsFn is nil.
	Events    []shuttleengine.Event
	EventsErr error
	// Audit is what AuditForks answers.
	Audit shuttleengine.ForkAudit

	PrepareFn           func(runDir string, spec shuttleengine.Spec, cfg shuttleengine.Config) (shuttleengine.Launch, error)
	ParseEventsFn       func(data []byte) ([]shuttleengine.Event, error)
	StartupFn           func(capture string) shuttleengine.StartupState
	SkillLoadMessageFn  func(skills []string) string
	ClassifySkillLoadFn func(turnEnd shuttleengine.Event, skills []string) shuttleengine.SkillLoadReport
}

var (
	_ shuttleengine.Engine             = (*Engine)(nil)
	_ shuttleengine.SkillLoader        = (*Engine)(nil)
	_ shuttleengine.InterruptGuard     = (*Engine)(nil)
	_ shuttleengine.RewindPickerReader = (*Engine)(nil)
)

// SignalEngine embeds Engine and adds the shuttleengine.SessionSignalParser reading of session signals.
// A line of the form "@<RFC 3339 time>" stamps the next line.
// The embedded ParseEvents reads each line alone.
// A line it reads as an EventStop gives a turn-end signal, timed by the stamp before that line.
// A Stop with no stamp or a malformed one gets the zero time.
// A test that builds one sets the embedded ParseEventsFn to a per-line reading.
// The default ParseEvents answers the fixed Events whatever its input.
type SignalEngine struct {
	*Engine
}

var _ shuttleengine.SessionSignalParser = (*SignalEngine)(nil)

// ParseSessionSignals returns the turn-end signals of data's complete lines in file order.
// The int result is the count of bytes consumed.
// It ends at the last complete line, but stops before a trailing run of stamp lines with no payload after them,
// so the next read sees each such stamp together with its payload.
func (e *SignalEngine) ParseSessionSignals(data []byte) ([]shuttleengine.SessionSignal, int) {
	end := strings.LastIndexByte(string(data), '\n') + 1
	var signals []shuttleengine.SessionSignal
	var stamp time.Time
	// stampRunStart is the offset of the first line of the trailing stamp run, or end when there is none.
	stampRunStart := end
	offset := 0
	for _, line := range strings.Split(string(data[:end]), "\n") {
		lineStart := offset
		offset += len(line) + 1
		trimmed := strings.TrimSpace(line)
		if text, isStamp := strings.CutPrefix(trimmed, "@"); isStamp {
			if stampRunStart == end {
				stampRunStart = lineStart
			}
			stamp, _ = time.Parse(time.RFC3339, text)
			continue
		}
		if trimmed == "" {
			continue
		}
		stampRunStart = end
		at := stamp
		stamp = time.Time{}
		events, _ := e.ParseEvents([]byte(line))
		for _, event := range events {
			if event.Kind == shuttleengine.EventStop {
				signals = append(signals, shuttleengine.SessionSignal{
					Kind: shuttleengine.SessionSignalTurnEnd, At: at, Event: true, Raw: []byte(trimmed),
				})
				break
			}
		}
	}
	return signals, stampRunStart
}

// ResumeEngine embeds Engine and adds the shuttleengine.SessionResumer capability,
// so a start of a recorded session goes through.
type ResumeEngine struct {
	*Engine
}

var _ shuttleengine.SessionResumer = (*ResumeEngine)(nil)

// CheckResume confirms every session as resumable.
func (e *ResumeEngine) CheckResume(sessionID, workdir, runDir string) (string, error) {
	return "", nil
}

//go:embed tokencount-run-reads.json
var tokencountRunReadsJSON []byte

// TokencountRunReads returns the reading of a located tokencount run in neutral types.
// It holds one SessionRead per session, in located order.
// It is the golden of the Claude reader over its tokencount-run transcripts.
func TokencountRunReads() []shuttleengine.SessionRead {
	var reads []shuttleengine.SessionRead
	if err := json.Unmarshal(tokencountRunReadsJSON, &reads); err != nil {
		panic(fmt.Sprintf("shuttlefake: decode tokencount-run-reads.json: %v", err))
	}
	return reads
}

// Agents returns the agents.yaml template, resolved as a hub with no agents.yaml would resolve it.
// It is the Config.Agents a runner needs to start any role.
func Agents(t testing.TB) agentconfig.Config {
	t.Helper()
	agents, err := agentconfig.Load(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("agentconfig.Load() error = %v", err)
	}
	return agents
}

// EngineName is the name EngineSet registers its engine under, and the default of the set it returns.
const EngineName = "fake"

// EngineSet wraps one engine as a set registered under EngineName, which is also its default.
func EngineSet(engine shuttleengine.Engine) shuttleengine.EngineSet {
	return shuttleengine.NewEngineSet(EngineName, map[string]shuttleengine.Engine{EngineName: engine})
}

// RunningTurn answers false.
func (e *Engine) RunningTurn(capture string) bool {
	return false
}

// RewindPicker answers false.
func (e *Engine) RewindPicker(capture string) bool {
	return false
}

// InterruptSettle answers 0.
func (e *Engine) InterruptSettle() time.Duration {
	return 0
}

// Prepare records the call and answers PrepareFn, else PrepareErr, else PrepareLaunch, else a canned launch.
func (e *Engine) Prepare(runDir string, spec shuttleengine.Spec, cfg shuttleengine.Config) (shuttleengine.Launch, error) {
	e.mu.Lock()
	e.PrepareCalls++
	e.LastSpec = spec
	e.LastPrompt = spec.Prompt
	e.mu.Unlock()
	if e.PrepareFn != nil {
		return e.PrepareFn(runDir, spec, cfg)
	}
	if e.PrepareErr != nil {
		return shuttleengine.Launch{}, e.PrepareErr
	}
	if e.PrepareLaunch != nil {
		return *e.PrepareLaunch, nil
	}
	return shuttleengine.Launch{Cmd: "fake-launch-cmd", SessionID: "fake-session"}, nil
}

// ParseEvents answers ParseEventsFn, else EventsErr, else Events.
func (e *Engine) ParseEvents(data []byte) ([]shuttleengine.Event, error) {
	if e.ParseEventsFn != nil {
		return e.ParseEventsFn(data)
	}
	if e.EventsErr != nil {
		return nil, e.EventsErr
	}
	return e.Events, nil
}

// Startup answers StartupFn, else StartupReady.
func (e *Engine) Startup(capture string) shuttleengine.StartupState {
	if e.StartupFn != nil {
		return e.StartupFn(capture)
	}
	return shuttleengine.StartupReady
}

// InterruptSequence answers no inputs.
func (e *Engine) InterruptSequence() []shuttleengine.PaneInput {
	return nil
}

// TrustDismissSequence answers no inputs.
func (e *Engine) TrustDismissSequence(capture string) []shuttleengine.PaneInput {
	return nil
}

// PasteSubmits answers true.
func (e *Engine) PasteSubmits() bool {
	return true
}

// OwnPastePlaceholder answers false.
func (e *Engine) OwnPastePlaceholder(boxText, text string) bool {
	return false
}

// InputBoxText answers an empty box.
func (e *Engine) InputBoxText(capture string) (string, bool) {
	return "", true
}

// SubmitSettle answers 0.
func (e *Engine) SubmitSettle() time.Duration {
	return 0
}

// IdleSession answers true.
func (e *Engine) IdleSession(capture string) bool {
	return true
}

// PaneTooShort answers false.
func (e *Engine) PaneTooShort(capture string) bool {
	return false
}

// ContextTokens answers the zero reading.
func (e *Engine) ContextTokens(turnEnd shuttleengine.Event) shuttleengine.ContextReading {
	return shuttleengine.ContextReading{}
}

// CompactedSince answers no compaction.
func (e *Engine) CompactedSince(turnEnd shuttleengine.Event, since time.Time) (shuttleengine.CompactionBoundary, bool) {
	return shuttleengine.CompactionBoundary{}, false
}

// ClearSessionSequence answers no inputs.
func (e *Engine) ClearSessionSequence() []shuttleengine.PaneInput {
	return nil
}

// CompactSessionSequence answers no inputs.
func (e *Engine) CompactSessionSequence(focus string) []shuttleengine.PaneInput {
	return nil
}

// ReloadPluginsSequence answers no inputs.
func (e *Engine) ReloadPluginsSequence() []shuttleengine.PaneInput {
	return nil
}

// SkillLoadMessage answers SkillLoadMessageFn, else the skills joined by commas.
func (e *Engine) SkillLoadMessage(skills []string) string {
	if e.SkillLoadMessageFn != nil {
		return e.SkillLoadMessageFn(skills)
	}
	return strings.Join(skills, ",")
}

// ClassifySkillLoad answers ClassifySkillLoadFn, else a verified report with every skill loaded.
func (e *Engine) ClassifySkillLoad(turnEnd shuttleengine.Event, skills []string) shuttleengine.SkillLoadReport {
	if e.ClassifySkillLoadFn != nil {
		return e.ClassifySkillLoadFn(turnEnd, skills)
	}
	return shuttleengine.SkillLoadReport{Verified: true, Loaded: skills}
}

// DefaultSkillLoadTimeout answers a bound of one second.
func (e *Engine) DefaultSkillLoadTimeout() time.Duration {
	return time.Second
}

// KeepWarmCaps answers zero caps and no error, so no session is kept warm.
func (e *Engine) KeepWarmCaps(role string) (time.Duration, time.Duration, error) {
	return 0, 0, nil
}

// AuditForks answers Audit.
func (e *Engine) AuditForks(sessionIDs []string, workdir string) (shuttleengine.ForkAudit, error) {
	return e.Audit, nil
}

// Reed is a shuttleengine.ReedOps over a strand table.
// AddStrand mints a GUID and marks the strand live, RemoveStrand retires it, and Status reports what is left.
// Its methods are safe for concurrent use.
// Fields are read after the run under test has returned.
type Reed struct {
	mu   sync.Mutex
	next int

	// Strands is the table Status reports, in add order.
	// Seed it directly to script a strand that was not added.
	Strands []reedengine.StrandStatus
	// RemovedGUIDs records every GUID RemoveStrand retired, in call order.
	RemovedGUIDs []string
	// AddedSpecs records every AddSpec AddStrand was handed, in call order.
	AddedSpecs []reedengine.AddSpec

	// StatusErr makes Status fail; StatusFn replaces it entirely.
	StatusErr error
	// RemoveErr makes RemoveStrand fail without retiring the strand.
	RemoveErr error
	// Shortname, when set, names a minted strand <Shortname>:<role> in place of the bare role.
	Shortname string

	SendKeyCalls []SendKeyCall

	// PasteSubmitCalls records every PasteSubmit call, in call order.
	PasteSubmitCalls []PasteSubmitCall
	// Quiet is the quiet window OperatorActive answers; zero answers 5 s.
	Quiet time.Duration

	AddStrandFn   func(spec reedengine.AddSpec) (reedengine.Strand, error)
	StatusFn      func() (reedengine.StatusResult, error)
	PasteSubmitFn func(guid, text string, submit bool) error
	SendKeyFn     func(guid, key string) error
	CapturePaneFn func(guid string) (string, error)
	// CapturePaneStyledFn answers CapturePaneStyled; nil answers an empty capture.
	CapturePaneStyledFn func(guid string) (string, error)
}

// PasteSubmitCall is one recorded PasteSubmit call.
type PasteSubmitCall struct {
	GUID   string
	Text   string
	Submit bool
}

// SendKeyCall is one recorded SendKey call.
type SendKeyCall struct {
	GUID string
	Key  string
}

var _ shuttleengine.ReedOps = (*Reed)(nil)

// AddStrand answers AddStrandFn, else mints a live strand named after the spec.
func (r *Reed) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	r.mu.Lock()
	r.AddedSpecs = append(r.AddedSpecs, spec)
	r.mu.Unlock()
	if r.AddStrandFn != nil {
		return r.AddStrandFn(spec)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	name := spec.NameOverride
	if name == "" {
		name = spec.Role
		if r.Shortname != "" {
			name = r.Shortname + ":" + name
		}
	}
	strand := reedengine.Strand{
		GUID:      fmt.Sprintf("fake-guid-%d", r.next),
		Name:      name,
		Parent:    spec.Parent,
		Cmd:       spec.Cmd,
		ResumeCmd: spec.ResumeCmd,
		SessionID: spec.SessionID,
		Provider:  spec.Provider,
		PaneID:    fmt.Sprintf("%%%d", r.next),
		Display:   spec.Display,
	}
	r.Strands = append(r.Strands, reedengine.StrandStatus{GUID: strand.GUID, Name: strand.Name, PaneID: strand.PaneID, Live: true})
	return strand, nil
}

// RemoveStrand answers RemoveErr, else retires the strand and records its GUID.
// An unknown GUID is recorded and answers an empty Removed.
func (r *Reed) RemoveStrand(guid string, recursive bool, _ string) (reedengine.Removed, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.RemoveErr != nil {
		return reedengine.Removed{}, r.RemoveErr
	}
	r.RemovedGUIDs = append(r.RemovedGUIDs, guid)
	var removed reedengine.Removed
	kept := r.Strands[:0:0]
	for _, s := range r.Strands {
		if s.GUID == guid {
			removed.Strands = append(removed.Strands, struct{ GUID, Name string }{s.GUID, s.Name})
			continue
		}
		kept = append(kept, s)
	}
	r.Strands = kept
	return removed, nil
}

// EndStrandProcess marks the strand held, not live and unbound.
// An unknown GUID wraps reedengine.ErrUnknownStrand.
func (r *Reed) EndStrandProcess(guid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i, err := r.strandIndexLocked(guid)
	if err != nil {
		return err
	}
	r.Strands[i].Held = true
	r.Strands[i].Live = false
	r.Strands[i].Present = false
	r.Strands[i].PaneID = ""
	return nil
}

// ReleaseStrandHold clears the strand's held mark.
// An unknown GUID wraps reedengine.ErrUnknownStrand.
func (r *Reed) ReleaseStrandHold(guid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i, err := r.strandIndexLocked(guid)
	if err != nil {
		return err
	}
	r.Strands[i].Held = false
	return nil
}

// RelaunchStrand brings the held strand back live under the same GUID.
// An unknown GUID wraps reedengine.ErrUnknownStrand.
func (r *Reed) RelaunchStrand(guid string, _ reedengine.RelaunchSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i, err := r.strandIndexLocked(guid)
	if err != nil {
		return err
	}
	if !r.Strands[i].Held {
		return fmt.Errorf("strand %q is not held, so it is not relaunched", guid)
	}
	r.next++
	r.Strands[i].Held = false
	r.Strands[i].Live = true
	r.Strands[i].Present = true
	r.Strands[i].PaneID = fmt.Sprintf("%%%d", r.next)
	return nil
}

// strandIndexLocked returns the table index of guid, or an error wrapping reedengine.ErrUnknownStrand.
// The caller holds r.mu.
func (r *Reed) strandIndexLocked(guid string) (int, error) {
	for i, s := range r.Strands {
		if s.GUID == guid {
			return i, nil
		}
	}
	return 0, fmt.Errorf("%w %q", reedengine.ErrUnknownStrand, guid)
}

// Status answers StatusFn, else StatusErr, else the strand table.
func (r *Reed) Status() (reedengine.StatusResult, error) {
	if r.StatusFn != nil {
		return r.StatusFn()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.StatusErr != nil {
		return reedengine.StatusResult{}, r.StatusErr
	}
	return reedengine.StatusResult{Strands: append([]reedengine.StrandStatus(nil), r.Strands...)}, nil
}

// SendText answers nil.
func (r *Reed) SendText(guid, text string, submit bool) error {
	return nil
}

// SendKey records the call and answers SendKeyFn, else nil.
func (r *Reed) SendKey(guid, key string) error {
	r.mu.Lock()
	r.SendKeyCalls = append(r.SendKeyCalls, SendKeyCall{GUID: guid, Key: key})
	r.mu.Unlock()
	if r.SendKeyFn != nil {
		return r.SendKeyFn(guid, key)
	}
	return nil
}

// PasteSubmit records the call and answers PasteSubmitFn, else nil.
func (r *Reed) PasteSubmit(guid, text string, submit bool) error {
	r.mu.Lock()
	r.PasteSubmitCalls = append(r.PasteSubmitCalls, PasteSubmitCall{GUID: guid, Text: text, Submit: submit})
	r.mu.Unlock()
	if r.PasteSubmitFn != nil {
		return r.PasteSubmitFn(guid, text, submit)
	}
	return nil
}

// OperatorActive answers not active with Quiet, defaulting to 5 s.
func (r *Reed) OperatorActive(guid string) (bool, time.Duration, error) {
	if r.Quiet == 0 {
		return false, 5 * time.Second, nil
	}
	return false, r.Quiet, nil
}

// StrandLossCause answers one fixed phrase.
func (r *Reed) StrandLossCause(guid string) string {
	return "the strand is not in the fake's table"
}

// SetWaitMark answers nil.
func (r *Reed) SetWaitMark(guid, label string, start time.Time) error {
	return nil
}

// CapturePane answers CapturePaneFn, else an empty capture.
func (r *Reed) CapturePane(guid string) (string, error) {
	if r.CapturePaneFn != nil {
		return r.CapturePaneFn(guid)
	}
	return "", nil
}

// PaneSize answers 220 by 50 cells.
func (r *Reed) PaneSize(guid string) (width, height int, err error) {
	return 220, 50, nil
}

// CapturePaneStyled answers CapturePaneStyledFn, else an empty capture.
func (r *Reed) CapturePaneStyled(guid string) (string, error) {
	if r.CapturePaneStyledFn != nil {
		return r.CapturePaneStyledFn(guid)
	}
	return "", nil
}
