// review_test.go tables the review half (Engine.Review, ProbeReview, ResumeReview) against the same-package fakeShuttle.
// It covers the one-seat table's shape, an accepted review's digest, verdict and findings.
// It also covers the strict-parse and cluster-audit refusals.
// It also covers every non-done outcome, the start and stop failures, and probe and resume.

package burlerengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// doneReview scripts a review half whose reviewer writes review and is done.
func doneReview(review string) *fakeShuttle {
	return &fakeShuttle{review: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, writes: review}}
}

// writeDeclaredPatternRecord writes an active PATTERN.md and a decision record under root.
// It returns the record's path.
// The record's `## PATTERN changes` section holds body.
func writeDeclaredPatternRecord(t *testing.T, root, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "PATTERN.md"), []byte("# PATTERN\n\n- `PATTERN-existing-entry` — a rule.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(PATTERN.md) = %v; want nil", err)
	}
	record := filepath.Join(root, "decision-record.md")
	if err := os.WriteFile(record, []byte("# Record\n\n## PATTERN changes\n\n"+body+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(decision record) = %v; want nil", err)
	}
	return record
}

// TestEngine_Review_TableShape proves Review starts exactly one seat and builds the spec and gate the review half pins.
// It checks the review role, segment and skills, and the review file as the only output.
// It checks the opts' review model choice, timeout and round, and the review-parse gate, which passes on its cap.
// It checks that ForkSubagents is set exactly when the profile names a cluster fan.
func TestEngine_Review_TableShape(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	opts := RunOpts{
		Review:  shuttleengine.ModelChoice{Engine: "b", Model: "haiku", Effort: "low", Version: "5"},
		Fix:     shuttleengine.ModelChoice{Model: "opus", Effort: "high"},
		Timeout: 5 * time.Minute,
		Round:   "1",

		ReviewKey: shuttleengine.ModelKey{Module: "loom", Key: "discussion_reviewer_model"},
	}
	tests := []struct {
		name           string
		clusterFan     string
		segment        segmentcolor.Segment
		rolePrefix     string
		languageSkills []string
		codeRound      bool
		// parentAsk is the number of the parent-review ask the round holds; 0 is none.
		parentAsk    int
		wantSegment  segmentcolor.Segment
		wantRole     string
		wantForkFlag bool
		wantSkills   []string
		// declaredBullet, when set, is written to the decision record and must appear in the reviewer's instruction files.
		declaredBullet string
	}{
		{name: "solo reviewer", wantSegment: segmentcolor.Review, wantRole: reviewHalfRole},
		{
			name:           "declared PATTERN change",
			wantSegment:    segmentcolor.Review,
			wantRole:       reviewHalfRole,
			declaredBullet: "- `PATTERN-example-entry` — adds: the new rule text",
		},
		{name: "cluster reviewer", clusterFan: "standard", wantSegment: segmentcolor.Review, wantRole: reviewHalfRole, wantForkFlag: true},
		{name: "parent-review round", parentAsk: 3, wantSegment: segmentcolor.Review, wantRole: reviewHalfRole},
		{name: "merge-segment reviewer", segment: segmentcolor.Merge, rolePrefix: "merge", wantSegment: segmentcolor.Merge, wantRole: "merge-" + reviewHalfRole},
		{
			name:           "code round",
			languageSkills: []string{"scribe:golang-testing", "scribe:testing"},
			codeRound:      true,
			wantSegment:    segmentcolor.Review,
			wantRole:       reviewHalfRole,
			wantSkills:     []string{"scribe:golang-testing", "scribe:testing"},
		},
		{
			name:           "non-code round with a language list",
			languageSkills: []string{"scribe:golang-testing", "scribe:testing"},
			wantSegment:    segmentcolor.Review,
			wantRole:       reviewHalfRole,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p := newEngineTestProfile(t)
			p.ClusterFan = tt.clusterFan
			p.Segment = tt.segment
			p.LanguageSkills = tt.codeRound
			p.RolePrefix = tt.rolePrefix
			shuttle := doneReview(approvedReview)
			specsDir := filepath.Join(root, "specs")
			geom := Geometry{WorktreeRoot: root, AnchorPath: root, Shortname: "tst", Slug: "slug", SpecsDir: specsDir, DefaultEngine: "claude"}
			if tt.declaredBullet != "" {
				geom.RepoRoot = root
				geom.PatternRecordPath = writeDeclaredPatternRecord(t, root, tt.declaredBullet)
			}
			e := New(shuttle, geom, clusterTestConfig, newTestStencilsDir(t), "", tt.languageSkills)

			// A cluster reviewer with no fork audit is refused after the spawn; the spec is what this test reads.
			roundOpts := opts
			roundOpts.ParentAsk = tt.parentAsk
			_, _ = e.Review(p, roundOpts)

			if tt.declaredBullet != "" || tt.clusterFan != "" {
				instructions, err := filepath.Glob(filepath.Join(root, ".lym", "burler", "review-*", "*"))
				if err != nil || len(instructions) == 0 {
					t.Fatalf("Glob(review instruction files) = %v, %v; want the composed files", instructions, err)
				}
				var all strings.Builder
				for _, path := range instructions {
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatalf("ReadFile(%s) = %v; want nil", path, err)
					}
					all.Write(data)
				}
				if tt.declaredBullet != "" && !strings.Contains(all.String(), tt.declaredBullet) {
					t.Errorf("review instruction files lack the declared bullet %q", tt.declaredBullet)
				}
				// A fanned review names the deployed lens-report spec under the geometry's SpecsDir.
				if wantSpec := stencilstore.Path(specsDir, lensreport.SpecName); tt.clusterFan != "" && !strings.Contains(all.String(), wantSpec) {
					t.Errorf("review instruction files lack the lens-report spec path %q", wantSpec)
				}
			}

			if want := []string{tt.wantRole}; !slices.Equal(shuttle.started, want) {
				t.Fatalf("started seats = %v; want %v, the one chair", shuttle.started, want)
			}
			spec := shuttle.specs[tt.wantRole]
			if spec.Prompt == "" {
				t.Errorf("spec.Prompt = \"\"; want non-empty")
			}
			if want := []string{filepath.Join(root, "review.md")}; !slices.Equal(spec.OutputFiles, want) {
				t.Errorf("spec.OutputFiles = %v; want %v", spec.OutputFiles, want)
			}
			if spec.Segment != tt.wantSegment {
				t.Errorf("spec.Segment = %q; want %q", spec.Segment, tt.wantSegment)
			}
			if spec.ConfigRole != agentconfig.RoleBurler {
				t.Errorf("spec.ConfigRole = %q; want %q", spec.ConfigRole, agentconfig.RoleBurler)
			}
			if !slices.Equal(spec.Skills, tt.wantSkills) {
				t.Errorf("spec.Skills = %v; want %v", spec.Skills, tt.wantSkills)
			}
			if spec.ModelChoice != opts.Review {
				t.Errorf("spec model choice = %+v; want %+v", spec.ModelChoice, opts.Review)
			}
			if spec.Timeout != opts.Timeout || spec.Round != opts.Round || spec.Interactive {
				t.Errorf("spec timeout %v, round %q, interactive %v; want %v, %q, false", spec.Timeout, spec.Round, spec.Interactive, opts.Timeout, opts.Round)
			}
			if spec.ForkSubagents != tt.wantForkFlag {
				t.Errorf("spec.ForkSubagents = %v; want %v", spec.ForkSubagents, tt.wantForkFlag)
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
				t.Errorf("gate[1] = %+v; want the round-check entry, passing on its cap, with attempts above zero and a gate", gate[1])
			}
			if tt.parentAsk > 0 && (gate[2].Name != ParentCoverageEntryName || gate[2].PassOnCap || gate[2].Attempts <= 0 || gate[2].Gate == nil) {
				t.Errorf("gate[2] = %+v; want the parent coverage entry, which never passes on its cap, with attempts above zero and a gate", gate[2])
			}
		})
	}
}

