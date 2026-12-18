// prompt_test.go tests the composed half prompts: the marker fill, the switched blocks, and where each block lands.
// The happy path fills every marker across the review half's three rendered assets and the fix half's two.
// Each switched block (fix-scope, tool-use, prior-rounds, cluster-rules) renders the branch its Profile field selects.
// It never renders the other branch's phrasing.
// Each block helper's content lands in its own instruction file.
// It does not leak into a seat stencil or a sibling instruction file.
// The fix step's work statement says when and why a fix runs again.

package burlerengine

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Placeholder absolute instruction paths that every compose call in this file passes.
// The compose functions only bake them into the seat stencils' marker values, so they need not exist on disk.
var (
	testReviewFiles = reviewFilesIn("/tmp/review-half")
	testFixFiles    = fixFilesIn("/tmp/fix-half")
)

// testSpecsDir is the placeholder deployed-specs directory that every compose call in this file passes.
// The compose functions only render paths under it.
const testSpecsDir = "/tmp/specs"

// The positions of the rendered instruction files in a halfPrompt's Files.
const (
	reviewExploreFile = iota
	reviewStepFile
	reviewFormatFile
)

const (
	fixFormatFile = iota
	fixStepFile
)

// newComposableProfile builds a minimal Profile in the state validation leaves: every path is resolved and absolute.
// The paths exist on disk, since the compose functions stat the directory annotation.
// The compose functions run only after validation, and the fixture matches that state.
func newComposableProfile(t *testing.T) Profile {
	t.Helper()
	root := t.TempDir()

	targetFile := filepath.Join(root, "target.txt")
	if err := os.WriteFile(targetFile, []byte("target content"), 0o644); err != nil {
		t.Fatalf("WriteFile(target) = %v; want nil", err)
	}
	targetDir := filepath.Join(root, "targetdir")
	if err := os.Mkdir(targetDir, 0o755); err != nil {
		t.Fatalf("Mkdir(targetdir) = %v; want nil", err)
	}
	fasitFile := filepath.Join(root, "fasit.txt")
	if err := os.WriteFile(fasitFile, []byte("fasit content"), 0o644); err != nil {
		t.Fatalf("WriteFile(fasit) = %v; want nil", err)
	}

	return Profile{
		Target:          FileSet{Paths: []string{targetFile, targetDir}},
		Fasit:           FileSet{Paths: []string{fasitFile}},
		Rubric:          "the widget's color must match the housing's color",
		FixScope:        FixScopeSource,
		ToolUse:         false,
		ReviewPath:      filepath.Join(root, "review.md"),
		FixerReportPath: filepath.Join(root, "fixer-report.md"),
	}
}

// composeReview composes p's review half prompt over the placeholder paths, failing the test on error.
func composeReview(t *testing.T, stencilsDir string, p *Profile, patternDirective string) halfPrompt {
	t.Helper()
	prompt, err := composeReviewPrompt(stencilsDir, testSpecsDir, "claude", p, patternDirective, "", "", testReviewFiles)
	if err != nil {
		t.Fatalf("composeReviewPrompt() = %v; want nil error", err)
	}
	return prompt
}

// composeFix composes p's fix half prompt over the placeholder paths, with a review's findings as the work.
// It fails the test on error.
func composeFix(t *testing.T, stencilsDir string, p *Profile, frictionDirective string) halfPrompt {
	t.Helper()
	return composeFixUnder(t, stencilsDir, p, frictionDirective, fixConditions{})
}

// composeFixUnder composes p's fix half prompt as composeFix does, under conditions.
func composeFixUnder(t *testing.T, stencilsDir string, p *Profile, frictionDirective string, conditions fixConditions) halfPrompt {
	t.Helper()
	prompt, err := composeFixPrompt(stencilsDir, testSpecsDir, "claude", p, frictionDirective, fixWork(p.ReviewPath, "", false, FixRerun{}), conditions, testFixFiles)
	if err != nil {
		t.Fatalf("composeFixPrompt() = %v; want nil error", err)
	}
	return prompt
}

// chairPrompt renders the chair seat's prompt of a half's table, filled as the seats engine fills it for parentName.
func chairPrompt(t *testing.T, stencilsDir, parentName string, p *Profile, table seatengine.Table) string {
	t.Helper()
	root := filepath.Dir(p.ReviewPath)
	rendered, err := seatengine.Prompts(
		seatengine.Geometry{WorktreeRoot: root, AnchorPath: root, StencilsDir: stencilsDir, DefaultEngine: "claude", ParentName: parentName, Shortname: "tst", Slug: "task"},
		table,
	)
	if err != nil {
		t.Fatalf("seatengine.Prompts() = %v; want nil error", err)
	}
	return rendered[""]
}

