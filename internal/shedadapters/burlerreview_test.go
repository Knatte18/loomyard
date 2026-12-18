// burlerreview_test.go pins BurlerReviewProducer and the pieces both half producers share over shedfake.BurlerHalfRunner:
// It covers the constructors' validation, the acceptance record, the round scan and hand-ons.
// It covers the profile each round carries, and the accepted exit and its records.
// It also covers every failure exit's archive set, cancellation, and probe and resume.

package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Compile-time proof that *shedfake.BurlerHalfRunner satisfies BurlerHalfRunner.
var _ BurlerHalfRunner = (*shedfake.BurlerHalfRunner)(nil)

// halfProducerSpec is what a half producer is built from beyond its runner and run directory.
type halfProducerSpec struct {
	profile burlerengine.Profile
	opts    burlerengine.RunOpts
	models  burlerengine.RoundModels
	now     func() time.Time
	// fans and requiresFans are the deps' per-round fan lists and fix-half requirement; the zero value records no names.
	fans         *RoundFans
	requiresFans bool
	// gateFindingsPath is the deps' told gate findings file; empty tells none.
	gateFindingsPath string
	// notifyParent is the deps' told parent notifier; nil tells none.
	notifyParent func(line string) error
	// assist is the deps' assistant reviewer settings; the zero value runs no assistant.
	assist AssistSettings
	// parent is the deps' parent seat; nil asks the parent nothing.
	parent *ParentReviewSeat
	// decisionsEscalated is the deps' flag that the segment's Bouncer escalates decision-class findings itself.
	decisionsEscalated bool
	// snapshot is the deps' target snapshot; nil records no target id.
	snapshot *TargetSnapshot
	// decisionRecordPath is the deps' decision record; empty records no added entries.
	decisionRecordPath string
	// diff is the deps' diff reader; nil gives no diff.
	diff func() (string, error)
	// rubric is the deps' rubric reader; nil keeps the profile's rubric.
	rubric func(review shuttleengine.ModelChoice) (string, error)
	// haltConflictDir is the deps' conflict directory holding the plan executor's halt reason; empty reads none.
	haltConflictDir string
	// gotoVerb and resumeVerb are the deps' told goto and resume commands; empty names the loom verbs.
	gotoVerb, resumeVerb string
}

// newHalfSpec returns a spec over the minimal profile and a fixed clock.
func newHalfSpec() halfProducerSpec {
	return halfProducerSpec{profile: simpleBurlerProfile(), now: fixedClock(archiveTestInstant)}
}

// newReviewProducer builds a BurlerReviewProducer over runDir, failing the test on constructor error.
func newReviewProducer(t *testing.T, runDir string, runner *shedfake.BurlerHalfRunner, spec halfProducerSpec) *BurlerReviewProducer {
	t.Helper()
	p, err := NewBurlerReviewProducer("burler-review", BurlerHalfDeps{Runner: runner, Models: spec.models, Fans: spec.fans, RequiresFans: spec.requiresFans, GateFindingsPath: spec.gateFindingsPath, NotifyParent: spec.notifyParent, DecisionsEscalated: spec.decisionsEscalated, Assist: spec.assist, Parent: spec.parent, Snapshot: spec.snapshot, DecisionRecordPath: spec.decisionRecordPath, Diff: spec.diff, Rubric: spec.rubric, HaltConflictDir: spec.haltConflictDir}, spec.profile, spec.opts, runDir, spec.now)
	if err != nil {
		t.Fatalf("NewBurlerReviewProducer() error = %v; want nil", err)
	}
	return p
}

// writeAcceptedRound writes round n's review and its acceptance record, the state a finished review row leaves.
func writeAcceptedRound(t *testing.T, runDir string, n int, digest string) {
	t.Helper()
	writeRoundFile(t, roundReviewPath(runDir, n))
	if err := writeAcceptance(runDir, n, digest); err != nil {
		t.Fatalf("writeAcceptance(round %d): %v", n, err)
	}
}

// reviewDone is an accepted review with the given digest.
func reviewDone(digest string) burlerengine.ReviewResult {
	return burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeDone, Digest: digest}
}

// requireArchived fails the test unless the file base under dir has exactly want stamped siblings.
func requireArchived(t *testing.T, dir, base string, want int) {
	t.Helper()
	if got := stampedSiblingCount(t, dir, base); got != want {
		t.Errorf("stamped siblings of %s = %d; want %d", base, got, want)
	}
}

// TestNewBurlerHalfProducers_Validation proves both constructors refuse a nil runner;
// they also refuse an empty name, an empty or relative run directory, and the fix constructor an empty review row.
func TestNewBurlerHalfProducers_Validation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	profile := simpleBurlerProfile()
	fake := &shedfake.BurlerHalfRunner{}

	tests := []struct {
		name      string
		runner    BurlerHalfRunner
		pname     string
		reviewRow string
		runDir    string
		wantErr   string
	}{
		{name: "valid", runner: fake, pname: "p", reviewRow: "row", runDir: runs},
		{name: "nil runner", pname: "p", reviewRow: "row", runDir: runs, wantErr: "runner must not be nil"},
		{name: "empty name", runner: fake, reviewRow: "row", runDir: runs, wantErr: "name must not be empty"},
		{name: "empty run dir", runner: fake, pname: "p", reviewRow: "row", wantErr: "runDir must not be empty"},
		{name: "relative run dir", runner: fake, pname: "p", reviewRow: "row", runDir: "relative/runs", wantErr: "is not absolute"},
		{name: "empty review row", runner: fake, pname: "p", runDir: runs, wantErr: "review row must not be empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := BurlerHalfDeps{Runner: tt.runner}
			_, reviewErr := NewBurlerReviewProducer(tt.pname, deps, profile, burlerengine.RunOpts{}, tt.runDir, nil)
			_, fixErr := NewBurlerFixProducer(tt.pname, tt.reviewRow, deps, profile, burlerengine.RunOpts{}, tt.runDir, nil)
			wantReviewErr := tt.wantErr != "" && tt.wantErr != "review row must not be empty"
			if (reviewErr != nil) != wantReviewErr {
				t.Errorf("NewBurlerReviewProducer() error = %v; want an error: %v", reviewErr, wantReviewErr)
			}
			if (fixErr != nil) != (tt.wantErr != "") || (fixErr != nil && !strings.Contains(fixErr.Error(), tt.wantErr)) {
				t.Errorf("NewBurlerFixProducer() error = %v; want one containing %q", fixErr, tt.wantErr)
			}
		})
	}
}

