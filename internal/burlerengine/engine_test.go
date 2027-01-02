// engine_test.go drives the engine's Review, Fix and Resume through one flow against a fake shuttle.

package burlerengine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEngine_ReviewFixAndResume(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("review seat", flowReviewSeat)
	t.Run("fix seat", flowFixSeat)
	t.Run("accepted review and its fix", flowAcceptedReviewAndFix)
	t.Run("fix work", flowFixWork)
	t.Run("probe and resume the review", flowResumeReview)
	t.Run("probe and resume the fix", flowResumeFix)
	t.Run("assisted round", flowAssistedRound)
	t.Run("run errors", flowRunErrors)
}

// flowGeometry returns a geometry with root as its worktree and anchor, specs under root and claude as default engine.
func flowGeometry(root string) Geometry {
	return Geometry{WorktreeRoot: root, AnchorPath: root, Shortname: "tst", Slug: "slug", SpecsDir: filepath.Join(root, "specs"), DefaultEngine: "claude"}
}

// readInstructions returns the joined content of the files pattern matches.
func readInstructions(t *testing.T, pattern string) string {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) == 0 {
		t.Fatalf("Glob(%s) = %v, %v; want the composed files", pattern, paths, err)
	}
	var all strings.Builder
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s) = %v; want nil", path, err)
		}
		all.Write(data)
	}
	return all.String()
}

// flowReviewSeat covers the reviewer seat of a solo, a cluster and a parent-review round.
func flowReviewSeat(t *testing.T) {
	t.Parallel()
	opts := RunOpts{
		Review:    shuttleengine.ModelChoice{Engine: "b", Model: "haiku", Effort: "low", Version: "5"},
		Fix:       shuttleengine.ModelChoice{Model: "opus", Effort: "high"},
		Timeout:   5 * time.Minute,
		Round:     "1",
		ReviewKey: shuttleengine.ModelKey{Module: "loom", Key: "discussion_reviewer_model"},
	}
	skills := []string{"scribe:golang-testing", "scribe:testing"}
	const bullet = "- `PATTERN-example-entry` — adds: the new rule text"
	rows := []struct {
		name, fan, rolePrefix, declared, wantRole string
		segment, wantSegment                      segmentcolor.Segment
		codeRound                                 bool
		parentAsk                                 int
		wantSkills                                []string
	}{
		{name: "a solo non-code round with a declared PATTERN change", declared: bullet, wantRole: reviewHalfRole, wantSegment: segmentcolor.Review},
		{name: "a cluster code round of the merge segment", fan: "standard", rolePrefix: "merge", segment: segmentcolor.Merge, codeRound: true, wantRole: "merge-" + reviewHalfRole, wantSegment: segmentcolor.Merge, wantSkills: skills},
		{name: "a parent-review round", parentAsk: 3, wantRole: reviewHalfRole, wantSegment: segmentcolor.Review},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p := newTestProfile(t, profileOptions{})
			p.ClusterFan, p.Segment, p.RolePrefix, p.LanguageSkills = tt.fan, tt.segment, tt.rolePrefix, tt.codeRound
			audit := &shuttleengine.ForkAudit{Forks: []shuttleengine.ForkReport{{TranscriptPath: "fork-1"}}, Target: &shuttleengine.ForkTarget{}}
			shuttle := doneReview(approvedReview)
			shuttle.review.result.ForkAudit, shuttle.review.result.Engine = audit, "claude"
			geom := flowGeometry(root)
			geom.RepoRoot = root
			if tt.declared != "" {
				geom.PatternRecordPath = writeDeclaredPatternRecord(t, root, tt.declared)
			}
			e := New(shuttle, geom, testFanConfig("style"), newTestStencilsDir(t), "", skills)
			roundOpts := opts
			roundOpts.ParentAsk = tt.parentAsk

			got, err := e.Review(p, roundOpts)

			// The parent coverage entry never passes on its cap, so only a round without an ask is sure to be accepted.
			if tt.parentAsk == 0 && (err != nil || got.Verdict != VerdictApproved || got.Review.Engine != "claude") {
				t.Errorf("Review() = %+v, %v; want the approved review from the reviewer's engine", got, err)
			}
			if tt.fan != "" && (got.ForkAudit != audit || len(got.ClusterWarnings) != 1 || !slices.Equal(got.Lenses, []string{"style"})) {
				t.Errorf("audit %v, warnings %v, lenses %v; want the clean audit, its warning and [style]", got.ForkAudit, got.ClusterWarnings, got.Lenses)
			}
			instructions := readInstructions(t, filepath.Join(root, ".lym", "burler", "review-*", "*"))
			if !strings.Contains(instructions, tt.declared) {
				t.Errorf("review instruction files lack the declared bullet %q", tt.declared)
			}
			if spec := stencilstore.Path(geom.SpecsDir, lensreport.SpecName); tt.fan != "" && !strings.Contains(instructions, spec) {
				t.Errorf("review instruction files lack the lens-report spec path %q", spec)
			}
			if want := []string{tt.wantRole}; !slices.Equal(shuttle.started, want) {
				t.Fatalf("started seats = %v; want %v, the one chair", shuttle.started, want)
			}
			spec := shuttle.specs[tt.wantRole]
			if spec.Prompt == "" || !slices.Equal(spec.OutputFiles, []string{filepath.Join(root, "review.md")}) || !slices.Equal(spec.Skills, tt.wantSkills) {
				t.Errorf("spec prompt %q, outputs %v, skills %v; want a prompt, the review file and %v", spec.Prompt, spec.OutputFiles, spec.Skills, tt.wantSkills)
			}
			if spec.Segment != tt.wantSegment || spec.ConfigRole != agentconfig.RoleBurler || spec.ForkSubagents != (tt.fan != "") {
				t.Errorf("spec segment %q role %q forks %v; want %q, %q, %v", spec.Segment, spec.ConfigRole, spec.ForkSubagents, tt.wantSegment, agentconfig.RoleBurler, tt.fan != "")
			}
			if spec.ModelChoice != opts.Review || spec.Timeout != opts.Timeout || spec.Round != opts.Round || spec.Interactive {
				t.Errorf("spec model %+v timeout %v round %q interactive %v; want the opts' review choice, timeout and round", spec.ModelChoice, spec.Timeout, spec.Round, spec.Interactive)
			}
			if want := geom.RepoRoot; tt.fan != "" && spec.ForkTargetDir != want || tt.fan == "" && spec.ForkTargetDir != "" {
				t.Errorf("spec fork target = %q; want %q for a fan and none for a solo round", spec.ForkTargetDir, want)
			}
			if seat := p.reviewTable(opts, nil, nil).Seats[0]; seat.ModelKey != opts.ReviewKey {
				t.Errorf("reviewer seat ModelKey = %+v; want opts.ReviewKey %+v", seat.ModelKey, opts.ReviewKey)
			}
			gate := shuttle.gates[tt.wantRole]
			wantEntries := 2
			if tt.parentAsk > 0 {
				wantEntries = 3
			}
			if len(gate) != wantEntries || gate[0].Name != "review" || !gate[0].PassOnCap || gate[0].Attempts != reviewGateAttempts {
				t.Fatalf("gate = %+v; want %d entries, the review-parse entry first, passing on its cap", gate, wantEntries)
			}
			if gate[1].Name != "round" || !gate[1].PassOnCap || gate[1].Attempts != roundCheckGateAttempts || gate[1].Gate == nil {
				t.Errorf("gate[1] = %+v; want the round-check entry, passing on its cap", gate[1])
			}
			if tt.parentAsk > 0 && (gate[2].Name != ParentCoverageEntryName || gate[2].PassOnCap || gate[2].Attempts <= 0 || gate[2].Gate == nil) {
				t.Errorf("gate[2] = %+v; want the parent coverage entry, which never passes on its cap", gate[2])
			}
		})
	}
}

