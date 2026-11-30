// producers_test.go launches every producer outside the seat engine on both engines and compares the manifests.

package shuttleparity

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/frictionengine"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/treadleengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// producer is one production function outside the seat engine that holds a launch-spec literal.
type producer struct {
	// Function is the glyph of the function holding the literal.
	Function string
	// Specs returns the literal's launch spec with its prompt rendered for engine.
	Specs func(engine string) (shuttleengine.Spec, error)
}

// launch is what one producer's literal gives its session, with the render of its prompt.
type launch struct {
	function   string
	role       string
	configRole agentconfig.Role
	// languageSkills says the literal loads the hub's language skills.
	languageSkills bool
	forks          bool
	interactive    bool
	denyPublish    bool
	requires       []shuttleengine.Requirement
	render         func(engine string) (string, error)
}

// producers returns one entry per production function outside the seat engine that holds a launch-spec literal.
// An entry renders over fx's stencils with stand-ins for a run's inputs.
// It touches fx only when asked for a spec.
// Its model choice names the engine alone, as a seat's does.
func producers(fx *parityFixture) []producer {
	var out []producer
	for _, l := range launches(fx) {
		out = append(out, producer{Function: l.function, Specs: func(engine string) (shuttleengine.Spec, error) {
			prompt, err := l.render(engine)
			if err != nil {
				return shuttleengine.Spec{}, fmt.Errorf("render the prompt of %s: %w", l.function, err)
			}
			var skills []string
			if l.languageSkills {
				if skills, err = languageSkills(fx.env); err != nil {
					return shuttleengine.Spec{}, fmt.Errorf("read the language skills: %w", err)
				}
			}
			return shuttleengine.Spec{
				Prompt:        prompt,
				PromptEngine:  engine,
				ModelChoice:   shuttleengine.ModelChoice{Engine: engine},
				Role:          l.role,
				ConfigRole:    l.configRole,
				Skills:        skills,
				ForkSubagents: l.forks,
				Interactive:   l.interactive,
				DenyPublish:   l.denyPublish,
				Requires:      l.requires,
			}, nil
		}})
	}
	return out
}

// standInBatch is a batch of one stand-in card.
func standInBatch() batcher.Batch {
	return batcher.Batch{Cards: []planparser.Card{{Number: 1, Slug: standInPart, SourcePath: "_lym/plan/01-standin.md"}}}
}

// standInBouncer returns a bouncer over the plan-review rubric whose run directory exists.
func standInBouncer(env SeatEnv) (*shedadapters.Bouncer, error) {
	runDir := standInPath(env, "bouncer")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	return shedadapters.NewBouncer(shedadapters.BouncerConfig{
		Name:               "stand-in",
		RunDir:             runDir,
		ArtifactPaths:      []string{standInPath(env, "artifact.md")},
		ReportName:         func(round int) string { return fmt.Sprintf("round-%d-report.md", round) },
		StencilsDir:        env.StencilsDir,
		SpecsDir:           env.SpecsDir,
		RubricStencil:      "loom-rubric-plan-review",
		Shuttle:            &shedfake.Shuttle{},
		CirclingCheckpoint: 1,
		ParentName:         env.ParentName,
	})
}