// TestAcceptanceRecord proves the record round-trips a digest.
// It proves an absent record, one that does not parse, one naming another round, and one with no digest read as absent;
// they return a nil error, while an unreadable one is an error.
func TestAcceptanceRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		content    string
		asDir      bool
		wantDigest string
		wantFound  bool
		wantErr    bool
	}{
		{name: "round trip", wantDigest: "abc123", wantFound: true},
		{name: "absent"},
		{name: "not frontmatter", content: "garbage"},
		{name: "another round", content: "---\nround: 2\ndigest: abc\n---\n"},
		{name: "no digest", content: "---\nround: 1\n---\n"},
		{name: "unreadable", asDir: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			switch {
			case tt.wantFound:
				if err := writeAcceptance(runDir, 1, tt.wantDigest); err != nil {
					t.Fatalf("writeAcceptance() = %v; want nil", err)
				}
			case tt.asDir:
				if err := os.Mkdir(roundAcceptancePath(runDir, 1), 0o755); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			case tt.content != "":
				writeRoundFileWith(t, roundAcceptancePath(runDir, 1), tt.content)
			}

			digest, found, err := readAcceptance(runDir, 1)

			if (err != nil) != tt.wantErr || found != tt.wantFound || digest != tt.wantDigest {
				t.Errorf("readAcceptance() = %q, %v, %v; want %q, %v, error %v", digest, found, err, tt.wantDigest, tt.wantFound, tt.wantErr)
			}
		})
	}
}

// writeRoundFileWith writes content at path, creating its parent directory.
func writeRoundFileWith(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

// TestBurlerReviewProducer_Call_RoundScan table-drives the run directory's state against the round this row works on:
// a fresh round, the successor of a judged round, and stray names that are never adopted.
// An unjudged highest complete round or an already accepted review is handed on without spawning;
// the orphans (a review with no record, a record with no review) are archived and reviewed again.
func TestBurlerReviewProducer_Call_RoundScan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, runDir string)
		// wantRound is the round the runner is asked to review, 0 for a hand-on that spawns nothing.
		wantRound int
		// wantHandOn is the review path round the hand-on points at, with its reason.
		wantHandOn    int
		wantReason    string
		wantArchived  map[string]int
		wantSurviving []string
	}{
		{name: "an absent run directory starts at round 1", wantRound: 1},
		{name: "the successor of a judged round", setup: func(t *testing.T, runDir string) { writeJudgedRound(t, runDir, 2) }, wantRound: 3},
		{
			name: "the successor of a converged round, as a Webster reroute after an approved episode, is reviewed",
			setup: func(t *testing.T, runDir string) {
				writeRoundPair(t, runDir, 2)
				if err := os.WriteFile(verdictPath(runDir, 2), []byte(bouncerVerdictContent("CONVERGED")), 0o644); err != nil {
					t.Fatalf("WriteFile(verdict round 2): %v", err)
				}
				if err := os.WriteFile(ledgerPath(runDir, 2), []byte(bouncerLedgerContent(2)), 0o644); err != nil {
					t.Fatalf("WriteFile(ledger round 2): %v", err)
				}
			},
			wantRound: 3,
		},
		{
			name: "stamped, attempt-suffixed and zero-padded names are never adopted",
			setup: func(t *testing.T, runDir string) {
				writeJudgedRound(t, runDir, 1)
				for _, stray := range []string{"round-2-review-20260820T101500Z.md", "round-3b-review.md", "round-02-review.md", "round-2-fixer-report.md"} {
					writeRoundFile(t, filepath.Join(runDir, stray))
				}
			},
			wantRound: 2,
		},
		{
			name:       "an unjudged highest complete round is handed on",
			setup:      func(t *testing.T, runDir string) { writeRoundPair(t, runDir, 1) },
			wantHandOn: 1,
			wantReason: "round 1 is complete but unjudged; handing on for judgment",
		},
		{
			name: "an accepted review is handed on to the fixer",
			setup: func(t *testing.T, runDir string) {
				writeJudgedRound(t, runDir, 1)
				writeAcceptedRound(t, runDir, 2, "d2")
			},
			wantHandOn:    2,
			wantReason:    "round 2 review is accepted; handing on to the fixer",
			wantSurviving: []string{"round-2-review.md", "round-2-acceptance.md"},
		},
		{
			name:         "a review with no acceptance record is reviewed again",
			setup:        func(t *testing.T, runDir string) { writeRoundFile(t, roundReviewPath(runDir, 1)) },
			wantRound:    1,
			wantArchived: map[string]int{"round-1-review.md": 1},
		},
		{
			name: "a review and fixer report with no acceptance record are archived and reviewed again",
			setup: func(t *testing.T, runDir string) {
				writeRoundFile(t, roundReviewPath(runDir, 1))
				writeRoundFile(t, roundFixerReportPath(runDir, 1))
			},
			wantRound:    1,
			wantArchived: map[string]int{"round-1-review.md": 1, "round-1-fixer-report.md": 1},
		},
		{
			name: "an acceptance record with no review is archived",
			setup: func(t *testing.T, runDir string) {
				writeAcceptedRound(t, runDir, 1, "d1")
				_ = os.Remove(roundReviewPath(runDir, 1))
			},
			wantRound:    1,
			wantArchived: map[string]int{"round-1-acceptance.md": 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := filepath.Join(t.TempDir(), "runs")
			if tt.setup != nil {
				if err := os.MkdirAll(runDir, 0o755); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}
				tt.setup(t, runDir)
			}
			runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}
			p := newReviewProducer(t, runDir, runner, newHalfSpec())

			ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

			if !ptr.BudgetExempt {
				t.Error("Call() BudgetExempt = false; want true, since the review row has no counted exit")
			}
			if tt.wantRound > 0 {
				if runner.ReviewCalls != 1 || runner.GotReviewProfiles[0].ReviewPath != roundReviewPath(runDir, tt.wantRound) {
					t.Errorf("Review calls %d with profiles %+v; want one call for round %d", runner.ReviewCalls, runner.GotReviewProfiles, tt.wantRound)
				}
				if runner.GotReviewOpts[0].Round != strconv.Itoa(tt.wantRound) {
					t.Errorf("round token = %q; want %d", runner.GotReviewOpts[0].Round, tt.wantRound)
				}
				if ptr.Path != roundReviewPath(runDir, tt.wantRound) {
					t.Errorf("Call() Path = %q; want the reviewed round's review", ptr.Path)
				}
			}
			if tt.wantHandOn > 0 {
				if runner.ReviewCalls != 0 || runner.ProbeReviewCalls != 0 {
					t.Errorf("Review calls %d, ProbeReview calls %d; want a hand-on that spawns and probes nothing", runner.ReviewCalls, runner.ProbeReviewCalls)
				}
				if ptr.Path != roundReviewPath(runDir, tt.wantHandOn) || ptr.Reason != tt.wantReason {
					t.Errorf("Call() pointer = %+v; want round %d's review with reason %q", ptr, tt.wantHandOn, tt.wantReason)
				}
			}
			for base, want := range tt.wantArchived {
				requireArchived(t, runDir, base, want)
			}
			for _, name := range tt.wantSurviving {
				if _, err := os.Stat(filepath.Join(runDir, name)); err != nil {
					t.Errorf("%s did not survive: %v", name, err)
				}
			}
		})
	}
}