// flowFixSeat covers the fix of a review holding only a NIT finding, with a single fixer and with a twill one.
func flowFixSeat(t *testing.T) {
	t.Parallel()
	for name, twill := range map[string]bool{"single fixer": false, "twill fixer": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, p, digest := newFixCase(t, nitReview)
			filekit.WriteIn(t, root, "focus.md", "focus text")
			p.FixScope, p.FocusDirective, p.PriorReviews = FixScopeOverlay, "focus.md", []string{"prior-review.md"}
			p.Segment, p.RolePrefix, p.LanguageSkills = segmentcolor.Merge, "merge", true
			if twill {
				p.FixFan = "standard"
			}
			fixRole := "merge-" + fixHalfRole
			cfg := testFanConfig("style", "security")
			shuttle := &fakeShuttle{fix: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: "nothing fixed"}}
			stencilsDir, geom := newTestStencilsDir(t), flowGeometry(root)
			e := New(shuttle, geom, cfg, stencilsDir, "", []string{"scribe:golang-testing"})
			var gateCalls int
			opts := RunOpts{
				Review:  shuttleengine.ModelChoice{Model: "haiku"},
				Fix:     shuttleengine.ModelChoice{Engine: "b", Model: "opus", Effort: "high", Version: "5"},
				Timeout: 5 * time.Minute,
				Round:   "1",
				Gate:    gateOf("build", shuttleengine.GateResult{Findings: "build broke"}, nil, &gateCalls),
				Rerun:   FixRerun{Reason: "the round halted", Report: filepath.Join(root, "old-fixer-report.md")},
			}
			if twill {
				opts.FixKey = shuttleengine.ModelKey{Module: "loom", Key: "discussion.fixer_model"}
				opts.FixFanKey = "loom.discussion.fixer_fan"
			}
			resolved := p
			if err := resolved.validateFix(root, cfg); err != nil {
				t.Fatalf("validateFix() = %v; want nil", err)
			}

			got, err := e.Fix(p, opts, digest)

			if err != nil || got.Outcome != shuttleengine.OutcomeDone || got.Skipped {
				t.Fatalf("Fix() = %+v, %v; want done and not skipped, since the review holds a finding", got, err)
			}
			if want := []string{fixRole}; !slices.Equal(shuttle.started, want) {
				t.Fatalf("started seats = %v; want %v, the one chair", shuttle.started, want)
			}
			report := filepath.Join(root, "fixer-report.md")
			spec := shuttle.specs[fixRole]
			if !slices.Equal(spec.OutputFiles, []string{report}) || !slices.Equal(spec.Skills, []string{"scribe:golang-testing"}) || spec.ConfigRole != agentconfig.RoleBurler {
				t.Errorf("spec outputs %v skills %v role %q; want the fixer report, the language skills and %q", spec.OutputFiles, spec.Skills, spec.ConfigRole, agentconfig.RoleBurler)
			}
			if spec.Segment != segmentcolor.Merge || spec.Interactive || spec.ForkSubagents != twill {
				t.Errorf("spec segment %q interactive %v forks %v; want merge, not interactive, forking %v", spec.Segment, spec.Interactive, spec.ForkSubagents, twill)
			}
			if want := []string{root}; !slices.Equal(spec.TentFolders, want) {
				t.Errorf("spec tent folders = %q; want %q, the folder of the overlay's target", spec.TentFolders, want)
			}
			if spec.ModelChoice != opts.Fix || spec.Timeout != opts.Timeout || spec.Round != opts.Round {
				t.Errorf("spec model %+v timeout %v round %q; want the opts' fix choice, timeout and round", spec.ModelChoice, spec.Timeout, spec.Round)
			}
			if seat := resolved.fixTable(opts, nil, nil).Seats[0]; seat.ModelKey != (shuttleengine.ModelKey{}) || seat.ForkSubagents != twill {
				t.Errorf("fixer seat model key %+v forks %v; want the zero key and forks %v", seat.ModelKey, seat.ForkSubagents, twill)
			}

			gate := shuttle.gates[fixRole]
			if len(gate) != 2 || gate[0].Name != "build" || gate[1].Name != "fixer-report" || gate[1].Attempts != 3 || !gate[1].PassOnCap {
				t.Fatalf("gate = %+v; want the opts' entry, then the fixer-report entry with 3 attempts and PassOnCap", gate)
			}
			failed, err := gate[0].Gate()
			if err != nil || !strings.Contains(failed.Findings, "build broke") || !strings.Contains(failed.Findings, report) {
				t.Errorf("wrapped gate result = %+v, %v; want the findings plus the instruction to rewrite the fixer report", failed, err)
			}
			terminal := shuttleengine.GateResult{Findings: "budget stop", Terminal: true}
			stopped, err := repairReportBeforeGate(func() (shuttleengine.GateResult, error) { return terminal, nil }, report)()
			if err != nil || stopped != terminal {
				t.Errorf("wrapped terminal gate result = %+v, %v; want it unchanged, since no repair follows a terminal stop", stopped, err)
			}

			files := fixInstructionFiles(t, root)
			fixStep, format := files["instruction-fix.md"], files["review-format.md"]
			for _, want := range []string{filepath.Join(root, "review.md"), filepath.Join(root, "target.txt")} {
				requireContains(t, fixStep+spec.Prompt, want)
			}
			if format == "" {
				t.Errorf("review-format.md is empty; want the review-file format written")
			}
			singleStep, err := stencil.FillWith(bytes.ReplaceAll(stencils.BurlerStepFix, []byte("{{.self_check}}"), nil), fixStepIncludes(), map[string]string{
				"work":              fixWork(resolved.ReviewPath, "", false, opts.Rerun),
				"fix_scope_rules":   fixScopeRules(&resolved, false),
				"review_path":       resolved.ReviewPath,
				"fixer_report_path": resolved.FixerReportPath,
			}, []string{friction.MarkerName, designHandoffMarker})
			if err != nil {
				t.Fatalf("stencil.FillWith(fix step without self_check) = %v; want nil", err)
			}
			for _, absent := range []string{p.Rubric, filepath.Join(root, "fasit.txt"), "focus text", "prior review", filepath.Join(root, "prior-review.md"), "## Constraints"} {
				if strings.Contains(spec.Prompt+fixStep+format, absent) {
					t.Errorf("fixer prompt and files contain %q; want none of the rubric, fasit, PATTERN directive, focus file or prior rounds", absent)
				}
			}
			if !twill {
				if fixStep != string(singleStep) || got.Lenses != nil {
					t.Errorf("single fix step = %q, lenses %v; want the fix stencil without the self_check marker, %q, and no lenses", fixStep, got.Lenses, singleStep)
				}
				return
			}
			requireContains(t, fixStep, stencilstore.Path(stencilsDir, "burler-fix-check-rubric"))
			requireContains(t, fixStep, "verbatim to `"+lensreport.PathPattern(report)+"`")
			requireContains(t, fixStep, "`"+stencilstore.Path(geom.SpecsDir, lensreport.SpecName)+"` defines")
			requireContains(t, findLineContaining(fixStep, "Write surface"), "and the self-check's lens reports")
			style, security := strings.Index(fixStep, "- style: style prose"), strings.Index(fixStep, "- security: security prose")
			if fixStep == string(singleStep) || style == -1 || style >= security {
				t.Errorf("twill fix step = %q; want the self-check part with the style bullet before the security one", fixStep)
			}
			if !slices.Equal(got.Lenses, []string{"style", "security"}) || !slices.Equal(got.Warnings, []string{"twill fixer spawned 0 fork(s) for 2 lens(es)"}) {
				t.Errorf("lenses %v warnings %v; want the fan's two and the missing-fork warning", got.Lenses, got.Warnings)
			}
		})
	}
}

