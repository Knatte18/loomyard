// halt_test.go covers loom's halt friction: the halt note, loomAfterStep under step and loomPostRun under run.
// Every test is untagged Tier 1.
// The reflection agent is a shedfake.Shuttle, which also stands in for its `lym selfreport create` filing.
// So nothing spawns an agent or files an issue.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/frictionengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// haltFixture holds a loomCLI with Tier 2 on, seeded stencils and a shuttle answering done.
type haltFixture struct {
	c           *loomCLI
	shuttle     *shedfake.Shuttle
	frictionDir string
	// commitStatus is the shed's CommitStatus seam;
	// nil leaves it unset.
	commitStatus func(producer, state string) error
}

func newHaltFixture(t *testing.T) *haltFixture {
	t.Helper()

	root := t.TempDir()
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	frictionDir := filepath.Join(root, "friction")
	if err := os.MkdirAll(frictionDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", frictionDir, err)
	}

	loc := locationkit.Location(root, "pair", ".")
	// The handoff voucher keeps its lock file in this directory too.
	for _, dir := range []string{filepath.Dir(loomengine.LoomFrictionArchivePrefix(loc)), filepath.Dir(loomengine.LoomHandoffVoucherLock(loc))} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}

	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	c := &loomCLI{
		location:    loc,
		frictionDir: frictionDir,
		cfg:         loomengine.Config{Friction: loomengine.FrictionConfig{Model: "claude:sonnet[effort=high]", TimeoutMin: 1}},
		runDeps:     websterengine.RunDeps{Geom: websterengine.Geometry{StencilsDir: stencilsDir}},
		shedPaths: shedbuild.ShedPaths{
			LockPath:       filepath.Join(root, "run.lock"),
			StatusPath:     filepath.Join(root, "status.json"),
			StatusLockPath: filepath.Join(root, "status.json.lock"),
		},
		reflectionShuttle: shuttle,
	}
	return &haltFixture{c: c, shuttle: shuttle, frictionDir: frictionDir}
}

// seedStatus seeds the status file and sets its producer, state and error.
func (f *haltFixture) seedStatus(t *testing.T, producer string, st shedengine.State, errText string) {
	t.Helper()

	p := f.c.shedPaths
	if err := loomshed.Seed(p.StatusPath, p.StatusLockPath, "pair", "main"); err != nil {
		t.Fatalf("Seed() = %v; want nil", err)
	}
	err := state.UpdateJSON[shedengine.Status](p.StatusPath, p.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
		cur.CurrentProducer = producer
		cur.State = st
		cur.Error = errText
		return cur, nil
	})
	if err != nil {
		t.Fatalf("UpdateJSON() = %v; want nil", err)
	}
}

// notes returns the markdown files in the friction directory.
func (f *haltFixture) notes(t *testing.T) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(f.frictionDir, "*.md"))
	if err != nil {
		t.Fatalf("Glob() = %v; want nil", err)
	}
	return matches
}

func (f *haltFixture) requireNoNotesNoSpawn(t *testing.T) {
	t.Helper()

	if got := f.notes(t); len(got) != 0 {
		t.Errorf("friction directory holds %v; want no notes", got)
	}
	if len(f.shuttle.Specs) != 0 {
		t.Errorf("reflection shuttle ran %d times; want 0", len(f.shuttle.Specs))
	}
}

func readNote(t *testing.T, path string) string {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) = %v; want nil", path, err)
	}
	return string(b)
}

