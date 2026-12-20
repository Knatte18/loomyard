// prompt_test.go tables what Go puts into the composed half and seat prompts:
// the values it fills and the fragments it chooses.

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
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Placeholder absolute instruction paths that the compose calls of the package's tests pass.
// The compose functions only bake them into the seat stencils' marker values, so they need not exist on disk.
var (
	testReviewFiles = reviewFilesIn("/tmp/review-half")
	testFixFiles    = fixFilesIn("/tmp/fix-half")
)

// testSpecsDir is the placeholder deployed-specs directory that the compose calls pass.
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

// halfText joins a half's chair prompt with every instruction file's Content, newline-separated.
func halfText(t *testing.T, stencilsDir string, p *Profile, table seatengine.Table, prompt halfPrompt) string {
	t.Helper()
	parts := []string{chairPrompt(t, stencilsDir, "", p, table)}
	for _, f := range prompt.Files {
		parts = append(parts, f.Content)
	}
	return strings.Join(parts, "\n")
}

// instruction1MarkerValues returns a value for each marker of the explore step, the optional ones included.
func instruction1MarkerValues() map[string]string {
	return map[string]string{
		"pattern_directive": "## Constraints — do this before you judge anything\n\n- Read the overview.",
		"focus_directive":   "## Focus directive for this round",
		"diff_pieces":       "\n\n## The diff under review, in pieces",
		"fork_reading":      "\n\n## Reading for the fork reviewers",
		"target":            "target placeholder",
		"fasit":             "fasit placeholder",
		"rubric":            "rubric placeholder",
		"tool_use_rules":    "tool-use placeholder",
	}
}

// filled is the text one prompt row composed and what Go must have put in it.
type filled struct {
	text string
	// equal, when set, is the whole of text.
	equal  string
	want   []string
	absent []string
	// once holds texts that text must hold exactly one time.
	once []string
}

// promptRow is one composed prompt of the table.
// fill composes it over a fresh absolute profile and a fresh stencils directory.
type promptRow struct {
	name string
	fill func(t *testing.T, stencilsDir string, p *Profile) filled
}

// TestComposePrompt_FillsAndFragments proves each prompt carries the values and fragments Go picks.
// It also proves the prompt leaves out the other fragment.
//
//testtiming:keep pins that an edited on-disk stencil reaches the composed prompt and that a missing marker value is an error naming the marker
func TestComposePrompt_FillsAndFragments(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var rows []promptRow
	rows = append(rows, workStatementRows()...)
	rows = append(rows, seatRows()...)
	rows = append(rows, blockRows()...)
	rows = append(rows, roundContextRows()...)
	rows = append(rows, clusterRows()...)
	rows = append(rows, stencilRows()...)

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			_, p := newTestProfile(t, profileOptions{absolute: true})

			got := row.fill(t, newTestStencilsDir(t), &p)

			if got.equal != "" && got.text != got.equal {
				t.Errorf("text = %q; want %q", got.text, got.equal)
			}
			for _, want := range got.want {
				requireContains(t, got.text, want)
			}
			for _, absent := range got.absent {
				requireNotContains(t, got.text, absent)
			}
			for _, once := range got.once {
				if count := strings.Count(got.text, once); count != 1 {
					t.Errorf("%q appears %d times; want once", once, count)
				}
			}
		})
	}
}

