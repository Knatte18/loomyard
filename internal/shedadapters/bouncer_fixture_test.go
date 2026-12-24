// bouncer_fixture_test.go is the Bouncer tests' rig: the fixture, builders, harnesses, fakes and assertions they share.
// A test needing a new Bouncer helper of that kind adds it here.

package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
)

// bouncerFixtureStampHash is a fake but well-formed sha256 hash of 64 lowercase hex digits.
const bouncerFixtureStampHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const (
	bouncerFixtureRubricName  = "bouncer-template-rubric"
	bouncerFixtureRubricBody  = "# Rubric\n\nBe thorough and cite evidence.\n"
	bouncerFixtureBareRubric  = "# Rubric\n\nBe thorough.\n"
	bouncerFixtureSpecsRubric = "# Rubric\n\nCite {{.specs_dir}}.\n\nBe thorough and cite evidence.\n"
)

// bouncerFixture pairs a BouncerConfig over a fresh run dir and a stencils directory.
// Build constructs the *Bouncer from that config on request.
type bouncerFixture struct {
	t           *testing.T
	Config      BouncerConfig
	StencilsDir string
}

// bouncerFixtureSpec holds the choices a bouncerFixture is built from.
type bouncerFixtureSpec struct {
	rubricName string
	rubricBody string
	overrides  map[string]string
	absent     []string
	specsDir   string
	shuttle    Shuttle
	clock      func() time.Time
	nestedRun  bool
	bare       bool
	escalation bool
}

// bouncerFixtureOpt changes a bouncerFixtureSpec.
type bouncerFixtureOpt func(*bouncerFixtureSpec)

// withRubricName names the rubric stencil and keeps the default body.
func withRubricName(name string) bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.rubricName = name }
}

// withSpecsMarker seeds the rubric with a literal {{.specs_dir}} marker and sets cfg.SpecsDir.
func withSpecsMarker(specsDir string) bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) {
		s.rubricBody = bouncerFixtureSpecsRubric
		s.specsDir = specsDir
	}
}

// withStencilOverrides writes each named stencil body on top of the seeded stencils, the rubric included.
func withStencilOverrides(files map[string]string) bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.overrides = files }
}

// withoutStencils removes the named stencils after seeding.
func withoutStencils(names ...string) bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.absent = names }
}

// withShuttle sets cfg.Shuttle.
func withShuttle(shuttle Shuttle) bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.shuttle = shuttle }
}

// withClock sets cfg.Now.
func withClock(now func() time.Time) bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.clock = now }
}

// withNestedRunDir puts RunDir in a subdirectory of the temp dir and the artifact beside it,
// so an archived sibling of RunDir lands inside the temp tree.
func withNestedRunDir() bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.nestedRun = true }
}

// withEscalationInputs sets the slug, worktree root and decision record path,
// so that an escalation renders its brief and notice.
func withEscalationInputs() bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.escalation = true }
}

// withBareConfig leaves Models and Now unset and writes the bare rubric body.
// It defaults the shuttle to an empty shedfake.Shuttle.
func withBareConfig() bouncerFixtureOpt {
	return func(s *bouncerFixtureSpec) { s.bare = true }
}

// newBouncerFixture returns a fixture over a fresh run dir and seeded stencils, as changed by opts.
// By default the config holds seed and judge models, a fixed clock and no shuttle,
// and it names round reports round-<n>-report.md.
func newBouncerFixture(t *testing.T, opts ...bouncerFixtureOpt) *bouncerFixture {
	t.Helper()

	spec := bouncerFixtureSpec{rubricName: bouncerFixtureRubricName}
	for _, opt := range opts {
		opt(&spec)
	}

	if spec.rubricBody == "" {
		spec.rubricBody = bouncerFixtureRubricBody
		if spec.bare {
			spec.rubricBody = bouncerFixtureBareRubric
		}
	}
	stencilsDir := stencilkit.Seed(t)
	stencilkit.SeedEngineBlockCopies(t, stencilsDir, "s", "j")
	files := map[string]string{spec.rubricName: spec.rubricBody}
	for name, body := range spec.overrides {
		files[name] = body
	}
	writeBouncerStencils(t, stencilsDir, files)
	stencilkit.Remove(t, stencilsDir, spec.absent...)

	runDir := t.TempDir()
	artifactDir := runDir
	if spec.nestedRun {
		runDir = filepath.Join(artifactDir, "run")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatalf("MkdirAll(runDir) = %v; want nil", err)
		}
	}

	cfg := BouncerConfig{
		Name:          "gate",
		RunDir:        runDir,
		ArtifactPaths: []string{filepath.Join(artifactDir, "artifact.md")},
		ReportName:    func(round int) string { return fmt.Sprintf("round-%d-report.md", round) },
		StencilsDir:   stencilsDir,
		RubricStencil: spec.rubricName,
		SpecsDir:      spec.specsDir,
		Shuttle:       spec.shuttle,

		CirclingCheckpoint: 1,
	}
	if spec.escalation {
		cfg.Slug = "my-task"
		cfg.WorktreeRoot = filepath.Join(artifactDir, "worktree")
		cfg.DecisionRecordPath = filepath.Join(artifactDir, "decision-record.md")
	}
	switch {
	case spec.clock != nil:
		cfg.Now = spec.clock
	case !spec.bare:
		cfg.Now = fixedClock(bouncerJudgeTestClock)
	}
	if spec.bare {
		if cfg.Shuttle == nil {
			cfg.Shuttle = &shedfake.Shuttle{}
		}
	} else {
		cfg.Models = BouncerModels{
			Seed:  shuttleengine.ModelChoice{Engine: "s", Model: "claude-seed", Effort: "low", Version: "v1"},
			Judge: shuttleengine.ModelChoice{Engine: "j", Model: "claude-judge", Effort: "high", Version: "v2"},
		}
	}
	return &bouncerFixture{t: t, Config: cfg, StencilsDir: cfg.StencilsDir}
}