func TestWriteHaltNote_NamesAnomalyProducerReasonAndHistory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	history := []shedengine.HistoryEntry{
		{Producer: "Preflight", Outcome: shedengine.Done, At: "2026-01-01T00:00:00Z"},
		{Producer: loomshed.NameWeave, Outcome: shedengine.Stuck, At: "2026-01-01T00:00:01Z", RoutedTo: "Plan-Write"},
	}
	historyRows := []string{
		"- Preflight / " + string(shedengine.Done) + " / 2026-01-01T00:00:00Z\n",
		"- " + loomshed.NameWeave + " / " + string(shedengine.Stuck) + " / 2026-01-01T00:00:01Z / routed to Plan-Write\n",
	}
	tests := []struct {
		name     string
		state    shedengine.State
		reason   string
		history  []shedengine.HistoryEntry
		wantKind loomengine.AnomalyKind
		want     []string
	}{
		{
			name:     "BudgetPrefixedBlocked",
			state:    shedengine.StateBlocked,
			reason:   shedengine.ReasonBounceBudgetExhausted + " for Plan-Write",
			history:  history,
			wantKind: loomengine.AnomalyBudgetExhausted,
			want:     historyRows,
		},
		{
			name:     "OtherBlocked",
			state:    shedengine.StateBlocked,
			reason:   "webster stuck on batch 3",
			history:  history,
			wantKind: loomengine.AnomalyEscalation,
			want:     historyRows,
		},
		{
			name:     "Failed",
			state:    shedengine.StateFailed,
			reason:   "producer exploded",
			history:  history,
			wantKind: loomengine.AnomalyProducerFailure,
			want:     historyRows,
		},
		{
			name:   "RepeatedStuckRowShowsRepeatsAndLastTime",
			state:  shedengine.StateBlocked,
			reason: "finalize stuck again",
			history: []shedengine.HistoryEntry{
				{Producer: "Finalize", Outcome: shedengine.Stuck, At: "2026-01-01T00:00:00Z", Repeats: 2, LastAt: "2026-01-01T00:11:00Z"},
			},
			wantKind: loomengine.AnomalyEscalation,
			want:     []string{"- Finalize / " + string(shedengine.Stuck) + " / 2026-01-01T00:00:00Z / repeats 2, last at 2026-01-01T00:11:00Z\n"},
		},
		{
			name:     "NoHistory",
			state:    shedengine.StateBlocked,
			reason:   "stuck before any row finished",
			wantKind: loomengine.AnomalyEscalation,
			want:     []string{"no history entries", "history_entries: 0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			n := haltNote{Producer: loomshed.NameWeave, State: tt.state, Reason: tt.reason, History: tt.history, TraceFile: "/logs/trace.log"}
			if err := writeHaltNote(dir, n); err != nil {
				t.Fatalf("writeHaltNote() = %v; want nil", err)
			}

			notes, err := filepath.Glob(filepath.Join(dir, "*.md"))
			if err != nil || len(notes) != 1 || filepath.Base(notes[0]) != "loom-halt.md" {
				t.Fatalf("friction directory holds %v (glob error %v); want exactly loom-halt.md", notes, err)
			}
			got := readNote(t, notes[0])
			want := append([]string{
				"anomaly: " + string(tt.wantKind),
				"producer: " + loomshed.NameWeave,
				"state: " + string(tt.state),
				tt.reason,
				"trace_file: /logs/trace.log",
			}, tt.want...)
			for _, w := range want {
				if !strings.Contains(got, w) {
					t.Errorf("halt note %q does not contain %q", got, w)
				}
			}
			if strings.Contains(got, "parent fabric status") {
				t.Errorf("halt note %q carries a parent fabric status section; want none", got)
			}
		})
	}
}

func TestWriteHaltNote_EmptyDirectoryWritesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	if err := writeHaltNote("", haltNote{Producer: "p", State: shedengine.StateBlocked}); err != nil {
		t.Errorf("writeHaltNote(\"\") = %v; want nil", err)
	}
}

// TestLoomAfterStep_WritesNothing asserts that each state skips reflection:
// a busy shed, a stale failed status carrying a different error, and an awaiting or paused hand-off.
// No halt note is written and no reflection spawns.
func TestLoomAfterStep_WritesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		res  shedengine.StepResult
		err  error
	}{
		{name: "Busy", err: fmt.Errorf("%w: lock", shedengine.ErrShedBusy)},
		{name: "StaleFailedWithADifferentError", err: errors.New("a newer failure")},
		{name: "Awaiting", res: shedengine.StepResult{State: shedengine.StateAwaiting, Reason: "hand-off"}},
		{name: "Paused", res: shedengine.StepResult{State: shedengine.StatePaused, Reason: "hand-off"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newHaltFixture(t)
			f.seedStatus(t, loomshed.NameWeave, shedengine.StateFailed, "an older failure")

			if got := f.c.loomAfterStep(context.Background(), tt.res, tt.err); got != frictionengine.StatusSkipped {
				t.Errorf("loomAfterStep() = %q; want %q", got, frictionengine.StatusSkipped)
			}
			f.requireNoNotesNoSpawn(t)
		})
	}
}

