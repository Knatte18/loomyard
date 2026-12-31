// fixture_test.go holds the fakes the package's tests share.
// A real shuttle runner over the shuttlefake reed and engine sits behind a recording starter and stopper.
// The fixture also has an in-memory record store and a scripted clock.
// The usage-limit fixture reads its fixer's events, signals and transcript through the real Claude engine.
// What it reads is the recording of a session whose turn the usage limit ended.

package gatefixer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
)

// fakeClock is a clock whose time starts fixed and advances only when Sleep is called or a test sets now.
type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time        { return c.now }
func (c *fakeClock) Sleep(d time.Duration) { c.now = c.now.Add(d) }

// recordingStarter starts through inner and records every spec it was handed;
// a non-nil err makes Start fail before inner runs.
// It also passes a hold at a usage limit and a read of a run's waits to inner,
// so it has the production starter's capabilities.
type recordingStarter struct {
	inner *shuttleengine.Runner
	err   error
	specs []shuttleengine.Spec
}

func (s *recordingStarter) Start(spec shuttleengine.Spec) (*shuttleengine.Run, error) {
	s.specs = append(s.specs, spec)
	if s.err != nil {
		return nil, s.err
	}
	return s.inner.Start(spec)
}

func (s *recordingStarter) HoldAtUsageLimit(guid string, turnEnd shuttleengine.Event) (bool, error) {
	return s.inner.HoldAtUsageLimit(guid, turnEnd)
}

func (s *recordingStarter) WaitedWithin(run shuttleengine.RunState, from, to time.Time) time.Duration {
	return s.inner.WaitedWithin(run, from, to)
}

// recordingStopper records every guid it was asked to stop and fails with err when set.
// finished holds those it was asked to stop as ended runs.
type recordingStopper struct {
	mu       sync.Mutex
	guids    []string
	finished []string
	err      error
}

func (s *recordingStopper) StopFinishedStrand(guid string) error {
	s.mu.Lock()
	s.finished = append(s.finished, guid)
	s.mu.Unlock()
	return s.StopStrand(guid)
}

func (s *recordingStopper) StopStrand(guid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.guids = append(s.guids, guid)
	return s.err
}

// memoryStore is a Store over a slice; a non-nil liveErr or saveErr makes that call fail.
type memoryStore struct {
	records []*Record
	liveErr error
	saveErr error
}

func (s *memoryStore) Live() (*Record, error) {
	if s.liveErr != nil {
		return nil, s.liveErr
	}
	for i := len(s.records) - 1; i >= 0; i-- {
		if s.records[i].Status == "" {
			return s.records[i], nil
		}
	}
	return nil, nil
}

func (s *memoryStore) Save(rec *Record) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	for i, existing := range s.records {
		if existing.StrandGUID == rec.StrandGUID {
			s.records[i] = rec
			return nil
		}
	}
	s.records = append(s.records, rec)
	return nil
}

func (s *memoryStore) Discard(guid string) error {
	s.records = slices.DeleteFunc(s.records, func(rec *Record) bool { return rec.StrandGUID == guid })
	return nil
}

// fixture wires Deps over fakes, with the store and the spec a spawn takes.
type fixture struct {
	deps    Deps
	reed    *shuttlefake.Reed
	engine  *shuttlefake.Engine
	starter *recordingStarter
	stopper *recordingStopper
	clock   *fakeClock
	// runnerClock is the shuttle runner's clock in a usage-limit fixture, and nil otherwise.
	runnerClock *fakeClock
	store       *memoryStore
	spec        Spec
	replyPath   string
	// registered holds the guid of every Register call.
	registered []string
}

// newFixture returns a fixture whose starter runs a real shuttle runner over the shuttlefake reed and engine.
// The clock starts at the Unix epoch.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureOver(t, func(base *shuttlefake.Engine) shuttleengine.Engine { return base })
}

// pinnedAccount is the account the usage-limit fixture's worktree is pinned to: account 1, whose login is seeded for the package's tests.
const pinnedAccount = "A"

// recordedLimitAt is when the recorded session hit its usage limit, which states its reset as 18:00 in Oslo that day.
var recordedLimitAt = time.Date(2026, time.December, 2, 13, 13, 11, 0, time.UTC)

