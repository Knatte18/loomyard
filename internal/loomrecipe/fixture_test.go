// fixture_test.go holds this package's shared Tier-1 fixtures: the offline temp anchor, testEnv and their fakes.
// It also holds the discussion, plan and batcher config writers, the expected row tables and the budget setters.

package loomrecipe

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/preflightshed"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// setRowProducer replaces the producer of shed's row named name with producer.
func setRowProducer(t *testing.T, shed *shedengine.Shed, name string, producer shedengine.ShedProducer) {
	t.Helper()
	for i := range shed.Producers {
		if shed.Producers[i].Name == name {
			shed.Producers[i].Producer = producer
			return
		}
	}
	t.Fatalf("the built recipe has no row named %q", name)
}

// fakeAlwaysDoneProducer is a minimal shedengine.ShedProducer fake that always reports Done.
type fakeAlwaysDoneProducer struct{}

func (fakeAlwaysDoneProducer) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// haltAtPRReview replaces Describe with a producer that reports Done and PR-Review with one that halts the run.
// A run over the sequence fixture then ends blocked at PR-Review, after the Code-Review perch and before Finalize.
// Describe is replaced because the fixture root, with the run's own untracked files, is not a clean git tree.
func haltAtPRReview(t *testing.T, shed *shedengine.Shed) {
	t.Helper()
	setRowProducer(t, shed, loomshed.NameDescribe, fakeAlwaysDoneProducer{})
	setRowProducer(t, shed, loomshed.NamePRReview, &haltingProducer{})
}

// newLoomBurler returns the shedfake.BurlerHalfRunner for every review segment's Burler rows.
// Each review writes the ReviewPath of its profile,
// and each fix writes its FixerReportPath with short non-empty placeholder content;
// the scripted results report shuttleengine.OutcomeDone.
// The runner's ReviewCalls and FixCalls fields count the rounds.
func newLoomBurler(t *testing.T) *shedfake.BurlerHalfRunner {
	t.Helper()
	burler := &shedfake.BurlerHalfRunner{
		ReviewResults: []burlerengine.ReviewResult{{Outcome: shuttleengine.OutcomeDone, Digest: "review-digest"}},
		FixResults:    []burlerengine.FixResult{{Outcome: shuttleengine.OutcomeDone}},
	}
	burler.DuringReview = func(callIndex int) {
		p := burler.GotReviewProfiles[callIndex]
		if err := writeSpecOutput(p.ReviewPath, "---\nverdict: APPROVED\nfindings: []\n---\nreview\n"); err != nil {
			t.Fatalf("write review: %v", err)
		}
	}
	burler.DuringFix = func(callIndex int) {
		p := burler.GotFixProfiles[callIndex]
		if err := writeSpecOutput(p.FixerReportPath, "fixer report"); err != nil {
			t.Fatalf("write fixer report: %v", err)
		}
	}
	return burler
}