func TestLoomAfterStep_Done_ReportsTheRowStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	f := newHaltFixture(t)
	done := shedengine.StepResult{State: shedengine.StateDone}

	f.c.rowFrictionStatus = frictionengine.StatusFailed
	if got := f.c.loomAfterStep(context.Background(), done, nil); got != frictionengine.StatusFailed {
		t.Errorf("loomAfterStep() = %q; want %q", got, frictionengine.StatusFailed)
	}

	f.c.rowFrictionStatus = ""
	if got := f.c.loomAfterStep(context.Background(), done, nil); got != frictionengine.StatusSkipped {
		t.Errorf("loomAfterStep() with no row run = %q; want %q", got, frictionengine.StatusSkipped)
	}
	f.requireNoNotesNoSpawn(t)
}

func TestLoomAfterStep_UnwritableFrictionDirectory_StillReturnsAStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	f := newHaltFixture(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("a file, not a directory"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", blocker, err)
	}
	f.c.frictionDir = filepath.Join(blocker, "friction")

	res := shedengine.StepResult{Producer: loomshed.NameWeave, State: shedengine.StateBlocked, Reason: shedengine.ReasonBounceBudgetExhausted}
	if got := f.c.loomAfterStep(context.Background(), res, nil); got == "" {
		t.Error("loomAfterStep() = \"\"; want a status")
	}
}

func TestLoomPostRun_HaltNotes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("BlockedWritesTheNoteAndSpawnsNoReflection", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			reason string
			// wantAnomaly is the anomaly kind the note carries; empty skips the check.
			wantAnomaly loomengine.AnomalyKind
		}{
			{"BudgetExhausted", shedengine.ReasonBounceBudgetExhausted + ": Plan-Write", ""},
			{"Escalation", "stuck", loomengine.AnomalyEscalation},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				f := newHaltFixture(t)
				res := shedengine.Result{Outcome: shedengine.RunBlocked, HaltedProducer: loomshed.NameWeave, Reason: tt.reason, History: make([]shedengine.HistoryEntry, 2)}

				if got := f.c.loomPostRun(context.Background(), res, nil)["friction"]; got != frictionengine.StatusSkipped {
					t.Fatalf("friction = %v; want %q", got, frictionengine.StatusSkipped)
				}
				if len(f.shuttle.Specs) != 0 {
					t.Errorf("reflection shuttle ran %d times; want 0", len(f.shuttle.Specs))
				}
				note := readNote(t, filepath.Join(f.frictionDir, "loom-halt.md"))
				if tt.wantAnomaly != "" && !strings.Contains(note, "anomaly: "+string(tt.wantAnomaly)) {
					t.Errorf("loom-halt.md = %q; want it to carry the %s anomaly", note, tt.wantAnomaly)
				}
			})
		}
	})

	t.Run("FailedRunError", func(t *testing.T) {
		t.Parallel()

		f := newHaltFixture(t)
		f.seedStatus(t, loomshed.NameWeave, shedengine.StateFailed, "producer exploded")

		if got := f.c.loomPostRun(context.Background(), shedengine.Result{}, errors.New("producer exploded"))["friction"]; got != frictionengine.StatusSkipped {
			t.Fatalf("friction = %v; want %q", got, frictionengine.StatusSkipped)
		}
		if len(f.shuttle.Specs) != 0 {
			t.Errorf("reflection shuttle ran %d times; want 0", len(f.shuttle.Specs))
		}
		readNote(t, filepath.Join(f.frictionDir, "loom-halt.md"))
	})

	t.Run("OtherRunErrorSkips", func(t *testing.T) {
		t.Parallel()

		f := newHaltFixture(t)
		f.seedStatus(t, loomshed.NameWeave, shedengine.StateFailed, "an older failure")

		if got := f.c.loomPostRun(context.Background(), shedengine.Result{}, errors.New("a newer failure"))["friction"]; got != frictionengine.StatusSkipped {
			t.Errorf("friction = %v; want %q", got, frictionengine.StatusSkipped)
		}
		f.requireNoNotesNoSpawn(t)
	})

	t.Run("Awaiting", func(t *testing.T) {
		t.Parallel()

		f := newHaltFixture(t)
		res := shedengine.Result{Outcome: shedengine.RunAwaiting, HaltedProducer: loomshed.NameCodeBouncer, Reason: "circling"}

		if got := f.c.loomPostRun(context.Background(), res, nil)["friction"]; got != frictionengine.StatusSkipped {
			t.Errorf("friction = %v; want %q", got, frictionengine.StatusSkipped)
		}
		f.requireNoNotesNoSpawn(t)
	})

	t.Run("NetworkStop", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name       string
			class      shedengine.TransientClass
			driverHeld bool
			wantNote   bool
		}{
			{name: "GitTransportUnderADriverWritesNoNote", class: shedengine.TransientGitTransport, driverHeld: true},
			{name: "GitHubAPIUnderADriverWritesNoNote", class: shedengine.TransientGitHubAPI, driverHeld: true},
			{name: "GitTransportWithNoDriverWritesTheTransientNote", class: shedengine.TransientGitTransport, wantNote: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				f := newHaltFixture(t)
				f.seedStatus(t, loomshed.NameWeave, shedengine.StateFailed, "fetch failed")
				p := f.c.shedPaths
				err := state.UpdateJSON[shedengine.Status](p.StatusPath, p.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
					cur.Transient = string(tt.class)
					return cur, nil
				})
				if err != nil {
					t.Fatalf("UpdateJSON() = %v; want nil", err)
				}
				if tt.driverHeld {
					f.holdDriverLock(t)
				}

				f.c.loomPostRun(context.Background(), shedengine.Result{}, errors.New("fetch failed"))

				if !tt.wantNote {
					f.requireNoNotesNoSpawn(t)
					return
				}
				if note := readNote(t, filepath.Join(f.frictionDir, "loom-halt.md")); !strings.Contains(note, "anomaly: transient-stop\n") {
					t.Errorf("loom-halt.md = %q; want the transient-stop anomaly", note)
				}
			})
		}
	})
}

