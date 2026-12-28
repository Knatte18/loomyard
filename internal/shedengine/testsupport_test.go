// testsupport_test.go is the package's one rig for its tier0 tests.
// It holds the producer fakes, status-file seeds and readers, Shed, chain and history builders and step drivers.
// It declares no Test function of its own.

package shedengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// funcProducer is a fake ShedProducer whose behaviour is the closure a test supplies.
type funcProducer struct {
	fn func(ctx context.Context) (Outcome, OutputPointer, error)
	// calls counts every invocation of Call.
	calls int
}

// Call implements ShedProducer with the test's closure and counts every call.
func (p *funcProducer) Call(ctx context.Context) (Outcome, OutputPointer, error) {
	p.calls++
	return p.fn(ctx)
}

// fixedOutcomeProducer returns a producer that always reports outcome, a nil error and an OutputPointer naming outputPath.
func fixedOutcomeProducer(outcome Outcome, outputPath string) *funcProducer {
	return &funcProducer{
		fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
			return outcome, OutputPointer{Path: outputPath}, nil
		},
	}
}

// newTestShed returns a Shed with no Producers set, and its three paths, all under a fresh t.TempDir().
// statusPath is in a durable subdirectory, which exists, since Shed never creates it.
// lockPath and statusLockPath are in a separate ephemeral subdirectory, with distinct file names.
// That subdirectory is left uncreated, so that a test exercises Run's own MkdirAll.
func newTestShed(t testing.TB) (shed *Shed, statusPath, lockPath, statusLockPath string) {
	t.Helper()

	root := t.TempDir()
	durableDir := filepath.Join(root, "durable")
	if err := os.MkdirAll(durableDir, 0o755); err != nil {
		t.Fatalf("newTestShed: create durable dir: %v", err)
	}
	statusPath = filepath.Join(durableDir, "status.json")

	ephemeralDir := filepath.Join(root, "ephemeral")
	lockPath = filepath.Join(ephemeralDir, "run.lock")
	statusLockPath = filepath.Join(ephemeralDir, "status.json.lock")

	shed = &Shed{
		StatusPath:     statusPath,
		LockPath:       lockPath,
		StatusLockPath: statusLockPath,
	}
	return shed, statusPath, lockPath, statusLockPath
}

// seedStatus writes want to statusPath/statusLockPath, failing the test on error.
// It creates statusLockPath's parent directory,
// since it stands in for an external seeder, which is expected to ensure its own lock path is usable before writing.
func seedStatus(t testing.TB, statusPath, statusLockPath string, want Status) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
		t.Fatalf("seedStatus: create status lock parent dir: %v", err)
	}
	if err := state.WriteJSON(statusPath, statusLockPath, want); err != nil {
		t.Fatalf("seedStatus: state.WriteJSON(...) = %v", err)
	}
}

// readStatus reads the status file at statusPath/statusLockPath.
func readStatus(t *testing.T, statusPath, statusLockPath string) Status {
	t.Helper()
	got, found, err := state.ReadJSON[Status](statusPath, statusLockPath)
	if err != nil {
		t.Fatalf("readStatus: state.ReadJSON(...) = _, _, %v", err)
	}
	if !found {
		t.Fatalf("readStatus: status file %q not found", statusPath)
	}
	return got
}

// commonSeed builds the common status-file seed:
// a given current_producer, StateRunning, no error, no pause, empty history.
func commonSeed(currentProducer string) Status {
	return Status{
		CurrentProducer: currentProducer,
		State:           StateRunning,
		Error:           "",
		PauseRequested:  false,
		Activity:        composeActivity(currentProducer, nil, StateRunning, "", ""),
		History:         nil,
	}
}

// assertRFC3339UTC fails the test unless at parses as RFC3339 with a zero UTC offset. Tests must
// never assert an exact timestamp literal; this is the structural check they use instead.
func assertRFC3339UTC(t *testing.T, at string) {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		t.Errorf("assertRFC3339UTC(%q): time.Parse = %v", at, err)
		return
	}
	if _, offset := parsed.Zone(); offset != 0 {
		t.Errorf("assertRFC3339UTC(%q): zone offset = %d; want 0", at, offset)
	}
}

