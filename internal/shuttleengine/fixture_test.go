package shuttleengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// fixtureLymBinary is the lym binary a fixture's Runner resolves, whose directory stands for lym's install directory.
const fixtureLymBinary = "/opt/lym/bin/lym"

// defaultConfig is the Config most tests that never poll use.
var defaultConfig = Config{StartupTimeoutS: 30, RunTimeoutMin: 5}

// fastConfig has a one-second poll interval and a liveness probe on every poll;
// the fake clock makes a scripted probe sequence cost no real wall-clock time.
// RunTimeoutMin is generous enough that Spec.validate's zero-Timeout default never binds the run deadline;
// so a test's own scripted startup outcome decides before the deadline does.
// A zero result would put run.deadline at start time;
// the startup step's own run-deadline check would hit it after the very first pending probe.
var fastConfig = Config{StartupTimeoutS: 30, RunTimeoutMin: 5, PollIntervalMS: 1000, LivenessEveryNPolls: 1}

// shortStartupConfig has a one-second startup deadline, which a single fake-clock sleep of the poll interval reaches.
var shortStartupConfig = Config{StartupTimeoutS: 1, RunTimeoutMin: 5, PollIntervalMS: 1000, LivenessEveryNPolls: 1}

// sparseProbeConfig has a one-second poll interval and a liveness probe only every hundredth poll.
var sparseProbeConfig = Config{StartupTimeoutS: 30, RunTimeoutMin: 5, PollIntervalMS: 1000, LivenessEveryNPolls: 100}

// gateConfig has a one-second poll interval and a liveness cadence no gate test reaches,
// so a gate's scripted STOP and pane sequence alone decides the outcome.
var gateConfig = Config{StartupTimeoutS: 30, RunTimeoutMin: 5, PollIntervalMS: 1000, LivenessEveryNPolls: 1_000_000}

// fixture is a Runner over a fresh temp worktree.
// The Runner is built through NewRunner, so its paneCwd is Anchor by construction.
// Anchor is also a real subpath of Worktree, so a swapped argument pair fails a test rather than passing.
// Neither holds for a fixture given withDetachedPane.
type fixture struct {
	t        *testing.T
	Runner   *Runner
	Anchor   string
	Worktree string
	// DotLym is where reed's own state file lives, derived the way Attach derives it.
	DotLym string
	// RunRoot is the run-directory root the Runner resolves.
	RunRoot string
	// EventsPath is the events file of the seeded run, empty when none is seeded.
	EventsPath string
}

type fixtureSettings struct {
	cfg            Config
	clk            Clock
	guid           string
	separateRunDir bool
	engines        *EngineSet
	tenter         string
	tenterCheck    tenting.Check
	tenterCheckErr error
	paneDir        string
}

type fixtureOpt func(*fixtureSettings)

// withDetachedPane builds the Runner through NewDetachedRunner:
// its worktree root is disjoint from its anchor, and its pane runs in paneDir.
func withDetachedPane(paneDir string) fixtureOpt {
	return func(s *fixtureSettings) { s.paneDir = paneDir }
}

// withEngines builds the Runner over engines instead of the single engine a fixture is built with.
func withEngines(engines EngineSet) fixtureOpt {
	return func(s *fixtureSettings) { s.engines = &engines }
}

// withConfig sets the Runner's Config, a default one otherwise.
func withConfig(cfg Config) fixtureOpt {
	return func(s *fixtureSettings) { s.cfg = cfg }
}

// withClock sets the Runner's clock seam, a fake clock whose Sleep advances it otherwise;
// a test that needs the wall clock passes realClock{}.
func withClock(clk Clock) fixtureOpt {
	return func(s *fixtureSettings) { s.clk = clk }
}

// withStrand seeds run-1 under the run-dir root with guid as its strand and an events path inside it.
// That lets FindRun resolve guid for Runner.Inject and ReadEvents, which have no Run handle to draw StrandGUID from.
func withStrand(guid string) fixtureOpt {
	return func(s *fixtureSettings) { s.guid = guid }
}

// withTenter makes the Runner find the lym binary that runs tenter at path, where it finds none otherwise.
func withTenter(path string) fixtureOpt {
	return func(s *fixtureSettings) { s.tenter = path }
}

// withTenterCheck makes each check start of tenter answer check and err, where it reports every layer enforced otherwise.
func withTenterCheck(check tenting.Check, err error) fixtureOpt {
	return func(s *fixtureSettings) { s.tenterCheck, s.tenterCheckErr = check, err }
}