// TestEngine_Review_Outcomes table-drives Review over an accepted review.
// It covers the strict-parse and cluster-audit refusals.
// It also covers every non-done outcome and the start and stop failures.
// A non-done outcome carries through with no verdict and a nil error;
// every refusal and failure is an error; the reviewer's identity passes through to the result.
func TestEngine_Review_Outcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	done := shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}
	notStarted := fmt.Errorf("shuttle: start run: %w", shuttleengine.ErrNotStarted)
	violatingAudit := &shuttleengine.ForkAudit{Forks: []shuttleengine.ForkReport{{TranscriptPath: "fork-1", WriteCalls: 1}}}
	cleanAudit := &shuttleengine.ForkAudit{Forks: []shuttleengine.ForkReport{{TranscriptPath: "fork-1"}}}
	tooFewAudit := &shuttleengine.ForkAudit{}
	chairStates := []shuttleengine.SessionState{{Name: shuttleengine.SessionBusy, Cause: "turn"}, {Name: shuttleengine.SessionIdleStalled, Cause: "interrupt"}}
	noFixReview := "---\nverdict: BLOCKING\nfindings:\n" +
		"  - id: F1\n    severity: BLOCKING\n    class: design\n    location: target.txt:1\n    summary: colors do not match\n" +
		"---\n### [BLOCKING] colors do not match\n"
	mediumReview := "---\nverdict: APPROVED\nfindings:\n" +
		"  - id: F1\n    severity: MEDIUM\n    class: scope\n    location: target.txt:1\n    summary: colors do not match\n    fix: change the color in target.txt:1\n" +
		"---\n### [MEDIUM] colors do not match\n"

	tests := []struct {
		name       string
		script     halfScript
		clusterFan string
		// round is the round context the profile carries; wantRoundFailures is how many times the round-check entry must fail.
		round             *RoundContext
		wantRoundFailures int
		stopErr           error
		wantOutcome       shuttleengine.Outcome
		wantVerdict       Verdict
		wantFindings      int
		wantErrIs         error
		wantErrText       string
		wantNotStart      bool
		wantAudit         *shuttleengine.ForkAudit
		wantWarnings      int
		// wantGateReason is the reviewer's Gate Reason the result carries; wantNilGate marks a reviewer that never ran gated.
		wantGateReason string
		wantNilGate    bool
		// wantEngine is the engine the reviewer's half must carry from the scripted result.
		wantEngine string
		// malformedRecord tells the geometry a decision record whose PATTERN changes section is malformed; no seat may start.
		malformedRecord bool
		// wantStrand and wantStates are the chair's strand and session states the result must carry.
		wantStrand string
		wantStates []shuttleengine.SessionState
	}{
		{name: "a malformed PATTERN changes section refuses before any seat", malformedRecord: true, wantErrText: "lym loom validate-discussion", wantNilGate: true},
		{name: "an accepted blocking review", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Engine: "claude"}, writes: blockingReview}, wantOutcome: shuttleengine.OutcomeDone, wantVerdict: VerdictBlocking, wantFindings: 1, wantEngine: "claude"},
		{name: "an accepted approved review", script: halfScript{result: done, writes: approvedReview}, wantOutcome: shuttleengine.OutcomeDone, wantVerdict: VerdictApproved},
		{name: "a review missing a finding's fix is refused by the strict parse", script: halfScript{result: done, writes: noFixReview}, wantOutcome: shuttleengine.OutcomeDone, wantErrText: "missing a non-empty fix"},
		{name: "a new MEDIUM finding of an incremental round fails the round check on every attempt and is let through on the cap", script: halfScript{result: done, writes: mediumReview}, round: &RoundContext{Incremental: true}, wantRoundFailures: 1 + roundCheckGateAttempts, wantOutcome: shuttleengine.OutcomeDone, wantVerdict: VerdictApproved, wantFindings: 1},
		{name: "an unparseable review is refused", script: halfScript{result: done, writes: malformedReview}, wantOutcome: shuttleengine.OutcomeDone, wantErrText: "round reached done but its review file is invalid"},
		{name: "a failed review gate is an error", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Reason: "spent"}}, writes: blockingReview}, wantOutcome: shuttleengine.OutcomeDone, wantErrText: "review gate failed", wantGateReason: "spent"},
		{name: "a failed review gate with no reason is an error holding its findings", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Findings: "report ids are uncovered"}}, writes: blockingReview}, wantOutcome: shuttleengine.OutcomeDone, wantErrText: "report ids are uncovered"},
		{name: "a violating cluster audit is refused with the audit kept", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, ForkAudit: violatingAudit}, writes: approvedReview}, clusterFan: "standard", wantOutcome: shuttleengine.OutcomeDone, wantErrText: "write/edit tool call", wantAudit: violatingAudit},
		{name: "a cluster audit with too few forks wraps the sentinel and keeps the chair's strand and states", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, StrandGUID: "strand-chair", ForkAudit: tooFewAudit, SessionStates: chairStates}, writes: approvedReview}, clusterFan: "standard", wantOutcome: shuttleengine.OutcomeDone, wantErrIs: ErrClusterForksMissing, wantAudit: tooFewAudit, wantStrand: "strand-chair", wantStates: chairStates},
		{name: "a clean cluster audit passes its warnings through", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, ForkAudit: cleanAudit}, writes: approvedReview}, clusterFan: "standard", wantOutcome: shuttleengine.OutcomeDone, wantVerdict: VerdictApproved, wantAudit: cleanAudit, wantWarnings: 1},
		{name: "a reviewer that died", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}}, wantOutcome: shuttleengine.OutcomeDied, wantNilGate: true},
		{name: "a reviewer stalled on an API error carries the stall", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"}}, wantOutcome: shuttleengine.OutcomeAPIError, wantNilGate: true},
		{name: "a reviewer that timed out", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}}, wantOutcome: shuttleengine.OutcomeTimeout, wantNilGate: true},
		{name: "a provider that never came up is a not-started death", script: halfScript{startErr: notStarted}, wantOutcome: shuttleengine.OutcomeDied, wantNotStart: true, wantNilGate: true},
		{name: "any other start error is wrapped", script: halfScript{startErr: errors.New("reed: add strand failed")}, wantErrText: "burler: shuttle run: ", wantNilGate: true},
		{name: "a timed-out reviewer that cannot be stopped is ErrHalfNotStopped", script: halfScript{result: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}}, stopErr: errors.New("reed unreachable"), wantOutcome: shuttleengine.OutcomeTimeout, wantErrIs: ErrHalfNotStopped, wantNilGate: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p := newEngineTestProfile(t)
			p.ClusterFan = tt.clusterFan
			p.Round = tt.round
			shuttle := &fakeShuttle{review: tt.script, stopErr: tt.stopErr}
			geom := Geometry{WorktreeRoot: root, AnchorPath: root}
			if tt.malformedRecord {
				geom.RepoRoot = root
				geom.PatternRecordPath = writeDeclaredPatternRecord(t, root, "- `PATTERN-example-entry` — frobnicates: nothing")
			}
			e := newEngineWith(t, geom, clusterTestConfig, shuttle)

			got, err := e.Review(p, RunOpts{})

			if tt.malformedRecord && len(shuttle.started) != 0 {
				t.Errorf("started seats = %v; want none", shuttle.started)
			}
			wantErr := tt.wantErrText != "" || tt.wantErrIs != nil
			if (err != nil) != wantErr {
				t.Fatalf("Review() error = %v; wantErr %v", err, wantErr)
			}
			if tt.wantErrText != "" && !strings.Contains(err.Error(), tt.wantErrText) {
				t.Errorf("Review() error = %q; want it to contain %q", err, tt.wantErrText)
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Errorf("Review() error = %v; want it to wrap %v", err, tt.wantErrIs)
			}
			if got.Outcome != tt.wantOutcome {
				t.Errorf("Outcome = %q; want %q", got.Outcome, tt.wantOutcome)
			}
			if got.NotStarted != tt.wantNotStart || (tt.wantNotStart && got.Review.StartError == "") {
				t.Errorf("NotStarted = %v, StartError = %q; want NotStarted %v with the start error", got.NotStarted, got.Review.StartError, tt.wantNotStart)
			}
			if (got.Gate == nil) != tt.wantNilGate || (got.Gate != nil && got.Gate.Reason != tt.wantGateReason) {
				t.Errorf("Gate = %+v; want the reviewer's gate with reason %q, nil %v", got.Gate, tt.wantGateReason, tt.wantNilGate)
			}
			if want := tt.script.result; got.Review.DeathCause != want.DeathCause || got.Review.APIError != want.APIError {
				t.Errorf("Review.DeathCause, APIError = %q, %q; want %q, %q", got.Review.DeathCause, got.Review.APIError, want.DeathCause, want.APIError)
			}
			if tt.wantStrand != "" && got.Review.StrandGUID != tt.wantStrand {
				t.Errorf("Review.StrandGUID = %q; want %q", got.Review.StrandGUID, tt.wantStrand)
			}
			if !reflect.DeepEqual(got.SessionStates, tt.wantStates) {
				t.Errorf("SessionStates = %v; want %v", got.SessionStates, tt.wantStates)
			}
			if got.Review.Engine != tt.wantEngine {
				t.Errorf("Review.Engine = %q; want %q", got.Review.Engine, tt.wantEngine)
			}
			if got.Verdict != tt.wantVerdict || len(got.Findings) != tt.wantFindings {
				t.Errorf("verdict %q with %d findings; want %q with %d", got.Verdict, len(got.Findings), tt.wantVerdict, tt.wantFindings)
			}
			if wantDigest := got.Verdict != ""; (got.Digest != "") != wantDigest {
				t.Errorf("Digest = %q; want it set exactly for an accepted review", got.Digest)
			}
			if got.ForkAudit != tt.wantAudit || len(got.ClusterWarnings) != tt.wantWarnings {
				t.Errorf("ForkAudit %v with %d warnings; want %v with %d", got.ForkAudit, len(got.ClusterWarnings), tt.wantAudit, tt.wantWarnings)
			}
			if tt.clusterFan != "" && !slices.Equal(got.Lenses, []string{"style"}) && err == nil {
				t.Errorf("Lenses = %v; want the resolved fan's [style]", got.Lenses)
			}
			if tt.wantRoundFailures > 0 {
				failures := 0
				for _, findings := range shuttle.gateFindings {
					if strings.Contains(findings, "so it passes the round checks") {
						failures++
					}
				}
				if failures != tt.wantRoundFailures {
					t.Errorf("round-check failures = %d; want %d, one per evaluation", failures, tt.wantRoundFailures)
				}
			}
		})
	}
}

