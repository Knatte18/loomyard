// seattables.go lists the production seat-table builders and the stand-in inputs each one is run on.

package shuttleparity

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/partsparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The stand-ins for the names a run's own inputs carry.
const (
	standInBranch       = "stand-in-task"
	standInParentBranch = "stand-in-parent"
	standInCommit       = "stand-in-commit"
	standInPart         = "standin"
	standInModel        = "stand-in"
)

// standInParts is a parts file holding one part.
const standInParts = "# Parts: stand-in\n\n" +
	"## Split note\n\nOne part.\n\n" +
	"## Part: " + standInPart + "\n\n" +
	"- Decisions: D1\n" +
	"- Takes in: nothing.\n" +
	"- Delivers: nothing.\n" +
	"- Area:\n" +
	"  - `internal/standin`\n"

// seatTables is the seat catalog: one entry per production seat-table builder.
var seatTables = []seatTable{
	{
		Builder: "internal/darnengine#DarnTable",
		Holders: []string{"internal/darnengine#DarnTable"},
		Build:   buildDarnTables,
	},
	{
		Builder: "internal/landingshed#DescribeTable",
		Holders: []string{"internal/landingshed#describeSessionTable"},
		Build:   buildDescribeTables,
	},
	{
		Builder: "internal/landingshed#FixerTable",
		Holders: []string{"internal/landingshed#FixerTable"},
		Build:   buildFixerTables,
	},
	{
		Builder: "internal/landingshed#FixReviewSeatTable",
		Holders: []string{"internal/landingshed#fixReviewTable"},
		Build:   buildFixReviewTables,
	},
	{
		Builder: "internal/driftengine#ExpectTable",
		Holders: []string{"internal/driftengine#ExpectTable"},
		Build:   buildExpectTables,
	},
	{
		Builder: "internal/driftengine#JudgeTable",
		Holders: []string{"internal/driftengine#JudgeTable"},
		Build:   buildJudgeTables,
	},
	{
		Builder: "internal/loomengine#PartsTable",
		Holders: []string{"internal/loomengine#PartsTable"},
		Build:   buildPartsTables,
	},
	{
		Builder: "internal/loomengine#PlanTable",
		Holders: []string{"internal/loomengine#PlanTable"},
		Build:   buildPlanTables,
	},
	{
		Builder: "internal/loomengine#PartsPlanTable",
		Holders: []string{"internal/loomengine#PartsPlanTable"},
		Build:   buildPartsPlanTables,
	},
	{
		Builder: "internal/loomengine#DiscussionTable",
		Holders: []string{"internal/loomengine#DiscussionTable"},
		Build:   buildDiscussionTables,
	},
	{
		Builder: "internal/loomengine#RaddleTable",
		Holders: []string{"internal/loomengine#RaddleTable"},
		Build:   buildRaddleTables,
	},
	{
		Builder: "internal/burlerengine#Engine.SeatTables",
		Holders: []string{
			"internal/burlerengine#Profile.reviewTable",
			"internal/burlerengine#Profile.fixTable",
			"internal/burlerengine#Engine.assistSeat",
		},
		Build: buildBurlerTables,
	},
}

// oneTable returns table as a builder's only table, or err.
func oneTable(table seatengine.Table, err error) ([]seatengine.Table, error) {
	if err != nil {
		return nil, err
	}
	return []seatengine.Table{table}, nil
}

// standInPath returns the path of the stand-in file named name.
func standInPath(env SeatEnv, name string) string {
	return filepath.Join(env.Dir, name)
}

// writeStandIn writes content as the stand-in file at path, making its directory.
func writeStandIn(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write the stand-in %s: %w", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write the stand-in %s: %w", path, err)
	}
	return nil
}

// languageSkills returns the hub's language skills.
func languageSkills(env SeatEnv) ([]string, error) {
	language, err := languageconfig.Load(env.Dirs)
	if err != nil {
		return nil, err
	}
	return language.Skills, nil
}

// loomConfig returns loom's config with the tapestry keys laid over it, as a plan run reads them.
func loomConfig(env SeatEnv) (loomengine.Config, error) {
	cfg, err := loomengine.LoadConfig(env.Dirs, "loom")
	if err != nil {
		return loomengine.Config{}, err
	}
	tapestry, err := loomengine.LoadTapestryConfig(env.Dirs, "tapestry")
	if err != nil {
		return loomengine.Config{}, err
	}
	return cfg.WithTapestry(tapestry), nil
}

