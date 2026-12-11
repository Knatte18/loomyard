// entries_bouncer.go implements bouncerEntry, the Constructor for the "Bouncer" registry row.
// It is the segment's entry point: it joins and creates the run directory the segment's review and fix rows use.

package shedrecipe

import (
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ApproveSeamKey is the Bouncer config key naming the approval its row's Done records.
// A reader of a recipe's rows tells the plan's and the Discussion's approval rows by its values.
const ApproveSeamKey = "approve_seam"

// The values of a Bouncer row's approve_seam.
const (
	// ApproveSeamPlan marks the row whose Done approves the plan.
	ApproveSeamPlan = "plan"
	// ApproveSeamDiscussion marks the row whose Done approves the Discussion.
	ApproveSeamDiscussion = "discussion"
)

// rolePrefixKey reads the optional role_prefix key of cfg as the role prefix of a Bouncer or Burler row's sessions.
// An absent key gives "".
// A present value that agentname.ValidateRole rejects is refused.
// The error names the entry, the key, the value and the way forward.
func rolePrefixKey(entry string, cfg Config) (string, error) {
	prefix, err := configString(cfg, "role_prefix", false)
	if err != nil || prefix == "" {
		return "", err
	}
	if err := agentname.ValidateRole(prefix); err != nil {
		return "", fmt.Errorf("shedrecipe: %s: config key %q value %q is not a valid role prefix: %w; way forward: set a lowercase [a-z][a-z0-9-]* prefix such as %q", entry, "role_prefix", prefix, err, "plan")
	}
	return prefix, nil
}

// bouncerEntry is the Constructor for the "Bouncer" registry row.
// It validates cfg and env, and it creates the run directory the segment's rows share.
// It resolves each seam key to the Env closure it names, and an absent key leaves that closure unset.
// It returns shedadapters.NewBouncer(cfg).
// The optional key "seed_stencil" names the seed pass's template in place of the shared one.
// The optional bool key "harden_round", set true, refuses a nil Env.Harden.
// It then fills the Bouncer's seed brief, round facts, live-red and halt seams from the campaign.
// Its commit_seam value "harden" requires Env.Harden and commits through the campaign's final ledger archive.
func bouncerEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	runSubdir, err := configString(cfg, "run_subdir", true)
	if err != nil {
		return nil, err
	}
	artifactPaths, err := configStringSlice(cfg, "artifact_paths", true)
	if err != nil {
		return nil, err
	}
	rubricStencil, err := configString(cfg, "rubric_stencil", true)
	if err != nil {
		return nil, err
	}
	seedStencil, err := configString(cfg, "seed_stencil", false)
	if err != nil {
		return nil, err
	}
	commitSeam, err := configString(cfg, "commit_seam", false)
	if err != nil {
		return nil, err
	}
	approveSeam, err := configString(cfg, ApproveSeamKey, false)
	if err != nil {
		return nil, err
	}
	skipSeam, err := configString(cfg, "skip_seam", false)
	if err != nil {
		return nil, err
	}
	carryOverSegment, err := configString(cfg, "carry_over", false)
	if err != nil {
		return nil, err
	}
	subjectKind, err := configString(cfg, "subject", false)
	if err != nil {
		return nil, err
	}
	clusterExcludes, err := configBool(cfg, "cluster_excludes", false)
	if err != nil {
		return nil, err
	}
	blockingEscalates, err := configBool(cfg, "blocking_escalates", false)
	if err != nil {
		return nil, err
	}
	escalateDecisions, err := configBool(cfg, "escalate_decisions", false)
	if err != nil {
		return nil, err
	}
	scopeClosed, err := configBool(cfg, "scope_closed", false)
	if err != nil {
		return nil, err
	}
	zeroRounds, err := configBool(cfg, "zero_rounds", false)
	if err != nil {
		return nil, err
	}
	hardenRound, err := configBool(cfg, "harden_round", false)
	if err != nil {
		return nil, err
	}
	colorSegment, err := colorSegmentKey("Bouncer", cfg)
	if err != nil {
		return nil, err
	}
	// A recipe cannot set "report_name": BouncerConfig.ReportName is pinned in the literal below.
	// A "report_name" entry in cfg is therefore rejected as unrecognised, not silently ignored.
	// Likewise "model", "effort" and "version" are rejected:
	// a Bouncer pass's model comes from the segment's Bouncer pair alone.
	rolePrefix, err := rolePrefixKey("Bouncer", cfg)
	if err != nil {
		return nil, err
	}
	if err := configRejectUnknown(cfg, "run_subdir", "artifact_paths", "rubric_stencil", "seed_stencil", "commit_seam", ApproveSeamKey, "skip_seam", "carry_over", "subject", "cluster_excludes", "blocking_escalates", "escalate_decisions", "scope_closed", "zero_rounds", "color_segment", "role_prefix", "reviewer_fan_setting", "auto_accept_setting", "harden_round"); err != nil {
		return nil, err
	}
	if hardenRound {
		if err := requireHarden("Bouncer", `config key "harden_round"`, env); err != nil {
			return nil, err
		}
	}
	segment, err := rowSegment("Bouncer", row, env)
	if err != nil {
		return nil, err
	}
	// A setting naming a fan makes the judge decide per round from the usage record;
	// a row without one keeps its cluster_excludes key.
	fans, _, _, err := fanSetting("Bouncer", row, cfg, "reviewer_fan_setting", env)
	if err != nil {
		return nil, err
	}
	var clusterFans []string
	if hasFanName(fans) {
		clusterFans = fans
	}
	autoAccept, err := boolSetting("Bouncer", row, cfg, "auto_accept_setting", env)
	if err != nil {
		return nil, err
	}

	// commit_seam and approve_seam are independent optional keys.
	// commit_seam picks which of Env's two commit closures fills BouncerConfig.Commit.
	// approve_seam picks env.ApprovePlan or env.ApproveDiscussion for BouncerConfig.Approve.
	// An absent key leaves the closure nil: having no seam is legitimate, not an error.
	// A present key is guarded by requireSeam rather than assigned directly.
	// Without that guard, a nil Env closure would silently leave the closure nil with no error.
	var commit func() error
	commitsHardenLedger := false
	switch commitSeam {
	case "":
		// No seam configured; commit stays nil.
	case "plan":
		if err := requireSeam("Bouncer", "CommitPlan", env.CommitPlan); err != nil {
			return nil, err
		}
		commit = env.CommitPlan
	case "discussion":
		if err := requireSeam("Bouncer", "CommitDiscussion", env.CommitDiscussion); err != nil {
			return nil, err
		}
		commit = env.CommitDiscussion
	case "harden":
		// The commit closure names the run directory, so it is built once that directory is resolved below.
		if err := requireHarden("Bouncer", `commit_seam "harden"`, env); err != nil {
			return nil, err
		}
		commitsHardenLedger = true
	default:
		return nil, fmt.Errorf("shedrecipe: Bouncer: config key %q must be %q, %q or %q, got %q", "commit_seam", "plan", "discussion", "harden", commitSeam)
	}

	// approve_seam accepts only the two approval closures on Env, env.ApprovePlan and env.ApproveDiscussion.
	// A present key is guarded by requireSeam, as commit_seam's is.
	var approve func() error
	switch approveSeam {
	case "":
		// No seam configured; approve stays nil.
	case ApproveSeamPlan:
		if err := requireSeam("Bouncer", "ApprovePlan", env.ApprovePlan); err != nil {
			return nil, err
		}
		approve = env.ApprovePlan
	case ApproveSeamDiscussion:
		if err := requireSeam("Bouncer", "ApproveDiscussion", env.ApproveDiscussion); err != nil {
			return nil, err
		}
		approve = env.ApproveDiscussion
	default:
		return nil, fmt.Errorf("shedrecipe: Bouncer: config key %q must be %q or %q, got %q", ApproveSeamKey, ApproveSeamPlan, ApproveSeamDiscussion, approveSeam)
	}

	// skip_seam accepts "rework-exempt", which names env.SkipPlanReview.
	// An absent key leaves BouncerConfig.Skip nil.
	// A present key is guarded by requireSeam, so a nil Env closure never silently disables the skip.
	var skip func() (bool, error)
	switch skipSeam {
	case "":
		// No seam configured; skip stays nil.
	case "rework-exempt":
		if err := requireSeam("Bouncer", "SkipPlanReview", env.SkipPlanReview); err != nil {
			return nil, err
		}
		skip = env.SkipPlanReview
	default:
		return nil, fmt.Errorf("shedrecipe: Bouncer: config key %q must be %q, got %q", "skip_seam", "rework-exempt", skipSeam)
	}
	// A zero-round Bouncer skips over any named skip seam,
	// so it settles approved through its approve and commit seams with no review.
	if zeroRounds {
		skip = func() (bool, error) { return true, nil }
	}

	// carry_over names the segment the Bouncer files its carry-over entry under.
	// A present key selects env.CarryOver, guarded by requireSeam so a nil Env closure never silently drops the entry.
	// An absent key leaves BouncerConfig.CarryOver nil.
	var carryOver func(discussionparser.CarryOver) error
	if carryOverSegment != "" {
		if err := requireSeam("Bouncer", "CarryOver", env.CarryOver); err != nil {
			return nil, err
		}
		carryOver = env.CarryOver
	}

	if err := requireAbsRoot("Bouncer", "RunRoot", env.RunRoot); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("Bouncer", "AnchorPath", env.AnchorPath); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("Bouncer", "StencilsDir", env.StencilsDir); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("Bouncer", "SpecsDir", env.SpecsDir); err != nil {
		return nil, err
	}
	if err := requireSeam("Bouncer", "Shuttle", env.Shuttle); err != nil {
		return nil, err
	}
	if env.ReviewCirclingCheckpoint < 1 {
		return nil, fmt.Errorf("shedrecipe: Bouncer: Env.ReviewCirclingCheckpoint must be positive, got %d", env.ReviewCirclingCheckpoint)
	}

	runDir, err := resolveUnderRoot("Bouncer", "run_subdir", env.RunRoot, runSubdir)
	if err != nil {
		return nil, err
	}
	// The entry creates the joined run directory, not the caller or the round producer.
	// Bouncer.Call reaches shedadapters.ResolveRound first, which stats RunDir and fails when it is absent.
	// The Bouncer is the segment's entry point, so it runs before the review and fix producers.
	// Their idempotent os.MkdirAll would otherwise be what creates the directory.
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, fmt.Errorf("shedrecipe: Bouncer: create run dir %q: %w", runDir, err)
	}

	if commitsHardenLedger {
		commit = func() error { return env.Harden.ArchiveFinal(runDir) }
	}

	resolvedArtifactPaths := make([]string, len(artifactPaths))
	for i, p := range artifactPaths {
		resolved, err := resolveUnderRoot("Bouncer", "artifact_paths", env.AnchorPath, p)
		if err != nil {
			return nil, err
		}
		resolvedArtifactPaths[i] = resolved
	}

	// subject names the Env subject seams that tell the Bouncer what its segment judges.
	// An absent key tells the Bouncer no subject, which keeps it on the clear-and-reseed path.
	// A present key is guarded by requireSeam on every Env seam it selects.
	var (
		subject     func() (shedadapters.Subject, bool, error)
		mergeInOnly func(since string) (bool, error)
		settledBase func() (string, error)
	)
	switch subjectKind {
	case "":
		// No subject configured; the Bouncer keeps no record.
	case shedadapters.SubjectDocument:
		if err := requireSeam("Bouncer", "DocumentSubject", env.DocumentSubject); err != nil {
			return nil, err
		}
		if err := requireSeam("Bouncer", "RecordHead", env.RecordHead); err != nil {
			return nil, err
		}
		subject = func() (shedadapters.Subject, bool, error) { return env.DocumentSubject(resolvedArtifactPaths) }
		settledBase = env.RecordHead
	case shedadapters.SubjectCode:
		if err := requireSeam("Bouncer", "CodeSubject", env.CodeSubject); err != nil {
			return nil, err
		}
		if err := requireSeam("Bouncer", "MergeInOnly", env.MergeInOnly); err != nil {
			return nil, err
		}
		subject = env.CodeSubject
		mergeInOnly = env.MergeInOnly
	default:
		return nil, fmt.Errorf("shedrecipe: Bouncer: config key %q must be %q or %q, got %q", "subject", shedadapters.SubjectDocument, shedadapters.SubjectCode, subjectKind)
	}
	var reviewInputs func() ([]shedadapters.ReviewInput, error)
	if subject != nil {
		reviewInputs = env.ReviewInputs
	}

	// Slug and SegmentBounces are both optional.
	// A caller that fills neither still gets a working Bouncer.
	// Its escalation Reason omits the slug, its brief render degrades, and it never escalates on budget.
	var bounces func() (count, budget int, ok bool, err error)
	if env.SegmentBounces != nil {
		bounces = func() (int, int, bool, error) { return env.SegmentBounces(row.Name) }
	}

	// The Bouncer takes each round's scope and paths from the round's snapshot record, so the snapshot sets neither.
	snapshot := reviewTargetSnapshot(env, runSubdir)

	bouncerCfg := shedadapters.BouncerConfig{
		Name:          row.Name,
		RunDir:        runDir,
		ArtifactPaths: resolvedArtifactPaths,
		// ReportName is pinned, not configurable.
		// shedadapters.BurlerReviewProducer writes its report to round-<n>-review.md under RunDir.
		// shedadapters.ResolveRound finds the current round by statting that name.
		// Any other name resolves every round to 0:
		// the Bouncer re-seeds on each call until its bounce budget is spent, with no error.
		ReportName:        func(round int) string { return fmt.Sprintf("round-%d-review.md", round) },
		StencilsDir:       env.StencilsDir,
		WorktreeRoot:      env.WorktreeRoot,
		PatternRecordPath: env.PatternRecordPath,
		SpecsDir:          env.SpecsDir,
		WebsterRecord:     env.WebsterRecord,
		ReviewBase:        env.ReviewBase,
		GateTiers:         env.GateTiers,
		RubricStencil:     rubricStencil,
		SeedStencil:       seedStencil,
		Models:            segment.Bouncer,
		ClusterExcludes:   clusterExcludes,
		ClusterFans:       clusterFans,
		Shuttle:           env.Shuttle,
		Approve:           approve,
		Commit:            commit,
		Skip:              skip,
		Segment:           carryOverSegment,
		AnchorPath:        env.AnchorPath,
		CarryOver:         carryOver,
		Now:               env.Now,
		Slug:              env.Slug,
		ParentName:        env.ParentName,
		Parent:            segment.Parent,
		Bounces:           bounces,
		AutoAccept:        autoAccept,
		HardCap:           segment.HardMaxBounces,
		Subject:           subject,
		MergeInOnly:       mergeInOnly,
		SettledBase:       settledBase,
		AmendAllowance:    segment.AmendMaxBounces,
		ReviewInputs:      reviewInputs,

		BlockingEscalates:    blockingEscalates,
		EscalateDecisions:    escalateDecisions,
		SpentBudgetEscalates: env.SpentBudgetEscalates,
		HardCapOperatorAlone: env.HardCapOperatorAlone,
		ScopeClosed:          scopeClosed,
		ColorSegment:         colorSegment,
		RolePrefix:           rolePrefix,

		DecisionRecordPath: env.DecisionRecordPath,

		CirclingCheckpoint: env.ReviewCirclingCheckpoint,
		StalemateRounds:    env.ReviewStalemateRounds,
		Snapshot:           &snapshot,
	}

	if hardenRound {
		bouncerCfg.SeedBrief = env.Harden.SeedBrief
		bouncerCfg.RoundFacts = func(round int) (string, error) { return env.Harden.RoundFacts(runDir, round) }
		bouncerCfg.LiveRed = func(round int) (bool, error) { return env.Harden.LiveRed(runDir, round) }
		bouncerCfg.OnHalt = func() error { return env.Harden.Halt(row.Name) }
		bouncerCfg.FirstRaisedGates = true
	}

	// NewBouncer probes the rubric stencil eagerly, at construction.
	// A mistyped rubric_stencil therefore fails here, not at the first Call.
	producer, err := shedadapters.NewBouncer(bouncerCfg)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: Bouncer: %w", err)
	}
	return producer, nil
}