// holdDriverLock takes the run's Go-driver lock for the test's length, as a live driver does.
func (f *haltFixture) holdDriverLock(t *testing.T) {
	t.Helper()

	lockPath := shedrun.DriverLock(f.c.location, f.c.runID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(lockPath), err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%q) acquired %t, error %v; want the lock taken", lockPath, acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

func TestLoomStatusExtras(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	f := newHaltFixture(t)
	f.holdDriverLock(t)
	extras, err := f.c.loomStatusExtras(shedengine.Status{})
	if err != nil {
		t.Fatalf("loomStatusExtras() error = %v; want nil", err)
	}
	if got, found := extras["waiting"]; found {
		t.Errorf("waiting with no record = %v; want the key absent", got)
	}

	want := sheddriver.DriveWait{Producer: loomshed.NameWeave, Class: string(shedengine.TransientGitTransport), Since: time.Date(2026, 10, 25, 11, 0, 0, 0, time.UTC)}
	recordPath := shedrun.DriveWaitRecord(f.c.location, f.c.runID)
	if err := state.WriteJSON(recordPath, recordPath+".lock", want); err != nil {
		t.Fatalf("WriteJSON(%q) = %v; want nil", recordPath, err)
	}
	extras, err = f.c.loomStatusExtras(shedengine.Status{})
	if err != nil {
		t.Fatalf("loomStatusExtras() error = %v; want nil", err)
	}
	if got := extras["waiting"]; got != want {
		t.Errorf("waiting under a held driver lock = %+v; want %+v", got, want)
	}
}

// funcProducer adapts a func to shedengine.ShedProducer.
type funcProducer func(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error)

func (fn funcProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return fn(ctx)
}

// stepEnvelopeOver drives the generic step body over f.c.specFor("step") with PreStep cleared.
// BuildShed is replaced by a one-row shed whose Weave producer is p.
func (f *haltFixture) stepEnvelopeOver(t *testing.T, p shedengine.ShedProducer) (map[string]any, int) {
	t.Helper()

	f.seedStatus(t, loomshed.NameWeave, shedengine.StateRunning, "")
	return f.stepOver(t, nil, []shedengine.ProducerDef{{Name: loomshed.NameWeave, Producer: p}})
}

// stepOver drives the generic step body over f.c.specFor("step") against the status file as it stands.
// It sets PreStep to preStep (nil clears it) and replaces BuildShed with a shed over producers.
func (f *haltFixture) stepOver(t *testing.T, preStep func(context.Context) (string, error), producers []shedengine.ProducerDef) (map[string]any, int) {
	t.Helper()

	spec := f.c.specFor("step")
	spec.Hooks.PreStep = preStep
	spec.BuildShed = func() (*shedengine.Shed, error) {
		return &shedengine.Shed{
			Producers:      producers,
			StatusPath:     f.c.shedPaths.StatusPath,
			LockPath:       f.c.shedPaths.LockPath,
			StatusLockPath: f.c.shedPaths.StatusLockPath,
			CommitStatus:   f.commitStatus,
		}, nil
	}
	f.c.spec = &spec

	var cmd *cobra.Command
	for _, v := range shedverbs.Verbs(loomVerbTexts, &spec) {
		if v.Name() == "step" {
			cmd = v
		}
	}
	var out bytes.Buffer
	code := clihelp.Execute(cmd, &out, nil)

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var envelope map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &envelope); err != nil {
		t.Fatalf("decode envelope %q = %v; want nil", out.String(), err)
	}
	return envelope, code
}