// combinedPrompt joins a half's chair prompt with every instruction file's Content, newline-separated.
// Tests use it as one haystack when a presence or absence check does not care which asset carries the text.
func combinedPrompt(t *testing.T, stencilsDir string, p *Profile, table seatengine.Table, prompt halfPrompt) string {
	t.Helper()
	parts := make([]string, 0, len(prompt.Files)+1)
	parts = append(parts, chairPrompt(t, stencilsDir, "", p, table))
	for _, f := range prompt.Files {
		parts = append(parts, f.Content)
	}
	return strings.Join(parts, "\n")
}

// reviewHalf composes p's review half and returns its prompt with its combined haystack.
func reviewHalf(t *testing.T, stencilsDir string, p *Profile, patternDirective string) (halfPrompt, string) {
	t.Helper()
	prompt := composeReview(t, stencilsDir, p, patternDirective)
	return prompt, combinedPrompt(t, stencilsDir, p, p.reviewTable(RunOpts{}, prompt.Values, nil), prompt)
}

// fixHalf composes p's fix half and returns its prompt with its combined haystack.
func fixHalf(t *testing.T, stencilsDir string, p *Profile, frictionDirective string) (halfPrompt, string) {
	t.Helper()
	prompt := composeFix(t, stencilsDir, p, frictionDirective)
	return prompt, combinedPrompt(t, stencilsDir, p, p.fixTable(RunOpts{}, prompt.Values, nil), prompt)
}

// TestComposePrompt_FocusDirective proves a round's focus file reaches the explore step through its own channel.
// The precedence rule applies, and the file never reaches the review step's prior-rounds block.
// A round without a directive renders no focus text and no marker residue.
// TestFixWork_Rerun proves a fix that runs again tells its fixer so and why.
// It names the earlier session's archived report when there is one; a first fix carries no rerun statement.
func TestFixWork_Rerun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const first = "Fix every finding of the review at `/r/review.md`."
	const check = "The target may already hold that session's changes: check each finding against the target as it stands, keep each change that holds, and write the fixer-report afresh"
	tests := []struct {
		name  string
		rerun FixRerun
		want  string
	}{
		{name: "a first fix", want: first},
		{
			name:  "a rerun over an archived report",
			rerun: FixRerun{Reason: "the round halted: gate closure failed", Report: "/r/round-1-fixer-report-20260816T151326Z.md"},
			want:  first + "\n\nThis fix runs again, not for new work. An earlier fixer session over this review wrote a fixer-report, now set aside as `/r/round-1-fixer-report-20260816T151326Z.md`; the reason: the round halted: gate closure failed. " + check + ", carrying over each of its dispositions that still applies.",
		},
		{
			name:  "a rerun after a session that left no report",
			rerun: FixRerun{Reason: `attempt 1's session ended with outcome "died"`},
			want:  first + "\n\nThis fix runs again, not for new work. An earlier fixer session over this review ended without a fixer-report; the reason: attempt 1's session ended with outcome \"died\". " + check + ".",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fixWork("/r/review.md", "", false, tt.rerun); got != tt.want {
				t.Errorf("fixWork(%+v) = %q; want %q", tt.rerun, got, tt.want)
			}
		})
	}
}

func TestComposePrompt_FocusDirective(t *testing.T) {
	tiergate.Require(t, 0)
	stencilsDir := newTestStencilsDir(t)

	t.Run("directive present", func(t *testing.T) {
		p := newComposableProfile(t)
		p.FocusDirective = filepath.Join(t.TempDir(), "focus.md")
		if err := os.WriteFile(p.FocusDirective, []byte("look at the seam"), 0o644); err != nil {
			t.Fatalf("WriteFile(focus) = %v; want nil", err)
		}

		prompt := composeReview(t, stencilsDir, &p, "")

		requireContains(t, prompt.Files[reviewExploreFile].Content, p.FocusDirective)
		requireNotContains(t, prompt.Files[reviewStepFile].Content, p.FocusDirective)
	})

	t.Run("directive absent", func(t *testing.T) {
		p := newComposableProfile(t)

		got := composeReview(t, stencilsDir, &p, "").Files[reviewExploreFile].Content

		requireNotContains(t, got, "Focus directive for this round")
		if strings.Contains(got, "{{") || strings.Contains(got, "<no value>") {
			t.Errorf("explore step contains marker residue: %q", got)
		}
	})

	// The warning subtests swap the process-global logger output, so none runs in parallel.
	focusWarningLines := func(out string) []string {
		var lines []string
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "{{.focus_directive}}") {
				lines = append(lines, line)
			}
		}
		return lines
	}
	composeCapturing := func(t *testing.T, markerFree, withDirective bool) string {
		t.Helper()
		dir := newTestStencilsDir(t)
		if markerFree {
			stripped := bytes.ReplaceAll(stencils.BurlerStep1Explore, []byte("{{.focus_directive}}"), nil)
			if err := os.WriteFile(filepath.Join(dir, "burler", "burler-step-1-explore.md"), stripped, 0o644); err != nil {
				t.Fatalf("WriteFile(marker-free burler-step-1-explore.md) = %v; want nil", err)
			}
		}
		p := newComposableProfile(t)
		if withDirective {
			p.FocusDirective = filepath.Join(t.TempDir(), "focus.md")
			if err := os.WriteFile(p.FocusDirective, []byte("look at the seam"), 0o644); err != nil {
				t.Fatalf("WriteFile(focus) = %v; want nil", err)
			}
		}
		var buf bytes.Buffer
		logger.SetOutput(&buf)
		t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })
		composeReview(t, dir, &p, "")
		return buf.String()
	}

	t.Run("warns when marker absent", func(t *testing.T) {
		lines := focusWarningLines(composeCapturing(t, true, true))
		if len(lines) != 1 {
			t.Fatalf("focus-marker warning lines = %d; want 1: %q", len(lines), lines)
		}
		requireContains(t, lines[0], "burler-step-1-explore")
	})

	t.Run("no warning with shipped stencil", func(t *testing.T) {
		if lines := focusWarningLines(composeCapturing(t, false, true)); len(lines) != 0 {
			t.Errorf("focus-marker warning lines = %q; want none", lines)
		}
	})

	t.Run("no warning without directive", func(t *testing.T) {
		if lines := focusWarningLines(composeCapturing(t, true, false)); len(lines) != 0 {
			t.Errorf("focus-marker warning lines = %q; want none", lines)
		}
	})
}

