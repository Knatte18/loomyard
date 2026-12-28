// conformance_test.go holds the checks every registry entry must pass;
// a new entry cannot skip them silently.

package shedrecipe

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// constructionFailure is one refusal a registry entry owes over its minimal Env and Config.
type constructionFailure struct {
	name string
	// change breaks one value of the minimal env or cfg.
	change func(env *Env, cfg Config)
	// want is the field or key the refusal names.
	want string
}

// envFailure returns the refusal of the Env change edit makes, naming field.
func envFailure(field string, edit func(*Env)) constructionFailure {
	return constructionFailure{name: field, change: func(env *Env, _ Config) { edit(env) }, want: field}
}

// keyFailure returns the refusal of the unknown Config key.
func keyFailure(key string) constructionFailure {
	return constructionFailure{name: "Key_" + key, change: func(_ *Env, cfg Config) { cfg[key] = "x" }, want: key}
}

// nestedKeyFailure returns the refusal of an unknown key in the map the path of keys leads to, creating a missing map.
func nestedKeyFailure(key string, path ...string) constructionFailure {
	name := "Key"
	for _, step := range path {
		name += "_" + step
	}
	return constructionFailure{name: name + "_" + key, change: func(_ *Env, cfg Config) {
		node := map[string]any(cfg)
		for _, step := range path {
			next, ok := node[step].(map[string]any)
			if !ok {
				next = map[string]any{}
				node[step] = next
			}
			node = next
		}
		node[key] = "x"
	}, want: key}
}

// zeroFailures returns one refusal per field in fields, each of an Env with that field blanked.
func zeroFailures(fields ...string) []constructionFailure {
	failures := make([]constructionFailure, len(fields))
	for i, field := range fields {
		failures[i] = envFailure(field, func(env *Env) { *env = zeroEnvField(*env, field) })
	}
	return failures
}

// pawlFailures returns one refusal per Env.Pawl field in fields, each naming the field as `Deps.<field>`.
func pawlFailures(fields ...string) []constructionFailure {
	failures := make([]constructionFailure, len(fields))
	for i, field := range fields {
		failures[i] = zeroFailures("Pawl." + field)[0]
		failures[i].want = "Deps." + field
	}
	return failures
}

// lifecycleFailures adds the refusals of an empty slug and a blank or relative scratch directory to seams.
func lifecycleFailures(seams ...constructionFailure) []constructionFailure {
	relative := envFailure("ScratchDir", func(e *Env) { e.ScratchDir = "relative/scratch" })
	relative.name = "ScratchDir_Relative"
	return append(seams,
		envFailure("Slug", func(e *Env) { e.Slug = "" }),
		envFailure("ScratchDir", func(e *Env) { e.ScratchDir = "" }),
		relative,
	)
}

// burlerHalfFailures returns the refusals both Burler halves owe, followed by own.
func burlerHalfFailures(own ...constructionFailure) []constructionFailure {
	return append([]constructionFailure{
		envFailure("RunRoot", func(e *Env) { e.RunRoot = "" }),
		envFailure("Burler", func(e *Env) { e.Burler = nil }),
		keyFailure("model"),
		keyFailure("colour_segment"),
		nestedKeyFailure("unexpected", "profile", "target"),
	}, own...)
}

// minimalEntry is the Env and Config an entry needs to construct successfully, and what it refuses over them.
type minimalEntry struct {
	env      func(t *testing.T) Env
	cfg      func(t *testing.T, env Env) Config
	failures []constructionFailure
}

// emptyConfig returns the Config of an entry that requires no keys.
func emptyConfig(*testing.T, Env) Config { return Config{} }

