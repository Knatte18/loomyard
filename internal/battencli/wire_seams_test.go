package battencli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// intentionallyNil maps each shedrecipe.Env field path wire leaves nil to the reason.
// Seams whose nil is a documented default are already skipped, so only wire's own gaps are listed.
// batten wires only its own producers, so every loom seam of shedrecipe.Env stays nil here.
var intentionallyNil = map[string]string{
	"VerifyCommand":                       "loom-only seam, batten runs no verify gate",
	"VerifyHold":                          "loom-only seam, batten runs no verify gate",
	"GuardCommand":                        "loom-only seam, batten runs no guard pass",
	"CommentLintExtensions":               "loom-only seam, batten runs no verify gate",
	"FormatStep":                          "loom-only seam, batten runs no verify gate and no build row",
	"GateFindingsFile":                    "loom-only seam, batten has no gated row that keeps findings",
	"Shuttle":                             "loom-only seam, batten drives no agent itself",
	"Burler":                              "loom-only seam, batten runs no review round",
	"Pawl.SetStatus":                      "loom-only seam, batten runs no pawl row",
	"Pawl.EntryProducer":                  "loom-only seam, batten runs no pawl row",
	"Pawl.OwnedElsewhere":                 "loom-only seam, batten runs no pawl row",
	"Pawl.MarkBeam":                       "loom-only seam, batten runs no pawl row",
	"Pawl.SpawnPush":                      "loom-only seam, batten runs no pawl row",
	"Pawl.RegenerateWorkspace":            "loom-only seam, batten runs no pawl row",
	"Pawl.StopDobby":                      "loom-only seam, batten runs no pawl row",
	"Pawl.StartDobby":                     "loom-only seam, batten runs no pawl row",
	"Pawl.StartCommand":                   "loom-only seam, batten runs no pawl row",
	"Pawl.DobbyLive":                      "loom-only seam, batten runs no pawl row",
	"Pawl.Recheck":                        "loom-only seam, batten runs no pawl row",
	"Pawl.HandOff":                        "loom-only seam, batten runs no pawl row",
	"Pawl.ReadyStands":                    "loom-only seam, batten runs no pawl row",
	"Pawl.StampWake":                      "loom-only seam, batten runs no pawl row",
	"Pawl.Notify":                         "loom-only seam, batten runs no pawl row",
	"Pawl.Autonomous":                     "loom-only seam, batten runs no pawl row",
	"Pawl.HoldsCommits":                   "loom-only seam, batten runs no pawl row",
	"Pawl.WorkRemains":                    "loom-only seam, batten runs no pawl row",
	"Pawl.Down":                           "loom-only seam, batten runs no pawl row",
	"Pawl.Now":                            "loom-only seam, batten runs no pawl row",
	"Pawl.Sleep":                          "loom-only seam, batten runs no pawl row",
	"Seats":                               "loom-only seam, batten runs no seat table",
	"Models":                              "loom-only seam, batten resolves no seat model",
	"WebsterRun":                          "loom-only seam, batten runs no webster",
	"WebsterDeps.Starter":                 "loom-only seam, batten runs no webster",
	"WebsterDeps.Stopper":                 "loom-only seam, batten runs no webster",
	"WebsterDeps.Engines":                 "loom-only seam, batten runs no webster",
	"WebsterDeps.RefMatcher":              "loom-only seam, batten runs no webster",
	"WebsterDeps.ReadOnly":                "loom-only seam, batten runs no webster",
	"WebsterDeps.Geom.Index":              "loom-only seam, batten runs no webster",
	"WebsterDeps.Geom.VerifyHold":         "loom-only seam, batten runs no webster",
	"WeaverRun":                           "loom-only seam, batten runs no weaver",
	"WeaverDeps.Runner":                   "loom-only seam, batten runs no weaver",
	"WeaverDeps.Fixer":                    "loom-only seam, batten runs no weaver",
	"WeaverDeps.Deliver":                  "loom-only seam, batten runs no weaver",
	"WeaverDeps.Reed":                     "loom-only seam, batten runs no weaver",
	"WeaverDeps.CommitRecords":            "loom-only seam, batten runs no weaver",
	"WeaverDeps.RecordsHead":              "loom-only seam, batten runs no weaver",
	"WeaverDeps.Geom.Index":               "loom-only seam, batten runs no weaver",
	"WeaverDeps.Geom.VerifyHold":          "loom-only seam, batten runs no weaver",
	"ImplementerSeam.Setting":             "loom-only seam, batten runs no implementer",
	"ImplementerSeam.StateHistory":        "loom-only seam, batten runs no implementer",
	"ImplementerSeam.TaskHead":            "loom-only seam, batten runs no implementer",
	"ImplementerSeam.LiveStrands":         "loom-only seam, batten runs no implementer",
	"PlanIndex":                           "loom-only seam, batten has no plan segment",
	"CommitWebster":                       "loom-only seam, batten runs no webster",
	"ApproveDiscussion":                   "loom-only seam, batten has no discussion segment",
	"SeedDiscussedRecord":                 "loom-only seam, batten has no Motif block",
	"Landing.BaseCommand":                 "loom-only seam, batten lands no branch",
	"Landing.VerifyHold":                  "loom-only seam, batten lands no branch",
	"Landing.GateTiers":                   "loom-only seam, batten lands no branch",
	"Landing.GateRunsWhole":               "loom-only seam, batten lands no branch",
	"Landing.GateNarrowingTrusted":        "loom-only seam, batten lands no branch",
	"Landing.OpenFabric":                  "loom-only seam, batten lands no branch",
	"Landing.OpenParentFabric":            "loom-only seam, batten lands no branch",
	"Landing.TaskHead":                    "loom-only seam, batten lands no branch",
	"Landing.Shuttle":                     "loom-only seam, batten lands no branch",
	"Landing.DriftVerdict":                "loom-only seam, batten lands no branch",
	"Landing.Rulings":                     "loom-only seam, batten lands no branch",
	"Landing.EnginesRun":                  "loom-only seam, batten lands no branch",
	"Landing.Lock.Store":                  "loom-only seam, batten lands no branch",
	"Landing.Lock.Owner":                  "loom-only seam, batten lands no branch",
	"Landing.Lock.PauseRequested":         "loom-only seam, batten lands no branch",
	"Landing.ReadParentTips":              "loom-only seam, batten lands no branch",
	"Landing.HoldsWork":                   "loom-only seam, batten lands no branch",
	"Landing.ChangedPaths":                "loom-only seam, batten lands no branch",
	"Landing.MergeBase":                   "loom-only seam, batten lands no branch",
	"Landing.AutorunApproval":             "loom-only seam, batten lands no branch",
	"Landing.FixerSeats":                  "loom-only seam, batten lands no branch",
	"Landing.LineChange":                  "loom-only seam, batten lands no branch",
	"Landing.IsTestFile":                  "loom-only seam, batten lands no branch",
	"Landing.RowEntry":                    "loom-only seam, batten lands no branch",
	"Landing.TaskRemoteTip":               "loom-only seam, batten lands no branch",
	"Landing.IsAncestor":                  "loom-only seam, batten lands no branch",
	"Landing.CodeReviewOff":               "loom-only seam, batten lands no branch",
	"Landing.Queue":                       "loom-only seam, batten lands no branch",
	"Landing.RecordsHead":                 "loom-only seam, batten lands no branch",
	"Landing.NewestLanding":               "loom-only seam, batten lands no branch",
	"Landing.MergesClean":                 "loom-only seam, batten lands no branch",
	"Landing.Backstop.ParentHolds":        "loom-only seam, batten lands no branch",
	"Landing.Backstop.UpstreamLacks":      "loom-only seam, batten lands no branch",
	"Landing.Backstop.WriteLanding":       "loom-only seam, batten lands no branch",
	"Landing.DetachState":                 "loom-only seam, batten lands no branch",
	"Landing.MemberDeps":                  "loom-only seam, batten lands no branch",
	"Landing.Gather.Runs":                 "loom-only seam, batten lands no branch",
	"Landing.Gather.Now":                  "loom-only seam, batten lands no branch",
	"Landing.Gather.Sleep":                "loom-only seam, batten lands no branch",
	"Landing.WriteLedgerLanding":          "loom-only seam, batten lands no branch",
	"Landing.RecordsToHold":               "loom-only seam, batten lands no branch",
	"Landing.BuildChain":                  "loom-only seam, batten lands no branch",
	"Landing.FirstParent":                 "loom-only seam, batten lands no branch",
	"Landing.Detach.WriteMarker":          "loom-only seam, batten lands no branch",
	"Landing.Detach.RemoveMarker":         "loom-only seam, batten lands no branch",
	"Landing.Detach.Checkout":             "loom-only seam, batten lands no branch",
	"Landing.Detach.Restore":              "loom-only seam, batten lands no branch",
	"Landing.PullRequest.Mode":            "loom-only seam, batten lands no branch",
	"Landing.PullRequest.Origin":          "loom-only seam, batten lands no branch",
	"Landing.PullRequest.API":             "loom-only seam, batten lands no branch",
	"Landing.PullRequest.PushTask":        "loom-only seam, batten lands no branch",
	"Landing.PullRequest.CommitsMissing":  "loom-only seam, batten lands no branch",
	"Landing.PullRequest.TaskHasCommits":  "loom-only seam, batten lands no branch",
	"Landing.PullRequest.DirtyPaths":      "loom-only seam, batten lands no branch",
	"Landing.PullRequest.PauseCovered":    "loom-only seam, batten lands no branch",
	"Landing.PullRequest.Now":             "loom-only seam, batten lands no branch",
	"Landing.PullRequest.Sleep":           "loom-only seam, batten lands no branch",
	"Landing.PullRequest.RecordChanges":   "loom-only seam, batten lands no branch",
	"Landing.PullRequest.CommitRecord":    "loom-only seam, batten lands no branch",
	"Landing.PullRequest.BeamRecord":      "beam-only seam, batten lands no branch",
	"Landing.PullRequest.DropBeamRecord":  "beam-only seam, batten lands no branch",
	"Landing.PullRequest.MailAgent":       "loom-only seam, batten lands no branch",
	"Landing.PullRequest.Sessions":        "loom-only seam, batten lands no branch",
	"Landing.PullRequest.SessionLive":     "loom-only seam, batten lands no branch",
	"Landing.PullRequest.RegisterSession": "loom-only seam, batten lands no branch",
	"DiscussionTable":                     "loom-only seam, batten has no discussion segment",
	"CommitDiscussion":                    "loom-only seam, batten has no discussion segment",
	"DescribeTable":                       "loom-only seam, batten has no describe segment",
	"DescriptionTerms":                    "loom-only seam, batten has no describe segment",
	"CommitDescription":                   "loom-only seam, batten has no describe segment",
	"PlanTable":                           "loom-only seam, batten has no plan segment",
	"CommitPlan":                          "loom-only seam, batten has no plan segment",
	"PartsTable":                          "loom-only seam, batten has no plan segment",
	"PartsPlanTable":                      "loom-only seam, batten has no plan segment",
	"CommitParts":                         "loom-only seam, batten has no plan segment",
	"CommitPartsPlan":                     "loom-only seam, batten has no plan segment",
	"ApprovePlan":                         "loom-only seam, batten has no plan segment",
	"SkipPlanReview":                      "loom-only seam, batten has no plan segment",
	"CarryOver":                           "loom-only seam, batten runs no review segment",
	"SpentBudgetEscalates":                "loom-only seam, batten runs no review segment",
	"HardCapOperatorAlone":                "loom-only seam, batten runs no review segment",
	"Rework.ReadCommitted":                "loom-only seam, batten has no rework segment",
	"Rework.ArchiveWebster":               "loom-only seam, batten has no rework segment",
	"DarnTable":                           "darn-only seam, batten has no darn segment",
	"Darn.Commit":                         "darn-only seam, batten has no darn segment",
	"Darn.LatestOutcome":                  "darn-only seam, batten has no darn segment",
	"Darn.CheckRecord":                    "darn-only seam, batten has no darn segment",
	"Darn.BranchCommits":                  "darn-only seam, batten has no darn segment",
	"Darn.CommittedRecord":                "darn-only seam, batten has no darn segment",
	"EntryLabels":                         "darn-only seam, batten has no red-first gate",
	"RedFirstCommand":                     "darn-only seam, batten has no red-first gate",
	"DiscussionHistory":                   "loom-only seam, batten wires no loom record",
	"RecordWrite.ReadBody":                "loom-only seam, batten wires no loom record",
	"RecordWrite.ReadStored":              "loom-only seam, batten wires no loom record",
	"RecordWrite.Commit":                  "loom-only seam, batten wires no loom record",
	"RecordSeed.ReadStored":               "loom-only seam, batten wires no loom record",
	"RecordSeed.Commit":                   "loom-only seam, batten wires no loom record",
	"RecordSeed.ReadSeed":                 "loom-only seam, batten wires no loom record",
	"AheadCheck.Dependencies":             "loom-only seam, batten runs no Ahead-Check row",
	"AheadCheck.Snapshot":                 "loom-only seam, batten runs no Ahead-Check row",
	"AheadCheck.SetAheadOf":               "loom-only seam, batten runs no Ahead-Check row",
	"AheadCheck.SnapshotWait":             "loom-only seam, batten runs no Ahead-Check row",
	"AheadCheck.Now":                      "loom-only seam, batten runs no Ahead-Check row",
	"DependencyAwait.Pending":             "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.CommittedRecord":     "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.CommitRecord":        "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.SetAheadOf":          "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.MergeParent":         "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.AlignTip":            "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.LandingCommits":      "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.Recapture":           "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.PlanGate":            "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.Realign":             "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.RealignCap":          "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.RecordRealign":       "loom-only seam, batten runs no DependencyAwait row",
	"DependencyAwait.StuckCount":          "loom-only seam, batten runs no DependencyAwait row",
	"RaddleWrite.Deps.Mode":               "raddle-only seam, batten runs no raddle row",
	"RaddleWrite.Deps.FreshEntry":         "raddle-only seam, batten runs no raddle row",
	"RaddleWrite.Deps.StoreCold":          "raddle-only seam, batten runs no raddle row",
	"RaddleWrite.Deps.Commit":             "raddle-only seam, batten runs no raddle row",
	"RaddleWrite.Table":                   "raddle-only seam, batten runs no raddle row",
	"RaddleWrite.Check.Board":             "raddle-only seam, batten runs no raddle row",
	"RaddleFile.PartRecordPath":           "raddle-only seam, batten runs no raddle row",
	"RaddleFile.Check":                    "raddle-only seam, batten runs no raddle row",
	"RaddleFile.Recheck":                  "raddle-only seam, batten runs no raddle row",
	"RaddleFile.Entry":                    "raddle-only seam, batten runs no raddle row",
	"RaddleFile.StoreDone":                "raddle-only seam, batten runs no raddle row",
	"RaddleFile.AlreadyFiled":             "raddle-only seam, batten runs no raddle row",
	"RaddleFile.ClaimStatus":              "raddle-only seam, batten runs no raddle row",
	"RaddleFile.File":                     "raddle-only seam, batten runs no raddle row",
	"RaddleFile.CreateBeam":               "raddle-only seam, batten runs no raddle row",
	"RaddleFile.ReleaseParts":             "raddle-only seam, batten runs no raddle row",
	"RaddleFile.Notify":                   "raddle-only seam, batten runs no raddle row",
	"RaddleFile.EndEntry":                 "raddle-only seam, batten runs no raddle row",
	"RaddleFile.Commit":                   "raddle-only seam, batten runs no raddle row",
	"Drift.Config":                        "loom- and darn-only seam, batten has no Drift row",
	"Drift.Status":                        "loom- and darn-only seam, batten has no Drift row",
	"Drift.Head":                          "loom- and darn-only seam, batten has no Drift row",
	"Drift.BranchPoint":                   "loom- and darn-only seam, batten has no Drift row",
	"Drift.DirtyPaths":                    "loom- and darn-only seam, batten has no Drift row",
	"Drift.Commit":                        "loom- and darn-only seam, batten has no Drift row",
	"Drift.CommitWithTrailers":            "loom- and darn-only seam, batten has no Drift row",
	"Drift.TrailerCommit":                 "loom- and darn-only seam, batten has no Drift row",
	"Drift.FileAt":                        "loom- and darn-only seam, batten has no Drift row",
	"Drift.CommitsSince":                  "loom- and darn-only seam, batten has no Drift row",
	"Drift.ChangedFiles":                  "loom- and darn-only seam, batten has no Drift row",
	"Drift.CommitMessages":                "loom- and darn-only seam, batten has no Drift row",
	"Drift.RangeDiff":                     "loom- and darn-only seam, batten has no Drift row",
	"Drift.ExpectTable":                   "loom- and darn-only seam, batten has no Drift row",
	"Drift.StartCapture":                  "loom- and darn-only seam, batten has no Drift row",
	"Drift.RunCapture":                    "loom- and darn-only seam, batten has no Drift row",
	"Drift.CaptureCurrent":                "loom- and darn-only seam, batten has no Drift row",
	"Drift.Sleep":                         "loom- and darn-only seam, batten has no Drift row",
	"Drift.Compare":                       "loom- and darn-only seam, batten has no Drift row",
	"Drift.JudgeTable":                    "loom- and darn-only seam, batten has no Drift row",
	"Drift.Checkouts":                     "loom- and darn-only seam, batten has no Drift row",
	"Drift.RecordsChangedSince":           "loom- and darn-only seam, batten has no Drift row",
	"Drift.RecordsCommitsSince":           "loom- and darn-only seam, batten has no Drift row",
	"Drift.RecordsFileAt":                 "loom- and darn-only seam, batten has no Drift row",
	"Drift.LockDecisionRecord":            "loom- and darn-only seam, batten has no Drift row",
	"Drift.ReplacedDecisionRecord":        "loom- and darn-only seam, batten has no Drift row",
	"Drift.EndRoles":                      "loom- and darn-only seam, batten has no Drift row",
	"Drift.JudgeParent":                   "loom- and darn-only seam, batten has no Drift row",
	"Sampler.Spec":                        "sampler-only seam, batten runs no sampler row",
	"Sampler.Sessions":                    "sampler-only seam, batten runs no sampler row",
	"Sampler.SessionLive":                 "sampler-only seam, batten runs no sampler row",
	"Sampler.RegisterSession":             "sampler-only seam, batten runs no sampler row",
	"Sampler.Stamp":                       "sampler-only seam, batten runs no sampler row",
	"Sampler.DirtyPaths":                  "sampler-only seam, batten runs no sampler row",
	"Sampler.CheckRecord":                 "sampler-only seam, batten runs no sampler row",
	"Sampler.MailAgent":                   "sampler-only seam, batten runs no sampler row",
	"Sampler.PauseCovered":                "sampler-only seam, batten runs no sampler row",
	"Sampler.Now":                         "sampler-only seam, batten runs no sampler row",
	"Sampler.Sleep":                       "sampler-only seam, batten runs no sampler row",
}

