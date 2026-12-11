// Package envkit builds the fully filled seam structs the recipe tests share:
// a `shedrecipe.Env`, a `landingshed.Deps` and a `loomshed.PRReworkDeps`.
//
// A new required field is added to the kit once, instead of to every package's private copy.
// Builders return plain values the caller mutates; there are no option structs.
// A builder fails the test only on its own setup.
// NilSeams reports and never asserts, so the CLI wiring tests and this kit's own test assert on its answer.
// The session seams run a real session runner over real reed, whose tmux answers from a recording.
// The liveness, registration and live-strand seams read that reed's strand table.
//
// `shedrecipe` and `landingshed` cannot import the kit without a cycle, so each keeps one local builder.
package envkit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/raddleparser"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"gopkg.in/yaml.v3"
)

// nilLegal holds the dotted paths NilSeams skips: seams whose nil is a documented default rather than a missing wiring.
var nilLegal = map[string]bool{
	"Now":                                 true,
	"VerifyMergeBase":                     true,
	"ReviewBase":                          true,
	"VerifyTreeScope":                     true,
	"VerifyBudget.Notify":                 true,
	"GateFixer":                           true,
	"WebsterRecord":                       true,
	"PreflightBatcher":                    true,
	"PreflightStencils":                   true,
	"PreflightDrift":                      true,
	"PreflightGate":                       true,
	"PreflightHarden":                     true,
	"Pawl.Watch":                          true,
	"Sampler.Watch":                       true,
	"NotifyParent":                        true,
	"Landing.CommitStatus":                true,
	"Landing.Reap":                        true,
	"Landing.CommitParentRecords":         true,
	"Landing.MergeState":                  true,
	"Landing.AbortMerge":                  true,
	"Landing.StopConflictSession":         true,
	"Landing.MarkTaskDone":                true,
	"Landing.RecordLanding":               true,
	"Landing.RecordLandedSize":            true,
	"Landing.FindLanding":                 true,
	"Landing.CommitTime":                  true,
	"Landing.IndexRowBase":                true,
	"Landing.ConfigChanges":               true,
	"Landing.Notify":                      true,
	"Landing.Reconcile":                   true,
	"Landing.RemoveFollowUp":              true,
	"Landing.ParentHoldsTaskWork":         true,
	"Landing.ParentOwner":                 true,
	"Landing.AdoptSubject":                true,
	"Landing.LandBlockers":                true,
	"Landing.OwnedElsewhere":              true,
	"Landing.HandOver":                    true,
	"Landing.LandLocally":                 true,
	"Landing.ParentAheadByOwed":           true,
	"Landing.ParentPushState":             true,
	"Landing.OwedPushWayForward":          true,
	"Landing.RemoveLeftovers":             true,
	"Landing.Tented":                      true,
	"Landing.Lock.Sleep":                  true,
	"InnerRun.OwnerCheck":                 true,
	"InnerRun.ParentHoldsTaskWork":        true,
	"InnerRun.Restepped":                  true,
	"Land.InsideArea":                     true,
	"InnerRun.HandBack":                   true,
	"Landing.VerifyCommand":               true,
	"Landing.VerifyWaitMark":              true,
	"Landing.FailingTests":                true,
	"Landing.TraceFailure":                true,
	"Landing.Registry":                    true,
	"Landing.Config.CreditEngines":        true,
	"WebsterDeps.Batcher":                 true,
	"WebsterDeps.Roles":                   true,
	"WebsterDeps.ParentBranch":            true,
	"WebsterDeps.InstructionFiles":        true,
	"WebsterDeps.Geom.Git":                true,
	"WebsterDeps.Geom.GateSlots":          true,
	"ConfigDirs.Local":                    true,
	"ConfigDirs.OpenLayer":                true,
	"WebsterDeps.Geom.GateConfig":         true,
	"WebsterDeps.Geom.CodeRunConfinement": true,
	"WeaverDeps.Batcher":                  true,
	"WeaverDeps.Verify":                   true,
	"WeaverDeps.DropPass":                 true,
	"WeaverDeps.DriftAmendments":          true,
	"WeaverDeps.Clock":                    true,
	"WeaverDeps.ParentBranch":             true,
	"WeaverDeps.Rename.Run":               true,
	"WeaverDeps.Geom.Git":                 true,
	"WeaverDeps.Geom.GateSlots":           true,
	"WeaverDeps.Geom.GateConfig":          true,
	"InnerRun.Now":                        true,
	"InnerRun.Awake":                      true,
	"InnerRun.Pause":                      true,
	"InnerRun.Notify":                     true,
	"InnerRun.PairDir":                    true,
	"InnerRun.ChildDriverLockHeld":        true,
	"InnerRun.TacklerInFlight":            true,
	"InnerRun.ArbiterStop":                true,
	"InnerRun.ChildBuildChanged":          true,
	"InnerRun.ChildDirtyPaths":            true,
	"Land.Sleep":                          true,
	"Land.Now":                            true,
	"Land.LandLock.Sleep":                 true,
	"Land.Notices.Notify":                 true,
	"Land.Notices.Sleep":                  true,
	"PrimeLock.Sleep":                     true,
	"SegmentBounces":                      true,
	"Segments":                            true,
	"Setting":                             true,
	"Command.Setting":                     true,
	"Command.ExecutableSetting":           true,
	"Drift.ReviewBase":                    true,
	"Drift.Seats":                         true,
	"Drift.Now":                           true,
	"DocumentSubject":                     true,
	"CodeSubject":                         true,
	"CodeDiff":                            true,
	"MergeInOnly":                         true,
	"RecordHead":                          true,
	"ReviewInputs":                        true,
	"Harden":                              true,
	"Teardown.Push":                       true,
	"Teardown.Level":                      true,
}

// sessionRecording names the recorded tmux the kit's sessions replay.
const sessionRecording = "session-start-stop"