// writeSpecOutput writes content at path, an output file of a fake agent, creating its directory.
func writeSpecOutput(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// parentReviewRoundRel is the anchor-relative path of the fixture's open parent-review request.
const parentReviewRoundRel = "_lym/reviews/parent-review/round-1/request.json"

// openParentReviewRequest is the request an older binary left for an open round: state open and no verdict beside it.
const openParentReviewRequest = `{"slug":"fixture-slug","round":1,"state":"open"}` + "\n"

// validDecisionRecord carries every required section in order, plus the optional one.
const validDecisionRecord = `# Decision record

## Goal

Goal text.

## Scope

Scope text.

## Decisions

### D1 — Fixture decision

Decisions text.

## Constraints

Constraints text.

## Auto-mode assumptions

Assumptions text.

## Open risks

Risks text.

## Acceptance criteria

- D1 holds.

## Notes for the plan writer

Notes text.
`

// writeDiscussionFixture writes decisionRecord and supportLog under dir,
// skipping either write when its content is empty,
// and returns both paths regardless.
func writeDiscussionFixture(t *testing.T, dir, decisionRecord, supportLog string) (decisionRecordPath, supportLogPath string) {
	t.Helper()
	decisionRecordPath = filepath.Join(dir, "decision-record.md")
	supportLogPath = filepath.Join(dir, "support-log.md")
	if decisionRecord != "" {
		if err := os.WriteFile(decisionRecordPath, []byte(decisionRecord), 0o644); err != nil {
			t.Fatalf("write decision record: %v", err)
		}
	}
	if supportLog != "" {
		if err := os.WriteFile(supportLogPath, []byte(supportLog), 0o644); err != nil {
			t.Fatalf("write support log: %v", err)
		}
	}
	return decisionRecordPath, supportLogPath
}

// writePlanFixture writes a syntactically complete, one-card plan.
// The sole card carries a Create group, so the plan passes the on-disk path checks whatever the worktree holds.
func writePlanFixture(planDir string, approved bool) error {
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		return err
	}
	files := plankit.Render(plankit.Plan{
		Approved: approved,
		Language: "none",
		Framing:  "Framing.",
		Cards: []plankit.Card{{
			Number:  1,
			Slug:    "first-card",
			Summary: "placeholder card 1",
			Groups:  []plankit.Group{{Label: "Create", Targets: []string{"internal/firstcard/new.go"}}},
			Intent:  "placeholder card.",
		}},
	})
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(planDir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// seedPlanFixture writes a one-card plan under <anchorPath>/_lym/plan/, approved or not per approved.
func seedPlanFixture(t *testing.T, anchorPath string, approved bool) {
	t.Helper()
	if err := writePlanFixture(filepath.Join(anchorPath, lymdirs.LymDirName, "plan"), approved); err != nil {
		t.Fatalf("write plan fixture: %v", err)
	}
}

// fakeWeaverRun is a shedadapters.WeaverRunner fake returning Weaver's done outcome.
func fakeWeaverRun(weaverengine.RunDeps) (weaverengine.RunResult, error) {
	return weaverengine.RunResult{Outcome: "done"}, nil
}

// newLoomShuttle returns the shedfake.Shuttle serving the spawn roles of every Bouncer row.
// This single fake serves them all, and what it writes depends on the Spec's Role.
// The Plan-Write and Describe rows run on the seat engine, not on this shuttle.
// For the "plan" role it writes the whole plan-directory fixture under planDir, with an unapproved overview.
// Do not write only spec.OutputFiles there:
// the plan-write rotation archives every top-level .md file in the plan directory before the shuttle runs,
// so the Card Index would name a card file that no longer exists, and the plan-write gate would fail.
// Do not approve the overview:
// the production Plan-Write never emits an approved plan, so the review gate would get a plan it cannot produce.
// For the "describe" role it writes a valid change description.
// For a role ending in "bouncer-judge", whatever segment prefix leads it, it writes three files:
// a CONVERGED verdict, the ledger, and the focus, in that order, all named by spec.OutputFiles.
// A "bouncer-seed" spawn has no case of its own.
// Otherwise the discussion behaviour applies:
// when writeOutputs is true, it writes both discussion output files from spec.OutputFiles.
// It creates any missing parent directory.
// Every branch reports shuttleengine.OutcomeDone.
//
// The shuttle's Specs field holds every Spec in order.
// A test reaches the shuttle by type-asserting env.Shuttle to *shedfake.Shuttle;
// buildSequenceFixture is the only code that fills that field, so the assertion is total.
// Its Attach reports not-found, a regression guard:
// every sequence and resume test must still drive the archive-then-spawn path through Run.
func newLoomShuttle(planDir string, writeOutputs bool) *shedfake.Shuttle {
	return &shedfake.Shuttle{
		RunFn: func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
			return runLoomShuttle(planDir, writeOutputs, spec)
		},
	}
}

// newLoomSeats returns a fake seat runner that serves the rows that run a seat table.
// Each run writes the lead's outputs for the table's role prefix.
// It reports a done lead with no GateOutcome, so the table's own gate is evaluated once.
func newLoomSeats(planDir string, writeOutputs bool) *shedfake.SeatRunner {
	return &shedfake.SeatRunner{
		RunFn: func(table seatengine.Table) (seatengine.Result, error) {
			outputs := table.Chair().Outputs
			if err := writeLoomOutputs(planDir, writeOutputs, table.RolePrefix, outputs); err != nil {
				return seatengine.Result{}, fmt.Errorf("loom seats: %w", err)
			}
			return seatengine.Result{
				Chair:        shuttleengine.Result{Outcome: shuttleengine.OutcomeDone},
				ChairOutputs: outputs,
			}, nil
		},
	}
}

// countSeatRole reports how many of seats' Run calls carried a table with the given role prefix.
func countSeatRole(seats *shedfake.SeatRunner, prefix string) int {
	count := 0
	for _, table := range seats.GotTables {
		if table.RolePrefix == prefix {
			count++
		}
	}
	return count
}

// runLoomShuttle answers one shuttle run with the fake outcome for its role.
// A bouncer-judge role gets a CONVERGED verdict, and every other role gets the outputs its fake writer leaves behind.
func runLoomShuttle(planDir string, writeOutputs bool, spec shuttleengine.Spec) (shuttleengine.Result, error) {
	if strings.HasSuffix(spec.Role, "bouncer-judge") {
		return writeBouncerJudge(spec, "CONVERGED")
	}
	if err := writeLoomOutputs(planDir, writeOutputs, spec.Role, spec.OutputFiles); err != nil {
		return shuttleengine.Result{}, fmt.Errorf("loom shuttle: %w", err)
	}
	return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, nil
}

// writeLoomOutputs writes the files a fake writer of the given role leaves behind.
// Role "plan" writes the whole plan directory under planDir.
// Role "parts" writes a parts file of one part.
// Role "parts-plan" writes that part's plan, the plan directory and the join record.
// Role "describe" writes a valid change description to each output.
// Any other role writes the valid discussion content to outputs when writeOutputs is true.
func writeLoomOutputs(planDir string, writeOutputs bool, role string, outputs []string) error {
	switch role {
	case "plan":
		if err := writePlanFixture(planDir, false); err != nil {
			return fmt.Errorf("write plan fixture %s: %w", planDir, err)
		}
		return nil

	case "parts":
		ids := discussionparser.DecisionIDs([]byte(validDecisionRecord))
		parts := "# Parts: Fixture\n\n## Split note\n\nThe fixture task does not split.\n\n## Part: whole\n\n" +
			"- Decisions: " + strings.Join(ids, ", ") + "\n- Takes in: the decision record.\n- Delivers: the fixture change.\n- Area:\n  - `internal/firstcard`\n"
		for _, path := range outputs {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
			}
			if err := os.WriteFile(path, []byte(parts), 0o644); err != nil {
				return fmt.Errorf("write parts file %s: %w", path, err)
			}
		}
		return nil

	case "parts-plan":
		// The chair's outputs are the join record, which sits in the parts directory beside the part's directory.
		for _, path := range outputs {
			if err := writePlanFixture(filepath.Join(filepath.Dir(path), "whole"), false); err != nil {
				return fmt.Errorf("write part plan fixture: %w", err)
			}
			if err := writePlanFixture(planDir, false); err != nil {
				return fmt.Errorf("write plan fixture %s: %w", planDir, err)
			}
			if err := os.WriteFile(path, []byte("# Join\n\nThe fixture's one part joined.\n"), 0o644); err != nil {
				return fmt.Errorf("write join record %s: %w", path, err)
			}
		}
		return nil

	case "describe":
		// A valid change description has a "# title" heading, a body with a Merge danger section, and no trailer line.
		for _, path := range outputs {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
			}
			if err := os.WriteFile(path, []byte("# Fixture change\n\nFixture description body.\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** fixture\n"), 0o644); err != nil {
				return fmt.Errorf("write description %s: %w", path, err)
			}
		}
		return nil
	}

	if !writeOutputs {
		return nil
	}
	contents := []string{validDecisionRecord, "support log"}
	for i, path := range outputs {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
		}
		content := ""
		if i < len(contents) {
			content = contents[i]
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}