// flowAcceptedReviewAndFix covers an accepted blocking review and its fix, and the refusals of a review.
func flowAcceptedReviewAndFix(t *testing.T) {
	t.Parallel()
	root, p := newTestProfile(t, profileOptions{})
	shuttle := doneReview(blockingReview)
	shuttle.fix = halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: "fixed"}
	e := newEngineForTest(t, root, shuttle)

	review, err := e.Review(p, RunOpts{})

	sum := sha256.Sum256([]byte(blockingReview))
	if err != nil || review.Verdict != VerdictBlocking || review.Digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("Review() = %+v, %v; want an accepted blocking review with its bytes' SHA-256", review, err)
	}
	if len(review.Findings) != 1 || review.Findings[0].Fix != "change the color in target.txt:1" {
		t.Errorf("Findings = %+v; want one finding carrying its fix", review.Findings)
	}
	if _, err := e.Fix(p, RunOpts{}, "stale"); !errors.Is(err, ErrReviewChanged) || len(shuttle.started) != 1 {
		t.Errorf("Fix(stale digest) error = %v, started %v; want ErrReviewChanged before any fixer", err, shuttle.started)
	}
	if fix, err := e.Fix(p, RunOpts{}, review.Digest); err != nil || fix.Outcome != shuttleengine.OutcomeDone || len(shuttle.started) != 2 {
		t.Errorf("Fix() = %+v, %v; want a spawned fixer done", fix, err)
	}

	// The round's own gate entries hold an approval alone: a blocking review stands without them.
	for _, tt := range []struct {
		name, review string
		gate         shuttleengine.GateResult
		wantVerdict  Verdict
		wantJudged   bool
	}{
		{name: "an approval the gate fails", review: approvedReview, gate: shuttleengine.GateResult{Findings: "no finished test call"}, wantJudged: true},
		{name: "an approval the gate passes", review: approvedReview, gate: shuttleengine.GateResult{Passed: true}, wantVerdict: VerdictApproved, wantJudged: true},
		{name: "a blocking review", review: blockingReview, gate: shuttleengine.GateResult{Findings: "no finished test call"}, wantVerdict: VerdictBlocking},
	} {
		root, p := newTestProfile(t, profileOptions{})
		var calls int
		got, err := newEngineForTest(t, root, doneReview(tt.review)).Review(p, RunOpts{Gate: gateOf("tests", tt.gate, nil, &calls)})
		if got.Verdict != tt.wantVerdict || (err != nil) != (tt.wantVerdict == "") || (calls > 0) != tt.wantJudged {
			t.Errorf("%s: Review() = verdict %q, %v after %d gate calls; want verdict %q, the gate asked = %t", tt.name, got.Verdict, err, calls, tt.wantVerdict, tt.wantJudged)
		}
	}

	t.Run("an unparseable review is refused", func(t *testing.T) {
		t.Parallel()
		root, p := newTestProfile(t, profileOptions{})
		got, err := newEngineForTest(t, root, doneReview(malformedReview)).Review(p, RunOpts{})
		if err == nil || !strings.Contains(err.Error(), "round reached done but its review file is invalid") || got.Digest != "" {
			t.Errorf("Review() = %+v, %v; want the refusal and no digest", got, err)
		}
	})
	t.Run("a cluster audit with too few forks keeps the chair's strand and states", func(t *testing.T) {
		t.Parallel()
		root, p := newTestProfile(t, profileOptions{})
		p.ClusterFan = "standard"
		states := []shuttleengine.SessionState{{Name: shuttleengine.SessionBusy, Cause: "turn"}, {Name: shuttleengine.SessionIdleStalled, Cause: "interrupt"}}
		audit := &shuttleengine.ForkAudit{}
		shuttle := doneReview(approvedReview)
		shuttle.review.result.StrandGUID, shuttle.review.result.ForkAudit, shuttle.review.result.SessionStates = "strand-chair", audit, states
		got, err := newEngineWith(t, Geometry{WorktreeRoot: root, AnchorPath: root}, testFanConfig("style"), shuttle).Review(p, RunOpts{})
		if !errors.Is(err, ErrClusterForksMissing) || got.Verdict != "" || got.ForkAudit != audit {
			t.Errorf("Review() = %+v, %v; want ErrClusterForksMissing, the audit and no verdict", got, err)
		}
		if got.Review.StrandGUID != "strand-chair" || !reflect.DeepEqual(got.SessionStates, states) {
			t.Errorf("strand %q states %v; want the chair's", got.Review.StrandGUID, got.SessionStates)
		}
	})
	t.Run("a malformed PATTERN changes section refuses before any seat", func(t *testing.T) {
		t.Parallel()
		root, p := newTestProfile(t, profileOptions{})
		geom := Geometry{WorktreeRoot: root, AnchorPath: root, RepoRoot: root, PatternRecordPath: writeDeclaredPatternRecord(t, root, "- `PATTERN-example-entry` — frobnicates: nothing")}
		shuttle := doneReview(approvedReview)
		_, err := newEngineWith(t, geom, lenses.Config{}, shuttle).Review(p, RunOpts{})
		if err == nil || !strings.Contains(err.Error(), "lym loom validate-discussion") || len(shuttle.started) != 0 {
			t.Errorf("Review() error = %v, started %v; want the refusal and no seat", err, shuttle.started)
		}
	})
}