// workStatementRows covers the fix step's work statement and what follows it.
func workStatementRows() []promptRow {
	const first = "Fix every finding of the review at `/r/review.md`."
	const check = "The target may already hold that session's changes: check each finding against the target as it stands, keep each change that holds, and write the fixer-report afresh"
	rerunRow := func(name string, rerun FixRerun, want string) promptRow {
		return promptRow{name, func(*testing.T, string, *Profile) filled {
			return filled{text: fixWork("/r/review.md", "", false, rerun), equal: want}
		}}
	}
	return []promptRow{
		rerunRow("a first fix", FixRerun{}, first),
		rerunRow("a rerun over an archived report",
			FixRerun{Reason: "the round halted: gate closure failed", Report: "/r/round-1-fixer-report-20260816T151326Z.md"},
			first+"\n\nThis fix runs again, not for new work. An earlier fixer session over this review wrote a fixer-report, now set aside as `/r/round-1-fixer-report-20260816T151326Z.md`; the reason: the round halted: gate closure failed. "+check+", carrying over each of its dispositions that still applies."),
		rerunRow("a rerun after a session that left no report",
			FixRerun{Reason: `attempt 1's session ended with outcome "died"`},
			first+"\n\nThis fix runs again, not for new work. An earlier fixer session over this review ended without a fixer-report; the reason: attempt 1's session ended with outcome \"died\". "+check+"."),
		{"the target instructions follow the work statement", func(t *testing.T, stencilsDir string, p *Profile) filled {
			const instructions = "Leave a live regression test for a defect found live."
			p.Target.Instructions = instructions
			got := composeFix(t, stencilsDir, p, "").Files[fixStepFile].Content
			work := fixWork(p.ReviewPath, "", false, FixRerun{})
			if strings.Index(got, instructions) < strings.Index(got, work) {
				t.Errorf("fix step = %q; want the instructions after the work statement %q", got, work)
			}
			return filled{text: got, want: []string{work, instructions}}
		}},
	}
}

// seatRows covers the minimal profile's paths and the parent variant of the seat prompts.
func seatRows() []promptRow {
	rows := []promptRow{
		{"a minimal review half names the profile's content and its files", func(t *testing.T, stencilsDir string, p *Profile) filled {
			prompt := composeReview(t, stencilsDir, p, "")
			requireFilePaths(t, prompt, testReviewFiles.Explore, testReviewFiles.Review, testReviewFiles.Format)
			table := p.reviewTable(RunOpts{}, prompt.Values, nil)
			seat := chairPrompt(t, stencilsDir, "", p, table)
			requireContains(t, seat, testReviewFiles.Explore)
			requireContains(t, seat, testReviewFiles.Review)
			requireNotContains(t, seat, "SINGLE message")
			requireNotContains(t, seat, "subagent_type")

			all := halfText(t, stencilsDir, p, table, prompt)
			requireContains(t, findLineContaining(all, "targetdir"), "a directory")
			fileLine := findLineContaining(all, "target.txt")
			requireContains(t, fileLine, "target.txt")
			requireNotContains(t, fileLine, "a directory")
			return filled{text: all, want: []string{p.ReviewPath, p.Rubric}}
		}},
		{"a minimal fix half names the profile's outputs and its files", func(t *testing.T, stencilsDir string, p *Profile) filled {
			prompt := composeFix(t, stencilsDir, p, "")
			requireFilePaths(t, prompt, testFixFiles.Format, testFixFiles.Fix)
			table := p.fixTable(RunOpts{}, prompt.Values, nil)
			seat := chairPrompt(t, stencilsDir, "", p, table)
			requireContains(t, seat, testFixFiles.Format)
			requireContains(t, seat, testFixFiles.Fix)
			requireContains(t, seat, p.ReviewPath)
			requireNotContains(t, seat, "SINGLE message")
			requireNotContains(t, seat, "subagent_type")
			return filled{text: halfText(t, stencilsDir, p, table, prompt), want: []string{p.ReviewPath, p.FixerReportPath}}
		}},
	}
	for _, half := range []string{"review", "fix"} {
		for _, parent := range []string{"tst:task:orch", ""} {
			name := "the " + half + " seat with no parent"
			if parent != "" {
				name = "the " + half + " seat with a parent"
			}
			rows = append(rows, promptRow{name, func(t *testing.T, stencilsDir string, p *Profile) filled {
				var prompt halfPrompt
				var table seatengine.Table
				if half == "review" {
					prompt = composeReview(t, stencilsDir, p, "")
					table = p.reviewTable(RunOpts{}, prompt.Values, nil)
				} else {
					prompt = composeFix(t, stencilsDir, p, "")
					table = p.fixTable(RunOpts{}, prompt.Values, nil)
				}
				for _, f := range prompt.Files {
					requireNotContains(t, f.Content, "## Your parent")
				}
				seat := chairPrompt(t, stencilsDir, parent, p, table)
				if parent == "" {
					return filled{text: seat, want: []string{"No parent is recorded for this run."}}
				}
				return filled{text: seat, want: []string{parent, "never the way forward", "Edit or Write"}}
			}})
		}
	}
	return rows
}