//lym:seam internal/agentconfig#Config
//lym:seam internal/battenshed#FrictionHandOff
//lym:seam internal/battenshed#InnerRunDeps
//lym:seam internal/battenshed#LandDeps
//lym:seam internal/battenshed#PrimeLock
//lym:seam internal/battenshed#RowNoticeDeps
//lym:seam internal/battenshed#SeedChildDeps
//lym:seam internal/battenshed#TeardownDeps
//lym:seam internal/configengine#Dirs
//lym:seam internal/driftengine#Deps
//lym:seam internal/driftengine#Paths
//lym:seam internal/landingshed#Config
//lym:seam internal/landingqueue#BackstopSeams
//lym:seam internal/landingshed#Deps
//lym:seam internal/landingshed#DetachDeps
//lym:seam internal/landingshed#GatherDeps
//lym:seam internal/landingshed#ParentLockDeps
//lym:seam internal/landingshed#PullRequestDeps
//lym:seam internal/loomshed#AheadCheckDeps
//lym:seam internal/loomshed#DependencyAwaitDeps
//lym:seam internal/loomshed#DarnDeps
//lym:seam internal/loomshed#RaddleCheck
//lym:seam internal/loomshed#RaddleFileDeps
//lym:seam internal/loomshed#RaddleWriteDeps
//lym:seam internal/loomshed#RecordWriteDeps
//lym:seam internal/loomshed#RecordSeedDeps
//lym:seam internal/loomshed#PRReworkDeps
//lym:seam internal/loomshed#SamplerDeps
//lym:seam internal/loomshed#VerifyBudget
//lym:seam internal/pawlengine#Deps
//lym:seam internal/pawlengine#Paths
//lym:seam internal/shedadapters#CommandDeps
//lym:seam internal/shedrecipe#Env
//lym:seam internal/shedrecipe#RaddleWriteEnv
//lym:seam internal/shuttleengine#Config
//lym:seam internal/weaverengine#ActiveDeps
//lym:seam internal/weaverengine#Config
//lym:seam internal/weaverengine#Geometry
//lym:seam internal/weaverengine#RunDeps
//lym:seam internal/websterengine#Config
//lym:seam internal/websterengine#Geometry
//lym:seam internal/websterengine#RenameTooling
//lym:seam internal/websterengine#RunDeps
func TestWire_EverySeamFilled(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	location := &lymcwd.Location{
		RepoName:     "example",
		HubPath:      t.TempDir(),
		WorktreeName: "hub-repo",
		AnchorRel:    ".",
	}

	c := &battenCLI{}
	if err := c.wire(location, "a-slug-with-no-worktree-anywhere"); err != nil {
		t.Fatalf("wire() error = %v; want nil", err)
	}

	// Awake may be nil, so this asserts that wire sets it.
	if c.env.InnerRun.Awake == nil {
		t.Error("InnerRun.Awake is nil; want it set after wire()")
	}

	nils := envkit.NilSeams(c.env)
	for _, path := range nils {
		if _, ok := intentionallyNil[path]; !ok {
			t.Errorf("c.env.%s is nil after wire(); fill it or list it in intentionallyNil with a reason", path)
		}
	}
	for path := range intentionallyNil {
		if !slices.Contains(nils, path) {
			t.Errorf("intentionallyNil lists c.env.%s but wire() now fills it; remove the entry", path)
		}
	}

	escalated := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Finalize", Error: landingshed.EscalateStopPrefix + "the fixer escalated"}
	if !c.env.InnerRun.HandBack(escalated) {
		t.Errorf("InnerRun.HandBack(%+v) = false; want true, so the binary re-step leaves a tapestry or darn escalate halt alone", escalated)
	}
}