// flowFixWork covers what a fix does with its review and gates: skip, spawn on which work, or refuse.
func flowFixWork(t *testing.T) {
	t.Parallel()
	passing := shuttleengine.GateResult{Passed: true}
	failing := shuttleengine.GateResult{Findings: "build broke"}
	rows := []struct {
		name, review string
		routed       bool
		gate         shuttleengine.GateResult
		gateErr      error
		// edit, when set, is written over the review file by the fixer before it reports done.
		edit      string
		wantSpawn bool
		// wantSkip is the fixer report of a skipped fix, and wantStop the reason of its failed gate.
		wantSkip, wantStop, wantErr string
		wantWork                    []string
	}{
		{name: "an empty review over passing gates is skipped", review: approvedReview, gate: passing, wantSkip: skippedFixerReport},
		{name: "a routed decision-only review over passing gates is skipped", review: decisionReview, routed: true, gate: passing, wantSkip: skippedRoutedFixerReport},
		{name: "an empty review over a terminal gate stop is skipped with the stop", review: approvedReview, gate: shuttleengine.GateResult{Findings: "the stop.\n", Terminal: true}, wantSkip: skippedTerminalFixerReport, wantStop: "the stop."},
		{name: "an unrouted decision-only review spawns the fixer", review: decisionReview, gate: passing, wantSpawn: true, wantWork: []string{"Fix every finding of the review at"}},
		{name: "a routed review with other findings leaves the decisions out", review: mixedReview, routed: true, gate: passing, wantSpawn: true, wantWork: []string{routedDecisionsLine}},
		{name: "a routed decision-only review over a failing gate spawns on the gate findings", review: decisionReview, routed: true, gate: failing, wantSpawn: true, wantWork: []string{routedDecisionsLine, "gate-findings.md"}},
		{name: "an empty review over a failing gate spawns on the gate findings", review: approvedReview, gate: failing, wantSpawn: true, wantWork: []string{"gate-findings.md"}},
		{name: "a gate closure error spawns nothing", review: approvedReview, gate: passing, gateErr: errors.New("verify unavailable"), wantErr: "gate \"build\" could not run"},
		{name: "a review changed by the fixer is refused after it", review: blockingReview, gate: passing, edit: approvedReview, wantSpawn: true, wantErr: ErrReviewChanged.Error()},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p, digest := newFixCase(t, tt.review)
			shuttle := &fakeShuttle{fix: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: "fixed"}}
			if tt.edit != "" {
				shuttle.fix.beforeReturn = func() {
					if err := os.WriteFile(filepath.Join(root, "review.md"), []byte(tt.edit), 0o644); err != nil {
						t.Errorf("WriteFile(review) = %v; want nil", err)
					}
				}
			}
			var calls int
			got, err := newEngineForTest(t, root, shuttle).Fix(p, RunOpts{Gate: gateOf("build", tt.gate, tt.gateErr, &calls), DecisionsRouted: tt.routed}, digest)

			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("Fix() error = %v; want %q", err, tt.wantErr)
			}
			if spawned := len(shuttle.started) == 1; spawned != tt.wantSpawn || got.Skipped != (tt.wantSkip != "") {
				t.Errorf("started %v skipped %v; want a spawn %v", shuttle.started, got.Skipped, tt.wantSpawn)
			}
			if tt.wantSkip != "" {
				if report, err := os.ReadFile(filepath.Join(root, "fixer-report.md")); err != nil || string(report) != tt.wantSkip {
					t.Errorf("fixer report = %q, %v; want %q", report, err, tt.wantSkip)
				}
			}
			if tt.wantStop != "" && (got.Gate == nil || got.Gate.Passed || got.Gate.Reason != tt.wantStop) {
				t.Errorf("Gate = %+v; want the terminal stop %q as its failed reason", got.Gate, tt.wantStop)
			}
			if tt.wantWork == nil {
				return
			}
			files := fixInstructionFiles(t, root)
			for _, want := range tt.wantWork {
				requireContains(t, files["instruction-fix.md"], want)
			}
			if !tt.routed && strings.Contains(files["instruction-fix.md"], routedDecisionsLine) {
				t.Errorf("instruction-fix.md names routed decisions; want it only on a routed fix")
			}
			if !tt.gate.Passed && (!strings.Contains(files["gate-findings.md"], "## Gate build") || !strings.Contains(files["gate-findings.md"], "build broke")) {
				t.Errorf("gate-findings.md = %q; want the failing entry's findings under its name", files["gate-findings.md"])
			}
		})
	}
}