// writeBouncerJudge writes the three files spec.OutputFiles names, in the fixed order shedadapters uses:
// the round's verdict path, its ledger path, and the next round's focus path.
// Each file satisfies the package-private parser of its kind: parseVerdict, parseLedger, and parseFocus.
// The round number in every file is spec.Round, the round the Bouncer is judging, never a hardcoded 1.
// The verdict written is verdict.
func writeBouncerJudge(spec shuttleengine.Spec, verdict string) (shuttleengine.Result, error) {
	if len(spec.OutputFiles) != 3 {
		return shuttleengine.Result{}, fmt.Errorf("loom shuttle: bouncer-judge spec.OutputFiles has %d entries; want 3 (verdict, ledger, focus)", len(spec.OutputFiles))
	}
	round, err := strconv.Atoi(spec.Round)
	if err != nil {
		return shuttleengine.Result{}, fmt.Errorf("loom shuttle: bouncer-judge spec.Round %q: %w", spec.Round, err)
	}

	verdictContent := fmt.Sprintf("---\nverdict: %s\nrationale: fixture rationale for round %d\n---\n", verdict, round)
	if err := writeSpecOutput(spec.OutputFiles[0], verdictContent); err != nil {
		return shuttleengine.Result{}, fmt.Errorf("loom shuttle: write bouncer verdict: %w", err)
	}

	ledgerContent := fmt.Sprintf("---\nround: %d\nledger: []\n---\n", round)
	if err := writeSpecOutput(spec.OutputFiles[1], ledgerContent); err != nil {
		return shuttleengine.Result{}, fmt.Errorf("loom shuttle: write bouncer ledger: %w", err)
	}

	// The focus file targets the next round, round+1.
	// It matters only when the verdict scripts a CONTINUE round.
	focusContent := fmt.Sprintf("---\nround: %d\nexclude_lenses: []\nfocus: []\n---\n", round+1)
	if err := writeSpecOutput(spec.OutputFiles[2], focusContent); err != nil {
		return shuttleengine.Result{}, fmt.Errorf("loom shuttle: write bouncer focus: %w", err)
	}

	return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, nil
}