// launches returns the producer table's rows.
func launches(fx *parityFixture) []launch {
	path := func(name string) string { return standInPath(fx.env, name) }
	return []launch{
		{
			function:   "internal/sheddriver#tacklerSpec",
			role:       sheddriver.TacklerRole,
			configRole: agentconfig.RoleTackler,
			render: func(engine string) (string, error) {
				return sheddriver.RenderTacklerPrompt(fx.env.StencilsDir, engine, sheddriver.TacklerPromptInput{
					RunID: "stand-in", Slug: fx.env.Slug, Recipe: "a stand-in recipe", GotoRows: "Stand-In",
					Worktree: fx.env.Location.WorktreePath(), EnvelopePath: path("envelope.json"), ReportPath: path("report.md"),
					TraceCopy: path("trace"), StderrPath: path("stderr"), TraceDir: path("traces"), DriverLog: path("driver.log"),
					VerdictPath: path("verdict.yaml"), CaseBriefPath: path("case-brief.md"),
				})
			},
		},
		{
			function:   "internal/treadleengine#runJudgeCall",
			role:       "judge",
			configRole: agentconfig.RoleTreadleJudge,
			render: func(engine string) (string, error) {
				return treadleengine.RenderCirclingJudgePrompt(treadleengine.JudgePromptInputs{
					Engine: engine, StencilsDir: fx.env.StencilsDir, ParentName: fx.env.ParentName, Round: 2, HardCap: 3,
					PriorReviews: []string{path("review.md")}, VerdictPath: path("verdict.yaml"), HandoffPath: path("handoff.md"),
				})
			},
		},
		{
			function:   "internal/treadleengine#runTargeting",
			role:       "targeting",
			configRole: agentconfig.RoleTreadleTargeting,
			render: func(engine string) (string, error) {
				return treadleengine.RenderTargetingPrompt(fx.env.StencilsDir, fx.env.ParentName, engine, 2, "", path("seed.md"))
			},
		},
		{
			function:   "internal/websterengine#FixPlanSpawnOrAttach",
			role:       "plan-fixer",
			configRole: agentconfig.RoleWebster,
			render: func(engine string) (string, error) {
				prompt, err := websterengine.RenderPlanFixPrompt(path("conflict.json"), path("reply.md"), fx.env.Location.WorktreePath(),
					path("plan"), fx.env.StencilsDir, engine, fx.env.SpecsDir, "", fx.env.ParentName)
				return string(prompt), err
			},
		},
		{
			function:       "internal/websterengine#recoverSpawn",
			role:           string(websterengine.RoleRecovery),
			configRole:     agentconfig.RoleWebster,
			languageSkills: true,
			render: func(engine string) (string, error) {
				worktree := fx.env.Location.WorktreePath()
				prompt, err := websterengine.RenderRecoveryPrompt(standInBatch(), "- stand-in card gate", "- stand-in batch gate", "", "", "",
					path("report.yaml"), worktree, path("plan"), worktree, fx.env.StencilsDir, engine, fx.env.SpecsDir, "", nil, nil, 1, "",
					fx.env.ParentName, false)
				return string(prompt), err
			},
		},
		{
			function:       "internal/websterengine#Run",
			role:           websterengine.MerriamStrandRole,
			configRole:     agentconfig.RoleWebster,
			languageSkills: true,
			forks:          true,
			requires:       []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake},
			render: func(engine string) (string, error) {
				worktree := fx.env.Location.WorktreePath()
				prompt, err := websterengine.RenderMasterPrompt([]batcher.Batch{standInBatch()}, nil, path("outcome.yaml"), path("summary.md"),
					path("verify-fix.md"), path("plan"), 1, worktree, worktree, fx.env.StencilsDir, engine, nil, nil, "", fx.env.ParentName)
				return string(prompt), err
			},
		},
		{
			function:    "internal/samplerengine#SessionSpec",
			role:        samplerengine.Role,
			configRole:  agentconfig.RoleSampler,
			interactive: true,
			denyPublish: true,
			render: func(engine string) (string, error) {
				return samplerengine.RenderSessionPrompt(samplerengine.SessionInputs{
					StencilsDir: fx.env.StencilsDir, ParentName: fx.env.ParentName, Slug: fx.env.Slug,
					WorktreeRoot: fx.env.Location.WorktreePath(), DecisionRecordPath: path("decision-record.md"),
				}, engine)
			},
		},
		{
			function:       "internal/landingshed#PRReview.sessionSpec",
			role:           "pr-reviewer",
			configRole:     agentconfig.RolePRReviewer,
			languageSkills: true,
			interactive:    true,
			denyPublish:    true,
			render: func(engine string) (string, error) {
				return landingshed.RenderPRReviewPrompt(landingshed.Deps{
					StencilsDir: fx.env.StencilsDir, ParentName: fx.env.ParentName, Slug: fx.env.Slug,
					WorktreeRoot: fx.env.Location.WorktreePath(), TaskBranch: standInBranch, ParentBranch: standInParentBranch,
					DescriptionPath: path("description.md"),
				}, "https://example.invalid/pull/1", engine)
			},
		},
		{
			function:   "internal/loomcli#driverSpec",
			role:       "driver",
			configRole: agentconfig.RoleDriver,
			forks:      true,
			requires:   []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake},
			render: func(engine string) (string, error) {
				return loomengine.RenderDriverPrompt(fx.env.StencilsDir, fx.env.ParentName, "stand-in", path("drive-report.md"), false, engine)
			},
		},
		{
			function:   "internal/dobbyengine#TidySpec",
			role:       dobbyengine.BoardTidyRole,
			configRole: agentconfig.RoleBoardTidy,
			render: func(engine string) (string, error) {
				return dobbyengine.TidyPrompt(fx.env.StencilsDir, engine, dobbyengine.TidyPromptInput{
					Landed: []string{fx.env.Slug}, ReportPath: path("tidy.md"), Parent: fx.env.ParentName,
				})
			},
		},
		{
			function:       "internal/mergeresolve#buildConflictSpec",
			role:           mergeresolve.ConflictRole,
			configRole:     agentconfig.RoleConflictResolver,
			languageSkills: true,
			render: func(engine string) (string, error) {
				deps := mergeresolve.Deps{StencilsDir: fx.env.StencilsDir, ParentName: fx.env.ParentName}
				return mergeresolve.RenderConflictPrompt(deps, []string{"standin.go"}, path("conflict.md"), engine)
			},
		},
		{
			function:   "internal/shedarbiter#Spec",
			role:       loomengine.ArbiterRole,
			configRole: agentconfig.RoleArbiter,
			render: func(engine string) (string, error) {
				return shedarbiter.Prompt(fx.env.StencilsDir, engine, shedarbiter.PromptInput{
					RunID: "stand-in", Slug: fx.env.Slug, Worktree: fx.env.Location.WorktreePath(),
					EnvelopePath: path("envelope.json"), VerdictPath: path("verdict.yaml"),
				})
			},
		},
		{
			function:       "internal/weaverengine#attemptSpec",
			role:           weaverengine.BatchStrandRole,
			configRole:     agentconfig.RoleWebster,
			languageSkills: true,
			render: func(engine string) (string, error) {
				gate := gateslot.Config{
					Tiers: map[string]gateslot.Tier{"tier0": {About: "unit"}},
					Gates: map[string]gateslot.GateKey{
						"card":  {Tiers: []int{0}, Scope: "card"},
						"batch": {Tiers: []int{0}, Scope: "card"},
					},
				}
				prompt, err := weaverengine.RenderBatchPrompt(weaverengine.BatchPromptInputs{
					StencilsDir: fx.env.StencilsDir, Engine: engine, PromptsDir: path("prompts"), Label: "01-standin", Attempt: 1,
					Cards: standInBatch().Cards, PlanDirDisplay: "_lym/plan", Gate: gate, RepoRoot: fx.env.Location.WorktreePath(),
					DecisionRecordPath: path("decision-record.md"), JournalPath: path("journal.md"), ReportPath: path("report.yaml"),
					ParentName: fx.env.ParentName,
				})
				return string(prompt), err
			},
		},
		{
			function:   "internal/shedadapters#Bouncer.runSeedSpawn",
			role:       "bouncer-seed",
			configRole: agentconfig.RoleBouncerSeed,
			render: func(engine string) (string, error) {
				bouncer, err := standInBouncer(fx.env)
				if err != nil {
					return "", err
				}
				return bouncer.RenderSeedPrompt(engine, path("focus.md"))
			},
		},
		{
			function:   "internal/shedadapters#Bouncer.judgeCall",
			role:       "bouncer-judge",
			configRole: agentconfig.RoleBouncerJudge,
			render: func(engine string) (string, error) {
				bouncer, err := standInBouncer(fx.env)
				if err != nil {
					return "", err
				}
				return bouncer.RenderJudgePrompt(engine, 1)
			},
		},
		{
			function:       "internal/gatefixer#SpawnOrAttach",
			role:           gatefixer.RoleGateFixer,
			configRole:     agentconfig.RoleGateFixer,
			languageSkills: true,
			render: func(engine string) (string, error) {
				prompt, err := gatefixer.RenderPrompt(gatefixer.PromptInputs{
					StencilsDir: fx.env.StencilsDir, BodyStencil: "gatefix-body-card",
					BodyValues: map[string]string{
						"worktree_root": fx.env.Location.WorktreePath(), "card_ids": "1-standin", "gate_call": "the stand-in gate call",
					},
					ReportPath: path("gate-report.md"), ReplyPath: path("reply.md"), RepoRoot: fx.env.Location.WorktreePath(),
					ParentName: fx.env.ParentName, Engine: engine,
				})
				return string(prompt), err
			},
		},
		{
			function:   "internal/frictionengine#buildReflectionSpec",
			role:       "friction",
			configRole: agentconfig.RoleFriction,
			render: func(engine string) (string, error) {
				deps := frictionengine.Deps{
					StencilsDir: fx.env.StencilsDir, FrictionDir: path("friction"), TaskSlug: fx.env.Slug, ParentName: fx.env.ParentName,
				}
				return frictionengine.RenderReflectionPrompt(deps, []string{"note.md"}, path("reflection.md"), engine)
			},
		},
	}
}

