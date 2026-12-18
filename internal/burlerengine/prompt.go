// prompt.go composes the prompt of one burler half:
// the instruction files it writes and the marker values of its seat stencil.
// The compose functions read their stencils at call time and take the instruction paths as plain strings,
// so they know nothing of the engine's geometry.
// The calling half computes the directive, the stencils directory and the paths.
// composeReviewPrompt runs only after validateReview, and composeFixPrompt runs only after validateFix.
// Every path they read is therefore a cleaned absolute path.
// They do no filesystem access beyond the directory checks of the target and fasit paths and the stencil reads.
//
// composeReviewPrompt warns, without failing, when the explore stencil lacks a focus marker for a computed directive.

package burlerengine

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// instructionFile is one rendered instruction asset paired with the absolute path its half will write it to.
// The compose functions return these so the half can materialize them in a fresh per-round directory.
// The half then hands its shuttle run only its seat stencil.
type instructionFile struct {
	Path    string
	Content string
}

// halfPrompt is the result of composing one half's prompt:
// the marker values of its seat stencil and the instruction files to write.
type halfPrompt struct {
	Values map[string]string
	Files  []instructionFile
}

// reviewFilePaths are the absolute paths the review half's three instruction files are written to.
type reviewFilePaths struct {
	Explore string
	Review  string
	Format  string
}

// reviewFilesIn returns the review half's instruction file paths for the instruction directory dir.
func reviewFilesIn(dir string) reviewFilePaths {
	return reviewFilePaths{
		Explore: filepath.Join(dir, "instruction-1-explore.md"),
		Review:  filepath.Join(dir, "instruction-2-review.md"),
		Format:  filepath.Join(dir, "review-format.md"),
	}
}

// fixFilePaths are the absolute paths the fix half's two instruction files are written to.
type fixFilePaths struct {
	Format string
	Fix    string
}

// fixFilesIn returns the fix half's instruction file paths for the instruction directory dir.
func fixFilesIn(dir string) fixFilePaths {
	return fixFilePaths{
		Format: filepath.Join(dir, "review-format.md"),
		Fix:    filepath.Join(dir, "instruction-fix.md"),
	}
}

// reviewSeatValues returns the stencil marker values of the reviewer seat for p, naming the instruction files at paths.
func reviewSeatValues(p *Profile, paths reviewFilePaths) map[string]string {
	return map[string]string{
		"instruction_1_path": paths.Explore,
		"instruction_2_path": paths.Review,
		"review_path":        p.ReviewPath,
	}
}

// fixSeatValues returns the stencil marker values of the fixer seat for p, naming the instruction files at paths.
func fixSeatValues(p *Profile, paths fixFilePaths) map[string]string {
	return map[string]string{
		"review_path":          p.ReviewPath,
		"review_format_path":   paths.Format,
		"instruction_fix_path": paths.Fix,
	}
}

// fillInstruction fills the named instruction stencil from values, reading it from stencilsDir.
// The stencil's blocks and the engine block for engine are read with it.
// The names in optional may be empty.
func fillInstruction(stencilsDir, engine, name string, values map[string]string, optional []string) ([]byte, error) {
	template, blocks, err := stencilstore.ReadSet(stencilsDir, engine, name)
	if err != nil {
		return nil, err
	}
	filled, err := stencil.FillWith(template, blocks, values, optional)
	if err != nil {
		return nil, fmt.Errorf("burler: compose prompt: %w", err)
	}
	return filled, nil
}

// renderReviewFormat renders the review-file format stencil for engine into the content both halves point at.
// That stencil carries no marker.
func renderReviewFormat(stencilsDir, engine string) (string, error) {
	format, err := fillInstruction(stencilsDir, engine, "burler-review-format", nil, nil)
	if err != nil {
		return "", err
	}
	return string(format), nil
}