// linearChain returns one ProducerDef per name, in order, pairing each with the matching entry in producers.
// Each entry's OnDone names the next entry,
// and the last entry's OnDone is left empty, which is what finishes the run.
func linearChain(t *testing.T, names []string, producers []ShedProducer) []ProducerDef {
	t.Helper()
	if len(names) != len(producers) {
		t.Fatalf("linearChain: len(names) = %d, len(producers) = %d; want equal", len(names), len(producers))
	}
	defs := make([]ProducerDef, len(names))
	for i, name := range names {
		onDone := ""
		if i < len(names)-1 {
			onDone = names[i+1]
		}
		defs[i] = ProducerDef{
			Name:     name,
			Producer: producers[i],
			OnDone:   onDone,
		}
	}
	return defs
}

// noticeProducer returns a producer whose first call reports Awaiting with a reason and a parent notice.
// Every later call reports Done.
func noticeProducer(notice string) *funcProducer {
	calls := 0
	return &funcProducer{
		fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
			calls++
			if calls == 1 {
				return Awaiting, OutputPointer{Reason: "escalated", ParentNotice: notice}, nil
			}
			return Done, OutputPointer{ParentNotice: "ignored off awaiting"}, nil
		},
	}
}

// outcomeSequence returns a producer that reports outcomes in order and repeats the last one.
func outcomeSequence(outcomes ...Outcome) *funcProducer {
	next := 0
	return &funcProducer{
		fn: func(context.Context) (Outcome, OutputPointer, error) {
			outcome := outcomes[min(next, len(outcomes)-1)]
			next++
			return outcome, OutputPointer{Reason: "stopped"}, nil
		},
	}
}

// gatedOutcomeProducer returns a producer that always reports outcome, a nil error
// and an OutputPointer naming outputPath, gateAttempts and gateSpans.
func gatedOutcomeProducer(outcome Outcome, outputPath string, gateAttempts *int, gateSpans []GateSpan) *funcProducer {
	return &funcProducer{
		fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
			return outcome, OutputPointer{Path: outputPath, GateAttempts: gateAttempts, GateSpans: gateSpans}, nil
		},
	}
}

// scriptedRerouteProducer returns a producer that reports the scripted outcomes in order and repeats the last one.
func scriptedRerouteProducer(script []rerouteOutcome) *funcProducer {
	i := 0
	return &funcProducer{fn: func(context.Context) (Outcome, OutputPointer, error) {
		call := script[min(i, len(script)-1)]
		i++
		if call == callDone {
			return Done, OutputPointer{}, nil
		}
		return Stuck, OutputPointer{Reroute: true, Reason: "parent moved\nrebase first\n", GateSpans: rerouteSpans}, nil
	}}
}

// failingProducer returns a producer that always reports an empty Outcome, an empty OutputPointer and an error.
func failingProducer() *funcProducer {
	return &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
		return "", OutputPointer{}, errors.New("push failed")
	}}
}

// recordingCommitStatus returns a CommitStatus closure that appends every call it receives to calls.
func recordingCommitStatus(calls *[]commitStatusCall) func(producer, state string) error {
	return func(producer, state string) error {
		*calls = append(*calls, commitStatusCall{producer: producer, state: state})
		return nil
	}
}

// readRawStatus returns the top-level members of the status file at statusPath as raw JSON.
// A test sees a key the Status type does not declare, with its exact digits.
func readRawStatus(t *testing.T, statusPath string) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("read status file: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal status file: %v", err)
	}
	return raw
}

// externalUpdate applies mutate to the status file, as an external writer mutating it under a running Shed.
// It takes the same statusLockPath the Shed under test was told, as every external writer must.
func externalUpdate(t *testing.T, statusPath, statusLockPath string, mutate func(cur map[string]any)) {
	t.Helper()
	err := state.UpdateJSON(statusPath, statusLockPath, func(cur map[string]any, found bool) (map[string]any, error) {
		if !found {
			return nil, fmt.Errorf("externalUpdate: status file %q not found", statusPath)
		}
		mutate(cur)
		return cur, nil
	})
	if err != nil {
		t.Fatalf("externalUpdate: state.UpdateJSON(...) = %v", err)
	}
}

// seedWith returns a seed status in the given state at the given current producer, with every pause condition set.
func seedWith(s State, currentProducer string) *Status {
	seed := commonSeed(currentProducer)
	seed.State = s
	seed.Error = "stuck on " + currentProducer
	seed.Transient = "network"
	seed.PauseRequested = true
	seed.PauseBefore = "B"
	seed.PauseAfter = "A"
	seed.PauseReason = "pause requested by orch"
	seed.PauseRequestedBy = "orch"
	seed.PauseBeforeBy = "orch"
	seed.PauseAfterBy = "shed"
	return &seed
}

