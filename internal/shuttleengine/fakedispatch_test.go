// fakedispatch_test.go implements a test engine that records which of its methods were called,
// so a test can tell which engine of a set a call reached.

package shuttleengine

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// dispatchEngine is a fakeEngine that records every seam method consulted, per instance.
// It answers with values that differ by instance name: its own interrupt key, settle and session commands.
// It records the session methods and carries every optional capability a dispatch row consults.
type dispatchEngine struct {
	*fakeEngine

	name   string
	callMu sync.Mutex
	calls  []string
}

// newDispatchEngine returns a dispatchEngine called name.
// It has settle as its interrupt settle and "cmd-<name>" as its launch command.
func newDispatchEngine(name string, settle time.Duration) *dispatchEngine {
	return &dispatchEngine{fakeEngine: &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd-" + name}, Settle: settle}, name: name}
}

// record adds method to the consulted methods.
func (e *dispatchEngine) record(method string) {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	e.calls = append(e.calls, method)
}

// consulted returns a copy of the consulted methods, in call order.
func (e *dispatchEngine) consulted() []string {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	return slices.Clone(e.calls)
}

// forget clears the consulted methods.
func (e *dispatchEngine) forget() {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	e.calls = nil
}

func (e *dispatchEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	e.record("Prepare")
	return e.fakeEngine.Prepare(runDir, spec, cfg)
}

func (e *dispatchEngine) ParseEvents(data []byte) ([]Event, error) {
	e.record("ParseEvents")
	return e.fakeEngine.ParseEvents(data)
}

func (e *dispatchEngine) Startup(capture string) StartupState {
	e.record("Startup")
	return e.fakeEngine.Startup(capture)
}

func (e *dispatchEngine) InterruptSequence() []PaneInput {
	e.record("InterruptSequence")
	return []PaneInput{{Key: "Interrupt-" + e.name}}
}

func (e *dispatchEngine) RunningTurn(capture string) bool {
	e.record("RunningTurn")
	return e.fakeEngine.RunningTurn(capture)
}

func (e *dispatchEngine) InterruptSettle() time.Duration {
	e.record("InterruptSettle")
	return e.fakeEngine.InterruptSettle()
}

func (e *dispatchEngine) ContextTokens(Event) ContextReading {
	e.record("ContextTokens")
	return ContextReading{Tokens: len(e.name), Known: true}
}

func (e *dispatchEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	e.record("CompactedSince")
	return CompactionBoundary{}, false
}

func (e *dispatchEngine) IdleSession(string) bool {
	e.record("IdleSession")
	return true
}

func (e *dispatchEngine) PaneTooShort(string) bool {
	e.record("PaneTooShort")
	return false
}

func (e *dispatchEngine) ClearSessionSequence() []PaneInput {
	e.record("ClearSessionSequence")
	return []PaneInput{{Text: "/clear-" + e.name, Submit: true}}
}

func (e *dispatchEngine) CompactSessionSequence(focus string) []PaneInput {
	e.record("CompactSessionSequence")
	return []PaneInput{{Text: "/compact-" + e.name + " " + focus, Submit: true}}
}

func (e *dispatchEngine) ReloadPluginsSequence() []PaneInput {
	e.record("ReloadPluginsSequence")
	return []PaneInput{{Text: "/reload-" + e.name, Submit: true}}
}

func (e *dispatchEngine) RemoteControlSequence(name string) []PaneInput {
	e.record("RemoteControlSequence")
	return []PaneInput{{Text: "/remote-control-" + e.name + " " + name, Submit: true}}
}

func (e *dispatchEngine) SkillLoadMessage(skills []string) string {
	e.record("SkillLoadMessage")
	return "LOAD-" + e.name + ":" + strings.Join(skills, ",")
}

func (e *dispatchEngine) ClassifySkillLoad(Event, []string) SkillLoadReport {
	e.record("ClassifySkillLoad")
	return SkillLoadReport{Verified: true}
}

func (e *dispatchEngine) DefaultSkillLoadTimeout() time.Duration {
	e.record("DefaultSkillLoadTimeout")
	return time.Second
}

func (e *dispatchEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	e.record("ParseSessionSignals")
	return nil, len(data)
}

func (e *dispatchEngine) OpenLaunch(string, OpenSpec, Config) (Launch, error) {
	e.record("OpenLaunch")
	return Launch{Cmd: "open-" + e.name, ResumeCmd: "resume-" + e.name, SessionID: "session-" + e.name}, nil
}

var (
	_ RemoteController    = (*dispatchEngine)(nil)
	_ SkillLoader         = (*dispatchEngine)(nil)
	_ SessionSignalParser = (*dispatchEngine)(nil)
	_ SessionOpener       = (*dispatchEngine)(nil)
	_ InterruptGuard      = (*dispatchEngine)(nil)
)
