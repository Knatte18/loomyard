// entries_burler.go implements the Constructors of the "BurlerReview" and "BurlerFix" registry rows.
// A segment's review and fix rows share its Bouncer row's run_subdir value, so the three write into one run directory.

package shedrecipe

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// hasFanName reports whether any entry of the fan list names a fan;
// a nil list and a list of "" entries name none.
func hasFanName(fans []string) bool {
	for _, fan := range fans {
		if fan != "" {
			return true
		}
	}
	return false
}

// seatEngine returns the engine choice launches on: the engine it names, else defaultEngine.
func seatEngine(choice shuttleengine.ModelChoice, defaultEngine string) string {
	if choice.Engine != "" {
		return choice.Engine
	}
	return defaultEngine
}

// namesPlan reports whether one of paths, relative to the anchor with forward slashes, is the plan directory.
func namesPlan(paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool { return path.Clean(p) == planparser.PlanDirRel() })
}

// reviewTargetSnapshot returns the target snapshot of a review segment.
// Its scope and paths are unset.
// Its overlay target paths resolve against the anchor path, the root the round's reviewers and fixer read them under.
// The id therefore hashes the files those agents edit, on a hub anchored to a subpath too.
// Its overlay copies live in the anchor's `.lym`, one directory per run_subdir.
func reviewTargetSnapshot(env Env, runSubdir string) shedadapters.TargetSnapshot {
	return shedadapters.TargetSnapshot{
		WorktreeRoot:  env.AnchorPath,
		CacheDir:      filepath.Join(env.AnchorPath, lymdirs.DotLymDirName, lymdirs.ReviewSnapshotDirName, runSubdir),
		SourceTreeID:  env.ReviewTreeID,
		SourceChanges: env.ReviewTreeChanges,
	}
}

// testsJudgedAttempts is how often a reviewer that approves without the tests is re-prompted before the round fails.
const testsJudgedAttempts = 3