// replayedSessions returns a session runner over real reed whose tmux answers from the kit's recording.
// It also returns the liveness, pane-registration and live-strand-name seams over that reed's strand table;
// a registration writes under dir.
func replayedSessions(t testing.TB, dir string) (runner *shuttleengine.Runner, live func(guid string) (bool, error), register func(guid string) error, liveNames func() ([]string, error)) {
	t.Helper()
	session := tmuxrec.IdleSession(t, sessionRecording)
	status := session.Reed.Status
	registerDir := filepath.Join(dir, "runproc")
	register = reedengine.SessionRegistrar(status, func(pid int) error {
		return runproc.Register(registerDir, "fixture", runproc.ChildRecord(pid, runproc.RoleSession, nil))
	})
	return session.Runner, reedengine.SessionLiveness(status), register, reedengine.LiveStrandNames(status)
}

// noFindingsIndex is a planindex.Index that answers no findings,
// so the packages built on the kit do not link the resolve-backed index.
// Its Delta panics: a test that needs a delta supplies its own index.
type noFindingsIndex struct{ planindex.Index }

func (noFindingsIndex) ValidateFormat(*planparser.Plan, string, []planparser.Card) ([]planindex.Finding, error) {
	return nil, nil
}

func (noFindingsIndex) ValidateRework(*planparser.Plan, string, int) ([]planindex.Finding, error) {
	return nil, nil
}

// nilFabricOpener returns a typed-nil fabric handle with a nil error.
// The constructors that take it only nil-check the interface the handle is stored behind, and never dereference it.
func nilFabricOpener() (*fabricengine.Fabric, error) {
	return nil, nil
}

// noopFixerSeats is a fixer seat runner that starts nothing and ends at once.
type noopFixerSeats struct{}

func (noopFixerSeats) Run(seatengine.Table) (seatengine.Result, error) {
	return seatengine.Result{}, nil
}

// LandingDeps returns a `landingshed.Deps` with every field the landing constructors require.
// The fields hold fixed values derived from dir, and the PR-Review session seams run over a replayed reed.
func LandingDeps(t testing.TB, dir string) landingshed.Deps {
	t.Helper()
	sessions, sessionLive, registerSession, _ := replayedSessions(t, dir)
	return landingshed.Deps{
		GateKey:              "parent-align",
		Reap:                 func() error { return nil },
		WorktreeRoot:         dir,
		TaskBranch:           "task-branch",
		ParentBranch:         "fixture-parent",
		DescriptionPath:      summaryparser.Path(dir),
		StencilsDir:          dir,
		ParentName:           "fixture-parent-session",
		ScratchDir:           filepath.Join(dir, "landing-scratch"),
		RecordsDir:           filepath.Join(dir, "landing-records"),
		OpenFabric:           nilFabricOpener,
		OpenParentFabric:     nilFabricOpener,
		Shuttle:              &shedfake.MergeShuttle{},
		EnginesRun:           func() ([]string, error) { return nil, nil },
		DriftVerdict:         func() (string, error) { return "", nil },
		Rulings:              func() (string, error) { return "", nil },
		TaskHead:             func() (string, error) { return "head", nil },
		BaseCommand:          func() (string, error) { return "lym gate test --wait --tier 0 --all", nil },
		GateTiers:            fixedGateTiers,
		GateRunsWhole:        func(string) (bool, error) { return true, nil },
		GateNarrowingTrusted: func([]string) (bool, error) { return true, nil },
		VerifyHold:           verifytree.NewPauseHold(pauserecord.Geometry{}, nil),
		Lock: landingshed.ParentLockDeps{
			Store:          &parentlock.Store{Dir: filepath.Join(dir, "parent-lock")},
			Owner:          func() (parentlock.Owner, error) { return parentlock.Owner{Slug: "fixture", RunID: "fixture"}, nil },
			WaitPath:       parentlock.WaitRecordPath(filepath.Join(dir, "landing-scratch")),
			PauseRequested: func() (bool, error) { return false, nil },
			Sleep:          func(context.Context, time.Duration) error { return nil },
		},
		ReadParentTips: func(bool) (fabriclayout.ParentTips, error) {
			return fabriclayout.ParentTips{Local: "tip", Upstream: "tip", Relation: fabriclayout.ParentEqual}, nil
		},
		HoldsWork:          func(string, string) (bool, error) { return false, nil },
		ChangedPaths:       func(string, string) ([]string, error) { return nil, nil },
		MergeBase:          func(string) (string, error) { return "base", nil },
		MergeRecordPath:    landingshed.MergeRecordPath(filepath.Join(dir, "landing-scratch")),
		FixerSeats:         noopFixerSeats{},
		DecisionRecordPath: filepath.Join(dir, "decision-record.md"),
		PlanDir:            filepath.Join(dir, "plan"),
		LineChange:         func(string, string) (fabriclayout.LineChange, error) { return fabriclayout.LineChange{}, nil },
		IsTestFile:         func(string) bool { return false },
		RowEntry:           func(string) (int, error) { return 1, nil },
		TaskRemoteTip:      func() (string, error) { return "", nil },
		IsAncestor:         func(string, string) (bool, error) { return false, nil },
		CodeReviewOff:      func() (bool, error) { return false, nil },
		Queue:              &landingqueue.Store{Dir: filepath.Join(dir, "landing-queue"), Branch: "fixture-parent"},
		RecordsHead:        func() (string, error) { return "records-head", nil },
		NewestLanding:      func() (string, bool, error) { return "", false, nil },
		MergesClean:        func(string) (bool, error) { return true, nil },
		DetachState:        func() (fabricengine.DetachState, error) { return fabricengine.DetachState{}, nil },
		MemberDeps: func(string) (landingshed.Deps, error) {
			return landingshed.Deps{}, errors.New("envkit: the fixture's queue holds no other run")
		},
		WriteLedgerLanding: func(string, string, string) error { return nil },
		RecordsToHold:      func(records string) (string, error) { return records, nil },
		BuildChain: func(string, []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
			return fabricengine.ChainResult{}, nil
		},
		FirstParent: func(string) (string, error) { return "base", nil },
		Gather: landingshed.GatherDeps{
			Runs:  func() ([]landingshed.GatherRun, error) { return nil, nil },
			Now:   time.Now,
			Sleep: func(context.Context, time.Duration) error { return nil },
		},
		Detach: landingshed.DetachDeps{
			WriteMarker:  func() error { return nil },
			RemoveMarker: func() error { return nil },
			Checkout:     func(string) error { return nil },
			Restore:      func() error { return nil },
		},
		Backstop: landingqueue.BackstopSeams{
			ParentHolds:   func(string) (bool, error) { return false, nil },
			UpstreamLacks: func(string) (bool, error) { return false, nil },
			WriteLanding:  func(string, string, string) error { return nil },
		},
		// Mode answers off and Origin is empty, so a landing through this deps takes the local path and calls no GitHub.
		PullRequest: landingshed.PullRequestDeps{
			RecordPath:     filepath.Join(dir, "landing-scratch", "pull-request.json"),
			RecordLockPath: filepath.Join(dir, "landing-scratch", "pull-request.lock"),
			CommitRecord:   func() error { return nil },
			Mode:           func() (string, error) { return "off", nil },
			Origin:         func() (landingshed.Origin, error) { return landingshed.Origin{}, nil },
			API: func(string) (pullrequest.API, error) {
				return nil, errors.New("envkit: the fixture's landing reaches no GitHub")
			},
			PushTask:       func() error { return nil },
			CommitsMissing: func(string, string) ([]string, error) { return nil, nil },
			TaskHasCommits: func() (bool, error) { return true, nil },
			DirtyPaths:     func() ([]string, error) { return nil, nil },
			PauseCovered:   func() (bool, error) { return false, nil },
			Now:            time.Now,
			Sleep:          func(context.Context, time.Duration) error { return nil },
			RecordChanges:  func() (<-chan struct{}, func()) { return nil, func() {} },
			BeamRecord: func() (landingshed.BeamPullRequest, bool, error) {
				return landingshed.BeamPullRequest{}, false, nil
			},
			DropBeamRecord:  func() error { return nil },
			MailAgent:       func(string, string) error { return nil },
			Sessions:        sessions,
			SessionLive:     sessionLive,
			RegisterSession: registerSession,
		},
	}
}