// newLimitFixture returns a fixture whose engine reads a session through the real Claude engine:
// its events, session signals, activity and usage limits.
// Its account switch is the real one, and the fixer's worktree is pinned to pinnedAccount,
// so no account is switched and the runner waits the limit out.
// Its launches stay with the fake engine.
// The runner's clock stands at recordedLimitAt, before the recorded reset.
// No hold therefore reaches the reset and sends the turn again.
func newLimitFixture(t *testing.T) *fixture {
	t.Helper()
	claude := claudeengine.NewForWorktree(shuttleengine.Config{}, configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}, shuttleengine.Worktree{
		Name:       "fixer-task",
		Kind:       shuttleengine.WorktreeTask,
		AccountDir: t.TempDir(),
	})
	if err := claude.SetAccount(pinnedAccount); err != nil {
		t.Fatalf("SetAccount(%q) error = %v; want nil", pinnedAccount, err)
	}
	fx := newFixtureOver(t, func(base *shuttlefake.Engine) shuttleengine.Engine {
		base.ParseEventsFn = claude.ParseEvents
		return &claudeReadingEngine{Engine: base, claude: claude}
	})
	fx.runnerClock = &fakeClock{now: recordedLimitAt}
	fx.starter.inner.SetClock(fx.runnerClock)
	return fx
}

// claudeReadingEngine is the shuttlefake engine with parts of the real Claude engine in place of its own:
// the session-signal, activity and usage-limit readings, and the account switch.
type claudeReadingEngine struct {
	*shuttlefake.Engine
	claude *claudeengine.Claude
}

func (e *claudeReadingEngine) ParseSessionSignals(data []byte) ([]shuttleengine.SessionSignal, int) {
	return e.claude.ParseSessionSignals(data)
}

func (e *claudeReadingEngine) TurnEndUsageLimited(turnEnd shuttleengine.Event) bool {
	return e.claude.TurnEndUsageLimited(turnEnd)
}

func (e *claudeReadingEngine) TurnEndActivity(turnEnd shuttleengine.Event) shuttleengine.TurnEndActivity {
	return e.claude.TurnEndActivity(turnEnd)
}

func (e *claudeReadingEngine) SwitchAccount(runDir string, turnEnd shuttleengine.Event) (bool, error) {
	return e.claude.SwitchAccount(runDir, turnEnd)
}

// usageLimitCaseDir is the Claude engine's corpus case of a turn the usage limit ended.
// Its events hold one Stop, one UserPromptSubmit and the StopFailure of the limited turn end.
// Each of them names the case's transcript.
var usageLimitCaseDir = filepath.Join("..", "shuttleengine", "claudeengine", "testdata", "corpus", "usage-limit-turn-end")

// Hook event names of the recording's events lines.
const (
	hookEventStop             = "Stop"
	hookEventUserPromptSubmit = "UserPromptSubmit"
	hookEventStopFailure      = "StopFailure"
)

// apiErrorEntryMarker opens the usage-limit entry's API-error marker in the recorded transcript.
const apiErrorEntryMarker = `"isApiErrorMessage":true`

// usageLimitRecording holds the events lines of the recorded session, each naming its transcript by absolute path.
type usageLimitRecording struct {
	// turnEnd is the Stop of a turn no usage limit ended; it names the transcript cut before the usage-limit entry.
	turnEnd string
	// turnStart is the UserPromptSubmit of a turn.
	turnStart string
	// limited is the StopFailure of the turn the usage limit ended; it names the whole transcript.
	limited string
	// limitedStop is the Stop naming the whole transcript, so it reads as limited.
	limitedStop string
}