// TestProducers_CodexManifestHoldsClaudes pins that no producer's Codex launch lacks a compared item of its Claude one.
// It sets CLAUDE_CONFIG_DIR, HOME and the process passage reader, so neither it nor its subtests run in parallel.
//
//lym:guard
func TestProducers_CodexManifestHoldsClaudes(t *testing.T) {
	tiergate.Require(t, 0)

	fx := newParityFixture(t)
	engines, err := shuttleengines.NewWithSeams(fx.cfg, fx.env.Dirs, shuttleengines.LaunchSeams{RunHook: UnrunHooks, SandboxProbe: ConfiguredSandbox})
	if err != nil {
		t.Fatalf("NewWithSeams() error: %v", err)
	}

	table := producers(fx)
	specs := make([]map[string]shuttleengine.Spec, len(table))
	for i, entry := range table {
		specs[i] = map[string]shuttleengine.Spec{}
		for _, engine := range engines.Names() {
			spec, err := entry.Specs(engine)
			if err != nil {
				t.Fatalf("producer %s: Specs(%q) error: %v", entry.Function, engine, err)
			}
			specs[i][engine] = spec
		}
	}
	fx.addSpecSkills(t, specs)

	for i, entry := range table {
		t.Run(entry.Function, func(t *testing.T) {
			manifests, err := PrepareEach(engines, specs[i], fx.cfg, fx.env.StencilsDir, t.TempDir())
			if err != nil {
				t.Fatalf("PrepareEach() error: %v", err)
			}
			for _, item := range Compare(engines, manifests) {
				t.Errorf("producer %s: the %s manifest lacks %s %q; way forward: %s",
					entry.Function, ComparedEngine, item.Channel, item.Key, missingItemWayForward)
			}
		})
	}
}