// Build constructs the *Bouncer over the fixture's config.
func (fx *bouncerFixture) Build() (*Bouncer, BouncerConfig) {
	fx.t.Helper()

	b, err := NewBouncer(fx.Config)
	if err != nil {
		fx.t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	return b, fx.Config
}

// writeBouncerStencils writes each named stencil body on top of the seeded stencils in dir.
// A body with its own leading comment still ends with one banner.
func writeBouncerStencils(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	for name, body := range files {
		absPath := filepath.Join(dir, filepath.FromSlash(stencilstore.RelPath(name)))
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(absPath), err)
		}
		content := stencilstore.ApplyStamp([]byte(body), bouncerFixtureStampHash)
		if err := os.WriteFile(absPath, content, 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", absPath, err)
		}
	}
}

// carryOverRecorder is a fake of the CarryOver seam.
// It records each entry it is called with and appends "carry-over" to log when one is set.
// It calls onCall first and fails with err when set.
type carryOverRecorder struct {
	log     *seamLog
	entries []discussionparser.CarryOver
	err     error
	onCall  func()
}

// install sets the carry-over fields on cfg, anchoring entry paths at the parent of RunDir.
func (r *carryOverRecorder) install(cfg *BouncerConfig) {
	cfg.Segment = "Plan-Review"
	cfg.AnchorPath = filepath.Dir(cfg.RunDir)
	cfg.CarryOver = func(entry discussionparser.CarryOver) error {
		if r.onCall != nil {
			r.onCall()
		}
		if r.log != nil {
			r.log.calls = append(r.log.calls, "carry-over")
		}
		r.entries = append(r.entries, entry)
		return r.err
	}
}

// decisionBouncer builds a Bouncer over a two-round run directory with EscalateDecisions set.
// Round 1 is CONTINUE over an empty ledger; round 2 is laid out from review, verdict and ledger.
// An empty verdict or ledger leaves round 2 unjudged.
// The config holds a slug, worktree root and decision record path;
// the decision record itself is not written.
func decisionBouncer(t *testing.T, verdict, review, ledger string, tweak func(*BouncerConfig)) (*Bouncer, *BouncerConfig, *shedfake.Shuttle) {
	t.Helper()
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle), withEscalationInputs()).Config
	cfg.CirclingCheckpoint = 2
	cfg.EscalateDecisions = true
	if tweak != nil {
		tweak(&cfg)
	}
	round2 := bouncerJudgeFixture{round: 2, report: review, ledger: ledger}
	if verdict != "" {
		round2.verdict = bouncerVerdictContent(verdict)
	}
	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{
		{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: bouncerLedgerContent(1)},
		round2,
	})
	// RecordCirclingDecision resolves the latest round from the review file, so the test writes one for each round.
	for n := 1; n <= 2; n++ {
		if err := os.WriteFile(roundReviewPath(cfg.RunDir, n), []byte("review\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(review round %d) = %v; want nil", n, err)
		}
	}
	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	return b, &cfg, cfg.Shuttle.(*shedfake.Shuttle)
}

// judgedDecisionBouncer builds a Bouncer whose round 2 is left unjudged, so the Bouncer's own judge spawns it.
// The nth spawn answers with answers[n].
// A CONVERGED verdict has to come from such a spawn: one already on disk at the first Call reads as an earlier settle.
func judgedDecisionBouncer(t *testing.T, review string, tweak func(*BouncerConfig), answers ...judgeAnswer) (*Bouncer, *BouncerConfig, *shedfake.Shuttle) {
	t.Helper()
	shuttle := sequencedJudge(2, answers...)
	b, cfg, _ := decisionBouncer(t, "", review, "", func(c *BouncerConfig) {
		c.Shuttle = shuttle
		if tweak != nil {
			tweak(c)
		}
	})
	return b, cfg, shuttle
}