// gateTiers returns the hub's rendered tier lines, or "none" when no tier is declared.
func gateTiers(env SeatEnv) (string, error) {
	cfg, err := gateslot.LoadConfig(env.Dirs)
	if errors.Is(err, gateslot.ErrConfigAbsent) {
		return "none", nil
	}
	if err != nil {
		return "", err
	}
	return cfg.TiersValue(), nil
}

func buildDarnTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := darnengine.LoadConfig(env.Dirs, "darn")
	if err != nil {
		return nil, err
	}
	loom, err := loomConfig(env)
	if err != nil {
		return nil, err
	}
	skills, err := languageSkills(env)
	if err != nil {
		return nil, err
	}
	return oneTable(darnengine.DarnTable(darnengine.DarnInputs{
		StencilsDir:             env.StencilsDir,
		SpecsDir:                env.SpecsDir,
		WorktreeRoot:            env.Location.WorktreePath(),
		Slug:                    env.Slug,
		DescriptionPath:         standInPath(env, "description.md"),
		DecisionRecordPath:      standInPath(env, "decision-record.md"),
		StopMarkerPath:          standInPath(env, "stop"),
		ConditionStopMarkerPath: standInPath(env, "condition-stop"),
		LanguageSkills:          skills,
		SubagentModel:           loom.SubagentModel,
	}, cfg, env.Registry))
}

func buildDescribeTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := landingshed.LoadConfig(env.Dirs, "landing")
	if err != nil {
		return nil, err
	}
	record := standInPath(env, "decision-record.md")
	if err := writeStandIn(record, "# Stand-in decision record\n"); err != nil {
		return nil, err
	}
	return oneTable(landingshed.DescribeTable(landingshed.DescribeInputs{
		StencilsDir:        env.StencilsDir,
		DecisionRecordPath: record,
		DescriptionPath:    standInPath(env, "description.md"),
		TaskBranch:         standInBranch,
		ParentBranch:       standInParentBranch,
		MergeBase:          standInCommit,
		Slug:               env.Slug,
	}, cfg, env.Registry))
}

func buildFixerTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := landingshed.LoadConfig(env.Dirs, "landing")
	if err != nil {
		return nil, err
	}
	skills, err := languageSkills(env)
	if err != nil {
		return nil, err
	}
	return oneTable(landingshed.FixerTable(landingshed.FixerInputs{
		StencilsDir:        env.StencilsDir,
		Mode:               landingshed.FixerModeParentAlign,
		DecisionRecordPath: standInPath(env, "decision-record.md"),
		MergeRecordPath:    standInPath(env, "merge-record.json"),
		AlignedTip:         standInCommit,
		MergedTip:          standInCommit,
		ReportPath:         standInPath(env, "fixer-report.md"),
		TaskBranch:         standInBranch,
		ParentBranch:       standInParentBranch,
		Slug:               env.Slug,
		LanguageSkills:     skills,
	}, cfg, env.Registry))
}

func buildFixReviewTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := landingshed.LoadConfig(env.Dirs, "landing")
	if err != nil {
		return nil, err
	}
	skills, err := languageSkills(env)
	if err != nil {
		return nil, err
	}
	return oneTable(landingshed.FixReviewSeatTable(env.StencilsDir, cfg, env.Registry, skills))
}

func buildExpectTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := driftengine.LoadConfig(env.Dirs)
	if err != nil {
		return nil, err
	}
	return oneTable(driftengine.ExpectTable(driftengine.ExpectInputs{
		Subject:            driftengine.SubjectDecisionRecord,
		Slug:               env.Slug,
		DecisionRecordPath: standInPath(env, "decision-record.md"),
		BaselineDir:        standInPath(env, "baseline"),
		ListingPath:        standInPath(env, "listing.json"),
		ExpectedPath:       standInPath(env, "expected.yaml"),
		DiffMode:           cfg.Diff,
	}, cfg, env.Registry))
}

func buildJudgeTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := driftengine.LoadConfig(env.Dirs)
	if err != nil {
		return nil, err
	}
	return oneTable(driftengine.JudgeTable(driftengine.JudgeInputs{
		Subject:            driftengine.SubjectDecisionRecord,
		Slug:               env.Slug,
		DecisionRecordPath: standInPath(env, "decision-record.md"),
		RequestPath:        standInPath(env, "judge-request.json"),
		JudgementPath:      standInPath(env, "judgement.yaml"),
	}, cfg, env.Registry))
}

func buildPartsTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := loomConfig(env)
	if err != nil {
		return nil, err
	}
	return oneTable(loomengine.PartsTable(env.Location, env.StencilsDir, env.SpecsDir, cfg, env.Registry))
}

func buildPlanTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := loomConfig(env)
	if err != nil {
		return nil, err
	}
	tiers, err := gateTiers(env)
	if err != nil {
		return nil, err
	}
	return oneTable(loomengine.PlanTable(env.Location, env.Dirs, env.StencilsDir, env.SpecsDir, cfg, env.Registry, tiers, false))
}

// buildPartsPlanTables builds the table over a location under env.Dir.
// The builder reads the parts file at its location, and the worktree's own parts file is a run's input.
func buildPartsPlanTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := loomConfig(env)
	if err != nil {
		return nil, err
	}
	tiers, err := gateTiers(env)
	if err != nil {
		return nil, err
	}
	shuttle, err := shuttleengine.LoadConfig(env.Dirs, "shuttle")
	if err != nil {
		return nil, err
	}
	standIn, err := lymcwd.NamedWorktree(env.Dir, "parts-plan")
	if err != nil {
		return nil, err
	}
	if err := writeStandIn(partsparser.File(standIn.AnchorPath()), standInParts); err != nil {
		return nil, err
	}
	return oneTable(loomengine.PartsPlanTable(standIn, env.StencilsDir, env.SpecsDir, cfg, env.Registry, tiers,
		time.Duration(shuttle.RunTimeoutMin)*time.Minute,
		func(string) (shuttleengine.GateSpec, error) { return nil, nil },
		func(string) func(shuttleengine.Result) error { return nil },
		func(part string) string { return standInPath(env, part+"-findings.md") }))
}

func buildDiscussionTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := loomConfig(env)
	if err != nil {
		return nil, err
	}
	return oneTable(loomengine.DiscussionTable(env.Location, env.Dirs, env.StencilsDir, env.SpecsDir, cfg, env.Registry, env.Slug, false))
}

func buildRaddleTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := loomConfig(env)
	if err != nil {
		return nil, err
	}
	return oneTable(loomengine.RaddleTable(env.Location, env.StencilsDir, env.SpecsDir, cfg, env.Registry, env.Slug, loomengine.RaddleModeAuto, ""))
}

// buildBurlerTables builds the review and fix tables of a solo round and of a fanned one, each with an assistant,
// so the catalog holds the forking and the assistant seats.
func buildBurlerTables(env SeatEnv) ([]seatengine.Table, error) {
	cfg, err := lenses.Load(env.Dirs)
	if err != nil {
		return nil, err
	}
	fans := slices.Sorted(maps.Keys(cfg.Fans))
	if len(fans) == 0 {
		return nil, errors.New("lenses.yaml defines no fan for the fanned round")
	}
	fan := fans[0]
	skills, err := languageSkills(env)
	if err != nil {
		return nil, err
	}
	engine := burlerengine.New(nil, burlerengine.Geometry{
		WorktreeRoot: env.Location.AnchorPath(),
		AnchorPath:   env.Location.AnchorPath(),
		RepoRoot:     env.Location.WorktreePath(),
		ParentName:   env.ParentName,
		Shortname:    env.Shortname,
		Slug:         env.Slug,
		SpecsDir:     env.SpecsDir,
	}, cfg, env.StencilsDir, "", skills)

	profile := func(prefix string) burlerengine.Profile {
		return burlerengine.Profile{
			RolePrefix:      prefix,
			LanguageSkills:  true,
			ReviewPath:      standInPath(env, prefix+"-review.md"),
			FixerReportPath: standInPath(env, prefix+"-fixer-report.md"),
		}
	}
	opts := burlerengine.RunOpts{Assist: shuttleengine.ModelChoice{Model: standInModel}}
	solo := engine.SeatTables(profile("solo"), opts)

	fanned := profile("fanned")
	fanned.ClusterFan, fanned.FixFan, opts.AssistFan = fan, fan, fan
	return append(solo, engine.SeatTables(fanned, opts)...), nil
}