// requireFilePaths fails the test unless prompt's instruction files sit at want, in order.
func requireFilePaths(t *testing.T, prompt halfPrompt, want ...string) {
	t.Helper()
	if len(prompt.Files) != len(want) {
		t.Fatalf("half files = %d entries; want %d", len(prompt.Files), len(want))
	}
	for i, path := range want {
		if prompt.Files[i].Path != path {
			t.Errorf("half files[%d].Path = %q; want %q", i, prompt.Files[i].Path, path)
		}
	}
}

// requireAddedBlock composes the review half without and with block.
// It fails the test unless block is led by a blank line and is the whole difference, inside the review step.
func requireAddedBlock(t *testing.T, stencilsDir string, p *Profile, assistBlock, parentBlock string) filled {
	t.Helper()
	block := assistBlock + parentBlock
	plain := composeReview(t, stencilsDir, p, "")
	with, err := composeReviewPrompt(stencilsDir, testSpecsDir, "claude", p, "", assistBlock, parentBlock, testReviewFiles)
	if err != nil {
		t.Fatalf("composeReviewPrompt() = %v; want nil error", err)
	}
	if !strings.HasPrefix(block, "\n\n") {
		t.Errorf("block = %q; want it led by a blank line", block)
	}
	for i, file := range plain.Files {
		if i != reviewStepFile && file.Content != with.Files[i].Content {
			t.Errorf("instruction file %s differs with the block; want only the review step to change", file.Path)
		}
	}
	step := with.Files[reviewStepFile].Content
	requireContains(t, step, block)
	return filled{text: strings.Replace(step, block, "", 1), equal: plain.Files[reviewStepFile].Content}
}

