// drivewiring_test.go tests the Park seam that loom hands the shed driver.
// The tests are untagged Tier-1 tests that run over a fake commit in a temp dir.

package loomcli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoomPark covers loom's Park seam.
// A clean commit writes the park marker and returns nil.
// A failing commit still writes the marker and returns nil.
// A marker path whose directory cannot be created returns an error naming it.
func TestLoomPark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		commitErr error
		// blockMarkerDir puts a regular file where the marker's directory would be.
		blockMarkerDir bool
		wantErr        bool
	}{
		{name: "a clean commit writes the marker and returns nil"},
		{name: "a failing commit still writes the marker and returns nil", commitErr: errors.New("disk full")},
		{name: "a marker directory that cannot be created returns an error naming the marker", blockMarkerDir: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			markerPath := filepath.Join(root, "scratch", "driver-parked")
			if tt.blockMarkerDir {
				blocker := filepath.Join(root, "blocker")
				if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
					t.Fatalf("seed the blocking file: %v", err)
				}
				markerPath = filepath.Join(blocker, "driver-parked")
			}
			commit := commitStatusDeps{
				MergeActive: func() (bool, error) { return false, nil },
				Commit:      func(string) (bool, error) { return tt.commitErr == nil, tt.commitErr },
				StartPush:   func() bool { return true },
			}
			const reportPath = "/reports/report-1.md"

			err := loomPark(commit, markerPath)(reportPath)

			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), markerPath) {
					t.Fatalf("park error = %v; want one naming %s", err, markerPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("park error = %v; want nil", err)
			}
			marker, readErr := os.ReadFile(markerPath)
			if readErr != nil || string(marker) != reportPath {
				t.Errorf("park marker = %q, error %v; want the report path %q", marker, readErr, reportPath)
			}
		})
	}
}

// TestLoomArbiterSeam_JudgesFirst covers the arbiter seam loom hands the driver.
// The seam's arbiter-first marking is set.
// It marks the Weave row with any reason.
// It marks a landing row only for an escalate reason and marks no other stop.
func TestLoomArbiterSeam_JudgesFirst(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		producer string
		reason   string
		want     bool
	}{
		{loomshed.NameWeave, "", true},
		{loomshed.NameWeave, "stuck: a batch failed", true},
		{loomshed.NameFinalize, landingshed.EscalateStopPrefix + "the fixer needs a decision", true},
		{loomshed.NameFinalize, landingshed.LandingStopPrefix + "a cap was reached", false},
		{loomshed.NameFinalize, "a plain reason", false},
		{loomshed.NameDarnWrite, landingshed.EscalateStopPrefix + "the fixer needs a decision", false},
		{"", "", false},
	}
	seam := loomArbiterSeam(shedarbiter.Deps{}, "run-1")
	if seam.JudgesFirst == nil {
		t.Fatal("loomArbiterSeam().JudgesFirst = nil; want the arbiter-first marking")
	}
	for _, tt := range tests {
		t.Run(tt.producer+"/"+tt.reason, func(t *testing.T) {
			t.Parallel()
			if got := seam.JudgesFirst(tt.producer, tt.reason); got != tt.want {
				t.Errorf("JudgesFirst(%q, %q) = %v; want %v", tt.producer, tt.reason, got, tt.want)
			}
		})
	}
}

// TestLoomArbiterSeam_BudgetEscalation pins that only a pending escalation of cause budget reads as a budget escalation.
func TestLoomArbiterSeam_BudgetEscalation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pending := func(cause shedadapters.EscalationCause, isPending bool) func(string) (shedadapters.EscalationCause, string, bool, error) {
		return func(string) (shedadapters.EscalationCause, string, bool, error) { return cause, "", isPending, nil }
	}
	tests := []struct {
		name    string
		reading func(string) (shedadapters.EscalationCause, string, bool, error)
		want    bool
	}{
		{name: "a pending budget cause", reading: pending(shedadapters.EscalationBudget, true), want: true},
		{name: "another pending cause", reading: pending(shedadapters.EscalationHardCap, true)},
		{name: "a budget cause that is not pending", reading: pending(shedadapters.EscalationBudget, false)},
		{name: "no pending reader"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			seam := loomArbiterSeam(shedarbiter.Deps{Stop: arbiterstop.Readers{PendingEscalation: tt.reading}}, "run-1")
			if got, err := seam.BudgetEscalation(loomshed.NameWeave); got != tt.want || err != nil {
				t.Errorf("BudgetEscalation() = (%t, %v); want (%t, nil)", got, err, tt.want)
			}
		})
	}
}