// TestBurlerReviewProducer_Call_ProfileAndOpts proves the profile and options each review carries:
// the round's own review and fixer-report paths and the focus file;
// the template priors followed by the earlier complete rounds in order.
// It also proves the cluster exclusions of an eligible focus file;
// the round token, the picked models and the opts template.
func TestBurlerReviewProducer_Call_ProfileAndOpts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	runDir := t.TempDir()
	writeJudgedRound(t, runDir, 1)
	writeJudgedRound(t, runDir, 2)
	if err := writeRoundUsage(runDir, 2, roundUsage{Fan: "fanX", FansRecorded: true, Lenses: []string{"a", "b", "c"}, Review: &halfUsage{}}); err != nil {
		t.Fatalf("writeRoundUsage: %v", err)
	}
	focus := writeFocusFile(t, runDir, 3, focusFile{Round: 3, ExcludeLenses: []string{"a"}, Focus: []string{"look at the seam"}})

	spec := newHalfSpec()
	spec.profile.ClusterFan = "fanX"
	spec.profile.PriorReviews = []string{"template-review.md"}
	spec.opts = burlerengine.RunOpts{Timeout: 7 * time.Minute}
	spec.models = burlerengine.RoundModels{
		Review: []shuttleengine.ModelChoice{{Model: "r1"}, {Model: "r2"}, {Model: "r3"}},
		Fix:    []shuttleengine.ModelChoice{{Model: "f1"}},
	}
	runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}
	p := newReviewProducer(t, runDir, runner, spec)

	shedfake.CallOK(t, p)

	got, opts := runner.GotReviewProfiles[0], runner.GotReviewOpts[0]
	if got.ReviewPath != roundReviewPath(runDir, 3) || got.FixerReportPath != roundFixerReportPath(runDir, 3) || got.FocusDirective != focus {
		t.Errorf("profile paths = %q, %q, %q; want round 3's review, fixer report and focus file", got.ReviewPath, got.FixerReportPath, got.FocusDirective)
	}
	wantReviews := []string{"template-review.md", roundReviewPath(runDir, 1), roundReviewPath(runDir, 2)}
	if !stringSlicesEqual(got.PriorReviews, wantReviews) {
		t.Errorf("PriorReviews = %v; want %v", got.PriorReviews, wantReviews)
	}
	if want := []string{roundFixerReportPath(runDir, 1), roundFixerReportPath(runDir, 2)}; !stringSlicesEqual(got.PriorFixerReports, want) {
		t.Errorf("PriorFixerReports = %v; want %v", got.PriorFixerReports, want)
	}
	if !stringSlicesEqual(got.ClusterExclude, []string{"a"}) {
		t.Errorf("ClusterExclude = %v; want [a]", got.ClusterExclude)
	}
	if opts.Round != "3" || opts.Timeout != 7*time.Minute || opts.Review.Model != "r3" || opts.Fix.Model != "f1" {
		t.Errorf("opts = %+v; want round 3, the template timeout and round 3's model picks", opts)
	}
	if len(spec.profile.PriorReviews) != 1 {
		t.Errorf("the stored template's PriorReviews = %v; want it untouched", spec.profile.PriorReviews)
	}

	picks := []struct {
		name       string
		review     []string
		fix        []string
		judged     int
		wantFan    string
		wantFixFan string
	}{
		{name: "round 1 takes the first entries", review: []string{"fan-a", "fan-b"}, fix: []string{"fix-a", "fix-b"}, wantFan: "fan-a", wantFixFan: "fix-a"},
		{name: "round 3 of a two-entry list takes the last entries", review: []string{"fan-a", "fan-b"}, fix: []string{"fix-a", "fix-b"}, judged: 2, wantFan: "fan-b", wantFixFan: "fix-b"},
		{name: "an empty entry runs solo", review: []string{"", "fan-b"}, fix: []string{"", "fix-b"}},
	}
	for _, tt := range picks {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			for round := 1; round <= tt.judged; round++ {
				writeJudgedRound(t, runDir, round)
			}
			spec := newHalfSpec()
			spec.fans = &RoundFans{Review: tt.review, Fix: tt.fix}
			runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}
			p := newReviewProducer(t, runDir, runner, spec)

			shedfake.CallOK(t, p)

			if got := runner.GotReviewProfiles[0].ClusterFan; got != tt.wantFan {
				t.Errorf("ClusterFan = %q; want %q", got, tt.wantFan)
			}
			fan, fixFan, err := readRecordedFans(runDir, tt.judged+1)
			if fan != tt.wantFan || fixFan != tt.wantFixFan || err != nil {
				t.Errorf("recorded fans = %q, %q, %v; want %q, %q", fan, fixFan, err, tt.wantFan, tt.wantFixFan)
			}
		})
	}

	t.Run("a record without fans_recorded drops the focus file's exclusion", func(t *testing.T) {
		t.Parallel()
		runDir := t.TempDir()
		writeJudgedRound(t, runDir, 1)
		writeJudgedRound(t, runDir, 2)
		if err := writeRoundUsage(runDir, 2, roundUsage{Fan: "fanX", Lenses: []string{"a", "b", "c"}, Review: &halfUsage{}}); err != nil {
			t.Fatalf("writeRoundUsage: %v", err)
		}
		writeFocusFile(t, runDir, 3, focusFile{Round: 3, ExcludeLenses: []string{"a"}, Focus: []string{"look at the seam"}})
		spec := newHalfSpec()
		spec.fans = &RoundFans{Review: []string{"fanX"}}
		runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}
		p := newReviewProducer(t, runDir, runner, spec)

		shedfake.CallOK(t, p)

		if got := runner.GotReviewProfiles[0].ClusterExclude; len(got) != 0 {
			t.Errorf("ClusterExclude = %v; want none, since round 2's record does not say its names were recorded", got)
		}
	})

	diffRows := []struct {
		name     string
		diff     func() (string, error)
		wantDiff string
	}{
		{name: "the told diff reaches the spawned profile", diff: func() (string, error) { return "diff --git a/x b/x\n", nil }, wantDiff: "diff --git a/x b/x\n"},
		{name: "a failed diff read spawns with no diff", diff: func() (string, error) { return "", errors.New("no merge base") }},
		{name: "no diff reader spawns with no diff"},
	}
	for _, tt := range diffRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spec := newHalfSpec()
			spec.diff = tt.diff
			runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}

			shedfake.CallOK(t, newReviewProducer(t, filepath.Join(t.TempDir(), "run"), runner, spec))

			if got := runner.GotReviewProfiles[0].Diff; got != tt.wantDiff {
				t.Errorf("spawned profile's Diff = %q; want %q", got, tt.wantDiff)
			}
		})
	}

	t.Run("a retried attempt shares the one diff read", func(t *testing.T) {
		t.Parallel()
		const told = "diff --git a/x b/x\n"
		reads := 0
		spec := newHalfSpec()
		spec.diff = func() (string, error) {
			reads++
			return told, nil
		}
		runDir := filepath.Join(t.TempDir(), "run")
		runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{{Outcome: shuttleengine.OutcomeDied}, reviewDone("d")}}
		runner.DuringReview = func(int) { writeRoundFile(t, roundReviewPath(runDir, 1)) }

		shedfake.CallOK(t, newReviewProducer(t, runDir, runner, spec))

		if reads != 1 {
			t.Errorf("diff reads = %d; want 1 shared by both attempts", reads)
		}
		if len(runner.GotReviewProfiles) != 2 || runner.GotReviewProfiles[0].Diff != told || runner.GotReviewProfiles[1].Diff != told {
			t.Errorf("spawned profiles = %+v; want two, both carrying the told diff", runner.GotReviewProfiles)
		}
	})

	t.Run("a Rubric seam's answer sets the round's profile rubric", func(t *testing.T) {
		t.Parallel()
		spec := newHalfSpec()
		spec.profile.Rubric = "the template's rubric"
		reviewChoice := shuttleengine.ModelChoice{Engine: "e1", Model: "m1"}
		spec.models = burlerengine.RoundModels{Review: []shuttleengine.ModelChoice{reviewChoice}}
		var gotChoice shuttleengine.ModelChoice
		spec.rubric = func(review shuttleengine.ModelChoice) (string, error) {
			gotChoice = review
			return "the round's rubric", nil
		}
		runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}

		shedfake.CallOK(t, newReviewProducer(t, filepath.Join(t.TempDir(), "run"), runner, spec))

		if gotChoice != reviewChoice {
			t.Errorf("Rubric seam got review choice %+v; want the round's %+v", gotChoice, reviewChoice)
		}
		if got := runner.GotReviewProfiles[0].Rubric; got != "the round's rubric" {
			t.Errorf("spawned profile's Rubric = %q; want the Rubric seam's answer", got)
		}
		if spec.profile.Rubric != "the template's rubric" {
			t.Errorf("the stored template's Rubric = %q; want it untouched", spec.profile.Rubric)
		}
	})

	t.Run("a failing Rubric seam fails the call and spawns no reviewer", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("rubric unreadable")
		spec := newHalfSpec()
		spec.rubric = func(shuttleengine.ModelChoice) (string, error) { return "", sentinel }
		runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}
		p := newReviewProducer(t, filepath.Join(t.TempDir(), "run"), runner, spec)

		if _, _, err := p.Call(context.Background()); !errors.Is(err, sentinel) {
			t.Errorf("Call() error = %v; want it to wrap %v", err, sentinel)
		}
		if len(runner.GotReviewProfiles) != 0 {
			t.Errorf("spawned reviews = %d; want none", len(runner.GotReviewProfiles))
		}
	})

	t.Run("round 1 has no round context", func(t *testing.T) {
		t.Parallel()
		runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}
		p := newReviewProducer(t, filepath.Join(t.TempDir(), "run"), runner, newHalfSpec())

		shedfake.CallOK(t, p)

		if got := runner.GotReviewProfiles[0].Round; got != nil {
			t.Errorf("round 1's Round = %+v; want nil", got)
		}
	})

	// Each row lays round 1 out as complete and judged.
	// It takes a snapshot of the target before round 1's record is written.
	// The target file is edited after the snapshot, so round 2 starts over a changed target.
	roundTwoRows := []struct {
		name string
		// withTargetID writes the snapshot's id into round 1's record.
		withTargetID bool
		prepare      func(t *testing.T, runDir string, snapshot TargetSnapshot)
		// wantIncremental is the round context's Incremental; wantChanged is the changes file's lines, nil for no changes file.
		wantIncremental bool
		wantChanged     []string
	}{
		{name: "round 2 gets an incremental round and a changes file of the edited target files", withTargetID: true, wantIncremental: true, wantChanged: []string{"target.txt"}},
		{name: "a round 1 record with no target id gets no changes file", wantIncremental: true},
		{
			name: "a deleted cache copy gets no changes file", withTargetID: true, wantIncremental: true,
			prepare: func(t *testing.T, _ string, snapshot TargetSnapshot) {
				if err := os.RemoveAll(snapshot.CacheDir); err != nil {
					t.Fatalf("RemoveAll(cache) = %v; want nil", err)
				}
			},
		},
		{
			name: "an amendment generation is not incremental and gets no changes file", withTargetID: true,
			prepare: func(t *testing.T, runDir string, _ TargetSnapshot) {
				if err := writeGenerationRecord(runDir, generationRecord{Number: 2, Amendment: true}); err != nil {
					t.Fatalf("writeGenerationRecord() = %v; want nil", err)
				}
			},
		},
	}
	for _, tt := range roundTwoRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeSnapshotFile(t, root, "target.txt", "one\n")
			writeSnapshotFile(t, root, "other.txt", "other\n")
			snapshot := TargetSnapshot{Scope: burlerengine.FixScopeOverlay, WorktreeRoot: root, Paths: []string{"target.txt", "other.txt"}, CacheDir: filepath.Join(root, "cache")}
			runDir := filepath.Join(root, "run")
			writeJudgedRound(t, runDir, 1)
			writeCompleteRound(t, runDir, 1, false)
			id, err := snapshot.Take()
			if err != nil {
				t.Fatalf("Take() = %v; want nil", err)
			}
			if tt.withTargetID {
				if err := updateRoundSnapshot(runDir, 1, func(rec *roundSnapshot, _ bool) { rec.TargetID = id }); err != nil {
					t.Fatalf("updateRoundSnapshot() = %v; want nil", err)
				}
			}
			writeSnapshotFile(t, root, "target.txt", "edited\n")
			if tt.prepare != nil {
				tt.prepare(t, runDir, snapshot)
			}
			spec := newHalfSpec()
			spec.profile.Target = burlerengine.FileSet{Paths: []string{"target.txt", "other.txt"}}
			spec.snapshot = &snapshot
			runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}

			shedfake.CallOK(t, newReviewProducer(t, runDir, runner, spec))

			got := runner.GotReviewProfiles[0].Round
			if got == nil || got.Incremental != tt.wantIncremental {
				t.Fatalf("round 2's Round = %+v; want a context with Incremental %v", got, tt.wantIncremental)
			}
			changed, hasChanges, err := readRoundChanges(runDir, 2)
			if err != nil || hasChanges != (tt.wantChanged != nil) || !stringSlicesEqual(changed, tt.wantChanged) {
				t.Errorf("changes file = %v, %v, %v; want %v", changed, hasChanges, err, tt.wantChanged)
			}
			if got.HasChanges != hasChanges || !stringSlicesEqual(got.Changed, changed) {
				t.Errorf("Round changes = %v, %v; want the changes file's %v, %v", got.HasChanges, got.Changed, hasChanges, changed)
			}
		})
	}

	t.Run("a parent seat's ask reaches the spawned and the probed profile", func(t *testing.T) {
		t.Parallel()
		f := newParentFixture(t)
		f.judgeRounds(t, 1)
		writeCompleteRound(t, f.runDir, 1, false)
		f.recordAsk(t, priorAsk{ask: burlerengine.ParentAsk{Round: 2, State: burlerengine.ParentAskDone}})
		runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}

		shedfake.CallOK(t, f.producer(t, runner))

		want := f.files.ReportPath(1)
		spawned, probed := runner.GotReviewProfiles[0].Round, runner.GotProbeReviewProfiles[0].Round
		if spawned == nil || probed == nil || spawned.ParentReportPath != want || probed.ParentReportPath != want {
			t.Errorf("ParentReportPath on the spawned and probed rounds = %+v, %+v; want %q on both", spawned, probed, want)
		}
	})
}

