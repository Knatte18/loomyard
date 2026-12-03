//go:build linux

// namerepair_integration_test.go proves against a real tmux server what name repair does to a real pane and client.
// A drifted session name gets its rename pasted into an idle pane, and an active operator's pane gets nothing.
// It also pins how the watch loop's waits follow the passes over a real pane.
// The namer is a fakeNamer, since the provider's own session store is not tmux.

package reedengine

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newRepairEngine binds an engine to a fresh session on the shared server and persists one strand bound to a new pane.
// It returns the engine and the pane's id.
func newRepairEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	e := newSharedServerEngine(t)
	paneID := strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())))
	if err := e.tmux.run("select-pane", "-t", paneID, "-T", repairStrandName); err != nil {
		t.Fatalf("select-pane -T: %v", err)
	}
	strand := repairStrand("g1", repairStrandName, paneID, "sess-1")
	if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{strand}}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	return e, paneID
}

// TestRepairNames_OnRealPanes pins what one repair pass does to a strand's real pane.
// A busy pane and a name without drift get no paste.
// A drifted session name gets one paste of the namer's rename text into an idle pane with no active operator.
// Once a client is attached to the pane and active, the next pass pastes nothing.
// The steps run in order on one session, so the subtests do not run in parallel.
func TestRepairNames_OnRealPanes(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e, paneID := newRepairEngine(t)
	fake := recordTmuxCalls(t, e)
	namer := &fakeNamer{drift: true, idle: true}
	namers := map[string]SessionNamer{"": namer}
	wantPastes := []string{"/rename " + repairStrandName}
	assertPastes := func(t *testing.T) {
		t.Helper()
		if got := fake.StdinFor("load-buffer"); !reflect.DeepEqual(got, wantPastes) {
			t.Errorf("pasted texts = %q, want %q", got, wantPastes)
		}
		if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", paneID, "#{pane_title}")); got != repairStrandName {
			t.Errorf("pane title = %q after the pass, want %q", got, repairStrandName)
		}
	}

	for _, tt := range []struct {
		name  string
		namer fakeNamer
	}{
		{"BusyPaneTypesNothing", fakeNamer{drift: true, idle: false}},
		{"NoDriftTypesNothing", fakeNamer{drift: false, idle: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repaired, err := e.repairNames(map[string]SessionNamer{"": &tt.namer})
			if err != nil {
				t.Fatalf("repairNames: %v", err)
			}
			if repaired {
				t.Error("repairNames repaired = true, want false")
			}
			if got := fake.StdinFor("load-buffer"); len(got) != 0 {
				t.Errorf("pasted texts = %q, want none", got)
			}
		})
	}

	t.Run("RenamedOnIdlePane", func(t *testing.T) {
		repaired, err := e.repairNames(namers)
		if err != nil {
			t.Fatalf("repairNames: %v", err)
		}
		if !repaired {
			t.Error("repairNames repaired = false, want true")
		}
		if want := [][3]string{{"sess-1", e.geom.PaneCwd, repairStrandName}}; !reflect.DeepEqual(namer.queries, want) {
			t.Errorf("drift queries = %v, want %v", namer.queries, want)
		}
		assertPastes(t)
	})

	t.Run("ActiveOperatorTypesNothing", func(t *testing.T) {
		if err := e.tmux.run("select-pane", "-t", paneID); err != nil {
			t.Fatalf("select-pane: %v", err)
		}
		// A client active within the quiet window holds the rename; the window outlasts any slow test run.
		e.cfg.OperatorQuietS = 3600
		attachOneClientPerSession(t, e, e.SessionName())

		repaired, err := e.repairNames(namers)
		if err != nil {
			t.Fatalf("repairNames: %v", err)
		}
		if repaired {
			t.Error("repairNames repaired = true beside an active operator, want false")
		}
		assertPastes(t)
	})
}

// TestWatchNames_RepairedAnswerChoosesTheNextWait pins that waits climb to the ceiling while no pass repairs anything.
// After a pass that repairs a title, they return to the base wait.
func TestWatchNames_RepairedAnswerChoosesTheNextWait(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e, paneID := newRepairEngine(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var waits []time.Duration
	timing := nameRepairTiming{
		Base:    time.Second,
		Ceiling: 4 * time.Second,
		After: func(d time.Duration) <-chan time.Time {
			waits = append(waits, d)
			switch len(waits) {
			case 4:
				if err := e.tmux.run("select-pane", "-t", paneID, "-T", "claude"); err != nil {
					t.Errorf("select-pane -T: %v", err)
				}
			case 5:
				cancel()
				return nil
			}
			fired := make(chan time.Time, 1)
			fired <- time.Time{}
			return fired
		},
	}

	if err := e.watchNames(ctx, nil, timing); !errors.Is(err, context.Canceled) {
		t.Fatalf("watchNames = %v, want context.Canceled", err)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second, time.Second}
	if !reflect.DeepEqual(waits, want) {
		t.Errorf("waits = %v, want %v", waits, want)
	}
	if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", paneID, "#{pane_title}")); got != repairStrandName {
		t.Errorf("pane title = %q after the repairing pass, want %q", got, repairStrandName)
	}
}