// ReworkDeps returns a `loomshed.PRReworkDeps` whose directories exist under dir and whose closures are no-ops.
func ReworkDeps(t testing.TB, dir string) loomshed.PRReworkDeps {
	t.Helper()
	return loomshed.PRReworkDeps{
		PlanDir:        mustMkdir(t, filepath.Join(dir, "rework-plan")),
		ReworkDir:      mustMkdir(t, filepath.Join(dir, "rework-rounds")),
		ReworkDirRel:   "_lym/loom/rework",
		ReviewsDir:     mustMkdir(t, filepath.Join(dir, "rework-reviews")),
		AmendmentPath:  filepath.Join(dir, "rework-amendment.yaml"),
		ReadCommitted:  func(string) ([]byte, bool, error) { return nil, false, nil },
		ArchiveWebster: func(string) error { return nil },
	}
}

// TemplateSetting answers any registered config module's dotted key path from the module's embedded template.
// It errors naming the module when it is unregistered, and naming the key when the template lacks it.
// A recipe that names a new setting key needs no kit change.
func TemplateSetting(module, key string) (any, error) {
	registered, ok := configreg.Lookup(module)
	if !ok {
		return nil, fmt.Errorf("envkit: module %q is not a registered config module", module)
	}
	var template map[string]any
	if err := yaml.Unmarshal([]byte(registered.Template()), &template); err != nil {
		return nil, fmt.Errorf("envkit: decode %s template: %w", module, err)
	}
	var value any = template
	for _, step := range strings.Split(key, ".") {
		mapping, _ := value.(map[string]any)
		held := false
		if value, held = mapping[step]; !held {
			return nil, fmt.Errorf("envkit: key %q is not in the %s template", key, module)
		}
	}
	return value, nil
}

// fixedGateLists are the tier lists of the gate keys the kit's seams answer from,
// so a resolved gate builds without a hub's gate.yaml.
var fixedGateLists = map[string][]int{
	"card":            {0, 1},
	"batch":           {0, 1},
	"webster":         {0, 1},
	"parent-align":    {0, 1},
	"finalize":        {0, 1},
	"adopt":           {0, 1},
	"webster-fix":     {0, 1},
	"darn-write":      {0, 1},
	"code-burler-fix": {0, 1},
	"pr-review":       {0, 1},
}

// fixedGateTiers answers a named gate's tier list from the kit's fixed lists.
// It errors naming a gate the kit holds no list for.
func fixedGateTiers(gate string) ([]int, error) {
	list, ok := fixedGateLists[gate]
	if !ok {
		return nil, fmt.Errorf("envkit: no fixed list for gate %q", gate)
	}
	return list, nil
}

// raddleWriteEnv returns the Raddle-Write row's seams.
// Every path is absolute under dir, and every seam is a no-op or an empty answer.
func raddleWriteEnv(dir string) shedrecipe.RaddleWriteEnv {
	raddleDir := filepath.Join(dir, "raddle")
	proposalPath := filepath.Join(raddleDir, "proposal.yaml")
	return shedrecipe.RaddleWriteEnv{
		Deps: loomshed.RaddleWriteDeps{
			StatePath:     filepath.Join(raddleDir, "state.json"),
			StateLockPath: filepath.Join(raddleDir, "state.json.lock"),
			ProposalPath:  proposalPath,
			ReturnedPath:  filepath.Join(raddleDir, "returned-proposal.yaml"),
			ColdPath:      filepath.Join(raddleDir, "cold-proposal.yaml"),
			ApprovalPath:  filepath.Join(raddleDir, "approval.json"),
			Mode:          func() (loomengine.RaddleMode, error) { return loomengine.RaddleModeInteractive, nil },
			FreshEntry:    func() (bool, int, error) { return false, 0, nil },
			StoreCold:     func() error { return nil },
			Commit:        func() error { return nil },
		},
		Table: func(loomengine.RaddleMode, string) (seatengine.Table, error) {
			return seatengine.Table{
				RolePrefix: "raddle",
				Segment:    segmentcolor.Discussion,
				Seats: []seatengine.Seat{{
					Stencil: "raddle-template-agent",
					Outputs: []string{proposalPath},
				}},
			}, nil
		},
		Check: loomshed.RaddleCheck{
			ProposalPath: proposalPath,
			RecordPath:   filepath.Join(dir, "decision-record.md"),
			Board:        func(bool) (raddleparser.BoardContext, error) { return raddleparser.BoardContext{}, nil },
		},
	}
}