// composeReviewPrompt builds the review half's prompt for p, rendered for the reviewer's engine:
// the explore step, the review step and the review-file format.
// patternDirective is the caller-resolved PATTERN directive for the explore step.
// assistRules is the chair's consolidation part of an assisted round, rendered after the cluster rules.
// parentRules is the chair's parent consolidation part of a round holding a parent-review ask, rendered after that.
// Each is empty for any other round, which leaves the rendered prompt unchanged.
// specsDir holds the deployed lens report spec a fanned round's reviewer saves its fork reports in the format of.
// The reviewer's files hold no fixer-side text; p is assumed already validated by validateReview.
func composeReviewPrompt(stencilsDir, specsDir, engine string, p *Profile, patternDirective, assistRules, parentRules string, paths reviewFilePaths) (halfPrompt, error) {
	exploreTemplate, exploreBlocks, err := stencilstore.ReadSet(stencilsDir, engine, "burler-step-1-explore")
	if err != nil {
		return halfPrompt{}, err
	}
	focusDirective, err := focusDirectiveBlock(stencilsDir, engine, p.FocusDirective)
	if err != nil {
		return halfPrompt{}, err
	}
	warnIfFocusMarkerAbsent(exploreTemplate, "burler-step-1-explore", focusDirective)
	forkReading, err := forkReadingBlock(stencilsDir, engine, p)
	if err != nil {
		return halfPrompt{}, err
	}
	diffPieces, err := diffPiecesBlock(stencilsDir, engine, p.diffPieces)
	if err != nil {
		return halfPrompt{}, err
	}
	explore, err := stencil.FillWith(exploreTemplate, exploreBlocks, map[string]string{
		"pattern_directive": patternDirective,
		focusMarkerName:     focusDirective,
		"target":            formatFileSet(p.Target),
		"diff_pieces":       diffPieces,
		"fasit":             formatFileSet(p.Fasit),
		"rubric":            p.Rubric,
		"tool_use_rules":    toolUseRules(p.ToolUse),
		"fork_reading":      forkReading,
	}, []string{"pattern_directive", focusMarkerName, "diff_pieces", "fork_reading"})
	if err != nil {
		return halfPrompt{}, fmt.Errorf("burler: compose prompt: %w", err)
	}

	clusterRules, err := clusterRulesBlock(stencilsDir, specsDir, engine, p)
	if err != nil {
		return halfPrompt{}, err
	}
	review, err := fillInstruction(stencilsDir, engine, "burler-step-review", map[string]string{
		"cluster_rules":      clusterRules,
		assistRulesMarker:    assistRules,
		parentRulesMarker:    parentRules,
		"review_path":        p.ReviewPath,
		"review_format_path": paths.Format,
		"prior_rounds":       priorRoundsBlock(p),
	}, []string{assistRulesMarker, parentRulesMarker})
	if err != nil {
		return halfPrompt{}, err
	}

	format, err := renderReviewFormat(stencilsDir, engine)
	if err != nil {
		return halfPrompt{}, err
	}
	return halfPrompt{
		Values: reviewSeatValues(p, paths),
		Files: []instructionFile{
			{Path: paths.Explore, Content: string(explore)},
			{Path: paths.Review, Content: string(review)},
			{Path: paths.Format, Content: format},
		},
	}, nil
}

// composeFixPrompt builds the fix half's prompt for p, rendered for the fixer's engine:
// the review-file format and the fix step.
// frictionDirective is the caller-resolved Tier 2 note directive, empty when Tier 2 is off.
// work is the fix step's statement of what to fix, followed by the target's instructions when p sets any.
// specsDir holds the deployed lens report spec a fixer fan's fixer saves its fork reports in the format of.
// conditions are the facts of the hub and the round the fix step's rules render by.
// The fixer's files hold no rubric, fasit, PATTERN directive, focus file, prior rounds or explore step;
// p is assumed already validated by validateFix.
func composeFixPrompt(stencilsDir, specsDir, engine string, p *Profile, frictionDirective, work string, conditions fixConditions, paths fixFilePaths) (halfPrompt, error) {
	fixTemplate, fixBlocks, err := stencilstore.ReadSet(stencilsDir, engine, "burler-step-fix")
	if err != nil {
		return halfPrompt{}, err
	}
	friction.WarnIfMarkerAbsent(fixTemplate, "burler-step-fix", frictionDirective)
	selfCheck, err := selfCheckBlock(stencilsDir, specsDir, engine, p)
	if err != nil {
		return halfPrompt{}, err
	}
	fix, err := stencil.FillWith(fixTemplate, fixBlocks, map[string]string{
		friction.MarkerName: frictionDirective,
		"work":              workWithInstructions(work, p.Target.Instructions),
		"fix_scope_rules":   fixScopeRules(p, conditions.guardsAccepted),
		designHandoffMarker: designHandoffRule(conditions.decisionsRouted),
		"review_path":       p.ReviewPath,
		"fixer_report_path": p.FixerReportPath,
		"self_check":        selfCheck,
	}, []string{friction.MarkerName, "self_check", designHandoffMarker})
	if err != nil {
		return halfPrompt{}, fmt.Errorf("burler: compose prompt: %w", err)
	}

	format, err := renderReviewFormat(stencilsDir, engine)
	if err != nil {
		return halfPrompt{}, err
	}
	return halfPrompt{
		Values: fixSeatValues(p, paths),
		Files: []instructionFile{
			{Path: paths.Format, Content: format},
			{Path: paths.Fix, Content: string(fix)},
		},
	}, nil
}