// TestComposeFixPrompt_TargetInstructions proves the profile's target instructions follow the fix step's work statement.
func TestComposeFixPrompt_TargetInstructions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const instructions = "Leave a live regression test for a defect found live."
	p := newComposableProfile(t)
	p.Target.Instructions = instructions

	fix := composeFix(t, newTestStencilsDir(t), &p, "")

	content := fix.Files[fixStepFile].Content
	work, at := fixWork(p.ReviewPath, "", false, FixRerun{}), strings.Index(content, instructions)
	if at < 0 || at < strings.Index(content, work) {
		t.Errorf("fix step = %q; want the instructions %q after the work statement %q", content, instructions, work)
	}
}

// TestComposePrompt_MinimalProfile proves a minimal valid profile composes both halves cleanly through stencil:
// no unfilled-marker error is raised.
// The review half's combined prompt carries the profile's content: the review path and the verbatim rubric text.
// A Target.Paths directory entry is annotated as one, and a file entry is not.
// The rendered files come back with Path values equal to the path parameters, in order;
// each half relies on that to write every file to the path its seat stencil names.
// The review half's seat stencil names the explore and review files.
// The fix half's combined prompt carries both output paths.
// Its seat stencil names the review, the format file and the fix step.
// No seat stencil carries the Go-built cluster block.
//
//testtiming:keep pins the profile content, the directory annotation, the instruction file paths, the fixer stencil's pointers and the seat stencils' exclusion of the Go-built cluster block, which the cluster-rules test covering its blocks does not assert
func TestComposePrompt_MinimalProfile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	p := newComposableProfile(t)
	stencilsDir := newTestStencilsDir(t)

	review, reviewAll := reviewHalf(t, stencilsDir, &p, "")
	fix, fixAll := fixHalf(t, stencilsDir, &p, "")

	requireContains(t, reviewAll, p.ReviewPath)
	requireContains(t, reviewAll, p.Rubric)
	requireContains(t, fixAll, p.ReviewPath)
	requireContains(t, fixAll, p.FixerReportPath)

	dirLine := findLineContaining(reviewAll, "targetdir")
	if dirLine == "" {
		t.Fatalf("composeReviewPrompt() output missing a line for the target directory entry")
	}
	requireContains(t, dirLine, "a directory")
	fileLine := findLineContaining(reviewAll, "target.txt")
	if fileLine == "" {
		t.Fatalf("composeReviewPrompt() output missing a line for the target file entry")
	}
	requireNotContains(t, fileLine, "a directory")

	for _, tt := range []struct {
		name      string
		prompt    halfPrompt
		wantPaths []string
	}{
		{"review", review, []string{testReviewFiles.Explore, testReviewFiles.Review, testReviewFiles.Format}},
		{"fix", fix, []string{testFixFiles.Format, testFixFiles.Fix}},
	} {
		if len(tt.prompt.Files) != len(tt.wantPaths) {
			t.Fatalf("%s half files = %d entries; want %d", tt.name, len(tt.prompt.Files), len(tt.wantPaths))
		}
		for i, want := range tt.wantPaths {
			if tt.prompt.Files[i].Path != want {
				t.Errorf("%s half files[%d].Path = %q; want %q", tt.name, i, tt.prompt.Files[i].Path, want)
			}
		}
	}

	reviewer := chairPrompt(t, stencilsDir, "", &p, p.reviewTable(RunOpts{}, review.Values, nil))
	fixer := chairPrompt(t, stencilsDir, "", &p, p.fixTable(RunOpts{}, fix.Values, nil))
	requireContains(t, reviewer, testReviewFiles.Explore)
	requireContains(t, reviewer, testReviewFiles.Review)
	requireContains(t, fixer, testFixFiles.Format)
	requireContains(t, fixer, testFixFiles.Fix)
	requireContains(t, fixer, p.ReviewPath)
	for _, seat := range []string{reviewer, fixer} {
		requireNotContains(t, seat, "SINGLE message")
		requireNotContains(t, seat, "subagent_type")
	}
}