// burlerReviewEntry is the Constructor for the "BurlerReview" registry row.
// It takes no "gates" key.
// The optional "stage_diff" key, set true, gives each spawned reviewer the task's committed diff from Env.CodeDiff,
// in per-package pieces.
// The optional "approval_needs_tests" key, set true, holds an approving review to Env.TestsJudged:
// it is accepted only when the tests of the committed tree are settled.
// Its producer records each round's target id, over the profile's fix scope and target paths.
// Its models, review key, assistant and parent seat come from its segment's settings.
// The fan lists come from the settings named by reviewer_fan_setting and fixer_fan_setting.
// A row that names a setting records its round's fans;
// a row that names none runs solo and records nothing.
// The optional bool key "harden_round", set true, wraps the producer in the campaign's round row.
// A profile whose fasit paths name the plan directory gets the rubric's with_plan branches;
// any other gets the rubric without them.
func burlerReviewEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	runSubdir, err := configString(cfg, "run_subdir", true)
	if err != nil {
		return nil, err
	}
	profileCfg, err := configMap(cfg, "profile", true)
	if err != nil {
		return nil, err
	}
	colorSegment, err := colorSegmentKey("BurlerReview", cfg)
	if err != nil {
		return nil, err
	}
	rolePrefix, err := rolePrefixKey("BurlerReview", cfg)
	if err != nil {
		return nil, err
	}
	stageDiff, err := configBool(cfg, "stage_diff", false)
	if err != nil {
		return nil, err
	}
	approvalNeedsTests, err := configBool(cfg, "approval_needs_tests", false)
	if err != nil {
		return nil, err
	}
	hardenRound, err := configBool(cfg, "harden_round", false)
	if err != nil {
		return nil, err
	}
	if err := configRejectUnknown(cfg, "run_subdir", "profile", "color_segment", "role_prefix", "reviewer_fan_setting", "fixer_fan_setting", "stage_diff", "approval_needs_tests", "harden_round"); err != nil {
		return nil, err
	}
	var approvalGate shuttleengine.GateSpec
	if approvalNeedsTests {
		if err := requireSeam("BurlerReview", "TestsJudged", env.TestsJudged); err != nil {
			return nil, err
		}
		approvalGate = shuttleengine.GateSpec{{Name: "tests-judged", Gate: loomshed.NewTestsJudgedGate(env.TestsJudged), Attempts: testsJudgedAttempts}}
	}
	if hardenRound {
		if err := requireHarden("BurlerReview", `config key "harden_round"`, env); err != nil {
			return nil, err
		}
	}
	var diff func() (string, error)
	if stageDiff {
		if err := requireSeam("BurlerReview", "CodeDiff", env.CodeDiff); err != nil {
			return nil, err
		}
		diff = env.CodeDiff
	}
	segment, err := rowSegment("BurlerReview", row, env)
	if err != nil {
		return nil, err
	}
	clusterList, _, clusterNamed, err := fanSetting("BurlerReview", row, cfg, "reviewer_fan_setting", env)
	if err != nil {
		return nil, err
	}
	fixList, _, fixNamed, err := fanSetting("BurlerReview", row, cfg, "fixer_fan_setting", env)
	if err != nil {
		return nil, err
	}

	runDir, err := burlerRunDir("BurlerReview", runSubdir, env)
	if err != nil {
		return nil, err
	}
	fasitCfg, err := configMap(profileCfg, "fasit", false)
	if err != nil {
		return nil, err
	}
	fasit, err := burlerRoundFileSet("BurlerReview", "fasit", fasitCfg)
	if err != nil {
		return nil, err
	}
	withPlan := namesPlan(fasit.Paths)
	notes, err := reviewRubricNotes(row, env, runDir, withPlan)
	if err != nil {
		return nil, err
	}
	firstReview, _ := segment.Models.Pick(1)
	profile, err := burlerRoundProfile(profileCfg, env.StencilsDir, seatEngine(firstReview, env.DefaultEngine), env.SpecsDir, notes)
	if err != nil {
		return nil, err
	}
	rubricStencil, err := configString(profileCfg, "rubric_stencil", true)
	if err != nil {
		return nil, err
	}
	rubric := func(review shuttleengine.ModelChoice) (string, error) {
		roundNotes, err := reviewRubricNotes(row, env, runDir, withPlan)
		if err != nil {
			return "", err
		}
		return shedadapters.ReadRubric(env.StencilsDir, seatEngine(review, env.DefaultEngine), rubricStencil, env.SpecsDir, roundNotes)
	}
	profile.Segment = colorSegment
	profile.RolePrefix = rolePrefix

	var fans *shedadapters.RoundFans
	if clusterNamed || fixNamed {
		fans = &shedadapters.RoundFans{Review: clusterList, Fix: fixList}
	}

	snapshot := reviewTargetSnapshot(env, runSubdir)
	snapshot.Scope, snapshot.Paths = profile.FixScope, profile.Target.Paths
	opts := burlerengine.RunOpts{Timeout: env.ReviewTimeout, ReviewKey: segment.ReviewKey, Gate: approvalGate}
	halfDeps := shedadapters.BurlerHalfDeps{Runner: env.Burler, Models: segment.Models, Fans: fans, Assist: segment.Assist, Parent: segment.Parent, GateFindingsPath: env.gateFindingsPath(row.Name), Snapshot: &snapshot, DecisionRecordPath: env.DecisionRecordPath, HardenerRound: hardenRound, Diff: diff, Rubric: rubric}
	// Only the plan segment's review answers to the plan amendment record.
	if row.Name == loomshed.NamePlanBurlerReview {
		halfDeps.AmendmentTitles = amendmentTitlesAt(env.AmendmentPath)
	}
	producer, err := shedadapters.NewBurlerReviewProducer(row.Name, halfDeps, profile, opts, runDir, env.Now)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: BurlerReview: %w", err)
	}
	if hardenRound {
		return env.Harden.WrapRow(producer, row.Name, hardenshed.RowReview, runDir), nil
	}
	return producer, nil
}