// fixConditions are the facts of the hub and the round, beside the profile, that the fix step's rules render by.
type fixConditions struct {
	// guardsAccepted reports whether the hub's gate takes `lym gate test --guards`.
	guardsAccepted bool
	// decisionsRouted reports whether the round routes findings to the run's parent, which a hand-over needs.
	decisionsRouted bool
}

// designHandoffMarker is the fix step's optional marker for the rule that hands a design finding to the parent.
const designHandoffMarker = "design_handoff"

// designHandoffRule returns the rule that lets a fixer hand a design-class finding no fix round can build to its parent.
// A round that routes no findings to the parent gets "", since the parent then rules on none and the fixer defers it.
func designHandoffRule(decisionsRouted bool) string {
	if !decisionsRouted {
		return ""
	}
	return "A `design`-class finding that no fix round can build goes to your parent instead of being deferred:\n" +
		"one that asks for what this codebase has no place for, such as a port of a mechanism it lacks,\n" +
		"or whose only sound fix redesigns parts beyond the finding's own site.\n" +
		"Give it the disposition `to-parent`, with a `reason` that names what the finding asks, why no fix round builds it,\n" +
		"and the call your parent must make; write it for a reader who sees nothing else.\n" +
		"Your parent rules on it as on a `decision`-class finding, and the next round's review holds it until a recorded entry answers it.\n" +
		"A finding whose premise is false against the code you read is disputed, never handed to your parent."
}

// workWithInstructions returns work followed by instructions, the row's own rules for the fixer.
// Blank instructions leave work unchanged.
func workWithInstructions(work, instructions string) string {
	if strings.TrimSpace(instructions) == "" {
		return work
	}
	return work + "\n\n" + strings.TrimSpace(instructions)
}

// fixWork returns the fix step's required work statement.
// With no gate-findings path the review's findings are the work;
// with one, the review holds no findings but the round's gates failed, so the work is what that file names.
// With decisionsRouted set, the review's decision-class findings went to the run's parent, not the fixer.
// A rerun with a reason adds a paragraph saying the fix runs again, not for new work, and why.
func fixWork(reviewPath, gateFindingsPath string, decisionsRouted bool, rerun FixRerun) string {
	var work string
	switch {
	case gateFindingsPath == "" && !decisionsRouted:
		work = fmt.Sprintf("Fix every finding of the review at `%s`.", reviewPath)
	case gateFindingsPath == "":
		work = fmt.Sprintf("Fix every finding of the review at `%s` but its `decision`-class findings. %s", reviewPath, routedDecisionsLine)
	case !decisionsRouted:
		work = fmt.Sprintf("The review at `%s` holds no findings, but the round's gates failed on the target as it stands. Fix what the gate findings in `%s` name.", reviewPath, gateFindingsPath)
	default:
		work = fmt.Sprintf("The review at `%s` holds no findings but `decision`-class ones, and the round's gates failed on the target as it stands. Fix what the gate findings in `%s` name. %s", reviewPath, gateFindingsPath, routedDecisionsLine)
	}
	if rerun.Reason == "" {
		return work
	}
	return work + "\n\n" + fixRerunStatement(rerun)
}

// fixRerunStatement tells a fixer it runs again over a review an earlier fixer session worked, and why.
// It names the earlier session's archived report when there is one, so the fixer can carry its dispositions over.
func fixRerunStatement(rerun FixRerun) string {
	earlier, carryOver := "An earlier fixer session over this review ended without a fixer-report", "."
	if rerun.Report != "" {
		earlier = fmt.Sprintf("An earlier fixer session over this review wrote a fixer-report, now set aside as `%s`", rerun.Report)
		carryOver = ", carrying over each of its dispositions that still applies."
	}
	return fmt.Sprintf("This fix runs again, not for new work. %s; the reason: %s. "+
		"The target may already hold that session's changes: check each finding against the target as it stands, "+
		"keep each change that holds, and write the fixer-report afresh%s", earlier, rerun.Reason, carryOver)
}