// pendingSeed returns seedWith's status carrying a pending caller label.
func pendingSeed(s State, currentProducer, pendingBy string) *Status {
	seed := seedWith(s, currentProducer)
	seed.PendingBy = pendingBy
	return seed
}

// enteredSeed returns seedWith's status naming enteredRow as the entered row.
func enteredSeed(s State, currentProducer, enteredRow string) *Status {
	seed := seedWith(s, currentProducer)
	seed.EnteredRow = enteredRow
	return seed
}

// statusJSON returns st encoded as JSON, failing the test on error.
func statusJSON(t *testing.T, st Status) string {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("json.Marshal(status) = _, %v", err)
	}
	return string(b)
}

// gotoShed returns a Shed with the rows "A" and "B", and the producers of those two rows, which report Done.
func gotoShed(t *testing.T) (*Shed, *funcProducer, *funcProducer) {
	t.Helper()
	shed, _, _, _ := newTestShed(t)
	a := fixedOutcomeProducer(Done, "")
	b := fixedOutcomeProducer(Done, "")
	shed.Producers = []ProducerDef{{Name: "A", Producer: a}, {Name: "B", Producer: b}}
	return shed, a, b
}

// tailShed returns a Shed with the rows of a recipe's tail, its status file seeded with current, state and history.
func tailShed(t *testing.T, current string, state State, history []HistoryEntry) *Shed {
	t.Helper()
	shed, _, _, _ := newTestShed(t)
	shed.Producers = tailProducers()
	seed := commonSeed(current)
	seed.State = state
	seed.History = history
	seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)
	return shed
}

// haltOnBudget steps a one-bounce shed until its budget halts, and returns the shed with its status paths.
func haltOnBudget(t *testing.T, configure func(*Shed)) (shed *Shed, statusPath, statusLockPath string) {
	t.Helper()
	shed, statusPath, statusLockPath = scriptedStuckShed(t, 1, []bool{false})
	configure(shed)
	if res, err := shed.Step(context.Background()); err != nil || res.State != StateRunning {
		t.Fatalf("first Step = %q, %v; want running bounce", res.State, err)
	}
	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("second Step = _, %v; want nil", err)
	}
	if res.State != StateBlocked {
		t.Fatalf("second Step State = %q; want blocked", res.State)
	}
	return shed, statusPath, statusLockPath
}

// rerouteShed wires row "A" (rerouting to "B" as scripted) and a row "B" that is Done and routes back to "A".
func rerouteShed(t *testing.T, script []rerouteOutcome) (*Shed, *funcProducer) {
	t.Helper()
	shed, statusPath, _, statusLockPath := newTestShed(t)
	a := scriptedRerouteProducer(script)
	shed.Producers = []ProducerDef{
		{Name: "A", Producer: a, OnReroute: "B", OnDone: "B"},
		{Name: "B", Producer: fixedOutcomeProducer(Done, ""), OnDone: "A"},
	}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))
	return shed, a
}

// scriptedStuckShed wires a single self-bouncing row "Wait" with the given budget.
// Its producer returns Stuck on every call, with BudgetExempt taken in order from exempt (the last value repeats).
// It returns the Shed and its status paths.
func scriptedStuckShed(t *testing.T, maxBounces int, exempt []bool) (shed *Shed, statusPath, statusLockPath string) {
	t.Helper()
	shed, statusPath, _, statusLockPath = newTestShed(t)
	i := 0
	shed.Producers = []ProducerDef{{
		Name:       "Wait",
		OnStuck:    "Wait",
		MaxBounces: maxBounces,
		Producer: &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
			e := exempt[min(i, len(exempt)-1)]
			i++
			return Stuck, OutputPointer{BudgetExempt: e}, nil
		}},
	}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("Wait"))
	return shed, statusPath, statusLockPath
}

// validShed returns a fully valid Shed with two rows.
func validShed() *Shed {
	return &Shed{
		Producers: []ProducerDef{
			{Name: "Preflight", Producer: stubProducer{}},
			{Name: "Plan-Write", Producer: stubProducer{}},
		},
		StatusPath:     "/tmp/status.json",
		LockPath:       "/tmp/run.lock",
		StatusLockPath: "/tmp/status.json.lock",
		MaxBounces:     3,
	}
}