// amendmentTitlesAt returns a reader of the pending amending decision titles the plan amendment record at path lists.
// An empty path gives a nil reader, which reads none.
func amendmentTitlesAt(path string) func() ([]string, error) {
	if path == "" {
		return nil
	}
	return func() ([]string, error) {
		record, _, err := loomshed.ReadAmendment(path)
		return record.Titles, err
	}
}

// reviewRubricNotes gathers the notes that fill a review row's rubric stencil from env and the run directory's records.
// withPlan says the row's answer key holds a plan.
func reviewRubricNotes(row RowIdentity, env Env, runDir string, withPlan bool) (shedadapters.RubricNotes, error) {
	notes := shedadapters.RubricNotes{
		GateTiers: env.GateTiers,
		Amendment: shedadapters.AmendmentNote(runDir),
		WithPlan:  withPlan,
	}
	if env.RunRecord != nil {
		notes.RunRecord = env.RunRecord()
	}
	if env.ReviewBase != nil {
		base, err := env.ReviewBase()
		if err != nil {
			return shedadapters.RubricNotes{}, fmt.Errorf("shedrecipe: BurlerReview: row %q: read the review base: %w", row.Name, err)
		}
		notes.ReviewBase = base
	}
	return notes, nil
}

// burlerFixEntry is the Constructor for the "BurlerFix" registry row.
// The "gates" key selects its validator.
// With the "verify" gate, a round that changed code ends with a passing verify.
// The "verify" gate runs the hub's gate.yaml key named for the row in lower case.
// Its models and fix key come from its segment's settings.
// Setting "decisions_escalated" to true marks a segment whose Bouncer escalates the round's decision findings itself.
// The fixer is then given none, and the row posts no notice of its own.
// The row has no fan list of its own.
// A fixer fan reaches it through the review row's recorded round;
// its fixer_fan_setting key, when it names a setting, is cited as the fan's source and requires that recorded round.
func burlerFixEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	return newBurlerFixProducer(row, cfg, env, func() (shuttleengine.GateSpec, error) {
		return resolveRowGateSpec("BurlerFix", row.Name, cfg, env)
	}, burlerFixKeys)
}

// burlerFixKeys are the keys a BurlerFix row's config may carry.
var burlerFixKeys = []string{"run_subdir", "review_row", "profile", "gates", "color_segment", "role_prefix", "fixer_fan_setting", "decisions_escalated"}

// newBurlerFixProducer builds the producer of a BurlerFix row from cfg, with the gates resolveGate returns.
// keys are the only keys cfg may carry.
// A row with a "verify" gate runs the format step once it hands on a finished fix.
func newBurlerFixProducer(row RowIdentity, cfg Config, env Env, resolveGate func() (shuttleengine.GateSpec, error), keys []string) (shedengine.ShedProducer, error) {
	runSubdir, err := configString(cfg, "run_subdir", true)
	if err != nil {
		return nil, err
	}
	reviewRow, err := configString(cfg, "review_row", true)
	if err != nil {
		return nil, err
	}
	profileCfg, err := configMap(cfg, "profile", true)
	if err != nil {
		return nil, err
	}
	gate, err := resolveGate()
	if err != nil {
		return nil, err
	}
	colorSegment, err := colorSegmentKey("BurlerFix", cfg)
	if err != nil {
		return nil, err
	}
	rolePrefix, err := rolePrefixKey("BurlerFix", cfg)
	if err != nil {
		return nil, err
	}
	decisionsEscalated, err := configBool(cfg, "decisions_escalated", false)
	if err != nil {
		return nil, err
	}
	if err := configRejectUnknown(cfg, keys...); err != nil {
		return nil, err
	}
	segment, err := rowSegment("BurlerFix", row, env)
	if err != nil {
		return nil, err
	}
	_, fixFanRef, fixFanNamed, err := fanSetting("BurlerFix", row, cfg, "fixer_fan_setting", env)
	if err != nil {
		return nil, err
	}

	profile, err := burlerFixProfile(profileCfg)
	if err != nil {
		return nil, err
	}
	profile.Segment = colorSegment
	profile.RolePrefix = rolePrefix
	runDir, err := burlerRunDir("BurlerFix", runSubdir, env)
	if err != nil {
		return nil, err
	}
	opts := burlerengine.RunOpts{Timeout: env.ReviewTimeout, Gate: gate, FixKey: segment.FixKey}
	if fixFanNamed {
		opts.FixFanKey = fixFanRef.Text
	}
	deps := shedadapters.BurlerHalfDeps{Runner: env.Burler, Models: segment.Models, RequiresFans: fixFanNamed, GateFindingsPath: env.gateFindingsPath(row.Name), NotifyParent: env.NotifyParent, DecisionsEscalated: decisionsEscalated, GotoVerb: env.GotoVerb, ResumeVerb: env.Resume}
	producer, err := shedadapters.NewBurlerFixProducer(row.Name, reviewRow, deps, profile, opts, runDir, env.Now)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: BurlerFix: %w", err)
	}
	if verifiesCode(gate) {
		return formatWhenFixed(producer, row, env), nil
	}
	return producer, nil
}