// blockBouncerJudge makes every bouncer-judge round of env's loom shuttle write a CONTINUE verdict.
// The Bouncer then reports Stuck on each judge call.
func blockBouncerJudge(env shedrecipe.Env) {
	shuttle := env.Shuttle.(*shedfake.Shuttle)
	dispatch := shuttle.RunFn
	shuttle.RunFn = func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
		if strings.HasSuffix(spec.Role, "bouncer-judge") {
			return writeBouncerJudge(spec, "CONTINUE")
		}
		return dispatch(spec)
	}
}

// designWrongBouncerJudge makes every bouncer-judge round of env's loom shuttle write a CONTINUE verdict.
// The ledger it writes holds one open design-wrong entry.
// The soft-cap rule then continues a spent budget and escalates at the hard cap.
func designWrongBouncerJudge(env shedrecipe.Env) {
	shuttle := env.Shuttle.(*shedfake.Shuttle)
	dispatch := shuttle.RunFn
	shuttle.RunFn = func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
		if !strings.HasSuffix(spec.Role, "bouncer-judge") {
			return dispatch(spec)
		}
		result, err := writeBouncerJudge(spec, "CONTINUE")
		if err != nil {
			return result, err
		}
		round, err := strconv.Atoi(spec.Round)
		if err != nil {
			return shuttleengine.Result{}, fmt.Errorf("loom shuttle: bouncer-judge spec.Round %q: %w", spec.Round, err)
		}
		ledgerContent := fmt.Sprintf("---\nround: %d\nledger:\n  - key: design-gap\n    status: open\n    rounds: [%d]\n    class: design\n    severity: MEDIUM\n    fix: design-wrong\n---\n", round, round)
		if err := writeSpecOutput(spec.OutputFiles[1], ledgerContent); err != nil {
			return shuttleengine.Result{}, fmt.Errorf("loom shuttle: write bouncer ledger: %w", err)
		}
		return result, nil
	}
}

// countRole reports how many of shuttle's Run calls carried a spec.Role ending in role.
func countRole(shuttle *shedfake.Shuttle, role string) int {
	count := 0
	for _, spec := range shuttle.Specs {
		if strings.HasSuffix(spec.Role, role) {
			count++
		}
	}
	return count
}

// writeBatcherConfig writes content as <anchorPath>/_lym/config/batcher.yaml.
func writeBatcherConfig(t *testing.T, anchorPath, content string) {
	t.Helper()
	configDir := filepath.Join(anchorPath, lymdirs.LymDirName, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "batcher.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write batcher.yaml: %v", err)
	}
}

