// tidy_test.go pins dobby's board-tidy step over a fake shuttle, a fake notice and a temp state record:
// the landing count, the spawn every few landings, the report and the timeout, and the agent's prompt and launch spec.

package dobbyengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tidyShuttleFake records the agents started and the strands stopped.
type tidyShuttleFake struct {
	started []shuttleengine.Spec
	stopped []string
	// stopErr is what StopStrand returns after recording the guid.
	stopErr error
	// engineErr is what EngineName returns in place of an engine name.
	engineErr error
	// engines maps a choice's Engine to the engine it resolves to; a choice absent from it resolves to claude.
	engines map[string]string
	// usageWait and usageWaitErr are what UsageLimitWaitWithin answers for every strand.
	usageWait    time.Duration
	usageWaitErr error
}

func (f *tidyShuttleFake) UsageLimitWaitWithin(string, time.Time, time.Time) (time.Duration, error) {
	return f.usageWait, f.usageWaitErr
}

func (f *tidyShuttleFake) EngineName(choice shuttleengine.ModelChoice) (string, error) {
	if f.engineErr != nil {
		return "", f.engineErr
	}
	if engine, ok := f.engines[choice.Engine]; ok {
		return engine, nil
	}
	return "claude", nil
}

func (f *tidyShuttleFake) Start(spec shuttleengine.Spec) (string, error) {
	f.started = append(f.started, spec)
	return "strand-" + string(rune('0'+len(f.started))), nil
}

func (f *tidyShuttleFake) StopStrand(guid string) error {
	f.stopped = append(f.stopped, guid)
	return f.stopErr
}

// tidyHarness drives a daemon's landing count and tidy step over fakes.
type tidyHarness struct {
	t       *testing.T
	d       *daemon
	shuttle *tidyShuttleFake
	notices []string
	// logged holds the dobby log lines written, without their timestamps.
	logged []string
	landed []string
	every  int
	now    time.Time
}

func newTidyHarness(t *testing.T, every int) *tidyHarness {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	root := t.TempDir()
	h := &tidyHarness{t: t, shuttle: &tidyShuttleFake{}, every: every, now: time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)}
	h.d = h.daemonOver(filepath.Join(root, StateFileName), filepath.Join(root, TidyDirName), stencils)
	return h
}

// daemonOver builds a daemon over a state path, as a restarted dobby would build one over the same record.
func (h *tidyHarness) daemonOver(statePath, tidyDir, stencils string) *daemon {
	return &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: statePath, TidyDir: tidyDir},
		deps: Deps{
			LoadConfig:  func() (Config, error) { return Config{BoardTidyEvery: h.every, BoardTidyTimeoutMin: 30}, nil },
			Landings:    func() ([]string, error) { return slices.Clone(h.landed), nil },
			TidyShuttle: h.shuttle,
			TidyModel:   shuttleengine.ModelChoice{Engine: "b", Model: "sonnet"},
			StencilsDir: stencils,
			NearestOrch: func() (string, error) { return "ly:orch", nil },
			Log: func(_, line string, _ bool) {
				_, text, _ := strings.Cut(line, " ")
				h.logged = append(h.logged, text)
			},
			Notice: func(_ context.Context, line string) error {
				h.notices = append(h.notices, line)
				return nil
			},
		},
	}
}

// restart replaces the daemon with a fresh one over the same state record.
func (h *tidyHarness) restart() {
	h.d = h.daemonOver(h.d.geom.StatePath, h.d.geom.TidyDir, h.d.deps.StencilsDir)
}

// step runs the landing count and the tidy step at the harness's clock.
func (h *tidyHarness) step() {
	h.t.Helper()
	if err := h.d.countLandings(h.now); err != nil {
		h.t.Fatalf("countLandings() = %v; want nil", err)
	}
	if err := h.d.tidyStep(context.Background(), h.now); err != nil {
		h.t.Fatalf("tidyStep() = %v; want nil", err)
	}
}