// TestStep_EscalationHaltSkipsReflectionAndKeepsBothNotes drives step through the escalation arm.
// A producer returns Stuck on a row with no OnStuck.
func TestStep_EscalationHaltSkipsReflectionAndKeepsBothNotes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	f := newHaltFixture(t)
	refuse := funcProducer(func(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
		err := websterengine.WriteRefusalNote(f.frictionDir, websterengine.RefusalNote{
			Verb:    "begin-batch",
			Args:    "03",
			Message: "the plan drifted",
			Fields:  map[string]any{"plan_drifted": true},
		})
		if err != nil {
			t.Errorf("WriteRefusalNote() = %v; want nil", err)
		}
		return shedengine.Stuck, shedengine.OutputPointer{}, nil
	})

	envelope, _ := f.stepEnvelopeOver(t, refuse)

	if envelope["state"] != string(shedengine.StateBlocked) {
		t.Fatalf("envelope state = %v; want %q; envelope = %v", envelope["state"], shedengine.StateBlocked, envelope)
	}
	if envelope["friction"] != frictionengine.StatusSkipped {
		t.Errorf("envelope friction = %v; want %q", envelope["friction"], frictionengine.StatusSkipped)
	}
	if len(f.shuttle.Specs) != 0 {
		t.Errorf("reflection shuttle ran %d times; want 0", len(f.shuttle.Specs))
	}
	if note := readNote(t, filepath.Join(f.frictionDir, "loom-halt.md")); !strings.Contains(note, "anomaly: "+string(loomengine.AnomalyEscalation)) {
		t.Errorf("loom-halt.md = %q; want it to carry the escalation anomaly", note)
	}
	if _, err := os.Stat(filepath.Join(f.frictionDir, "webster-refusal-begin-batch.md")); err != nil {
		t.Errorf("webster refusal note = %v; want it on disk", err)
	}
}

// TestStep_ProducerErrorWritesTheHaltNoteAndNoReflection drives step with a producer that returns an error.
// The error envelope reports friction skipped, the halt note is on disk and no reflection ran.
// The note's anomaly kind is a build skew for a board stencil a newer lym build wrote.
// It is also a build skew for a config refusal of a hub such a build reconciled.
// It is a transient stop for an error marked transient, and a producer failure otherwise.
func TestStep_ProducerErrorWritesTheHaltNoteAndNoReflection(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		err         error
		wantAnomaly string
	}{
		{name: "ProducerFailure", err: errors.New("producer exploded"), wantAnomaly: "anomaly: producer-hard-failure"},
		{
			name: "BoardStencilFromANewerBuild",
			err: fmt.Errorf("shedadapters: Code-Burler-Review (burler-review): round 1 attempt 1b: review: %w",
				&stencilstore.NewerBoardCopyError{Stencil: "burler-assist-consolidation", WrittenBy: "newer", Running: "running"}),
			wantAnomaly: "anomaly: build-skew",
		},
		{
			name: "ConfigRefusalOnAHubANewerBuildReconciled",
			err: fmt.Errorf("shedadapters: Darn-Write (seats): loomshed: verify gate: read the verify command: %w",
				&configengine.NewerBuildError{ReconciledBy: "newer", Running: "running", Err: errors.New(`config key "gate.gates.code-burler-fix": scope "own"`)}),
			wantAnomaly: "anomaly: build-skew",
		},
		{
			name: "GitHubAPIFailureMarkedTransient",
			err: shedengine.MarkTransient(shedengine.TransientGitHubAPI,
				errors.New("landingshed: Finalize: read GitHub's rules for the parent branch: dial tcp: lookup api.github.com: server misbehaving")),
			wantAnomaly: "anomaly: transient-stop",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newHaltFixture(t)
			explode := funcProducer(func(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
				return "", shedengine.OutputPointer{}, tt.err
			})

			envelope, code := f.stepEnvelopeOver(t, explode)

			if code == 0 || envelope["ok"] != false {
				t.Fatalf("exit = %d, envelope = %v; want an error envelope", code, envelope)
			}
			if envelope["friction"] != frictionengine.StatusSkipped {
				t.Errorf("envelope friction = %v; want %q", envelope["friction"], frictionengine.StatusSkipped)
			}
			if len(f.shuttle.Specs) != 0 {
				t.Errorf("reflection shuttle ran %d times; want 0", len(f.shuttle.Specs))
			}
			note := readNote(t, filepath.Join(f.frictionDir, "loom-halt.md"))
			for _, want := range []string{tt.err.Error(), tt.wantAnomaly + "\n"} {
				if !strings.Contains(note, want) {
					t.Errorf("loom-halt.md = %q; want it to contain %q", note, want)
				}
			}
		})
	}
}