// decisionBouncerFor builds a Bouncer whose round 2 is judged verdict over ledger.
// When verdict is CONVERGED, round 2 stays unjudged until the Bouncer's own judge spawns it.
func decisionBouncerFor(t *testing.T, verdict, review, ledger string, tweak func(*BouncerConfig)) (*Bouncer, *BouncerConfig, *shedfake.Shuttle) {
	t.Helper()
	if verdict == "CONVERGED" {
		return judgedDecisionBouncer(t, review, tweak, judgeAnswer{bouncerVerdictContent(verdict), ledger})
	}
	return decisionBouncer(t, verdict, review, ledger, tweak)
}

// escalationBouncer builds a Bouncer over a run directory with rounds 1 and 2 judged: round 1 CONTINUE, round 2 verdict.
// A gating key is open in both rounds, so a CIRCLING at round 2 is earned.
// The config holds a slug, worktree root and decision record path.
// It overwrites round 2's report at cfg.ReportName(2) with `not a review`.
// That puts its rounds in the soft-cap rule's window wherever the budget is spent,
// and an unparseable report keeps their cause budget.
func escalationBouncer(t *testing.T, verdict string, tweak func(*BouncerConfig), opts ...bouncerFixtureOpt) (*Bouncer, *BouncerConfig, *shedfake.Shuttle) {
	t.Helper()
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	opts = append([]bouncerFixtureOpt{withNestedRunDir(), withShuttle(shuttle), withEscalationInputs()}, opts...)
	cfg := newBouncerFixture(t, opts...).Config
	cfg.CirclingCheckpoint = 2
	if tweak != nil {
		tweak(&cfg)
	}
	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{
		{round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONTINUE"), ledger: bouncerLedgerContent(1)},
		{round: 2, report: bouncerReport(2), verdict: bouncerVerdictContent(verdict), ledger: bouncerLedgerContent(2)},
	})
	gating := evidenceEntry{"alpha", "open", "design", "MEDIUM"}
	writeEvidenceLedger(t, cfg.RunDir, 1, gating)
	writeEvidenceLedger(t, cfg.RunDir, 2, gating)
	if err := os.WriteFile(filepath.Join(cfg.RunDir, cfg.ReportName(2)), []byte("not a review\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(report round 2) = %v; want nil", err)
	}
	// RecordCirclingDecision resolves the latest round from the review file, so the test writes one for each round.
	for n := 1; n <= 2; n++ {
		if err := os.WriteFile(roundReviewPath(cfg.RunDir, n), []byte("review\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(review round %d) = %v; want nil", n, err)
		}
	}
	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	return b, &cfg, shuttle
}

// circlingSeams counts the Approve and Commit calls a test's Bouncer makes.
type circlingSeams struct {
	order     []string
	commitErr error
}

// install sets Approve and Commit on cfg.
// Each appends its name to order, and Commit fails with commitErr when set.
func (s *circlingSeams) install(cfg *BouncerConfig) {
	cfg.Approve = func() error { s.order = append(s.order, "approve"); return nil }
	cfg.Commit = func() error { s.order = append(s.order, "commit"); return s.commitErr }
}

// layoutCirclingBouncer builds a Bouncer over a run directory whose rounds 1..round are judged.
// The last round is CIRCLING and the earlier ones are CONTINUE.
// writeLedgers then replaces the placeholder ledgers with the test's own.
// The shuttle is a fake that fails the test if a Run is attempted.
func layoutCirclingBouncer(t *testing.T, checkpoint, round int, tweak func(*BouncerConfig), writeLedgers func(dir string)) (*Bouncer, *BouncerConfig, *shedfake.Shuttle) {
	t.Helper()
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle)).Config
	cfg.CirclingCheckpoint = checkpoint
	if tweak != nil {
		tweak(&cfg)
	}
	var fixtures []bouncerJudgeFixture
	for n := 1; n <= round; n++ {
		verdict := "CONTINUE"
		if n == round {
			verdict = "CIRCLING"
		}
		fixtures = append(fixtures, bouncerJudgeFixture{
			round: n, report: bouncerReport(n), verdict: bouncerVerdictContent(verdict), ledger: bouncerLedgerContent(n),
		})
	}
	layoutBouncerRun(t, cfg, fixtures)
	writeLedgers(cfg.RunDir)
	// RecordCirclingDecision resolves the latest round from the review file, not the fixture's report name.
	for n := 1; n <= round; n++ {
		if err := os.WriteFile(roundReviewPath(cfg.RunDir, n), []byte("review\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(review round %d) = %v; want nil", n, err)
		}
	}
	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	return b, &cfg, shuttle
}