// blockRows covers the blocks that a profile field, a round option or a hub condition selects.
func blockRows() []promptRow {
	focusRow := func(name string, file int) promptRow {
		return promptRow{name, func(t *testing.T, stencilsDir string, p *Profile) filled {
			p.FocusDirective = filepath.Join(t.TempDir(), "focus.md")
			writeFixtureFile(t, filepath.Dir(p.FocusDirective), "focus.md", "look at the seam")
			got := filled{text: composeReview(t, stencilsDir, p, "").Files[file].Content}
			if file == reviewExploreFile {
				got.want = []string{p.FocusDirective}
			} else {
				got.absent = []string{p.FocusDirective}
			}
			return got
		}}
	}
	scopeRow := func(name string, scope FixScope, want, absent []string) promptRow {
		return promptRow{name, func(t *testing.T, stencilsDir string, p *Profile) filled {
			p.FixScope = scope
			prompt := composeFix(t, stencilsDir, p, "")
			surface := findLineContaining(prompt.Files[fixStepFile].Content, "Write surface")
			requireNotContains(t, surface, p.ReviewPath)
			if scope == FixScopeOverlay {
				requireContains(t, surface, "plus the fixer-report (`"+p.FixerReportPath+"`)")
			}
			return filled{text: halfText(t, stencilsDir, p, p.fixTable(RunOpts{}, prompt.Values, nil), prompt), want: want, absent: absent}
		}}
	}
	toolRow := func(name string, toolUse bool, want, absent string) promptRow {
		return promptRow{name, func(t *testing.T, stencilsDir string, p *Profile) filled {
			p.ToolUse = toolUse
			prompt := composeReview(t, stencilsDir, p, "")
			return filled{text: halfText(t, stencilsDir, p, p.reviewTable(RunOpts{}, prompt.Values, nil), prompt), want: []string{want}, absent: []string{absent}}
		}}
	}
	conditionsRow := func(name string, conditions fixConditions, want, absent []string) promptRow {
		return promptRow{name, func(t *testing.T, stencilsDir string, p *Profile) filled {
			return filled{text: composeFixUnder(t, stencilsDir, p, "", conditions).Files[fixStepFile].Content, want: want, absent: absent}
		}}
	}
	const handoff = "Give it the disposition `to-parent`"
	const friction = "friction directive placeholder"

	return []promptRow{
		focusRow("a focus file reaches the explore step", reviewExploreFile),
		focusRow("a focus file stays out of the review step", reviewStepFile),
		{"no focus file renders no focus text", func(t *testing.T, stencilsDir string, p *Profile) filled {
			return filled{text: composeReview(t, stencilsDir, p, "").Files[reviewExploreFile].Content, absent: []string{"Focus directive for this round", "{{", "<no value>"}}
		}},
		scopeRow("fix scope source commits", FixScopeSource, []string{"commit"}, []string{"no git"}),
		scopeRow("fix scope overlay runs no git", FixScopeOverlay, []string{"no git"}, nil),
		toolRow("tool use drives the substrate", true, "Drive the real substrate", "Read-only analysis"),
		toolRow("no tool use is read-only", false, "Read-only analysis", "Drive the real substrate"),
		conditionsRow("a scoper that refuses --guards and a round that routes nothing", fixConditions{},
			[]string{"Green means a `lym gate test` call with no target passes"}, []string{"`lym gate test --guards` call", handoff}),
		conditionsRow("a scoper that takes --guards", fixConditions{guardsAccepted: true},
			[]string{"Green means a `lym gate test --guards` call passes, naming as targets the Go packages the fix changed"}, []string{"The hub's scoper refuses `--guards`"}),
		conditionsRow("a round that routes findings to the parent", fixConditions{decisionsRouted: true},
			[]string{handoff, "A `design`-class finding that no fix round can build goes to your parent instead of being deferred"}, nil),
		{"a friction directive reaches the fix step alone", func(t *testing.T, stencilsDir string, p *Profile) filled {
			for _, f := range composeReview(t, stencilsDir, p, "").Files {
				requireNotContains(t, f.Content, friction)
			}
			return filled{text: composeFix(t, stencilsDir, p, friction).Files[fixStepFile].Content, want: []string{friction}}
		}},
		{"no friction directive renders none", func(t *testing.T, stencilsDir string, p *Profile) filled {
			fix, review := composeFix(t, stencilsDir, p, ""), composeReview(t, stencilsDir, p, "")
			text := halfText(t, stencilsDir, p, p.fixTable(RunOpts{}, fix.Values, nil), fix) +
				halfText(t, stencilsDir, p, p.reviewTable(RunOpts{}, review.Values, nil), review)
			return filled{text: text, absent: []string{"friction directive"}}
		}},
		{"a fix step without the friction marker still composes", func(t *testing.T, stencilsDir string, p *Profile) filled {
			markerFree := bytes.ReplaceAll(stencils.BurlerStepFix, []byte("{{.friction_directive}}"), nil)
			if err := os.WriteFile(stencilstore.Path(stencilsDir, "burler-step-fix"), markerFree, 0o644); err != nil {
				t.Fatalf("WriteFile(marker-free burler-step-fix) = %v; want nil", err)
			}
			return filled{text: composeFix(t, stencilsDir, p, friction).Files[fixStepFile].Content, absent: []string{friction}}
		}},
		{"a round with no parent-review ask keeps the plain review step", func(t *testing.T, stencilsDir string, p *Profile) filled {
			block, err := parentRulesBlock(stencilsDir, "claude", RunOpts{})
			if err != nil || block != "" {
				t.Fatalf("parentRulesBlock(no ask) = %q, %v; want \"\" and nil error", block, err)
			}
			return filled{text: composeReview(t, stencilsDir, p, "").Files[reviewStepFile].Content, absent: []string{"parent-review"}}
		}},
		{"a parent-review ask adds the parent block to the review step", func(t *testing.T, stencilsDir string, p *Profile) filled {
			block, err := parentRulesBlock(stencilsDir, "claude", RunOpts{ParentAsk: 2})
			if err != nil {
				t.Fatalf("parentRulesBlock() = %v; want nil error", err)
			}
			return requireAddedBlock(t, stencilsDir, p, "", block)
		}},
		{"a round with no assistant keeps the plain review step", func(t *testing.T, stencilsDir string, p *Profile) filled {
			block, err := assistRulesBlock(stencilsDir, "claude", RunOpts{})
			if err != nil || block != "" {
				t.Fatalf("assistRulesBlock(no assistant) = %q, %v; want \"\" and nil error", block, err)
			}
			return filled{text: composeReview(t, stencilsDir, p, "").Files[reviewStepFile].Content, absent: []string{"assistant reviewer", "origin: assist", "{{"}}
		}},
		{"an assisted round adds the consolidation block to the review step", func(t *testing.T, stencilsDir string, p *Profile) filled {
			block, err := assistRulesBlock(stencilsDir, "claude", assistOpts())
			if err != nil {
				t.Fatalf("assistRulesBlock() = %v; want nil error", err)
			}
			requireContains(t, block, "origin: assist:assist")
			return requireAddedBlock(t, stencilsDir, p, block, "")
		}},
		{"a first round says so", func(t *testing.T, stencilsDir string, p *Profile) filled {
			return filled{text: composeReview(t, stencilsDir, p, "").Files[reviewStepFile].Content, want: []string{"This is the first round"}}
		}},
		{"a later round names the prior files", func(t *testing.T, stencilsDir string, p *Profile) filled {
			p.PriorReviews = []string{filepath.Join(t.TempDir(), "prior-review.md")}
			p.PriorFixerReports = []string{filepath.Join(t.TempDir(), "prior-fixer-report.md")}
			return filled{
				text:   composeReview(t, stencilsDir, p, "").Files[reviewStepFile].Content,
				want:   []string{p.PriorReviews[0], p.PriorFixerReports[0], "OWN findings first", "deferred and disputed items", "why the dispute's evidence does not hold"},
				absent: []string{"This is the first round"},
			}
		}},
	}
}