// routedDecisionsLine tells a fixer the review's decision-class findings went to the run's parent, not to it.
// That holds until the parent's ruling on one reaches the fixer during the round.
const routedDecisionsLine = "Those went to your parent, who makes each call: you neither fix, dispute nor defer them, and your fixer-report leaves them out, " +
	"until your parent's ruling on one reaches you this round, which the parent ruling rule below covers."

// focusDirectiveBlock renders the focus-directive stencil for engine and focusPath.
// The result is the value injected as the explore step's optional focus_directive marker.
// An empty focusPath returns "" without reading anything:
// the round has no directive, and the marker renders as nothing.
func focusDirectiveBlock(stencilsDir, engine, focusPath string) (string, error) {
	if focusPath == "" {
		return "", nil
	}
	block, err := fillInstruction(stencilsDir, engine, "burler-focus-directive", map[string]string{"focus_path": focusPath}, nil)
	if err != nil {
		return "", err
	}
	return string(block), nil
}

// focusMarkerName is the marker the explore stencil carries for the focus directive block.
// The value-map key, optional-names entry and literal all derive from this name, so they cannot drift apart.
const focusMarkerName = "focus_directive"

// warnIfFocusMarkerAbsent logs a Warn when a round computed a focus directive,
// but the explore stencil carries no marker to render it into.
// focusBlock is the rendered directive text, not the focus path:
// an empty block means the round has no directive, so there is nothing to lose and nothing to warn about.
// Otherwise, when template does not contain the marker literal, it logs the stencil and the marker,
// and the message points the operator at "lym stencil diff" and "lym stencil sync".
// It never errors, and the round proceeds without the focus text.
func warnIfFocusMarkerAbsent(template []byte, stencilName, focusBlock string) {
	if focusBlock == "" {
		return
	}
	literal := "{{." + focusMarkerName + "}}"
	if bytes.Contains(template, []byte(literal)) {
		return
	}
	logger.Warn("burler: stencil is missing the focus directive marker; a computed directive will render as nothing -- see \"lym stencil diff\" and \"lym stencil sync\"", "stencil", stencilName, "marker", literal)
}

// formatFileSet renders a FileSet as the template expects.
// Each path is one backtick-wrapped bullet, and a directory entry is annotated "(a directory — everything under it)".
// The Instructions text follows the bullets when it is non-empty.
// fs.Paths are assumed already validated to exist.
// The directory check therefore reports a real answer rather than guessing from the path string.
func formatFileSet(fs FileSet) string {
	var b strings.Builder
	for _, p := range fs.Paths {
		b.WriteString("- `")
		b.WriteString(p)
		b.WriteString("`")
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			b.WriteString(" (a directory — everything under it)")
		}
		b.WriteString("\n")
	}
	if strings.TrimSpace(fs.Instructions) != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(fs.Instructions)
	}
	return b.String()
}