// minimalEntries maps every registry name to a valid construction input and its refusals.
func minimalEntries() map[string]minimalEntry {
	withLanding := func(t *testing.T) Env {
		env := newTestEnv(t)
		env.Landing = validLandingDeps(t)
		return env
	}
	burlerReview := burlerHalfFailures(
		keyFailure("effort"),
		keyFailure("gates"),
		keyFailure("review_row"),
		nestedKeyFailure("unexpected", "profile"),
		nestedKeyFailure("gates", "profile"),
		nestedKeyFailure("unexpected", "profile", "fasit"),
		nestedKeyFailure("review-path", "profile"),
		nestedKeyFailure("fixer-report-path", "profile"),
		nestedKeyFailure("prior-reviews", "profile"),
		nestedKeyFailure("prior-fixer-reports", "profile"),
		nestedKeyFailure("cluster-exclude", "profile"),
	)
	burlerFix := burlerHalfFailures(
		keyFailure("harden_round"),
		nestedKeyFailure("fasit", "profile"),
		nestedKeyFailure("rubric", "profile"),
		nestedKeyFailure("rubric_stencil", "profile"),
		nestedKeyFailure("tool-use", "profile"),
		nestedKeyFailure("cluster-fan", "profile"),
		nestedKeyFailure("fix-fan", "profile"),
		nestedKeyFailure("review-path", "profile"),
		nestedKeyFailure("gates", "profile"),
	)
	return map[string]minimalEntry{
		"Preflight": {env: newTestEnv, cfg: emptyConfig, failures: zeroFailures("Cwd")},
		"DarnWrite": {env: darnTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("DarnTable", func(e *Env) { e.DarnTable = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
			envFailure("Darn.Commit", func(e *Env) { e.Darn.Commit = nil }),
			envFailure("Darn.LatestOutcome", func(e *Env) { e.Darn.LatestOutcome = nil }),
			envFailure("Darn.BranchCommits", func(e *Env) { e.Darn.BranchCommits = nil }),
			envFailure("Darn.ScratchDir", func(e *Env) { e.Darn.ScratchDir = "scratch" }),
			envFailure("Darn.CheckRecord", func(e *Env) { e.Darn.CheckRecord = nil }),
			envFailure("Darn.CommittedRecord", func(e *Env) { e.Darn.CommittedRecord = nil }),
			envFailure("Darn.RecordPath", func(e *Env) { e.Darn.RecordPath = "decision-record.md" }),
			envFailure("Darn.SupportLogPath", func(e *Env) { e.Darn.SupportLogPath = "support-log.md" }),
			envFailure("Darn.StopMarkerPath", func(e *Env) { e.Darn.StopMarkerPath = "stop-marker" }),
			envFailure("Darn.ConditionStopMarkerPath", func(e *Env) { e.Darn.ConditionStopMarkerPath = "condition-stop-marker" }),
		}},
		"SamplerSession": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("Sampler.Stamp", func(e *Env) { e.Sampler.Stamp = nil }),
			envFailure("Sampler.Sessions", func(e *Env) { e.Sampler.Sessions = nil }),
			envFailure("Sampler.RecordPath", func(e *Env) { e.Sampler.RecordPath = "" }),
		}},
		"RecordWrite": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("RecordWrite.RecordPath", func(e *Env) { e.RecordWrite.RecordPath = "decision-record.md" }),
			envFailure("RecordWrite.SupportLogPath", func(e *Env) { e.RecordWrite.SupportLogPath = "support-log.md" }),
			envFailure("RecordWrite.DiscussionDir", func(e *Env) { e.RecordWrite.DiscussionDir = "discussion" }),
			envFailure("RecordWrite.ReadBody", func(e *Env) { e.RecordWrite.ReadBody = nil }),
			envFailure("RecordWrite.ReadStored", func(e *Env) { e.RecordWrite.ReadStored = nil }),
			envFailure("RecordWrite.Commit", func(e *Env) { e.RecordWrite.Commit = nil }),
		}},
		"RecordSeed": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("RecordSeed.RecordPath", func(e *Env) { e.RecordSeed.RecordPath = "decision-record.md" }),
			envFailure("RecordSeed.SupportLogPath", func(e *Env) { e.RecordSeed.SupportLogPath = "support-log.md" }),
			envFailure("RecordSeed.DiscussionDir", func(e *Env) { e.RecordSeed.DiscussionDir = "discussion" }),
			envFailure("RecordSeed.SeedPath", func(e *Env) { e.RecordSeed.SeedPath = "seed.json" }),
			envFailure("RecordSeed.Slug", func(e *Env) { e.RecordSeed.Slug = "" }),
			envFailure("RecordSeed.ReadStored", func(e *Env) { e.RecordSeed.ReadStored = nil }),
			envFailure("RecordSeed.Commit", func(e *Env) { e.RecordSeed.Commit = nil }),
			envFailure("RecordSeed.ReadSeed", func(e *Env) { e.RecordSeed.ReadSeed = nil }),
		}},
		"AheadCheck": {env: aheadCheckTestEnv, cfg: func(*testing.T, Env) Config { return aheadCheckTestConfig() }, failures: []constructionFailure{
			envFailure("AheadCheck.RecordPath", func(e *Env) { e.AheadCheck.RecordPath = "plan-ahead.json" }),
			envFailure("AheadCheck.RecordLockPath", func(e *Env) { e.AheadCheck.RecordLockPath = "plan-ahead.json.lock" }),
			envFailure("AheadCheck.SnapshotsDir", func(e *Env) { e.AheadCheck.SnapshotsDir = "ahead" }),
			envFailure("AheadCheck.VerdictPath", func(e *Env) { e.AheadCheck.VerdictPath = "ahead-verdict.yaml" }),
			envFailure("DecisionRecordPath", func(e *Env) { e.DecisionRecordPath = "" }),
			envFailure("AheadCheck.Dependencies", func(e *Env) { e.AheadCheck.Dependencies = nil }),
			envFailure("AheadCheck.Snapshot", func(e *Env) { e.AheadCheck.Snapshot = nil }),
			envFailure("AheadCheck.SetAheadOf", func(e *Env) { e.AheadCheck.SetAheadOf = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
		}},
		"DependencyAwait": {env: withLanding, cfg: func(*testing.T, Env) Config { return Config{"phase": "after-plan"} }},
		"GoalApproval": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("GoalApproval.Deps.ApprovalPath", func(e *Env) { e.GoalApproval.Deps.ApprovalPath = "goal-approval.json" }),
			envFailure("GoalApproval.Deps.Approved", func(e *Env) { e.GoalApproval.Deps.Approved = nil }),
			envFailure("GoalApproval.Deps.Settle", func(e *Env) { e.GoalApproval.Deps.Settle = nil }),
			envFailure("GoalApproval.Table", func(e *Env) { e.GoalApproval.Table = nil }),
			envFailure("GoalApproval.PrepareSession", func(e *Env) { e.GoalApproval.PrepareSession = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
		}},
		"RaddleWrite": {env: newTestEnv, cfg: func(*testing.T, Env) Config { return gatesCfg("raddle", 3) }, failures: []constructionFailure{
			envFailure("RaddleWrite.Deps.StatePath", func(e *Env) { e.RaddleWrite.Deps.StatePath = "state.json" }),
			envFailure("RaddleWrite.Deps.Mode", func(e *Env) { e.RaddleWrite.Deps.Mode = nil }),
			envFailure("RaddleWrite.Deps.FreshEntry", func(e *Env) { e.RaddleWrite.Deps.FreshEntry = nil }),
			envFailure("RaddleWrite.Deps.Commit", func(e *Env) { e.RaddleWrite.Deps.Commit = nil }),
			envFailure("RaddleWrite.Table", func(e *Env) { e.RaddleWrite.Table = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
			envFailure("RaddleWrite.Check.Board", func(e *Env) { e.RaddleWrite.Check.Board = nil }),
		}},
		"RaddleFile": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("RaddleFile.StageDir", func(e *Env) { e.RaddleFile.StageDir = "stage" }),
			envFailure("RaddleFile.Entry", func(e *Env) { e.RaddleFile.Entry = nil }),
			envFailure("RaddleFile.AlreadyFiled", func(e *Env) { e.RaddleFile.AlreadyFiled = nil }),
			envFailure("RaddleFile.Commit", func(e *Env) { e.RaddleFile.Commit = nil }),
			keyFailure("gates"),
		}},
		"DossierFile": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("DossierFile.ReportPath", func(e *Env) { e.DossierFile.ReportPath = "dossier.md" }),
			envFailure("DossierFile.ChangedPaths", func(e *Env) { e.DossierFile.ChangedPaths = nil }),
			envFailure("DossierFile.MakeDossier", func(e *Env) { e.DossierFile.MakeDossier = nil }),
			keyFailure("gates"),
		}},
		"NoChangeCheck": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("TaskChangedPaths", func(e *Env) { e.TaskChangedPaths = nil }),
			keyFailure("gates"),
		}},
		"Finalize": {env: withLanding, cfg: emptyConfig},
		"Implementer": {env: newTestEnv, cfg: emptyConfig, failures: zeroFailures(
			"ConfigDirs.Anchor", "WeaverRun", "WeaverDeps.Runner", "WeaverDeps.Fixer",
			"WeaverDeps.Reed", "WeaverDeps.CommitRecords", "WeaverDeps.RecordsHead",
		)},
		"DiscussionWrite": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("DiscussionTable", func(e *Env) { e.DiscussionTable = nil }),
			envFailure("CommitDiscussion", func(e *Env) { e.CommitDiscussion = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
		}},
		"Describe": {env: newDescribeTestEnv, cfg: func(*testing.T, Env) Config { return gatesCfg("description", 3) }, failures: []constructionFailure{
			envFailure("DescribeTable", func(e *Env) { e.DescribeTable = nil }),
			envFailure("CommitDescription", func(e *Env) { e.CommitDescription = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
			envFailure("DescriptionPath", func(e *Env) { e.DescriptionPath = "" }),
		}},
		"BeamUp": {env: newTestEnv, cfg: emptyConfig, failures: pawlFailures(
			"Paths.LandRequest", "Paths.DobbyStopMarker", "Paths.AwaitMarker", "MarkBeam", "SpawnPush",
			"RegenerateWorkspace", "HandOff", "Notify", "Paths.HandOffMarker",
		)},
		"BeamAwait": {env: newTestEnv, cfg: emptyConfig, failures: pawlFailures(
			"Paths.LandRequest", "Paths.DobbyStopMarker", "Paths.AwaitMarker", "Slug", "RunID",
			"SetStatus", "EntryProducer", "OwnedElsewhere", "StopDobby", "StartDobby", "DobbyLive",
			"Recheck", "Notify", "Now", "Sleep", "HoldsCommits", "WorkRemains", "Paths.DrainMarker",
		)},
		"BeamDown": {env: newTestEnv, cfg: emptyConfig, failures: pawlFailures("Down")},
		"Block":    {env: newTestEnv, cfg: emptyConfig},
		"PlanWrite": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("PlanTable", func(e *Env) { e.PlanTable = nil }),
			envFailure("CommitPlan", func(e *Env) { e.CommitPlan = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
			envFailure("AnchorPath", func(e *Env) { e.AnchorPath = "" }),
			envFailure("Rework.ArchiveRunRecord", func(e *Env) { e.Rework.ArchiveRunRecord = nil }),
			envFailure("StencilsDir", func(e *Env) { e.StencilsDir = "" }),
		}},
		"PartsWrite": {env: partsWriteTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			envFailure("PartsTable", func(e *Env) { e.PartsTable = nil }),
			envFailure("CommitParts", func(e *Env) { e.CommitParts = nil }),
			envFailure("Seats", func(e *Env) { e.Seats = nil }),
			envFailure("AnchorPath", func(e *Env) { e.AnchorPath = "" }),
			keyFailure("part_gates"),
		}},
		"PartsPlanWrite": {
			env: func(t *testing.T) Env {
				env, _ := partsPlanWriteTestEnv(t)
				return env
			},
			cfg: emptyConfig,
			failures: []constructionFailure{
				envFailure("PartsPlanTable", func(e *Env) { e.PartsPlanTable = nil }),
				envFailure("CommitPartsPlan", func(e *Env) { e.CommitPartsPlan = nil }),
				envFailure("Seats", func(e *Env) { e.Seats = nil }),
				envFailure("PlanIndex", func(e *Env) { e.PlanIndex = nil }),
				envFailure("Rework.ArchiveRunRecord", func(e *Env) { e.Rework.ArchiveRunRecord = nil }),
				envFailure("AnchorPath", func(e *Env) { e.AnchorPath = "" }),
				envFailure("WorktreeRoot", func(e *Env) { e.WorktreeRoot = "" }),
				envFailure("StencilsDir", func(e *Env) { e.StencilsDir = "" }),
			},
		},
		"Stub": {env: newTestEnv, cfg: emptyConfig},
		"Bouncer": {env: newTestEnv, cfg: minimalBouncerConfig, failures: []constructionFailure{
			envFailure("RunRoot", func(e *Env) { e.RunRoot = "" }),
			envFailure("AnchorPath", func(e *Env) { e.AnchorPath = "" }),
			envFailure("StencilsDir", func(e *Env) { e.StencilsDir = "" }),
			envFailure("SpecsDir", func(e *Env) { e.SpecsDir = "" }),
			envFailure("Shuttle", func(e *Env) { e.Shuttle = nil }),
			keyFailure("model"),
			keyFailure("effort"),
			keyFailure("version"),
		}},
		"BurlerReview": {env: newTestEnv, cfg: func(*testing.T, Env) Config { return minimalReviewConfig() }, failures: burlerReview},
		"BurlerFix":    {env: newTestEnv, cfg: func(*testing.T, Env) Config { return minimalFixConfig() }, failures: burlerFix},
		"HardenFix":    {env: hardenTestEnv, cfg: func(*testing.T, Env) Config { return minimalFixConfig() }},
		"MultiLLM": {
			env: func(t *testing.T) Env {
				env := newTestEnv(t)
				writeMultiLLMStencils(t, env)
				return env
			},
			cfg: func(*testing.T, Env) Config { return validMultiLLMConfig() },
			failures: []constructionFailure{
				{name: "Key_seat", change: func(_ *Env, cfg Config) { multiLLMSeatConfig(cfg, 1)["bogus_seat_key"] = "x" }, want: "bogus_seat_key"},
				envFailure("Env.Seats", func(e *Env) { e.Seats = nil }),
				envFailure("WorktreeRoot", func(e *Env) { e.WorktreeRoot = "rel" }),
			},
		},
		"WorktreeCreate": {env: newTestEnv, cfg: emptyConfig, failures: lifecycleFailures(
			envFailure("CreateWorktree", func(e *Env) { e.CreateWorktree = nil }),
			envFailure("PrimeLock.Acquire", func(e *Env) { e.PrimeLock.Acquire = nil }),
		)},
		"InnerRun": {env: newTestEnv, cfg: emptyConfig, failures: lifecycleFailures(
			envFailure("InnerRun.Spawn", func(e *Env) { e.InnerRun.Spawn = nil }),
			envFailure("InnerRun.ResolveStatus", func(e *Env) { e.InnerRun.ResolveStatus = nil }),
			envFailure("InnerRun.ReadStatus", func(e *Env) { e.InnerRun.ReadStatus = nil }),
			envFailure("InnerRun.DriverAlive", func(e *Env) { e.InnerRun.DriverAlive = nil }),
		)},
		"Land": {env: newTestEnv, cfg: emptyConfig, failures: lifecycleFailures(
			envFailure("PrimeLock.Acquire", func(e *Env) { e.PrimeLock.Acquire = nil }),
			envFailure("Land.LandLock.Acquire", func(e *Env) { e.Land.LandLock.Acquire = nil }),
			envFailure("Land.ChildLanded", func(e *Env) { e.Land.ChildLanded = nil }),
			envFailure("Land.ParentBranch", func(e *Env) { e.Land.ParentBranch = nil }),
			envFailure("Land.PrimeBranch", func(e *Env) { e.Land.PrimeBranch = nil }),
			envFailure("Land.PrimeDirty", func(e *Env) { e.Land.PrimeDirty = nil }),
			envFailure("Land.Pull", func(e *Env) { e.Land.Pull = nil }),
			envFailure("Land.Landing", func(e *Env) { e.Land.Landing = nil }),
			envFailure("Land.RunDeploy", func(e *Env) { e.Land.RunDeploy = nil }),
			envFailure("Land.PruneBoard", func(e *Env) { e.Land.PruneBoard = nil }),
			envFailure("Land.PauseRequested", func(e *Env) { e.Land.PauseRequested = nil }),
		)},
		"SeedChild": {env: newTestEnvWithSeedChild, cfg: emptyConfig, failures: lifecycleFailures(
			envFailure("SeedChild.ReadBoardType", func(e *Env) { e.SeedChild.ReadBoardType = nil }),
			envFailure("SeedChild.ChildDriver", func(e *Env) { e.SeedChild.ChildDriver = nil }),
			envFailure("SeedChild.WriteSeed", func(e *Env) { e.SeedChild.WriteSeed = nil }),
			envFailure("SeedChild.CommitSeed", func(e *Env) { e.SeedChild.CommitSeed = nil }),
			envFailure("SeedChild.PushSeed", func(e *Env) { e.SeedChild.PushSeed = nil }),
		)},
		"WorktreeTeardown": {env: newTestEnv, cfg: emptyConfig, failures: lifecycleFailures(
			envFailure("Teardown.Shutdown", func(e *Env) { e.Teardown.Shutdown = nil }),
			envFailure("Teardown.Remove", func(e *Env) { e.Teardown.Remove = nil }),
			envFailure("PrimeLock.Acquire", func(e *Env) { e.PrimeLock.Acquire = nil }),
		)},
		"Command":  {env: newCommandTestEnv, cfg: commandTestConfig},
		"PRReview": {env: newTestEnv, cfg: emptyConfig, failures: []constructionFailure{keyFailure("gate_key"), keyFailure("pr_review_setting")}},
		"DriftBaseline": {env: driftTestEnv, cfg: func(*testing.T, Env) Config { return Config{"subject": "decision-record"} }, failures: []constructionFailure{
			keyFailure("capture"),
			envFailure("Drift.EndRoles", func(e *Env) { e.Drift.EndRoles = nil }),
			envFailure("Drift.StartCapture", func(e *Env) { e.Drift.StartCapture = nil }),
			envFailure("Drift.Head", func(e *Env) { e.Drift.Head = nil }),
		}},
		"DriftExpect": {
			env: driftTestEnv,
			cfg: func(*testing.T, Env) Config {
				return Config{"subject": "decision-record", "gates": []any{map[string]any{"name": "expectation", "attempts": 3}}}
			},
			failures: []constructionFailure{
				keyFailure("gate_key"),
				envFailure("Seats", func(e *Env) { e.Seats = nil }),
				envFailure("Drift.ExpectTable", func(e *Env) { e.Drift.ExpectTable = nil }),
				envFailure("Drift.CommitsSince", func(e *Env) { e.Drift.CommitsSince = nil }),
				envFailure("Drift.FileAt", func(e *Env) { e.Drift.FileAt = nil }),
				envFailure("Drift.Head", func(e *Env) { e.Drift.Head = nil }),
			},
		},
		"DriftAwait": {env: driftTestEnv, cfg: emptyConfig, failures: []constructionFailure{
			keyFailure("subject"),
			envFailure("Drift.Sleep", func(e *Env) { e.Drift.Sleep = nil }),
			envFailure("Drift.Config", func(e *Env) { e.Drift.Config = nil }),
			envFailure("Drift.Head", func(e *Env) { e.Drift.Head = nil }),
		}},
		"DriftVerify": {
			env: driftTestEnv,
			cfg: func(*testing.T, Env) Config {
				return Config{"subject": "decision-record", "gates": []any{map[string]any{"name": "judgement", "attempts": 3}}}
			},
			failures: []constructionFailure{
				keyFailure("enabled"),
				keyFailure("gate_key"),
				envFailure("Drift.Compare", func(e *Env) { e.Drift.Compare = nil }),
				envFailure("Drift.ChangedFiles", func(e *Env) { e.Drift.ChangedFiles = nil }),
				envFailure("Drift.CommitMessages", func(e *Env) { e.Drift.CommitMessages = nil }),
				envFailure("Drift.RangeDiff", func(e *Env) { e.Drift.RangeDiff = nil }),
				envFailure("Drift.RecordsChangedSince", func(e *Env) { e.Drift.RecordsChangedSince = nil }),
				envFailure("Drift.RecordsCommitsSince", func(e *Env) { e.Drift.RecordsCommitsSince = nil }),
				envFailure("Drift.RecordsFileAt", func(e *Env) { e.Drift.RecordsFileAt = nil }),
				envFailure("Drift.EndRoles", func(e *Env) { e.Drift.EndRoles = nil }),
				envFailure("Drift.Head", func(e *Env) { e.Drift.Head = nil }),
			},
		},
	}
}

func TestEveryEntry_Construction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	minimal := minimalEntries()
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			row, ok := minimal[name]
			if !ok {
				t.Fatalf("registry entry %q has no row in minimalEntries; add one so its construction is checked", name)
			}
			constructor := lookupEntry(t, name)

			env := row.env(t)
			if producer, err := constructor(reviewRow("row-name"), row.cfg(t, env), env); err != nil || producer == nil {
				t.Fatalf("%s() with its minimal config = %v, %v; want a producer", name, producer, err)
			}

			cfg := row.cfg(t, env)
			cfg["bogus_key"] = "x"
			_, err := constructor(reviewRow("row-name"), cfg, env)
			assertErrContains(t, err, "bogus_key")

			for _, failure := range row.failures {
				env := row.env(t)
				cfg := row.cfg(t, env)
				failure.change(&env, cfg)
				_, err := constructor(reviewRow("row-name"), cfg, env)
				if err == nil || !strings.Contains(err.Error(), failure.want) {
					t.Errorf("%s: %s() error = %v; want it to name %q", failure.name, name, err, failure.want)
				}
			}
		})
	}
}