// TestPrimeShuttle_WiresTheReplyProbe pins that the prime's runner holds a reply probe.
// The tackler and the arbiter run through that runner.
// It also pins that building the runner before the task worktree exists logs no failure to locate it.
// It does not call t.Parallel: logcapture redirects the process-global logger.
func TestPrimeShuttle_WiresTheReplyProbe(t *testing.T) {
	tiergate.Require(t, 0)

	hub := t.TempDir()
	// A .git directory marks the worktree as the prime.
	if err := os.MkdirAll(filepath.Join(hub, "hub-repo", ".git"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.git) = %v; want nil", err)
	}
	location := &lymcwd.Location{
		RepoName:     "example",
		HubPath:      hub,
		WorktreeName: "hub-repo",
		AnchorRel:    ".",
	}
	c := &battenCLI{location: location, slug: "a-slug"}
	logs := logcapture.Capture(t)

	shuttle, err := c.primeShuttle(fabricengine.ConfigDirs(location))
	if got := logs.String(); strings.Contains(got, "locate the task worktree") {
		t.Errorf("primeShuttle() with no task worktree logged %q; want no failure to locate it", got)
	}
	if err != nil {
		t.Fatalf("primeShuttle() error = %v; want nil", err)
	}
	runnerShuttle, ok := shuttle.(sheddriver.RunnerShuttle)
	if !ok {
		t.Fatalf("primeShuttle() = %T; want a sheddriver.RunnerShuttle", shuttle)
	}
	if !runnerShuttle.Runner.HasReplyProbe() {
		t.Error("Runner.HasReplyProbe() = false; want the reply probe wired on the prime's runner")
	}
}