// TestLoomAfterInterrupt_WritesTheHaltNoteAndNoReflection asserts the interrupt hook writes the `loom-halt` note.
// The note is an interrupted stop with the cause as reason.
// The envelope reports skipped and the reflection shuttle runs zero times.
// The note records the status file's state after the stop: `failed` when there is none.
// It also keeps any error in that file that the stop did not write.
func TestLoomAfterInterrupt_WritesTheHaltNoteAndNoReflection(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		state      shedengine.State
		unseeded   bool
		errText    string
		want       []string
		wantAbsent string
	}{
		{
			name:       "FailedByTheStop",
			state:      shedengine.StateFailed,
			errText:    "shedverbs: step Plan-Write interrupted (watchdog); way forward: re-run",
			want:       []string{"loom halted failed at Plan-Write", "state: failed"},
			wantAbsent: "status error:",
		},
		{
			name:    "ChildRecordedItsOwnFailure",
			state:   shedengine.StateFailed,
			errText: "fork/exec /usr/bin/git: resource temporarily unavailable",
			want:    []string{"loom halted failed at Plan-Write", "watchdog\nstatus error: fork/exec /usr/bin/git: resource temporarily unavailable"},
		},
		{
			name:       "NoStatusFile_FallsBackToFailed",
			unseeded:   true,
			want:       []string{"loom halted failed at Plan-Write", "state: failed"},
			wantAbsent: "status error:",
		},
		{
			name:  "PausedRunLeftPaused",
			state: shedengine.StatePaused,
			want:  []string{"loom halted paused at Plan-Write", "state: paused"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newHaltFixture(t)
			f.c.runID = "self"
			if !tt.unseeded {
				f.seedStatus(t, "Plan-Write", tt.state, tt.errText)
			}

			got := f.c.specFor("step").Hooks.AfterInterrupt(t.Context(), "Plan-Write", "watchdog", "/logs/child.log")

			if got != frictionengine.StatusSkipped {
				t.Errorf("AfterInterrupt() = %q; want %q", got, frictionengine.StatusSkipped)
			}
			if len(f.shuttle.Specs) != 0 {
				t.Errorf("reflection shuttle ran %d times; want 0", len(f.shuttle.Specs))
			}
			note := readNote(t, filepath.Join(f.frictionDir, "loom-halt.md"))
			for _, want := range append(tt.want, "anomaly: "+string(loomengine.AnomalyInterrupted), "watchdog", "trace_file: /logs/child.log") {
				if !strings.Contains(note, want) {
					t.Errorf("halt note %q does not contain %q", note, want)
				}
			}
			if tt.wantAbsent != "" && strings.Contains(note, tt.wantAbsent) {
				t.Errorf("halt note %q contains %q", note, tt.wantAbsent)
			}
		})
	}
}

var doneProducer = funcProducer(func(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return shedengine.Done, shedengine.OutputPointer{}, nil
})