func (h *tidyHarness) state() State {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current
}

// writeReport writes the in-flight agent's report file.
func (h *tidyHarness) writeReport() {
	h.t.Helper()
	path := h.state().Tidy.ReportPath
	if err := os.WriteFile(path, []byte("changed nothing\n"), 0o644); err != nil {
		h.t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// seedUnflagged writes a baselined record as an older binary left it.
// The record has no machine flag, the given tidy in flight, and the landed entries since the last tidy.
func (h *tidyHarness) seedUnflagged(tidy *TidyState, landed []string) {
	h.t.Helper()
	err := UpdateState(h.d.geom.StatePath, func(s *State) error {
		s.LandingsBaselined = true
		s.CountedLandings = map[string]bool{}
		for _, slug := range landed {
			s.CountedLandings[slug] = true
		}
		s.LandedSinceTidy = slices.Clone(landed)
		s.Tidy = tidy
		return nil
	})
	if err != nil {
		h.t.Fatalf("UpdateState() = %v; want nil", err)
	}
}

func TestCountLandingsAndTidy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	five := []string{"a", "b", "c", "d", "e"}

	t.Run("five landings across runs with board_tidy_every 5 spawn one agent naming the five slugs", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		h.step()
		h.landed = five
		h.step()
		if len(h.shuttle.started) != 1 {
			t.Fatalf("agents started = %d; want 1", len(h.shuttle.started))
		}
		for _, slug := range five {
			if !strings.Contains(h.shuttle.started[0].Prompt, "`"+slug+"`") {
				t.Errorf("prompt does not name the landed slug %q", slug)
			}
		}
		if tidy := h.state().Tidy; tidy == nil || tidy.StrandGUID == "" || !tidy.Deadline.Equal(h.now.Add(30*time.Minute)) {
			t.Fatalf("state Tidy = %+v; want the strand, its report and a deadline 30 minutes out", tidy)
		}
		wantReport := filepath.Join(h.d.geom.TidyDir, h.now.UTC().Format("20060102T150405Z")+".md")
		if got := h.state().Tidy.ReportPath; got != wantReport {
			t.Errorf("Tidy.ReportPath = %q; want %q", got, wantReport)
		}
		if want := "board tidy started over 5 landings: " + wantReport; !slices.Equal(h.logged, []string{want}) {
			t.Errorf("log lines = %q; want the one %q", h.logged, want)
		}
	})

	t.Run("the agent runs the upkeep call the seam renders, and none when the seam is unset or fails", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			render func() (string, error)
			want   string
		}{
			{"Unset", nil, "Run no upkeep checks"},
			{"RenderError", func() (string, error) { return "", errors.New("no gate config") }, "Run no upkeep checks"},
			{"Rendered", func() (string, error) { return "lym gate test --gate upkeep", nil }, "`lym gate test --gate upkeep`"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newTidyHarness(t, 5)
				h.d.deps.UpkeepCall = tt.render
				h.step()
				h.landed = five
				h.step()
				if len(h.shuttle.started) != 1 {
					t.Fatalf("agents started = %d; want 1", len(h.shuttle.started))
				}
				if prompt := h.shuttle.started[0].Prompt; !strings.Contains(prompt, tt.want) {
					t.Errorf("prompt = %q; want it to hold %q", prompt, tt.want)
				}
			})
		}
	})

	t.Run("an engine that cannot be resolved starts no agent and reports its error", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		h.step()
		h.landed = five
		h.shuttle.engineErr = errors.New("the runner did not build")
		if err := h.d.countLandings(h.now); err != nil {
			t.Fatalf("countLandings() = %v; want nil", err)
		}
		err := h.d.tidyStep(context.Background(), h.now)
		if !errors.Is(err, h.shuttle.engineErr) {
			t.Errorf("tidyStep() = %v; want the engine error", err)
		}
		if len(h.shuttle.started) != 0 || h.state().Tidy != nil {
			t.Errorf("agents started, state Tidy = %d, %+v; want none started and none recorded", len(h.shuttle.started), h.state().Tidy)
		}
	})

	t.Run("a codex model choice starts the agent for the codex engine", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		h.shuttle.engines = map[string]string{"codex-choice": "codex"}
		h.d.deps.TidyModel.Engine = "codex-choice"
		h.step()
		h.landed = five
		h.step()
		if len(h.shuttle.started) != 1 {
			t.Fatalf("agents started = %d; want 1", len(h.shuttle.started))
		}
		started := h.shuttle.started[0]
		if started.PromptEngine != "codex" {
			t.Errorf("started spec.PromptEngine = %q; want %q, the engine the model choice resolves to", started.PromptEngine, "codex")
		}
		stencilkit.RequireEditDirectiveOf(t, h.d.deps.StencilsDir, started.Prompt, "codex", "claude")
	})

	t.Run("a restart with the same records spawns none and counts none twice", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		h.step()
		h.landed = five
		h.step()
		h.restart()
		h.step()
		if len(h.shuttle.started) != 1 {
			t.Errorf("agents started = %d; want still 1", len(h.shuttle.started))
		}
		if got := h.state().LandedSinceTidy; !slices.Equal(got, five) {
			t.Errorf("LandedSinceTidy = %v; want %v", got, five)
		}
	})

	t.Run("a first start over old records counts none", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		h.landed = five
		h.step()
		if len(h.shuttle.started) != 0 || len(h.state().LandedSinceTidy) != 0 {
			t.Errorf("agents started, landed since tidy = %d, %v; want none counted", len(h.shuttle.started), h.state().LandedSinceTidy)
		}
		h.landed = append(slices.Clone(five), "f")
		h.step()
		if got := h.state().LandedSinceTidy; !slices.Equal(got, []string{"f"}) {
			t.Errorf("LandedSinceTidy = %v; want only the landing made after the start", got)
		}
	})

	t.Run("board_tidy_every 0 spawns none", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 0)
		h.step()
		h.landed = five
		h.step()
		if len(h.shuttle.started) != 0 {
			t.Errorf("agents started = %d; want none", len(h.shuttle.started))
		}
	})

	t.Run("a report written posts its path once and stops the agent", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		h.step()
		h.landed = five
		h.step()
		h.writeReport()
		reportPath := h.state().Tidy.ReportPath
		h.step()
		h.step()
		want := "board tidy after 5 landings: report " + reportPath + "; put each removal or scope change the report lists to the operator"
		if !slices.Equal(h.notices, []string{want}) {
			t.Errorf("notices = %q; want the one %q", h.notices, want)
		}
		if !slices.Contains(h.logged, "board tidy report "+reportPath) {
			t.Errorf("log lines = %q; want the report line", h.logged)
		}
		if !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) {
			t.Errorf("strands stopped = %v; want [strand-1]", h.shuttle.stopped)
		}
		if after := h.state(); after.Tidy != nil || len(after.LandedSinceTidy) != 0 {
			t.Errorf("state after the report = Tidy %+v, landed %v; want both cleared", after.Tidy, after.LandedSinceTidy)
		}
	})

	t.Run("while the module runs a report is handed to it with the open notes' readings and not posted, and a line not sent is handed again", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		sendErr := errors.New("no orch strand is recorded")
		outcome := autonomyengine.Outcome{Kind: autonomyengine.OutcomeNotSent, Err: sendErr}
		var handed []autonomyengine.Line
		h.d.deps.Module = ModuleDeps{
			Runs: func() bool { return true },
			Hand: func(_ context.Context, line autonomyengine.Line) autonomyengine.Outcome {
				handed = append(handed, line)
				return outcome
			},
		}
		h.d.deps.Triage.Notes = func() ([]NoteView, error) {
			return []NoteView{{Slug: "alpha", Level: AutonomyFull}, {Slug: "beta", Level: AutonomyHalts}, {Slug: "unread", ChainUnread: true}}, nil
		}
		h.step()
		h.landed = five
		h.step()
		h.writeReport()
		reportPath := h.state().Tidy.ReportPath

		err := h.d.tidyStep(context.Background(), h.now)

		if !errors.Is(err, sendErr) || h.state().Tidy == nil || len(h.shuttle.stopped) != 0 {
			t.Fatalf("a line not sent: tidyStep() = %v, Tidy %+v, strands stopped %v; want the send error, the agent kept and none stopped",
				err, h.state().Tidy, h.shuttle.stopped)
		}

		outcome = autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed}
		h.step()

		want := autonomyengine.Line{
			Kind: autonomyengine.LineTidy, Text: "board tidy after 5 landings: report " + reportPath, ReportPath: reportPath,
			NoteReadings: map[string]stopclass.Reading{
				"alpha": {Level: stopclass.LevelFull, Read: true},
				"beta":  {Level: stopclass.LevelHalts, Read: true},
			},
		}
		if len(handed) != 2 || !reflect.DeepEqual(handed[1], want) {
			t.Errorf("handed lines = %+v; want the report handed twice, the second as %+v", handed, want)
		}
		if len(h.notices) != 0 || !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) || h.state().Tidy != nil {
			t.Errorf("notices, strands stopped, Tidy = %q, %v, %+v; want none, [strand-1] and no agent", h.notices, h.shuttle.stopped, h.state().Tidy)
		}
	})

	t.Run("a report whose notice fails holds no later step of the tick, and the next tick posts it", func(t *testing.T) {
		t.Parallel()
		h := newPassHarness(t)
		shuttle := &tidyShuttleFake{}
		h.d.deps.TidyShuttle = shuttle
		reportPath := filepath.Join(t.TempDir(), "report.md")
		if err := os.WriteFile(reportPath, []byte("changed nothing\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.Tidy = &TidyState{StrandGUID: "strand-1", ReportPath: reportPath, Deadline: h.clock.now().Add(time.Hour)}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		noticeErr := errors.New("no orch strand is recorded")
		h.d.deps.Notice = func(_ context.Context, line string) error {
			if noticeErr != nil {
				return noticeErr
			}
			h.fake.notices = append(h.fake.notices, line)
			return nil
		}
		hookTicks := 0
		h.d.deps.Tick = func(context.Context, TickInput) (bool, error) {
			hookTicks++
			return false, nil
		}
		h.d.owesAll = true

		h.tick(false)
		if hookTicks != 1 || h.d.owesAll || h.stateRecord().Tidy == nil {
			t.Fatalf("hook ticks, owesAll, Tidy = %d, %v, %+v; want the hook run, owesAll cleared and the agent kept", hookTicks, h.d.owesAll, h.stateRecord().Tidy)
		}

		noticeErr = nil
		h.tick(false)
		want := "board tidy after 0 landings: report " + reportPath + "; put each removal or scope change the report lists to the operator"
		if !slices.Equal(h.fake.notices, []string{want}) || !slices.Equal(shuttle.stopped, []string{"strand-1"}) || h.stateRecord().Tidy != nil {
			t.Errorf("notices, strands stopped, Tidy = %q, %v, %+v; want the one %q, [strand-1] and no agent", h.fake.notices, shuttle.stopped, h.stateRecord().Tidy, want)
		}
	})

	t.Run("a deadline passed stops the agent and posts the no-report line, and the next tidy names the earlier slugs with its own", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 6)
		h.step()
		h.landed = append(slices.Clone(five), "f")
		h.step()
		h.now = h.now.Add(31 * time.Minute)
		h.step()
		want := "board tidy after 6 landings gave no report; its slugs carry to the next tidy: a, b, c, d, e, f"
		if !slices.Equal(h.notices, []string{want}) {
			t.Fatalf("notices = %q; want the one %q", h.notices, want)
		}
		if !slices.Contains(h.logged, "board tidy timed out: a, b, c, d, e, f") {
			t.Errorf("log lines = %q; want the timeout line", h.logged)
		}
		if !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) {
			t.Errorf("strands stopped = %v; want [strand-1]", h.shuttle.stopped)
		}

		h.every = 7
		h.landed = append(slices.Clone(h.landed), "g")
		h.step()
		if len(h.shuttle.started) != 2 {
			t.Fatalf("agents started = %d; want the second tidy", len(h.shuttle.started))
		}
		for _, slug := range []string{"a", "f", "g"} {
			if !strings.Contains(h.shuttle.started[1].Prompt, "`"+slug+"`") {
				t.Errorf("second prompt does not name %q", slug)
			}
		}
	})

	t.Run("a wait at a usage limit moves the deadline out by the time waited, and an unreadable wait leaves it", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name         string
			wait         time.Duration
			waitErr      error
			endedAtFirst bool
		}{
			{name: "Waited", wait: 20 * time.Minute},
			{name: "Unreadable", waitErr: errors.New("the run record is unreadable"), endedAtFirst: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newTidyHarness(t, 5)
				h.step()
				h.landed = five
				h.step()
				h.shuttle.usageWait, h.shuttle.usageWaitErr = tt.wait, tt.waitErr
				wantLine := "board tidy after 5 landings gave no report; its slugs carry to the next tidy: a, b, c, d, e"

				h.now = h.now.Add(31 * time.Minute)
				h.d.busy = false
				h.step()
				if tt.endedAtFirst {
					if !slices.Equal(h.notices, []string{wantLine}) || !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) || h.state().Tidy != nil {
						t.Errorf("notices, strands stopped, Tidy = %q, %v, %+v; want the one %q, [strand-1] and no agent", h.notices, h.shuttle.stopped, h.state().Tidy, wantLine)
					}
					return
				}
				if len(h.notices) != 0 || len(h.shuttle.stopped) != 0 || h.state().Tidy == nil || !h.d.busy {
					t.Fatalf("notices, strands stopped, Tidy, busy = %q, %v, %+v, %v; want none, none, the agent kept and busy", h.notices, h.shuttle.stopped, h.state().Tidy, h.d.busy)
				}

				h.now = h.now.Add(tt.wait)
				h.step()
				if !slices.Equal(h.notices, []string{wantLine}) || !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) || h.state().Tidy != nil {
					t.Errorf("notices, strands stopped, Tidy = %q, %v, %+v; want the one %q, [strand-1] and no agent", h.notices, h.shuttle.stopped, h.state().Tidy, wantLine)
				}
			})
		}
	})

	t.Run("a record without the machine flag has its list emptied once", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 1)
		h.seedUnflagged(nil, []string{"other"})
		h.step()
		if got := h.state(); len(got.LandedSinceTidy) != 0 || !got.LandingsMachineOnly || len(h.shuttle.started) != 0 {
			t.Fatalf("state, agents started = %+v, %d; want an empty list, the flag set and no agent", got, len(h.shuttle.started))
		}
		h.landed = []string{"mine"}
		h.step()
		if got := h.state().LandedSinceTidy; !slices.Equal(got, []string{"mine"}) {
			t.Fatalf("LandedSinceTidy = %v; want [mine]", got)
		}
		h.step()
		if got := h.state().LandedSinceTidy; !slices.Equal(got, []string{"mine"}) {
			t.Errorf("LandedSinceTidy = %v after a step with no new landing; want it as it was", got)
		}
	})

	t.Run("a tidy in flight settles its own slugs before the list is emptied", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		reportPath := filepath.Join(h.d.geom.TidyDir, "report.md")
		if err := os.MkdirAll(h.d.geom.TidyDir, 0o755); err != nil {
			t.Fatal(err)
		}
		h.seedUnflagged(&TidyState{StrandGUID: "strand-0", ReportPath: reportPath, Deadline: h.now.Add(time.Hour)}, []string{"other"})
		h.step()
		if got := h.state(); !slices.Equal(got.LandedSinceTidy, []string{"other"}) || got.LandingsMachineOnly {
			t.Fatalf("state = %+v; want the list kept and the flag unset while the tidy is in flight", got)
		}
		h.writeReport()
		h.step()
		if got := h.state(); got.Tidy != nil || len(got.LandedSinceTidy) != 0 || got.LandingsMachineOnly {
			t.Fatalf("state = %+v; want the tidy settled, the list cleared and the flag still unset", got)
		}
		h.step()
		if got := h.state(); len(got.LandedSinceTidy) != 0 || !got.LandingsMachineOnly {
			t.Errorf("state = %+v; want nothing new emptied and the flag set", got)
		}
	})

	t.Run("a record read for the first time is baselined and flagged", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 5)
		h.step()
		if got := h.state(); !got.LandingsBaselined || !got.LandingsMachineOnly {
			t.Errorf("state = %+v; want baselined and flagged", got)
		}
	})
}