// gotoTestProducers returns rows with no Producer set:
// "A1" and "A2" in segment "Seg", "B" in segment "Other", and "Solo" in the empty segment.
func gotoTestProducers() []ProducerDef {
	return []ProducerDef{
		{Name: "A1", Segment: "Seg"},
		{Name: "A2", Segment: "Seg"},
		{Name: "B", Segment: "Other"},
		{Name: "Solo"},
	}
}

// tailProducers returns a list shaped like a recipe's tail: a segment with an offshoot, then the approval rows.
func tailProducers() []ProducerDef {
	return []ProducerDef{
		{Name: "Weaver", Segment: "Code-Review", OnDone: "Code-Bouncer", OnReroute: "Finalize"},
		{Name: "Code-Bouncer", Segment: "Code-Review", OnDone: "Describe", OnStuck: "Code-Burler"},
		{Name: "Code-Burler", Segment: "Code-Review", OnDone: "Code-Bouncer", OnStuck: "Code-Bouncer"},
		{Name: "Describe"},
		{Name: "Publish"},
		{Name: "PR-Gate"},
		{Name: "PR-Rework"},
		{Name: "Finalize"},
	}
}

// blockShapedList returns a list shaped like an expanded block, with these rows:
//   - the block row "Blk", gated by outer, whose Done enters "In1" and whose skip routes to "Exit"
//   - the inlined rows "In1" and "In2" in block "B"
//   - the inner block row "Inner" in block "B", gated by inner, whose skip routes to "Exit"
//   - the awaiting row "Exit"
func blockShapedList(outer, inner *fakeGate) (producers []ProducerDef, in1, in2, exit *funcProducer) {
	in1, in2, exit = fixedOutcomeProducer(Done, ""), fixedOutcomeProducer(Done, ""), outcomeSequence(Awaiting)
	producers = []ProducerDef{
		{Name: "Blk", Producer: fixedOutcomeProducer(Done, ""), OnDone: "In1", SkipTo: "Exit", EntryGate: outer.evaluate},
		{Name: "In1", Producer: in1, OnDone: "Inner", Block: "B"},
		{Name: "Inner", Producer: fixedOutcomeProducer(Done, ""), OnDone: "In2", SkipTo: "Exit", Block: "B", EntryGate: inner.evaluate},
		{Name: "In2", Producer: in2, OnDone: "Exit", Block: "B/Inner"},
		{Name: "Exit", Producer: exit},
	}
	return producers, in1, in2, exit
}

// stuckHistory returns one Stuck history entry per name, in order.
func stuckHistory(names ...string) []HistoryEntry {
	var h []HistoryEntry
	for _, n := range names {
		h = append(h, HistoryEntry{Producer: n, Outcome: Stuck})
	}
	return h
}

// historyOf concatenates entry groups into one history.
func historyOf(groups ...[]HistoryEntry) []HistoryEntry {
	var history []HistoryEntry
	for _, group := range groups {
		history = append(history, group...)
	}
	return history
}

// exemptStuck returns a budget-exempt Stuck history entry with the given producer, output and time.
func exemptStuck(producer, output, at string) HistoryEntry {
	return HistoryEntry{Producer: producer, Outcome: Stuck, Output: output, At: at, BudgetExempt: true}
}

// intPtr returns a pointer to a copy of v.
func intPtr(v int) *int { return &v }

// cloneHistory deep-copies history, including GateAttempts pointees and GateSpans lists.
func cloneHistory(h []HistoryEntry) []HistoryEntry {
	out := make([]HistoryEntry, len(h))
	copy(out, h)
	for i := range out {
		if out[i].GateAttempts != nil {
			out[i].GateAttempts = intPtr(*out[i].GateAttempts)
		}
		if out[i].GateSpans != nil {
			out[i].GateSpans = append([]GateSpan(nil), out[i].GateSpans...)
		}
	}
	return out
}

// stepToStop runs Step until the run yields or stops running, and returns the last step's result.
// It fails the test on an error.
func stepToStop(t *testing.T, shed *Shed) StepResult {
	t.Helper()
	for {
		if res := mustStep(t, shed); res.Outcome == Yield || res.State != StateRunning {
			return res
		}
	}
}

// mustStep runs one Step and fails the test on an error.
func mustStep(t *testing.T, shed *Shed) StepResult {
	t.Helper()
	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step = _, %v; want nil", err)
	}
	return res
}