// fixScopeRules returns the write-surface and git-discipline prose for p's FixScope.
// FixScopeSource gets the commit rules.
// The write surface is the working tree.
// Each finding gets its own commit.
// The fixer forms the groups before it starts fixing.
// Findings that change a file in common share one joint commit, and groups chain through a shared finding.
// A finding that reaches a file an earlier commit already changed is committed on its own.
// Green is a passing gate call, which greenCallRule renders by guardsAccepted.
// Each commit names its own paths, so an entry staged for another finding stays out of it.
// It never pushes.
// FixScopeOverlay gets the overlay rules.
// The write surface is exactly the target paths plus the fixer-report, never the review file.
// It runs no git at all, since the loop owner commits.
// p.FixScope is assumed already validated to one of the two legal values.
func fixScopeRules(p *Profile, guardsAccepted bool) string {
	switch p.FixScope {
	case FixScopeSource:
		return "Write surface: the working tree in this task worktree — the files the " +
			"findings point at, plus whatever the discipline requires in the same change (a " +
			"test that would have caught the bug, the module doc).\n\n" +
			"Except for a group below, you commit each finding's fix on its own, once green, before starting the next finding. " +
			greenCallRule(guardsAccepted) +
			"Commit message format: `<module-or-target>: fix <finding-id> — <one-line " +
			"what/why>`.\n\n" +
			"Each commit takes only the paths its findings changed. " +
			"Stage a new file with `git add -- <path>`, then commit with `git commit -m <message> -- <paths>`, " +
			"naming every path the commit's findings changed, a removed one included; " +
			"never run a bare `git commit`, `git commit -a` or `git add -A`. " +
			"An entry staged for another finding, such as a removal by `git rm`, then stays out of the commit.\n\n" +
			"Before you start fixing, form the groups from the files the findings' location and " +
			"fix keys name. Findings whose changes touch a file in common form one group, and groups " +
			"chain: a finding whose change touches a file any member of a group changes joins that " +
			"whole group, so every finding lands in exactly one commit. Fix a group's findings " +
			"together and commit them, once green, as one commit whose subject names every id in " +
			"it: `<module-or-target>: fix <finding-id>, <finding-id> — <one-line what/why>`. " +
			"A finding that shares no changed file with another keeps its own commit. " +
			"A finding whose change reaches a file an earlier commit already changed is committed " +
			"on its own, never folded into that commit. " +
			"Before each commit, check the comments you changed with " +
			"`lym loom lint-comments --base <the merge base of HEAD with the parent tip>`, " +
			"which lints the working tree from the commit the verify gate lints comments from. Never push."
	case FixScopeOverlay:
		var lensReports string
		if p.FixFan != "" {
			lensReports = " and the self-check's lens reports"
		}
		return fmt.Sprintf(
			"Write surface: exactly the target paths%s plus the fixer-report (`%s`)%s — "+
				"nothing else — and you run no git commands at all; the loop owner commits "+
				"these files at the round boundary.",
			namedTargetPaths(p.Target.Paths), p.FixerReportPath, lensReports)
	default:
		// Validation rejects every other value before the prompt is composed, so this branch is unreachable in practice.
		// It exists so the switch fails loud, not silently renders an empty fix-scope block.
		// That matters only if that invariant is ever violated.
		return fmt.Sprintf("burler: internal error: unknown FixScope %q", p.FixScope)
	}
}

// greenCallRule returns the sentences that say which gate call a source fixer must see pass before it commits.
// With guardsAccepted the call carries `--guards` and names the changed Go packages as targets.
// Without it the hub's gate refuses `--guards`, so the call names neither the flag nor a target.
// Either text ends in a space, so the next sentence follows it directly.
func greenCallRule(guardsAccepted bool) string {
	if !guardsAccepted {
		return "Green means a `lym gate test` call with no target passes, so the call takes the scope its diff computes. " +
			"The hub's scoper refuses `--guards`, so the call never names it. "
	}
	return "Green means a `lym gate test --guards` call passes, " +
		"naming as targets the Go packages the fix changed, or no target when it changed no Go package, " +
		"so the call takes the scope its diff computes. " +
		"`--guards` also runs the repository's guard tests outside the changed packages, " +
		"which a call over those packages alone never runs. "
}

// namedTargetPaths returns paths as a parenthesised, backtick-wrapped list led by a space, or "" when there are none.
func namedTargetPaths(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	quoted := make([]string, len(paths))
	for i, path := range paths {
		quoted[i] = "`" + path + "`"
	}
	return " (" + strings.Join(quoted, ", ") + ")"
}

// toolUseRules returns the evidence-gathering prose of the explore and review steps.
// With toolUse true, it authorizes driving the real substrate.
// With toolUse false, it restricts those steps to read-only analysis.
func toolUseRules(toolUse bool) string {
	if toolUse {
		return "Drive the real substrate: build, run, test what you review — this is where " +
			"the real defects hide."
	}
	return "Read-only analysis in the explore and review steps: read files, run nothing."
}

// priorFindingsHeading is the heading line that opens the prior-findings block of a round with a round context.
// No other prior-rounds text holds it as a line of its own.
const priorFindingsHeading = "### Prior findings"

// heldByParentMark marks a prior finding that the run's parent rules on, not the fixer.
const heldByParentMark = "held by the parent: the run's parent rules on this finding"

// inScopeMark marks a held prior finding that the run's parent ruled in scope, so this round's fixer takes it.
const inScopeMark = "ruled in scope by the parent: the task's record already asks for it, so carry it as fixer work with a class other than decision, or resolve it once the code does it"