// TestRestepSkips pins which child statuses the binary re-step leaves alone:
// a blocked landing, decision or escalate halt, and nothing else.
func TestRestepSkips(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		status shedengine.Status
		want   bool
	}{
		{"LandingHaltAtFinalize", shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Finalize", Error: landingshed.LandingStopPrefix + "over the caps"}, true},
		{"DecisionHalt", shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Discussion-Bouncer", Error: shedadapters.DecisionHaltPrefix + "a held accept"}, true},
		{"EscalateHaltAtFinalize", shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Finalize", Error: landingshed.EscalateStopPrefix + "a conflict"}, true},
		{"EscalateHaltAtParentAlign", shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Parent-Align", Error: landingshed.EscalateStopPrefix + "a conflict"}, true},
		{"EscalateReasonOnAFailedStatus", shedengine.Status{State: shedengine.StateFailed, CurrentProducer: "Finalize", Error: landingshed.EscalateStopPrefix + "a conflict"}, false},
		{"EscalateReasonAtDescribe", shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Describe", Error: landingshed.EscalateStopPrefix + "a conflict"}, false},
		{"PlainHalt", shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Finalize", Error: "dirty parent"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := restepSkips(tt.status); got != tt.want {
				t.Errorf("restepSkips(%+v) = %v; want %v", tt.status, got, tt.want)
			}
		})
	}
}

// wiredPrime wires a battenCLI over a prime location rooted in a temp hub with no task worktree.
func wiredPrime(t *testing.T) (*battenCLI, *lymcwd.Location) {
	t.Helper()
	location := &lymcwd.Location{
		RepoName:     "example",
		HubPath:      t.TempDir(),
		WorktreeName: "hub-repo",
		AnchorRel:    ".",
	}
	c := &battenCLI{}
	if err := c.wire(location, "a-slug"); err != nil {
		t.Fatalf("wire() error = %v; want nil", err)
	}
	return c, location
}

// TestWire_PointsTheNetworkGateAtItsSlug installs a gate with no slug over a live entry for the wired slug.
// It asserts that a network call made after wire waits.
// It is not parallel because the network gate is process-wide.
func TestWire_PointsTheNetworkGateAtItsSlug(t *testing.T) {
	tiergate.Require(t, 0)
	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	now := time.Now()
	if _, err := pauserecord.Update(recordPath, now, func(record *pauserecord.Record) error {
		record.Live = append(record.Live, pauserecord.Entry{Scope: "a-slug", PausedAt: now})
		return nil
	}); err != nil {
		t.Fatalf("pauserecord.Update: %v", err)
	}
	slept := false
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath},
		Notify:   func(string) {},
		Sleep: func(context.Context, time.Duration) error {
			slept = true
			return errors.New("stop waiting")
		},
	}))

	wiredPrime(t)
	_, done := pauserecord.Network("git fetch")
	done()

	if !slept {
		t.Error("a network call after wire did not wait; want the gate pointed at the wired slug's entry")
	}
}

