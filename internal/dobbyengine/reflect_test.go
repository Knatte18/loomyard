// reflect_test.go pins dobby's friction reflection step over a fake shuttle and a temp hub friction directory.
// It covers the run threshold, the one reflection per directory, the report and deadline settles and the backoff.
// It also covers the model and agent-issues switches and the clearing of a record whose starter is gone or stale.

package dobbyengine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFrictionReflectStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("BelowTheThresholdNothingStarts_AtItOneAgentStartsOverCopies", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		h.handOn("alpha", "a-1.md")
		h.step(prime)
		if len(h.shuttle.started) != 0 {
			t.Fatalf("agents started below the threshold = %d; want none", len(h.shuttle.started))
		}

		h.handOn("beta", "b-1.md", "b-2.md")
		h.step(prime)
		if len(h.shuttle.started) != 1 {
			t.Fatalf("agents started = %d; want 1", len(h.shuttle.started))
		}
		record := h.record(prime)
		runs := filepath.Join(h.hub, "runs")
		wantNotes := []string{filepath.Join(runs, "alpha", "a-1.md"), filepath.Join(runs, "beta", "b-1.md"), filepath.Join(runs, "beta", "b-2.md")}
		if record.Starter != prime.geom.WorktreeRoot || !slices.Equal(record.Notes, wantNotes) || record.StrandGUID != "strand-1" {
			t.Errorf("record = %+v; want the prime as starter, the three notes and strand-1", record)
		}
		if !record.Deadline.Equal(h.now.Add(30 * time.Minute)) {
			t.Errorf("record deadline = %v; want 30 minutes out", record.Deadline)
		}
		for _, rel := range []string{"alpha/a-1.md", "beta/b-1.md", "beta/b-2.md"} {
			if _, err := os.Stat(filepath.Join(record.AttemptDir, "runs", rel)); err != nil {
				t.Errorf("copy of %s in the attempt directory: %v; want it present", rel, err)
			}
		}
		spec := h.shuttle.started[0]
		for _, want := range []string{filepath.Join(record.AttemptDir, "runs"), "### `alpha`", "### `beta`", "- b-2.md", record.ReportPath} {
			if !strings.Contains(spec.Prompt, want) {
				t.Errorf("prompt lacks %q", want)
			}
		}
		if !slices.Equal(spec.OutputFiles, []string{record.ReportPath}) || spec.Timeout != 30*time.Minute || spec.Model != "sonnet" {
			t.Errorf("spec outputs, timeout, model = %v, %v, %q; want the report, 30m and sonnet", spec.OutputFiles, spec.Timeout, spec.Model)
		}
		if want := "friction reflection started over 3 notes of 2 runs: " + record.ReportPath; !slices.Equal(h.logged, []string{want}) {
			t.Errorf("log lines = %q; want the one %q", h.logged, want)
		}
	})

	t.Run("TwoDobbiesStartOne_AndTheOtherLeavesTheRecordWhileTheStarterStands", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime, beam := h.dobby("prime"), h.dobby("beam")
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		h.step(prime)
		before := h.record(prime)
		h.step(beam)
		h.now = h.now.Add(31 * time.Minute)
		h.step(beam)
		if len(h.shuttle.started) != 1 || len(h.shuttle.stopped) != 0 {
			t.Errorf("agents started, strands stopped = %d, %v; want 1 and none", len(h.shuttle.started), h.shuttle.stopped)
		}
		if after := h.record(beam); after.Starter != before.Starter || after.StrandGUID != before.StrandGUID {
			t.Errorf("record after the other dobby's steps = %+v; want it as %+v", after, before)
		}
	})

	t.Run("AReportStopsTheStrandAndDeletesOnlyTheCoveredNotes", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		older := filepath.Join(prime.geom.FrictionReflectDir, "20200101T000000Z")
		if err := os.MkdirAll(older, 0o755); err != nil {
			t.Fatal(err)
		}
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		h.step(prime)
		record := h.record(prime)
		h.handOn("beta", "b-late.md")
		h.handOn("alpha", "a-2.md.copying")
		h.writeReport(prime)
		h.step(prime)

		if !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) {
			t.Errorf("strands stopped = %v; want [strand-1]", h.shuttle.stopped)
		}
		h.requireNotes(false, "alpha/a-1.md", "beta/b-1.md")
		h.requireNotes(true, "beta/b-late.md")
		if _, err := os.Stat(filepath.Join(h.hub, "runs", "alpha")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("run directory holding only a temp name: %v; want it removed", err)
		}
		if _, err := os.Stat(older); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("older attempt directory: %v; want it removed", err)
		}
		if _, err := os.Stat(record.ReportPath); err != nil {
			t.Errorf("report: %v; want it kept", err)
		}
		if after := h.record(prime); after.Starter != "" {
			t.Errorf("record after the report = %+v; want none in flight", after)
		}
		if want := "friction reflection over 2 notes reported: " + record.ReportPath; !slices.Contains(h.logged, want) {
			t.Errorf("log lines = %q; want %q", h.logged, want)
		}
	})

	t.Run("ADeadlineStopsTheStrandKeepsEveryNoteAndDelaysTheNextStart", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		start := h.now
		h.step(prime)
		h.now = start.Add(29 * time.Minute)
		h.step(prime)
		if len(h.shuttle.stopped) != 0 || !prime.busy {
			t.Fatalf("strands stopped, busy before the deadline = %v, %t; want none and busy", h.shuttle.stopped, prime.busy)
		}

		h.now = start.Add(31 * time.Minute)
		h.step(prime)
		if !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) || h.record(prime).Starter != "" {
			t.Fatalf("strands stopped, record = %v, %+v; want [strand-1] and none in flight", h.shuttle.stopped, h.record(prime))
		}
		h.requireNotes(true, "alpha/a-1.md", "beta/b-1.md")
		if retry := h.retry(prime); retry.Failures != 1 || !retry.NextStart.Equal(h.now.Add(30*time.Minute)) {
			t.Errorf("retry = %+v; want one failure and the next start 30 minutes out", retry)
		}

		h.now = h.now.Add(29 * time.Minute)
		h.step(prime)
		if len(h.shuttle.started) != 1 {
			t.Fatalf("agents started before the next start = %d; want still 1", len(h.shuttle.started))
		}
		h.now = h.now.Add(time.Minute)
		h.step(prime)
		if len(h.shuttle.started) != 2 {
			t.Fatalf("agents started at the next start = %d; want 2", len(h.shuttle.started))
		}
		h.now = h.now.Add(31 * time.Minute)
		h.step(prime)
		if retry := h.retry(prime); retry.Failures != 2 || !retry.NextStart.Equal(h.now.Add(time.Hour)) {
			t.Errorf("retry after the second failure = %+v; want two failures and the next start an hour out", retry)
		}
	})

	t.Run("AnEmptyModelOrIssuesOffStartsNothingAndStillSettlesOneInFlight", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		h.cfg.Model = ""
		h.step(prime)
		if len(h.shuttle.started) != 0 {
			t.Fatalf("agents started with no model = %d; want none", len(h.shuttle.started))
		}
		h.cfg.Model, h.cfg.AgentIssues = "sonnet", selfreportconfig.ModeOff
		h.step(prime)
		if len(h.shuttle.started) != 0 {
			t.Fatalf("agents started with agent issues off = %d; want none", len(h.shuttle.started))
		}
		h.cfg.AgentIssues = selfreportconfig.ModeAsk
		h.step(prime)
		if len(h.shuttle.started) != 1 || !strings.Contains(h.shuttle.started[0].Prompt, "invoke `lym selfreport propose` yourself") {
			t.Fatalf("agents started under ask = %d; want one told to propose its issues", len(h.shuttle.started))
		}
		h.cfg.Model, h.cfg.AgentIssues = "", selfreportconfig.ModeOff
		h.writeReport(prime)
		h.step(prime)
		if !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) || h.record(prime).Starter != "" {
			t.Errorf("strands stopped, record = %v, %+v; want [strand-1] and none in flight", h.shuttle.stopped, h.record(prime))
		}
		h.requireNotes(false, "alpha/a-1.md", "beta/b-1.md")
	})

	t.Run("AZeroTimeoutStartsNothing", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		h.cfg.TimeoutMin = 0
		h.step(prime)
		if len(h.shuttle.started) != 0 || h.record(prime).Starter != "" {
			t.Errorf("agents started, record = %d, %+v; want none and none in flight", len(h.shuttle.started), h.record(prime))
		}
	})

	t.Run("ADeadlineSettlesWhenTheSettingsDoNotLoad_AndTheNextStartWaitsADay", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		h.step(prime)
		prime.deps.FrictionReflect.Config = func() (FrictionReflectConfig, error) { return FrictionReflectConfig{}, errors.New("no config") }
		h.now = h.now.Add(31 * time.Minute)
		h.step(prime)
		if !slices.Equal(h.shuttle.stopped, []string{"strand-1"}) || h.record(prime).Starter != "" {
			t.Errorf("strands stopped, record = %v, %+v; want [strand-1] and none in flight", h.shuttle.stopped, h.record(prime))
		}
		if retry := h.retry(prime); retry.Failures != 1 || !retry.NextStart.Equal(h.now.Add(24*time.Hour)) {
			t.Errorf("retry = %+v; want one failure and the next start a day out", retry)
		}
	})

	t.Run("ADeadlineSettlesOverAnUndecodableRetryState", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		h.step(prime)
		if err := os.WriteFile(prime.geom.FrictionReflectRetry, []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(31 * time.Minute)
		h.step(prime)
		if retry := h.retry(prime); h.record(prime).Starter != "" || retry.Failures != 1 || !retry.NextStart.Equal(h.now.Add(30*time.Minute)) {
			t.Errorf("record, retry = %+v, %+v; want none in flight, one failure and the next start 30 minutes out", h.record(prime), retry)
		}
	})

	t.Run("AnUndecodableRecordOrRetryStateReadsAsAbsent", func(t *testing.T) {
		t.Parallel()
		h := newReflectHarness(t)
		prime := h.dobby("prime")
		h.handOn("alpha", "a-1.md")
		h.handOn("beta", "b-1.md")
		for _, path := range []string{prime.geom.FrictionReflectRecord, prime.geom.FrictionReflectRetry} {
			if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		h.step(prime)
		if len(h.shuttle.started) != 1 || h.record(prime).Starter != prime.geom.WorktreeRoot {
			t.Errorf("agents started, record = %d, %+v; want 1 and the prime as starter", len(h.shuttle.started), h.record(prime))
		}
	})

	t.Run("AnyDobbyClearsTheRecordOfAGoneOrStaleStarterAndKeepsEveryNote", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			after func(h *reflectHarness, starter *daemon)
		}{
			{"StarterGone", func(h *reflectHarness, starter *daemon) {
				if err := os.RemoveAll(filepath.Join(starter.geom.WorktreeRoot, ".git")); err != nil {
					h.t.Fatal(err)
				}
			}},
			{"DeadlinePassedADayAgo", func(h *reflectHarness, _ *daemon) { h.now = h.now.Add(30*time.Minute + 24*time.Hour + time.Minute) }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newReflectHarness(t)
				beam, prime := h.dobby("beam"), h.dobby("prime")
				h.handOn("alpha", "a-1.md")
				h.handOn("beta", "b-1.md")
				h.step(beam)
				tt.after(h, beam)
				h.step(prime)
				if h.record(prime).Starter != "" || len(h.shuttle.stopped) != 0 {
					t.Errorf("record, strands stopped = %+v, %v; want none in flight and none stopped", h.record(prime), h.shuttle.stopped)
				}
				h.requireNotes(true, "alpha/a-1.md", "beta/b-1.md")
			})
		}
	})
}
