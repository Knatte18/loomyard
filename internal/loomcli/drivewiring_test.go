// drivewiring_test.go tests the seams loom hands the shed driver: park, arbiter, step, goto and whether a batten watches.
// It also tests the environment a detached driver starts with.

package loomcli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

			first, err := os.Stat(markerPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := loomPark(commit, markerPath)(reportPath); err != nil {
				t.Fatalf("park again error = %v; want nil", err)
			}
			if again, err := os.Stat(markerPath); err != nil || os.SameFile(first, again) {
				t.Errorf("the park marker was rewritten in place (%v); want a new file, so no reader sees it blank", err)
			}
		})
	}
}

func TestLoomArbiterSeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	judgesFirst := []struct {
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
	for _, tt := range judgesFirst {
		t.Run("JudgesFirst/"+tt.producer+"/"+tt.reason, func(t *testing.T) {
			t.Parallel()
			if got := seam.JudgesFirst(tt.producer, tt.reason); got != tt.want {
				t.Errorf("JudgesFirst(%q, %q) = %v; want %v", tt.producer, tt.reason, got, tt.want)
			}
		})
	}

	pending := func(cause shedadapters.EscalationCause, isPending bool) func(string) (shedadapters.EscalationCause, string, bool, error) {
		return func(string) (shedadapters.EscalationCause, string, bool, error) { return cause, "", isPending, nil }
	}
	budget := []struct {
		name    string
		reading func(string) (shedadapters.EscalationCause, string, bool, error)
		want    bool
	}{
		{name: "a pending budget cause", reading: pending(shedadapters.EscalationBudget, true), want: true},
		{name: "another pending cause", reading: pending(shedadapters.EscalationHardCap, true)},
		{name: "a budget cause that is not pending", reading: pending(shedadapters.EscalationBudget, false)},
		{name: "no pending reader"},
	}
	for _, tt := range budget {
		t.Run("BudgetEscalation/"+tt.name, func(t *testing.T) {
			t.Parallel()
			seam := loomArbiterSeam(shedarbiter.Deps{Stop: arbiterstop.Readers{PendingEscalation: tt.reading}}, "run-1")
			if got, err := seam.BudgetEscalation(loomshed.NameWeave); got != tt.want || err != nil {
				t.Errorf("BudgetEscalation() = (%t, %v); want (%t, nil)", got, err, tt.want)
			}
		})
	}
}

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

func TestGotoWiring_HandsTheGotoPathsThePRReviewResetHook(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	c := &loomCLI{
		location: &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."},
		runID:    "self",
	}
	// A path with no hook leaves a run moved onto PR-Review keeping its recorded autonomy and session.
	tests := []struct {
		name string
		hook func(target string) error
	}{
		{"the goto spec", c.specFor("goto").GotoAdmitted},
		{"the relaunch request", c.relaunchRequest("run-1", nil).Admitted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.hook == nil {
				t.Errorf("%s carries no Admitted hook; want the PR-Review reset", tt.name)
			}
		})
	}
}

func TestDriverWatched(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	self := strconv.Itoa(os.Getpid())
	start, _ := proc.StartTime(os.Getpid())
	cases := []struct {
		name string
		// content is the marker's content; empty writes no marker.
		content string
		want    bool
	}{
		{"live pid", self + "\n", true},
		{"live pid with a scratch directory and a row name", self + "\n/hub/.lym/batten\nRun-Shed\n", true},
		{"live pid with its start time", self + "\n/hub/.lym/batten\nRun-Shed\n" + start + "\n", true},
		{"a later process under the pid", self + "\n/hub/.lym/batten\nRun-Shed\n1\n", false},
		// A pid beyond any pid_max is never alive.
		{"dead pid", "2147483000\n", false},
		{"garbage", "not a pid\n", false},
		{"absent marker", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			marker := filepath.Join(t.TempDir(), "batten-watched")
			if tc.content != "" {
				if err := os.WriteFile(marker, []byte(tc.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := driverWatched(marker); got != tc.want {
				t.Errorf("driverWatched() = %v; want %v", got, tc.want)
			}
		})
	}
}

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
