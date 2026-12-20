// verbs_test.go covers, through clihelp.Execute, the verb behaviour that the broad flows do not reach:
// the verbs that spawn an agent, the record-batch envelope, plan conflicts and the config-load refusals.
// A real scratch git repo backs WorktreeRoot.
// A real *shuttleengine.Runner wraps local fake shuttleengine.ReedOps and shuttleengine.Engine doubles:
// only a real Runner.Start mints a *shuttleengine.Run's StrandGUID, so these interfaces need more than a fake struct.
// The run verb's Master spawn is a local fake MasterStarter.
// Most tests build a *websterCLI literal directly, bypassing Command()'s PersistentPreRunE.
// They drive one verb's cobra.Command through clihelp.Execute, the package's injection point for these tests.
// The config-load test is the exception: it drives Command()'s real PersistentPreRunE through clihelp.ExecuteIn.
// A test whose verb reaches a working fabricSync builds its fixture with newSkipGitVerbsFixture.
// That fixture's CLI skips the sync's git work through its syncOptions, so no real records sibling worktree is needed.
// The test of the verbs' fabric-sync refusals reaches fabricSync through a failing opener instead.
// The one test proving fabricSync was never reached (ErrRunBusy) keeps the zero syncOptions.
// It asserts the envelope carries no fabric-sync or fabricengine error text:
// that is the failure a reached fabricSync would stamp in this records-less geometry.

package webstercli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/spf13/cobra"
)

// seedHubStencils populates hub's fabriclayout.StencilsDir(hub) with every shipped stencil.
// webster's prompts are read from disk at call time.
// A fixture hub that is never seeded therefore fails every verb that renders one.
// It also gives the fake engine its edit directive copy, since the fixture launches on that engine.
func seedHubStencils(t *testing.T, hub string) {
	t.Helper()
	stencilsDir := fabriclayout.StencilsDir(hub)
	stencilkit.SeedInto(t, stencilsDir)
	stencilkit.SeedEngineBlockCopies(t, stencilsDir, shuttlefake.EngineName)
}

func newScratchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitkit.Git(t, dir, "init")
	gitkit.Git(t, dir, "config", "user.name", "Test User")
	gitkit.Git(t, dir, "config", "user.email", "test@example.com")
	return dir
}

// verbsFakeMasterStarter is a hermetic websterengine.MasterStarter double.
// It records whether it was called and errors loud if it was.
// Only tests proving a refusal path never reaches Master's own spawn use it.
type verbsFakeMasterStarter struct {
	called bool
}

func (s *verbsFakeMasterStarter) StartMaster(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (websterengine.MasterHandle, error) {
	s.called = true
	return nil, fmt.Errorf("verbsFakeMasterStarter: StartMaster must not be reached in this test")
}

var _ websterengine.MasterStarter = (*verbsFakeMasterStarter)(nil)

// verbsFixture is a *websterCLI wired without Command()'s PersistentPreRunE.
// It runs over a real scratch git repo and a real *shuttleengine.Runner built on local fakes.
// Its single-batch plan is seeded under the fixture's own _lym/plan, and the plan's root: is the anchor directory.
type verbsFixture struct {
	CLI      *websterCLI
	Reed     *shuttlefake.Reed
	Engine   *shuttlefake.Engine
	Runner   *shuttleengine.Runner
	Worktree string
}

func newVerbsFixture(t *testing.T) *verbsFixture {
	t.Helper()

	worktree := newScratchRepo(t)
	gitkit.CommitFile(t, worktree, "base.txt", "base", "base commit")

	layout := &lymcwd.Location{HubPath: filepath.Dir(worktree), WorktreeName: filepath.Base(worktree), AnchorRel: "backend"}
	// The plan's root: names the anchor directory.
	// A card path resolved against the anchor instead of the worktree root doubles the prefix and reads as missing.
	// The Edit target exists only under the anchor directory of the worktree root,
	// so a dispatch-time lookup against the anchor reports it missing.
	gitkit.CommitFile(t, worktree, layout.AnchorRel+"/README.md", "# backend\n", "add the anchor's README")
	plan := onlyCreatePlan("", "internal/only/new.go")
	plan.Root = layout.AnchorRel
	plan.Cards[0].Groups = append(plan.Cards[0].Groups, plankit.Group{Label: "Edit", Targets: []string{"README.md"}})
	plan.Cards[0].ImpactSummary = "Edits the README."
	plankit.Write(t, planparser.PlanDir(layout.AnchorPath()), plan)
	seedHubStencils(t, layout.HubPath)
	seedHubGateConfig(t, layout.HubPath)
	// The anchor holds no .git of its own.
	// Every verb that reads git therefore opens the repository at the worktree root.

	reed := &shuttlefake.Reed{}
	engine := &shuttlefake.Engine{}
	engine.PrepareFn = func(string, shuttleengine.Spec, shuttleengine.Config) (shuttleengine.Launch, error) {
		return shuttleengine.Launch{Cmd: "fake-launch-cmd", SessionID: fmt.Sprintf("fake-session-%d", engine.PrepareCalls)}, nil
	}
	shuttleCfg := shuttleengine.Config{RunDir: filepath.Join(t.TempDir(), "runs"), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)}
	runner := shuttleengine.NewRunner(reed, shuttlefake.EngineSet(engine), layout.AnchorPath(), layout.WorktreePath(), shuttleCfg)

	roles := map[websterengine.Role]shuttleengine.ModelChoice{
		websterengine.RoleMaster:   {Model: "master-model"},
		websterengine.RoleRecovery: {Model: "recovery-model"},
	}

	// The default (empty) batcher name resolves to the identity batchifier.
	// PersistentPreRunE would resolve the same batcher from webster.yaml's batch_profile and store it on c.batcher.
	// This fixture bypasses that step along with the rest of PersistentPreRunE.
	activeBatcher := batcher.Identity()

	c := &websterCLI{
		runner:     runner,
		starter:    runner,
		engines:    shuttlefake.EngineSet(engine),
		reed:       reed,
		anchorRel:  layout.AnchorRel,
		shuttleCfg: shuttleCfg,
		geom:       hubGeometryWithIndex(layout),
		refMatcher: fabricengine.NewRefScanner(layout),
		openFabric: func() (*fabricengine.Fabric, error) { return fabricengine.Open(layout) },
		cfg: websterengine.Config{
			SelfFixCap:         2,
			MasterTimeoutMin:   480,
			RecoveryTimeoutMin: 60,
		},
		roles:   roles,
		batcher: activeBatcher,
	}

	return &verbsFixture{CLI: c, Reed: reed, Engine: engine, Runner: runner, Worktree: worktree}
}

// newSkipGitVerbsFixture is newVerbsFixture with the CLI's fabric syncs skipping their git work.
// A verb that reaches a sync therefore needs no real records sibling worktree.
func newSkipGitVerbsFixture(t *testing.T) *verbsFixture {
	t.Helper()
	fx := newVerbsFixture(t)
	fx.CLI.syncOptions = fabricengine.SyncOptions{SkipGit: true}
	return fx
}

// initState writes a minimal state.json for fx's webster dir, fingerprint-matched to fx's own on-disk plan.
// It stands in for the state "lym webster run" creates before Master calls begin-batch, record-batch or recover-batch.
func (fx *verbsFixture) initState(t *testing.T) *websterengine.State {
	t.Helper()
	return seedRunState(t, fx.CLI)
}

// sizeProbeBatcher is a batcher.Batcher double.
// While batching, it asks its size source about one path and records the answer.
// Then it batches like the identity batchifier.
type sizeProbeBatcher struct {
	path  string
	found bool
}

func (b *sizeProbeBatcher) Batch(plan *planparser.Plan, cards []planparser.Card, sizes batcher.SizeSource, before int, base batcher.StartBase) ([]batcher.Batch, error) {
	_, found, err := sizes.Lines(b.path)
	if err != nil {
		return nil, err
	}
	b.found = found
	return batcher.Identity().Batch(plan, cards, sizes, before, base)
}

func (b *sizeProbeBatcher) Name() string { return "size-probe" }

