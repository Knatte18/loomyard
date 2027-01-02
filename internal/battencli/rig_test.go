// rig_test.go holds the receivers the package's unit tests run over and the helpers that arrange them:
// a receiver of no-op seams, one wired over a bare prime, and the status, seed and board files they read.
// It also holds the package's fakes and recorders of the seams those tests drive.

package battencli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// holdNothing is a battenshed.HoldPrimeLock that takes no lock,
// for a Worktree-Create closure run directly, outside the row that owns the prime lock.
func holdNothing() (func(), error) { return func() {}, nil }

// countingHold counts the takes and releases of a prime lock, and fails every take with err when err is set.
// Its hold method is the battenshed.HoldPrimeLock.
type countingHold struct {
	takes    int
	releases int
	err      error
}

// hold takes the lock, counting the take, and returns a release that counts itself.
func (h *countingHold) hold() (func(), error) {
	h.takes++
	if h.err != nil {
		return nil, h.err
	}
	return func() { h.releases++ }, nil
}

// newFakeReceiver builds a *battenCLI whose Env is filled entirely with fakes that perform no real I/O.
// It is rooted in a fresh t.TempDir().
// shutdown, when non-nil, replaces the default no-op Teardown.Shutdown closure.
func newFakeReceiver(t *testing.T, shutdown func(ctx context.Context) (string, error)) *battenCLI {
	t.Helper()
	dir := t.TempDir()

	c := &battenCLI{
		location: &lymcwd.Location{RepoName: "example", HubPath: dir, WorktreeName: "hub-repo", AnchorRel: "."},
		slug:     "some-slug",
		// A test that keeps a lock held needs no longer wait than this.
		probeGrace: time.Millisecond,
	}
	// The driver reads fabric's push timing, so the fake hub keeps a fabric config in its Bolt checkout.
	// A config load takes that checkout as its base layer once the directory exists, which a pause record alone brings about.
	boltDir := fabriclayout.BoltDir(c.location.HubPath)
	if err := os.MkdirAll(configengine.ConfigDir(boltDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configengine.ConfigFile(boltDir, "fabric"), []byte(fabricengine.ConfigTemplate()), 0o644); err != nil {
		t.Fatal(err)
	}
	// The fake receiver has no origin, so its reconcile finds nothing.
	c.reconcile = func(string) (fabriclayout.OriginReport, error) { return fabriclayout.OriginReport{}, nil }
	// The fake receiver has no git pair, so the run's records commit through stubs that find nothing to commit.
	c.recordsDeps = func() commitStatusDeps {
		return commitStatusDeps{
			MergeActive: func() (bool, error) { return false, nil },
			Commit:      func(string) (bool, error) { return false, nil },
			StartPush:   func() bool { return false },
		}
	}
	c.shedPaths = shedbuild.ShedPaths{
		StatusPath:     filepath.Join(dir, "status.json"),
		LockPath:       filepath.Join(dir, "run.lock"),
		StatusLockPath: filepath.Join(dir, "status.json.lock"),
	}

	if shutdown == nil {
		shutdown = func(ctx context.Context) (string, error) { return "", nil }
	}
	// Run-Shed's check stats the child's status file, so the fake child keeps one.
	if err := os.WriteFile(filepath.Join(dir, "loom-status.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	c.env = shedrecipe.Env{
		Slug:       c.slug,
		ScratchDir: dir,
		PrimeLock: battenshed.PrimeLock{
			Path: filepath.Join(dir, "prime.lock"),
			Acquire: func() (func() error, bool, error) {
				return func() error { return nil }, true, nil
			},
		},
		CreateWorktree: func(context.Context, battenshed.HoldPrimeLock) error { return nil },
		Teardown: battenshed.TeardownDeps{
			Shutdown: shutdown,
			Remove:   func(ctx context.Context) error { return nil },
		},
		InnerRun: battenshed.InnerRunDeps{
			Spawn: func(ctx context.Context) error { return nil },
			ResolveStatus: func() (string, string, error) {
				return filepath.Join(dir, "loom-status.json"), filepath.Join(dir, "loom-status.json.lock"), nil
			},
			ReadStatus: func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
				return shedengine.Status{State: shedengine.StateDone}, true, nil
			},
		},
		// A run resumed from a status file already past Seed-Child calls none of the SeedChild seams.
		// Some are still filled because the recipe registry requires them non-nil.
		SeedChild: battenshed.SeedChildDeps{
			ReadBoardType:      func(ctx context.Context) (string, error) { return "", nil },
			ReadRunSettings:    func(ctx context.Context) (battenshed.RunSettings, error) { return battenshed.RunSettings{}, nil },
			PrepareRunSettings: func(settings battenshed.RunSettings) (map[string][]byte, error) { return nil, nil },
			LayLocalOverride: func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
				return nil, nil, false, nil
			},
			WriteLocalOverride:   func(ctx context.Context, module string, document []byte) error { return nil },
			RemoveLocalOverrides: func(ctx context.Context, modules []string) ([]string, error) { return nil, nil },
			WriteSeed:            func(ctx context.Context, recipe string) error { return nil },
			CommitSeed:           func(ctx context.Context) error { return nil },
			PushSeed:             func(ctx context.Context) error { return nil },
		},
		// A parent off the prime's branch skips the pull and deploy, so the Land fakes have nothing to read.
		Land: battenshed.LandDeps{
			ChildLanded:  func() (bool, error) { return true, nil },
			ParentBranch: func() (string, error) { return "feature", nil },
			PrimeBranch:  func() (string, error) { return "main", nil },
			PrimeDirty:   func() ([]string, error) { return nil, nil },
			Pull:         func(ctx context.Context) (string, error) { return "", nil },
			Landing:      func() (battenshed.LandingSettings, error) { return battenshed.LandingSettings{}, nil },
			RunDeploy: func(context.Context, string, string, time.Duration) (battenshed.DeployResult, error) {
				return battenshed.DeployResult{}, nil
			},
			PruneBoard:     func() error { return nil },
			PauseRequested: func() (bool, error) { return false, nil },
			LandLock: battenshed.PrimeLock{
				Path: filepath.Join(dir, "land.lock"),
				Acquire: func() (func() error, bool, error) {
					return func() error { return nil }, true, nil
				},
			},
		},
	}
	c.env.Setting = func(module, key string) (any, error) { return false, nil }
	c.env.ExecutableSetting = func(module, key string) (any, error) { return "", nil }
	c.env.SettingKnown = func(module, key string) error { return nil }
	c.env.Resume = "lym batten run some-slug"
	c.untilStop = inProcessUntilStop(t, c)
	return c
}