// reentry is a Bouncer over a nested run directory.
// The test steers its Subject, clock, Commit and Bounces seams through its fields.
// Its review reports are named round-<n>-review.md, so the settle record's liveness reads them.
type reentry struct {
	t       *testing.T
	b       *Bouncer
	cfg     BouncerConfig
	shuttle *shedfake.Shuttle

	subject    Subject
	subjectOK  bool
	subjectErr error
	now        time.Time
	commitErr  error
	skip       bool
	log        seamLog
	recorder   carryOverRecorder

	// noSpawn fails the test when the Bounces seam is read, which only a path that judges reads.
	noSpawn      bool
	spawnsBefore int
}

// reentryOption changes a reentry or its config before the Bouncer is built.
type reentryOption func(h *reentry, cfg *BouncerConfig)

// newReentry returns a reentry over shuttle, as changed by opts.
// By default Subject answers a document, Approve and Commit succeed and Bounces reports no budget.
func newReentry(t *testing.T, shuttle *shedfake.Shuttle, opts ...reentryOption) *reentry {
	t.Helper()
	h := &reentry{
		t:         t,
		shuttle:   shuttle,
		subject:   Subject{Kind: SubjectDocument, Hash: "hash-1", Base: "base-1"},
		subjectOK: true,
		now:       bouncerJudgeTestClock,
	}
	cfg := newBouncerFixture(t, withNestedRunDir(), withShuttle(shuttle), withClock(func() time.Time { return h.now })).Config
	cfg.ReportName = func(round int) string { return fmt.Sprintf("round-%d-review.md", round) }
	cfg.Subject = func() (Subject, bool, error) { return h.subject, h.subjectOK, h.subjectErr }
	cfg.Approve = h.log.approve(nil)
	cfg.Commit = func() error {
		h.log.calls = append(h.log.calls, "commit")
		return h.commitErr
	}
	cfg.Bounces = func() (int, int, bool, error) {
		if h.noSpawn {
			t.Error("the Bounces seam was read on a path that must not judge")
		}
		return 0, 0, false, nil
	}
	for _, opt := range opts {
		opt(h, &cfg)
	}
	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	h.b, h.cfg = b, cfg
	return h
}

// call returns the result of one Call on the Bouncer under a background context.
func (h *reentry) call() (shedengine.Outcome, shedengine.OutputPointer, error) {
	return h.b.Call(context.Background())
}

// settleRoundOne lays out round 1's review and runs one Call.
// The Call judges and settles it, with Commit answering commitErr.
func (h *reentry) settleRoundOne(commitErr error) error {
	h.t.Helper()
	layoutBouncerRun(h.t, h.cfg, []bouncerJudgeFixture{{round: 1, report: bouncerReport(1)}})
	h.commitErr = commitErr
	_, _, err := h.call()
	return err
}

// resume advances the clock, lets Commit succeed and forbids a spawn or a judged round from now on.
func (h *reentry) resume() {
	h.now = h.now.Add(time.Hour)
	h.commitErr = nil
	h.noSpawn = true
	h.spawnsBefore = len(h.shuttle.Specs)
}

// requireNoSpawn fails the test when the shuttle ran since the last resume.
func (h *reentry) requireNoSpawn() {
	h.t.Helper()
	if got := len(h.shuttle.Specs); got != h.spawnsBefore {
		h.t.Errorf("shuttle runs = %d; want %d, no spawn since the resume", got, h.spawnsBefore)
	}
}

// settleRecord returns the run directory's settle record, and fails the test when there is none.
func (h *reentry) settleRecord() settleRecord {
	h.t.Helper()
	record, found, err := readSettleRecord(h.cfg.RunDir)
	if err != nil || !found {
		h.t.Fatalf("readSettleRecord() = %+v, %v, %v; want a record", record, found, err)
	}
	return record
}

// requireNoRecords fails the test when the run directory holds a settle record or a generation record.
func (h *reentry) requireNoRecords() {
	h.t.Helper()
	for _, name := range []string{settleRecordFile, generationRecordFile} {
		if _, err := os.Stat(filepath.Join(h.cfg.RunDir, name)); !errors.Is(err, os.ErrNotExist) {
			h.t.Errorf("%s exists in the run directory (stat error %v); want none", name, err)
		}
	}
}