// buildSequenceFixture builds a temp anchor whose on-disk state makes three real, non-injectable checks pass.
// The checks are Discussion-Write's gate, Plan-Write's gate, and the implementer's batcher load, all on the main line.
// It returns the anchor path with the shedrecipe.Env and shedbuild.ShedPaths pair that points at it.
// The anchor holds both discussion files, a one-card plan with zero findings, seeded unapproved,
// and an open parent-review round under _lym/reviews/parent-review/.
// No batcher.yaml is written, so the batcher profile comes from the embedded template.
// The status file comes from the production seeding, never from hand-written JSON,
// so a regression in seeding shows up here.
//
// The Env's seat runner, shuttle, burler and WeaverRun are fakes; WeaverRun reports Weaver's own done outcome.
// Its WeaverDeps holds placeholder seams.
// Its CommitDiscussion is a no-op, and a test that counts commits wraps it.
// The seat runner rewrites the outputs on every run, so the gates still pass after a row archives the seeded files;
// for the plan it rewrites the whole plan directory, unapproved.
// ApprovePlan writes the real approval record of that plan.
// Record-Seed finds the discussion record and writes nothing.
// LockPath and StatusLockPath get two distinct paths, because a pair that names one file is rejected.
//
// Preflight is not faked here: a caller that runs the shed replaces that row's producer after building it.
// Finalize is a real producer too, and it halts before it merges anything.
// Driving its merge logic for real needs a genuine two-worktree pair, which the untagged tier of this package
// does not build; the integration tier covers the real merge.
func buildSequenceFixture(t *testing.T) (anchorPath string, env shedrecipe.Env, paths shedbuild.ShedPaths) {
	t.Helper()

	dir := t.TempDir()

	discussionDir := filepath.Join(dir, "discussion")
	if err := os.MkdirAll(discussionDir, 0o755); err != nil {
		t.Fatalf("mkdir discussion dir: %v", err)
	}
	decisionRecordPath, supportLogPath := writeDiscussionFixture(t, discussionDir, validDecisionRecord, "support log")

	// An older binary's open parent-review round must not block:
	// a run waiting in it passes Discussion-Write on its next gate evaluation.
	parentReviewRound := filepath.Join(dir, parentReviewRoundRel)
	if err := os.MkdirAll(filepath.Dir(parentReviewRound), 0o755); err != nil {
		t.Fatalf("mkdir parent-review round dir: %v", err)
	}
	if err := os.WriteFile(parentReviewRound, []byte(openParentReviewRequest), 0o644); err != nil {
		t.Fatalf("write parent-review request: %v", err)
	}

	// Seeded unapproved, matching what the real Plan-Write producer must write.
	// The gate treats it as inert:
	// loomshed.NewPlanWrite's rotation archives every top-level .md file in the plan directory before the shuttle runs.
	// The loom shuttle's "plan"-role branch then rewrites the whole directory rather than only its output file.
	// Approving it here would misstate what the fixture models.
	seedPlanFixture(t, dir, false)

	statusPath := filepath.Join(dir, "status.json")
	statusLockPath := filepath.Join(dir, "status.json.lock")
	if err := loomshed.Seed(statusPath, statusLockPath, "fixture-slug", "fixture-parent"); err != nil {
		t.Fatalf("Seed(): %v", err)
	}

	landing := envkit.LandingDeps(t, dir)
	landing.Config.DeployBranches = []string{landing.ParentBranch}
	// Finalize must halt before it merges anything.
	landing.Reconcile = func() (fabriclayout.OriginReport, error) {
		return fabriclayout.OriginReport{
			Entries: []fabriclayout.EntryOutcome{{State: fabriclayout.EntryStopped, WayForward: "resolve the fixture's stop"}},
		}, nil
	}

	cwd := filepath.Join(dir, "cwd")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatalf("mkdir cwd: %v", err)
	}

	planDir := filepath.Join(dir, lymdirs.LymDirName, "plan")
	descriptionPath := filepath.Join(dir, lymdirs.LymDirName, "landing", "summary.md")

	runRoot := filepath.Join(dir, "reviews")
	if err := os.MkdirAll(runRoot, 0o755); err != nil {
		t.Fatalf("mkdir run root: %v", err)
	}
	stencilsDir := filepath.Join(dir, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	specsDir := filepath.Join(dir, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		t.Fatalf("mkdir specs dir: %v", err)
	}

	env = envkit.FullEnv(t)
	env.Cwd = cwd
	env.AnchorPath = dir
	env.ConfigDirs = configengine.Dirs{Anchor: dir}
	env.WorktreeRoot = dir
	env.StatusPath = statusPath
	env.StatusLockPath = statusLockPath
	env.DecisionRecordPath = decisionRecordPath
	env.SupportLogPath = supportLogPath
	env.RecordSeed.RecordPath = decisionRecordPath
	env.RecordSeed.SupportLogPath = supportLogPath
	env.RecordSeed.DiscussionDir = discussionDir
	env.WeaverRun = fakeWeaverRun
	env.RunState.AnchorRoot = dir
	env.Landing = landing
	env.Shuttle = newLoomShuttle(planDir, true)
	env.RunRoot = runRoot
	env.StencilsDir = stencilsDir
	env.SpecsDir = specsDir
	env.Burler = newLoomBurler(t)
	env.Now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	env.Seats = newLoomSeats(planDir, true)
	env.DiscussionTable = func() (seatengine.Table, error) {
		return seatengine.Table{
			RolePrefix: "discussion",
			Segment:    segmentcolor.Discussion,
			Seats: []seatengine.Seat{{
				Stencil: "loom-template-discussion-chair",
				Outputs: []string{decisionRecordPath, supportLogPath},
			}},
		}, nil
	}
	env.DescriptionPath = descriptionPath
	env.DescribeTable = func() (seatengine.Table, error) {
		return seatengine.Table{
			RolePrefix: "describe",
			Segment:    segmentcolor.Describe,
			Seats: []seatengine.Seat{{
				Stencil: "landing-template-describe",
				Outputs: []string{descriptionPath},
			}},
		}, nil
	}
	env.PlanTable = func() (seatengine.Table, error) {
		return seatengine.Table{
			RolePrefix: "plan",
			Segment:    segmentcolor.Plan,
			Seats: []seatengine.Seat{{
				Stencil: "loom-template-plan",
				Outputs: []string{filepath.Join(planDir, "00-overview.md")},
			}},
		}, nil
	}
	// Do not replace this with a fake that only records the call:
	// the seam under test is the write itself, and such a fake would let a broken writer pass.
	env.ApprovePlan = func() error {
		return planparser.RecordApproval(planDir)
	}

	paths = shedbuild.ShedPaths{
		StatusPath:     statusPath,
		LockPath:       filepath.Join(dir, "run.lock"),
		StatusLockPath: statusLockPath,
		MaxBounces:     3,
	}

	return dir, env, paths
}