// runCommand returns the run verb without its flags, taking exactly one slug.
// It sets c.spec to the spec built for that verb.
func runCommand(c *battenCLI) *cobra.Command {
	spec := c.specFor("run")
	c.spec = &spec
	cmd := c.runCmd()
	cmd.Args = cobra.ExactArgs(1)
	return cmd
}

// writeStatus writes st as c's status file without taking its lock.
// The test owns the file before any verb runs, so no lock is needed.
func writeStatus(t *testing.T, c *battenCLI, st shedengine.Status) {
	t.Helper()
	if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, st); err != nil {
		t.Fatalf("writeStatus: %v", err)
	}
}

// newPreDriveReceiver returns a fake receiver.
// Its pre-drive check reads the real cancel lock and seed under its location.
func newPreDriveReceiver(t *testing.T) *battenCLI {
	t.Helper()
	c := newFakeReceiver(t, nil)
	c.guard = startGuard{Lock: func() (cancelMarkerReading, error) { return readCancelLock(c.location, c.slug) }}
	c.preDrive = c.preDriveCheck
	return c
}

// writeBattenSeed writes the seed of a batten run of the receiver's slug.
func writeBattenSeed(t *testing.T, c *battenCLI) {
	t.Helper()
	if err := shedrun.WriteSeed(c.location, c.slug, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the seed: %v", err)
	}
}

// requireNoStatus fails the test when the receiver's status file exists.
func requireNoStatus(t *testing.T, c *battenCLI) {
	t.Helper()
	if _, err := os.Stat(c.shedPaths.StatusPath); !os.IsNotExist(err) {
		t.Errorf("stat of the status file = %v; want it absent after the refusal", err)
	}
}