// TestComposePrompt_ParentDirective proves both seat stencils carry the parent variant when a parent is told.
// It also proves both carry the no-parent variant when none is, and that no instruction file carries either.
func TestComposePrompt_ParentDirective(t *testing.T) {
	tiergate.Require(t, 0)
	p := newComposableProfile(t)
	stencilsDir := newTestStencilsDir(t)

	review := composeReview(t, stencilsDir, &p, "")
	fix := composeFix(t, stencilsDir, &p, "")
	reviewTable, fixTable := p.reviewTable(RunOpts{}, review.Values, nil), p.fixTable(RunOpts{}, fix.Values, nil)

	for _, seat := range []string{
		chairPrompt(t, stencilsDir, "tst:task:orch", &p, reviewTable),
		chairPrompt(t, stencilsDir, "tst:task:orch", &p, fixTable),
	} {
		requireContains(t, seat, "tst:task:orch")
		requireContains(t, seat, "never the way forward")
		requireContains(t, seat, "Edit or Write")
	}
	for _, seat := range []string{
		chairPrompt(t, stencilsDir, "", &p, reviewTable),
		chairPrompt(t, stencilsDir, "", &p, fixTable),
	} {
		requireContains(t, seat, "No parent is recorded for this run.")
	}

	for _, f := range append(append([]instructionFile{}, review.Files...), fix.Files...) {
		if strings.Contains(f.Content, "## Your parent") {
			t.Errorf("instruction file %s carries the parent directive; want it only in the seat stencil", f.Path)
		}
	}
}

// TestComposePrompt_FixScope proves the fix-scope block switches on p.FixScope.
// FixScopeSource's output carries a commit rule and not the overlay-exclusive "no git" phrasing.
// FixScopeOverlay's output does the reverse.
// In neither scope does the fixer's rendered write surface list the review file, which only the reviewer writes.
func TestComposePrompt_FixScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("source", func(t *testing.T) {
		p := newComposableProfile(t)
		stencilsDir := newTestStencilsDir(t)
		p.FixScope = FixScopeSource

		fix, got := fixHalf(t, stencilsDir, &p, "")

		requireContains(t, got, "commit")
		requireNotContains(t, got, "no git")
		requireNotContains(t, findLineContaining(fix.Files[fixStepFile].Content, "Write surface"), p.ReviewPath)
	})

	t.Run("overlay", func(t *testing.T) {
		p := newComposableProfile(t)
		stencilsDir := newTestStencilsDir(t)
		p.FixScope = FixScopeOverlay

		fix, got := fixHalf(t, stencilsDir, &p, "")

		requireContains(t, got, "no git")
		writeSurface := findLineContaining(fix.Files[fixStepFile].Content, "Write surface")
		requireContains(t, writeSurface, "plus the fixer-report (`"+p.FixerReportPath+"`)")
		requireNotContains(t, writeSurface, p.ReviewPath)
	})
}

// TestComposeFixPrompt_Conditions proves the fix step renders by the hub's and the round's conditions.
// A source fixer's green call names `--guards` only when the hub's gate takes it;
// otherwise the fixer is told a call without it.
// Only a round that routes findings to the parent lets the fixer hand a design finding to the parent.
func TestComposeFixPrompt_Conditions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const handoff = "Give it the disposition `to-parent`"
	tests := []struct {
		name       string
		conditions fixConditions
		want       []string
		absent     []string
	}{
		{
			name:       "a scoper that refuses --guards and a round that routes nothing",
			conditions: fixConditions{},
			want:       []string{"Green means a `lym gate test` call with no target passes"},
			absent:     []string{"`lym gate test --guards` call", handoff},
		},
		{
			name:       "a scoper that takes --guards",
			conditions: fixConditions{guardsAccepted: true},
			want:       []string{"Green means a `lym gate test --guards` call passes, naming as targets the Go packages the fix changed"},
			absent:     []string{"The hub's scoper refuses `--guards`"},
		},
		{
			name:       "a round that routes findings to the parent",
			conditions: fixConditions{decisionsRouted: true},
			want:       []string{handoff, "A `design`-class finding that no fix round can build goes to your parent instead of being deferred"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := newComposableProfile(t)
			p.FixScope = FixScopeSource

			got := composeFixUnder(t, newTestStencilsDir(t), &p, "", tt.conditions).Files[fixStepFile].Content

			for _, want := range tt.want {
				requireContains(t, got, want)
			}
			for _, absent := range tt.absent {
				requireNotContains(t, got, absent)
			}
		})
	}
}