// testEnv builds the shedrecipe.Env and shedbuild.ShedPaths pair.
// Its path fields are absolute paths under one t.TempDir().
// The bouncer stencils are seeded, and the weaver run, the shuttle, the seats and the burler are fakes,
// so the discussion and plan paths it points at stay absent on disk.
// ApprovePlan is a non-nil no-op, so the pair serves no assertion on the plan's approval record.
func testEnv(t *testing.T) (shedrecipe.Env, shedbuild.ShedPaths) {
	t.Helper()

	env := envkit.FullEnv(t)
	dir := filepath.Dir(env.StatusPath)
	stencilkit.SeedInto(t, env.StencilsDir)
	env.WeaverRun = fakeWeaverRun
	env.Shuttle = newLoomShuttle("", false)
	env.Seats = newLoomSeats("", false)
	env.Burler = newLoomBurler(t)
	env.Now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }

	paths := shedbuild.ShedPaths{
		StatusPath:     env.StatusPath,
		LockPath:       filepath.Join(dir, "run.lock"),
		StatusLockPath: env.StatusLockPath,
		MaxBounces:     3,
	}

	return env, paths
}

// producerDef returns the row of shed named name.
func producerDef(t *testing.T, shed *shedengine.Shed, name string) shedengine.ProducerDef {
	t.Helper()
	for _, def := range shed.Producers {
		if def.Name == name {
			return def
		}
	}
	t.Fatalf("shed has no row %q", name)
	return shedengine.ProducerDef{}
}

// wantProducerRow is one expected row of the producer table: its name, engine and concrete producer type.
// The engine is recorded here because a producer definition cannot derive it.
type wantProducerRow struct {
	name         string
	engine       string
	producerType reflect.Type
}

// rowEngines maps each expected row's name to its backing engine name.
func rowEngines() map[string]string {
	engines := make(map[string]string, len(wantProducerTable))
	for _, row := range wantProducerTable {
		engines[row.name] = row.engine
	}
	return engines
}

var (
	bouncerType      = reflect.TypeOf(&shedadapters.Bouncer{})
	burlerReviewType = reflect.TypeOf(&shedadapters.BurlerReviewProducer{})
	burlerFixType    = reflect.TypeOf(&shedadapters.BurlerFixProducer{})

	driftBaselineType = reflect.TypeOf(&driftengine.DriftBaseline{})
	driftAwaitType    = reflect.TypeOf(&driftengine.DriftAwait{})
	driftExpectType   = reflect.TypeOf(&driftengine.DriftExpect{})
	driftVerifyType   = reflect.TypeOf(&driftengine.DriftVerify{})
)