func TestWire_PairDirRefusesAnAbsentTaskWorktreeByName(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	c, _ := wiredPrime(t)

	_, err := c.env.InnerRun.PairDir()
	if err == nil || !strings.Contains(err.Error(), "a-slug") {
		t.Errorf("PairDir() error = %v; want the absent-worktree refusal naming the slug", err)
	}
}

// TestWire_ChildProgressReadsTheTaskWorktreesPlanAheadRecord asserts the seam returns the record's modification time.
// It returns the zero time while the task worktree or the record is absent.
func TestWire_ChildProgressReadsTheTaskWorktreesPlanAheadRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	absent, _ := wiredPrime(t)
	if at, err := absent.env.InnerRun.ChildProgress(); err != nil || !at.IsZero() {
		t.Errorf("ChildProgress() with no task worktree = %v, %v; want the zero time", at, err)
	}

	const slug = "run-a"
	prime := noticeTaskWorktree(t, slug)
	c := &battenCLI{}
	if err := c.wire(prime, slug); err != nil {
		t.Fatalf("wire() error = %v; want nil", err)
	}
	if at, err := c.env.InnerRun.ChildProgress(); err != nil || !at.IsZero() {
		t.Errorf("ChildProgress() with no record = %v, %v; want the zero time", at, err)
	}
	taskLocation, err := taskWorktreeLocator(prime, slug)()
	if err != nil {
		t.Fatalf("locate the task worktree: %v", err)
	}
	written := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	writeProgressRecord(t, taskLocation, written)
	if at, err := c.env.InnerRun.ChildProgress(); err != nil || !at.Equal(written) {
		t.Errorf("ChildProgress() = %v, %v; want %v", at, err, written)
	}
}

// TestWire_BattenStatusSeamsReadBattensOwnStatus asserts that the wired status seams agree on one fixture:
// the pause seams of Run-Shed and Land report the pause_requested flag and false while the file is absent,
// and the row notices' history seam reports the history length and 0 while the file is absent.
func TestWire_BattenStatusSeamsReadBattensOwnStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		status      *shedengine.Status
		want        bool
		wantHistory int
	}{
		{name: "AbsentStatusIsNotPaused"},
		{name: "FlagClear", status: &shedengine.Status{State: shedengine.StateRunning}},
		{name: "FlagSet", status: &shedengine.Status{State: shedengine.StateRunning, PauseRequested: true}, want: true},
		{name: "HistoryLength", status: &shedengine.Status{State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: "Worktree-Create"}, {Producer: "Seed-Child"}}}, wantHistory: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, location := wiredPrime(t)
			statusPath, lockPath := StatusFile(location, "a-slug"), StatusLock(location, "a-slug")
			// The batten pre-run creates both directories before any verb runs.
			for _, dir := range []string{filepath.Dir(statusPath), filepath.Dir(lockPath)} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tt.status != nil {
				if err := state.WriteJSON(statusPath, lockPath, *tt.status); err != nil {
					t.Fatal(err)
				}
			}

			got, err := c.env.InnerRun.PauseRequested()
			if err != nil || got != tt.want {
				t.Errorf("PauseRequested() = %v, %v; want %v, nil", got, err, tt.want)
			}
			landPaused, err := c.env.Land.PauseRequested()
			if err != nil || landPaused != tt.want {
				t.Errorf("Land.PauseRequested() = %v, %v; want %v, nil", landPaused, err, tt.want)
			}
			history, err := c.env.Land.Notices.BattenHistoryLen()
			if err != nil || history != tt.wantHistory {
				t.Errorf("BattenHistoryLen() = %d, %v; want %d, nil", history, err, tt.wantHistory)
			}
		})
	}
}

// TestWire_MarkerAndReportSeamsRefuseAnAbsentTaskWorktree asserts a refusal, not a not-held or not-found answer.
// The watched-marker, stop-report, run-notice and terminal-window seams refuse when their task worktree is absent.
// The run notices read an absent task worktree's child as not found.
func TestWire_MarkerAndReportSeamsRefuseAnAbsentTaskWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	c, location := wiredPrime(t)

	for name, mark := range map[string]func(context.Context) (bool, error){"RunShed": c.env.InnerRun.MarkWatched, "SeedChild": c.env.SeedChild.MarkWatched} {
		held, err := mark(context.Background())
		if err == nil || held || !strings.Contains(err.Error(), "a-slug") {
			t.Errorf("%s MarkWatched() = %v, %v; want not held and the absent-worktree refusal naming the slug", name, held, err)
		}
	}
	if _, _, found, err := c.env.InnerRun.StopReport(); err == nil || found || !strings.Contains(err.Error(), "a-slug") {
		t.Errorf("StopReport() found=%v, error=%v; want the absent-worktree refusal naming the slug", found, err)
	}
	notices := DobbyRunNotices(location, filepath.Join(location.HubPath, "pause.json"), time.Minute)
	if runs, _, _, err := notices.Agents(context.Background(), "a-slug"); err == nil || runs != nil || !strings.Contains(err.Error(), "a-slug") {
		t.Errorf("Agents() runs=%v, error=%v; want the absent-worktree refusal naming the slug", runs, err)
	}
	if ended, err := notices.NewestAgentEnd(context.Background(), "a-slug"); err == nil || !ended.IsZero() || !strings.Contains(err.Error(), "a-slug") {
		t.Errorf("NewestAgentEnd() = %v, %v; want the absent-worktree refusal naming the slug", ended, err)
	}
	if _, found, err := notices.ReadChild("a-slug"); err != nil || found {
		t.Errorf("ReadChild() found=%v, error=%v; want an absent task worktree's child not found", found, err)
	}
	if reading, err := c.env.InnerRun.ArbiterStop(context.Background(), shedengine.Status{}); err == nil || reading.Eligible || !strings.Contains(err.Error(), "a-slug") {
		t.Errorf("ArbiterStop() eligible=%v, error=%v; want the absent-worktree refusal naming the slug", reading.Eligible, err)
	}

	// Every Command row reads its switch from the task worktree when it is reached,
	// so the lookup refuses before any command runs.
	if value, err := c.env.Setting("batten", "open_window"); err == nil || value != nil || !strings.Contains(err.Error(), "a-slug") {
		t.Errorf("Setting(batten, open_window) = %v, %v; want the absent-worktree refusal naming the slug", value, err)
	}
}