// TestComposePrompt_ToolUse proves the tool-use block switches on p.ToolUse:
// each value's phrase is present and the other's is absent.
func TestComposePrompt_ToolUse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("true drives the substrate", func(t *testing.T) {
		p := newComposableProfile(t)
		p.ToolUse = true

		_, got := reviewHalf(t, newTestStencilsDir(t), &p, "")

		requireContains(t, got, "Drive the real substrate")
		requireNotContains(t, got, "Read-only analysis")
	})

	t.Run("false is read-only", func(t *testing.T) {
		p := newComposableProfile(t)
		p.ToolUse = false

		_, got := reviewHalf(t, newTestStencilsDir(t), &p, "")

		requireContains(t, got, "Read-only analysis")
		requireNotContains(t, got, "Drive the real substrate")
	})
}

// TestComposePrompt_PriorRounds proves the prior-rounds block distinguishes a first round from a later one.
// A first round has no prior files; a hydrated round carries prior review and fixer-report paths.
func TestComposePrompt_PriorRounds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("first round", func(t *testing.T) {
		p := newComposableProfile(t)

		_, got := reviewHalf(t, newTestStencilsDir(t), &p, "")

		requireContains(t, got, "This is the first round")
	})

	t.Run("prior round", func(t *testing.T) {
		p := newComposableProfile(t)
		p.PriorReviews = []string{filepath.Join(t.TempDir(), "prior-review.md")}
		p.PriorFixerReports = []string{filepath.Join(t.TempDir(), "prior-fixer-report.md")}

		_, got := reviewHalf(t, newTestStencilsDir(t), &p, "")

		requireNotContains(t, got, "This is the first round")
		requireContains(t, got, p.PriorReviews[0])
		requireContains(t, got, p.PriorFixerReports[0])
		requireContains(t, got, "OWN findings first")
		requireContains(t, got, "deferred and disputed items")
		requireContains(t, got, "why the dispute's evidence does not hold")
	})

	// The rows assert the values Go fills into the review step, for the engines whose stencil copies differ.
	t.Run("round context", func(t *testing.T) {
		stencilsDir := newTestStencilsDir(t)
		round := func(prior ...PriorFinding) *RoundContext {
			return &RoundContext{PriorReviewPath: "/runs/round-1-review.md", PriorFixerReportPath: "/runs/round-1-fixer-report.md", Prior: prior}
		}
		earlier := func(id string) Finding {
			return Finding{ID: id, Severity: SeverityMedium, Class: ClassScope, Location: "a.go:3", Summary: "summary of " + id, Fix: "fix of " + id}
		}
		withChanges := round(PriorFinding{Finding: earlier("E1")})
		withChanges.ChangesPath = "/runs/round-2-changes.md"
		twoAdded := round()
		twoAdded.AddedTexts = []string{"first added entry text", "second added entry text"}
		amended := round()
		amended.AddedTexts = []string{"first added entry text", "second added entry text"}
		amended.AmendingTexts = []string{"second added entry text"}

		carried := round()
		carried.AmendingTexts = []string{"entry from an earlier round"}

		ruledLater := round(
			PriorFinding{Held: true, InScope: true, Finding: earlier("E1")},
			PriorFinding{Held: true, Finding: earlier("E2")},
		)
		ruledLater.Rulings = []string{"- Ruled by parent on 2026-12-14, on finding E1: leave the origin read unbuilt"}

		tests := []struct {
			name  string
			round *RoundContext
			// haltReason is the profile's HaltReason.
			haltReason string
			want       []string
			notWant    []string
			// once holds texts the review step must hold exactly one time.
			once []string
		}{
			{name: "NilContextHasNoBlock", notWant: []string{"\n" + priorFindingsHeading + "\n"}},
			{name: "ContextHasTheBlock", round: round(), want: []string{"\n" + priorFindingsHeading + "\n"}},
			{
				name: "ChangesFileNamed", round: withChanges,
				want: []string{"/runs/round-1-review.md", "/runs/round-1-fixer-report.md", "/runs/round-2-changes.md"},
			},
			{
				name: "NoChangesFileNamed", round: round(PriorFinding{Finding: earlier("E1")}),
				want: []string{"/runs/round-1-review.md", "/runs/round-1-fixer-report.md"}, notWant: []string{"round-2-changes.md"},
			},
			{
				name: "DisputedFindingShowsItsDispute",
				round: round(PriorFinding{Finding: earlier("E1"), Disposition: &FindingDisposition{
					ID: "E1", Disposition: DispositionDisputed, Ground: disputeGroundPremiseFalse, Rebuttal: "the call site is guarded", Evidence: []string{"a.go:9", "b.go:2"},
				}}),
				want: []string{"summary of E1", "fix of E1", "premise false", "the call site is guarded", "a.go:9", "b.go:2"},
			},
			{
				name: "FixedDifferentlyFindingShowsItsReason",
				round: round(PriorFinding{Finding: earlier("E1"), Disposition: &FindingDisposition{
					ID: "E1", Disposition: DispositionFixedDifferently, Reason: "moved the check into the caller",
				}}),
				want: []string{"fixed-differently", "moved the check into the caller"},
			},
			{
				name: "FindingWithNoDisposition", round: round(PriorFinding{Finding: earlier("E1")}),
				want: []string{"no disposition"},
			},
			{
				name: "HeldFindingWithARulingIsLabelled",
				round: round(PriorFinding{Held: true, Finding: earlier("E1"), Disposition: &FindingDisposition{
					ID: "E1", Disposition: DispositionRuling, Reason: "followed the parent's ruling",
				}}),
				want: []string{heldByParentMark, rulingReportLabel, "followed the parent's ruling"},
			},
			{
				name: "HeldFindingRuledInScopeIsMarkedForTheFixer", round: round(PriorFinding{Held: true, InScope: true, Finding: earlier("E1")}),
				want: []string{inScopeMark}, notWant: []string{heldByParentMark, narrowedByRulingMark},
			},
			{
				name: "RulingRecordedSinceNarrowsTheInScopeCall", round: ruledLater,
				want: []string{inScopeMark, heldByParentMark, "keeps the held rule whatever the rulings say", "Check a ruling's premise against the code"},
				// The held finding that is not in scope gets no narrowing mark.
				once: []string{narrowedByRulingMark, "- Ruled by parent on 2026-12-14, on finding E1: leave the origin read unbuilt"},
			},
			{
				name: "AddedEntriesAreListedOnce", round: twoAdded, notWant: []string{"No entry was added"},
				once: []string{"first added entry text", "second added entry text"},
			},
			{name: "NoAddedEntryIsSaid", round: round(), want: []string{"No entry was added"}},
			{
				name: "AmendingEntryIsMarkedAndExplained", round: amended,
				want:    []string{amendsPlanMark + "second added entry text", "amend the approved plan", "whether or not the changes file lists that card"},
				notWant: []string{amendsPlanMark + "first added entry text"},
			},
			{
				name: "AmendmentFromAnEarlierRoundStaysMarkedAndExplained", round: carried,
				want:    []string{"No entry was added", amendsPlanMark + "entry from an earlier round", "amend the approved plan"},
				notWant: []string{"Entries added to the decision record since the previous round"},
			},
			{name: "NoAmendingEntryHasNoParagraph", round: twoAdded, notWant: []string{amendsPlanMark, "amend the approved plan"}},
			{
				name: "HaltReasonIsQuotedAsABlockingFinding", round: round(), haltReason: "card 14 misses the retry",
				want: []string{haltReasonHeading, "> card 14 misses the retry", "`origin: " + WebsterOrigin + "`", "BLOCKING"},
			},
			{name: "NoHaltReasonHasNoBlock", round: round(), notWant: []string{haltReasonHeading}},
		}
		for _, engine := range []string{"claude", "codex"} {
			for _, tt := range tests {
				t.Run(engine+"_"+tt.name, func(t *testing.T) {
					p := newComposableProfile(t)
					p.Round = tt.round
					p.HaltReason = tt.haltReason

					prompt, err := composeReviewPrompt(stencilsDir, testSpecsDir, engine, &p, "", "", "", testReviewFiles)
					if err != nil {
						t.Fatalf("composeReviewPrompt(%s) = %v; want nil error", engine, err)
					}

					got := prompt.Files[reviewStepFile].Content
					for _, want := range tt.want {
						requireContains(t, got, want)
					}
					for _, notWant := range tt.notWant {
						requireNotContains(t, got, notWant)
					}
					for _, once := range tt.once {
						if count := strings.Count(got, once); count != 1 {
							t.Errorf("%q appears %d times; want once", once, count)
						}
					}
				})
			}
		}
	})
}