var wantProducerTable = []wantProducerRow{
	{loomshed.NameMotif, shedrecipe.EngineBlock, blockProducerType()},
	{loomshed.NameDiscussionWrite, "DiscussionWrite", reflect.TypeOf(loomshed.NewDiscussionWrite("", nil, nil))},
	{loomshed.NameDiscussionBouncer, "Bouncer", bouncerType},
	{loomshed.NameDiscussionBurlerReview, "BurlerReview", burlerReviewType},
	{loomshed.NameDiscussionBurlerFix, "BurlerFix", burlerFixType},
	{loomshed.NameGoalApproval, "GoalApproval", reflect.TypeOf(loomshed.NewGoalApproval("", nil, loomshed.GoalApprovalDeps{}))},
	{loomshed.NameArras, shedrecipe.EngineBlock, blockProducerType()},
	{loomshed.NamePreflight, "Preflight", reflect.TypeOf(preflightshed.NewPreflightWithChecks("", "", preflightshed.Checks{}))},
	{loomshed.NameRecordSeed, shedrecipe.LoomSeedEngine, reflect.TypeOf(loomshed.NewRecordSeed("", loomshed.RecordSeedDeps{}))},
	{loomshed.NameAheadCheck, "AheadCheck", reflect.TypeOf(loomshed.NewAheadCheck("", nil, loomshed.AheadCheckDeps{}))},
	{loomshed.NameAheadAwait, "DependencyAwait", dependencyAwaitType},
	{loomshed.NameDriftBaseline, "DriftBaseline", driftBaselineType},
	{loomshed.NamePartsWrite, "PartsWrite", reflect.TypeOf(loomshed.NewPlanWrite("", nil, nil))},
	{loomshed.NamePartsPlanWrite, "PartsPlanWrite", reflect.TypeOf(loomshed.NewPlanWrite("", nil, nil))},
	{loomshed.NamePlanWrite, "PlanWrite", reflect.TypeOf(loomshed.NewPlanWrite("", nil, nil))},
	{loomshed.NamePlanBouncer, "Bouncer", bouncerType},
	{loomshed.NamePlanBurlerReview, "BurlerReview", burlerReviewType},
	{loomshed.NamePlanBurlerFix, "BurlerFix", burlerFixType},
	{loomshed.NameDependencyAwait, "DependencyAwait", dependencyAwaitType},
	{loomshed.NameDriftAwait, "DriftAwait", driftAwaitType},
	{loomshed.NameDriftExpect, "DriftExpect", driftExpectType},
	{loomshed.NameWeave, "Implementer", reflect.TypeOf(loomshed.NewWeaverProducer("", configengine.Dirs{}, nil, weaverengine.RunDeps{}, weaverengine.StateDeps{}))},
	{loomshed.NameDriftVerify, "DriftVerify", driftVerifyType},
	{loomshed.NameCodeBouncer, "Bouncer", bouncerType},
	{loomshed.NameCodeBurlerReview, "BurlerReview", burlerReviewType},
	{loomshed.NameCodeBurlerFix, "BurlerFix", burlerFixType},
	{loomshed.NameDriftRecheck, "DriftVerify", driftVerifyType},
	{loomshed.NameLostChecks, "LostChecks", reflect.TypeOf(loomshed.NewLostChecks("", nil, ""))},
	{loomshed.NameDescribe, "Describe", reflect.TypeOf(loomshed.NewDiscussionWrite("", nil, nil))},
	{loomshed.NamePRReview, "PRReview", reflect.TypeOf(&landingshed.PRReview{})},
	{loomshed.NameFinalize, "Finalize", reflect.TypeOf(&landingshed.Finalize{})},
}