// TestLoomArbiterSeam_AwaitsOperator pins that only a marked escalation with no recorded decision awaits the operator,
// and that a marked round whose extra round is open at the run's level goes to the arbiter instead.
func TestLoomArbiterSeam_AwaitsOperator(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reading := func(facts shedadapters.EscalationFacts, found bool) func(string) (shedadapters.EscalationFacts, bool, error) {
		return func(string) (shedadapters.EscalationFacts, bool, error) { return facts, found, nil }
	}
	marked := shedadapters.EscalationFacts{AtHardCap: true, AwaitsOperator: true}
	decided := shedadapters.EscalationFacts{AtHardCap: true, AwaitsOperator: true, Decision: shedadapters.CirclingAccept}
	tests := []struct {
		name    string
		reading func(string) (shedadapters.EscalationFacts, bool, error)
		// autonomy is the run's level, unset reading off.
		autonomy dobbyengine.AutonomyLevel
		want     bool
	}{
		{name: "a marked round with no decision", reading: reading(marked, true), want: true},
		{
			name:     "a marked round at full with an open BLOCKING finding and no grant has its extra round open",
			reading:  reading(shedadapters.EscalationFacts{AtHardCap: true, AwaitsOperator: true, OpenBlocking: []string{"F1"}}, true),
			autonomy: dobbyengine.AutonomyFull,
		},
		{name: "a marked round with a recorded decision", reading: reading(decided, true)},
		{name: "no escalation found", reading: reading(marked, false)},
		{name: "no facts reader"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			readers := arbiterstop.Readers{EscalationFacts: tt.reading}
			if tt.autonomy != "" {
				readers.Autonomy = func() dobbyengine.AutonomyLevel { return tt.autonomy }
			}
			seam := loomArbiterSeam(shedarbiter.Deps{Stop: readers}, "run-1")
			if got, err := seam.AwaitsOperator(loomshed.NameWeave); got != tt.want || err != nil {
				t.Errorf("AwaitsOperator() = (%t, %v); want (%t, nil)", got, err, tt.want)
			}
		})
	}
}

// TestGoDriverSeams_LabelShed covers the Go driver's goto and step seams.
// The goto labels the entry it appends with the shed label.
// The step sets the shed label as the pending label before the loop is spawned.
func TestGoDriverSeams_LabelShed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	statusPath := filepath.Join(root, "status.json")
	statusLockPath := filepath.Join(root, "status.lock")
	if err := state.WriteJSON(statusPath, statusLockPath, shedengine.Status{CurrentProducer: "B", State: shedengine.StateBlocked, History: []shedengine.HistoryEntry{}}); err != nil {
		t.Fatalf("seed status: %v", err)
	}
	spawned := 0
	c := &loomCLI{spec: &shedverbs.Spec{
		StatusPath:     statusPath,
		LockPath:       filepath.Join(root, "run.lock"),
		StatusLockPath: statusLockPath,
		Routing:        shedengine.Routing{Producers: []shedengine.ProducerDef{{Name: "A"}, {Name: "B"}}},
		Loop: shedverbs.LoopSpec{
			LockPath:     filepath.Join(root, "loop.lock"),
			PIDPath:      filepath.Join(root, "loop.pid"),
			EnvelopePath: filepath.Join(root, "loop-envelope.json"),
			Spawn: func([]string) (<-chan struct{}, error) {
				spawned++
				return nil, errors.New("no loop in a test")
			},
		},
	}}
	read := func() shedengine.Status {
		t.Helper()
		st, _, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
		if err != nil {
			t.Fatalf("read status: %v", err)
		}
		return st
	}

	if _, err := c.driverStep(t.Context(), ""); err != nil {
		t.Fatalf("driverStep = _, %v; want the envelope the refused spawn printed", err)
	}
	if st := read(); spawned != 1 || st.PendingBy != shedengine.CallerShed {
		t.Errorf("spawns, PendingBy = %d, %q; want 1, %q", spawned, st.PendingBy, shedengine.CallerShed)
	}

	if err := c.driverGoto(t.Context(), "A"); err != nil {
		t.Fatalf("driverGoto = %v; want nil", err)
	}
	if st := read(); len(st.History) != 1 || st.History[0].By != shedengine.CallerShed || st.PendingBy != "" {
		t.Errorf("History, PendingBy = %+v, %q; want one goto entry by %q and nothing pending", st.History, st.PendingBy, shedengine.CallerShed)
	}
}

// TestDriveEnviron pins that a detached driver drops the strand name of a session of another hub alone.
func TestDriveEnviron(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		environ []string
		runHub  string
		// want is the driver's environment; nil keeps the spawner's own.
		want []string
	}{
		{name: "SessionOfTheRunsHub", environ: []string{"PATH=/usr/bin", "LYM_STRAND_NAME=lyt:some-task:orch"}, runHub: "lyt"},
		{name: "SessionOfAnotherHub", environ: []string{"PATH=/usr/bin", "LYM_STRAND_NAME=ly:runner-task:darn"}, runHub: "lyt",
			want: []string{"PATH=/usr/bin"}},
		{name: "NoStrandName", environ: []string{"PATH=/usr/bin"}, runHub: "lyt"},
		{name: "HubWithNoShortnameRecord", environ: []string{"PATH=/usr/bin", "LYM_STRAND_NAME=ly:runner-task:darn"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := driveEnviron(tt.environ, tt.runHub); !slices.Equal(got, tt.want) {
				t.Errorf("driveEnviron(%q, %q) = %q; want %q", tt.environ, tt.runHub, got, tt.want)
			}
		})
	}
}