// TestComposePrompt_ClusterRules proves the cluster parts switch on p.ClusterFan.
// A solo round's explore and review steps equal their stencils filled for a round with no fan, byte for byte.
// A fanned round's explore step differs from the solo render by the fork-reading part.
// Its review step carries the filled lens bullets in fan order.
// A fanned round whose cluster-fan stencil is missing fails with the read error.
// composeReviewPrompt reads p.clusterLenses directly, as (*Profile).validateReview would have left it.
// It does not call lenses.ResolveFan itself.
func TestComposePrompt_ClusterRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("non-cluster", func(t *testing.T) {
		p := newComposableProfile(t)

		review, _ := reviewHalf(t, newTestStencilsDir(t), &p, "")

		exploreWithoutMarker := bytes.ReplaceAll(stencils.BurlerStep1Explore, []byte("{{.fork_reading}}"), nil)
		wantExplore, err := stencil.FillOptional(exploreWithoutMarker, map[string]string{
			"target":         formatFileSet(p.Target),
			"fasit":          formatFileSet(p.Fasit),
			"rubric":         p.Rubric,
			"tool_use_rules": toolUseRules(p.ToolUse),
		}, []string{"pattern_directive", focusMarkerName, "diff_pieces"})
		if err != nil {
			t.Fatalf("stencil.FillOptional(explore without fork_reading) = %v; want nil", err)
		}
		if got := review.Files[reviewExploreFile].Content; got != string(wantExplore) {
			t.Errorf("solo explore step = %q; want %q", got, wantExplore)
		}
		wantReview, err := stencil.FillOptional(stencils.BurlerStepReview, map[string]string{
			"cluster_rules":      "This is a single-reviewer round — no cluster forks. Do the full review yourself.",
			"review_path":        p.ReviewPath,
			"review_format_path": testReviewFiles.Format,
			"prior_rounds":       priorRoundsBlock(&p),
		}, []string{assistRulesMarker, parentRulesMarker})
		if err != nil {
			t.Fatalf("stencil.FillOptional(review) = %v; want nil", err)
		}
		if got := review.Files[reviewStepFile].Content; got != string(wantReview) {
			t.Errorf("solo review step = %q; want %q", got, wantReview)
		}
	})

	t.Run("cluster fan stencil missing", func(t *testing.T) {
		p := newComposableProfile(t)
		stencilsDir := newTestStencilsDir(t)
		p.ClusterFan = "standard"
		p.clusterLenses = []lenses.Lens{{Name: "style", Text: "pay extra attention to style"}}
		if err := os.Remove(stencilstore.Path(stencilsDir, "burler-cluster-fan")); err != nil {
			t.Fatalf("Remove(burler-cluster-fan) = %v; want nil", err)
		}

		if _, err := composeReviewPrompt(stencilsDir, testSpecsDir, "claude", &p, "", "", "", testReviewFiles); err == nil || !strings.Contains(err.Error(), "burler-cluster-fan") {
			t.Errorf("composeReviewPrompt() error = %v; want the read error naming burler-cluster-fan", err)
		}
	})

	t.Run("cluster", func(t *testing.T) {
		p := newComposableProfile(t)
		stencilsDir := newTestStencilsDir(t)
		p.ClusterFan = "standard"
		p.clusterLenses = []lenses.Lens{
			{Name: "style", Text: "pay extra attention to style"},
			{Name: "security", Text: "pay extra attention to security"},
		}

		review, _ := reviewHalf(t, stencilsDir, &p, "pattern directive placeholder")
		fix := composeFix(t, stencilsDir, &p, "")

		explore, reviewStep := review.Files[reviewExploreFile].Content, review.Files[reviewStepFile].Content
		fixStep := fix.Files[fixStepFile].Content

		// The fork-reading part reached the explore step: it differs from the solo render of the same profile.
		solo := p
		solo.ClusterFan, solo.clusterLenses = "", nil
		soloReview := composeReview(t, stencilsDir, &solo, "pattern directive placeholder")
		if explore == soloReview.Files[reviewExploreFile].Content {
			t.Errorf("fanned explore step equals the solo render; want the fork-reading part in it")
		}

		// The lens bullets land in fan order in the review step.
		styleIdx := strings.Index(reviewStep, "- style: pay extra attention to style")
		securityIdx := strings.Index(reviewStep, "- security: pay extra attention to security")
		if styleIdx == -1 || securityIdx == -1 || styleIdx >= securityIdx {
			t.Errorf("review step lens bullets at idx style=%d security=%d; want both present, style first", styleIdx, securityIdx)
		}

		// The handler saves each fork's report beside the round's review, in the deployed spec's format.
		requireContains(t, reviewStep, "verbatim to `"+lensreport.PathPattern(p.ReviewPath)+"`")
		requireContains(t, reviewStep, "`"+stencilstore.Path(testSpecsDir, lensreport.SpecName)+"` defines")

		// Each block helper's rendered content lands in its intended instruction file and nowhere else:
		// fix_scope_rules is the fix step's alone; cluster_rules (the lens names) is the review step's alone;
		// and pattern_directive/target is the explore step's alone.
		requireContains(t, fixStep, "Write surface")
		requireNotContains(t, explore, "Write surface")
		requireNotContains(t, reviewStep, "Write surface")

		requireContains(t, explore, "pattern directive placeholder")
		requireContains(t, explore, p.Target.Paths[0])
		requireNotContains(t, reviewStep, "pattern directive placeholder")
		requireNotContains(t, fixStep, "pattern directive placeholder")
		for _, seat := range []string{
			chairPrompt(t, stencilsDir, "", &p, p.reviewTable(RunOpts{}, review.Values, nil)),
			chairPrompt(t, stencilsDir, "", &p, p.fixTable(RunOpts{}, fix.Values, nil)),
		} {
			requireNotContains(t, seat, "Write surface")
			requireNotContains(t, seat, "style")
			requireNotContains(t, seat, "pattern directive placeholder")
		}
		requireNotContains(t, explore, "style")
		requireNotContains(t, fixStep, "style")
	})
}