// roundContextRows covers the round-context values Go fills into the review step, per engine with its own stencil copy.
func roundContextRows() []promptRow {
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

	cases := []struct {
		name  string
		round *RoundContext
		// haltReason is the profile's HaltReason.
		haltReason string
		want       []string
		absent     []string
		once       []string
	}{
		{name: "NilContextHasNoBlock", absent: []string{"\n" + priorFindingsHeading + "\n"}},
		{name: "ContextHasTheBlock", round: round(), want: []string{"\n" + priorFindingsHeading + "\n"}},
		{
			name: "ChangesFileNamed", round: withChanges,
			want: []string{"/runs/round-1-review.md", "/runs/round-1-fixer-report.md", "/runs/round-2-changes.md"},
		},
		{
			name: "NoChangesFileNamed", round: round(PriorFinding{Finding: earlier("E1")}),
			want: []string{"/runs/round-1-review.md", "/runs/round-1-fixer-report.md"}, absent: []string{"round-2-changes.md"},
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
			want: []string{inScopeMark}, absent: []string{heldByParentMark, narrowedByRulingMark},
		},
		{
			name: "RulingRecordedSinceNarrowsTheInScopeCall", round: ruledLater,
			want: []string{inScopeMark, heldByParentMark, "keeps the held rule whatever the rulings say", "Check a ruling's premise against the code"},
			// The held finding that is not in scope gets no narrowing mark.
			once: []string{narrowedByRulingMark, "- Ruled by parent on 2026-12-14, on finding E1: leave the origin read unbuilt"},
		},
		{
			name: "AddedEntriesAreListedOnce", round: twoAdded, absent: []string{"No entry was added"},
			once: []string{"first added entry text", "second added entry text"},
		},
		{name: "NoAddedEntryIsSaid", round: round(), want: []string{"No entry was added"}},
		{
			name: "AmendingEntryIsMarkedAndExplained", round: amended,
			want:   []string{amendsPlanMark + "second added entry text", "amend the approved plan", "whether or not the changes file lists that card"},
			absent: []string{amendsPlanMark + "first added entry text"},
		},
		{
			name: "AmendmentFromAnEarlierRoundStaysMarkedAndExplained", round: carried,
			want:   []string{"No entry was added", amendsPlanMark + "entry from an earlier round", "amend the approved plan"},
			absent: []string{"Entries added to the decision record since the previous round"},
		},
		{name: "NoAmendingEntryHasNoParagraph", round: twoAdded, absent: []string{amendsPlanMark, "amend the approved plan"}},
		{
			name: "HaltReasonIsQuotedAsABlockingFinding", round: round(), haltReason: "card 14 misses the retry",
			want: []string{haltReasonHeading, "> card 14 misses the retry", "`origin: " + WebsterOrigin + "`", "BLOCKING"},
		},
		{name: "NoHaltReasonHasNoBlock", round: round(), absent: []string{haltReasonHeading}},
	}

	var rows []promptRow
	for _, engine := range []string{"claude", "codex"} {
		for _, tt := range cases {
			rows = append(rows, promptRow{engine + "_" + tt.name, func(t *testing.T, stencilsDir string, p *Profile) filled {
				p.Round = tt.round
				p.HaltReason = tt.haltReason
				prompt, err := composeReviewPrompt(stencilsDir, testSpecsDir, engine, p, "", "", "", testReviewFiles)
				if err != nil {
					t.Fatalf("composeReviewPrompt(%s) = %v; want nil error", engine, err)
				}
				return filled{text: prompt.Files[reviewStepFile].Content, want: tt.want, absent: tt.absent, once: tt.once}
			}})
		}
	}
	return rows
}