// wantDarnProducerTable is the darn recipe's rows in order.
var wantDarnProducerTable = []wantProducerRow{
	{loomshed.NamePreflight, "Preflight", reflect.TypeOf(preflightshed.NewPreflightWithChecks("", "", preflightshed.Checks{}))},
	{loomshed.NameRecordWrite, "RecordWrite", reflect.TypeOf(loomshed.NewRecordWrite("", loomshed.RecordWriteDeps{}))},
	{loomshed.NameDriftBaseline, "DriftBaseline", driftBaselineType},
	{loomshed.NameDriftAwait, "DriftAwait", driftAwaitType},
	{loomshed.NameDriftExpect, "DriftExpect", driftExpectType},
	{loomshed.NameDarnWrite, "DarnWrite", reflect.TypeOf(loomshed.NewDarnWrite("", nil, loomshed.DarnDeps{}, nil))},
	{loomshed.NameDriftVerify, "DriftVerify", driftVerifyType},
	{loomshed.NameCodeBouncer, "Bouncer", bouncerType},
	{loomshed.NameCodeBurlerReview, "BurlerReview", burlerReviewType},
	{loomshed.NameCodeBurlerFix, "BurlerFix", burlerFixType},
	{loomshed.NameDriftRecheck, "DriftVerify", driftVerifyType},
	{loomshed.NameLostChecks, "LostChecks", reflect.TypeOf(loomshed.NewLostChecks("", nil, ""))},
	{loomshed.NameDescribe, "Describe", reflect.TypeOf(loomshed.NewDiscussionWrite("", nil, nil))},
	{loomshed.NameDossierFile, "DossierFile", reflect.TypeOf(loomshed.NewDossierFile("", loomshed.DossierFileDeps{}))},
	{loomshed.NameNoChangeCheck, "NoChangeCheck", reflect.TypeOf(loomshed.NewNoChangeCheck("", nil))},
	{loomshed.NamePRReview, "PRReview", reflect.TypeOf(&landingshed.PRReview{})},
	{loomshed.NameFinalize, "Finalize", reflect.TypeOf(&landingshed.Finalize{})},
}

// wantPawlRows returns the pawl recipe's rows in order.
func wantPawlRows() []wantPawlRow {
	return []wantPawlRow{
		{loomshed.NamePreflight, reflect.TypeOf(preflightshed.NewPreflightWithChecks("", "", preflightshed.Checks{})), loomshed.NameRecordWrite},
		{loomshed.NameRecordWrite, reflect.TypeOf(loomshed.NewRecordWrite("", loomshed.RecordWriteDeps{})), pawlengine.NameBeamUp},
		{pawlengine.NameBeamUp, reflect.TypeOf(&pawlengine.BeamUp{}), pawlengine.NameBeamAwait},
		{pawlengine.NameBeamAwait, reflect.TypeOf(&pawlengine.BeamAwait{}), loomshed.NameFinalize},
		{loomshed.NameFinalize, reflect.TypeOf(&landingshed.Finalize{}), pawlengine.NameBeamDown},
		{pawlengine.NameBeamDown, reflect.TypeOf(&pawlengine.BeamDown{}), ""},
	}
}

// motifRowNames are the motif recipe's rows, in file order.
var motifRowNames = []string{loomshed.NameDiscussionWrite, loomshed.NameDiscussionBouncer, loomshed.NameDiscussionBurlerReview, loomshed.NameDiscussionBurlerFix, loomshed.NameGoalApproval}

// hardenRing is the hardener recipe's ring rows in the order their on_stuck edges walk them.
var hardenRing = []string{loomshed.NameHardenBouncer, loomshed.NameHardenBurlerReview, loomshed.NameHardenBurlerFix}

// loomReviewSegments lists the tapestry recipe's review segments, the keys of the per-segment budget map.
var loomReviewSegments = []string{"Discussion-Review", "Plan-Review", "Code-Review"}

// setCodeBudget sets the Code-Review segment's budget in env, keeping its config key and file.
func setCodeBudget(env *shedrecipe.Env, budget int) {
	settings := env.Segments[codeReviewSegment]
	settings.MaxBounces = budget
	env.Segments[codeReviewSegment] = settings
}

// setBudgets sets MaxBounces on every env.Segments entry to runWide.
// It then sets each segment named in own to that segment's value.
func setBudgets(env *shedrecipe.Env, runWide int, own map[string]int) {
	for segment, settings := range env.Segments {
		settings.MaxBounces = runWide
		if budget, ok := own[segment]; ok {
			settings.MaxBounces = budget
		}
		env.Segments[segment] = settings
	}
}

// budgetsOf returns the MaxBounces of every env.Segments entry, keyed by segment.
func budgetsOf(env shedrecipe.Env) map[string]int {
	budgets := map[string]int{}
	for segment, settings := range env.Segments {
		budgets[segment] = settings.MaxBounces
	}

	return budgets
}