// TestReadAgentActivity_ReadsLiveRunsAndTheWaitMarker asserts the Activity seam's reading of a task worktree.
// A live shuttle run maps onto dobbyengine's type with the session state of its stamped turn end,
// and a stopped run is skipped.
// Live wait markers, parent lock wait records and live gate runners are reported under the pair's slug.
// Children running at Beam-Await, PR-Review or Sampler-Session are reported as well.
// So are fixer processes younger than their timeout.
// Lock wait records whose writer is dead, processes of another role and gate processes of another slug are ignored.
// It points HOME at a session registry through t.Setenv, so it does not run in parallel.
func TestReadAgentActivity_ReadsLiveRunsAndTheWaitMarker(t *testing.T) {
	tiergate.Require(t, 0)
	home := t.TempDir()
	t.Setenv("HOME", home)
	registry := filepath.Join(home, ".claude", "sessions")
	if err := os.MkdirAll(registry, 0o755); err != nil {
		t.Fatal(err)
	}
	wantState, wantCause := "idle-stalled", "no-output"

	taskLocation := &lymcwd.Location{RepoName: "example", HubPath: t.TempDir(), WorktreeName: "task", AnchorRel: "."}
	runsRoot := filepath.Join(taskLocation.AnchorPath(), ".lym", "shuttle")
	writeRun := func(name string, pid int, strand, outcome string) string {
		dir := filepath.Join(runsRoot, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		record := fmt.Sprintf(`{"runId":%q,"strandName":%q,"outcome":%q,"pid":%d,"eventsPath":%q,"createdAt":"2026-01-01T09:00:00Z"}`, name, strand, outcome, pid, filepath.Join(dir, "events"))
		if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	livePID := os.Getpid()

	liveDir := writeRun("live", livePID, "hub:task:impl", "running")
	activeAt := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	eventsPath := filepath.Join(liveDir, "events")
	stampedStop := fmt.Sprintf(`{"lym_stamp":"Stop","lym_at":%q}`+"\n"+`{"hook_event_name":"Stop","session_id":"sess-1"}`+"\n", activeAt.Format(time.RFC3339))
	if err := os.WriteFile(eventsPath, []byte(stampedStop), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(eventsPath, activeAt, activeAt); err != nil {
		t.Fatal(err)
	}
	writeRun("ended", 1<<30, "hub:task:review", "stopped")

	runs, waitLive, _, err := readAgentActivity(taskLocation)
	if err != nil || waitLive || len(runs) != 1 || runs[0].Producer != "hub:task:impl" || !runs[0].LastActivity.Equal(activeAt) || runs[0].APIError {
		t.Fatalf("readAgentActivity() = %+v, %v, %v; want the live run hub:task:impl last active at %s, no wait", runs, waitLive, err, activeAt)
	}
	if runs[0].SessionState != wantState || runs[0].SessionCause != wantCause {
		t.Errorf("session state = %q/%q, want %q/%q", runs[0].SessionState, runs[0].SessionCause, wantState, wantCause)
	}

	writeMarker := func(dir, kind string) {
		marker := fmt.Sprintf("kind: %s\nstarted: 2026-01-01T10:00:00Z\npid: %d\n", kind, livePID)
		if err := os.WriteFile(filepath.Join(dir, "wait.yaml"), []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeMarker(liveDir, "held")
	if _, waitLive, _, err := readAgentActivity(taskLocation); err != nil || waitLive {
		t.Errorf("readAgentActivity() waitLive = %v, error = %v with only a held marker; want false, nil", waitLive, err)
	}
	writeMarker(filepath.Join(runsRoot, "ended"), "background shells")
	if _, waitLive, workLive, err := readAgentActivity(taskLocation); err != nil || !waitLive || workLive {
		t.Errorf("readAgentActivity() waitLive, workLive = %v, %v, error = %v with a held marker beside a live background-shell marker; want true, false, nil", waitLive, workLive, err)
	}
	writeMarker(liveDir, "background shells")
	if err := os.Remove(filepath.Join(runsRoot, "ended", "wait.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, waitLive, _, err := readAgentActivity(taskLocation); err != nil || !waitLive {
		t.Errorf("readAgentActivity() waitLive = %v, error = %v with a live wait marker; want true, nil", waitLive, err)
	}

	if err := os.Remove(filepath.Join(liveDir, "wait.yaml")); err != nil {
		t.Fatal(err)
	}
	verifyMarkerPath := verifytree.NewPaths(taskLocation.WorktreePath(), verifytree.Dir(taskLocation.AnchorPath())).Marker
	if err := os.MkdirAll(filepath.Dir(verifyMarkerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		state    string
		wantLive bool
	}{
		{verifytree.MarkerStateRunning, true},
		{verifytree.MarkerStatePaused, false},
	} {
		marker := fmt.Sprintf("site: Publish\nattempt: 0\ncommand: go test ./...\nstarted: 2026-01-01T10:00:00Z\npid: %d\nstate: %s\n", livePID, step.state)
		if err := os.WriteFile(verifyMarkerPath, []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, waitLive, workLive, err := readAgentActivity(taskLocation); err != nil || waitLive != step.wantLive || workLive != step.wantLive {
			t.Errorf("readAgentActivity() waitLive, workLive = %v, %v, error = %v with a live %s verify marker; want both %v, nil", waitLive, workLive, err, step.state, step.wantLive)
		}
	}
	if err := os.Remove(verifyMarkerPath); err != nil {
		t.Fatal(err)
	}
	scratch := loomengine.LoomScratchDir(taskLocation)
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		t.Fatal(err)
	}
	lockWaitPath := parentlock.WaitRecordPath(scratch)
	deadWriter := parentlock.Wait{Branch: "main", Holder: "other-task", PID: 1 << 30, StartTime: "gone", Started: activeAt}
	if err := parentlock.WriteWait(lockWaitPath, deadWriter); err != nil {
		t.Fatal(err)
	}
	if _, waitLive, _, err := readAgentActivity(taskLocation); err != nil || waitLive {
		t.Errorf("readAgentActivity() waitLive = %v, error = %v with a lock wait record of a dead writer; want false, nil", waitLive, err)
	}
	if err := parentlock.WriteWait(lockWaitPath, parentlock.NewWait("main", "other-task")); err != nil {
		t.Fatal(err)
	}
	if _, waitLive, workLive, err := readAgentActivity(taskLocation); err != nil || !waitLive || workLive {
		t.Errorf("readAgentActivity() waitLive, workLive = %v, %v, error = %v with a live lock wait record; want true, false, nil", waitLive, workLive, err)
	}
	// A gate process live beside the lock wait is still work of the run.
	besideLockWait := runproc.SelfRecord(runproc.RoleGate)
	if err := runproc.Register(fabriclayout.RunProcDir(taskLocation.HubPath), taskLocation.WorktreeName, besideLockWait); err != nil {
		t.Fatal(err)
	}
	if _, _, workLive, err := readAgentActivity(taskLocation); err != nil || !workLive {
		t.Errorf("readAgentActivity() workLive = %v, error = %v with a gate runner beside a lock wait; want true, nil", workLive, err)
	}
	// The loop role is no work, and its record replaces the gate runner's.
	besideLockWait.Role = runproc.RoleLoop
	if err := runproc.Register(fabriclayout.RunProcDir(taskLocation.HubPath), taskLocation.WorktreeName, besideLockWait); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(lockWaitPath); err != nil {
		t.Fatal(err)
	}
	childStatusPath := shedrun.StatusFile(taskLocation, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(childStatusPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name     string
		status   string
		wantLive bool
	}{
		{"RunningAtBeamAwaitWithNoAgentIsAWait", `{"current_producer":"Beam-Await","state":"running"}`, true},
		{"RunningAtPRReviewIsAWait", `{"current_producer":"PR-Review","state":"running"}`, true},
		{"RunningAtSamplerSessionIsAWait", `{"current_producer":"Sampler-Session","state":"running"}`, true},
		{"RunningAtParentAlignIsNoWait", `{"current_producer":"Parent-Align","state":"running"}`, false},
		{"BlockedAtBeamAwaitIsNoWait", `{"current_producer":"Beam-Await","state":"blocked"}`, false},
		{"BlockedAtPRReviewIsNoWait", `{"current_producer":"PR-Review","state":"blocked"}`, false},
		{"BlockedAtSamplerSessionIsNoWait", `{"current_producer":"Sampler-Session","state":"blocked"}`, false},
		{"UnreadableStatusIsNoWait", `{"current_producer":`, false},
	} {
		if err := os.WriteFile(childStatusPath, []byte(step.status), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, waitLive, workLive, err := readAgentActivity(taskLocation); err != nil || waitLive != step.wantLive || workLive {
			t.Errorf("readAgentActivity() waitLive, workLive = %v, %v, error = %v for %s; want %v, false, nil", waitLive, workLive, err, step.name, step.wantLive)
		}
	}

	runProcDir := fabriclayout.RunProcDir(taskLocation.HubPath)
	if err := runproc.Register(runProcDir, "another-slug", runproc.SelfRecord(runproc.RoleGate)); err != nil {
		t.Fatal(err)
	}
	if _, waitLive, _, err := readAgentActivity(taskLocation); err != nil || waitLive {
		t.Errorf("readAgentActivity() waitLive = %v, error = %v with a live gate process of another slug; want false, nil", waitLive, err)
	}

	gateConfigPath := gateslot.ConfigFiles(fabricengine.ConfigDirs(taskLocation))[0]
	if err := os.MkdirAll(filepath.Dir(gateConfigPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gateConfigPath, []byte(gateslot.ConfigTemplate()), 0o644); err != nil {
		t.Fatal(err)
	}
	// Each registration of this process under the pair's slug replaces the previous one.
	// The record file is keyed by pid and start time.
	for _, step := range []struct {
		name         string
		role         string
		registeredAt time.Time
		wantLive     bool
	}{
		{"LoopIsNoWait", runproc.RoleLoop, time.Now(), false},
		{"GateRunnerIsAWait", runproc.RoleGate, time.Now(), true},
		{"GateFixerIsAWait", gatefixer.RoleGateFixer, time.Now(), true},
		{"NumberedVerifyFixerIsAWait", gatefixer.RoleVerifyFixer + "-2", time.Now(), true},
		{"GateFixerPastItsTimeoutIsNoWait", gatefixer.RoleGateFixer, time.Now().Add(-24 * time.Hour), false},
		{"VerifyFixerPastItsTimeoutIsNoWait", gatefixer.RoleVerifyFixer, time.Now().Add(-24 * time.Hour), false},
		{"GateRunnerOfAnyAgeIsAWait", runproc.RoleGate, time.Now().Add(-24 * time.Hour), true},
	} {
		record := runproc.SelfRecord(step.role)
		record.RegisteredAt = step.registeredAt
		if err := runproc.Register(runProcDir, taskLocation.WorktreeName, record); err != nil {
			t.Fatal(err)
		}
		if _, waitLive, workLive, err := readAgentActivity(taskLocation); err != nil || waitLive != step.wantLive || workLive != step.wantLive {
			t.Errorf("readAgentActivity() waitLive, workLive = %v, %v, error = %v for %s; want both %v, nil", waitLive, workLive, err, step.name, step.wantLive)
		}
	}

	// A Weaver run's verify fixer is bounded by weaver.fixer_timeout_min, 10 minutes here, below Webster's 60.
	// A fixer 30 minutes old is past Weaver's bound and within Webster's, so it tells the two bounds apart.
	writeConfigLayer := func(baseDir, module, content string) {
		path := configengine.ConfigFile(baseDir, module)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	anchorPath := taskLocation.AnchorPath()
	writeConfigLayer(anchorPath, "weaver", strings.Replace(weaverengine.ConfigTemplate(), "fixer_timeout_min: 60", "fixer_timeout_min: 10", 1))
	begunWeaver := &weaverengine.State{State: runplan.State{Batches: map[int]*runplan.BatchState{1: {Slug: "first"}}}}
	if err := weaverengine.SaveState(weaverengine.Dir(anchorPath), weaverengine.ScratchDir(anchorPath), begunWeaver); err != nil {
		t.Fatal(err)
	}
	checkWeaverVerifyFixerBound := func(stage string) {
		for _, step := range []struct {
			name         string
			registeredAt time.Time
			wantLive     bool
		}{
			{"VerifyFixerWithinWeaversBoundIsAWait", time.Now().Add(-5 * time.Minute), true},
			{"VerifyFixerPastWeaversBoundIsNoWait", time.Now().Add(-30 * time.Minute), false},
		} {
			record := runproc.SelfRecord(gatefixer.RoleVerifyFixer)
			record.RegisteredAt = step.registeredAt
			if err := runproc.Register(runProcDir, taskLocation.WorktreeName, record); err != nil {
				t.Fatal(err)
			}
			if _, waitLive, _, err := readAgentActivity(taskLocation); err != nil || waitLive != step.wantLive {
				t.Errorf("readAgentActivity() waitLive = %v, error = %v for %s %s; want %v, nil", waitLive, err, step.name, stage, step.wantLive)
			}
		}
	}
	checkWeaverVerifyFixerBound("with a begun Weaver state")

	// With Webster's state file corrupt the seam refuses, and the shipped setting naming weaver selects Weaver's bound.
	websterStatePath := filepath.Join(websterengine.Dir(anchorPath), "state.json")
	if err := os.MkdirAll(filepath.Dir(websterStatePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(websterStatePath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeConfigLayer(fabriclayout.BoltDir(taskLocation.HubPath), loomengine.ArrasModule, loomengine.TapestryConfigTemplate())
	checkWeaverVerifyFixerBound("beside a corrupt Webster state with the setting naming weaver")
}

// TestWire_CreateWorktreeClaimsTheBoardEntry asserts the closure claims the board entry before it touches the pair.
// A setter error and an entry another machine owns each fail the row, naming their cause.
// An absent entry passes the claim with nothing written, and the real setter records the claim status and no owner.
// Every row that passes the claim fails the closure on the absent fabric config, so no pair is created.
// It sets BOARD_SKIP_GIT and BOARD_SKIP_PUSH, which are process-global, so it does not call t.Parallel.
func TestWire_CreateWorktreeClaimsTheBoardEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("BOARD_SKIP_GIT", "1")
	t.Setenv("BOARD_SKIP_PUSH", "1")

	const slug = "claimed"
	const machine = "here"
	seededHub := func(t *testing.T) string {
		hub := boardkit.HubWithBoardConfig(t)
		board, err := boardengine.OpenHub(hub)
		if err != nil {
			t.Fatalf("OpenHub: %v", err)
		}
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed: %v", err)
		}
		return hub
	}
	tests := []struct {
		name string
		// beam is the beam project the task belongs to, which a board write cannot seed; empty reads a root task.
		beam string
		// set replaces the owner setter; nil keeps the real one over the hub's board.
		set func(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error)
		// landing replaces the beam landing seams; nil keeps the real ones, which read the seeded task.
		landing *landingSeams
		// wantErr lists substrings the row's error carries; empty wants the absent fabric config.
		wantErr []string
		// wantStatus is the seeded entry's status after the call, whose recorded owner stays empty; empty skips the read.
		wantStatus string
	}{
		{
			name: "SetterErrorFailsTheRow",
			set: func(boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
				return boardengine.OwnerWrite{}, errors.New("push refused")
			},
			wantErr: []string{"push refused", slug},
		},
		{
			name: "EntryOwnedElsewhereFailsTheRow",
			set: func(boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
				return boardengine.OwnerWrite{Lost: map[string]string{slug: "there"}}, nil
			},
			wantErr: []string{`"there"`, "`lym adopt root`"},
		},
		{
			name: "EntryOwnedElsewhereInABeamNamesTheBeam",
			beam: "some-beam",
			set: func(boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
				return boardengine.OwnerWrite{Lost: map[string]string{slug: "there"}}, nil
			},
			wantErr: []string{`"there"`, "`lym adopt some-beam`"},
		},
		{
			name: "AbsentEntryPassesTheClaimWithNothingWritten",
			set: func(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
				if req.Machine != machine || len(req.Slugs) != 1 || req.Slugs[0] != slug || req.Claim != "starting · Worktree-Create" || req.Takeover {
					return boardengine.OwnerWrite{}, fmt.Errorf("claim request = %+v; want %q's Worktree-Create claim for %q with no takeover", req, machine, slug)
				}
				return boardengine.OwnerWrite{}, nil
			},
		},
		{
			name: "BeamProjectWithNoPairReachesTheCreateAndNotAPrecondition",
			set: func(boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
				return boardengine.OwnerWrite{}, nil
			},
			landing: &landingSeams{
				Project: func() (bool, error) { return true, nil },
			},
		},
		{
			name:       "RealSetterRecordsTheClaimStatusAlone",
			wantStatus: "starting · Worktree-Create",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub := seededHub(t)
			location := &lymcwd.Location{RepoName: "example", HubPath: hub, WorktreeName: "hub-repo", AnchorRel: "."}
			c := &battenCLI{}
			if err := c.wire(location, slug); err != nil {
				t.Fatalf("wire() error = %v; want nil", err)
			}
			c.owner = hubOwnerSeams(location)
			c.owner.Machine = func() (string, error) { return machine, nil }
			if tt.beam != "" {
				c.owner.Read = func() (boardengine.Owners, error) {
					return boardengine.Owners{Entries: map[string]boardengine.OwnerEntry{
						tt.beam: {IsProject: true, Beam: true},
						slug:    {IsTask: true},
					}}, nil
				}
				c.owner.ParentOf = func(string) (string, error) { return tt.beam, nil }
			}
			if tt.set != nil {
				c.owner.Set = tt.set
			}
			if tt.landing != nil {
				c.beam = *tt.landing
			}

			err := c.env.CreateWorktree(context.Background(), holdNothing)

			if err == nil {
				t.Fatal("CreateWorktree() error = nil; want a failed row")
			}
			wantErr := tt.wantErr
			if len(wantErr) == 0 {
				wantErr = []string{configengine.ConfigFile(fabriclayout.BoardDir(hub), "fabric")}
			}
			for _, want := range wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("CreateWorktree() error = %q; want it to carry %q", err.Error(), want)
				}
			}
			if tt.wantStatus == "" {
				return
			}
			board, openErr := boardengine.OpenHub(hub)
			if openErr != nil {
				t.Fatalf("OpenHub: %v", openErr)
			}
			task, found, getErr := board.GetTask(slug)
			if getErr != nil || !found || task.Status == nil || *task.Status != tt.wantStatus || task.OwnerMachine != "" {
				t.Errorf("entry = %+v, found %v, err %v; want status %q and no recorded owner", task, found, getErr, tt.wantStatus)
			}
		})
	}
}