// narrowedByRulingMark marks an in-scope prior finding of a round whose context lists rulings recorded since,
// so a ruling that leaves part of the work unbuilt narrows the in-scope call.
const narrowedByRulingMark = "narrowed by any ruling listed below that bears on it: carry only what the rulings leave to build " +
	"and quote the ruling in the carried finding's fix, and when they leave nothing to build, " +
	"resolve the finding and quote the ruling in the entry's answer"

// amendsPlanMark leads an added decision record entry that is pending as a plan amendment.
const amendsPlanMark = "(amends the plan) "

// rulingReportLabel labels a `ruling` disposition.
// It is the fixer's report of a ruling that reached it, never the parent's answer.
const rulingReportLabel = "the fixer's report of a ruling that reached it, never the parent's answer"

// priorRoundsBlock returns the prior-rounds value of the review step.
// A profile with a round context gets the prior-findings block.
// A profile with no prior-round files gets the first-round fallback.
// A profile with prior-round files gets a bullet list of the prior review and fixer-report paths.
// That list is followed by the clean-room rule.
func priorRoundsBlock(p *Profile) string {
	block := priorRoundsBase(p)
	if p.HaltReason == "" {
		return block
	}
	return block + "\n\n" + haltReasonBlock(p.HaltReason)
}

// haltReasonHeading is the heading line that opens the halt-reason block.
const haltReasonHeading = "### Plan executor halt"

// haltReasonBlock renders the block that makes the reviewer raise the plan executor's halt reason as a finding.
// The reason is quoted verbatim.
func haltReasonBlock(reason string) string {
	var b strings.Builder
	b.WriteString(haltReasonHeading)
	b.WriteString("\n\n")
	b.WriteString("The plan executor halted with the reason quoted below, and the run was sent back to plan review.\n")
	fmt.Fprintf(&b, "Raise it as a BLOCKING finding with `origin: %s`, located on the card or file it names,\n", WebsterOrigin)
	b.WriteString("whose fix is the plan edit the reason asks for.\n")
	b.WriteString("When the plan already does what the reason asks, raise no finding and say so in the review summary.\n\n")
	b.WriteString("> ")
	b.WriteString(strings.ReplaceAll(strings.TrimRight(reason, "\n"), "\n", "\n> "))
	return b.String()
}

// priorRoundsBase returns the prior-rounds text of p before any halt-reason block.
func priorRoundsBase(p *Profile) string {
	if p.Round != nil {
		return priorFindingsBlock(p.Round)
	}
	if len(p.PriorReviews) == 0 && len(p.PriorFixerReports) == 0 {
		return "This is the first round — no prior round files exist."
	}

	var b strings.Builder
	b.WriteString("Prior-round files exist:\n\n")
	for _, r := range p.PriorReviews {
		b.WriteString("- review: `")
		b.WriteString(r)
		b.WriteString("`\n")
	}
	for _, f := range p.PriorFixerReports {
		b.WriteString("- fixer-report: `")
		b.WriteString(f)
		b.WriteString("`\n")
	}
	b.WriteString("\nForm your OWN findings first; only AFTER your review is saved may you " +
		"read the prior rounds' files, to confirm previously-fixed behaviors have not " +
		"regressed and to re-evaluate their deferred and disputed items. " +
		"If you re-raise a finding a prior fixer-report disputed, state in that finding's " +
		"**Issue:** why the dispute's evidence does not hold, amending the matching " +
		"finding in your saved review before you end your turn.")
	return b.String()
}