// TestBurlerReviewProducer_Call_RecordsRoundFans proves a row with fan lists writes the round's names before the spawn.
// The flag is written with them.
// Its DuringReview hook reads the record, so each recording row proves the write came first.
// It proves a failed write spawns nothing and archives the round.
// It also proves a row with no lists writes no flag,
// and an already accepted round is handed on with the record left unwritten.
func TestBurlerReviewProducer_Call_RecordsRoundFans(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		fans  *RoundFans
		setup func(t *testing.T, runDir string)
		// wantAtSpawn holds the names the record held at spawn; nil when no spawn is expected to see the flag.
		wantAtSpawn *[2]string
		wantErr     bool
		wantSpawns  int
		wantFlag    bool
		wantStale   int
	}{
		{name: "a fanned entry", fans: &RoundFans{Review: []string{"fan-a"}, Fix: []string{"fix-a"}}, wantAtSpawn: &[2]string{"fan-a", "fix-a"}, wantSpawns: 1, wantFlag: true},
		{name: "an empty entry records empty names with the flag", fans: &RoundFans{Review: []string{""}, Fix: []string{""}}, wantAtSpawn: &[2]string{"", ""}, wantSpawns: 1, wantFlag: true},
		{
			name: "a failed write spawns nothing and archives the round",
			fans: &RoundFans{Review: []string{"fan-a"}},
			setup: func(t *testing.T, runDir string) {
				writeRoundFile(t, roundReviewPath(runDir, 1))
				if err := os.Mkdir(roundUsagePath(runDir, 1), 0o755); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			},
			wantErr: true, wantStale: 1,
		},
		{name: "a row with no lists writes no flag", wantSpawns: 1},
		{
			name: "a flagless record left by a refused fix half is recorded afresh",
			fans: &RoundFans{Review: []string{"fan-a"}, Fix: []string{"fix-a"}},
			setup: func(t *testing.T, runDir string) {
				if err := writeRoundUsage(runDir, 1, roundUsage{Fan: "stale"}); err != nil {
					t.Fatalf("writeRoundUsage: %v", err)
				}
			},
			wantAtSpawn: &[2]string{"fan-a", "fix-a"}, wantSpawns: 1, wantFlag: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			if tt.setup != nil {
				tt.setup(t, runDir)
			}
			spec := newHalfSpec()
			spec.fans = tt.fans
			runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d")}}
			var atSpawn *[2]string
			runner.DuringReview = func(int) {
				if fan, fixFan, err := readRecordedFans(runDir, 1); err == nil {
					atSpawn = &[2]string{fan, fixFan}
				}
			}
			p := newReviewProducer(t, runDir, runner, spec)

			_, _, err := p.Call(context.Background())

			if (err != nil) != tt.wantErr {
				t.Fatalf("Call() error = %v; want an error: %v", err, tt.wantErr)
			}
			if runner.ReviewCalls != tt.wantSpawns {
				t.Errorf("Review calls = %d; want %d", runner.ReviewCalls, tt.wantSpawns)
			}
			if !reflect.DeepEqual(atSpawn, tt.wantAtSpawn) {
				t.Errorf("names recorded when the reviewer was spawned = %v; want %v", atSpawn, tt.wantAtSpawn)
			}
			requireArchived(t, runDir, "round-1-review.md", tt.wantStale)
			if usage, readErr := readRoundUsage(runDir, 1); !tt.wantErr && (readErr != nil || usage.FansRecorded != tt.wantFlag) {
				t.Errorf("usage record = %+v, %v; want fans_recorded %v", usage, readErr, tt.wantFlag)
			}
		})
	}

	t.Run("an already accepted round is handed on and the record stays unwritten", func(t *testing.T) {
		t.Parallel()
		runDir := t.TempDir()
		writeAcceptedRound(t, runDir, 1, "d1")
		spec := newHalfSpec()
		spec.fans = &RoundFans{Review: []string{"fan-a"}, Fix: []string{"fix-a"}}
		runner := &shedfake.BurlerHalfRunner{}
		p := newReviewProducer(t, runDir, runner, spec)

		shedfake.CallOK(t, p)

		if _, err := os.Stat(roundUsagePath(runDir, 1)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(usage record) = %v; want it absent", err)
		}
	})
}