// raddleFileDeps returns the Raddle-File row's deps.
// Every path is absolute under dir, and every seam is a no-op or an empty answer.
func raddleFileDeps(dir string) loomshed.RaddleFileDeps {
	raddleDir := filepath.Join(dir, "raddle")
	return loomshed.RaddleFileDeps{
		ProposalPath:   filepath.Join(raddleDir, "proposal.yaml"),
		ColdPath:       filepath.Join(raddleDir, "cold-proposal.yaml"),
		RecordPath:     filepath.Join(dir, "decision-record.md"),
		StageDir:       filepath.Join(raddleDir, "stage"),
		RecordsDir:     filepath.Join(raddleDir, "records"),
		PartRecordPath: func(slug string) string { return filepath.Join(raddleDir, "records", "decision-"+slug+".md") },
		StatePath:      filepath.Join(raddleDir, "state.json"),
		StateLockPath:  filepath.Join(raddleDir, "state.json.lock"),
		Check:          func() ([]raddleparser.Finding, error) { return nil, nil },
		Recheck:        func() (raddleparser.Recheck, error) { return raddleparser.Recheck{}, nil },
		Entry:          func() (loomshed.RaddleRunEntry, error) { return loomshed.RaddleRunEntry{Slug: "demo"}, nil },
		StoreDone:      func(time.Time, string) (bool, error) { return false, nil },
		AlreadyFiled:   func(string, []string) (bool, error) { return false, nil },
		ClaimStatus:    func(string) error { return nil },
		File:           func(boardengine.RaddleFiling) error { return nil },
		CreateBeam:     func(string) error { return nil },
		ReleaseParts:   func([]string) error { return nil },
		Notify:         func(string) error { return nil },
		EndEntry:       func() error { return nil },
		Commit:         func() error { return nil },
	}
}