// probeRows are the states a probe of either half finds: live even with its output on disk, done and gone.
var probeRows = []struct {
	name           string
	live, outputOn bool
	want           HalfState
}{
	{name: "live", live: true, outputOn: true, want: HalfLive},
	{name: "done", outputOn: true, want: HalfDone},
	{name: "gone", want: HalfGone},
}

// requireProbed fails the test unless the probe of role found want, named output and started nothing.
func requireProbed(t *testing.T, shuttle *fakeShuttle, role, output string, half LiveHalf, err error, want HalfState) {
	t.Helper()
	if err != nil || half.State != want {
		t.Fatalf("probe = state %d, %v; want %d", half.State, err, want)
	}
	spec := shuttle.probeSpecs[role]
	if !slices.Equal(spec.OutputFiles, []string{output}) || spec.Timeout != time.Minute {
		t.Errorf("probe spec outputs %v timeout %v; want [%s] and the opts' timeout", spec.OutputFiles, spec.Timeout, output)
	}
	if spec.ConfigRole != agentconfig.RoleBurler || !slices.Equal(spec.Skills, []string{"scribe:golang-testing"}) {
		t.Errorf("probe spec role %q skills %v; want %q and the language skills alone", spec.ConfigRole, spec.Skills, agentconfig.RoleBurler)
	}
	if len(shuttle.started) != 0 {
		t.Errorf("the probe started %v; want nothing", shuttle.started)
	}
}

// flowResumeReview covers the probe of the review half in each state, and the resume of a live one.
func flowResumeReview(t *testing.T) {
	t.Parallel()
	for _, tt := range probeRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p := newTestProfile(t, profileOptions{})
			p.LanguageSkills = true
			shuttle := doneReview(blockingReview)
			shuttle.live = map[string]bool{reviewHalfRole: tt.live}
			if tt.outputOn {
				filekit.WriteIn(t, root, "review.md", "on disk")
			}
			e := newEngineForTest(t, root, shuttle)
			e.languageSkills = []string{"scribe:golang-testing"}

			half, err := e.ProbeReview(p, RunOpts{Timeout: time.Minute})

			requireProbed(t, shuttle, reviewHalfRole, filepath.Join(root, "review.md"), half, err, tt.want)
			if tt.want != HalfLive {
				if _, err := e.ResumeReview(p, RunOpts{}, half); err == nil || !strings.Contains(err.Error(), "needs the review half live") {
					t.Errorf("ResumeReview(not live) error = %v; want a refusal", err)
				}
				return
			}
			got, err := e.ResumeReview(p, RunOpts{}, half)
			if err != nil || got.Verdict != VerdictBlocking || got.Digest == "" || len(shuttle.started) != 0 {
				t.Errorf("ResumeReview() = %+v, %v, started %v; want the live review accepted and nothing started", got, err, shuttle.started)
			}
			if _, err := e.ResumeReview(p, RunOpts{}, LiveHalf{State: HalfLive, Handle: half.Handle}); err == nil || !strings.Contains(err.Error(), "needs the table ProbeReview found") {
				t.Errorf("ResumeReview(hand-built) error = %v; want a refusal naming the probe", err)
			}
		})
	}
}