// layoutSettledRound1 lays out a settled round 1 in the run directory.
// It writes the converged verdict and ledger, a generation record, and a settle record over subject.
// The records are settled at the harness's clock.
func (h *reentry) layoutSettledRound1(subject Subject, patch []byte) {
	h.t.Helper()
	layoutBouncerRun(h.t, h.cfg, []bouncerJudgeFixture{{
		round: 1, report: bouncerReport(1), verdict: bouncerVerdictContent("CONVERGED"), ledger: bouncerLedgerContent(1),
	}})
	settledAt := h.now.UTC().Format(time.RFC3339)
	if err := writeGenerationRecord(h.cfg.RunDir, generationRecord{Number: 1, JudgeSubject: subject, JudgeBase: subject.Base, JudgeAt: settledAt}); err != nil {
		h.t.Fatalf("writeGenerationRecord() = %v; want nil", err)
	}
	record := settleRecord{Subject: subject, Base: subject.Base, Generation: 1, Round: 1, SettledAt: settledAt, Settled: true}
	if err := writeSettleRecord(h.cfg.RunDir, record, patch); err != nil {
		h.t.Fatalf("writeSettleRecord() = %v; want nil", err)
	}
}

// generation returns the run directory's generation record, and fails the test when there is none.
func (h *reentry) generation() generationRecord {
	h.t.Helper()
	generation, found, err := readGenerationRecord(h.cfg.RunDir)
	if err != nil || !found {
		h.t.Fatalf("readGenerationRecord() = %+v, %v, %v; want a record", generation, found, err)
	}
	return generation
}

// seedPrompts returns the prompt of every seed spawn the shuttle ran, in order.
func (h *reentry) seedPrompts() []string {
	var prompts []string
	for _, spec := range h.shuttle.Specs {
		if spec.Role == bouncerSeedRole {
			prompts = append(prompts, spec.Prompt)
		}
	}
	return prompts
}

// requireSeedPromptHolds fails the test unless the only seed prompt holds each of wants.
func (h *reentry) requireSeedPromptHolds(wants ...string) {
	h.t.Helper()
	prompts := h.seedPrompts()
	if len(prompts) != 1 {
		h.t.Fatalf("seed spawns = %d; want 1", len(prompts))
	}
	for _, want := range wants {
		if !strings.Contains(prompts[0], want) {
			h.t.Errorf("seed prompt = %q; want it to contain %q", prompts[0], want)
		}
	}
}

// amendmentRow is one TestBouncer_Amendment scenario.
type amendmentRow struct {
	name string
	run  func(t *testing.T)
}

// newAmendment builds a reentry whose rubric renders the amendment note and whose judge writes *verdict.
// The judge writes the ledger from ledger, or bouncerLedgerContent when ledger is nil.
func newAmendment(t *testing.T, verdict *string, ledger func(round int) string, opts ...reentryOption) *reentry {
	t.Helper()
	if ledger == nil {
		ledger = bouncerLedgerContent
	}
	rubric := func(h *reentry, cfg *BouncerConfig) {
		writeBouncerStencils(h.t, cfg.StencilsDir, map[string]string{cfg.RubricStencil: amendmentRubricBody})
	}
	return newReentry(t, verdictShuttle(verdict, ledger), append([]reentryOption{rubric}, opts...)...)
}

// stalemateHarness is a Bouncer over a run directory of rounds a fake judge settles one at a time.
// tree is the id the Bouncer's fake target snapshot answers.
type stalemateHarness struct {
	b       *Bouncer
	cfg     BouncerConfig
	shuttle *shedfake.Shuttle
	tree    string
}

// layOutStalemateRound writes round n's review, fixer-report and snapshot record under cfg.RunDir.
// A round before the judged one also gets its ledger.
func layOutStalemateRound(t *testing.T, cfg BouncerConfig, n int, round stalemateRound, judged bool) {
	t.Helper()
	review := decisionReviewContent(reviewFixtureFinding{"F1", "MEDIUM", "design"})
	for _, path := range []string{filepath.Join(cfg.RunDir, cfg.ReportName(n)), roundReviewPath(cfg.RunDir, n)} {
		if err := os.WriteFile(path, []byte(review), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
		}
	}
	report := round.report
	if report == "" {
		report = stalemateFixerReport
	}
	if err := os.WriteFile(roundFixerReportPath(cfg.RunDir, n), []byte(report), 0o644); err != nil {
		t.Fatalf("WriteFile(fixer-report round %d) = %v; want nil", n, err)
	}
	if !judged {
		if err := os.WriteFile(ledgerPath(cfg.RunDir, n), []byte(bouncerLedgerContent(n)), 0o644); err != nil {
			t.Fatalf("WriteFile(ledger round %d) = %v; want nil", n, err)
		}
	}
	if round.noRecord {
		return
	}
	routed := false
	err := updateRoundSnapshot(cfg.RunDir, n, func(rec *roundSnapshot, _ bool) {
		*rec = roundSnapshot{FixScope: string(burlerengine.FixScopeSource), TargetID: round.target, PostFixTargetID: round.post, DecisionsRouted: &routed}
	})
	if err != nil {
		t.Fatalf("updateRoundSnapshot(round %d) = %v; want nil", n, err)
	}
}