// clusterRows covers the parts that a cluster fan switches on.
func clusterRows() []promptRow {
	const patternDirective = "pattern directive placeholder"
	fan := func(p *Profile) {
		p.ClusterFan = "standard"
		p.clusterLenses = []lenses.Lens{
			{Name: "style", Text: "pay extra attention to style"},
			{Name: "security", Text: "pay extra attention to security"},
		}
	}
	return []promptRow{
		{"a solo explore step is the stencil filled for no fan", func(t *testing.T, stencilsDir string, p *Profile) filled {
			want, err := stencil.FillOptional(bytes.ReplaceAll(stencils.BurlerStep1Explore, []byte("{{.fork_reading}}"), nil), map[string]string{
				"target":         formatFileSet(p.Target),
				"fasit":          formatFileSet(p.Fasit),
				"rubric":         p.Rubric,
				"tool_use_rules": toolUseRules(p.ToolUse),
			}, []string{"pattern_directive", focusMarkerName, "diff_pieces"})
			if err != nil {
				t.Fatalf("stencil.FillOptional(explore without fork_reading) = %v; want nil", err)
			}
			return filled{text: composeReview(t, stencilsDir, p, "").Files[reviewExploreFile].Content, equal: string(want)}
		}},
		{"a solo review step is the stencil filled for no fan", func(t *testing.T, stencilsDir string, p *Profile) filled {
			want, err := stencil.FillOptional(stencils.BurlerStepReview, map[string]string{
				"cluster_rules":      "This is a single-reviewer round — no cluster forks. Do the full review yourself.",
				"review_path":        p.ReviewPath,
				"review_format_path": testReviewFiles.Format,
				"prior_rounds":       priorRoundsBlock(p),
			}, []string{assistRulesMarker, parentRulesMarker})
			if err != nil {
				t.Fatalf("stencil.FillOptional(review) = %v; want nil", err)
			}
			return filled{text: composeReview(t, stencilsDir, p, "").Files[reviewStepFile].Content, equal: string(want)}
		}},
		{"a fanned explore step holds the fork reading", func(t *testing.T, stencilsDir string, p *Profile) filled {
			solo := composeReview(t, stencilsDir, p, patternDirective).Files[reviewExploreFile].Content
			fan(p)
			got := composeReview(t, stencilsDir, p, patternDirective).Files[reviewExploreFile].Content
			if got == solo {
				t.Errorf("fanned explore step equals the solo render; want the fork-reading part in it")
			}
			return filled{text: got, want: []string{patternDirective, p.Target.Paths[0]}, absent: []string{"Write surface", "style"}}
		}},
		{"a fanned review step holds the lens bullets in fan order", func(t *testing.T, stencilsDir string, p *Profile) filled {
			fan(p)
			got := composeReview(t, stencilsDir, p, patternDirective).Files[reviewStepFile].Content
			const style, security = "- style: pay extra attention to style", "- security: pay extra attention to security"
			if strings.Index(got, style) > strings.Index(got, security) {
				t.Errorf("review step = %q; want the style bullet before the security bullet", got)
			}
			// The handler saves each fork's report beside the round's review, in the deployed spec's format.
			report := "verbatim to `" + lensreport.PathPattern(p.ReviewPath) + "`"
			spec := "`" + stencilstore.Path(testSpecsDir, lensreport.SpecName) + "` defines"
			return filled{text: got, want: []string{style, security, report, spec}, absent: []string{"Write surface", patternDirective}}
		}},
		{"a fanned fix half keeps the review's blocks out", func(t *testing.T, stencilsDir string, p *Profile) filled {
			fan(p)
			review, fix := composeReview(t, stencilsDir, p, patternDirective), composeFix(t, stencilsDir, p, "")
			for _, seat := range []string{
				chairPrompt(t, stencilsDir, "", p, p.reviewTable(RunOpts{}, review.Values, nil)),
				chairPrompt(t, stencilsDir, "", p, p.fixTable(RunOpts{}, fix.Values, nil)),
			} {
				requireNotContains(t, seat, "Write surface")
				requireNotContains(t, seat, "style")
				requireNotContains(t, seat, patternDirective)
			}
			return filled{text: fix.Files[fixStepFile].Content, want: []string{"Write surface"}, absent: []string{patternDirective, "style"}}
		}},
		{"a fanned round with no cluster-fan stencil names it", func(t *testing.T, stencilsDir string, p *Profile) filled {
			fan(p)
			if err := os.Remove(stencilstore.Path(stencilsDir, "burler-cluster-fan")); err != nil {
				t.Fatalf("Remove(burler-cluster-fan) = %v; want nil", err)
			}
			_, err := composeReviewPrompt(stencilsDir, testSpecsDir, "claude", p, "", "", "", testReviewFiles)
			if err == nil {
				t.Fatal("composeReviewPrompt() = nil error; want the read error")
			}
			return filled{text: err.Error(), want: []string{"burler-cluster-fan"}}
		}},
	}
}