// TestExecutionBatches_SizesReadFromWorktreeRoot proves the size source is rooted at the git worktree root.
// A repository-relative path under the anchor directory is found.
// A source rooted at the pane's cwd would not find it.
func TestExecutionBatches_SizesReadFromWorktreeRoot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newVerbsFixture(t)
	probe := &sizeProbeBatcher{path: "backend/README.md"}
	fx.CLI.batcher = probe
	plan, err := planparser.ParsePlan(fx.CLI.geom.PlanDir)
	if err != nil {
		t.Fatalf("ParsePlan() error = %v", err)
	}

	if _, err := fx.CLI.executionBatches(plan, nil); err != nil {
		t.Fatalf("executionBatches() error = %v", err)
	}

	if !probe.found {
		t.Errorf("size source found %q = false; want true, the fixture commits it under the worktree root", probe.path)
	}
}

// TestRebaselineCmd_SizesReadFromWorktreeRoot proves rebaseline's size source is rooted at the git worktree root.
// It applies when rebaseline re-forms the unbegun tail of a recorded partition.
func TestRebaselineCmd_SizesReadFromWorktreeRoot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newSkipGitVerbsFixture(t)
	plan := onlyCreatePlan("", "internal/only/new.go")
	plan.Root = fx.CLI.anchorRel
	plan.Cards = append(plan.Cards, plankit.Card{Number: 2, Slug: "second", Summary: "edits the README", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"README.md"}}}, Intent: "edit it.", ImpactSummary: "Edits the README."})
	plankit.Write(t, fx.CLI.geom.PlanDir, plan)
	st := fx.initState(t)
	st.Partition = []websterengine.PartitionBatch{{Cards: []string{"01-only"}}}
	st.Batches[1] = &websterengine.BatchState{Slug: "only", Cards: []string{"01-only"}, StartSHA: "abc123", Kind: "fork"}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, st); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	probe := &sizeProbeBatcher{path: "backend/README.md"}
	fx.CLI.batcher = probe

	var out strings.Builder
	if exitCode := clihelp.Execute(fx.CLI.rebaselineCmd(), &out, nil); exitCode != 0 {
		t.Fatalf("rebaseline = %d; want 0, output: %s", exitCode, out.String())
	}

	if !probe.found {
		t.Errorf("size source found %q = false; want true, the fixture commits it under the worktree root", probe.path)
	}
}

