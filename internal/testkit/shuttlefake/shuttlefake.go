// Package shuttlefake fakes the two seams a shuttle consumer is built over:
// shuttleengine.Engine and shuttleengine.ReedOps.
//
// Engine is inert until a field or func override scripts it, and records what Prepare was handed.
// Reed keeps a mutex-guarded strand table, so a test sees the liveness a real reed would report.
// Neither fake asserts anything or takes a testing.TB; a test reads the recorded fields and asserts itself.
// Agents is the kit's one helper that takes a testing.TB.
// SignalEngine is the kit's opt-in signal-reading engine.
// UsageLimitEngine and UsageLimitSignalEngine are its opt-in engines that read a usage limit.
// Engine implements no session-signal reading, so a consumer keeps the readings of an engine without one.
// Nor does it resume a session; ResumeEngine is the kit's opt-in engine that does.
// The kit also holds a golden of a Claude reading in neutral types, TokencountRunReads.
//
// internal/shuttleengine's own tests keep their richer in-package fake, because the import cycle forbids this kit there.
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
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Engine is a shuttleengine.Engine whose every answer is inert unless scripted.
// Startup answers StartupReady by default, and a consumer that needs another state sets StartupFn.
// A smoke engine that launches a real shell embeds Engine and overrides Prepare only.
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
	// Audit and AuditErr are what AuditForks and AuditForksIncremental answer when their func is nil.
	Audit    shuttleengine.ForkAudit
	AuditErr error

	PrepareFn               func(runDir string, spec shuttleengine.Spec, cfg shuttleengine.Config) (shuttleengine.Launch, error)
	ParseEventsFn           func(data []byte) ([]shuttleengine.Event, error)
	StartupFn               func(capture string) shuttleengine.StartupState
	InterruptSequenceFn     func() []shuttleengine.PaneInput
	TrustDismissSequenceFn  func(capture string) []shuttleengine.PaneInput
	ComposeSendFn           func(text string) []shuttleengine.PaneInput
	ColorSequenceFn         func(color segmentcolor.Color) []shuttleengine.PaneInput
	SkillLoadMessageFn      func(skills []string) string
	ClassifySkillLoadFn     func(turnEnd shuttleengine.Event, skills []string) shuttleengine.SkillLoadReport
	AuditForksFn            func(sessionID, workdir string) (shuttleengine.ForkAudit, error)
	AuditForksIncrementalFn func(sessionID, workdir string, seenTranscripts map[string]bool) (shuttleengine.ForkAudit, error)
	RunningTurnFn           func(capture string) bool
	RewindPickerFn          func(capture string) bool
	InterruptSettleFn       func() time.Duration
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
// so a consumer's start of a recorded session goes through.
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
// It is the golden of the Claude reader over its tokencount-run transcripts,
// and the reads a tokencount test feeds through a fake reader.
// It panics when the embedded file does not decode, since the file is the kit's own.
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

// RunningTurn answers RunningTurnFn, else false.
func (e *Engine) RunningTurn(capture string) bool {
	if e.RunningTurnFn != nil {
		return e.RunningTurnFn(capture)
	}
	return false
}

// RewindPicker answers RewindPickerFn, else false.
func (e *Engine) RewindPicker(capture string) bool {
	if e.RewindPickerFn != nil {
		return e.RewindPickerFn(capture)
	}
	return false
}