// newStalemateHarness lays out the earlier rounds and the judged one that follows them, and builds the Bouncer.
// The judged round's record holds lastTarget and no post-fix id; the fake judge writes verdict and ledger(round).
func newStalemateHarness(t *testing.T, stalemateRounds int, earlier []stalemateRound, lastTarget, tree, verdict string, ledger func(round int) string, tweak func(*BouncerConfig)) *stalemateHarness {
	t.Helper()
	h := &stalemateHarness{tree: tree, shuttle: &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}}
	h.shuttle.DuringRun = func() {
		outputs := h.shuttle.GotSpec.OutputFiles
		if len(outputs) != 3 {
			return
		}
		round, _ := strconv.Atoi(h.shuttle.GotSpec.Round)
		_ = os.WriteFile(outputs[0], []byte(bouncerVerdictContent(verdict)), 0o644)
		_ = os.WriteFile(outputs[1], []byte(ledger(round)), 0o644)
		_ = os.WriteFile(outputs[2], []byte(fmt.Sprintf("---\nround: %d\nexclude_lenses: []\nfocus: []\n---\n", round+1)), 0o644)
	}
	h.cfg = newBouncerFixture(t, withNestedRunDir(), withShuttle(h.shuttle), withEscalationInputs()).Config
	h.cfg.CirclingCheckpoint = 2
	h.cfg.StalemateRounds = stalemateRounds
	h.cfg.Snapshot = &TargetSnapshot{Scope: burlerengine.FixScopeSource, SourceTreeID: func() (string, error) { return h.tree, nil }}
	if tweak != nil {
		tweak(&h.cfg)
	}
	rounds := append(slices.Clone(earlier), stalemateRound{target: lastTarget})
	for i, round := range rounds {
		layOutStalemateRound(t, h.cfg, i+1, round, i == len(rounds)-1)
	}
	b, err := NewBouncer(h.cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	h.b = b
	return h
}

// escalationOf returns round's escalation cause and notice, and whether the round holds a record.
func (h *stalemateHarness) escalationOf(t *testing.T, round int) (EscalationCause, string, bool) {
	t.Helper()
	cause, notice, exists, err := readEscalation(h.cfg.RunDir, round)
	if err != nil {
		t.Fatalf("readEscalation(round %d) = %v; want nil", round, err)
	}
	return cause, notice, exists
}

// bouncerJudgeFixture is one round's worth of on-disk state a judge-call test lays out before calling b.Call.
type bouncerJudgeFixture struct {
	round   int
	report  string // report content for this round; empty means "do not write"
	verdict string // verdict file content for this round; empty means "do not write"
	ledger  string // ledger file content for this round; empty means "do not write"
	focus   string // focus file content for this round; empty means "do not write"
}

// layoutBouncerRun writes each fixture's report, verdict, ledger and pre-judge focus file into cfg.RunDir.
// A field left empty is not written.
func layoutBouncerRun(t *testing.T, cfg BouncerConfig, fixtures []bouncerJudgeFixture) {
	t.Helper()
	for _, f := range fixtures {
		if f.report != "" {
			path := filepath.Join(cfg.RunDir, cfg.ReportName(f.round))
			if err := os.WriteFile(path, []byte(f.report), 0o644); err != nil {
				t.Fatalf("WriteFile(report round %d) = %v; want nil", f.round, err)
			}
		}
		if f.verdict != "" {
			if err := os.WriteFile(verdictPath(cfg.RunDir, f.round), []byte(f.verdict), 0o644); err != nil {
				t.Fatalf("WriteFile(verdict round %d) = %v; want nil", f.round, err)
			}
		}
		if f.ledger != "" {
			if err := os.WriteFile(ledgerPath(cfg.RunDir, f.round), []byte(f.ledger), 0o644); err != nil {
				t.Fatalf("WriteFile(ledger round %d) = %v; want nil", f.round, err)
			}
		}
		if f.focus != "" {
			if err := os.WriteFile(FocusPath(cfg.RunDir, f.round), []byte(f.focus), 0o644); err != nil {
				t.Fatalf("WriteFile(focus round %d) = %v; want nil", f.round, err)
			}
		}
	}
}