// burlerRunDir checks the Env fields a burler half row reads,
// and creates and returns the run directory runSubdir names under env.RunRoot.
// A segment's Bouncer, review and fix rows share one run_subdir value, which puts all three in one directory.
func burlerRunDir(entry, runSubdir string, env Env) (string, error) {
	if err := requireAbsRoot(entry, "RunRoot", env.RunRoot); err != nil {
		return "", err
	}
	if err := requireSeam(entry, "Burler", env.Burler); err != nil {
		return "", err
	}
	runDir, err := resolveUnderRoot(entry, "run_subdir", env.RunRoot, runSubdir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return "", fmt.Errorf("shedrecipe: %s: create run dir %q: %w", entry, runDir, err)
	}
	return runDir, nil
}

// burlerRoundFileSet maps the target or fasit sub-map of a profile onto a burlerengine.FileSet.
// It recognises exactly paths and instructions.
//
// entry and field qualify every error it returns.
func burlerRoundFileSet(entry, field string, cfg Config) (burlerengine.FileSet, error) {
	qualify := func(err error) error {
		return fmt.Errorf("shedrecipe: %s: config key %q: %w", entry, field, err)
	}

	paths, err := configStringSlice(cfg, "paths", false)
	if err != nil {
		return burlerengine.FileSet{}, qualify(err)
	}
	instructions, err := configString(cfg, "instructions", false)
	if err != nil {
		return burlerengine.FileSet{}, qualify(err)
	}
	if err := configRejectUnknown(cfg, "paths", "instructions"); err != nil {
		return burlerengine.FileSet{}, qualify(err)
	}
	return burlerengine.FileSet{Paths: paths, Instructions: instructions}, nil
}