// TestBeginBatchCmd_PromptFollowsMasterEngine proves begin-batch words the fork prompt for Master's engine.
// Master's engine is the one its model choice resolves to.
// Recovery stays on the default engine, whose copies carry the Claude wording,
// so a prompt worded for Recovery's engine or the default one fails it.
func TestBeginBatchCmd_PromptFollowsMasterEngine(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newSkipGitVerbsFixture(t)
	fx.CLI.roles[websterengine.RoleMaster] = shuttleengine.ModelChoice{Engine: "codex", Model: "master-model"}
	fx.initState(t)

	var out strings.Builder
	if exitCode := clihelp.Execute(fx.CLI.beginBatchCmd(), &out, []string{"1"}); exitCode != 0 {
		t.Fatalf("begin-batch 1 = %d; want 0, output: %s", exitCode, out.String())
	}
	var envelope struct {
		PromptPath string `json:"prompt_path"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &envelope); err != nil {
		t.Fatalf("decode begin-batch envelope %q: %v", out.String(), err)
	}
	prompt, err := os.ReadFile(envelope.PromptPath)
	if err != nil {
		t.Fatalf("read the fork prompt %q: %v", envelope.PromptPath, err)
	}

	if !strings.Contains(string(prompt), "your developer instructions") || strings.Contains(string(prompt), "your system prompt") {
		t.Errorf("fork prompt = %q; want Master's engine wording (your developer instructions) and not the other engine's (your system prompt)", prompt)
	}
}

// TestBeginBatchCmd_PlanConflict proves begin-batch's blocking refusal carries the plan_conflict class and its cause.
// It names the rebaseline way forward, never carries plan_drifted, and leaves a refusal note holding the class.
// The tree_moved cause is an engine decision that this command only copies into the envelope.
// The engine's own test covers it.
func TestBeginBatchCmd_PlanConflict(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// Every row starts with a stale conflict record and a routed file in the scratch directory.
	// A row with a blocked path occupies it with a non-empty directory instead.
	const (
		blockRecord = "record"
		blockRouted = "routed"
	)
	conflictPlan := func(t *testing.T, fx *verbsFixture) {
		gitkit.CommitFile(t, fx.CLI.geom.WorktreeRoot, "internal/only/new.go", "package only\n", "add the Create target")
		plan := onlyCreatePlan("", "internal/only/new.go")
		plan.Cards[0].Uses = []string{"sub.Foo"}
		plankit.Write(t, fx.CLI.geom.PlanDir, plan)
	}
	tests := []struct {
		name string
		args []string
		// shapePlan shapes the fixture's plan before the run state is seeded.
		shapePlan func(t *testing.T, fx *verbsFixture)
		// afterState changes the fixture after the run state is seeded.
		afterState func(t *testing.T, fx *verbsFixture)
		blocked    string
		wantExit   int
		// wantCause is the plan_conflict class the refusal carries, empty for a row that must carry none.
		wantCause string
		wantText  []string
		// wantRecord is the substrings the record holds afterwards; a row with none leaves no record.
		wantRecord []string
	}{
		{
			name:       "a Create target that already exists and a bare-symbol Uses, with no batch begun, is a plan_defect",
			args:       []string{"1"},
			shapePlan:  conflictPlan,
			wantExit:   1,
			wantCause:  "plan_defect",
			wantText:   []string{"create-already-exists", "bare-symbol-target", "lym webster rebaseline --card NN"},
			wantRecord: []string{"# Plan conflict at begin-batch 01", "cause: plan_defect", "- create-already-exists", "- bare-symbol-target"},
		},
		{
			name:      "a record path that cannot be removed or written still refuses with the class",
			args:      []string{"1"},
			shapePlan: conflictPlan,
			blocked:   blockRecord,
			wantExit:  1,
			wantCause: "plan_defect",
			wantText:  []string{"create-already-exists", "lym webster rebaseline --card NN"},
		},
		{
			name:     "an invalid batch number leaves no record",
			args:     []string{"x"},
			wantExit: 1,
			wantText: []string{"is not a valid batch number"},
		},
		{
			name: "a plan that fails to parse leaves no record",
			args: []string{"1"},
			afterState: func(t *testing.T, fx *verbsFixture) {
				if err := os.Remove(filepath.Join(fx.CLI.geom.PlanDir, "00-overview.md")); err != nil {
					t.Fatalf("remove the overview: %v", err)
				}
			},
			wantExit: 1,
		},
		{
			name: "a card edited after the state was seeded leaves no record",
			args: []string{"1"},
			afterState: func(t *testing.T, fx *verbsFixture) {
				plankit.Write(t, fx.CLI.geom.PlanDir, onlyCreatePlan("", "internal/edited/new.go"))
			},
			wantExit: 1,
			wantText: []string{"fingerprint"},
		},
		{
			name: "a worktree quarry cannot open leaves no record",
			args: []string{"1"},
			afterState: func(t *testing.T, fx *verbsFixture) {
				fx.CLI.geom.WorktreeRoot = filepath.Join(t.TempDir(), "missing")
			},
			wantExit: 1,
		},
		{
			name:     "a begun batch removes the stale record and the routed file",
			args:     []string{"1"},
			wantExit: 0,
		},
		{
			name:     "a routed file that cannot be removed does not fail a begun batch",
			args:     []string{"1"},
			blocked:  blockRouted,
			wantExit: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newSkipGitVerbsFixture(t)
			fx.CLI.frictionDir = t.TempDir()
			if tt.shapePlan != nil {
				tt.shapePlan(t, fx)
			}
			fx.initState(t)
			scratch := fx.CLI.geom.ConflictDir()
			if err := os.MkdirAll(scratch, 0o755); err != nil {
				t.Fatalf("mkdir conflict dir: %v", err)
			}
			stale := &websterengine.PlanConflictError{Batch: 9, Cause: websterengine.ConflictCauseTreeMoved, Findings: []string{"stale-finding"}}
			recordPath, routedPath := websterengine.ConflictRecordPath(scratch), websterengine.RoutedConflictPath(scratch)
			if tt.blocked == blockRecord {
				if err := os.MkdirAll(filepath.Join(recordPath, "occupant"), 0o755); err != nil {
					t.Fatalf("occupy the record path: %v", err)
				}
			} else if err := websterengine.WriteConflictRecord(scratch, stale); err != nil {
				t.Fatalf("seed the stale record: %v", err)
			}
			if tt.blocked == blockRouted {
				if err := os.MkdirAll(filepath.Join(routedPath, "occupant"), 0o755); err != nil {
					t.Fatalf("occupy the routed path: %v", err)
				}
			} else if err := os.WriteFile(routedPath, []byte("- stale-finding\n"), 0o644); err != nil {
				t.Fatalf("seed the routed file: %v", err)
			}
			if tt.afterState != nil {
				tt.afterState(t, fx)
			}

			var out strings.Builder
			exitCode := clihelp.Execute(fx.CLI.noteRefusals(fx.CLI.beginBatchCmd()), &out, tt.args)

			got := out.String()
			if exitCode != tt.wantExit {
				t.Fatalf("begin-batch %v = %d; want %d, output: %s", tt.args, exitCode, tt.wantExit, got)
			}
			for _, want := range tt.wantText {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q; got %q", want, got)
				}
			}
			if tt.wantCause != "" && !strings.Contains(got, `"plan_conflict":"`+tt.wantCause+`"`) {
				t.Errorf("output = %q; want plan_conflict class %q", got, tt.wantCause)
			}
			if tt.wantCause == "" && strings.Contains(got, "plan_conflict") {
				t.Errorf("output = %q; want no plan_conflict class", got)
			}
			if strings.Contains(got, "plan_drifted") {
				t.Errorf("output = %q; want no plan_drifted", got)
			}
			if tt.wantCause != "" {
				note, ok := refusalNotes(t, fx.CLI.frictionDir)["webster-refusal-begin-batch.md"]
				if !ok || !strings.Contains(note, "plan_conflict: "+tt.wantCause) {
					t.Errorf("refusal note = %q, %v; want webster-refusal-begin-batch.md holding plan_conflict: %s", note, ok, tt.wantCause)
				}
			}

			switch {
			case tt.blocked == blockRecord:
				if info, err := os.Stat(recordPath); err != nil || !info.IsDir() {
					t.Errorf("stat record path = %v, %v; want the occupying directory in place", info, err)
				}
			case tt.wantRecord != nil:
				record, err := os.ReadFile(recordPath)
				if err != nil {
					t.Fatalf("read the conflict record: %v", err)
				}
				for _, want := range tt.wantRecord {
					if !strings.Contains(string(record), want) {
						t.Errorf("record missing %q; got %q", want, record)
					}
				}
				if strings.Contains(string(record), "stale-finding") {
					t.Errorf("record = %q; want the stale record replaced", record)
				}
			default:
				if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
					t.Errorf("stat record path = %v; want no record", err)
				}
			}
			if tt.blocked == blockRouted {
				if info, err := os.Stat(routedPath); err != nil || !info.IsDir() {
					t.Errorf("stat routed path = %v, %v; want the occupying directory in place", info, err)
				}
			} else if tt.wantExit == 0 {
				if _, err := os.Stat(routedPath); !os.IsNotExist(err) {
					t.Errorf("stat routed path = %v; want the routed file removed once a batch begins", err)
				}
			}
		})
	}
}

// TestRecordBatchCmd_Envelope proves record-batch's two envelopes over an identical fixture.
// The fixture already holds one new fork transcript.
// The terminal success envelope carries the digest verbatim plus warnings.
// It is returned once a matching batch report has also landed.
// Until then, it returns the {"no_report": true} ladder signal, which is not an error.
func TestRecordBatchCmd_Envelope(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name        string
		writeReport bool
		// bashCommand, when set, is the one command the fork's audit records.
		bashCommand   string
		wantSubstrs   []string
		wantTerminal  bool
		wantDigestSet bool
	}{
		{
			name:          "ReadOnlyFabricReferenceEnvelope",
			writeReport:   true,
			bashCommand:   "lym fabric list",
			wantSubstrs:   []string{`"batch":"01-only"`, `"status":"done"`, `audit warning (fabric-reference)`},
			wantTerminal:  true,
			wantDigestSet: true,
		},
		{
			name:          "DigestEnvelope",
			writeReport:   true,
			wantSubstrs:   []string{`"batch":"01-only"`, `"status":"done"`},
			wantTerminal:  true,
			wantDigestSet: true,
		},
		{
			name:          "NoReportEnvelope",
			writeReport:   false,
			wantSubstrs:   []string{`"no_report":true`, `"batch":"01-only"`},
			wantTerminal:  false,
			wantDigestSet: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newSkipGitVerbsFixture(t)
			// record-batch runs on a recorded state and prices no partition, so a lister that fails proves it is never called.
			fx.CLI.instructionFiles = failingInstructionFiles
			st := fx.initState(t)
			// DoneChecks resolves a card's Create target against the git worktree root.
			// The plan's root prefixes that target, so the file is committed there under the anchor directory.
			startSHA := gitkit.CommitFile(t, fx.CLI.geom.WorktreeRoot, "backend/internal/only/new.go", "package only\n", "01.1: add impl")
			st.Batches[1] = &websterengine.BatchState{Slug: "only", StartSHA: startSHA, Kind: "fork"}
			st.CurrentBatch = 1
			if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, st); err != nil {
				t.Fatalf("SaveState() error = %v", err)
			}
			fx.Engine.Audit = shuttleengine.ForkAudit{
				Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/fork1.jsonl", ReportReturned: true}},
			}
			if tt.bashCommand != "" {
				fx.Engine.Audit.Forks[0].BashCommands = []string{tt.bashCommand}
			}
			if tt.writeReport {
				writeBatchReport(t, fx.CLI.geom.ReportsDir, startSHA)
			}
			// Else: never call writeBatchReport, because the no-report scenario proves the report-not-landed-yet ladder.

			var out strings.Builder
			exitCode := clihelp.Execute(fx.CLI.recordBatchCmd(), &out, []string{"1"})

			if exitCode != 0 {
				t.Fatalf("record-batch 1 = %d; want 0, output: %s", exitCode, out.String())
			}
			got := out.String()
			for _, want := range tt.wantSubstrs {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q; got %q", want, got)
				}
			}
			// Only the digest-envelope row's report carries a real head_sha to cross-check.
			// The no-report row never reaches that code path.
			if tt.writeReport {
				want := fmt.Sprintf(`"head_sha":%q`, startSHA)
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q; got %q", want, got)
				}
			}

			loaded, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
			if err != nil || loaded == nil {
				t.Fatalf("LoadState() after record-batch = %v, %v; want a state, nil", loaded, err)
			}
			if loaded.Batches[1].Terminal != tt.wantTerminal {
				t.Errorf("loaded.Batches[1].Terminal = %v; want %v", loaded.Batches[1].Terminal, tt.wantTerminal)
			}
			gotDigestSet := loaded.Batches[1].Digest != nil
			if gotDigestSet != tt.wantDigestSet {
				t.Errorf("loaded.Batches[1].Digest set = %v; want %v", gotDigestSet, tt.wantDigestSet)
			}
		})
	}
}

// TestRecoverBatchCmd_NeedsFreshEnvelope proves recover-batch exits non-zero with needs_fresh.
// The batch failed on an uncheckable finding.
// The envelope names the reset-to-start route, and recover-batch spawns nothing.
func TestRecoverBatchCmd_NeedsFreshEnvelope(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newSkipGitVerbsFixture(t)
	st := fx.initState(t)
	st.Batches[1] = &websterengine.BatchState{
		Slug: "only", Kind: "fork", Terminal: true, Status: websterengine.DigestStatusFailed,
		Digest:      &websterengine.Digest{Batch: "01-only", Status: websterengine.DigestStatusFailed},
		Uncheckable: []string{"fabric-reference: cat FABRICREF/webster/state.json"},
	}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, st); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}

	var out strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &out, []string{"1", "--wait", "1ns"}); code == 0 {
		t.Fatalf("recover-batch 1 = 0; want non-zero, output: %s", out.String())
	}
	got := out.String()
	for _, want := range []string{`"needs_fresh":true`, `1) lym webster reset --to start; 2) lym webster run`} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q; got %q", want, got)
		}
	}
	loaded, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() = %v, %v; want a state, nil", loaded, err)
	}
	if bs := loaded.Batches[1]; !bs.Terminal || bs.Status != websterengine.DigestStatusFailed || bs.StrandGUID != "" {
		t.Errorf("loaded.Batches[1] = %+v; want the failed record unchanged", bs)
	}

	// Read-only fabric references recover in line.
	// A batch that recorded no start commit refuses with the evidence text and its own flag.
	loaded.Batches[1].Uncheckable = []string{`fabric-reference: ran a fabric-referencing command ("lym fabric list") that can rewrite run state`}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, loaded); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	out.Reset()
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &out, []string{"1", "--wait", "1ns"}); code == 0 {
		t.Fatalf("recover-batch 1 over a read-only fabric reference with no start commit = 0; want non-zero, output: %s", out.String())
	}
	for _, want := range []string{`"audit_not_acceptable":true`, "recorded no start commit"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q; got %q", want, out.String())
		}
	}
}

// TestRecoverBatchCmd_RechecksADoneCheckFailure drives recover-batch over a batch record-batch failed on its done-check.
// The card creates two targets, neither of which lands.
// Each row records a dropping decision and checks what the call reports and saves.
func TestRecoverBatchCmd_RechecksADoneCheckFailure(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const first, second = "internal/only/new.go", "internal/only/other.go"
	// dropped spells a target as the parsed card does, under the plan's root.
	dropped := func(target string) string { return "backend/" + target + "#" }
	// spent is a batch's count of counted recoveries once none is left.
	const spent = 2
	twoTargetPlan := func(fx *verbsFixture) plankit.Plan {
		plan := onlyCreatePlan("", first)
		plan.Root = fx.CLI.anchorRel
		plan.Cards[0].Groups[0].Targets = append(plan.Cards[0].Groups[0].Targets, second)
		return plan
	}

	tests := []struct {
		name       string
		drops      []string
		recoveries int
		// failSync makes every fabric sync after the failure fail.
		failSync bool
		// dirty leaves an untracked file in the worktree.
		dirty      bool
		wantExit   int
		want       []string
		notWant    []string
		wantStatus string
		// wantReason is text a saved failure reason holds.
		wantReason string
		wantSpawns int
	}{
		{
			name: "a failed sync of the re-checked batch is refused after the save", drops: []string{first, second}, failSync: true,
			wantExit: 1, want: []string{"batch 01-only re-checked done but the fabric sync failed", "lym fabric commit"},
			wantStatus: websterengine.DigestStatusDone,
		},
		{
			name: "a batch failed again is saved and its warnings join the spawn's result", drops: []string{first},
			want:       []string{`"status":"running"`, "so its done-check did not run"},
			wantSpawns: 1,
		},
		{
			name: "a batch failed again is saved though the spawn refuses", drops: []string{first}, recoveries: spent,
			wantExit: 1, want: []string{`"recovery_exhausted":true`, "so its done-check did not run"}, notWant: []string{"failed the batch again first"},
			wantStatus: websterengine.DigestStatusFailed, wantReason: second,
		},
		{
			name: "a refusal after the spawn reports the re-check's reasons", drops: []string{first}, failSync: true,
			wantExit: 1,
			want: []string{
				"the re-check at HEAD failed the batch again first (", "recovery spawned but the fabric sync failed", "so its done-check did not run",
			},
			notWant:    []string{`"status":"running"`},
			wantSpawns: 1,
		},
		{
			name: "an untracked file keeps the re-check out and is named in the exhausted refusal", drops: []string{first, second}, recoveries: spent, dirty: true,
			wantExit: 1, want: []string{`"recovery_exhausted":true`, "the worktree holds uncommitted or untracked changes"},
			wantStatus: websterengine.DigestStatusFailed, wantReason: first,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newSkipGitVerbsFixture(t)
			// A hub's records links are excluded from git, so they leave the tree clean.
			if err := os.WriteFile(filepath.Join(fx.Worktree, ".git", "info", "exclude"), []byte("_lym/\n.lym/\n"), 0o644); err != nil {
				t.Fatalf("write the git exclude file: %v", err)
			}
			plankit.Write(t, fx.CLI.geom.PlanDir, twoTargetPlan(fx))
			fx.initState(t)
			record := filepath.Join(t.TempDir(), "decision.md")
			fx.CLI.geom.DecisionRecordPath = record

			var out strings.Builder
			if code := clihelp.Execute(fx.CLI.beginBatchCmd(), &out, []string{"1"}); code != 0 {
				t.Fatalf("begin-batch 1 = %d; want 0, output: %s", code, out.String())
			}
			head := gitkit.CommitFile(t, fx.CLI.geom.WorktreeRoot, "backend/README.md", "# backend, edited\n", "1: only")
			writeBatchReport(t, fx.CLI.geom.ReportsDir, head)
			fx.Engine.Audit = shuttleengine.ForkAudit{
				Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/fork1.jsonl", ReportReturned: true}},
			}
			out.Reset()
			if code := clihelp.Execute(fx.CLI.recordBatchCmd(), &out, []string{"1"}); code == 0 || !strings.Contains(out.String(), `"batch_failed":true`) {
				t.Fatalf("record-batch 1 = %d, output: %s; want the batch failed on its done-check", code, out.String())
			}

			st, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
			if err != nil || st == nil {
				t.Fatalf("LoadState() = %v, %v; want a state, nil", st, err)
			}
			st.Batches[1].Recoveries = tt.recoveries
			if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, st); err != nil {
				t.Fatalf("SaveState() error = %v", err)
			}
			if len(tt.drops) > 0 {
				text := "## Decisions\n\n"
				for i, drop := range tt.drops {
					text += fmt.Sprintf("### Added after Discussion (parent, 2026-11-21): Drop %d\n\nDecision: drop it.\nRationale: unneeded.\nDrops Create: `%s`\n\n", i, dropped(drop))
				}
				if err := os.WriteFile(record, []byte(text), 0o644); err != nil {
					t.Fatalf("write the decision record: %v", err)
				}
			}
			if tt.failSync {
				fx.CLI.openFabric, fx.CLI.syncOptions = failingFabricOpen, fabricengine.SyncOptions{}
			}
			if tt.dirty {
				if err := os.WriteFile(filepath.Join(fx.Worktree, "stray.txt"), []byte("stray\n"), 0o644); err != nil {
					t.Fatalf("write the stray file: %v", err)
				}
			}
			out.Reset()
			code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &out, []string{"1", "--wait", "1ns"})
			if code != tt.wantExit {
				t.Fatalf("recover-batch 1 = %d; want %d, output: %s", code, tt.wantExit, out.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output missing %q; got %q", want, out.String())
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(out.String(), notWant) {
					t.Errorf("output holds %q; got %q", notWant, out.String())
				}
			}
			if fx.Engine.PrepareCalls != tt.wantSpawns {
				t.Errorf("engine PrepareCalls = %d; want %d", fx.Engine.PrepareCalls, tt.wantSpawns)
			}
			loaded, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
			if err != nil || loaded == nil {
				t.Fatalf("LoadState() after recover-batch = %v, %v; want a state, nil", loaded, err)
			}
			if tt.wantStatus == "" {
				return
			}
			bs := loaded.Batches[1]
			if bs.Status != tt.wantStatus || bs.Recoveries != tt.recoveries || bs.Digest == nil {
				t.Fatalf("saved record = status %q, recoveries %d, digest %+v; want status %q with %d recoveries", bs.Status, bs.Recoveries, bs.Digest, tt.wantStatus, tt.recoveries)
			}
			if reasons := strings.Join(bs.Digest.Reasons, "; "); !strings.Contains(reasons, tt.wantReason) {
				t.Errorf("saved failure reasons = %q; want them to name %q", reasons, tt.wantReason)
			}
			// A re-failed batch's saved reasons no longer name the dropped target.
			if tt.wantStatus == websterengine.DigestStatusFailed && len(tt.drops) > 0 && !tt.dirty && strings.Contains(strings.Join(bs.Digest.Reasons, "; "), first) {
				t.Errorf("saved failure reasons = %q; want the re-check's findings alone, without the dropped %q", bs.Digest.Reasons, first)
			}
		})
	}
}

// TestRebaselineCmd_EditedCardOfFailedBatchThenRecover proves a one-card fix needs no reset.
// `rebaseline --card 1` over a failed batch's edited card exits 0 and keeps the batch's start SHA.
// `recover-batch 1` then spawns with the edited card's gate in its prompt.
func TestRebaselineCmd_EditedCardOfFailedBatchThenRecover(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newSkipGitVerbsFixture(t)
	fx.initState(t)

	var out strings.Builder
	if code := clihelp.Execute(fx.CLI.beginBatchCmd(), &out, []string{"1"}); code != 0 {
		t.Fatalf("begin-batch 1 = %d; want 0, output: %s", code, out.String())
	}
	st, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || st == nil {
		t.Fatalf("LoadState() = %v, %v; want a state, nil", st, err)
	}
	failed := st.Batches[1]
	failed.Terminal = true
	failed.Status = websterengine.DigestStatusFailed
	failed.Digest = &websterengine.Digest{Batch: "01-only", Status: websterengine.DigestStatusFailed, Reasons: []string{"declared work missing"}}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, st); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	startSHA := failed.StartSHA

	// The edit keeps the plan's root, so only the card changes and the overview stays as recorded.
	edited := onlyCreatePlan("", "internal/edited/new.go")
	edited.Root = fx.CLI.anchorRel
	plankit.Write(t, fx.CLI.geom.PlanDir, edited)

	out.Reset()
	if code := clihelp.Execute(fx.CLI.rebaselineCmd(), &out, []string{"--card", "1"}); code != 0 {
		t.Fatalf("rebaseline --card 1 = %d; want 0, output: %s", code, out.String())
	}
	loaded, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() after rebaseline = %v, %v; want a state, nil", loaded, err)
	}
	if bs := loaded.Batches[1]; bs.StartSHA != startSHA || !bs.Terminal || bs.Status != websterengine.DigestStatusFailed {
		t.Errorf("loaded.Batches[1] = %+v; want the failed record with start SHA %q kept", bs, startSHA)
	}

	var prompt string
	fx.Engine.PrepareFn = func(_ string, spec shuttleengine.Spec, _ shuttleengine.Config) (shuttleengine.Launch, error) {
		prompt = spec.Prompt
		return shuttleengine.Launch{Cmd: "fake-launch-cmd", SessionID: "fake-session-recovery"}, nil
	}
	out.Reset()
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &out, []string{"1", "--wait", "1ns"}); code != 0 {
		t.Fatalf("recover-batch 1 = %d; want 0, output: %s", code, out.String())
	}
	if want := "  - `lym gate test --gate card --card 1-only`\n"; !strings.Contains(prompt, want) {
		t.Errorf("recovery prompt lacks the edited card's gate call %q; got %q", want, prompt)
	}

	// A further edit of a card whose recovery strand is in flight is accepted and reported as amended.
	edited = onlyCreatePlan("", "internal/edited-again/new.go")
	edited.Root = fx.CLI.anchorRel
	plankit.Write(t, fx.CLI.geom.PlanDir, edited)
	out.Reset()
	if code := clihelp.Execute(fx.CLI.rebaselineCmd(), &out, []string{"--card", "1"}); code != 0 {
		t.Fatalf("rebaseline --card 1 over the in-flight recovery = %d; want 0, output: %s", code, out.String())
	}
	if want := `"cards_amended":["01-only"]`; !strings.Contains(out.String(), want) {
		t.Errorf("in-flight rebaseline output missing %s; got %q", want, out.String())
	}
}

// TestRecoverBatchCmd_RunningThenTerminal drives recover-batch across two calls against the same batch.
// The first call performs the spawn and returns a running snapshot, since the strand has no report yet.
// That proves the running envelope touches neither status nor digest fields.
// The second call attaches to the spawned strand and, once the report has landed, classifies terminal.
// That proves the digest envelope, and that state.json and the report were both committed by then.
// A last stretch drives the recovery count.
// A dead recovery that committed offers its retry; a third counted spawn is refused, and a new amendment spawns anyway.
func TestRecoverBatchCmd_RunningThenTerminal(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newSkipGitVerbsFixture(t)
	// recover-batch runs on a recorded state and prices no partition, so a lister that fails proves it is never called.
	fx.CLI.instructionFiles = failingInstructionFiles
	fx.initState(t)

	// First call: no prior record exists for batch 1, so RecoverBatch spawns a fresh recovery strand.
	// The bounded, near-zero wait then elapses with no report on disk yet, so the result is Running.
	var out1 strings.Builder
	exitCode := clihelp.Execute(fx.CLI.recoverBatchCmd(), &out1, []string{"1", "--wait", "1ns"})
	if exitCode != 0 {
		t.Fatalf("recover-batch 1 (spawn) = %d; want 0, output: %s", exitCode, out1.String())
	}
	got1 := out1.String()
	if !strings.Contains(got1, `"status":"running"`) {
		t.Errorf("first call output missing status:running; got %q", got1)
	}
	if !strings.Contains(got1, `"batch":"01-only"`) {
		t.Errorf("first call output missing batch identifier; got %q", got1)
	}
	if fx.Engine.PrepareCalls != 1 {
		t.Fatalf("Engine.prepareCalls after first call = %d; want exactly 1 (the spawn)", fx.Engine.PrepareCalls)
	}

	loaded, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() after spawn = %v, %v; want a state, nil", loaded, err)
	}
	bs, ok := loaded.Batches[1]
	if !ok || bs.Kind != "recovery" || bs.StrandGUID == "" {
		t.Fatalf("loaded.Batches[1] = %+v; want a recorded recovery strand after the spawn call", bs)
	}
	if bs.Recoveries != 1 || bs.RecoveryStartSHA == "" {
		t.Fatalf("loaded.Batches[1] Recoveries, RecoveryStartSHA = %d, %q; want 1 and the HEAD at the spawn", bs.Recoveries, bs.RecoveryStartSHA)
	}
	spawnStart := bs.RecoveryStartSHA

	// Between the two calls, the recovery implementer finishes.
	// Its report lands on disk, self-reporting the worktree's real HEAD.
	// The recovery path cross-checks head_sha against the worktree, as record-batch does.
	// Finishing means the card's own Create target actually lands and is committed.
	// The terminal recovery path runs the same mechanical post-batch pass as record-batch,
	// so a recovery reporting done over a card whose target never appeared is refused rather than marked terminal.
	head := gitkit.CommitFile(t, fx.CLI.geom.WorktreeRoot, "backend/internal/only/new.go", "package only\n", "01.1: land the card's Create target")
	writeBatchReport(t, fx.CLI.geom.ReportsDir, head)

	// A card of the batch is amended while that recovery runs, which forces its done report failed.
	// The envelope carries card_amended, and the call after it spawns again with the entry rendered.
	loaded.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-only"}}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, loaded); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	var outForced strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outForced, []string{"1", "--wait", "1ns"}); code == 0 {
		t.Fatalf("recover-batch 1 over an amended card = 0; want non-zero, output: %s", outForced.String())
	}
	for _, want := range []string{`"batch_failed":true`, `"card_amended":true`, `"batch":"01-only"`} {
		if !strings.Contains(outForced.String(), want) {
			t.Errorf("forced-failure output missing %q; got %q", want, outForced.String())
		}
	}
	var outRespawn strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outRespawn, []string{"1", "--wait", "1ns"}); code != 0 || !strings.Contains(outRespawn.String(), `"status":"running"`) {
		t.Fatalf("recover-batch 1 after the forced failure = %d, output: %s; want a running respawn", code, outRespawn.String())
	}
	writeBatchReport(t, fx.CLI.geom.ReportsDir, head)

	// The last call attaches: Kind is recovery, the strand is non-terminal, and StrandGUID is set.
	// recoverSpawn and archiveStaleReport never run again, so the report just written survives,
	// and the very first gather sees it as terminal.
	var out2 strings.Builder
	exitCode = clihelp.Execute(fx.CLI.recoverBatchCmd(), &out2, []string{"1", "--wait", "1ns"})
	if exitCode != 0 {
		t.Fatalf("recover-batch 1 (attach) = %d; want 0, output: %s", exitCode, out2.String())
	}
	got2 := out2.String()
	for _, want := range []string{`"batch":"01-only"`, `"status":"done"`} {
		if !strings.Contains(got2, want) {
			t.Errorf("second call output missing %q; got %q", want, got2)
		}
	}
	if strings.Contains(got2, "card_amended") {
		t.Errorf("done call output carries card_amended: %q", got2)
	}
	if fx.Engine.PrepareCalls != 2 {
		t.Errorf("Engine.prepareCalls after attach call = %d; want still exactly 2 (no re-spawn)", fx.Engine.PrepareCalls)
	}

	loaded, err = websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() after terminal attach = %v, %v; want a state, nil", loaded, err)
	}
	if !loaded.Batches[1].Terminal {
		t.Error("loaded.Batches[1].Terminal = false; want true after a done digest")
	}

	// The recovery strand dies without a report, after committing past the HEAD it was spawned at:
	// the terminal envelope counts the spawn and offers the one retry.
	rec := loaded.Batches[1]
	rec.Terminal, rec.Status, rec.Digest, rec.AmendedCards = false, "", nil, nil
	rec.Recoveries, rec.RecoveryStartSHA = 1, spawnStart
	if err := os.Remove(filepath.Join(fx.CLI.geom.ReportsDir, websterengine.ReportFileName(1, "only"))); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove the recovery's report: %v", err)
	}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, loaded); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	var outDead strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outDead, []string{"1", "--wait", "1ns"}); code == 0 {
		t.Fatalf("recover-batch 1 over a dead recovery = 0; want non-zero, output: %s", outDead.String())
	}
	for _, want := range []string{`"ok":false`, `"status":"dead"`, `"recovery_retry":true`, `"recoveries":1`, "lym webster recover-batch 1"} {
		if !strings.Contains(outDead.String(), want) {
			t.Errorf("dead recovery output missing %q; got %q", want, outDead.String())
		}
	}

	// A third counted spawn is refused with its own flag; an amendment no spawn rendered still spawns at two recoveries.
	loaded, err = websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() after the dead recovery = %v, %v; want a state, nil", loaded, err)
	}
	loaded.Batches[1].Recoveries = 2
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, loaded); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	var outExhausted strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outExhausted, []string{"1", "--wait", "1ns"}); code == 0 {
		t.Fatalf("recover-batch 1 at two recoveries = 0; want non-zero, output: %s", outExhausted.String())
	}
	if want := `"recovery_exhausted":true`; !strings.Contains(outExhausted.String(), want) {
		t.Errorf("exhausted output missing %s; got %q", want, outExhausted.String())
	}
	if fx.Engine.PrepareCalls != 2 {
		t.Errorf("Engine.prepareCalls after the exhausted refusal = %d; want still 2", fx.Engine.PrepareCalls)
	}
	loaded.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-only"}}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, loaded); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	var outAmended strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outAmended, []string{"1", "--wait", "1ns"}); code != 0 || !strings.Contains(outAmended.String(), `"status":"running"`) {
		t.Fatalf("recover-batch 1 over a new amendment at two recoveries = %d, output: %s; want a running respawn", code, outAmended.String())
	}
	if fx.Engine.PrepareCalls != 3 {
		t.Errorf("Engine.prepareCalls after the amendment respawn = %d; want 3", fx.Engine.PrepareCalls)
	}

	// The respawned recovery reports FAILED: a stuck digest exits non-zero.
	// With two recoveries spent, the way forward ends the run stuck.
	stuckReport := &websterengine.Report{Status: websterengine.ReportStatusFailed, HeadSHA: head}
	if err := websterengine.WriteReport(filepath.Join(fx.CLI.geom.ReportsDir, websterengine.ReportFileName(1, "only")), stuckReport); err != nil {
		t.Fatalf("write the stuck report: %v", err)
	}
	var outStuck strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outStuck, []string{"1", "--wait", "1ns"}); code == 0 {
		t.Fatalf("recover-batch 1 over a stuck recovery = 0; want non-zero, output: %s", outStuck.String())
	}
	loaded, err = websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() after the stuck recovery = %v, %v; want a state, nil", loaded, err)
	}
	sessions := loaded.Batches[1].RecoverySessions
	if len(sessions) == 0 {
		t.Fatalf("loaded.Batches[1].RecoverySessions is empty; want the spawned sessions")
	}
	stuckSession := sessions[len(sessions)-1]
	for _, want := range []string{`"ok":false`, `"status":"stuck"`, `"recovery_retry":false`, `"recoveries":2`, `"batch":"01-only"`, "end the run stuck, naming batch 01-only", `"recovery_session":"` + stuckSession + `"`, "(session " + stuckSession + ")"} {
		if !strings.Contains(outStuck.String(), want) {
			t.Errorf("stuck recovery output missing %q; got %q", want, outStuck.String())
		}
	}

	// A recovery that reports NEEDS_PARENT leaves the batch waiting, exits 0 and spends nothing;
	// the next call resumes it with a fresh strand, uncounted even at two recoveries.
	loaded.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-only"}}
	if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, loaded); err != nil {
		t.Fatalf("SaveState() error = %v", err)
	}
	var outWaitSpawn strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outWaitSpawn, []string{"1", "--wait", "1ns"}); code != 0 || !strings.Contains(outWaitSpawn.String(), `"status":"running"`) {
		t.Fatalf("recover-batch 1 over another new amendment = %d, output: %s; want a running respawn", code, outWaitSpawn.String())
	}
	reportPath := filepath.Join(fx.CLI.geom.ReportsDir, websterengine.ReportFileName(1, "only"))
	need := "raise the tier 2 timeout in the hub gate.yaml"
	if err := websterengine.WriteReport(reportPath, &websterengine.Report{Status: websterengine.ReportStatusNeedsParent, HeadSHA: head, Need: need}); err != nil {
		t.Fatalf("write the waiting report: %v", err)
	}
	var outWaiting strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outWaiting, []string{"1", "--wait", "1ns"}); code != 0 {
		t.Fatalf("recover-batch 1 over a NEEDS_PARENT report = %d; want 0, output: %s", code, outWaiting.String())
	}
	for _, want := range []string{`"ok":true`, `"status":"waiting"`, `"need":"` + need + `"`, `"recoveries":2`} {
		if !strings.Contains(outWaiting.String(), want) {
			t.Errorf("waiting recovery output missing %q; got %q", want, outWaiting.String())
		}
	}
	loaded, err = websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() after the waiting recovery = %v, %v; want a state, nil", loaded, err)
	}
	if bs := loaded.Batches[1]; bs.Terminal || bs.Status != websterengine.DigestStatusWaiting || bs.Recoveries != 2 {
		t.Errorf("waiting record Terminal, Status, Recoveries = %v, %q, %d; want false, %q, 2", bs.Terminal, bs.Status, bs.Recoveries, websterengine.DigestStatusWaiting)
	}
	if _, err := os.Stat(reportPath); !os.IsNotExist(err) {
		t.Errorf("stat of the waiting report = %v; want it archived", err)
	}
	var outResume strings.Builder
	if code := clihelp.Execute(fx.CLI.recoverBatchCmd(), &outResume, []string{"1", "--wait", "1ns", "--answer", "the timeout is raised"}); code != 0 || !strings.Contains(outResume.String(), `"status":"running"`) {
		t.Fatalf("recover-batch 1 over a waiting batch at two recoveries = %d, output: %s; want a running respawn", code, outResume.String())
	}
	loaded, err = websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() after the resume = %v, %v; want a state, nil", loaded, err)
	}
	if got := loaded.Batches[1].Recoveries; got != 2 {
		t.Errorf("Recoveries after the resume spawn = %d; want 2, since a resume is not counted", got)
	}
}

// TestRunCmd_ErrRunBusySkipsRecordsBackstop proves the ErrRunBusy refusal never reaches Master's own spawn.
// It also proves the refusal never runs the exit-time fabric backstop.
// The CLI keeps its zero syncOptions, so an accidental fabricSync call fails loudly.
// With no records sibling on disk, the stat validation in fabricengine.Open fails,
// and the run envelope would carry "fabric sync failed" plus fabricengine's missing-path text.
// The output text is the signal that fabricSync was reached, so both strings are asserted absent below.
func TestRunCmd_ErrRunBusySkipsRecordsBackstop(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newVerbsFixture(t)
	starter := &verbsFakeMasterStarter{}
	fx.CLI.masterStarter = starter

	if err := os.MkdirAll(fx.CLI.geom.ScratchDir, 0o755); err != nil {
		t.Fatalf("mkdir webster scratch dir: %v", err)
	}
	held, err := lock.AcquireWriteLock(filepath.Join(fx.CLI.geom.ScratchDir, "run.lock"))
	if err != nil {
		t.Fatalf("acquire run.lock: %v", err)
	}
	defer held.Release()

	var out strings.Builder
	exitCode := clihelp.Execute(fx.CLI.runCmd(), &out, []string{})

	if exitCode != 1 {
		t.Fatalf("run while run.lock is held = %d; want 1, output: %s", exitCode, out.String())
	}
	if !strings.Contains(out.String(), "already in progress") {
		t.Errorf("output missing the run-busy message; got %q", out.String())
	}
	if starter.called {
		t.Error("MasterStarter.StartMaster was reached while run.lock was held; want zero calls")
	}
	// A reached fabricSync fails at fabricengine.Open in this records-less geometry.
	// It stamps both strings below into the envelope, so their absence proves the backstop never ran.
	if strings.Contains(out.String(), "fabric sync failed") {
		t.Errorf("output mentions a fabric sync failure; ErrRunBusy must skip the fabric backstop entirely: %q", out.String())
	}
	if strings.Contains(out.String(), "fabricengine:") {
		t.Errorf("output carries a fabricengine error; ErrRunBusy must return before any fabric call: %q", out.String())
	}
}

// verbsDiedMaster is a websterengine.MasterStarter double whose Master dies with one background shell outstanding.
type verbsDiedMaster struct {
	strandGUID string
	sessionID  string
}

func (m *verbsDiedMaster) StartMaster(shuttleengine.Spec, shuttleengine.GateSpec) (websterengine.MasterHandle, error) {
	return m, nil
}

func (m *verbsDiedMaster) StrandGUID() string { return m.strandGUID }

func (m *verbsDiedMaster) Wait() (shuttleengine.Result, error) {
	return shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, SessionID: m.sessionID, EndedShells: []shuttleengine.EndedShell{{Label: "sleep 9999", ID: "sh-1", Signal: shuttleengine.SignalTranscript, Outstanding: 90 * time.Second}}}, nil
}

var (
	_ websterengine.MasterStarter = (*verbsDiedMaster)(nil)
	_ websterengine.MasterHandle  = (*verbsDiedMaster)(nil)
)

// TestRunCmd_DiedMasterNotesExpiredShellOutcome drives `run` through its cobra command.
// The Master dies with one background shell outstanding.
// The test asserts that the friction note on disk states the error outcome and that the next run reclaims the strand.
func TestRunCmd_DiedMasterNotesExpiredShellOutcome(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	fx := newSkipGitVerbsFixture(t)
	fx.CLI.frictionDir = t.TempDir()
	fx.CLI.cfg.VerifyGateAttempts = 3
	master := &verbsDiedMaster{strandGUID: "master-strand-died", sessionID: "master-session-died"}
	fx.CLI.masterStarter = master

	runDir := filepath.Join(fx.CLI.shuttleCfg.RunDir, "fake-run-"+master.strandGUID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}
	runState, err := json.Marshal(shuttleengine.RunState{RunID: "fake-run-" + master.strandGUID, StrandGUID: master.strandGUID, SessionID: master.sessionID, CreatedAt: time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		t.Fatalf("marshal run state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "run.json"), runState, 0o644); err != nil {
		t.Fatalf("write run.json: %v", err)
	}

	var out strings.Builder
	exitCode := clihelp.Execute(fx.CLI.runCmd(), &out, []string{})

	if exitCode != 1 {
		t.Fatalf("run with a died Master = %d; want 1, output: %s", exitCode, out.String())
	}
	note, err := os.ReadFile(filepath.Join(fx.CLI.frictionDir, "webster-background-shell.md"))
	if err != nil {
		t.Fatalf("read friction note: %v", err)
	}
	for _, want := range []string{
		"`sleep 9999`",
		"outstanding for 1m30s",
		"the run never read the shell's result",
		"lym did not stop the shell",
		"the next `lym webster run` reclaims it at entry",
		"the run's final outcome: error (",
	} {
		if !strings.Contains(string(note), want) {
			t.Errorf("friction note = %q; want it to contain %q", note, want)
		}
	}
}

// seedPersistentPreRunConfig writes the shuttle/reed/webster/batcher config into h, replacing any earlier batcher.yaml.
func seedPersistentPreRunConfig(t *testing.T, h *hubforge.Hub, batcherConfig string) {
	t.Helper()
	hubforge.SeedBoltConfig(t, h, map[string]string{
		"shuttle": shuttleengine.ConfigTemplate(),
		"reed":    reedengine.ConfigTemplate(),
		"webster": websterengine.ConfigTemplate(),
		"batcher": batcherConfig,
	})
}

// seedWebsterBatchProfile rewrites h's webster.yaml as the template with batch_profile set to profile.
func seedWebsterBatchProfile(t *testing.T, h *hubforge.Hub, profile string) {
	t.Helper()
	hubforge.SeedBoltConfig(t, h, map[string]string{
		"webster": strings.Replace(websterengine.ConfigTemplate(), "batch_profile: wide", "batch_profile: "+profile, 1),
	})
}

// TestPersistentPreRunE_BatcherSelection proves the config-load refusals of the load-time batcher selection.
// Each row rewrites the config of one hub and runs the `status` verb at its pair's anchor.
// Broken content, including a retired key, carries `config_invalid: true`.
// An unreadable file and a broken shuttle.yaml carry none, and state.json stays byte-identical.
// The rows share the one hub, so none is parallel.
func TestPersistentPreRunE_BatcherSelection(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	r := newCLIRig(t)
	h := r.hub

	t.Run("config load refusals carry config_invalid only for broken content", func(t *testing.T) {
		geom := hubgeom.WebsterGeometry(r.loc)
		st := &websterengine.State{State: runplan.State{PlanFingerprint: "fp", Batches: map[int]*websterengine.BatchState{1: {Slug: "only", Kind: "fork"}}}}
		if err := websterengine.SaveState(geom.WebsterDir, geom.ScratchDir, st); err != nil {
			t.Fatalf("SaveState() error = %v", err)
		}
		statePath := filepath.Join(geom.WebsterDir, "state.json")

		badRole := "master: sonnet\nrecovery: \"opus \"\nself_fix_cap: 2\nmaster_timeout_min: 480\nrecovery_timeout_min: 60\nverify_gate_attempts: 3\n"
		tests := []struct {
			name string
			// seed rewrites the hub's config for the case; it may leave one file unreadable.
			seed            func(t *testing.T)
			wantConfig      bool
			wantContains    []string
			wantNotContains []string
		}{
			{
				name: "a batch_profile naming no profile",
				seed: func(t *testing.T) {
					seedPersistentPreRunConfig(t, h, batcher.ConfigTemplate())
					seedWebsterBatchProfile(t, h, "bogus")
				},
				wantConfig:   true,
				wantContains: []string{"batcher.yaml did not load", "webster.batch_profile", "bogus", "names no profile under batcher.profiles"},
			},
			{
				name: "a malformed batcher profile",
				seed: func(t *testing.T) {
					seedPersistentPreRunConfig(t, h, strings.Replace(batcher.ConfigTemplate(), "fork_messages: 4", "fork_messages: -1", 1))
				},
				wantConfig:   true,
				wantContains: []string{"batcher.yaml did not load", "fork_messages", "way forward: fix batcher.yaml, or webster.batch_profile where it names no profile, under _lym/config, then re-run the verb"},
			},
			{
				name: "a batcher profile carrying master_base",
				seed: func(t *testing.T) {
					seedPersistentPreRunConfig(t, h, strings.Replace(batcher.ConfigTemplate(), "orientation: 31400", "master_base: 52000", 1))
				},
				wantConfig:   true,
				wantContains: []string{"batcher.yaml did not load", "master_base", `or run \"lym config reconcile --layer default --apply\" from the hub's prime worktree, which removes a key the template lacks`},
			},
			{
				name: "an unreadable batcher.yaml",
				seed: func(t *testing.T) {
					seedPersistentPreRunConfig(t, h, batcher.ConfigTemplate())
					makeConfigUnreadable(t, h, "batcher")
				},
				wantContains:    []string{"batcher.yaml could not be read", "way forward: transient, re-run the verb"},
				wantNotContains: []string{"did not load"},
			},
			{
				name: "a webster.yaml with a bad role spec",
				seed: func(t *testing.T) {
					seedPersistentPreRunConfig(t, h, batcher.ConfigTemplate())
					hubforge.SeedBoltConfig(t, h, map[string]string{"webster": badRole})
				},
				wantConfig:   true,
				wantContains: []string{"webster.yaml did not load", "recovery", "way forward: fix webster.yaml under _lym/config, then re-run the verb"},
			},
			{
				name: "an unreadable webster.yaml",
				seed: func(t *testing.T) {
					seedPersistentPreRunConfig(t, h, batcher.ConfigTemplate())
					makeConfigUnreadable(t, h, "webster")
				},
				wantContains:    []string{"webster.yaml could not be read", "way forward: transient, re-run the verb"},
				wantNotContains: []string{"did not load"},
			},
			{
				name: "a malformed shuttle.yaml keeps its plain refusal",
				seed: func(t *testing.T) {
					seedPersistentPreRunConfig(t, h, batcher.ConfigTemplate())
					hubforge.SeedBoltConfig(t, h, map[string]string{"shuttle": "not: [valid"})
				},
				wantNotContains: []string{"did not load", "could not be read"},
			},
		}
		for _, tt := range tests {
			tt.seed(t)
			before, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatalf("%s: read state.json: %v", tt.name, err)
			}

			var out strings.Builder
			exitCode := clihelp.ExecuteIn(Command(), r.loc.AnchorPath(), &out, []string{"status"})

			got := out.String()
			if exitCode != 1 {
				t.Errorf("%s: status = %d; want 1, output: %s", tt.name, exitCode, got)
			}
			if hasFlag := strings.Contains(got, `"config_invalid":true`); hasFlag != tt.wantConfig {
				t.Errorf("%s: output has config_invalid:true = %v; want %v, output: %s", tt.name, hasFlag, tt.wantConfig, got)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("%s: output missing %q; got %q", tt.name, want, got)
				}
			}
			for _, unwanted := range tt.wantNotContains {
				if strings.Contains(got, unwanted) {
					t.Errorf("%s: output contains %q; got %q", tt.name, unwanted, got)
				}
			}
			after, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatalf("%s: read state.json after: %v", tt.name, err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("%s: state.json changed under a refused verb:\nbefore %s\nafter  %s", tt.name, before, after)
			}
			unmakeConfigUnreadable(t, h, "batcher")
			unmakeConfigUnreadable(t, h, "webster")
		}
	})
}