// flowResumeFix covers the probe of the fix half in each state, and the resume of a live one.
func flowResumeFix(t *testing.T) {
	t.Parallel()
	for _, tt := range probeRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p, digest := newFixCase(t, blockingReview)
			p.LanguageSkills = true
			shuttle := &fakeShuttle{fix: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: "fixed", pendingPrompt: true}, live: map[string]bool{fixHalfRole: tt.live}}
			if tt.outputOn {
				filekit.WriteIn(t, root, "fixer-report.md", "on disk")
			}
			e := newEngineForTest(t, root, shuttle)
			e.languageSkills = []string{"scribe:golang-testing"}

			half, err := e.ProbeFix(p, RunOpts{Timeout: time.Minute})

			requireProbed(t, shuttle, fixHalfRole, filepath.Join(root, "fixer-report.md"), half, err, tt.want)
			if tt.want != HalfLive {
				if _, err := e.ResumeFix(p, RunOpts{}, digest, half); err == nil || !strings.Contains(err.Error(), "needs the fix half live") {
					t.Errorf("ResumeFix(not live) error = %v; want a refusal", err)
				}
				return
			}
			handle := half.Handle.(*fakeHandle)
			got, err := e.ResumeFix(p, RunOpts{}, digest, half)
			if err != nil || got.Outcome != shuttleengine.OutcomeDone || handle.deliveries.Load() != 1 {
				t.Fatalf("ResumeFix() = %+v, %v, deliveries %d; want a done fix after one delivery", got, err, handle.deliveries.Load())
			}
			if _, err := e.ResumeFix(p, RunOpts{}, "stale", half); !errors.Is(err, ErrReviewChanged) {
				t.Errorf("ResumeFix(stale digest) error = %v; want it to wrap ErrReviewChanged", err)
			}
			if _, err := e.ResumeFix(p, RunOpts{}, digest, LiveHalf{State: HalfLive, Handle: half.Handle}); err == nil || !strings.Contains(err.Error(), "needs the table ProbeFix found") {
				t.Errorf("ResumeFix(hand-built) error = %v; want a refusal naming the probe", err)
			}
			if len(shuttle.started) != 0 {
				t.Errorf("ResumeFix started %v; want nothing", shuttle.started)
			}
		})
	}
	t.Run("a failed prompt delivery resumes nothing", func(t *testing.T) {
		t.Parallel()
		root, p, digest := newFixCase(t, blockingReview)
		gone := errors.New("pane gone")
		e := newEngineForTest(t, root, &fakeShuttle{fix: halfScript{deliverErr: gone}, live: map[string]bool{fixHalfRole: true}})
		half, err := e.ProbeFix(p, RunOpts{})
		if err != nil {
			t.Fatalf("ProbeFix() = %v; want nil error", err)
		}
		if _, err := e.ResumeFix(p, RunOpts{}, digest, half); !errors.Is(err, gone) || half.Handle.(*fakeHandle).returned.Load() {
			t.Errorf("ResumeFix() error = %v; want the delivery error and nothing resumed", err)
		}
	})
}