func TestTidyPrompt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)

	input := TidyPromptInput{Landed: []string{"alpha", "beta"}, ReportPath: "/hub/prime/.lym/beam/tidy/20261026T151739Z.md", Parent: "ly:orch"}
	prompt, err := TidyPrompt(stencils, "claude", input)
	if err != nil {
		t.Fatalf("TidyPrompt() = _, %v; want nil", err)
	}
	stencilkit.RequireEditDirectiveOf(t, stencils, prompt, "claude", "codex")
	codexPrompt, err := TidyPrompt(stencils, "codex", input)
	if err != nil {
		t.Fatalf("TidyPrompt(codex) = _, %v; want nil", err)
	}
	stencilkit.RequireEditDirectiveOf(t, stencils, codexPrompt, "codex", "claude")
	for _, want := range []string{"`alpha`", "`beta`", "/hub/prime/.lym/beam/tidy/20261026T151739Z.md", "ly:orch"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("TidyPrompt() lacks %q", want)
		}
	}
	if strings.Contains(prompt, "{{") {
		t.Errorf("TidyPrompt() holds an unfilled marker")
	}

	const upkeepCall = "lym gate test --gate upkeep"
	if strings.Contains(prompt, upkeepCall) {
		t.Errorf("TidyPrompt() with no upkeep call names %q", upkeepCall)
	}
	upkeepInput := input
	upkeepInput.UpkeepCall = upkeepCall
	upkeepPrompt, err := TidyPrompt(stencils, "claude", upkeepInput)
	if err != nil {
		t.Fatalf("TidyPrompt(upkeep) = _, %v; want nil", err)
	}
	if !strings.Contains(upkeepPrompt, "`"+upkeepCall+"`") || strings.Contains(upkeepPrompt, "{{") {
		t.Errorf("TidyPrompt(upkeep) = %q; want the upkeep call %q and no unfilled marker", upkeepPrompt, upkeepCall)
	}

	spec := TidySpec(prompt, "/report.md", "claude", shuttleengine.ModelChoice{Engine: "b", Model: "sonnet"}, 30*time.Minute)
	if spec.PromptEngine != "claude" {
		t.Errorf("TidySpec().PromptEngine = %q; want %q", spec.PromptEngine, "claude")
	}
	if spec.Segment != segmentcolor.Coordinator {
		t.Errorf("TidySpec().Segment = %v; want %v", spec.Segment, segmentcolor.Coordinator)
	}
	if spec.ConfigRole != agentconfig.RoleBoardTidy || len(spec.Skills) != 0 {
		t.Errorf("TidySpec().ConfigRole, Skills = %q, %v; want %q and no skills", spec.ConfigRole, spec.Skills, agentconfig.RoleBoardTidy)
	}
	if spec.Role != BoardTidyRole || !slices.Equal(spec.OutputFiles, []string{"/report.md"}) || spec.Timeout != 30*time.Minute {
		t.Errorf("TidySpec() = role %q, outputs %v, timeout %v; want the role, the report and the timeout", spec.Role, spec.OutputFiles, spec.Timeout)
	}
}