// priorFindingsBlock renders round as the prior-findings block.
// The block names the files of the round before and says whether this round is incremental.
// It lists each prior finding with the fixer's disposition of it, and the decision-record entries added since.
// An entry that amends the plan is listed and marked whether it was added since or earlier.
// The rulings recorded since are listed after the entries.
func priorFindingsBlock(round *RoundContext) string {
	var b strings.Builder
	b.WriteString(priorFindingsHeading)
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "The previous round's review is `%s` and its fixer-report is `%s`.", round.PriorReviewPath, round.PriorFixerReportPath)
	if round.ChangesPath != "" {
		fmt.Fprintf(&b, " The files the fixes changed are listed in `%s`.", round.ChangesPath)
	}
	b.WriteString("\n")
	if round.Incremental {
		b.WriteString("This round is incremental.\n")
	} else {
		b.WriteString("This round is a full round.\n")
	}
	b.WriteString("\n")
	for _, prior := range round.Prior {
		writePriorFinding(&b, prior, len(round.Rulings) > 0)
	}
	b.WriteString("\n")
	writeEntry := func(text string) {
		b.WriteString("- ")
		if slices.Contains(round.AmendingTexts, text) {
			b.WriteString(amendsPlanMark)
		}
		b.WriteString(strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "\n  "))
		b.WriteString("\n")
	}
	if len(round.AddedTexts) == 0 {
		b.WriteString("No entry was added to the decision record since the previous round.\n")
	} else {
		b.WriteString("Entries added to the decision record since the previous round:\n\n")
		for _, text := range round.AddedTexts {
			writeEntry(text)
		}
	}
	// An amendment pending since an earlier round stays in force until the plan carries it, so it stays in the prompt.
	var carriedAmendments []string
	for _, text := range round.AmendingTexts {
		if !slices.Contains(round.AddedTexts, text) {
			carriedAmendments = append(carriedAmendments, text)
		}
	}
	if len(carriedAmendments) > 0 {
		b.WriteString("\nEntries added in an earlier round that still amend the plan:\n\n")
		for _, text := range carriedAmendments {
			writeEntry(text)
		}
	}
	if len(round.AmendingTexts) > 0 {
		b.WriteString("\nThe entries marked as amending the plan amend the approved plan.\n")
		b.WriteString("A new BLOCKING finding on a card an amending entry names is admitted whether or not the changes file lists that card.\n")
		b.WriteString("Raise one on each named card that does not yet carry the amendment.\n")
	}
	if len(round.Rulings) > 0 {
		b.WriteString("\nRulings recorded in the decision record since the previous round, each a call made once the task's scope closed:\n\n")
		for _, text := range round.Rulings {
			b.WriteString(strings.TrimRight(text, "\n"))
			b.WriteString("\n")
		}
		b.WriteString("\nA ruling bearing on a finding narrows what is left to build for it, a finding the parent ruled in scope included.\n")
		b.WriteString("A finding held by the parent and not ruled in scope keeps the held rule whatever the rulings say: " +
			"resolve it only by quoting an added entry's title, otherwise carry it with its class.\n")
		b.WriteString("Check a ruling's premise against the code before you narrow or resolve a finding on it.\n")
		b.WriteString("When the code shows the premise false, do not narrow the finding: " +
			"carry all it asks that the code does not yet do, and quote the ruling and the evidence in the carried finding's `fix`.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// writePriorFinding writes one prior finding and the fixer's disposition of it as a bullet with sub-bullets.
// rulingsListed marks a block that lists rulings recorded since, which can narrow an in-scope finding.
func writePriorFinding(b *strings.Builder, prior PriorFinding, rulingsListed bool) {
	finding := prior.Finding
	fmt.Fprintf(b, "- `%s` — %s, %s, `%s`\n", finding.ID, finding.Severity, finding.Class, finding.Location)
	fmt.Fprintf(b, "  - summary: %s\n", finding.Summary)
	fmt.Fprintf(b, "  - fix: %s\n", finding.Fix)
	switch {
	case prior.InScope:
		fmt.Fprintf(b, "  - %s\n", inScopeMark)
		if rulingsListed {
			fmt.Fprintf(b, "  - %s\n", narrowedByRulingMark)
		}
	case prior.Held:
		fmt.Fprintf(b, "  - %s\n", heldByParentMark)
	}
	disposition := prior.Disposition
	switch {
	case disposition == nil:
		b.WriteString("  - fixer disposition: no disposition\n")
	case disposition.Disposition == DispositionDisputed:
		fmt.Fprintf(b, "  - fixer disposition: disputed on the ground %q\n", disposition.Ground)
		fmt.Fprintf(b, "    - rebuttal: %s\n", disposition.Rebuttal)
		for _, item := range disposition.Evidence {
			fmt.Fprintf(b, "    - evidence: %s\n", item)
		}
	case disposition.Disposition == DispositionRuling:
		fmt.Fprintf(b, "  - fixer disposition: ruling, %s\n", rulingReportLabel)
		fmt.Fprintf(b, "    - reason: %s\n", disposition.Reason)
	default:
		fmt.Fprintf(b, "  - fixer disposition: %s\n", disposition.Disposition)
		if disposition.Reason != "" {
			fmt.Fprintf(b, "    - reason: %s\n", disposition.Reason)
		}
	}
}

// clusterRulesBlock renders the review step's cluster-rules value for engine from the cluster stencils.
// When p carries no ClusterFan, the value is the solo part's body.
// Otherwise it is the fanned part, filled with p's lens list and the lens report path beside p's review.
// The lens report spec path is resolved under specsDir.
// An assistant's fanned part is its own, whose spawn and in-turn wait come from engine's engine block.
// The value carries no trailing newline, since the review step's marker sits on a line of its own.
// Its clusterLenses are assumed already resolved, and this function never resolves them itself.
func clusterRulesBlock(stencilsDir, specsDir, engine string, p *Profile) (string, error) {
	name, values := "burler-cluster-solo", map[string]string(nil)
	if p.ClusterFan != "" {
		member := "fork"
		name = "burler-cluster-fan"
		if p.assistant {
			name, member = assistClusterFanStencil, "subagent"
		}
		values = map[string]string{
			"fan_member":            member,
			"lens_list":             lensList(p.clusterLenses),
			"lens_report_path":      lensreport.PathPattern(p.ReviewPath),
			"lens_report_spec_path": stencilstore.Path(specsDir, lensreport.SpecName),
		}
	}
	rules, err := fillInstruction(stencilsDir, engine, name, values, nil)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(rules), "\n"), nil
}

// forkReadingBlock renders the fork-reading stencil for engine, as the explore step's optional fork_reading marker.
// A round with no ClusterFan returns "" without reading anything.
// The value leads with the blank line that separates it from the tool-use rules.
// The stencil loader drops a stencil's leading blank lines, so this function adds the separator itself,
// and the trailing newline is left to the explore stencil.
func forkReadingBlock(stencilsDir, engine string, p *Profile) (string, error) {
	if p.ClusterFan == "" {
		return "", nil
	}
	reading, err := fillInstruction(stencilsDir, engine, "burler-fork-reading", nil, nil)
	if err != nil {
		return "", err
	}
	return "\n\n" + strings.TrimRight(string(reading), "\n"), nil
}

// diffPiecesBlock renders the diff-pieces stencil for engine, as the explore step's optional diff_pieces marker.
// It lists pieces, and a round with no piece returns "" without reading anything.
// The value leads with the blank line that separates it from the target,
// and its trailing newline is left to the explore stencil.
func diffPiecesBlock(stencilsDir, engine string, pieces []diffPiece) (string, error) {
	if len(pieces) == 0 {
		return "", nil
	}
	block, err := fillInstruction(stencilsDir, engine, "burler-diff-pieces", map[string]string{"piece_list": formatDiffPieces(pieces)}, nil)
	if err != nil {
		return "", err
	}
	return "\n\n" + strings.TrimRight(string(block), "\n"), nil
}

// selfCheckBlock renders the fix self-check stencil for engine, for the fix step's optional self_check marker.
// A profile with no FixFan returns "" without reading anything.
// Otherwise it fills the stencil with the deployed fix-check rubric path and p's fixer lenses.
// The lens report path pattern derives from p's fixer report, and the spec path lies under specsDir.
// it ends in a blank line, which the fix step relies on to set off the heading that follows its marker.
// p.fixLenses is assumed already resolved by (*Profile).validateFix.
func selfCheckBlock(stencilsDir, specsDir, engine string, p *Profile) (string, error) {
	if p.FixFan == "" {
		return "", nil
	}
	block, err := fillInstruction(stencilsDir, engine, "burler-fix-self-check", map[string]string{
		"rubric_path":           stencilstore.Path(stencilsDir, "burler-fix-check-rubric"),
		"fan_member":            "fork",
		"lens_list":             lensList(p.fixLenses),
		"lens_report_path":      lensreport.PathPattern(p.FixerReportPath),
		"lens_report_spec_path": stencilstore.Path(specsDir, lensreport.SpecName),
	}, nil)
	if err != nil {
		return "", err
	}
	return string(block), nil
}

// lensList renders resolved as one "- <name>: <text>" bullet per lens in fan order, each bullet ending in a newline.
func lensList(resolved []lenses.Lens) string {
	var list strings.Builder
	for _, lens := range resolved {
		list.WriteString("- ")
		list.WriteString(lens.Name)
		list.WriteString(": ")
		list.WriteString(lens.Text)
		list.WriteString("\n")
	}
	return list.String()
}