// quietTentSockets fills each of seams' nil fields that a check start reaches past its tenter.
// lym's binary is fixtureLymBinary, and the user's tmux socket directories lie under a fresh temp directory.
// The socket check reaches nothing, and this process runs outside every tent.
// The reed server's socket lies in the first tmux socket directory.
// This process's PATH is /usr/bin, a directory no Linux makes a link, so it resolves to itself.
// Every lym binary's git shim directory is /shim/x.
// The kernel enforces tenter's grants, whatever the host's kernel does.
// The user's home, which holds the agent caches, is a fresh temp directory, so no test writes the real one.
func quietTentSockets(t *testing.T, seams tenterSeams) tenterSeams {
	t.Helper()
	if seams.home == nil {
		home := t.TempDir()
		seams.home = func() (string, error) { return home, nil }
	}
	if seams.kernel == nil {
		seams.kernel = func() bool { return true }
	}
	if seams.path == nil {
		seams.path = func() string { return "/usr/bin" }
	}
	if seams.gitShimDir == nil {
		seams.gitShimDir = func(string) (string, error) { return "/shim/x", nil }
	}
	if seams.lymBinary == nil {
		seams.lymBinary = func() string { return fixtureLymBinary }
	}
	if seams.tmuxSockets == nil {
		base := t.TempDir()
		dirs := []string{filepath.Join(base, "tmux-a"), filepath.Join(base, "tmux-b")}
		seams.tmuxSockets = func(socketKey string) ([]string, string) {
			if socketKey == "" {
				return dirs, ""
			}
			return dirs, filepath.Join(dirs[0], socketKey)
		}
	}
	if seams.reach == nil {
		seams.reach = func(tenting.Confinement, string, tenting.SocketProbe) ([]string, error) { return nil, nil }
	}
	if seams.inside == nil {
		seams.inside = func() bool { return false }
	}
	return seams
}

// withSeparateRunDir points the run-dir root at its own temp directory through Config.RunDir,
// so a test can seed run.json files without reasoning about the anchor-relative default layout.
func withSeparateRunDir() fixtureOpt {
	return func(s *fixtureSettings) { s.separateRunDir = true }
}

func newFixture(t *testing.T, reed ReedOps, engine Engine, opts ...fixtureOpt) *fixture {
	t.Helper()
	s := fixtureSettings{cfg: defaultConfig, clk: newFakeClock(time.Now())}
	for _, opt := range opts {
		opt(&s)
	}
	fx := &fixture{t: t, Worktree: t.TempDir()}
	fx.Anchor = filepath.Join(fx.Worktree, "sub", "dir")
	if err := os.MkdirAll(fx.Anchor, 0o755); err != nil {
		t.Fatalf("mkdir anchor path: %v", err)
	}
	if s.separateRunDir {
		s.cfg.RunDir = t.TempDir()
	}
	engines := singleEngineSet(engine)
	if s.engines != nil {
		engines = *s.engines
	}
	if s.paneDir == "" {
		fx.Runner = NewRunner(reed, engines, fx.Anchor, fx.Worktree, s.cfg)
	} else {
		fx.Worktree = t.TempDir()
		fx.Runner = NewDetachedRunner(reed, engines, fx.Anchor, fx.Worktree, s.paneDir, s.cfg)
	}
	fx.Runner.SetClock(s.clk)
	fx.Runner.tenter = quietTentSockets(t, tenterSeams{
		find: func() string { return s.tenter },
		check: func(tenting.Confinement, string, []string, []string) (tenting.Check, error) {
			return s.tenterCheck, s.tenterCheckErr
		},
	})
	fx.DotLym = filepath.Join(fx.Anchor, lymdirs.DotLymDirName)
	fx.RunRoot = runDirRoot(s.cfg, fx.Anchor)
	if s.guid != "" {
		runDir := filepath.Join(fx.RunRoot, "run-1")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatalf("mkdir run dir: %v", err)
		}
		fx.EventsPath = filepath.Join(runDir, "events.jsonl")
		if err := saveRunState(runDir, RunState{RunID: "run-1", StrandGUID: s.guid, EventsPath: fx.EventsPath}); err != nil {
			t.Fatalf("saveRunState: %v", err)
		}
	}
	return fx
}

type runSettings struct {
	runDir   string
	state    RunState
	clk      Clock
	deadline time.Time
	gate     GateSpec
	offset   int64
}

type runOpt func(*testing.T, *runSettings)

// withRunState replaces the Run's state, which otherwise names strand-1 alone.
// An option that seeds events writes into the state this leaves, so it must come after this one.
func withRunState(state RunState) runOpt {
	return func(_ *testing.T, s *runSettings) { s.state = state }
}