// TestBurlerReviewProducer_Call_AcceptedReviewIsRecorded proves an accepted review hands on as a BudgetExempt Stuck.
// The hand-on has the review as its Path, never Done.
// It proves the acceptance record carries the result's digest,
// and that the review half's usage, fan and lenses are merged into the round's usage record.
func TestBurlerReviewProducer_Call_AcceptedReviewIsRecorded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		name   string
		engine string
	}{
		{"a half that ran on an engine", "claude"},
		{"a half with no engine", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			requireAcceptedReviewRecorded(t, tt.engine)
		})
	}
}

// requireAcceptedReviewRecorded runs an accepted review whose half names engine.
// It fails t unless the round's usage record holds that engine, with no `engine:` key when engine is empty.
func requireAcceptedReviewRecorded(t *testing.T, engine string) {
	t.Helper()
	runDir := t.TempDir()
	spec := newHalfSpec()
	// The record holds the fan the round was spawned under; the template's own fan, edited since, must not overwrite it.
	spec.profile.ClusterFan = "edited"
	if err := recordRoundFans(runDir, 1, spec.now, "fanX", ""); err != nil {
		t.Fatalf("recordRoundFans() = %v; want nil", err)
	}
	spec.models = burlerengine.RoundModels{Review: []shuttleengine.ModelChoice{{Model: "reviewer", Effort: "low"}}}
	started := time.Date(2026, 8, 16, 15, 0, 0, 0, time.UTC)
	result := burlerengine.ReviewResult{
		Outcome: shuttleengine.OutcomeDone,
		Digest:  "digest-1",
		Lenses:  []string{"style"},
		Review:  burlerengine.Half{Engine: engine, StartedAt: started, EndedAt: started.Add(time.Minute), Usage: shuttleengine.SessionUsage{Known: true, Fresh: 100, ForkFresh: 25, Forks: 2}},
		Gate: &shuttleengine.GateOutcome{Passed: true, Attempts: 1, Entries: []shuttleengine.GateEntryOutcome{
			{Name: "review", Attempts: 1, Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanRework, Start: started, End: started.Add(4 * time.Second)}}},
		}},
	}
	runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{result}}
	spec.gateFindingsPath = filepath.Join(t.TempDir(), "gate-findings", "burler-review.md")
	writeRoundFile(t, spec.gateFindingsPath)
	p := newReviewProducer(t, runDir, runner, spec)

	ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

	if got, err := os.ReadFile(spec.gateFindingsPath); err != nil || string(got) != "x" {
		t.Errorf("findings file = %q, %v; want the earlier halt's %q kept by a review whose gate passed", got, err, "x")
	}
	if ptr.Path != roundReviewPath(runDir, 1) || !ptr.BudgetExempt || ptr.GateAttempts == nil || *ptr.GateAttempts != 1 {
		t.Errorf("Call() pointer = %+v; want round 1's review, BudgetExempt and the review gate's one attempt", ptr)
	}
	wantSpans := []shedengine.GateSpan{{Gate: "review", Kind: shedengine.GateSpanKindRework, Start: "2026-08-16T15:00:00Z", End: "2026-08-16T15:00:04Z"}}
	if !reflect.DeepEqual(ptr.GateSpans, wantSpans) {
		t.Errorf("Call() pointer spans = %+v; want %+v", ptr.GateSpans, wantSpans)
	}
	if digest, found, err := readAcceptance(runDir, 1); digest != "digest-1" || !found || err != nil {
		t.Errorf("acceptance record = %q, %v, %v; want digest-1 recorded", digest, found, err)
	}
	usage, err := readCompletedRoundUsage(runDir, 1)
	if err != nil {
		t.Fatalf("readCompletedRoundUsage() = %v; want nil", err)
	}
	if usage.Fan != "fanX" || !stringSlicesEqual(usage.Lenses, []string{"style"}) || usage.Review.Model != "reviewer" || usage.Review.Effort != "low" || usage.Fix != nil {
		t.Errorf("usage record = %+v; want the review half only, with its fan, lenses and model", usage)
	}
	if usage.Review.Forks == nil || *usage.Review.Forks != 2 || usage.Review.ForkFreshShare == nil || *usage.Review.ForkFreshShare != 0.25 {
		t.Errorf("review usage forks = %v share = %v; want 2 forks and a quarter fresh share", usage.Review.Forks, usage.Review.ForkFreshShare)
	}
	if usage.Review.Engine != engine {
		t.Errorf("review usage engine = %q; want %q", usage.Review.Engine, engine)
	}
	raw, err := os.ReadFile(roundUsagePath(runDir, 1))
	if err != nil {
		t.Fatalf("ReadFile(usage record) = %v; want nil", err)
	}
	if hasEngineKey := strings.Contains(string(raw), "engine:"); hasEngineKey != (engine != "") {
		t.Errorf("usage record holds an engine key = %v; want %v\n%s", hasEngineKey, engine != "", raw)
	}
}