// InterruptSettle answers InterruptSettleFn, else 0.
func (e *Engine) InterruptSettle() time.Duration {
	if e.InterruptSettleFn != nil {
		return e.InterruptSettleFn()
	}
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

// InterruptSequence answers InterruptSequenceFn, else no inputs.
func (e *Engine) InterruptSequence() []shuttleengine.PaneInput {
	if e.InterruptSequenceFn != nil {
		return e.InterruptSequenceFn()
	}
	return nil
}

// TrustDismissSequence answers TrustDismissSequenceFn, else no inputs.
func (e *Engine) TrustDismissSequence(capture string) []shuttleengine.PaneInput {
	if e.TrustDismissSequenceFn != nil {
		return e.TrustDismissSequenceFn(capture)
	}
	return nil
}

// ComposeSend answers ComposeSendFn, else no inputs.
func (e *Engine) ComposeSend(text string) []shuttleengine.PaneInput {
	if e.ComposeSendFn != nil {
		return e.ComposeSendFn(text)
	}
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

// ColorSequence answers ColorSequenceFn, else no inputs.
func (e *Engine) ColorSequence(color segmentcolor.Color) []shuttleengine.PaneInput {
	if e.ColorSequenceFn != nil {
		return e.ColorSequenceFn(color)
	}
	return nil
}

// PromptCacheLifetime answers zero and no error, so no test-built gate keeps a session warm.
func (e *Engine) PromptCacheLifetime(spec shuttleengine.Spec, cfg shuttleengine.Config) (time.Duration, error) {
	return 0, nil
}

// KeepWarmCaps answers zero caps and no error, so no session is kept warm.
func (e *Engine) KeepWarmCaps(role string) (time.Duration, time.Duration, error) {
	return 0, 0, nil
}

// AuditForks answers AuditForksFn, else AuditErr, else Audit.
func (e *Engine) AuditForks(sessionID, workdir string) (shuttleengine.ForkAudit, error) {
	if e.AuditForksFn != nil {
		return e.AuditForksFn(sessionID, workdir)
	}
	return e.Audit, e.AuditErr
}

// AuditForksIncremental answers AuditForksIncrementalFn, else AuditErr, else Audit.
func (e *Engine) AuditForksIncremental(sessionID, workdir string, seenTranscripts map[string]bool) (shuttleengine.ForkAudit, error) {
	if e.AuditForksIncrementalFn != nil {
		return e.AuditForksIncrementalFn(sessionID, workdir, seenTranscripts)
	}
	return e.Audit, e.AuditErr
}

// Reed is a shuttleengine.ReedOps over a strand table.
// AddStrand mints a GUID and marks the strand live, RemoveStrand retires it, and Status reports what is left.
// Every method is guarded by one mutex, so concurrent AddStrand and Status calls are safe.
// Fields are read after the run under test has returned.
type Reed struct {
	mu   sync.Mutex
	next int

	// Strands is the table Status reports, in add order.
	// A test seeds it directly to script a strand it did not add.
	Strands []reedengine.StrandStatus
	// RemovedGUIDs records every GUID RemoveStrand retired, in call order.
	RemovedGUIDs []string
	// AddedSpecs records every AddSpec AddStrand was handed, in call order.
	AddedSpecs []reedengine.AddSpec

	// StatusErr makes Status fail; StatusFn replaces it entirely.
	StatusErr error
	// RemoveErr makes RemoveStrand fail without retiring the strand.
	RemoveErr error
	// AddErr makes AddStrand fail without minting a strand.
	AddErr error
	// Shortname, when set, names a minted strand <Shortname>:<role> as a hub's reed does, in place of the bare role.
	Shortname string

	// EndedGUIDs, ReleasedGUIDs and RelaunchedStrands record the calls that found their strand, in call order.
	// They cover EndStrandProcess, ReleaseStrandHold and RelaunchStrand respectively.
	EndedGUIDs        []string
	ReleasedGUIDs     []string
	RelaunchedStrands []RelaunchCall
	// EndErr, ReleaseErr and RelaunchErr make the matching hold op fail without changing the strand.
	EndErr      error
	ReleaseErr  error
	RelaunchErr error

	SendTextCalls []SendTextCall
	SendKeyCalls  []SendKeyCall
	CaptureCalls  []string
	// WaitMarkCalls records every SetWaitMark call, in call order.
	WaitMarkCalls []WaitMarkCall
	// WaitMarkErr makes SetWaitMark fail after recording the call.
	WaitMarkErr error

	// PasteSubmitCalls records every PasteSubmit call, in call order.
	PasteSubmitCalls []PasteSubmitCall
	// ActivityCalls records the GUID of every OperatorActive call, in call order.
	ActivityCalls []string
	// Quiet is the quiet window OperatorActive answers when OperatorActiveFn is nil; zero answers 5 s.
	Quiet time.Duration

	AddStrandFn    func(spec reedengine.AddSpec) (reedengine.Strand, error)
	RemoveStrandFn func(guid string, recursive bool) (reedengine.Removed, error)
	StatusFn       func() (reedengine.StatusResult, error)
	SendTextFn     func(guid, text string, submit bool) error
	SendKeyFn      func(guid, key string) error
	CapturePaneFn  func(guid string) (string, error)
	// CapturePaneStyledFn answers CapturePaneStyled; nil answers an empty capture.
	CapturePaneStyledFn func(guid string) (string, error)
	PasteSubmitFn       func(guid, text string, submit bool) error
	OperatorActiveFn    func(guid string) (bool, time.Duration, error)
}

// RelaunchCall is one recorded RelaunchStrand call.
type RelaunchCall struct {
	GUID string
	Spec reedengine.RelaunchSpec
}

// PasteSubmitCall is one recorded PasteSubmit call.
type PasteSubmitCall struct {
	GUID   string
	Text   string
	Submit bool
}

// SendTextCall is one recorded SendText call.
type SendTextCall struct {
	GUID   string
	Text   string
	Submit bool
}

// WaitMarkCall is one recorded SetWaitMark call;
// an empty Label is a clear.
type WaitMarkCall struct {
	GUID  string
	Label string
}

// SendKeyCall is one recorded SendKey call.
type SendKeyCall struct {
	GUID string
	Key  string
}

var _ shuttleengine.ReedOps = (*Reed)(nil)

// AddStrand answers AddStrandFn, else AddErr, else mints a live strand named after the spec.
func (r *Reed) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	r.mu.Lock()
	r.AddedSpecs = append(r.AddedSpecs, spec)
	r.mu.Unlock()
	if r.AddStrandFn != nil {
		return r.AddStrandFn(spec)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.AddErr != nil {
		return reedengine.Strand{}, r.AddErr
	}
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

// RemoveStrand answers RemoveStrandFn, else RemoveErr, else retires the strand and records its GUID.
// An unknown GUID is recorded and answers an empty Removed, since no strand matches it.
func (r *Reed) RemoveStrand(guid string, recursive bool) (reedengine.Removed, error) {
	if r.RemoveStrandFn != nil {
		return r.RemoveStrandFn(guid, recursive)
	}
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

// EndStrandProcess answers EndErr, else marks the strand held, not live and unbound, and records its GUID.
// An unknown GUID wraps reedengine.ErrUnknownStrand.
func (r *Reed) EndStrandProcess(guid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.EndErr != nil {
		return r.EndErr
	}
	i, err := r.strandIndexLocked(guid)
	if err != nil {
		return err
	}
	r.Strands[i].Held = true
	r.Strands[i].Live = false
	r.Strands[i].Present = false
	r.Strands[i].PaneID = ""
	r.EndedGUIDs = append(r.EndedGUIDs, guid)
	return nil
}

// ReleaseStrandHold answers ReleaseErr, else clears the strand's held mark and records its GUID.
// An unknown GUID wraps reedengine.ErrUnknownStrand.
func (r *Reed) ReleaseStrandHold(guid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ReleaseErr != nil {
		return r.ReleaseErr
	}
	i, err := r.strandIndexLocked(guid)
	if err != nil {
		return err
	}
	r.Strands[i].Held = false
	r.ReleasedGUIDs = append(r.ReleasedGUIDs, guid)
	return nil
}

// RelaunchStrand answers RelaunchErr, else brings the held strand back live under the same GUID and records the call.
// An unknown GUID wraps reedengine.ErrUnknownStrand, and a strand that is not held is refused.
func (r *Reed) RelaunchStrand(guid string, spec reedengine.RelaunchSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.RelaunchErr != nil {
		return r.RelaunchErr
	}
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
	r.RelaunchedStrands = append(r.RelaunchedStrands, RelaunchCall{GUID: guid, Spec: spec})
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

// SendText records the call and answers SendTextFn, else nil.
func (r *Reed) SendText(guid, text string, submit bool) error {
	r.mu.Lock()
	r.SendTextCalls = append(r.SendTextCalls, SendTextCall{GUID: guid, Text: text, Submit: submit})
	r.mu.Unlock()
	if r.SendTextFn != nil {
		return r.SendTextFn(guid, text, submit)
	}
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

// OperatorActive records the GUID and answers OperatorActiveFn, else not active with Quiet, defaulting to 5 s.
func (r *Reed) OperatorActive(guid string) (bool, time.Duration, error) {
	r.mu.Lock()
	r.ActivityCalls = append(r.ActivityCalls, guid)
	quiet := r.Quiet
	r.mu.Unlock()
	if r.OperatorActiveFn != nil {
		return r.OperatorActiveFn(guid)
	}
	if quiet == 0 {
		quiet = 5 * time.Second
	}
	return false, quiet, nil
}

// SetWaitMark records the call and answers WaitMarkErr.
func (r *Reed) SetWaitMark(guid, label string, start time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.WaitMarkCalls = append(r.WaitMarkCalls, WaitMarkCall{GUID: guid, Label: label})
	return r.WaitMarkErr
}

// CapturePane records the call and answers CapturePaneFn, else an empty capture.
func (r *Reed) CapturePane(guid string) (string, error) {
	r.mu.Lock()
	r.CaptureCalls = append(r.CaptureCalls, guid)
	r.mu.Unlock()
	if r.CapturePaneFn != nil {
		return r.CapturePaneFn(guid)
	}
	return "", nil
}

// CapturePaneStyled records the call and answers CapturePaneStyledFn, else an empty capture.
func (r *Reed) CapturePaneStyled(guid string) (string, error) {
	r.mu.Lock()
	r.CaptureCalls = append(r.CaptureCalls, guid)
	r.mu.Unlock()
	if r.CapturePaneStyledFn != nil {
		return r.CapturePaneStyledFn(guid)
	}
	return "", nil
}
