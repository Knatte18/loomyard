// tidy_test.go pins dobby's board-tidy step over a fake shuttle, a fake notice and a temp state record:
// the landing count, the spawn every few landings, the report and the timeout, and what the agent's prompt names.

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

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

	t.Run("free places with nothing ready to start spawn one agent for the same waits, and board_tidy_every 0 spawns none", func(t *testing.T) {
		t.Parallel()
		h := newTidyHarness(t, 0)
		h.d.deps.LoadConfig = func() (Config, error) {
			return Config{MaxRuns: 1, BoardTidyEvery: h.every, BoardTidyTimeoutMin: 30}, nil
		}
		h.d.deps.UpkeepCall = func() (string, error) { return "lym gate test --gate upkeep", nil }
		tasks := []TaskView{{Slug: "ready", Kind: boardengine.KindTask, Parent: "prime"}}
		h.d.deps.Tasks = func() ([]TaskView, error) { return tasks, nil }
		h.d.deps.PauseCovers = func(string) (bool, error) { return false, nil }
		waits := []boardengine.CandidateWait{{Task: "b", Dependency: "a", Fingerprint: "1"}, {Task: "c", Dependency: "a", ByDirectory: true, Fingerprint: "1"}}
		h.d.deps.TidyWaits = func() ([]boardengine.CandidateWait, error) { return waits, nil }
		stepTo := func(started int, state string) {
			t.Helper()
			h.now = h.now.Add(time.Minute)
			h.step()
			if len(h.shuttle.started) != started {
				t.Fatalf("agents started with %s = %d; want %d", state, len(h.shuttle.started), started)
			}
		}

		h.step()
		h.landed = five
		stepTo(0, "board_tidy_every 0")
		h.every = 10
		stepTo(0, "a task ready to start")
		draft := boardengine.StatusDraft
		tasks = []TaskView{{Slug: "a", Status: &draft}, {Slug: "b", Status: &draft}, {Slug: "c", Status: &draft}}
		h.d.runs = []RunView{{Slug: "running"}}
		stepTo(0, "every place taken")
		h.d.runs = nil
		stepTo(1, "free places and two waits")
		h.writeReport()
		stepTo(1, "the report written")
		stepTo(1, "both waits judged")
		judged := waits[0]
		waits = []boardengine.CandidateWait{{Task: "c", Dependency: "a", Fingerprint: "2"}}
		stepTo(2, "one wait's task changed and the other no candidate")
		h.now = h.now.Add(30 * time.Minute)
		stepTo(2, "the second agent past its deadline")
		stepTo(2, "the same wait given before")
		waits = append(waits, judged)
		stepTo(2, "the judged wait a candidate again")
		h.every, h.landed = 1, append(slices.Clone(five), "f")
		stepTo(3, "a landing due")

		for i, want := range []struct {
			held, missing []string
		}{
			{held: []string{"- `b` waits on `a`\n", "- `c` waits on `a`, resting on a directory alone\n", "`e`", "--gate upkeep"}},
			{held: []string{"`c` waits on `a`"}, missing: []string{"`b` waits on `a`", "`e`", "--gate upkeep"}},
			{held: []string{"`c` waits on `a`", "`f`", "--gate upkeep"}, missing: []string{"`b` waits on `a`"}},
		} {
			prompt := h.shuttle.started[i].Prompt
			for _, text := range want.held {
				if !strings.Contains(prompt, text) {
					t.Errorf("prompt %d does not hold %q", i+1, text)
				}
			}
			for _, text := range want.missing {
				if strings.Contains(prompt, text) {
					t.Errorf("prompt %d holds %q; want it left out", i+1, text)
				}
			}
		}
		if want := "board tidy of 1 waits between tasks gave no report; the next tidy judges them"; h.notices[len(h.notices)-1] != want {
			t.Errorf("the last notice = %q; want %q", h.notices[len(h.notices)-1], want)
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
		want := "board tidy after 5 landings: report " + reportPath + "; each removal goes by the tidy-remove-note row of `lym beam autonomy`, so remove no note yourself; take each matter under `## Left to decide` as its own row there gives it"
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
			return []NoteView{{Slug: "alpha", Level: AutonomyOn}, {Slug: "beta", Level: AutonomyOff}, {Slug: "unread", ChainUnread: true}}, nil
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
				"alpha": {Level: stopclass.LevelOn, Read: true},
				"beta":  {Level: stopclass.LevelOff, Read: true},
			},
		}
		if len(handed) != 2 || !reflect.DeepEqual(handed[1], want) {
			t.Errorf("handed lines = %+v; want the report handed twice, the second as %+v", handed, want)
		}
		if len(h.notices) != 0 || !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) || h.state().Tidy != nil {
			t.Errorf("notices, strands stopped, Tidy = %q, %v, %+v; want none, [strand-1] and no agent", h.notices, h.shuttle.stopped, h.state().Tidy)
		}

		// A report the module finds nothing asked in is settled too.
		outcome = autonomyengine.Outcome{Kind: autonomyengine.OutcomeNothingAsked}
		h.now, h.landed = h.now.Add(time.Minute), append(slices.Clone(five), "f", "g", "h", "i", "j")
		h.step()
		h.writeReport()
		h.step()
		if len(h.notices) != 0 || h.state().Tidy != nil || !strings.Contains(h.logged[len(h.logged)-1], "; not sent, ") {
			t.Errorf("notices, Tidy, log = %q, %+v, %q; want none, no agent and the report logged as not sent", h.notices, h.state().Tidy, h.logged)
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
		want := "board tidy after 0 landings: report " + reportPath + "; each removal goes by the tidy-remove-note row of `lym beam autonomy`, so remove no note yourself; take each matter under `## Left to decide` as its own row there gives it"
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
}