// withRunDir sets the directory the Run reads and writes its run files in, empty otherwise.
func withRunDir(dir string) runOpt {
	return func(_ *testing.T, s *runSettings) { s.runDir = dir }
}

// withRunGate sets the Run's completion gate.
func withRunGate(gate GateSpec) runOpt {
	return func(_ *testing.T, s *runSettings) { s.gate = gate }
}

// withRunEvents seeds an events file holding events in a fresh run directory and points the Run's state at it.
func withRunEvents(events string) runOpt {
	return func(t *testing.T, s *runSettings) {
		s.runDir = t.TempDir()
		s.state.EventsPath = filepath.Join(s.runDir, eventsFileName)
		if err := os.WriteFile(s.state.EventsPath, []byte(events), 0o644); err != nil {
			t.Fatalf("seed events: %v", err)
		}
	}
}

// withRunOffset sets the byte offset the Run starts reading its events file from, zero otherwise.
func withRunOffset(offset int64) runOpt {
	return func(_ *testing.T, s *runSettings) { s.offset = offset }
}

// withRunClock sets the Run's clock and the deadline it reads against.
func withRunClock(clk Clock, deadline time.Time) runOpt {
	return func(_ *testing.T, s *runSettings) {
		s.clk = clk
		s.deadline = deadline
	}
}

// newRun returns a Run handle over the fixture's Runner with no Start/Wait machinery involved.
func (fx *fixture) newRun(spec Spec, opts ...runOpt) *Run {
	fx.t.Helper()
	s := runSettings{state: RunState{StrandGUID: "strand-1"}}
	for _, opt := range opts {
		opt(fx.t, &s)
	}
	// Production always has a clock and a run directory;
	// the wait mark reads both.
	if s.clk == nil {
		s.clk = realClock{}
	}
	if s.runDir == "" {
		s.runDir = fx.t.TempDir()
	}
	engine, engineName, err := fx.Runner.engineFor(RunState{})
	if err != nil {
		fx.t.Fatalf("resolve the fixture's default engine: %v", err)
	}
	return &Run{
		runner:     fx.Runner,
		spec:       spec,
		runDir:     s.runDir,
		state:      s.state,
		engine:     engine,
		engineName: engineName,
		clock:      s.clk,
		deadline:   s.deadline,
		gate:       s.gate,
		offset:     s.offset,

		createdAt: s.clk.Now(),
	}
}

// coverHub writes a live hub-wide pause entry paused at pausedAt into a fresh temp record.
// It returns the geometry a Runner reads that record through, and the function that resumes the entry at resumedAt.
func coverHub(t *testing.T, pausedAt time.Time) (pauserecord.Geometry, func(resumedAt time.Time)) {
	t.Helper()
	path, resume := coverScope(t, pauserecord.ScopeHub, pausedAt)
	return pauserecord.Geometry{RecordPath: path, Slug: "slug"}, resume
}

// coverScope writes a live entry of scope paused at pausedAt into a fresh temp record.
// It returns the record's path and the function that resumes the entry at resumedAt.
func coverScope(t *testing.T, scope string, pausedAt time.Time) (string, func(resumedAt time.Time)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	addLiveEntry(t, path, scope, pausedAt)
	resume := func(resumedAt time.Time) {
		t.Helper()
		_, err := pauserecord.Update(path, resumedAt, func(record *pauserecord.Record) error {
			entry := record.Live[0]
			entry.ResumedAt = resumedAt
			record.Live = nil
			record.Resumed = append(record.Resumed, entry)
			return nil
		})
		if err != nil {
			t.Fatalf("update pause record: %v", err)
		}
	}
	return path, resume
}

// addLiveEntry appends a live entry of scope paused at pausedAt to the record at path, creating the record if absent.
func addLiveEntry(t *testing.T, path, scope string, pausedAt time.Time) {
	t.Helper()
	_, err := pauserecord.Update(path, pausedAt, func(record *pauserecord.Record) error {
		record.Live = append(record.Live, pauserecord.Entry{Scope: scope, PausedAt: pausedAt})
		return nil
	})
	if err != nil {
		t.Fatalf("update pause record: %v", err)
	}
}

// liftClock runs lift once, after its liftAfter-th Sleep, so a test ends a pause at a known tick.
// The clock it wraps must be an AwakeClock, whose reading it forwards.
type liftClock struct {
	Clock
	sleeps    int
	liftAfter int
	lift      func()
}

func (c *liftClock) Awake() time.Duration { return c.Clock.(AwakeClock).Awake() }

func (c *liftClock) Sleep(d time.Duration) {
	c.Clock.Sleep(d)
	c.sleeps++
	if c.sleeps == c.liftAfter {
		c.lift()
	}
}
