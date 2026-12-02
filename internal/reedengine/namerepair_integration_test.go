//go:build linux

// namerepair_integration_test.go proves against a real tmux server that name repair rewrites a drifted pane title.
// It also proves that the repair routes a drifted session name through the namer of the strand's provider tag.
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

// repairStrandName is the full name of the strand the repair fixtures persist.
const repairStrandName = "tc:s:worker"

// repairSpec describes the one strand and pane newRepairEngine builds.
type repairSpec struct {
	// provider is the tag on the strand.
	provider string
	// noSessionID leaves the strand's provider session ID empty, "sess-1" otherwise.
	noSessionID bool
	// title is the pane's title before the pass, the strand's name when empty.
	title string
	// ownWindow gives the pane a window of its own, and otherwise it splits the session's current window.
	ownWindow bool
	// attachClient makes the pane the active one and attaches a client to the session.
	attachClient bool
}

// untagged is the namer map a strand with no provider tag is repaired through.
func untagged(f fakeNamer) map[string]fakeNamer { return map[string]fakeNamer{"": f} }

// newRepairEngine binds an engine to a fresh session on the shared server and persists one strand bound to a new pane.
// It returns the engine and the pane's id.
func newRepairEngine(t *testing.T, spec repairSpec) (*Engine, string) {
	t.Helper()
	e := newSharedServerEngine(t)
	verb := "split-window"
	if spec.ownWindow {
		verb = "new-window"
	}
	paneID := strings.TrimSpace(mustTmuxOutput(t, e, verb, "-d", "-P", "-F", "#{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())))
	title := spec.title
	if title == "" {
		title = repairStrandName
	}
	if err := e.tmux.run("select-pane", "-t", paneID, "-T", title); err != nil {
		t.Fatalf("select-pane -T: %v", err)
	}

	sessionID := "sess-1"
	if spec.noSessionID {
		sessionID = ""
	}
	strand := repairStrand("g1", repairStrandName, paneID, sessionID)
	strand.Provider = spec.provider
	if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{strand}}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	if spec.attachClient {
		if err := e.tmux.run("select-pane", "-t", paneID); err != nil {
			t.Fatalf("select-pane: %v", err)
		}
		// A client active within the quiet window holds the rename; the window outlasts any slow test run.
		e.cfg.OperatorQuietS = 3600
		attachOneClientPerSession(t, e, e.SessionName())
	}
	return e, paneID
}

// livePaneTitle returns the title tmux reports for paneID.
func livePaneTitle(t *testing.T, e *Engine, paneID string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", paneID, "#{pane_title}"))
}

// TestRepairNames_OnRealPanes pins what one repair pass does to a strand's real pane.
// A drifted title is rewritten and a matching one is left alone.
// A drifted session name gets one paste of the namer's rename text for the strand's tag.
// The paste goes into an idle pane with no active operator.
// A strand with no session ID, no namer for its tag or no namers at all gets no session check.
func TestRepairNames_OnRealPanes(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name  string
		spec  repairSpec
		namer map[string]fakeNamer
		// queriedTag is the tag of the namer wantQueries drift queries reach; every other namer gets none.
		queriedTag  string
		wantQueries int
		// wantText is the one text pasted into the pane, and no paste is expected when empty.
		wantText        string
		wantTitleRepair bool
	}{
		{
			name:        "RenamedOnIdlePane",
			namer:       untagged(fakeNamer{drift: true, idle: true}),
			wantQueries: 1,
			wantText:    "/rename tc:s:worker",
		},
		{
			name:        "RenamedInAnOwnWindow",
			spec:        repairSpec{ownWindow: true},
			namer:       untagged(fakeNamer{drift: true, idle: true}),
			wantQueries: 1,
			wantText:    "/rename tc:s:worker",
		},
		{
			name:        "BusyPaneTypesNothing",
			namer:       untagged(fakeNamer{drift: true, idle: false}),
			wantQueries: 1,
		},
		{
			name:        "NoDriftTypesNothing",
			namer:       untagged(fakeNamer{drift: false, idle: true}),
			wantQueries: 1,
		},
		{
			name:        "ActiveOperatorTypesNothing",
			spec:        repairSpec{attachClient: true},
			namer:       untagged(fakeNamer{drift: true, idle: true}),
			wantQueries: 1,
		},
		{
			name: "TaggedStrandRenamedThroughItsTagsNamer",
			spec: repairSpec{provider: "claude"},
			namer: map[string]fakeNamer{
				"claude": {drift: true, idle: true, text: "/claude-rename "},
				"":       {drift: false, idle: true, text: "/empty-rename "},
			},
			queriedTag:  "claude",
			wantQueries: 1,
			wantText:    "/claude-rename tc:s:worker",
		},
		{
			name: "UntaggedStrandRenamedThroughTheEmptyTagsNamer",
			namer: map[string]fakeNamer{
				"claude": {drift: false, idle: true, text: "/claude-rename "},
				"":       {drift: true, idle: true, text: "/empty-rename "},
			},
			wantQueries: 1,
			wantText:    "/empty-rename tc:s:worker",
		},
		{
			name: "StrandWithoutANamerForItsTagGetsTheTitleRepairOnly",
			spec: repairSpec{provider: "codex", title: "codex"},
			namer: map[string]fakeNamer{
				"claude": {drift: true, idle: true},
				"":       {drift: true, idle: true},
			},
			wantTitleRepair: true,
		},
		{
			name: "NoNamersSkipsTheSessionCheck",
		},
		{
			name:  "EmptySessionIDSkipsTheSessionCheck",
			spec:  repairSpec{noSessionID: true},
			namer: untagged(fakeNamer{drift: true, idle: true}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, paneID := newRepairEngine(t, tt.spec)
			fake := recordTmuxCalls(t, e)
			fakes := make(map[string]*fakeNamer, len(tt.namer))
			namers := make(map[string]SessionNamer, len(tt.namer))
			for tag, f := range tt.namer {
				fakes[tag] = &f
				namers[tag] = &f
			}

			repaired, err := e.repairNames(namers)
			if err != nil {
				t.Fatalf("repairNames: %v", err)
			}

			if repaired != (tt.wantTitleRepair || tt.wantText != "") {
				t.Errorf("repairNames repaired = %v, want %v", repaired, tt.wantTitleRepair || tt.wantText != "")
			}
			if got := livePaneTitle(t, e, paneID); got != repairStrandName {
				t.Errorf("pane title = %q after the pass, want %q", got, repairStrandName)
			}
			wantSelects := 0
			if tt.wantTitleRepair {
				wantSelects = 1
			}
			if got := fake.Count("select-pane"); got != wantSelects {
				t.Errorf("select-pane calls = %d, want %d", got, wantSelects)
			}

			wantQuery := [3]string{"sess-1", e.geom.PaneCwd, repairStrandName}
			for tag, f := range fakes {
				wantQueries := 0
				if tag == tt.queriedTag {
					wantQueries = tt.wantQueries
				}
				if len(f.queries) != wantQueries {
					t.Errorf("namer %q drift queries = %v, want %d", tag, f.queries, wantQueries)
				}
				for _, query := range f.queries {
					if query != wantQuery {
						t.Errorf("namer %q drift query = %v, want %v", tag, query, wantQuery)
					}
				}
			}
			if tt.wantQueries == 0 {
				if got := fake.ArgvFor("capture-pane"); len(got) != 0 {
					t.Errorf("capture-pane calls = %v, want none without a drift query", got)
				}
			}

			var wantPastes []string
			if tt.wantText != "" {
				wantPastes = []string{tt.wantText}
			}
			if got := fake.StdinFor("load-buffer"); !reflect.DeepEqual(got, wantPastes) {
				t.Errorf("pasted texts = %q, want %q", got, wantPastes)
			}
		})
	}
}

// TestWatchNames_RepairedAnswerChoosesTheNextWait pins that waits climb to the ceiling while no pass repairs anything.
// After a pass that repairs a title, they return to the base wait.
func TestWatchNames_RepairedAnswerChoosesTheNextWait(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e, paneID := newRepairEngine(t, repairSpec{})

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
	if got := livePaneTitle(t, e, paneID); got != repairStrandName {
		t.Errorf("pane title = %q after the repairing pass, want %q", got, repairStrandName)
	}
}
