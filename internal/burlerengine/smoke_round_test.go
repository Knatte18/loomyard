// smoke_round_test.go is burlerengine's opt-in live-integration smoke test for one full burler round,
// an A-review then a B-fix, against a real claude in a real tmux pane.
// Its assertions check the round machinery, not review quality.

package burlerengine_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// seedHubStencils populates the stencils directory of hub with every shipped stencil.
// A fixture hub starts with no stencils, and burler reads its prompts from disk at call time,
// so every round on an unseeded hub fails before it reaches a pane.
func seedHubStencils(t *testing.T, hub string) {
	t.Helper()
	baseDir := fabriclayout.StencilsDir(hub)
	if _, err := stencilstore.Reconcile(baseDir, stencils.Registry(), stencilstore.ModeProduction, stencilstore.Source{}); err != nil {
		t.Fatalf("stencilstore.Reconcile(%q) = %v; want nil error", baseDir, err)
	}
}

// knownColors is the fixed vocabulary the toy fixture's chair/table colors are drawn from.
// It is enough to detect whether the fixed target still mentions two distinct colors,
// without parsing the fixer's exact wording.
var knownColors = []string{
	"red", "blue", "green", "yellow", "orange", "purple",
	"black", "white", "brown", "pink", "gray", "grey",
}

// distinctColorsMentioned returns the set of knownColors that appear (case-insensitively) anywhere in text,
// in knownColors order.
func distinctColorsMentioned(text string) []string {
	lower := strings.ToLower(text)
	var found []string
	for _, c := range knownColors {
		if strings.Contains(lower, c) {
			found = append(found, c)
		}
	}
	return found
}

// This test is the caller the Shuttle Provider-Seam Invariant reserves the wiring of the real stack for.
func TestSmokeBurlerRoundToyFixture(t *testing.T) {
	tiergate.Require(t, 3)
	llmkit.Claude(t, "LYM_REED_CLAUDE")

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	tmuxkit.ReleaseOnCleanup(t, h.Path)
	registerReedServer(t, h)
	seedHubStencils(t, h.Location.HubPath)
	t.Chdir(h.PrimeWorktree())
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.Execute(reedcli.Command(), &buf, []string{"down"})
	})

	// The session must be up before a strand can bind to a pane.
	var reedOut bytes.Buffer
	if code := clihelp.Execute(reedcli.Command(), &reedOut, []string{"up"}); code != 0 {
		t.Fatalf("reed up = %d; want 0, output: %s", code, reedOut.String())
	}

	// The chair/table color mismatch is unambiguous,
	// and it is the only thing a BLOCKING finding can legitimately be about here.
	targetPath := filepath.Join(h.PrimeWorktree(), "chair-table.txt")
	original := "In this small room there is a chair and a table. The chair is painted a " +
		"bright red color. The table is painted a deep blue color. Nothing else in " +
		"the room is described.\n"
	if err := os.WriteFile(targetPath, []byte(original), 0o644); err != nil {
		t.Fatalf("write toy target file: %v", err)
	}

	reviewPath := filepath.Join(h.PrimeWorktree(), "burler-smoke-review.md")
	fixerReportPath := filepath.Join(h.PrimeWorktree(), "burler-smoke-fixer-report.md")

	profile := burlerengine.Profile{
		Target: burlerengine.FileSet{
			Paths: []string{targetPath},
		},
		Fasit: burlerengine.FileSet{
			// The rule is the source of truth here;
			// no separate fasit file is needed for a toy this small.
			Instructions: "the chair's color must match the table's color",
		},
		Rubric: "BLOCKING: the chair's color and the table's color, as described in the " +
			"target text, do not match.\nAPPROVED: the chair's color and the table's " +
			"color match; note anything else as a non-blocking MEDIUM/LOW/NIT finding.",
		FixScope:        burlerengine.FixScopeOverlay,
		ToolUse:         false,
		ReviewPath:      reviewPath,
		FixerReportPath: fixerReportPath,
	}

	// burlerengine never imports claudeengine itself, but this test is the caller and may.
	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("load reed config: %v", err)
	}
	shuttleCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "shuttle")
	if err != nil {
		t.Fatalf("load shuttle config: %v", err)
	}
	reedGeom, err := hubgeom.ReedGeometry(h.Location)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	reedEngine := reedengine.New(reedCfg, reedGeom, shuttleengines.EnvScrub())
	runner := shuttleengine.NewRunner(reedEngine, shuttlefake.EngineSet(claudeengine.NewFromConfig(shuttleCfg, fabricengine.ConfigDirs(h.Location))), reedGeom.AnchorPath, reedGeom.WorktreeRoot, shuttleCfg)
	burlerGeom, err := hubgeom.BurlerGeometry(h.Location)
	if err != nil {
		t.Fatalf("burler geometry: %v", err)
	}
	// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
	burlerGeom.DefaultEngine = "claude"
	engine := burlerengine.New(seatengine.RunnerShuttle(runner), burlerGeom, lenses.Config{}, fabriclayout.StencilsDir(h.Location.HubPath), "", nil)

	opts := burlerengine.RunOpts{Timeout: 5 * time.Minute}
	review, err := engine.Review(profile, opts)
	if err != nil {
		t.Fatalf("burler review: %v", err)
	}
	if review.Outcome != shuttleengine.OutcomeDone {
		t.Fatalf("review outcome = %q; want %q; reviewer message: %q", review.Outcome, shuttleengine.OutcomeDone, review.Review.LastAssistantMessage)
	}
	if review.Verdict != burlerengine.VerdictBlocking {
		t.Fatalf("review verdict = %q; want %q (the toy fixture's color mismatch is unambiguous)", review.Verdict, burlerengine.VerdictBlocking)
	}
	if len(review.Findings) == 0 {
		t.Errorf("review verdict is BLOCKING but Findings is empty; want at least one recorded finding")
	}

	fix, err := engine.Fix(profile, opts, review.Digest)
	if err != nil {
		t.Fatalf("burler fix: %v", err)
	}
	if fix.Outcome != shuttleengine.OutcomeDone {
		t.Fatalf("fix outcome = %q; want %q; fixer message: %q", fix.Outcome, shuttleengine.OutcomeDone, fix.Fix.LastAssistantMessage)
	}

	fixed, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read fixed target file: %v", err)
	}
	if string(fixed) == original {
		t.Errorf("target file content is unchanged after a BLOCKING round; want the chair/table color mismatch fixed")
	}
	if colors := distinctColorsMentioned(string(fixed)); len(colors) >= 2 {
		t.Errorf("fixed target file still mentions distinct colors %v; want the chair's and table's colors to match", colors)
	}

	fixerReport, err := os.ReadFile(fixerReportPath)
	if err != nil {
		t.Fatalf("read fixer report: %v", err)
	}
	if strings.TrimSpace(string(fixerReport)) == "" {
		t.Errorf("fixer report is empty; want a non-empty account of what was fixed")
	}
}

// registerReedServer starts a hermetic server on the hub's reed socket key and kills it at the test's cleanup.
// Call it before the test's first reed boot, so the boot finds that server.
func registerReedServer(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("load reed config: %v", err)
	}
	tmuxkit.KillOnCleanup(t, reedCfg.Tmux, reedengine.ServerName(h.Path))
}
