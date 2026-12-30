// assist_test.go tables the assistant reviewer's report and end marker paths.
// It also holds the options, engine and scripted shuttle of an assisted round.

package burlerengine

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assistRole is the strand role of the review table's assistant seat.
var assistRole = seatengine.SeatRole(ReviewRolePrefix, AssistSeatName)

// assistOpts returns the RunOpts of an assisted round: a chair on claude and a codex assistant, in round 2b.
func assistOpts() RunOpts {
	return RunOpts{
		Review:        shuttleengine.ModelChoice{Engine: "claude"},
		Assist:        shuttleengine.ModelChoice{Engine: "codex", Model: "gpt-6-luna", Effort: "low"},
		AssistKey:     shuttleengine.ModelKey{Module: "loom", Key: "assist_model"},
		Timeout:       30 * time.Minute,
		AssistTimeout: 7 * time.Minute,
		Round:         "2b",
	}
}

// newAssistEngine wires an Engine to shuttle over a geometry rooted at root whose default engine is claude.
func newAssistEngine(t *testing.T, root string, shuttle *fakeShuttle) *Engine {
	t.Helper()
	geom := Geometry{WorktreeRoot: root, AnchorPath: root, Shortname: "tst", Slug: "slug", DefaultEngine: "claude"}
	return New(shuttle, geom, lenses.Config{}, newTestStencilsDir(t), "", nil)
}

// newAssistShuttle scripts an assisted review round.
// The chair writes an approved review and is held until the assistant has written its report,
// so the assistant's own run ends first.
// assist scripts the assistant, which must end done.
func newAssistShuttle(assist halfScript) *fakeShuttle {
	released := make(chan struct{})
	assist.writes = approvedReview
	assist.beforeReturn = func() { close(released) }
	return &fakeShuttle{
		review: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: approvedReview, hold: released},
		assist: assist,
	}
}

func TestAssistPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	anchor := filepath.Join(string(filepath.Separator), "anchor")
	tests := []struct {
		name       string
		reviewPath string
		token      string
		wantDir    string
		wantBase   string
		// wantMarkerDir is the end marker's directory, the report's when empty.
		wantMarkerDir string
	}{
		{name: "review in a reviewer folder", reviewPath: filepath.Join(anchor, "_lym", "reviews", "code", "round-2", "reviewer", "round-2-review.md"), token: "1", wantDir: filepath.Join(anchor, ".lym", "reviews", "code", "round-2", "reviewer"), wantBase: "round-2-review.attempt-1.assist-assist", wantMarkerDir: filepath.Join(anchor, ".lym", "reviews", "code")},
		{name: "review under _lym", reviewPath: filepath.Join(anchor, "_lym", "discuss", "x", "review.md"), token: "1", wantDir: filepath.Join(anchor, ".lym", "discuss", "x"), wantBase: "review.attempt-1.assist-assist"},
		{name: "retry of the review under _lym", reviewPath: filepath.Join(anchor, "_lym", "discuss", "x", "review.md"), token: "1-retry", wantDir: filepath.Join(anchor, ".lym", "discuss", "x"), wantBase: "review.attempt-1-retry.assist-assist"},
		{name: "review directly in _lym", reviewPath: filepath.Join(anchor, "_lym", "review.md"), token: "2b", wantDir: filepath.Join(anchor, ".lym"), wantBase: "review.attempt-2b.assist-assist"},
		{name: "review outside _lym", reviewPath: filepath.Join(anchor, "elsewhere", "review.md"), token: "1", wantDir: filepath.Join(anchor, ".lym", "burler", "assist"), wantBase: "review.attempt-1.assist-assist"},
		{name: "review beside _lym with a shared prefix", reviewPath: filepath.Join(anchor, "_lym-other", "review.md"), token: "3", wantDir: filepath.Join(anchor, ".lym", "burler", "assist"), wantBase: "review.attempt-3.assist-assist"},
	}
	seen := map[string]string{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, marker := assistPaths(anchor, tt.reviewPath, tt.token, AssistSeatName)
			if want := filepath.Join(tt.wantDir, tt.wantBase+".md"); report != want {
				t.Errorf("assistPaths() report = %q; want %q", report, want)
			}
			markerDir := tt.wantMarkerDir
			if markerDir == "" {
				markerDir = tt.wantDir
			}
			if want := filepath.Join(markerDir, tt.wantBase+".end"); marker != want {
				t.Errorf("assistPaths() marker = %q; want %q", marker, want)
			}
		})
		report, _ := assistPaths(anchor, tt.reviewPath, tt.token, AssistSeatName)
		if other, taken := seen[report]; taken {
			t.Errorf("assistPaths() report %q is the same for %q and %q; want each round and token its own", report, other, tt.name)
		}
		seen[report] = tt.name
	}
}