// intentionallyNil maps each shedrecipe.Env field path wire leaves nil to the reason.
// It lists none of the paths `envkit.NilSeams` skips.
// batten wires only its own producers, so every loom seam of shedrecipe.Env stays nil here.
var intentionallyNil = map[string]string{
	"VerifyCommand":                       "loom-only seam, batten runs no verify gate",
	"VerifyHold":                          "loom-only seam, batten runs no verify gate",
	"GateConfig":                          "loom-only seam, batten runs no verify gate",
	"GuardCommand":                        "loom-only seam, batten runs no guard pass",
	"CommentLintExtensions":               "loom-only seam, batten runs no verify gate",
	"FormatStep":                          "loom-only seam, batten runs no row whose agents write code",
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
	"Pawl.HoldsCommits":                   "loom-only seam, batten runs no pawl row",
	"Pawl.WorkRemains":                    "loom-only seam, batten runs no pawl row",
	"Pawl.Down":                           "loom-only seam, batten runs no pawl row",
	"Pawl.Now":                            "loom-only seam, batten runs no pawl row",
	"Pawl.Sleep":                          "loom-only seam, batten runs no pawl row",
	"Seats":                               "loom-only seam, batten runs no seat table",
	"Models":                              "loom-only seam, batten resolves no seat model",
	"WeaverRun":                           "loom-only seam, batten runs no weaver",
	"WeaverDeps.Runner":                   "loom-only seam, batten runs no weaver",
	"WeaverDeps.Fixer":                    "loom-only seam, batten runs no weaver",
	"WeaverDeps.Deliver":                  "loom-only seam, batten runs no weaver",
	"WeaverDeps.Reed":                     "loom-only seam, batten runs no weaver",
	"WeaverDeps.CommitRecords":            "loom-only seam, batten runs no weaver",
	"WeaverDeps.RecordsHead":              "loom-only seam, batten runs no weaver",
	"WeaverDeps.Geom.Index":               "loom-only seam, batten runs no weaver",
	"WeaverDeps.Geom.VerifyHold":          "loom-only seam, batten runs no weaver",
	"RunState.StateHistory":               "loom-only seam, batten runs no weaver",
	"RunState.TaskHead":                   "loom-only seam, batten runs no weaver",
	"RunState.LiveStrands":                "loom-only seam, batten runs no weaver",
	"PlanIndex":                           "loom-only seam, batten has no plan segment",
	"ApproveDiscussion":                   "loom-only seam, batten has no discussion segment",
	"SeedDiscussedRecord":                 "loom-only seam, batten has no Motif block",
	"Landing.BaseCommand":                 "loom-only seam, batten lands no branch",
	"Landing.VerifyHold":                  "loom-only seam, batten lands no branch",
	"Landing.GateConfig":                  "loom-only seam, batten lands no branch",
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
	"Landing.ChangedPaths":                "loom-only seam, batten lands no branch",
	"Landing.MergeBase":                   "loom-only seam, batten lands no branch",
	"Landing.PathsAt":                     "loom-only seam, batten lands no branch",
	"Landing.AutorunApproval":             "loom-only seam, batten lands no branch",
	"Landing.FixerSeats":                  "loom-only seam, batten lands no branch",
	"Landing.LineChange":                  "loom-only seam, batten lands no branch",
	"Landing.CodeFileAt":                  "loom-only seam, batten lands no branch",
	"Landing.IsTestFile":                  "loom-only seam, batten lands no branch",
	"Landing.RowEntry":                    "loom-only seam, batten lands no branch",
	"Landing.TaskRemoteTip":               "loom-only seam, batten lands no branch",
	"Landing.IsAncestor":                  "loom-only seam, batten lands no branch",
	"Landing.Queue":                       "loom-only seam, batten lands no branch",
	"Landing.QueueRunID":                  "loom-only seam, batten lands no branch",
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
	"Landing.Hold.Actions":                "loom-only seam, batten lands no branch",
	"Landing.Hold.ShowStatus":             "loom-only seam, batten lands no branch",
	"Landing.WriteLedgerLanding":          "loom-only seam, batten lands no branch",
	"Landing.RecordsToHold":               "loom-only seam, batten lands no branch",
	"Landing.BuildChain":                  "loom-only seam, batten lands no branch",
	"Landing.FirstParent":                 "loom-only seam, batten lands no branch",
	"Landing.Detach.WriteMarker":          "loom-only seam, batten lands no branch",
	"Landing.Detach.RemoveMarker":         "loom-only seam, batten lands no branch",
	"Landing.Detach.Checkout":             "loom-only seam, batten lands no branch",
	"Landing.Detach.Tree":                 "loom-only seam, batten lands no branch",
	"Landing.Detach.Discard":              "loom-only seam, batten lands no branch",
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
	"CarryOver":                           "loom-only seam, batten runs no review segment",
	"Rework.ArchiveRunRecord":             "loom-only seam, batten has no rework segment",
	"DarnTable":                           "darn-only seam, batten has no darn segment",
	"Darn.Commit":                         "darn-only seam, batten has no darn segment",
	"Darn.LatestOutcome":                  "darn-only seam, batten has no darn segment",
	"Darn.CheckRecord":                    "darn-only seam, batten has no darn segment",
	"Darn.BranchCommits":                  "darn-only seam, batten has no darn segment",
	"Darn.CommittedRecord":                "darn-only seam, batten has no darn segment",
	"Darn.ForgetWriterCommit":             "darn-only seam, batten has no darn segment",
	"Darn.RecordWriterCommit":             "darn-only seam, batten has no darn segment",
	"Darn.SwitchProfile":                  "darn-only seam, batten has no darn segment",
	"Darn.EarlierSwitch":                  "darn-only seam, batten has no darn segment",
	"EntryLabels":                         "darn-only seam, batten has no red-first gate",
	"RedFirstCommand":                     "darn-only seam, batten has no red-first gate",
	"UnfilledFollowup":                    "loom-only seam, batten has no followup gate",
	"DiscussionHistory":                   "loom-only seam, batten wires no loom record",
	"RecordWrite.ReadEntry":               "loom-only seam, batten wires no loom record",
	"RecordWrite.ReadStored":              "loom-only seam, batten wires no loom record",
	"RecordWrite.Commit":                  "loom-only seam, batten wires no loom record",
	"RecordWrite.LockRecord":              "loom-only seam, batten wires no loom record",
	"RecordSeed.ReadStored":               "loom-only seam, batten wires no loom record",
	"RecordSeed.Commit":                   "loom-only seam, batten wires no loom record",
	"RecordSeed.ReadSeed":                 "loom-only seam, batten wires no loom record",
	"RecordSeed.LockRecord":               "loom-only seam, batten wires no loom record",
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
	"GoalInterview":                       "loom-only seam, batten has no discussion segment",
	"GoalApproval.Deps.Approved":          "loom-only seam, batten has no discussion segment",
	"GoalApproval.Deps.Settle":            "loom-only seam, batten has no discussion segment",
	"GoalApproval.Table":                  "loom-only seam, batten has no discussion segment",
	"GoalApproval.PrepareSession":         "loom-only seam, batten has no discussion segment",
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
	"RaddleFile.Parked":                   "raddle-only seam, batten runs no raddle row",
	"RaddleFile.Notify":                   "raddle-only seam, batten runs no raddle row",
	"RaddleFile.EndEntry":                 "raddle-only seam, batten runs no raddle row",
	"RaddleFile.Commit":                   "raddle-only seam, batten runs no raddle row",
	"DossierFile.ChangedPaths":            "darn-only seam, batten runs no DossierFile row",
	"DossierFile.MakeDossier":             "darn-only seam, batten runs no DossierFile row",
	"TaskChangedPaths":                    "darn-only seam, batten runs no NoChangeCheck row",
	"LostChecks":                          "seam of the recipes that review code, batten runs no LostChecks row",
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

// writeBoardHub writes the board of the hub at location: board.json holding boardJSON.
// It also writes the Bolt checkout's board config, which names defaultRecipe when that is not empty.
func writeBoardHub(t *testing.T, location *lymcwd.Location, defaultRecipe, boardJSON string) {
	t.Helper()
	boltDir := fabriclayout.BoltDir(location.HubPath)
	if err := os.MkdirAll(configengine.ConfigDir(boltDir), 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	config := "readme: Home.md\n"
	if defaultRecipe != "" {
		config = "default_recipe: " + defaultRecipe + "\n"
	}
	if err := os.WriteFile(configengine.ConfigFile(boltDir, "board"), []byte(config), 0o644); err != nil {
		t.Fatalf("write the board config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fabriclayout.BoardDir(location.HubPath), "board.json"), []byte(boardJSON), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
}

// fakeOwners is a working in-memory stand-in for the hub's board:
// it serves the owners it holds and records every pull and every owner write.
type fakeOwners struct {
	// machine is the name Machine returns; machineErr, when set, replaces it.
	machine    string
	machineErr error
	// identity is what Identity returns; its zero value reads as the machine named by machine.
	identity machinename.Identity
	// pullErr is what Pull returns.
	pullErr error
	// owners is what Read returns, and a prime write lands in its Prime.
	owners  boardengine.Owners
	readErr error
	// primeSetErr, when set, fails the prime write.
	primeSetErr error
	// primeLostTo, when set, makes a prime write lose to that machine's claim, which then stands.
	primeLostTo string

	pulls int
	// sets lists the writes in order, as "prime" and "slug:<slug>".
	sets []string
	// requests holds the owner requests in the order of sets.
	requests []boardengine.OwnerRequest
}

// seams returns the owner seams over the fake.
// ParentOf answers some-beam for some-slug when the owners hold that beam, and the prime for every other entry.
func (f *fakeOwners) seams() ownerSeams {
	return ownerSeams{
		Machine: func() (string, error) { return f.machine, f.machineErr },
		Identity: func() (machinename.Identity, error) {
			if f.machineErr != nil {
				return machinename.Identity{}, f.machineErr
			}
			if f.identity.Name == "" {
				identity := f.identity
				identity.Name = f.machine
				return identity, nil
			}
			return f.identity, nil
		},
		Pull: func() error { f.pulls++; return f.pullErr },
		Read: func() (boardengine.Owners, error) { return f.owners, f.readErr },
		ParentOf: func(slug string) (string, error) {
			if _, held := f.owners.Entries["some-beam"]; held && slug == "some-slug" {
				return "some-beam", nil
			}
			return "", nil
		},
		Set: f.set,
	}
}

// set records the owner write req and returns its outcome.
// Of the owners the fake holds, it changes Prime alone, on a prime write.
func (f *fakeOwners) set(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
	f.requests = append(f.requests, req)
	if req.Prime {
		f.sets = append(f.sets, "prime")
		if f.primeSetErr != nil {
			return boardengine.OwnerWrite{}, f.primeSetErr
		}
		if f.primeLostTo != "" {
			f.owners.Prime = f.primeLostTo
			return boardengine.OwnerWrite{Lost: map[string]string{boardengine.OwnerWritePrime: f.primeLostTo}}, nil
		}
		f.owners.Prime = req.Machine
	}
	for _, slug := range req.Slugs {
		f.sets = append(f.sets, "slug:"+slug)
	}
	return boardengine.OwnerWrite{}, nil
}

// ownedBy returns the owners of a hub with the given prime owner.
// The hub holds one task, some-slug, in the given run state, inside the beam project some-beam, recording owner.
func ownedBy(prime, owner string, runHeld bool) boardengine.Owners {
	return boardengine.Owners{
		Prime: prime,
		Entries: map[string]boardengine.OwnerEntry{
			"some-beam": {Owner: owner, IsProject: true, Beam: true},
			"some-slug": {IsTask: true, RunHeld: runHeld},
		},
	}
}

// fakeReadopt is a working stand-in for the re-adoption seams.
// It answers what it holds and records each re-adoption step call in order;
// it also records each notice and each failed-stop commit.
type fakeReadopt struct {
	gone         bool
	goneErr      error
	report       fabriclayout.OriginReport
	reconcileErr error
	pruneErr     error
	addErr       error

	tags            []fabriclayout.RecordsTag
	tagsErr         error
	branchFile      []byte
	branchFileFound bool
	upstream        bool
	taskBranchGone  bool
	// reviewed is the branch the run's task reviews, empty for any other task.
	reviewed string

	// calls lists the re-adoption step calls in order.
	calls []string
	// notices lists the lines posted to the run's parent.
	notices []string
	// commitFailed counts the commits of a failed stop.
	commitFailed int
}

// fakeRecordsRoot is the records repository root the fake names in a way forward.
const fakeRecordsRoot = "/records"

// seams returns the re-adoption seams over the fake.
func (f *fakeReadopt) seams() readoptSeams {
	return readoptSeams{
		Gone: func(string) (bool, error) {
			f.calls = append(f.calls, "gone")
			return f.gone, f.goneErr
		},
		Reconcile: func(string) (fabriclayout.OriginReport, error) {
			f.calls = append(f.calls, "reconcile")
			return f.report, f.reconcileErr
		},
		Prune: func() error {
			f.calls = append(f.calls, "prune")
			return f.pruneErr
		},
		Add: func(string) error {
			f.calls = append(f.calls, "add")
			return f.addErr
		},
		SpawnPush: func(string) error {
			f.calls = append(f.calls, "push")
			return nil
		},
		Notice: func(_, line string) error {
			f.notices = append(f.notices, line)
			return nil
		},
		CommitFailed: func(string, string) error {
			f.commitFailed++
			return nil
		},
		RecordsRoot: func() (string, error) { return fakeRecordsRoot, nil },
		Tags:        func(string) ([]fabriclayout.RecordsTag, error) { return f.tags, f.tagsErr },
		BranchFile:  func(string, string) ([]byte, bool, error) { return f.branchFile, f.branchFileFound, nil },
		Upstream:    func(string) (bool, error) { return f.upstream, nil },
		TaskBranch:  func(slug string) (string, error) { return slug, nil },
		TaskBranchGone: func(string) (bool, error) {
			return f.taskBranchGone, nil
		},
		Reviewed: func(string) (string, error) { return f.reviewed, nil },
	}
}

// codeTipCalls counts what a settleCodeTip call did through its deps.
type codeTipCalls struct {
	fetch, push, giveUp, fastForward int
}

var cleanupNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// cleanupFixture is one slug's on-disk and committed state.
type cleanupFixture struct {
	slug string
	// runState is the state of the records run directory's status; empty means no records run directory.
	runState string
	// rawStatus, when set, is written as the status file instead of a marshalled runState.
	rawStatus string
	// scratchAge, when positive, creates the scratch directory with every entry modified that long before cleanupNow.
	scratchAge time.Duration
	// freshLocks leaves the scratch lock files modified at cleanupNow, whatever scratchAge is.
	freshLocks bool
	// locksOnly leaves every file but the lock files out of the scratch directory.
	locksOnly bool
	// committedStatus is the state the records HEAD holds for the slug; empty means none.
	committedStatus string
	// committedSeed reports whether the records HEAD holds the slug's seed.
	committedSeed bool
}

// cleanupStubs records what cleanup asked of its deps.
type cleanupStubs struct {
	committed map[string][]byte
	// committedErr, when set, is what the Committed stub returns.
	committedErr error
	// commitErr, when set, is what the Commit stub fails with, recording no commit.
	commitErr  error
	commits    [][]string
	messages   []string
	spawns     int
	spawnErr   error
	commitHook func()
	// discards lists the slugs the discardTaskBranch stub was asked to remove, and discardErr is what it fails with.
	discards   []string
	discardErr error
	// pairLocal and pairOnOrigin are what the PairStands stub reports; pairErr fails it.
	pairLocal    bool
	pairOnOrigin bool
	pairErr      error
}

// discardTaskBranch stands in for the task branch removal of a done run.
func (s *cleanupStubs) discardTaskBranch(slug string) error {
	s.discards = append(s.discards, slug)
	return s.discardErr
}

// newCleanupStubs returns stubs that hold no committed file.
func newCleanupStubs() *cleanupStubs {
	return &cleanupStubs{committed: map[string][]byte{}}
}

// deps returns the cleanup seams over the stubs.
func (s *cleanupStubs) deps() cleanupDeps {
	return cleanupDeps{
		Committed: func(relPath string) ([]byte, bool, error) {
			data, found := s.committed[relPath]
			return data, found, s.committedErr
		},
		Commit: func(relPaths []string, msg string) (bool, error) {
			if s.commitHook != nil {
				s.commitHook()
			}
			if s.commitErr != nil {
				return false, s.commitErr
			}
			s.commits = append(s.commits, relPaths)
			s.messages = append(s.messages, msg)
			return true, nil
		},
		Spawn: func() error {
			s.spawns++
			return s.spawnErr
		},
		Now: func() time.Time { return cleanupNow },
		PairStands: func(string) (bool, bool, error) {
			return s.pairLocal, s.pairOnOrigin, s.pairErr
		},
	}
}

// buildCleanupFixture lays fixture out under location and registers its committed state with stubs.
func buildCleanupFixture(t *testing.T, location *lymcwd.Location, stubs *cleanupStubs, fixture cleanupFixture) {
	t.Helper()
	slug := fixture.slug

	if fixture.runState != "" || fixture.rawStatus != "" {
		status := []byte(fixture.rawStatus)
		if fixture.rawStatus == "" {
			status = statusJSON(t, fixture.runState)
		}
		writeCleanupFile(t, shedrun.StatusFile(location, slug), status)
		writeCleanupFile(t, shedrun.SeedFile(location, slug), []byte("{}"))
		stubs.committed[shedrun.SeedRel(location, slug)] = []byte("{}")
	}
	if fixture.committedStatus != "" {
		stubs.committed[shedrun.StatusRel(location, slug)] = statusJSON(t, fixture.committedStatus)
	}
	if fixture.committedSeed {
		stubs.committed[shedrun.SeedRel(location, slug)] = []byte("{}")
	}

	if fixture.scratchAge <= 0 {
		return
	}
	scratch := shedrun.ScratchDir(location, slug)
	for _, name := range []string{"run.lock", "status.json.lock", "last-commit", "steps/loop.lock", "steps/record.json", "steps/sub/note.txt"} {
		if fixture.locksOnly && !strings.HasSuffix(name, lockFileSuffix) {
			continue
		}
		writeCleanupFile(t, filepath.Join(scratch, filepath.FromSlash(name)), []byte("x"))
	}
	modTime := cleanupNow.Add(-fixture.scratchAge)
	err := filepath.WalkDir(scratch, func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if fixture.freshLocks && strings.HasSuffix(path, lockFileSuffix) {
			return os.Chtimes(path, cleanupNow, cleanupNow)
		}
		return os.Chtimes(path, modTime, modTime)
	})
	if err != nil {
		t.Fatalf("age scratch: %v", err)
	}
}

// cancelFake is a set of fake substrates for cancelRun that records every call and answers from its knobs.
// Its zero value has no status, no board entry and no records, and nothing alive.
type cancelFake struct {
	calls []string

	hubPaused       bool
	worktreePresent bool
	report          fabriclayout.OriginReport
	reconcileErr    error
	pullErr         error
	machine, owner  string
	subject         string
	status          shedengine.Status
	statusFound     bool
	boardStatus     *string
	boardFound      bool
	recordsPresent  bool
	reached         bool
	marker          cancelMarkerReading
	goos            string
	recordLists     [][]runproc.Record
	createdAt       map[int]time.Time
	parts           fabriclayout.PairParts
	sessionLive     bool
	endResult       pairteardown.CancelResult
	endErr          error
	lockAnswers     []string
	tackler         string
	removeResult    fabriclayout.RemoveResult
	removeErr       error
	onOrigin        bool
	discardResult   fabriclayout.DiscardResult
	discardErr      error
	teardownPending bool
	settleErr       error
	recordsErr      error
	recordsCommit   bool
	claimCleared    bool
	lifted          []string
	notifyErr       error
	pushOwed        bool
	pushErr         error

	// slugPaused and finishOnOrigin answer what a finished cancel still owes.
	slugPaused     bool
	finishOnOrigin bool

	// clearParkMarkErr fails the park mark clear; parkMarkClears counts its calls.
	clearParkMarkErr error
	parkMarkClears   int

	// verdict answers the act rule; commitResult is whether the record commit made a commit.
	// intentErr, commitErr and finishErr fail the intent write, the record commit and the finish.
	// intentRemove and finishRemove record the remove flag each was written with.
	verdict      runfsm.Verdict
	verdictErr   error
	commitResult bool
	intentErr    error
	commitErr    error
	finishErr    error
	intentRemove bool
	finishRemove bool

	// The fields from beamProject through stopBeamErr answer the beam seams;
	// their zero values make the slug a task.
	beamProject     bool
	hubReport       fabriclayout.OriginReport
	hubReconcileErr error
	landRefusal     error
	landingHeld     bool
	landBlockers    BeamLandBlockers
	stopBeamErr     error

	endRequest      pairteardown.CancelRequest
	removeRequest   pairteardown.Request
	markerReleases  int
	locksHeld       int
	lockTakenHeld   bool
	listCalls       int
	notices         []string
	gateRestored    bool
	callsAtRestore  int
	lockAnswerIndex int
}

// newCancelFake returns the fake of a blocked run with no pair that a cancel ends in full.
func newCancelFake() *cancelFake {
	running := "running · Worktree-Create"
	return &cancelFake{
		status:         shedengine.Status{CurrentProducer: battenrecipe.NameWorktreeCreate, State: shedengine.StateBlocked},
		statusFound:    true,
		boardStatus:    &running,
		boardFound:     true,
		recordsPresent: true,
		machine:        "this-machine",
		claimCleared:   true,
		verdict:        runfsm.Act(runfsm.Inputs{State: runfsm.Running}),
		commitResult:   true,
		recordsCommit:  true,
	}
}

// call records a call of name.
func (f *cancelFake) call(name string) { f.calls = append(f.calls, name) }

// called reports whether a call of name is recorded.
func (f *cancelFake) called(name string) bool { return slices.Contains(f.calls, name) }

// deps wires every seam of cancelDeps to the fake.
func (f *cancelFake) deps() cancelDeps {
	return cancelDeps{
		HubPaused: func() (bool, error) { f.call("HubPaused"); return f.hubPaused, nil },
		ExemptGate: func() (func(), error) {
			f.call("ExemptGate")
			return func() { f.gateRestored, f.callsAtRestore = true, len(f.calls) }, nil
		},
		TaskWorktreePresent: func() (bool, error) { f.call("TaskWorktreePresent"); return f.worktreePresent, nil },
		Reconcile: func() (fabriclayout.OriginReport, error) {
			f.call("Reconcile")
			return f.report, f.reconcileErr
		},
		PullBolt: func() error { f.call("PullBolt"); return f.pullErr },
		Owner: func() (string, string, bool, error) {
			f.call("Owner")
			return f.owner, f.subject, f.owner != "" && f.owner != f.machine, nil
		},
		ReadStatus: func() (shedengine.Status, bool, error) {
			f.call("ReadStatus")
			return f.status, f.statusFound, nil
		},
		BoardStatus:    func() (*string, bool, error) { f.call("BoardStatus"); return f.boardStatus, f.boardFound, nil },
		RecordsPresent: func() (bool, error) { f.call("RecordsPresent"); return f.recordsPresent, nil },
		ChildReachedParent: func(shedengine.Status, bool) (bool, error) {
			f.call("ChildReachedParent")
			return f.reached, nil
		},
		ReadMarker: func() (cancelMarkerReading, error) { f.call("ReadMarker"); return f.marker, nil },
		TakeMarker: func() (func() error, error) {
			f.call("TakeMarker")
			return func() error { f.markerReleases++; return nil }, nil
		},
		GOOS: f.goos,
		LiveRecords: func() ([]runproc.Record, error) {
			f.call("LiveRecords")
			f.listCalls++
			if len(f.recordLists) == 0 {
				return nil, nil
			}
			return f.recordLists[min(f.listCalls-1, len(f.recordLists)-1)], nil
		},
		CreatedAt: func(pid int) (time.Time, bool) {
			created, ok := f.createdAt[pid]
			return created, ok
		},
		PairParts:   func() (fabriclayout.PairParts, error) { f.call("PairParts"); return f.parts, nil },
		SessionLive: func() (bool, error) { f.call("SessionLive"); return f.sessionLive, nil },
		EndForCancel: func(_ context.Context, req pairteardown.CancelRequest) (pairteardown.CancelResult, error) {
			f.call("EndForCancel")
			f.endRequest = req
			if req.AfterEnd != nil {
				busy, err := req.AfterEnd()
				if err != nil {
					return f.endResult, err
				}
				if busy != "" {
					if busy, err = req.AfterEnd(); err != nil || busy != "" {
						return f.endResult, errors.Join(err, fmt.Errorf("still busy at %s", busy))
					}
				}
			}
			return f.endResult, f.endErr
		},
		TakeBattenLocks: func() (func(), string, error) {
			f.call("TakeBattenLocks")
			if f.locksHeld != 0 {
				f.lockTakenHeld = true
			}
			if f.lockAnswerIndex < len(f.lockAnswers) {
				busy := f.lockAnswers[f.lockAnswerIndex]
				f.lockAnswerIndex++
				if busy != "" {
					return nil, busy, nil
				}
			}
			f.locksHeld++
			return func() { f.locksHeld-- }, "", nil
		},
		StopTackler: func() (string, error) { f.call("StopTackler"); return f.tackler, nil },
		RemovePair: func(req pairteardown.Request) (fabriclayout.RemoveResult, error) {
			f.call("RemovePair")
			f.removeRequest = req
			return f.removeResult, f.removeErr
		},
		TaskBranchOnOrigin: func() (bool, error) { f.call("TaskBranchOnOrigin"); return f.onOrigin, nil },
		DiscardTaskBranch: func() (fabriclayout.DiscardResult, error) {
			f.call("DiscardTaskBranch")
			return f.discardResult, f.discardErr
		},
		TeardownPending: func() (bool, error) { f.call("TeardownPending"); return f.teardownPending, nil },
		SettleTeardown:  func() error { f.call("SettleTeardown"); return f.settleErr },
		Verdict:         func() (runfsm.Verdict, error) { f.call("Verdict"); return f.verdict, f.verdictErr },
		WriteIntent: func(remove bool) (bool, error) {
			f.call("WriteIntent")
			f.intentRemove = remove
			return f.statusFound && f.intentErr == nil, f.intentErr
		},
		DropIntent:   func() (bool, error) { f.call("DropIntent"); return f.statusFound, nil },
		CommitRecord: func() (bool, error) { f.call("CommitRecord"); return f.commitResult, f.commitErr },
		FinishCancel: func(remove bool) (bool, error) {
			f.call("FinishCancel")
			f.finishRemove = remove
			return f.statusFound && f.finishErr == nil, f.finishErr
		},
		FinishOnOrigin: func(shedengine.CancelFinish) (bool, error) {
			f.call("FinishOnOrigin")
			return f.finishOnOrigin, nil
		},
		RemoveRecords: func() (bool, error) { f.call("RemoveRecords"); return f.recordsCommit, f.recordsErr },
		ClearClaim:    func() (bool, bool, error) { f.call("ClearClaim"); return f.claimCleared, f.boardFound, nil },
		SlugPaused:    func() (bool, error) { f.call("SlugPaused"); return f.slugPaused, nil },
		LiftPauses:    func() ([]string, error) { f.call("LiftPauses"); return f.lifted, nil },
		PushRecords:   func() (bool, error) { f.call("PushRecords"); return f.pushOwed, f.pushErr },
		ClearParkMark: func() error {
			f.call("ClearParkMark")
			f.parkMarkClears++
			return f.clearParkMarkErr
		},
		Notify: func(line string) error {
			f.call("Notify")
			f.notices = append(f.notices, line)
			return f.notifyErr
		},
		BeamProject: func() (bool, error) { f.call("BeamProject"); return f.beamProject, nil },
		ReconcileHub: func() (fabriclayout.OriginReport, error) {
			f.call("ReconcileHub")
			return f.hubReport, f.hubReconcileErr
		},
		LandRefusal:  func() error { f.call("LandRefusal"); return f.landRefusal },
		LandingHeld:  func() (bool, error) { f.call("LandingHeld"); return f.landingHeld, nil },
		LandBlockers: func() (BeamLandBlockers, error) { f.call("LandBlockers"); return f.landBlockers, nil },
		StopBeam:     func() error { f.call("StopBeam"); return f.stopBeamErr },
		// EndBeam only records the call; what it does to the board is pinned over a real hub.
		EndBeam: func() (bool, error) { f.call("EndBeam"); return false, nil },
	}
}