// flowAssistedRound covers the assistant seat: its table, its round, its prompt's fan, its not starting and its probe.
func flowAssistedRound(t *testing.T) {
	t.Parallel()
	done := shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}

	t.Run("the seat", func(t *testing.T) {
		t.Parallel()
		root, p := newTestProfile(t, profileOptions{absolute: true})
		e := newAssistEngine(t, root, &fakeShuttle{})
		for _, opts := range []RunOpts{{Round: "2b"}, {Round: "2b", Assist: shuttleengine.ModelChoice{Engine: "codex"}}} {
			if seats := e.probeTable(&p, opts).Seats; len(seats) != 1 || seats[0].Stencil != "burler-template-reviewer" || len(seats[0].Inputs) != 0 {
				t.Errorf("seats with no assistant model = %+v; want the plain chair alone", seats)
			}
		}
		opts := assistOpts()
		opts.AssistSkip = "no budget"
		seats := e.probeTable(&p, opts).Seats
		report, marker := assistPaths(root, p.ReviewPath, opts.Round, AssistSeatName)
		if len(seats) != 2 || seats[0].Stencil != "burler-template-reviewer-assisted" || !slices.Equal(seats[0].Inputs, []string{report}) || !slices.Equal(seats[0].Outputs, []string{p.ReviewPath}) {
			t.Fatalf("seats = %+v; want the assisted chair reading %s, and the assistant", seats, report)
		}
		seat := seats[1]
		if seat.Name != AssistSeatName || !seat.Assistant || seat.Stencil != "burler-template-assist-reviewer" || seat.ModelKey != opts.AssistKey {
			t.Errorf("assistant seat = %+v; want the assistant on its own stencil and key", seat)
		}
		if seat.EndMarker != marker || seat.SkipReason != "no budget" || seat.ForkSubagents || len(seat.Inputs) != 0 || !slices.Equal(seat.Skills, seats[0].Skills) {
			t.Errorf("assistant seat = %+v; want marker %q, the skip reason, no fork, no input and the chair's skills", seat, marker)
		}
	})

	for name, fan := range map[string]string{"a solo assistant": "", "a fanned assistant": "standard"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, p := newTestProfile(t, profileOptions{absolute: true})
			p.Diff = fileSection("internal/alpha/a.go", "-old\n+new\n") + fileSection("internal/beta/b.go", "-x\n+y\n")
			opts := assistOpts()
			opts.AssistFan = fan
			shuttle := newAssistShuttle(halfScript{result: done})
			e := New(shuttle, flowGeometry(root), testFanConfig("style"), newTestStencilsDir(t), "", nil)
			report, marker := assistPaths(root, p.ReviewPath, opts.Round, AssistSeatName)

			got, err := e.Review(p, opts)

			if err != nil || got.Verdict != VerdictApproved {
				t.Fatalf("Review() = %+v, %v; want the chair's approved review", got, err)
			}
			if want := []string{reviewHalfRole, assistRole}; !slices.Equal(shuttle.started, want) {
				t.Fatalf("started seats = %v; want %v", shuttle.started, want)
			}
			chair, assist := shuttle.specs[reviewHalfRole], shuttle.specs[assistRole]
			if !slices.Equal(assist.OutputFiles, []string{report}) || assist.Timeout != opts.AssistTimeout || assist.ModelChoice != opts.Assist {
				t.Errorf("assistant spec = %+v; want output %s, the assist timeout and model", assist, report)
			}
			if chair.Timeout != opts.Timeout || chair.ModelChoice != opts.Review {
				t.Errorf("chair spec timeout %v model %+v; want the opts' review ones", chair.Timeout, chair.ModelChoice)
			}
			if gate := shuttle.gates[assistRole]; len(gate) != 1 || gate[0].Name != "review" || !gate[0].PassOnCap || gate[0].Attempts != reviewGateAttempts {
				t.Errorf("assistant gate = %+v; want the one review-parse entry", gate)
			}
			requireContains(t, chair.Prompt, report)
			requireContains(t, chair.Prompt, marker)
			requireContains(t, assist.Prompt, report)
			for _, path := range []string{lensreport.PathPattern(report), lensreport.Path(report, "style")} {
				if holds := strings.Contains(assist.Prompt, path); holds != (fan != "") {
					t.Errorf("assistant prompt holds %q = %v; want %v", path, holds, fan != "")
				}
			}
			step := func(half, file string) string {
				return readInstructions(t, filepath.Join(root, ".lym", "burler", half+"-*", file))
			}
			requireContains(t, step("review", "instruction-2-review.md"), "origin: assist:assist")
			if own := step("assist", "instruction-2-review.md"); strings.Contains(own, "origin: assist:assist") || !strings.Contains(own, report) {
				t.Errorf("assistant review step holds the consolidation part or lacks its report path %q", report)
			}
			explore := firstGlob(t, filepath.Join(root, ".lym", "burler", "review-*", "instruction-1-explore.md"))
			for _, diff := range []string{"001-internal-alpha.diff", "002-internal-beta.diff"} {
				piece := "`" + filepath.Join(filepath.Dir(explore), diffDirName, diff) + "`"
				requireContains(t, step("review", "instruction-1-explore.md"), piece)
				requireContains(t, step("assist", "instruction-1-explore.md"), piece)
			}
			var wantMissing []string
			if fan != "" {
				wantMissing = []string{"style"}
			}
			wantCopy := AssistCopyPath(p.ReviewPath, AssistSeatName)
			if len(got.Assists) != 1 || got.Assists[0].Ending != seatengine.EndingDone || got.Assists[0].Copy != wantCopy || !slices.Equal(got.Assists[0].MissingLenses, wantMissing) {
				t.Errorf("Assists = %+v; want one done outcome copied to %q missing lenses %v", got.Assists, wantCopy, wantMissing)
			}
			if copied, err := os.ReadFile(wantCopy); err != nil || string(copied) != approvedReview {
				t.Errorf("ReadFile(report copy) = %q, %v; want the assistant's report", copied, err)
			}
		})
	}

	for _, tt := range []struct{ name, engine, skip, fan, wantEnding string }{
		{name: "a skipped assistant", engine: "codex", skip: "no budget", wantEnding: "not started: no budget"},
		{name: "an engine with no assist-reading block", engine: "gemini", wantEnding: "not started: "},
		{name: "a fan the lens library does not define", engine: "codex", fan: "nosuchfan", wantEnding: "not started: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p := newTestProfile(t, profileOptions{absolute: true})
			opts := assistOpts()
			opts.Assist.Engine, opts.AssistSkip, opts.AssistFan = tt.engine, tt.skip, tt.fan
			shuttle := doneReview(approvedReview)
			got, err := newAssistEngine(t, root, shuttle).Review(p, opts)
			if err != nil || got.Verdict != VerdictApproved || !slices.Equal(shuttle.started, []string{reviewHalfRole}) {
				t.Fatalf("Review() = %+v, %v, started %v; want the chair alone and its approved review", got, err, shuttle.started)
			}
			if len(got.Assists) != 1 || !strings.HasPrefix(got.Assists[0].Ending, tt.wantEnding) || got.Assists[0].Copy != "" {
				t.Errorf("Assists = %+v; want one outcome whose ending starts %q and no copy", got.Assists, tt.wantEnding)
			}
		})
	}

	t.Run("probe", func(t *testing.T) {
		t.Parallel()
		for _, opts := range []RunOpts{assistOpts(), {Round: "2b"}} {
			root, p := newTestProfile(t, profileOptions{absolute: true})
			shuttle := &fakeShuttle{live: map[string]bool{reviewHalfRole: true}}
			half, err := newAssistEngine(t, root, shuttle).ProbeReview(p, opts)
			if err != nil || half.State != HalfLive || len(shuttle.started) != 0 {
				t.Fatalf("ProbeReview() = state %d, %v, started %v; want live and nothing started", half.State, err, shuttle.started)
			}
			spec, probed := shuttle.probeSpecs[assistRole]
			if probed != opts.assisted() {
				t.Errorf("assistant probed = %v; want %v", probed, opts.assisted())
			}
			report, _ := assistPaths(root, p.ReviewPath, opts.Round, AssistSeatName)
			if probed && (!slices.Equal(spec.OutputFiles, []string{report}) || spec.Timeout != opts.AssistTimeout) {
				t.Errorf("assistant probe spec outputs %v timeout %v; want [%s] and %v", spec.OutputFiles, spec.Timeout, report, opts.AssistTimeout)
			}
		}
	})
}