// FullEnv returns a `shedrecipe.Env` with every path field an absolute path under one `t.TempDir()`.
// Every seam any registered engine requires is filled.
// A seam added to the registry's requirements must be filled here, and the nil-seam check fails on any left empty.
func FullEnv(t testing.TB) shedrecipe.Env {
	t.Helper()
	dir := t.TempDir()
	samplerSessions, samplerLive, samplerRegister, liveStrands := replayedSessions(t, filepath.Join(dir, "sampler"))
	return shedrecipe.Env{
		Cwd:                   mustMkdir(t, filepath.Join(dir, "cwd")),
		AnchorPath:            mustMkdir(t, filepath.Join(dir, "anchor")),
		ConfigDirs:            configengine.Dirs{Anchor: filepath.Join(dir, "anchor")},
		WorktreeRoot:          mustMkdir(t, filepath.Join(dir, "worktree")),
		VerifyDir:             mustMkdir(t, filepath.Join(dir, "verify")),
		VerifyCommand:         func(string) (string, error) { return "go test ./...", nil },
		CommentLintExtensions: func() ([]string, error) { return []string{".go"}, nil },
		VerifyTreeScope:       func(string) (string, bool, error) { return "", false, nil },
		VerifyHold:            verifytree.NewPauseHold(pauserecord.Geometry{}, nil),
		FormatStep:            func(string) ([]string, error) { return nil, nil },
		EntryLabels:           func() ([]string, error) { return nil, nil },
		RedFirstCommand:       func(key string) string { return "lym gate red-first --gate " + key },
		StatusPath:            filepath.Join(dir, "status.json"),
		StatusLockPath:        filepath.Join(dir, "status.json.lock"),
		PreflightHarden:       func() error { return nil },
		StencilsDir:           mustMkdir(t, filepath.Join(dir, "stencils")),
		SpecsDir:              mustMkdir(t, filepath.Join(dir, "specs")),
		RunRoot:               mustMkdir(t, filepath.Join(dir, "run-root")),
		RunScratchDir:         mustMkdir(t, filepath.Join(dir, "run-scratch")),
		GateFindingsFile:      func(row string) string { return filepath.Join(dir, "gate-findings", row+".md") },
		DecisionRecordPath:    filepath.Join(dir, "decision-record.md"),
		AmendmentPath:         filepath.Join(dir, "plan-amendment.yaml"),
		HaltConflictDir:       mustMkdir(t, filepath.Join(dir, "halt-conflict")),
		PatternRecordPath:     filepath.Join(dir, "decision-record.md"),
		RefuseRaw:             []string{"go test"},
		SupportLogPath:        filepath.Join(dir, "support-log.md"),
		RelevantPath:          filepath.Join(dir, "relevant.md"),
		DescriptionPath:       filepath.Join(dir, "description.md"),
		DescriptionTerms:      func() ([]*regexp.Regexp, error) { return nil, nil },
		Shuttle:               &shedfake.Shuttle{},
		Burler:                &shedfake.BurlerHalfRunner{},
		Seats:                 &shedfake.SeatRunner{},
		Models: modelspec.Registry{
			"opus":   {Engine: "claude", Model: "claude-opus-test"},
			"sonnet": {Engine: "claude", Model: "claude-sonnet-test"},
		},
		Setting:           TemplateSetting,
		SettingKnown:      configreg.CheckSettingKey,
		Resume:            "lym loom resume",
		ExecutableSetting: TemplateSetting,
		Segments: map[string]shedrecipe.SegmentSettings{
			"Discussion-Review": fullEnvSegment(3, "motif.yaml"),
			"Plan-Review":       fullEnvSegment(3, "arras.yaml"),
			"Code-Review":       fullEnvSegment(3, "loom.yaml"),
			"Harden-Review":     fullEnvSegment(3, "hardener.yaml"),
		},
		WebsterRun: func(websterengine.RunDeps, websterengine.RunOptions) (websterengine.RunResult, error) {
			return websterengine.RunResult{}, nil
		},
		WebsterDeps:   shedfake.WebsterSeams(),
		CommitWebster: func() error { return nil },
		WeaverRun: func(weaverengine.RunDeps) (weaverengine.RunResult, error) {
			return weaverengine.RunResult{}, nil
		},
		WeaverDeps: shedfake.WeaverSeams(),
		ImplementerSeam: weaverengine.ActiveDeps{
			AnchorRoot:   filepath.Join(dir, "anchor"),
			Setting:      func() (string, error) { return "webster", nil },
			StateHistory: func() ([]weaverengine.StateVersion, error) { return nil, nil },
			TaskHead:     func() (string, error) { return "task-head", nil },
			LiveStrands:  liveStrands,
		},
		Landing: LandingDeps(t, mustMkdir(t, filepath.Join(dir, "landing"))),
		DiscussionTable: func() (seatengine.Table, error) {
			return seatengine.Table{
				RolePrefix: "discussion",
				Segment:    segmentcolor.Discussion,
				Seats: []seatengine.Seat{{
					Stencil: "loom-template-discussion-chair",
					Outputs: []string{filepath.Join(dir, "discussion-output.md")},
				}},
			}, nil
		},
		CommitDiscussion:  func() error { return nil },
		DiscussionHistory: func() ([][]byte, error) { return nil, nil },
		RecordEngine:      "DiscussionWrite",
		DescribeTable: func() (seatengine.Table, error) {
			return seatengine.Table{
				RolePrefix: "describe",
				Segment:    segmentcolor.Describe,
				Seats: []seatengine.Seat{{
					Stencil: "landing-template-describe",
					Outputs: []string{filepath.Join(dir, "description.md")},
				}},
			}, nil
		},
		CommitDescription: func() error { return nil },
		Pawl: pawlengine.Deps{
			Slug:  "demo",
			RunID: "run-1",
			Paths: pawlengine.Paths{
				LandRequest:     filepath.Join(dir, "land-request.json"),
				DobbyStopMarker: filepath.Join(dir, "dobby-stop"),
				AwaitMarker:     filepath.Join(dir, "await-entered"),
				HandOffMarker:   filepath.Join(dir, pawlengine.HandOffMarkerName),
				DrainMarker:     filepath.Join(dir, pawlengine.DrainMarkerName),
			},
			SetStatus:           func(string) error { return nil },
			EntryProducer:       func() (string, error) { return "", nil },
			OwnedElsewhere:      func() (bool, error) { return false, nil },
			MarkBeam:            func() error { return nil },
			SpawnPush:           func() error { return nil },
			RegenerateWorkspace: func() error { return nil },
			Steps:               []pawlengine.Step{{Name: "noop", Run: func() error { return nil }}},
			HandOff:             func() (string, bool, error) { return "", false, nil },
			StopDobby:           func() error { return nil },
			StartDobby:          func() error { return nil },
			StartCommand:        func() string { return "lym beam start" },
			DobbyLive:           func() (bool, error) { return false, nil },
			Recheck:             func() ([]string, error) { return nil, nil },
			ReadyStands:         func() (bool, error) { return false, nil },
			StampWake:           func(time.Time) error { return nil },
			Notify:              func(string) (bool, error) { return true, nil },
			Autonomous:          func() bool { return false },
			HoldsCommits:        func() (bool, error) { return false, nil },
			WorkRemains:         func() (bool, error) { return false, nil },
			Down:                func() error { return nil },
			Now:                 time.Now,
			Sleep:               func(context.Context, time.Duration) error { return nil },
		},
		PlanTable: func() (seatengine.Table, error) {
			return seatengine.Table{
				RolePrefix: "plan",
				Segment:    segmentcolor.Plan,
				Seats: []seatengine.Seat{{
					Stencil: "loom-template-plan",
					Outputs: []string{filepath.Join(dir, "plan-output.md")},
				}},
			}, nil
		},
		CommitPlan: func() error { return nil },
		PartsTable: func() (seatengine.Table, error) {
			return seatengine.Table{
				RolePrefix: "parts",
				Segment:    segmentcolor.Plan,
				Seats: []seatengine.Seat{{
					Stencil: "loom-template-parts",
					Outputs: []string{filepath.Join(dir, "parts-output.md")},
				}},
			}, nil
		},
		PartsPlanTable: func(shedrecipe.PartSeats) (seatengine.Table, error) {
			return seatengine.Table{
				RolePrefix: "parts-plan",
				Segment:    segmentcolor.Plan,
				Seats: []seatengine.Seat{{
					Stencil: "loom-template-parts-chair",
					Outputs: []string{filepath.Join(dir, "parts-plan-output.md")},
				}},
			}, nil
		},
		CommitParts:         func() error { return nil },
		CommitPartsPlan:     func() error { return nil },
		ApprovePlan:         func() error { return nil },
		ApproveDiscussion:   func() error { return nil },
		SeedDiscussedRecord: func() (bool, error) { return false, nil },
		SkipPlanReview:      func() (bool, error) { return false, nil },
		CarryOver:           func(discussionparser.CarryOver) error { return nil },
		FullAutonomy:        func() bool { return false },
		DocumentSubject: func([]string) (shedadapters.Subject, bool, error) {
			return shedadapters.Subject{Kind: shedadapters.SubjectDocument, Hash: "document-hash"}, true, nil
		},
		CodeSubject: func() (shedadapters.Subject, bool, error) {
			return shedadapters.Subject{Kind: shedadapters.SubjectCode, MergeBase: "merge-base", Head: "head", FullHash: "full-hash", PatchID: "patch-id"}, true, nil
		},
		CodeDiff:           func() (string, error) { return "", nil },
		MergeInOnly:        func(string) (bool, error) { return false, nil },
		RecordHead:         func() (string, error) { return "record-head", nil },
		ReviewInputs:       func() ([]shedadapters.ReviewInput, error) { return nil, nil },
		ReviewBase:         func() (string, error) { return "review-base", nil },
		ReviewTreeID:       func() (string, error) { return "review-tree", nil },
		ReviewTreeChanges:  func(string, string) ([]string, error) { return nil, nil },
		ReflectFriction:    func() string { return "skipped" },
		Rework:             ReworkDeps(t, dir),
		DarnVerifyAttempts: 3,
		DarnTable: func(loomshed.DarnTold) (seatengine.Table, error) {
			return seatengine.Table{
				RolePrefix: "darn",
				Segment:    segmentcolor.Darn,
				Seats: []seatengine.Seat{{
					Stencil: "darn-template-write",
					Outputs: []string{filepath.Join(dir, "darn-description.md")},
				}},
			}, nil
		},
		Darn: loomshed.DarnDeps{
			RecordPath:      filepath.Join(dir, "discussion", "decision-record.md"),
			SupportLogPath:  filepath.Join(dir, "discussion", "support-log.md"),
			StopMarkerPath:  filepath.Join(dir, "stop-marker"),
			CommittedRecord: func() (bool, error) { return false, nil },
			Commit:          func() error { return nil },
			LatestOutcome:   func() (loomshed.DarnOutcome, bool, error) { return loomshed.DarnOutcome{}, false, nil },
			BranchCommits:   func() ([]string, error) { return nil, nil },
			ScratchDir:      filepath.Join(dir, "darn-scratch"),
			CheckRecord:     func() ([]discussionparser.Finding, error) { return nil, nil },

			ConditionStopMarkerPath: filepath.Join(dir, "condition-stop-marker"),
		},
		Sampler: loomshed.SamplerDeps{
			RecordPath:      filepath.Join(dir, "sampler", "sampler.json"),
			RecordLockPath:  filepath.Join(dir, "sampler", "sampler.json.lock"),
			Spec:            func() (shuttleengine.Spec, error) { return shuttleengine.Spec{}, nil },
			Sessions:        samplerSessions,
			SessionLive:     samplerLive,
			RegisterSession: samplerRegister,
			Stamp:           func() (int, error) { return 1, nil },
			DirtyPaths:      func() ([]string, error) { return nil, nil },
			CheckRecord:     func() ([]discussionparser.Finding, error) { return nil, nil },
			MailAgent:       func(string, string) error { return nil },
			PauseCovered:    func() (bool, error) { return false, nil },
			Now:             time.Now,
			Sleep:           func(context.Context, time.Duration) error { return nil },
		},
		RecordWrite: loomshed.RecordWriteDeps{
			RecordPath:     filepath.Join(dir, "discussion", "decision-record.md"),
			SupportLogPath: filepath.Join(dir, "discussion", "support-log.md"),
			DiscussionDir:  filepath.Join(dir, "discussion"),
			ReadBody:       func() (string, bool, error) { return "", true, nil },
			ReadStored:     func() ([]byte, bool, error) { return nil, false, nil },
			Commit:         func() error { return nil },
		},
		RecordSeed: loomshed.RecordSeedDeps{
			RecordPath:     filepath.Join(dir, "discussion", "decision-record.md"),
			SupportLogPath: filepath.Join(dir, "discussion", "support-log.md"),
			DiscussionDir:  filepath.Join(dir, "discussion"),
			ReadStored:     func() ([]byte, bool, error) { return nil, false, nil },
			Commit:         func() error { return nil },
			Slug:           "test-slug",
			SeedPath:       filepath.Join(dir, "seed.json"),
			ReadSeed:       func() (loomshed.ReseedValues, error) { return loomshed.ReseedValues{}, nil },
		},
		AheadCheck: loomshed.AheadCheckDeps{
			RecordPath:     filepath.Join(dir, "loom", "plan-ahead.json"),
			RecordLockPath: filepath.Join(dir, "locks", "plan-ahead.json.lock"),
			SnapshotsDir:   filepath.Join(dir, "loom", "ahead"),
			VerdictPath:    filepath.Join(dir, "loom", "ahead-verdict.yaml"),
			Dependencies:   func() ([]loomshed.AheadDependency, error) { return nil, nil },
			Snapshot:       func(string) (loomshed.AheadSnapshot, error) { return loomshed.AheadSnapshot{}, nil },
			SetAheadOf:     func([]string) error { return nil },
			SnapshotWait:   func() (time.Duration, error) { return time.Hour, nil },
			Now:            time.Now,
		},
		DependencyAwait: loomshed.DependencyAwaitDeps{
			RecordPath:      filepath.Join(dir, "loom", "plan-ahead.json"),
			RecordLockPath:  filepath.Join(dir, "locks", "plan-ahead.json.lock"),
			Pending:         func() ([]string, error) { return nil, nil },
			CommittedRecord: func() (loomshed.PlanAheadRecord, bool, error) { return loomshed.PlanAheadRecord{}, false, nil },
			CommitRecord:    func(string) error { return nil },
			SetAheadOf:      func([]string) error { return nil },
			MergeParent:     func(context.Context) (string, string, error) { return "", "", nil },
			AlignTip:        func(string) error { return nil },
			SnapshotsDir:    filepath.Join(dir, "loom", "ahead"),
			AmendmentPath:   filepath.Join(dir, "loom", "amendment.yaml"),
			LandingCommits:  func(string, string, []string) (map[string][]string, error) { return nil, nil },
			Recapture:       func(context.Context, string) (string, error) { return "", nil },
			PlanGate:        func() ([]loomshed.PlanGateFinding, error) { return nil, nil },
			Realign: func(context.Context, loomshed.RealignRequest) (loomshed.RealignProposal, error) {
				return loomshed.RealignProposal{}, nil
			},
			RealignCap:    func() (int, string, error) { return 8, "arras.plan_ahead.realign_cap", nil },
			RecordRealign: func([]loomshed.RealignEntry) (string, error) { return "", nil },
			StuckCount:    func(string) (int, error) { return 0, nil },
		},
		RaddleWrite: raddleWriteEnv(dir),
		RaddleFile:  raddleFileDeps(dir),
		Harden:      hardenCampaign(dir),

		Drift:     driftDeps(mustMkdir(t, filepath.Join(dir, "drift"))),
		PlanIndex: noFindingsIndex{},

		Slug:                     "test-slug",
		ReviewCirclingCheckpoint: 3,

		ScratchDir:     mustMkdir(t, filepath.Join(dir, "scratch")),
		CreateWorktree: func(context.Context, battenshed.HoldPrimeLock) error { return nil },
		InnerRun: battenshed.InnerRunDeps{
			Spawn: func(context.Context) error { return nil },
			ResolveStatus: func() (string, string, error) {
				return filepath.Join(dir, "loomrun-status.json"), filepath.Join(dir, "loomrun-status.json.lock"), nil
			},
			ReadStatus: func(string, string) (shedengine.Status, bool, error) {
				return shedengine.Status{}, false, nil
			},
			ReadDecision: func() (battenshed.ChildDecision, bool, error) {
				return battenshed.ChildDecision{}, false, nil
			},
			DriverAlive: func(context.Context) (bool, error) { return false, nil },
			DriverStrand: func(context.Context) (battenshed.ChildDriverStrand, error) {
				return battenshed.ChildDriverNone, nil
			},
			ChildRunLockHeld: func() (bool, error) { return false, nil },
			ChildProgress:    func() (time.Time, error) { return time.Time{}, nil },
			ReviveStrands:    func(context.Context) error { return nil },
			ArbiterInFlight: func(context.Context) (battenshed.ChildArbiter, bool, error) {
				return battenshed.ChildArbiter{}, false, nil
			},
			PauseRequested:     func() (bool, error) { return false, nil },
			MarkWatched:        func(context.Context) (bool, error) { return false, nil },
			OrchStrandRecorded: func() (bool, error) { return true, nil },
			ParentLock:         &battenshed.ChildParentLock{},
			StopReport:         func() (string, time.Time, bool, error) { return "", time.Time{}, false, nil },
			HandBack:           func(shedengine.Status) bool { return false },
		},
		Teardown: battenshed.TeardownDeps{
			Shutdown: func(context.Context) (string, error) { return "", nil },
			Remove:   func(context.Context) error { return nil },
		},
		Land: battenshed.LandDeps{
			ChildLanded:  func() (bool, error) { return true, nil },
			ParentBranch: func() (string, error) { return "main", nil },
			PrimeBranch:  func() (string, error) { return "main", nil },
			PrimeDirty:   func() ([]string, error) { return nil, nil },
			Pull:         func(context.Context) (string, error) { return "", nil },
			Landing:      func() (battenshed.LandingSettings, error) { return battenshed.LandingSettings{}, nil },
			RunDeploy: func(context.Context, string, string, time.Duration) (battenshed.DeployResult, error) {
				return battenshed.DeployResult{}, nil
			},
			RecordAreaDeploy: func() (string, error) { return "", nil },
			LandedOnOrigin:   func(string) (bool, error) { return true, nil },
			PushLanded:       func() error { return nil },
			PruneBoard:       func() error { return nil },
			PauseRequested:   func() (bool, error) { return false, nil },
			LandLock: battenshed.PrimeLock{
				Path: filepath.Join(dir, "land.lock"),
				Acquire: func() (func() error, bool, error) {
					return func() error { return nil }, true, nil
				},
			},
			Notices: battenshed.RowNoticeDeps{
				OrchStrandRecorded: func() (bool, error) { return true, nil },
				BattenHistoryLen:   func() (int, error) { return 0, nil },
			},
		},
		PrimeLock: battenshed.PrimeLock{
			Path: filepath.Join(dir, "prime.lock"),
			Acquire: func() (func() error, bool, error) {
				return func() error { return nil }, true, nil
			},
		},
		SeedChild: battenshed.SeedChildDeps{
			ReadBoardType:      func(context.Context) (string, error) { return "loom", nil },
			ChildDriver:        func(string) (string, error) { return "claude", nil },
			ReadRunSettings:    func(context.Context) (battenshed.RunSettings, error) { return battenshed.RunSettings{}, nil },
			PrepareRunSettings: func(battenshed.RunSettings) (map[string][]byte, error) { return nil, nil },
			LayLocalOverride: func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
				return nil, nil, false, nil
			},
			WriteLocalOverride:   func(context.Context, string, []byte) error { return nil },
			RemoveLocalOverrides: func(context.Context, []string) ([]string, error) { return nil, nil },
			WriteSeed:            func(context.Context, string, string) error { return nil },
			CommitSeed:           func(context.Context) error { return nil },
			PushSeed:             func(context.Context) error { return nil },
			MarkWatched:          func(context.Context) (bool, error) { return false, nil },
		},
		Command: shedadapters.CommandDeps{
			Lym:     "lym",
			Slug:    "fullenv-slug",
			TaskDir: func() (string, error) { return "", nil },
			Title:   func() string { return "fullenv-slug" },
			Dir:     dir,
			LogPath: func(string) string { return "" },
			Run: func(context.Context, string, string, string, time.Duration) (shedadapters.CommandResult, error) {
				return shedadapters.CommandResult{}, nil
			},
			Rerun: "lym batten run fullenv-slug",
		},
	}
}