// TestComposePrompt_FrictionDirective proves the friction_directive marker composes the same way pattern_directive does.
// An enabled marker carries the directive text verbatim into the fix step alone.
// A disabled marker composes cleanly with no directive text, and a marker-free template composes cleanly regardless.
func TestComposePrompt_FrictionDirective(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("enabled", func(t *testing.T) {
		p := newComposableProfile(t)
		stencilsDir := newTestStencilsDir(t)

		fix := composeFix(t, stencilsDir, &p, "friction directive placeholder")
		review := composeReview(t, stencilsDir, &p, "")

		requireContains(t, fix.Files[fixStepFile].Content, "friction directive placeholder")
		for _, f := range review.Files {
			requireNotContains(t, f.Content, "friction directive placeholder")
		}
	})

	t.Run("disabled", func(t *testing.T) {
		p := newComposableProfile(t)
		stencilsDir := newTestStencilsDir(t)

		_, fixAll := fixHalf(t, stencilsDir, &p, "")
		_, reviewAll := reviewHalf(t, stencilsDir, &p, "")

		requireNotContains(t, fixAll, "friction directive")
		requireNotContains(t, reviewAll, "friction directive")
	})

	t.Run("marker-free template", func(t *testing.T) {
		p := newComposableProfile(t)
		stencilsDir := newTestStencilsDir(t)
		markerFree := bytes.ReplaceAll(stencils.BurlerStepFix, []byte("{{.friction_directive}}"), nil)
		if err := os.WriteFile(filepath.Join(stencilsDir, "burler", "burler-step-fix.md"), markerFree, 0o644); err != nil {
			t.Fatalf("WriteFile(marker-free burler-step-fix.md) = %v; want nil", err)
		}

		composeFix(t, stencilsDir, &p, "friction directive placeholder")
	})
}