// TestEngine_Review_DigestIsTheAcceptedBytes proves an accepted review's Digest is the hex SHA-256 of the bytes on disk,
// and that its finding carries the fix key.
func TestEngine_Review_DigestIsTheAcceptedBytes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root, p := newEngineTestProfile(t)
	e := newEngineForTest(t, root, doneReview(blockingReview))

	got, err := e.Review(p, RunOpts{})
	if err != nil {
		t.Fatalf("Review() = %v; want nil error", err)
	}

	onDisk, err := os.ReadFile(filepath.Join(root, "review.md"))
	if err != nil {
		t.Fatalf("ReadFile(review) = %v; want nil", err)
	}
	if want := reviewDigest(onDisk); got.Digest != want {
		t.Errorf("Digest = %q; want %q", got.Digest, want)
	}
	if len(got.Findings) != 1 || got.Findings[0].Fix != "change the color in target.txt:1" {
		t.Errorf("Findings = %+v; want one finding carrying its fix", got.Findings)
	}
}

// TestEngine_ProbeReview_And_ResumeReview proves ProbeReview classifies the reviewer as live, done or gone.
// It classifies from the fake's runs and the review file;
// it names the review file as the probed output and starts nothing.
// ResumeReview attaches to a live reviewer and concludes it as a fresh review is.
// A half that is not live, or was not taken from a probe, is refused with nothing started.
func TestEngine_ProbeReview_And_ResumeReview(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	done := shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}
	tests := []struct {
		name      string
		live      bool
		reviewOn  bool
		wantState HalfState
	}{
		{name: "a live reviewer", live: true, wantState: HalfLive},
		{name: "a live reviewer whose review is already on disk", live: true, reviewOn: true, wantState: HalfLive},
		{name: "no live run and the review present", reviewOn: true, wantState: HalfDone},
		{name: "no live run and no review", wantState: HalfGone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, p := newEngineTestProfile(t)
			shuttle := &fakeShuttle{review: halfScript{result: done, writes: blockingReview}, live: map[string]bool{reviewHalfRole: tt.live}}
			if tt.reviewOn {
				if err := os.WriteFile(filepath.Join(root, "review.md"), []byte("on disk"), 0o644); err != nil {
					t.Fatalf("WriteFile(review) = %v; want nil", err)
				}
			}
			e := newEngineForTest(t, root, shuttle)
			e.languageSkills = []string{"scribe:golang-testing"}
			p.LanguageSkills = true

			half, err := e.ProbeReview(p, RunOpts{Timeout: time.Minute})
			if err != nil {
				t.Fatalf("ProbeReview() = %v; want nil error", err)
			}
			if half.State != tt.wantState {
				t.Fatalf("state = %d; want %d", half.State, tt.wantState)
			}
			if spec := shuttle.probeSpecs[reviewHalfRole]; !slices.Equal(spec.OutputFiles, []string{filepath.Join(root, "review.md")}) || spec.Timeout != time.Minute {
				t.Errorf("probe spec outputs %v timeout %v; want the review file and the opts' timeout", spec.OutputFiles, spec.Timeout)
			}
			if probe := shuttle.probeSpecs[reviewHalfRole]; probe.ConfigRole != agentconfig.RoleBurler || !slices.Equal(probe.Skills, []string{"scribe:golang-testing"}) {
				t.Errorf("probe spec role %q skills %v; want %q and the language skills alone", probe.ConfigRole, probe.Skills, agentconfig.RoleBurler)
			}
			if len(shuttle.started) != 0 {
				t.Errorf("ProbeReview started %v; want nothing started", shuttle.started)
			}
			if tt.wantState != HalfLive {
				if _, err := e.ResumeReview(p, RunOpts{}, half); err == nil || !strings.Contains(err.Error(), "needs the review half live") {
					t.Errorf("ResumeReview(not live) error = %v; want a refusal", err)
				}
				return
			}

			got, err := e.ResumeReview(p, RunOpts{}, half)
			if err != nil {
				t.Fatalf("ResumeReview() = %v; want nil error", err)
			}
			if got.Outcome != shuttleengine.OutcomeDone || got.Verdict != VerdictBlocking || got.Digest != reviewDigest([]byte(blockingReview)) {
				t.Errorf("ResumeReview() outcome %q verdict %q digest %q; want an accepted blocking review", got.Outcome, got.Verdict, got.Digest)
			}
			if len(shuttle.started) != 0 {
				t.Errorf("ResumeReview started %v; want nothing started", shuttle.started)
			}
			handBuilt := LiveHalf{State: HalfLive, Handle: half.Handle}
			if _, err := e.ResumeReview(p, RunOpts{}, handBuilt); err == nil || !strings.Contains(err.Error(), "needs the table ProbeReview found") {
				t.Errorf("ResumeReview(hand-built) error = %v; want a refusal naming the probe", err)
			}
		})
	}
}