// hardenCampaign returns a hardener campaign over dir whose seams are no-ops.
// Its live runs pass and its reaps find nothing.
func hardenCampaign(dir string) *hardenshed.Campaign {
	return &hardenshed.Campaign{
		Config: hardenshed.Config{
			Packages: []string{"pkg"}, Substrate: hardenshed.SubstrateLymHub, Reviewer: []string{"opus"}, Fixer: []string{"opus"},
			Concurrency: 1, LiveAttempts: 3, VerifyAttempts: 3,
		},
		WorktreeRoot: filepath.Join(dir, "worktree"),
		AnchorPath:   filepath.Join(dir, "worktree"),
		RunDir:       filepath.Join(dir, "run-root", "harden"),
		RunLive: func(string, int, []string) (hardenshed.LiveRun, error) {
			return hardenshed.LiveRun{Passed: true}, nil
		},
		Reap:    func(string, hardenshed.ReapPoint) ([]hardenshed.StrayEntry, error) { return nil, nil },
		Head:    func() (string, error) { return "head", nil },
		Commits: func(string) ([]string, error) { return nil, nil },
		Commit:  func([]string, string) error { return nil },
	}
}

// driftDeps returns the drift engine's seams over root, with no-op seams.
// It leaves the seat runner and the clock unset for the registry entries to fill from the Env.
func driftDeps(root string) driftengine.Deps {
	table := func() (seatengine.Table, error) { return seatengine.Table{}, nil }
	return driftengine.Deps{
		Paths:        driftengine.NewPaths(root),
		WorktreeRoot: root,
		Config:       func() (driftengine.Config, error) { return driftengine.Config{}, nil },
		Status:       func() (shedengine.Status, error) { return shedengine.Status{}, nil },
		Rows:         darnRowNames(),
		Head:         func() (string, error) { return "head", nil },
		BranchPoint:  func() (string, error) { return "branch-point", nil },
		DirtyPaths:   func() ([]string, error) { return nil, nil },
		Commit:       func([]string) error { return nil },
		CommitWithTrailers: func([]string, []fabriclayout.Trailer) error {
			return nil
		},
		TrailerCommit: func(string, bool) (fabriclayout.TrailerCommit, bool, error) {
			return fabriclayout.TrailerCommit{}, false, nil
		},
		FileAt:       func(string, string) ([]byte, bool, error) { return nil, false, nil },
		CommitsSince: func(string) ([]string, error) { return nil, nil },
		ChangedFiles: func(string) ([]fabriclayout.FileDiff, error) { return nil, nil },
		RangeDiff:    func(string) (string, error) { return "", nil },
		CommitMessages: func(string) ([]string, error) {
			return nil, nil
		},
		ExpectTable:  func(string) (seatengine.Table, error) { return table() },
		StartCapture: func() error { return nil },
		RunCapture: func(context.Context) (driftengine.CaptureRecord, error) {
			return driftengine.CaptureRecord{}, nil
		},
		CaptureCurrent: func(context.Context) (driftengine.CurrentCapture, error) {
			return driftengine.CurrentCapture{Passed: true}, nil
		},
		Sleep: func(context.Context, time.Duration) error { return nil },
		Compare: func(context.Context) (driftengine.CompareResult, error) {
			return driftengine.CompareResult{Passed: true}, nil
		},
		JudgeTable: func(string) (seatengine.Table, error) { return table() },
		Checkouts: func() (fabriclayout.CheckoutState, fabriclayout.CheckoutState, error) {
			return fabriclayout.CheckoutState{}, fabriclayout.CheckoutState{}, nil
		},
		RecordsChangedSince: func(string) ([]string, error) { return nil, nil },
		RecordsCommitsSince: func(string) ([]driftengine.RecordsCommit, error) { return nil, nil },
		RecordsFileAt:       func(string, string) ([]byte, bool, error) { return nil, false, nil },
		LockDecisionRecord: func() (func() error, error) {
			return func() error { return nil }, nil
		},
		ReplacedDecisionRecord: func(string) ([]byte, bool, error) { return nil, false, nil },
		EndRoles:               func([]string) error { return nil },
		JudgeSnapshotDir:       filepath.Join(root, "judge-snapshot"),
		JudgeParent:            &driftengine.JudgeParentSeat{},
	}
}