// flowRunErrors covers how both halves classify the run error of each class of ending that is no done chair.
func flowRunErrors(t *testing.T) {
	t.Parallel()
	notStarted := fmt.Errorf("shuttle: start run: %w", shuttleengine.ErrNotStarted)
	setupScreen := fmt.Errorf("shuttle: start run: %w: %w", shuttleengine.ErrNotStarted, shuttleengine.ErrSetupScreen)
	unmet := fmt.Errorf("seatengine: start: %w; way forward: pick another engine", shuttleengine.ErrRequirementsUnmet)
	other := errors.New("reed: add strand failed")
	timeout := halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}}
	died := halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}}
	rows := []struct {
		name      string
		fix       bool
		script    halfScript
		fan       string
		stopFails bool
		wantErrIs error
		// wantErr lists text the error must hold.
		wantErr      []string
		wantOutcome  shuttleengine.Outcome
		wantNotStart bool
	}{
		{name: "review not stopped", script: timeout, stopFails: true, wantErrIs: ErrHalfNotStopped, wantOutcome: shuttleengine.OutcomeTimeout},
		{name: "fix not stopped", fix: true, script: timeout, stopFails: true, wantErrIs: ErrHalfNotStopped, wantOutcome: shuttleengine.OutcomeTimeout},
		{name: "review died", script: died, wantOutcome: shuttleengine.OutcomeDied},
		{name: "fix died", fix: true, script: died, wantOutcome: shuttleengine.OutcomeDied},
		{name: "review never started", script: halfScript{startErr: notStarted}, wantOutcome: shuttleengine.OutcomeDied, wantNotStart: true},
		{name: "fix never started", fix: true, script: halfScript{startErr: notStarted}, wantOutcome: shuttleengine.OutcomeDied, wantNotStart: true},
		{name: "review on a setup screen", script: halfScript{startErr: setupScreen}, wantErrIs: shuttleengine.ErrSetupScreen, wantErr: []string{"burler: shuttle run: "}},
		{name: "review start error", script: halfScript{startErr: other}, wantErrIs: other, wantErr: []string{"burler: shuttle run: "}},
		{name: "fix start error", fix: true, script: halfScript{startErr: other}, wantErrIs: other, wantErr: []string{"burler: shuttle run: "}},
		{name: "single fixer with unmet requirements", fix: true, script: halfScript{startErr: unmet}, wantErrIs: shuttleengine.ErrRequirementsUnmet, wantErr: []string{"burler: shuttle run: "}},
		{name: "twill fixer under the default engine", fix: true, fan: "standard", script: halfScript{startErr: unmet}, wantErrIs: shuttleengine.ErrRequirementsUnmet,
			wantErr: []string{"which the engine of shuttle.engine cannot run", "remove fix-fan from the profile, and re-run"}},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p, digest := newFixCase(t, blockingReview)
			p.FixFan = tt.fan
			shuttle := &fakeShuttle{review: tt.script, fix: tt.script}
			if tt.stopFails {
				role := reviewHalfRole
				if tt.fix {
					role = fixHalfRole
				}
				shuttle.stopErr, shuttle.stopErrGuid = errors.New("reed unreachable"), role+"-guid"
			}
			e := newEngineWith(t, Geometry{WorktreeRoot: root, AnchorPath: root}, testFanConfig("style", "security"), shuttle)

			var outcome shuttleengine.Outcome
			var half Half
			var isNotStarted bool
			var err error
			if tt.fix {
				var got FixResult
				got, err = e.Fix(p, RunOpts{FixKey: shuttleengine.ModelKey{DefaultEngine: true}, FixFanKey: "fix-fan"}, digest)
				outcome, half, isNotStarted = got.Outcome, got.Fix, got.NotStarted
			} else {
				var got ReviewResult
				got, err = e.Review(p, RunOpts{})
				outcome, half, isNotStarted = got.Outcome, got.Review, got.NotStarted
				if got.Verdict != "" || got.Digest != "" {
					t.Errorf("verdict %q digest %q; want none", got.Verdict, got.Digest)
				}
			}

			if (err != nil) != (tt.wantErrIs != nil) || !errors.Is(err, tt.wantErrIs) {
				t.Fatalf("error = %v; want it to wrap %v", err, tt.wantErrIs)
			}
			for _, want := range tt.wantErr {
				requireContains(t, err.Error(), want)
			}
			if tt.fan != "" && strings.Count(err.Error(), "way forward:") != 1 {
				t.Errorf("error = %q; want exactly one way forward", err)
			}
			if outcome != tt.wantOutcome || isNotStarted != tt.wantNotStart || (tt.wantNotStart && half.StartError == "") {
				t.Errorf("outcome %q notStarted %v startError %q; want %q, %v", outcome, isNotStarted, half.StartError, tt.wantOutcome, tt.wantNotStart)
			}
		})
	}

	// The real runner proves the refusal is reached by the error an engine without forks raises.
	t.Run("twill fixer under a loom key over the real runner", func(t *testing.T) {
		t.Parallel()
		root, p, digest := newFixCase(t, blockingReview)
		p.FixFan = "standard"
		runner := shuttleengine.NewRunner(&shuttlefake.Reed{}, shuttlefake.EngineSet(&shuttlefake.Engine{}), root, root, shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30})
		e := New(seatengine.RunnerShuttle(runner), flowGeometry(root), testFanConfig("style", "security"), newTestStencilsDir(t), "", nil)

		_, err := e.Fix(p, RunOpts{FixKey: shuttleengine.ModelKey{Module: "loom", Key: "discussion.fixer_model"}, FixFanKey: "loom.discussion.fixer_fan"}, digest)

		if !errors.Is(err, shuttleengine.ErrRequirementsUnmet) || strings.Count(err.Error(), "way forward:") != 1 {
			t.Fatalf("Fix() error = %v; want ErrRequirementsUnmet with one way forward", err)
		}
		requireContains(t, err.Error(), "burler: the twill fixer's fan from loom.discussion.fixer_fan needs forks, which the engine of loom.discussion.fixer_model cannot run")
		requireContains(t, err.Error(), "move loom.discussion.fixer_model to an engine with forks, then resume")
	})
}

// firstGlob returns the single path that pattern matches.
func firstGlob(t *testing.T, pattern string) string {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) != 1 {
		t.Fatalf("Glob(%s) = %v, %v; want exactly one match", pattern, matches, err)
	}
	return matches[0]
}