// TestBurlerReviewProducer_Call_FailureExits table-drives every way a review ends without an accepted review.
// A retried died/timeout attempt gets its stale outputs archived and the token <n>b.
// Two in a row, a runner error, an unrecognized outcome and a failed acceptance write are hard errors,
// and each archives the round's review and acceptance record.
// A reviewer that could not be stopped returns bare, with nothing archived and no retry.
func TestBurlerReviewProducer_Call_FailureExits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	died := burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeDied}
	timeout := burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeTimeout}
	notStarted := burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeDied, NotStarted: true}
	stalled := burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeAPIError, Review: burlerengine.Half{DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"}}
	mismatchErr := func(spawned int) error {
		return fmt.Errorf("burler: %w (requested 2, spawned %d)", burlerengine.ErrClusterForksMissing, spawned)
	}
	// chairEnded is a done chair whose fork audit failed, as the review half returns it.
	// It carries the strand and the states a halt note must name.
	chairEnded := func(strand string, states ...shuttleengine.SessionState) burlerengine.ReviewResult {
		return burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeDone, Review: burlerengine.Half{StrandGUID: strand}, SessionStates: states}
	}
	interrupted := shuttleengine.SessionState{Name: shuttleengine.SessionIdleStalled, Cause: "interrupt"}

	tests := []struct {
		name         string
		results      []burlerengine.ReviewResult
		errs         []error
		duringReview func(t *testing.T, runDir string, i int)
		wantErr      string
		// wantErrAll are further substrings the error must hold.
		wantErrAll []string
		wantErrIs  error
		wantCalls  int
		// wantRetry marks a row whose second attempt retries round 1 under the token 1b;
		// the first attempt's review is archived.
		wantRetry    bool
		wantArchived int
	}{
		{name: "died then done is retried", results: []burlerengine.ReviewResult{died, reviewDone("d")}, wantCalls: 2, wantRetry: true},
		{name: "a fork-count mismatch then done is retried", results: []burlerengine.ReviewResult{chairEnded("strand-a"), reviewDone("d")}, errs: []error{mismatchErr(1), nil}, wantCalls: 2, wantRetry: true},
		{name: "a no-audit mismatch then done is retried", results: []burlerengine.ReviewResult{chairEnded("strand-a"), reviewDone("d")}, errs: []error{fmt.Errorf("burler: %w (requested 2, spawned 0)", burlerengine.ErrClusterForksMissing), nil}, wantCalls: 2, wantRetry: true},
		{
			name:    "a fork-count mismatch on both attempts names both counts, the strand and the states",
			results: []burlerengine.ReviewResult{chairEnded("strand-a"), chairEnded("strand-b", shuttleengine.SessionState{Name: shuttleengine.SessionBusy, Cause: "turn"}, interrupted)},
			errs:    []error{mismatchErr(1), mismatchErr(3)},
			wantErr: "two failed attempts", wantErrAll: []string{"requested 2, spawned 1", "requested 2, spawned 3", `"strand-b"`, "busy/turn, idle-stalled/interrupt"},
			wantErrIs: burlerengine.ErrClusterForksMissing, wantCalls: 2, wantArchived: 2,
		},
		{
			name:    "a fork-count mismatch then a died attempt names the mismatch and the death",
			results: []burlerengine.ReviewResult{chairEnded("strand-a", interrupted), died},
			errs:    []error{mismatchErr(1), nil},
			wantErr: "two failed attempts", wantErrAll: []string{"requested 2, spawned 1", "outcome died", "idle-stalled/interrupt"},
			wantCalls: 2, wantArchived: 2,
		},
		{name: "a different fork violation is not retried", results: []burlerengine.ReviewResult{chairEnded("strand-a")}, errs: []error{errors.New("burler: a fork wrote a file")}, wantErr: "a fork wrote a file", wantCalls: 1, wantArchived: 1},
		// Each attempt leaves a review file.
		// The first is archived before the second attempt; the second is archived on the failure exit.
		{name: "two died/timeout outcomes in a row", results: []burlerengine.ReviewResult{died, timeout}, wantErr: "two consecutive died/timeout outcomes", wantCalls: 2, wantArchived: 2},
		{name: "two not-started deaths wrap ErrNotStarted", results: []burlerengine.ReviewResult{notStarted, notStarted}, wantErr: "two consecutive", wantErrIs: shuttleengine.ErrNotStarted, wantCalls: 2, wantArchived: 2},
		{name: "an API-error stall then done is retried", results: []burlerengine.ReviewResult{stalled, reviewDone("d")}, wantCalls: 2, wantRetry: true},
		{name: "two API-error stalls in a row name the stall", results: []burlerengine.ReviewResult{stalled, stalled}, wantErr: "two consecutive", wantErrAll: []string{"overloaded"}, wantErrIs: shuttleengine.ErrAgentDiedOnAPIError, wantCalls: 2, wantArchived: 2},
		{name: "a fork-count mismatch then an API-error stall names the stall", results: []burlerengine.ReviewResult{chairEnded("strand-a"), stalled}, errs: []error{mismatchErr(1), nil}, wantErr: "two failed attempts", wantErrIs: shuttleengine.ErrAgentDiedOnAPIError, wantCalls: 2, wantArchived: 2},
		{name: "a runner error is not retried", errs: []error{errors.New("strict parse refused")}, wantErr: "strict parse refused", wantCalls: 1, wantArchived: 1},
		{name: "an unrecognized outcome", results: []burlerengine.ReviewResult{{Outcome: "weird"}}, wantErr: `unrecognized burler outcome "weird"`, wantCalls: 1, wantArchived: 1},
		{
			name:    "a failed acceptance write",
			results: []burlerengine.ReviewResult{reviewDone("d")},
			duringReview: func(t *testing.T, runDir string, i int) {
				writeRoundFile(t, roundReviewPath(runDir, 1))
				if err := os.Mkdir(roundAcceptancePath(runDir, 1), 0o755); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			},
			wantErr: "write round 1 acceptance record", wantCalls: 1, wantArchived: 1,
		},
		{name: "a reviewer that could not be stopped", errs: []error{burlerengine.ErrHalfNotStopped}, wantErrIs: burlerengine.ErrHalfNotStopped, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			runner := &shedfake.BurlerHalfRunner{ReviewResults: tt.results, ReviewErrs: tt.errs}
			runner.DuringReview = func(i int) {
				if tt.duringReview != nil {
					tt.duringReview(t, runDir, i)
					return
				}
				writeRoundFile(t, roundReviewPath(runDir, 1))
			}
			p := newReviewProducer(t, runDir, runner, newHalfSpec())

			outcome, _, err := p.Call(context.Background())

			wantErr := tt.wantErr != "" || tt.wantErrIs != nil
			if (err != nil) != wantErr {
				t.Fatalf("Call() = %q, %v; want an error: %v", outcome, err, wantErr)
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Call() error = %q; want it to contain %q", err, tt.wantErr)
			}
			for _, want := range tt.wantErrAll {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Call() error = %v; want it to contain %q", err, want)
				}
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Errorf("Call() error = %v; want it to wrap %v", err, tt.wantErrIs)
			}
			if outcome == shedengine.Done {
				t.Error("Call() outcome = Done; the review row never returns Done")
			}
			if runner.ReviewCalls != tt.wantCalls {
				t.Errorf("Review calls = %d; want %d", runner.ReviewCalls, tt.wantCalls)
			}
			if wantErr {
				requireArchived(t, runDir, "round-1-review.md", tt.wantArchived)
			}
			if tt.wantRetry {
				if runner.GotReviewOpts[0].Round != "1" || runner.GotReviewOpts[1].Round != "1b" {
					t.Errorf("round tokens = %q, %q; want 1 then 1b", runner.GotReviewOpts[0].Round, runner.GotReviewOpts[1].Round)
				}
				requireArchived(t, runDir, "round-1-review.md", 1)
			}
		})
	}
}