// stencilRows covers how a stencil is read and filled: engine blocks, edits on disk and marker values.
func stencilRows() []promptRow {
	rows := []promptRow{
		{"an edited on-disk stencil reaches the review step", func(t *testing.T, stencilsDir string, p *Profile) filled {
			const added = "MODIFIED-BY-TEST: this line does not exist in the shipped default"
			edited := append(append([]byte{}, stencils.BurlerStepReview...), []byte("\n"+added+"\n")...)
			if err := os.WriteFile(stencilstore.Path(stencilsDir, "burler-step-review"), edited, 0o644); err != nil {
				t.Fatalf("WriteFile(burler-step-review) = %v; want nil", err)
			}
			return filled{text: composeReview(t, stencilsDir, p, "").Files[reviewStepFile].Content, want: []string{added}}
		}},
		{"a missing marker value is an error naming it", func(t *testing.T, _ string, _ *Profile) filled {
			values := instruction1MarkerValues()
			delete(values, "target")
			_, err := stencil.FillOptional(stencils.BurlerStep1Explore, values, []string{"pattern_directive", focusMarkerName, "diff_pieces", "fork_reading"})
			if err == nil {
				t.Fatal("stencil.FillOptional() with target missing = nil error; want one naming it")
			}
			return filled{text: err.Error(), want: []string{"target"}}
		}},
		{"an empty optional marker renders empty in place", func(t *testing.T, _ string, _ *Profile) filled {
			values := instruction1MarkerValues()
			values["pattern_directive"] = ""
			got, err := stencil.FillOptional(stencils.BurlerStep1Explore, values, []string{"pattern_directive", focusMarkerName, "diff_pieces", "fork_reading"})
			if err != nil {
				t.Fatalf("stencil.FillOptional() = %v; want nil", err)
			}
			return filled{text: string(got), absent: []string{"{{", "## Constraints", "\n\n\n\n"}}
		}},
	}

	engines := []struct{ engine, want, absent string }{
		{"claude", "Claude words.", "Codex words."},
		{"codex", "Codex words.", "Claude words."},
	}
	for _, tt := range engines {
		rows = append(rows, promptRow{"instruction files render the " + tt.engine + " engine block", func(t *testing.T, stencilsDir string, p *Profile) filled {
			seedEngineWords(t, stencilsDir, map[string][]byte{
				"burler-step-1-explore": stencils.BurlerStep1Explore,
				"burler-step-review":    stencils.BurlerStepReview,
				"burler-step-fix":       stencils.BurlerStepFix,
			})
			review, err := composeReviewPrompt(stencilsDir, testSpecsDir, tt.engine, p, "", "", "", testReviewFiles)
			if err != nil {
				t.Fatalf("composeReviewPrompt(%s) = %v; want nil error", tt.engine, err)
			}
			fix, err := composeFixPrompt(stencilsDir, testSpecsDir, tt.engine, p, "", fixWork(p.ReviewPath, "", false, FixRerun{}), fixConditions{}, testFixFiles)
			if err != nil {
				t.Fatalf("composeFixPrompt(%s) = %v; want nil error", tt.engine, err)
			}
			explore, step := review.Files[reviewExploreFile].Content, review.Files[reviewStepFile].Content
			for _, content := range []string{explore, step} {
				requireContains(t, content, tt.want)
				requireNotContains(t, content, tt.absent)
			}
			return filled{text: fix.Files[fixStepFile].Content, want: []string{tt.want}, absent: []string{tt.absent}}
		}})
	}

	// The review half runs on the engine its model choice names;
	// the fix half, whose choice names none, on the geometry's DefaultEngine.
	opts := RunOpts{Review: shuttleengine.ModelChoice{Engine: "claude"}}
	newEngine := func(t *testing.T, stencilsDir, root string, shuttle *fakeShuttle) *Engine {
		t.Helper()
		seedEngineWords(t, stencilsDir, map[string][]byte{
			"burler-template-reviewer": stencils.BurlerTemplateReviewer,
			"burler-template-fixer":    stencils.BurlerTemplateFixer,
			"burler-step-review":       stencils.BurlerStepReview,
			"burler-step-fix":          stencils.BurlerStepFix,
		})
		geom := Geometry{WorktreeRoot: root, AnchorPath: root, Shortname: "tst", Slug: "slug", DefaultEngine: "codex"}
		return New(shuttle, geom, lenses.Config{}, stencilsDir, "", nil)
	}
	return append(rows,
		promptRow{"the review half renders for the engine its model choice names", func(t *testing.T, stencilsDir string, _ *Profile) filled {
			root, p := newTestProfile(t, profileOptions{})
			shuttle := doneReview(approvedReview)
			if _, err := newEngine(t, stencilsDir, root, shuttle).Review(p, opts); err != nil {
				t.Fatalf("Review() = %v; want nil error", err)
			}
			content, err := os.ReadFile(firstGlob(t, filepath.Join(root, ".lym", "burler", "review-*", "instruction-2-review.md")))
			if err != nil {
				t.Fatalf("ReadFile(review step) = %v; want nil", err)
			}
			requireContains(t, string(content), "Claude words.")
			requireNotContains(t, string(content), "Codex words.")
			return filled{text: shuttle.specs[reviewHalfRole].Prompt, want: []string{"Claude words."}, absent: []string{"Codex words."}}
		}},
		promptRow{"the fix half renders for the default engine", func(t *testing.T, stencilsDir string, _ *Profile) filled {
			root, p, digest := newFixCase(t, nitReview)
			shuttle := &fakeShuttle{fix: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: "nothing fixed"}}
			if _, err := newEngine(t, stencilsDir, root, shuttle).Fix(p, opts, digest); err != nil {
				t.Fatalf("Fix() = %v; want nil error", err)
			}
			step := fixInstructionFiles(t, root)["instruction-fix.md"]
			requireContains(t, step, "Codex words.")
			requireNotContains(t, step, "Claude words.")
			return filled{text: shuttle.specs[fixHalfRole].Prompt, want: []string{"Codex words."}, absent: []string{"Claude words."}}
		}},
	)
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