// burlerRoundProfile maps cfg's profile map onto a burlerengine.Profile.
// It recognises target, fasit, rubric_stencil, fix-scope, tool-use and language-skills.
// Each but rubric_stencil is optional here.
//
// Every key except rubric_stencil is spelled in kebab-case as in a burler profile file, on purpose,
// so a human who has written such a file reads a recipe row without a second vocabulary.
// review-path, fixer-report-path, prior-reviews, prior-fixer-reports and cluster-exclude are left out on purpose:
// every review round overwrites those profile fields,
// so a recipe author who set one would set a value that is discarded.
//
// rubric_stencil names a rubric stencil, whose text filled with specs_dir and the notes is the profile's rubric.
// That text is the template's rubric: a review row refills the stencil at each round.
// The rubric stencil is read for engine, the engine the first round's reviewer runs on.
//
// Do not check the profile's inner required fields here: the engine's own validation does,
// and a second copy of those checks would drift from it.
func burlerRoundProfile(cfg Config, stencilsDir, engine, specsDir string, notes shedadapters.RubricNotes) (burlerengine.Profile, error) {
	targetCfg, err := configMap(cfg, "target", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	fasitCfg, err := configMap(cfg, "fasit", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	rubricStencil, err := configString(cfg, "rubric_stencil", true)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	fixScope, err := configString(cfg, "fix-scope", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	toolUse, err := configBool(cfg, "tool-use", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	languageSkills, err := configBool(cfg, "language-skills", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	if err := configRejectUnknown(cfg, "target", "fasit", "rubric_stencil", "fix-scope", "tool-use", "language-skills"); err != nil {
		return burlerengine.Profile{}, err
	}

	if err := requireAbsRoot("BurlerReview", "StencilsDir", stencilsDir); err != nil {
		return burlerengine.Profile{}, err
	}
	if err := requireAbsRoot("BurlerReview", "SpecsDir", specsDir); err != nil {
		return burlerengine.Profile{}, err
	}
	rubric, err := shedadapters.ReadRubric(stencilsDir, engine, rubricStencil, specsDir, notes)
	if err != nil {
		return burlerengine.Profile{}, fmt.Errorf("shedrecipe: BurlerReview: rubric_stencil %q: %w", rubricStencil, err)
	}

	target, err := burlerRoundFileSet("BurlerReview", "target", targetCfg)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	fasit, err := burlerRoundFileSet("BurlerReview", "fasit", fasitCfg)
	if err != nil {
		return burlerengine.Profile{}, err
	}

	// profile.target.paths and profile.fasit.paths are the one exception to the relative-Config-path rule:
	// they pass through relative and unjoined, and an absolute path there is not rejected here.
	// Do not join them here: they are resolved later against the told worktree root, where each entry must exist,
	// so joining would resolve them twice, or hand that later step an absolute path it did not resolve itself.

	return burlerengine.Profile{
		Target:         target,
		Fasit:          fasit,
		Rubric:         rubric,
		FixScope:       burlerengine.FixScope(fixScope),
		ToolUse:        toolUse,
		LanguageSkills: languageSkills,
	}, nil
}

// burlerFixProfile maps cfg's profile map onto the burlerengine.Profile of a fix row.
// It recognises target, fix-scope and language-skills, each optional here.
// The fixer holds no fasit, rubric, cluster fan or fix fan.
// Its target.paths stay relative and unjoined, to be resolved against the told worktree root.
func burlerFixProfile(cfg Config) (burlerengine.Profile, error) {
	targetCfg, err := configMap(cfg, "target", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	fixScope, err := configString(cfg, "fix-scope", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	languageSkills, err := configBool(cfg, "language-skills", false)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	if err := configRejectUnknown(cfg, "target", "fix-scope", "language-skills"); err != nil {
		return burlerengine.Profile{}, err
	}
	target, err := burlerRoundFileSet("BurlerFix", "target", targetCfg)
	if err != nil {
		return burlerengine.Profile{}, err
	}
	return burlerengine.Profile{Target: target, FixScope: burlerengine.FixScope(fixScope), LanguageSkills: languageSkills}, nil
}

// colorSegmentKey reads the optional color_segment key of cfg as the segment that colors a row's sessions.
// An absent key returns the empty segment, which keeps the review color.
func colorSegmentKey(entry string, cfg Config) (segmentcolor.Segment, error) {
	raw, err := configString(cfg, "color_segment", false)
	if err != nil || raw == "" {
		return "", err
	}
	segment, err := parseSegment(entry, raw)
	if err != nil {
		return "", fmt.Errorf("%w; read from config key %q", err, "color_segment")
	}
	return segment, nil
}

// parseSegment returns raw as a loom segment.
func parseSegment(entry, raw string) (segmentcolor.Segment, error) {
	segment := segmentcolor.Segment(raw)
	if !slices.Contains(segmentcolor.Segments(), segment) {
		return "", fmt.Errorf("shedrecipe: %s: config key %q value %q is not one of %v", entry, "segment", raw, segmentcolor.Segments())
	}
	return segment, nil
}