// TestBurlerReviewProducer_Call_Cancellation proves a cancelled context returns the cancellation error.
// It covers a context cancelled before the call, during a failing attempt, and after an accepted review.
// A failing attempt archives the round; an accepted review keeps its review and record.
func TestBurlerReviewProducer_Call_Cancellation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("before the call nothing runs", func(t *testing.T) {
		t.Parallel()
		runner := &shedfake.BurlerHalfRunner{}
		p := newReviewProducer(t, t.TempDir(), runner, newHalfSpec())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, _, err := p.Call(ctx); !errors.Is(err, context.Canceled) || runner.ReviewCalls != 0 {
			t.Errorf("Call() error = %v with %d Review calls; want context.Canceled and none", err, runner.ReviewCalls)
		}
	})

	t.Run("during a failing attempt the round is archived", func(t *testing.T) {
		t.Parallel()
		runDir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		runner := &shedfake.BurlerHalfRunner{ReviewErrs: []error{errors.New("boom")}}
		runner.DuringReview = func(int) { writeRoundFile(t, roundReviewPath(runDir, 1)); cancel() }
		p := newReviewProducer(t, runDir, runner, newHalfSpec())

		if _, _, err := p.Call(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Call() error = %v; want context.Canceled over the runner's error", err)
		}
		requireArchived(t, runDir, "round-1-review.md", 1)
	})

	t.Run("after an accepted review its artifacts survive", func(t *testing.T) {
		t.Parallel()
		runDir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d1")}}
		runner.DuringReview = func(int) { writeRoundFile(t, roundReviewPath(runDir, 1)); cancel() }
		p := newReviewProducer(t, runDir, runner, newHalfSpec())

		if _, _, err := p.Call(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Call() error = %v; want context.Canceled", err)
		}
		requireArchived(t, runDir, "round-1-review.md", 0)
		if digest, found, _ := readAcceptance(runDir, 1); digest != "d1" || !found {
			t.Errorf("acceptance record = %q, %v; want d1 recorded before the cancellation was observed", digest, found)
		}
	})
}

