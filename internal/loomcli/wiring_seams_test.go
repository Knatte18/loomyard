package loomcli

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// intentionallyNil maps each shedrecipe.Env field path that wire leaves nil to the reason.
// Seams whose nil is a documented default are already skipped, so only wire's own gaps are listed.
var intentionallyNil = map[string]string{
	"Landing.BaseCommand":                 "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.VerifyHold":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.GateTiers":                   "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.GateRunsWhole":               "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.GateNarrowingTrusted":        "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.OpenFabric":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.OpenParentFabric":            "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.TaskHead":                    "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Shuttle":                     "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.DriftVerdict":                "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Rulings":                     "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.EnginesRun":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Lock.Store":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Lock.Owner":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Lock.PauseRequested":         "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.ReadParentTips":              "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.HoldsWork":                   "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.ChangedPaths":                "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.MergeBase":                   "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.AutorunApproval":             "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.FixerSeats":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.LineChange":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.IsTestFile":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.RowEntry":                    "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.TaskRemoteTip":               "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.IsAncestor":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.CodeReviewOff":               "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Queue":                       "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.RecordsHead":                 "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.NewestLanding":               "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.MergesClean":                 "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Backstop.ParentHolds":        "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Backstop.UpstreamLacks":      "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Backstop.WriteLanding":       "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.DetachState":                 "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.MemberDeps":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Gather.Runs":                 "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Gather.Now":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Gather.Sleep":                "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.WriteLedgerLanding":          "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.RecordsToHold":               "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.BuildChain":                  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.FirstParent":                 "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Detach.WriteMarker":          "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Detach.RemoveMarker":         "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Detach.Checkout":             "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.Detach.Restore":              "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.Mode":            "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.Origin":          "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.API":             "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.PushTask":        "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.CommitsMissing":  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.TaskHasCommits":  "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.DirtyPaths":      "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.PauseCovered":    "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.Now":             "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.Sleep":           "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.RecordChanges":   "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.CommitRecord":    "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.BeamRecord":      "beam-only seam, filled by run.go for a recipe with a Beam-Await row",
	"Landing.PullRequest.DropBeamRecord":  "beam-only seam, filled by run.go for a recipe with a Beam-Await row",
	"Landing.PullRequest.MailAgent":       "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.Sessions":        "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.SessionLive":     "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"Landing.PullRequest.RegisterSession": "Env.Landing is assembled in run.go, because its constructors open the fabric pair eagerly",
	"DarnTable":                           "darn-only seam, filled by wire for a darn seed",
	"Darn.Commit":                         "darn-only seam, filled by wire for a darn seed",
	"Darn.LatestOutcome":                  "darn-only seam, filled by wire for a darn seed",
	"Darn.CheckRecord":                    "darn-only seam, filled by wire for a darn seed",
	"Darn.BranchCommits":                  "darn-only seam, filled by wire for a darn seed",
	"Darn.CommittedRecord":                "darn-only seam, filled by wire for a darn seed",
	"CreateWorktree":                      "batten-only seam, filled by battencli",
	"ExecutableSetting":                   "no tapestry or darn row is a Command row; battencli alone fills it",
	"Command.TaskDir":                     "no tapestry or darn row is a Command row; battencli alone fills it",
	"Command.Title":                       "no tapestry or darn row is a Command row; battencli alone fills it",
	"Command.LogPath":                     "no tapestry or darn row is a Command row; battencli alone fills it",
	"Command.Run":                         "no tapestry or darn row is a Command row; battencli alone fills it",
	"InnerRun.Spawn":                      "batten-only seam, filled by battencli",
	"InnerRun.ResolveStatus":              "batten-only seam, filled by battencli",
	"InnerRun.ReadStatus":                 "batten-only seam, filled by battencli",
	"InnerRun.ReadDecision":               "batten-only seam, filled by battencli",
	"InnerRun.DriverAlive":                "batten-only seam, filled by battencli",
	"InnerRun.DriverStrand":               "batten-only seam, filled by battencli",
	"InnerRun.ChildRunLockHeld":           "batten-only seam, filled by battencli",
	"InnerRun.ReviveStrands":              "batten-only seam, filled by battencli",
	"InnerRun.ArbiterInFlight":            "batten-only seam, filled by battencli",
	"InnerRun.PauseRequested":             "batten-only seam, filled by battencli",
	"InnerRun.MarkWatched":                "batten-only seam, filled by battencli",
	"InnerRun.OrchStrandRecorded":         "batten-only seam, filled by battencli",
	"InnerRun.StopReport":                 "batten-only seam, filled by battencli",
	"InnerRun.ChildProgress":              "batten-only seam, filled by battencli",
	"SeedChild.ReadBoardType":             "batten-only seam, filled by battencli",
	"SeedChild.ChildDriver":               "batten-only seam, filled by battencli",
	"SeedChild.WriteSeed":                 "batten-only seam, filled by battencli",
	"SeedChild.CommitSeed":                "batten-only seam, filled by battencli",
	"SeedChild.PushSeed":                  "batten-only seam, filled by battencli",
	"SeedChild.MarkWatched":               "batten-only seam, filled by battencli",
	"SeedChild.ReadRunSettings":           "batten-only seam, filled by battencli",
	"SeedChild.PrepareRunSettings":        "batten-only seam, filled by battencli",
	"SeedChild.LayLocalOverride":          "batten-only seam, filled by battencli",
	"SeedChild.WriteLocalOverride":        "batten-only seam, filled by battencli",
	"SeedChild.RemoveLocalOverrides":      "batten-only seam, filled by battencli",
	"InnerRun.ParentLock":                 "batten-only seam, filled by battencli",
	"Teardown.Shutdown":                   "batten-only seam, filled by battencli",
	"Teardown.Remove":                     "batten-only seam, filled by battencli",
	"Land.ParentBranch":                   "batten-only seam, filled by battencli",
	"Land.PrimeBranch":                    "batten-only seam, filled by battencli",
	"Land.PrimeDirty":                     "batten-only seam, filled by battencli",
	"Land.Pull":                           "batten-only seam, filled by battencli",
	"Land.Landing":                        "batten-only seam, filled by battencli",
	"Land.RunDeploy":                      "batten-only seam, filled by battencli",
	"Land.RecordAreaDeploy":               "batten-only seam, filled by battencli",
	"Land.LandedOnOrigin":                 "batten-only seam, filled by battencli",
	"Land.PushLanded":                     "batten-only seam, filled by battencli",
	"Pawl.SetStatus":                      "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.EntryProducer":                  "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.OwnedElsewhere":                 "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.MarkBeam":                       "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.SpawnPush":                      "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.RegenerateWorkspace":            "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.StopDobby":                      "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.StartDobby":                     "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.StartCommand":                   "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.DobbyLive":                      "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.Recheck":                        "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.HandOff":                        "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.ReadyStands":                    "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.StampWake":                      "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.Notify":                         "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.Autonomous":                     "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.HoldsCommits":                   "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.WorkRemains":                    "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.Down":                           "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.Now":                            "pawl-only seam, filled by wire for a pawl seed",
	"Pawl.Sleep":                          "pawl-only seam, filled by wire for a pawl seed",
	"Land.ChildLanded":                    "batten-only seam, filled by battencli",
	"Land.PruneBoard":                     "batten-only seam, filled by battencli",
	"Land.LandLock.Acquire":               "batten-only seam, filled by battencli",
	"Land.FrictionHandOff.Enabled":        "batten-only seam, filled by battencli",
	"Land.FrictionHandOff.Copy":           "batten-only seam, filled by battencli",
	"Land.FrictionHandOff.Lock.Acquire":   "batten-only seam, filled by battencli",
	"Land.PauseRequested":                 "batten-only seam, filled by battencli",
	"Land.Notices.OrchStrandRecorded":     "batten-only seam, filled by battencli",
	"Land.Notices.BattenHistoryLen":       "batten-only seam, filled by battencli",
	"PrimeLock.Acquire":                   "batten-only seam, filled by battencli",
	"Sampler.Spec":                        "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.Sessions":                    "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.SessionLive":                 "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.RegisterSession":             "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.Stamp":                       "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.DirtyPaths":                  "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.CheckRecord":                 "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.MailAgent":                   "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.PauseCovered":                "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.Now":                         "sampler-only seam, filled by wire for a sampler seed",
	"Sampler.Sleep":                       "sampler-only seam, filled by wire for a sampler seed",
	"AheadCheck.SnapshotWait":             "filled by the AheadCheck entry from the setting its row names",
	"AheadCheck.Now":                      "filled by the AheadCheck entry from Env.Now",
	"DependencyAwait.MergeParent":         "filled by the DependencyAwait entry from Env.Landing",
	"DependencyAwait.AlignTip":            "filled by the DependencyAwait entry from Env.Landing",
	"DependencyAwait.Recapture":           "filled by the DependencyAwait entry from Env.Drift",
	"DependencyAwait.PlanGate":            "filled by the DependencyAwait entry from Env.PlanIndex",
	"DependencyAwait.Realign":             "filled by the DependencyAwait entry from Env.Landing",
	"DependencyAwait.RealignCap":          "filled by the DependencyAwait entry from the setting its row names",
}

// TestWire_EverySeamFilled pins that wire fills every shedrecipe.Env seam, VerifyHold among them.
// The batten-only seams are the exception.
//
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

	loc := hubLocation(t, "pair", ".")

	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(loc, loc.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}

	// GateFixer may legally stay nil, so this assertion checks that wire fills it.
	if c.env.GateFixer == nil {
		t.Error("GateFixer is nil; want it set after wire()")
	}
	if !c.runner.HasReplyProbe() {
		t.Error("runner.HasReplyProbe() = false; want the reply probe wired by wire()")
	}
	if !c.runner.HasGateWaits() {
		t.Error("runner.HasGateWaits() = false; want the gate-wait reader wired by wire()")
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
}