// darnRowNames returns the darn recipe's row names in file order.
// It reads the embedded recipe, so the order cannot go stale.
// The darn recipe holds no block row, so its top-level producers are its rows.
func darnRowNames() []string {
	var recipe struct {
		Producers []struct {
			Name string `yaml:"name"`
		} `yaml:"producers"`
	}
	if err := yaml.Unmarshal(recipes.DarnRecipe, &recipe); err != nil {
		panic(fmt.Sprintf("envkit: parse the embedded darn recipe: %v", err))
	}
	names := make([]string, 0, len(recipe.Producers))
	for _, producer := range recipe.Producers {
		names = append(names, producer.Name)
	}
	return names
}

// fullEnvSegment returns a review segment's settings with empty models and the given bounce budget.
// MaxBouncesKey names loom.review.max_bounces in configFile.
func fullEnvSegment(maxBounces int, configFile string) shedrecipe.SegmentSettings {
	return shedrecipe.SegmentSettings{
		MaxBounces:      maxBounces,
		MaxBouncesKey:   "review.max_bounces",
		ConfigFile:      configFile,
		AmendMaxBounces: 1,
	}
}

// NilSeams returns the dotted path of every nil func, interface, pointer, map and slice-of-func field of env.
// It recurses into nested structs.
// It skips the paths that nilLegal lists, whose nil is a documented default.
// It reports and never asserts.
func NilSeams(env shedrecipe.Env) []string {
	var nils []string
	walkNil(reflect.ValueOf(env), "", &nils)
	return nils
}

func walkNil(v reflect.Value, prefix string, nils *[]string) {
	typ := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}
		path := field.Name
		if prefix != "" {
			path = prefix + "." + field.Name
		}
		if nilLegal[path] {
			continue
		}
		fv := v.Field(i)
		switch fv.Kind() {
		case reflect.Struct:
			walkNil(fv, path, nils)
		case reflect.Func, reflect.Interface, reflect.Pointer, reflect.Map:
			if fv.IsNil() {
				*nils = append(*nils, path)
			}
		case reflect.Slice:
			if fv.IsNil() && fv.Type().Elem().Kind() == reflect.Func {
				*nils = append(*nils, path)
			}
		}
	}
}

func mustMkdir(t testing.TB, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	return path
}

// ResolveGlyphs answers every glyph as found, without reading any file.
func (noFindingsIndex) ResolveGlyphs(_ string, glyphs []string) ([]planindex.GlyphAnswer, error) {
	answers := make([]planindex.GlyphAnswer, len(glyphs))
	for i, glyph := range glyphs {
		answers[i] = planindex.GlyphAnswer{Glyph: glyph, Verdict: planindex.GlyphFound}
	}
	return answers, nil
}