// makeConfigUnreadable replaces h's Bolt checkout's config file for module with a directory of the same name.
// The file still exists, but reading it fails.
func makeConfigUnreadable(t *testing.T, h *hubforge.Hub, module string) {
	t.Helper()

	path := configengine.ConfigFile(h.BoardDir(), module)
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

// unmakeConfigUnreadable removes the directory that makeConfigUnreadable left at h's config file for module, if any,
// so the next seed can write the file again.
func unmakeConfigUnreadable(t *testing.T, h *hubforge.Hub, module string) {
	t.Helper()

	path := configengine.ConfigFile(h.BoardDir(), module)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove %s: %v", path, err)
		}
	}
}

// TestBracketVerbs_FabricSyncFailureKeepsSavedState reaches each verb's fabric-sync refusal through a failing opener.
// The refusal names its way forward, and the state the verb wrote is saved locally, which that way forward commits.
func TestBracketVerbs_FabricSyncFailureKeepsSavedState(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name string
		// seed records what the verb acts on.
		seed func(t *testing.T, fx *verbsFixture)
		verb func(fx *verbsFixture) *cobra.Command
		args []string
		// saved reports whether the state holds the verb's write.
		saved func(st *websterengine.State) bool
	}{
		{
			name:  "begin-batch",
			seed:  func(t *testing.T, fx *verbsFixture) { fx.initState(t) },
			verb:  func(fx *verbsFixture) *cobra.Command { return fx.CLI.beginBatchCmd() },
			args:  []string{"1"},
			saved: func(st *websterengine.State) bool { return st.Batches[1] != nil },
		},
		{
			name: "record-batch",
			seed: func(t *testing.T, fx *verbsFixture) {
				st := fx.initState(t)
				startSHA := gitkit.CommitFile(t, fx.CLI.geom.WorktreeRoot, "backend/internal/only/new.go", "package only\n", "01.1: add impl")
				st.Batches[1] = &websterengine.BatchState{Slug: "only", StartSHA: startSHA, Kind: "fork"}
				st.CurrentBatch = 1
				if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, st); err != nil {
					t.Fatalf("SaveState() error = %v", err)
				}
				fx.Engine.Audit = shuttleengine.ForkAudit{
					Forks: []shuttleengine.ForkReport{{TranscriptPath: "subagents/fork1.jsonl", ReportReturned: true}},
				}
				writeBatchReport(t, fx.CLI.geom.ReportsDir, startSHA)
			},
			verb:  func(fx *verbsFixture) *cobra.Command { return fx.CLI.recordBatchCmd() },
			args:  []string{"1"},
			saved: func(st *websterengine.State) bool { return st.Batches[1].Terminal },
		},
		{
			name:  "recover-batch",
			seed:  func(t *testing.T, fx *verbsFixture) { fx.initState(t) },
			verb:  func(fx *verbsFixture) *cobra.Command { return fx.CLI.recoverBatchCmd() },
			args:  []string{"1", "--wait", "1ns"},
			saved: func(st *websterengine.State) bool { return st.Batches[1] != nil && st.Batches[1].StrandGUID != "" },
		},
		{
			// A done batch at HEAD with one pending finding naming the tracked base.txt.
			name: "accept-audit",
			seed: func(t *testing.T, fx *verbsFixture) {
				fx.CLI.geom.PaneCwd = fx.Worktree
				st := fx.initState(t)
				head := gitkit.RevParse(t, fx.Worktree, "HEAD")
				st.Batches[1] = &websterengine.BatchState{Slug: "only", Kind: "fork", Terminal: true, Status: "done", Digest: &websterengine.Digest{Status: "done", HeadSHA: head}}
				st.PendingAuditFindings = []websterengine.PendingAuditFinding{{ID: "sess/parent-write-1", Class: "parent-write", Detail: "d", Paths: []string{"base.txt"}}}
				if err := websterengine.SaveState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir, st); err != nil {
					t.Fatalf("SaveState() error = %v", err)
				}
			},
			verb:  func(fx *verbsFixture) *cobra.Command { return fx.CLI.acceptAuditCmd() },
			args:  []string{},
			saved: func(st *websterengine.State) bool { return len(st.PendingAuditFindings) == 0 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newVerbsFixture(t)
			tt.seed(t, fx)
			fx.CLI.openFabric = failingFabricOpen

			var out strings.Builder
			if code := clihelp.Execute(tt.verb(fx), &out, tt.args); code == 0 {
				t.Fatalf("%s = 0; want non-zero, output: %s", tt.name, out.String())
			}
			wantFabricSyncWayForward(t, out.String())
			loaded, err := websterengine.LoadState(fx.CLI.geom.WebsterDir, fx.CLI.geom.ScratchDir)
			if err != nil || loaded == nil || !tt.saved(loaded) {
				t.Errorf("LoadState() = %+v, %v; want the verb's write saved despite the sync failure", loaded, err)
			}
		})
	}
}