// TestBurlerReviewProducer_Call_ProbeAndResume proves a live reviewer is probed before anything is archived.
// A live reviewer is resumed rather than respawned.
// A resumed done review is accepted like a spawned one, and a resumed death falls through to a fresh attempt.
// A half that is not live proceeds to the spawn.
// A probe error or an unstoppable reviewer returns bare, without archiving the stale review on disk.
// Any other resume error archives the round.
func TestBurlerReviewProducer_Call_ProbeAndResume(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	live := burlerengine.LiveHalf{State: burlerengine.HalfLive}
	resumedStart := time.Date(2026, 8, 16, 15, 0, 0, 0, time.UTC)
	resumed := reviewDone("resumed")
	resumed.Gate = &shuttleengine.GateOutcome{Passed: true, Attempts: 2, Entries: []shuttleengine.GateEntryOutcome{
		{Name: "review", Attempts: 2, Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanGate, Start: resumedStart, End: resumedStart.Add(time.Second)}}},
	}}
	two := 2

	tests := []struct {
		name         string
		probe        []burlerengine.LiveHalf
		probeErr     error
		resume       burlerengine.ReviewResult
		resumeErr    error
		wantErr      string
		wantErrIs    error
		wantReviews  int
		wantResumes  int
		wantArchived int
		wantRecorded string
		// wantAttempts and wantSpans are the accepted pointer's gate count and spans;
		// both are nil when the accepted result carried no gate.
		wantAttempts *int
		wantSpans    []shedengine.GateSpan
	}{
		{name: "not live proceeds to the spawn", wantReviews: 1, wantArchived: 1, wantRecorded: "spawned"},
		{
			name: "a live reviewer is resumed and accepted", probe: []burlerengine.LiveHalf{live}, resume: resumed, wantResumes: 1, wantRecorded: "resumed",
			wantAttempts: &two, wantSpans: []shedengine.GateSpan{{Gate: "review", Kind: shedengine.GateSpanKindGate, Start: "2026-08-16T15:00:00Z", End: "2026-08-16T15:00:01Z"}},
		},
		{name: "a resumed death falls through to a fresh attempt", probe: []burlerengine.LiveHalf{live}, resume: burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeDied}, wantResumes: 1, wantReviews: 1, wantArchived: 1, wantRecorded: "spawned"},
		{name: "a resumed API-error stall falls through to a fresh attempt", probe: []burlerengine.LiveHalf{live}, resume: burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeAPIError, Review: burlerengine.Half{DeathCause: shuttleengine.SessionCauseAPIError}}, wantResumes: 1, wantReviews: 1, wantArchived: 1, wantRecorded: "spawned"},
		{name: "a resumed review that fails with the fork-count sentinel falls through to a fresh attempt", probe: []burlerengine.LiveHalf{live}, resumeErr: fmt.Errorf("burler: %w (requested 2, spawned 1)", burlerengine.ErrClusterForksMissing), wantResumes: 1, wantReviews: 1, wantArchived: 1, wantRecorded: "spawned"},
		{name: "a resumed unrecognized outcome archives the round", probe: []burlerengine.LiveHalf{live}, resume: burlerengine.ReviewResult{Outcome: "weird"}, wantErr: "unrecognized outcome", wantResumes: 1, wantArchived: 1},
		{name: "a probe error returns bare", probeErr: errors.New("reed unreadable"), wantErr: "probe the reviewer"},
		{name: "an unstoppable reviewer returns bare", probe: []burlerengine.LiveHalf{live}, resumeErr: burlerengine.ErrHalfNotStopped, wantErrIs: burlerengine.ErrHalfNotStopped, wantResumes: 1},
		{name: "any other resume error archives the round", probe: []burlerengine.LiveHalf{live}, resumeErr: errors.New("strict parse refused"), wantErr: "strict parse refused", wantResumes: 1, wantArchived: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			// A stale review of the round: archived by a spawn, untouched by every exit that must not archive.
			writeRoundFile(t, roundReviewPath(runDir, 1))
			runner := &shedfake.BurlerHalfRunner{
				LiveReviews: tt.probe, ProbeReviewErrs: []error{tt.probeErr},
				ResumeReviewResults: []burlerengine.ReviewResult{tt.resume}, ResumeReviewErrs: []error{tt.resumeErr},
				ReviewResults: []burlerengine.ReviewResult{reviewDone("spawned")},
			}
			p := newReviewProducer(t, runDir, runner, newHalfSpec())

			_, ptr, err := p.Call(context.Background())

			wantErr := tt.wantErr != "" || tt.wantErrIs != nil
			if (err != nil) != wantErr {
				t.Fatalf("Call() error = %v; want an error: %v", err, wantErr)
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Call() error = %q; want it to contain %q", err, tt.wantErr)
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Errorf("Call() error = %v; want it to wrap %v", err, tt.wantErrIs)
			}
			if runner.ReviewCalls != tt.wantReviews || runner.ResumeReviewCalls != tt.wantResumes {
				t.Errorf("Review calls %d, ResumeReview calls %d; want %d and %d", runner.ReviewCalls, runner.ResumeReviewCalls, tt.wantReviews, tt.wantResumes)
			}
			requireArchived(t, runDir, "round-1-review.md", tt.wantArchived)
			if !wantErr {
				if digest, _, _ := readAcceptance(runDir, 1); digest != tt.wantRecorded || ptr.Path != roundReviewPath(runDir, 1) {
					t.Errorf("recorded digest %q and Path %q; want %q and round 1's review", digest, ptr.Path, tt.wantRecorded)
				}
				if (ptr.GateAttempts == nil) != (tt.wantAttempts == nil) || (ptr.GateAttempts != nil && *ptr.GateAttempts != *tt.wantAttempts) || !reflect.DeepEqual(ptr.GateSpans, tt.wantSpans) {
					t.Errorf("gate attempts %v and spans %+v; want %v and %+v", ptr.GateAttempts, ptr.GateSpans, tt.wantAttempts, tt.wantSpans)
				}
			}
			if len(runner.GotProbeReviewOpts) != 1 || runner.GotProbeReviewOpts[0].Round != "1" {
				t.Errorf("probe opts = %+v; want one probe under round token 1", runner.GotProbeReviewOpts)
			}
		})
	}

	// The round recorded fan-a when its reviewer was spawned; the list now says fan-b.
	fansRows := []struct {
		name        string
		resume      burlerengine.ReviewResult
		wantResumes int
		wantSpawns  int
		wantFan     string
	}{
		{name: "a live reviewer is probed and resumed under the fan it was spawned with", resume: reviewDone("resumed"), wantResumes: 1, wantFan: "fan-a"},
		{name: "a resumed reviewer that had already died is respawned under the current list", resume: burlerengine.ReviewResult{Outcome: shuttleengine.OutcomeDied}, wantResumes: 1, wantSpawns: 1, wantFan: "fan-b"},
	}
	for _, tt := range fansRows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			spec := newHalfSpec()
			spec.fans = &RoundFans{Review: []string{"fan-b"}}
			if err := recordRoundFans(runDir, 1, spec.now, "fan-a", ""); err != nil {
				t.Fatalf("recordRoundFans() = %v; want nil", err)
			}
			writeRoundFile(t, roundReviewPath(runDir, 1))
			runner := &shedfake.BurlerHalfRunner{
				LiveReviews:         []burlerengine.LiveHalf{live},
				ResumeReviewResults: []burlerengine.ReviewResult{tt.resume},
				ReviewResults:       []burlerengine.ReviewResult{reviewDone("spawned")},
			}
			p := newReviewProducer(t, runDir, runner, spec)

			shedfake.CallOK(t, p)

			if runner.ResumeReviewCalls != tt.wantResumes || runner.ReviewCalls != tt.wantSpawns {
				t.Errorf("ResumeReview calls %d, Review calls %d; want %d and %d", runner.ResumeReviewCalls, runner.ReviewCalls, tt.wantResumes, tt.wantSpawns)
			}
			if got := runner.GotProbeReviewProfiles[0].ClusterFan; got != "fan-a" {
				t.Errorf("probe ran under fan %q; want the recorded fan-a", got)
			}
			if got := runner.GotResumeReviewProfiles[0].ClusterFan; got != "fan-a" {
				t.Errorf("resume ran under fan %q; want the recorded fan-a", got)
			}
			if tt.wantSpawns > 0 {
				if got := runner.GotReviewProfiles[0].ClusterFan; got != tt.wantFan {
					t.Errorf("spawn ran under fan %q; want %q", got, tt.wantFan)
				}
			}
			if fan, _, err := readRecordedFans(runDir, 1); fan != tt.wantFan || err != nil {
				t.Errorf("recorded fan = %q, %v; want %q", fan, err, tt.wantFan)
			}
		})
	}
}