// layoutApprovedGeneration writes a full, already-settled generation for round into cfg.RunDir.
// It writes the Bouncer's report, CONVERGED verdict and ledger.
// It also writes the round's review and fixer-report pair.
// Together they are the complete on-disk state a clear must move as one unit.
func layoutApprovedGeneration(t *testing.T, cfg BouncerConfig, round int) {
	t.Helper()

	layoutBouncerRun(t, cfg, []bouncerJudgeFixture{{
		round:   round,
		report:  bouncerReport(round),
		verdict: bouncerVerdictContent("CONVERGED"),
		ledger:  bouncerLedgerContent(round),
	}})
	if err := os.WriteFile(roundReviewPath(cfg.RunDir, round), []byte(fmt.Sprintf("review for round %d", round)), 0o644); err != nil {
		t.Fatalf("WriteFile(review round %d) = %v; want nil", round, err)
	}
	if err := os.WriteFile(roundFixerReportPath(cfg.RunDir, round), []byte(fmt.Sprintf("fixer report for round %d", round)), 0o644); err != nil {
		t.Fatalf("WriteFile(fixer report round %d) = %v; want nil", round, err)
	}
}

// judgeFakeShuttle returns a shuttle whose judge run writes the verdict and the ledger,
// and the next round's focus file when writeFocus is set.
// Each run reports OutcomeDone.
func judgeFakeShuttle(round int, verdictBody, ledgerBody string, writeFocus bool) *shedfake.Shuttle {
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	shuttle.DuringRun = func() {
		outputs := shuttle.GotSpec.OutputFiles
		if len(outputs) != 3 {
			return
		}
		_ = os.WriteFile(outputs[0], []byte(verdictBody), 0o644)
		_ = os.WriteFile(outputs[1], []byte(ledgerBody), 0o644)
		if writeFocus {
			_ = os.WriteFile(outputs[2], []byte(fmt.Sprintf("---\nround: %d\nexclude_lenses: []\nfocus: []\n---\n", round+1)), 0o644)
		}
	}
	return shuttle
}

// sequencedJudge returns a shuttle whose nth judge run for round writes the nth answer, the last answer repeating.
// Each run also writes the next round's focus file.
func sequencedJudge(round int, answers ...judgeAnswer) *shedfake.Shuttle {
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	runs := 0
	shuttle.DuringRun = func() {
		answer := answers[min(runs, len(answers)-1)]
		runs++
		outputs := shuttle.GotSpec.OutputFiles
		if len(outputs) != 3 {
			return
		}
		_ = os.WriteFile(outputs[0], []byte(answer.verdict), 0o644)
		_ = os.WriteFile(outputs[1], []byte(answer.ledger), 0o644)
		_ = os.WriteFile(outputs[2], []byte(fmt.Sprintf("---\nround: %d\nexclude_lenses: []\nfocus: []\n---\n", round+1)), 0o644)
	}
	return shuttle
}

// verdictShuttle returns a shuttle whose judge run writes *verdict, the round's ledger and the next focus file.
// Its seed run writes nothing.
func verdictShuttle(verdict *string, ledger func(round int) string) *shedfake.Shuttle {
	shuttle := &shedfake.Shuttle{Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}
	shuttle.DuringRun = func() {
		outputs := shuttle.GotSpec.OutputFiles
		if len(outputs) != 3 {
			return
		}
		round, _ := OutputRound(outputs[0])
		_ = os.WriteFile(outputs[0], []byte(bouncerVerdictContent(*verdict)), 0o644)
		_ = os.WriteFile(outputs[1], []byte(ledger(round)), 0o644)
		_ = os.WriteFile(outputs[2], []byte(fmt.Sprintf("---\nround: %d\nexclude_lenses: []\nfocus: []\n---\n", round+1)), 0o644)
	}
	return shuttle
}

// convergingShuttle returns a shuttle whose judge run writes its outputs:
// a CONVERGED verdict, the ledger that ledger renders for the round, and the next round's focus file.
// A nil ledger renders one with no open finding.
func convergingShuttle(ledger func(round int) string) *shedfake.Shuttle {
	if ledger == nil {
		ledger = bouncerLedgerContent
	}
	verdict := "CONVERGED"
	return verdictShuttle(&verdict, ledger)
}

// spentBounces is a Bounces seam reporting a budget of three with all three spent.
func spentBounces() (int, int, bool, error) { return 3, 3, true, nil }

// belowBounces is a Bounces seam reporting a budget of three with one spent.
func belowBounces() (int, int, bool, error) { return 1, 3, true, nil }

// seamLog is the call log that the Approve and Commit closures append a marker to.
// It is one shared log, so that it records the order of the calls.
type seamLog struct{ calls []string }

// approve returns an Approve closure that appends "approve" to the log and returns err.
func (l *seamLog) approve(err error) func() error {
	return func() error {
		l.calls = append(l.calls, "approve")
		return err
	}
}

// commit returns a Commit closure that appends "commit" to the log and returns err.
func (l *seamLog) commit(err error) func() error {
	return func() error {
		l.calls = append(l.calls, "commit")
		return err
	}
}