// handoffSteps runs two generic steps over a shed whose first row returns Done and leaves the run running.
// The status is seeded once, and PreStep takes the entry observation as the real hook does.
// beforeSecond runs between the two steps.
func (f *haltFixture) handoffSteps(t *testing.T, beforeSecond func()) {
	t.Helper()

	producers := []shedengine.ProducerDef{
		{Name: "Row-A", Producer: doneProducer, OnDone: "Row-B"},
		{Name: "Row-B", Producer: doneProducer},
	}
	preStep := func(context.Context) (string, error) {
		f.c.noteCrashResumeAtEntry("step")
		return "", nil
	}

	f.seedStatus(t, "Row-A", shedengine.StateRunning, "")
	f.stepOver(t, preStep, producers)
	beforeSecond()
	f.stepOver(t, preStep, producers)
}

func TestStep_CrashResumeNoteFollowsTheHandoffVoucher(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	removeVoucher := func(t *testing.T, f *haltFixture) {
		if err := os.Remove(loomengine.LoomHandoffVoucher(f.c.location)); err != nil {
			t.Fatalf("Remove(handoff voucher) = %v; want nil", err)
		}
	}
	// longHistory removes the voucher and appends seven entries to the persisted history.
	// This leaves the observed history with more than five entries.
	longHistory := func(t *testing.T, f *haltFixture) {
		removeVoucher(t, f)
		p := f.c.shedPaths
		err := state.UpdateJSON[shedengine.Status](p.StatusPath, p.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
			for i := 0; i < 7; i++ {
				cur.History = append(cur.History, shedengine.HistoryEntry{Producer: fmt.Sprintf("Extra-%d", i), Outcome: shedengine.Done, At: "2026-01-01T00:00:00Z"})
			}
			return cur, nil
		})
		if err != nil {
			t.Fatalf("UpdateJSON(append history) = %v; want nil", err)
		}
	}
	// differentVoucher replaces the voucher with one recording another history length and state.
	differentVoucher := func(t *testing.T, f *haltFixture) {
		recordHandoffVoucher(loomengine.LoomHandoffVoucher(f.c.location), loomengine.LoomHandoffVoucherLock(f.c.location), 9, shedengine.StateBlocked)
	}

	tests := []struct {
		name string
		// beforeSecond runs between the two steps.
		beforeSecond func(t *testing.T, f *haltFixture)
		// failCommit makes the first step's status commit fail after Row-A's done transition is on disk,
		// so that step returns an error having completed.
		failCommit bool
		// wantInNote is the set of substrings the crash-resume note carries;
		// nil means no note is written.
		wantInNote []string
	}{
		{name: "MarkerKept"},
		{name: "StepErrorAfterPersistKeepsMarker", failCommit: true},
		{
			name:         "MarkerRemoved",
			beforeSecond: removeVoucher,
			wantInNote:   []string{"history_entries: 1", "run_lock_held: false", "voucher: none"},
		},
		{
			name:         "DifferentVoucherNamesBothReadings",
			beforeSecond: differentVoucher,
			wantInNote:   []string{"history_entries: 1", "state: running", "voucher_history_entries: 9", "voucher_state: blocked"},
		},
		{
			name:         "LongHistoryListsEveryEntry",
			beforeSecond: longHistory,
			wantInNote:   []string{"history_entries: 8", "- Row-A / done / ", "- Extra-0 / done / ", "- Extra-1 / done / ", "- Extra-2 / done / ", "- Extra-3 / done / ", "- Extra-4 / done / ", "- Extra-5 / done / ", "- Extra-6 / done / "},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newHaltFixture(t)
			if tt.failCommit {
				f.commitStatus = func(producer, st string) error {
					if producer == "Row-B" && st == string(shedengine.StateRunning) {
						return errors.New("index locked by a concurrent git write")
					}
					return nil
				}
			}
			f.handoffSteps(t, func() {
				if tt.beforeSecond != nil {
					tt.beforeSecond(t, f)
				}
			})

			notePath := filepath.Join(f.frictionDir, "loom-crash-resume.md")
			if tt.wantInNote == nil {
				if _, err := os.Stat(notePath); !os.IsNotExist(err) {
					t.Errorf("crash-resume note %q = %v; want none written", notePath, err)
				}
				return
			}
			got := readNote(t, notePath)
			common := []string{"slug: pair", "parent: main", "current_producer: Row-B", "verb: step", "trace_file:"}
			for _, want := range append(common, tt.wantInNote...) {
				if !strings.Contains(got, want) {
					t.Errorf("crash-resume note %q does not contain %q", got, want)
				}
			}
		})
	}
}