// loadUsageLimitRecording reads the recorded session of usageLimitCaseDir.
// It writes the transcript cut before its usage-limit entry under a temporary directory, for the turnEnd line to name.
func loadUsageLimitRecording(t *testing.T) usageLimitRecording {
	t.Helper()
	transcript, err := filepath.Abs(filepath.Join(usageLimitCaseDir, "transcript.jsonl"))
	if err != nil {
		t.Fatalf("resolve the recorded transcript: %v", err)
	}
	data, err := os.ReadFile(transcript)
	if err != nil {
		t.Fatalf("read the recorded transcript: %v", err)
	}
	marker := strings.Index(string(data), apiErrorEntryMarker)
	if marker < 0 {
		t.Fatalf("%s holds no API-error entry", transcript)
	}
	cut := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(cut, data[:strings.LastIndexByte(string(data[:marker]), '\n')+1], 0o644); err != nil {
		t.Fatalf("write the cut transcript: %v", err)
	}

	events, err := os.ReadFile(filepath.Join(usageLimitCaseDir, "events.jsonl"))
	if err != nil {
		t.Fatalf("read the recorded events: %v", err)
	}
	lineNaming := func(fields map[string]any, transcriptPath string) string {
		fields["transcript_path"] = transcriptPath
		rewritten, err := json.Marshal(fields)
		if err != nil {
			t.Fatalf("rewrite transcript_path: %v", err)
		}
		return string(rewritten)
	}
	lines := map[string]string{}
	limitedStop := ""
	for _, line := range strings.Split(string(events), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("parse a recorded events line: %v", err)
		}
		hook, _ := fields["hook_event_name"].(string)
		lines[hook] = lineNaming(fields, transcript)
		if hook == hookEventStop {
			limitedStop = lines[hook]
			lines[hook] = lineNaming(fields, cut)
		}
	}
	recording := usageLimitRecording{
		turnEnd:     lines[hookEventStop],
		turnStart:   lines[hookEventUserPromptSubmit],
		limited:     lines[hookEventStopFailure],
		limitedStop: limitedStop,
	}
	if recording.turnEnd == "" || recording.turnStart == "" || recording.limited == "" {
		t.Fatalf("the recorded events hold %v; want one %s, %s and %s line each", lines, hookEventStop, hookEventUserPromptSubmit, hookEventStopFailure)
	}
	return recording
}

// newFixtureOver returns a fixture over the engine wrap makes of the fixture's base engine, which fx.engine keeps.
func newFixtureOver(t *testing.T, wrap func(base *shuttlefake.Engine) shuttleengine.Engine) *fixture {
	t.Helper()
	anchor := t.TempDir()
	reed := &shuttlefake.Reed{}
	engine := &shuttlefake.Engine{}
	engines := shuttlefake.EngineSet(wrap(engine))
	shuttleCfg := shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)}
	runner := shuttleengine.NewRunner(reed, engines, anchor, anchor, shuttleCfg)

	fx := &fixture{
		reed:      reed,
		engine:    engine,
		starter:   &recordingStarter{inner: runner},
		stopper:   &recordingStopper{},
		clock:     &fakeClock{now: time.Unix(0, 0)},
		store:     &memoryStore{},
		replyPath: filepath.Join(t.TempDir(), "reply.md"),
	}
	fx.deps = Deps{
		Starter:    fx.starter,
		Stopper:    fx.stopper,
		Reed:       reed,
		Engines:    engines,
		ShuttleCfg: shuttleCfg,
		AnchorRoot: anchor,
		Clock:      fx.clock,
		Register: func(guid string) error {
			fx.registered = append(fx.registered, guid)
			return nil
		},
	}
	fx.spec = Spec{
		Prompt:       []byte("fix the failures"),
		PromptEngine: shuttlefake.EngineName,
		ReportPath:   "/lym/report.md",
		ReplyPath:    fx.replyPath,
		Role:         RoleGateFixer,
		ModelChoice:  shuttleengine.ModelChoice{Model: "fixer-model"},
		Skills:       []string{"scribe:prose"},
		Segment:      segmentcolor.Weaver,
		Timeout:      30 * time.Minute,
	}
	return fx
}

// spawn spawns the fixture's fixer and returns its record.
func (fx *fixture) spawn(t *testing.T) *Record {
	t.Helper()
	rec, spawned, err := SpawnOrAttach(fx.deps, fx.store, fx.spec)
	if err != nil || !spawned {
		t.Fatalf("SpawnOrAttach() = _, %v, %v; want a spawn", spawned, err)
	}
	return rec
}