// assertJudgeDegraded asserts the three properties every judge-call degradation shares:
// an empty pointer, a nil error, and shedengine.Stuck (never shedengine.Done) as the outcome.
func assertJudgeDegraded(t *testing.T, outcome shedengine.Outcome, ptr shedengine.OutputPointer, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("Call() error = %v; want nil", err)
	}
	if outcome == shedengine.Done {
		t.Fatalf("Call() outcome = %q; want anything but %q on a degraded path", outcome, shedengine.Done)
	}
	if outcome != shedengine.Stuck {
		t.Errorf("Call() outcome = %q; want %q", outcome, shedengine.Stuck)
	}
	if ptr.Path != "" || ptr.GateAttempts != nil {
		t.Errorf("Call() pointer = %+v; want empty Path and no GateAttempts", ptr)
	}
	if ptr.Reason == "" {
		t.Errorf("Call() pointer = %+v; want the degrade cause on Reason", ptr)
	}
}

// requireMatches fails the test unless exactly want files match pattern in dir.
func requireMatches(t *testing.T, dir, pattern string, want int) {
	t.Helper()
	if matches, err := filepath.Glob(filepath.Join(dir, pattern)); err != nil || len(matches) != want {
		t.Errorf("Glob(%s) = %v, %v; want %d file(s)", pattern, matches, err, want)
	}
}

// requireSpawns fails the test unless the shuttle ran want times.
func requireSpawns(t *testing.T, shuttle *shedfake.Shuttle, want int) {
	t.Helper()
	if got := len(shuttle.Specs); got != want {
		t.Errorf("shuttle runs = %d; want %d", got, want)
	}
}

// requireFileAbsent fails the test when path exists.
func requireFileAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Errorf("Stat(%s) = nil; want the file absent", path)
	}
}

// requireDecisionEscalation fails the test unless round 2 carries an escalation record of cause decision.
// It returns the brief.
func requireDecisionEscalation(t *testing.T, cfg *BouncerConfig) string {
	t.Helper()
	requireEscalation(t, cfg, EscalationDecision)
	brief, err := os.ReadFile(escalationPath(cfg.RunDir, 2))
	if err != nil {
		t.Fatalf("ReadFile(escalation brief) = %v; want nil", err)
	}
	return string(brief)
}

// requireEscalation fails the test unless round 2 carries an escalation record of the wanted cause.
// It returns the notice.
func requireEscalation(t *testing.T, cfg *BouncerConfig, want EscalationCause) string {
	t.Helper()
	cause, notice, exists, err := readEscalation(cfg.RunDir, 2)
	if err != nil || !exists {
		t.Fatalf("readEscalation(round 2) exists = %v, err = %v; want a record", exists, err)
	}
	if cause != want {
		t.Errorf("escalation cause = %q; want %q", cause, want)
	}
	return notice
}

// requireNoEscalation fails the test when round 2 carries an escalation record.
func requireNoEscalation(t *testing.T, cfg *BouncerConfig) {
	t.Helper()
	if _, err := os.Stat(escalationPath(cfg.RunDir, 2)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(escalation record) = %v; want it absent", err)
	}
}

// requireEscalationState fails the test unless round 2's escalation record carries the wanted marks.
// The marks are unreadable, live_red and at_hard_cap.
func requireEscalationState(t *testing.T, cfg *BouncerConfig, want escalationState) {
	t.Helper()
	header, exists, err := readEscalationHeader(cfg.RunDir, 2)
	if err != nil || !exists {
		t.Fatalf("readEscalationHeader(round 2) exists = %v, err = %v; want a record", exists, err)
	}
	if header.Unreadable == nil || header.LiveRed == nil {
		t.Fatalf("escalation record marks = (unreadable %v, live_red %v); want both keys present", header.Unreadable, header.LiveRed)
	}
	if *header.Unreadable != want.unreadable || *header.LiveRed != want.liveRed || header.AtHardCap != want.atHardCap {
		t.Errorf("escalation record marks = (unreadable %v, live_red %v, at_hard_cap %v); want (%v, %v, %v)",
			*header.Unreadable, *header.LiveRed, header.AtHardCap, want.unreadable, want.liveRed, want.atHardCap)
	}
	facts, found, err := ReadEscalationFacts(cfg.RunDir)
	if err != nil || !found {
		t.Fatalf("ReadEscalationFacts() found = %v, err = %v; want the record's facts", found, err)
	}
	if facts.AtHardCap != want.atHardCap {
		t.Errorf("ReadEscalationFacts() AtHardCap = %v; want %v", facts.AtHardCap, want.atHardCap)
	}
}

// requireReasonContains fails the test unless reason holds each of wants.
func requireReasonContains(t *testing.T, reason string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(reason, want) {
			t.Errorf("Reason = %q; want it to contain %q", reason, want)
		}
	}
}