// findLineContaining returns the first line of text that contains needle.
// It returns an empty string if no line matches.
func findLineContaining(text, needle string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

// requireNotContains fails the test if text contains needle.
func requireNotContains(t *testing.T, text, needle string) {
	t.Helper()
	if strings.Contains(text, needle) {
		t.Errorf("output unexpectedly contains %q", needle)
	}
}

// TestWarnIfFocusMarkerAbsent covers the helper directly.
// It logs nothing for an empty focus block or for a template carrying the marker.
// Otherwise it logs exactly one line naming the stencil and the marker literal.
// The logger output is process-global, so the test never runs in parallel.
func TestWarnIfFocusMarkerAbsent(t *testing.T) {
	tiergate.Require(t, 0)
	const stencilName = "burler-step-1-explore"
	tests := []struct {
		name      string
		template  string
		block     string
		wantLines int
	}{
		{name: "empty block, marker absent", template: "no marker here", block: "", wantLines: 0},
		{name: "block, marker present", template: "has {{.focus_directive}} here", block: "focus text", wantLines: 0},
		{name: "block, marker absent", template: "no marker here", block: "focus text", wantLines: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger.SetOutput(&buf)
			t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })

			warnIfFocusMarkerAbsent([]byte(tt.template), stencilName, tt.block)

			out := strings.TrimSpace(buf.String())
			got := 0
			if out != "" {
				got = len(strings.Split(out, "\n"))
			}
			if got != tt.wantLines {
				t.Fatalf("logged %d lines; want %d; output: %q", got, tt.wantLines, out)
			}
			if tt.wantLines == 1 {
				if !strings.Contains(out, stencilName) {
					t.Errorf("line %q does not name stencil %q", out, stencilName)
				}
				if !strings.Contains(out, "{{.focus_directive}}") {
					t.Errorf("line %q does not name the marker literal", out)
				}
			}
		})
	}
}
