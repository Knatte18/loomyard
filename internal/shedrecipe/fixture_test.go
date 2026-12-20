// fixture_test.go is the package's test rig:
// it holds every env builder, config builder, stencil writer and seam fake the entry tests share.

package shedrecipe

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/partsparser"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/raddleparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// noopSamplerSessions is a loomshed.SamplerSessions that starts and stops nothing.
type noopSamplerSessions struct{}

func (noopSamplerSessions) StartSession(shuttleengine.Spec) (shuttleengine.OpenResult, error) {
	return shuttleengine.OpenResult{}, nil
}

func (noopSamplerSessions) StopStrand(string) error { return nil }

// validSamplerDeps returns a loomshed.SamplerDeps with every required seam filled with a no-op and its record paths under dir; Watch is left nil.
func validSamplerDeps(dir string) loomshed.SamplerDeps {
	return loomshed.SamplerDeps{
		RecordPath:      filepath.Join(dir, "sampler.json"),
		RecordLockPath:  filepath.Join(dir, "sampler.json.lock"),
		Spec:            func() (shuttleengine.Spec, error) { return shuttleengine.Spec{}, nil },
		Sessions:        noopSamplerSessions{},
		SessionLive:     func(string) (bool, error) { return false, nil },
		RegisterSession: func(string) error { return nil },
		Stamp:           func() (int, error) { return 1, nil },
		DirtyPaths:      func() ([]string, error) { return nil, nil },
		CheckRecord:     func() ([]discussionparser.Finding, error) { return nil, nil },
		MailAgent:       func(string, string) error { return nil },
		PauseCovered:    func() (bool, error) { return false, nil },
		Now:             time.Now,
		Sleep:           func(context.Context, time.Duration) error { return nil },
	}
}

// validPawlDeps returns a pawlengine.Deps with every seam the pawl producers use filled with a no-op, its paths under dir.
func validPawlDeps(dir string) pawlengine.Deps {
	noop := func() error { return nil }
	return pawlengine.Deps{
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
		MarkBeam:            noop,
		SpawnPush:           noop,
		RegenerateWorkspace: noop,
		Steps:               []pawlengine.Step{{Name: "noop", Run: noop}},
		HandOff:             func() (string, bool, error) { return "", false, nil },
		StopDobby:           noop,
		StartDobby:          noop,
		StartCommand:        func() string { return "lym beam start" },
		DobbyLive:           func() (bool, error) { return false, nil },
		Recheck:             func() ([]string, error) { return nil, nil },
		ReadyStands:         func() (bool, error) { return false, nil },
		StampWake:           func(time.Time) error { return nil },
		Notify:              func(string) (bool, error) { return true, nil },
		HoldsCommits:        func() (bool, error) { return false, nil },
		WorkRemains:         func() (bool, error) { return false, nil },
		Down:                noop,
		Now:                 time.Now,
		Sleep:               func(context.Context, time.Duration) error { return nil },
	}
}

// validRaddleWriteEnv returns a RaddleWriteEnv with every path absolute under dir and every seam a no-op or an empty answer.
func validRaddleWriteEnv(dir string) RaddleWriteEnv {
	raddleDir := filepath.Join(dir, "raddle")
	proposalPath := filepath.Join(raddleDir, "proposal.yaml")
	return RaddleWriteEnv{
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

// validRaddleFileDeps returns a loomshed.RaddleFileDeps with every path absolute under dir and every seam a no-op or an empty answer.
func validRaddleFileDeps(dir string) loomshed.RaddleFileDeps {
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
		File:           func(boardengine.RaddleFiling) error { return nil },
		CreateBeam:     func(string) error { return nil },
		ReleaseParts:   func([]string) error { return nil },
		Parked:         func([]string) ([]string, error) { return nil, nil },
		Notify:         func(string) error { return nil },
		EndEntry:       func() error { return nil },
		Commit:         func() error { return nil },
	}
}

// fakeWebsterRun is a shedadapters.WebsterRunner func value returning a zero
// websterengine.RunResult and a nil error.
var fakeWebsterRun shedadapters.WebsterRunner = func(websterengine.RunDeps, websterengine.RunOptions) (websterengine.RunResult, error) {
	return websterengine.RunResult{}, nil
}

// fakeWeaverRun is a shedadapters.WeaverRunner func value returning a zero weaverengine.RunResult and a nil error.
var fakeWeaverRun shedadapters.WeaverRunner = func(weaverengine.RunDeps) (weaverengine.RunResult, error) {
	return weaverengine.RunResult{}, nil
}

// placeholderIndex is a non-nil planindex.Index for constructor checks: it panics if a method is called, which no test here does.
type placeholderIndex struct{ planindex.Index }

// noFindingsPlanIndex is a planindex.Index whose ValidateFormat and ValidateRework, the methods the plan gates call, answer no findings and a nil error, and whose ResolveGlyphs finds every glyph; any other method panics.
type noFindingsPlanIndex struct{ planindex.Index }

func (noFindingsPlanIndex) ValidateFormat(*planparser.Plan, string, []planparser.Card) ([]planindex.Finding, error) {
	return nil, nil
}

func (noFindingsPlanIndex) ValidateRework(*planparser.Plan, string, int) ([]planindex.Finding, error) {
	return nil, nil
}

// ResolveGlyphs answers every glyph GlyphFound with no declaring files, so a gate row holds a marked struct through its own glyph and never calls the nil embedded index.
func (noFindingsPlanIndex) ResolveGlyphs(_ string, glyphs []string) ([]planindex.GlyphAnswer, error) {
	answers := make([]planindex.GlyphAnswer, len(glyphs))
	for i, g := range glyphs {
		answers[i] = planindex.GlyphAnswer{Glyph: g, Verdict: planindex.GlyphFound}
	}
	return answers, nil
}

// symbolRenamePlan returns a one-card plan whose card renames a symbol, and so needs the hub's rename tool.
func symbolRenamePlan() plankit.Plan {
	return plankit.Plan{
		Approved: true,
		Language: "none",
		Framing:  "Framing.",
		Sections: []plankit.Section{{Heading: "Rename mechanic", Body: "1. Run the rename tool."}},
		Cards: []plankit.Card{{
			Number:  1,
			Slug:    "first-card",
			Summary: "placeholder",
			Groups:  []plankit.Group{{Label: "Rename", Targets: []string{"`sub#Foo` -> `plan:sub#Bar`"}}},
			Intent:  "placeholder.",
		}},
	}
}

// testReviewSegment is the segment every Bouncer, BurlerReview and BurlerFix test row belongs to.
const testReviewSegment = "Test-Review"

// fakeSetting returns a setting lookup answering values["module.key"], and an error naming the reference for one values lacks.
func fakeSetting(values map[string]any) func(module, key string) (any, error) {
	return func(module, key string) (any, error) {
		reference := module + "." + key
		value, ok := values[reference]
		if !ok {
			return nil, fmt.Errorf("fake setting lookup: unknown setting %s", reference)
		}
		return value, nil
	}
}

// reviewRow returns the identity of a review-segment row called name, in testReviewSegment.
func reviewRow(name string) RowIdentity {
	return RowIdentity{Name: name, Segment: testReviewSegment}
}

// newTestEnv builds an Env whose every path field is an absolute path derived from a single t.TempDir(), one subdirectory per field: a directory field (Cwd, WorktreeRoot, StencilsDir, SpecsDir, RunRoot, AnchorPath, ScratchDir) is created with os.MkdirAll, while a file field (StatusPath, StatusLockPath, DecisionRecordPath, SupportLogPath, RelevantPath, PrimeLock.Path) is left as a joined path nobody creates.
// It fills the Drift seams the `drift` gate reads (Config, Status, CaptureCurrent, TrailerCommit, FileAt and Compare) with no-ops.
// It fills Shuttle and Burler with shedfake's fakes and WebsterRun with this file's fake, fills WebsterDeps with shedfake.WebsterSeams, fills DiscussionTable with a closure returning a one-chair seatengine.Table over one absolute output path under the same temp root, fills CommitDiscussion with a closure returning nil, fills DiscussionHistory with an empty history, sets RecordEngine to DiscussionWrite, fills PlanTable with a closure returning a one-lead seatengine.Table over one absolute output path under the same temp root, fills CommitPlan with a closure returning nil, leaves Landing zero, and leaves Now nil.
//
// It also fills the six batten fields: a non-empty Slug, CreateWorktree returning nil, InnerRun
// and Teardown whose own closures return nil or zero values, and a PrimeLock whose Path sits under
// the same temp root and whose Acquire seam returns a no-op release with ok == true.
//
// No test in this package may reference a path outside its own t.TempDir(): a real repo path would
// mask a told-geometry violation, which is the exact property this package's own Env validation
// exists to enforce.
func newTestEnv(t *testing.T) Env {
	t.Helper()

	dir := t.TempDir()

	mustMkdir := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		return p
	}

	return Env{
		Cwd:             mustMkdir("cwd"),
		AnchorPath:      mustMkdir("anchor"),
		ConfigDirs:      configengine.Dirs{Anchor: filepath.Join(dir, "anchor")},
		WorktreeRoot:    mustMkdir("worktree"),
		VerifyDir:       mustMkdir("verify"),
		VerifyCommand:   func(string) (string, error) { return "go test ./...", nil },
		EntryLabels:     func() ([]string, error) { return nil, nil },
		RedFirstCommand: func(key string) string { return "lym gate red-first --gate " + key },
		StatusPath:      filepath.Join(dir, "status.json"),
		StatusLockPath:  filepath.Join(dir, "status.json.lock"),
		StencilsDir:     mustMkdir("stencils"),
		SpecsDir:        mustMkdir("specs"),
		// Inside the anchor, as in production.
		RunRoot:            mustMkdir("anchor/run-root"),
		DecisionRecordPath: filepath.Join(dir, "decision-record.md"),
		SupportLogPath:     filepath.Join(dir, "support-log.md"),
		RelevantPath:       filepath.Join(dir, "relevant.md"),
		Shuttle:            &shedfake.Shuttle{},
		Burler:             &shedfake.BurlerHalfRunner{},
		Seats:              &shedfake.SeatRunner{},
		Models: modelspec.Registry{
			"haiku":  {Engine: "claude", Model: "claude-haiku-test"},
			"opus":   {Engine: "claude", Model: "claude-opus-test"},
			"sonnet": {Engine: "claude", Model: "claude-sonnet-test"},
		},
		Segments:      map[string]SegmentSettings{testReviewSegment: {}},
		WebsterRun:    fakeWebsterRun,
		WeaverRun:     fakeWeaverRun,
		WeaverDeps:    shedfake.WeaverSeams(),
		CommitWebster: func() error { return nil },
		WebsterDeps:   shedfake.WebsterSeams(),
		PlanIndex:     placeholderIndex{},
		Drift: driftengine.Deps{
			Config: func() (driftengine.Config, error) { return driftengine.Config{}, nil },
			Status: func() (shedengine.Status, error) { return shedengine.Status{}, nil },
			Head:   func() (string, error) { return "head", nil },
			CaptureCurrent: func(context.Context) (driftengine.CurrentCapture, error) {
				return driftengine.CurrentCapture{Passed: true}, nil
			},
			TrailerCommit: func(string, bool) (fabriclayout.TrailerCommit, bool, error) {
				return fabriclayout.TrailerCommit{}, false, nil
			},
			FileAt: func(string, string) ([]byte, bool, error) { return nil, false, nil },
			Compare: func(context.Context) (driftengine.CompareResult, error) {
				return driftengine.CompareResult{Passed: true}, nil
			},
		},
		Pawl:    validPawlDeps(dir),
		Sampler: validSamplerDeps(dir),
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
		Rework:     loomshed.PRReworkDeps{ArchiveWebster: func(string) error { return nil }},
		RecordWrite: loomshed.RecordWriteDeps{
			RecordPath:     filepath.Join(dir, "decision-record.md"),
			SupportLogPath: filepath.Join(dir, "support-log.md"),
			DiscussionDir:  dir,
			ReadBody:       func() (string, bool, error) { return "", true, nil },
			ReadStored:     func() ([]byte, bool, error) { return nil, false, nil },
			Commit:         func() error { return nil },
		},
		RecordSeed: loomshed.RecordSeedDeps{
			RecordPath:     filepath.Join(dir, "decision-record.md"),
			SupportLogPath: filepath.Join(dir, "support-log.md"),
			DiscussionDir:  dir,
			ReadStored:     func() ([]byte, bool, error) { return nil, false, nil },
			Commit:         func() error { return nil },
			Slug:           "test-slug",
			SeedPath:       filepath.Join(dir, "seed.json"),
			ReadSeed:       func() (loomshed.ReseedValues, error) { return loomshed.ReseedValues{}, nil },
		},
		AheadCheck: loomshed.AheadCheckDeps{
			RecordPath:     filepath.Join(dir, "plan-ahead.json"),
			RecordLockPath: filepath.Join(dir, "plan-ahead.json.lock"),
			SnapshotsDir:   filepath.Join(dir, "ahead"),
			VerdictPath:    filepath.Join(dir, "ahead-verdict.yaml"),
			Dependencies:   func() ([]loomshed.AheadDependency, error) { return nil, nil },
			Snapshot:       func(string) (loomshed.AheadSnapshot, error) { return loomshed.AheadSnapshot{}, nil },
			SetAheadOf:     func([]string) error { return nil },
		},
		DependencyAwait: loomshed.DependencyAwaitDeps{
			RecordPath:      filepath.Join(dir, "plan-ahead.json"),
			RecordLockPath:  filepath.Join(dir, "plan-ahead.json.lock"),
			Pending:         func() ([]string, error) { return nil, nil },
			CommittedRecord: func() (loomshed.PlanAheadRecord, bool, error) { return loomshed.PlanAheadRecord{}, false, nil },
			CommitRecord:    func(string) error { return nil },
			SetAheadOf:      func([]string) error { return nil },
		},
		RaddleWrite: validRaddleWriteEnv(dir),
		RaddleFile:  validRaddleFileDeps(dir),
		Slug:        "test-slug",
		ScratchDir:  mustMkdir("scratch"),

		ReviewCirclingCheckpoint: 3,

		CreateWorktree: func(context.Context, battenshed.HoldPrimeLock) error {
			return nil
		},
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
			PruneBoard:     func() error { return nil },
			PauseRequested: func() (bool, error) { return false, nil },
			LandLock: battenshed.PrimeLock{
				Path: filepath.Join(dir, "land.lock"),
				Acquire: func() (func() error, bool, error) {
					return func() error { return nil }, true, nil
				},
			},
		},
		PrimeLock: battenshed.PrimeLock{
			Path: filepath.Join(dir, "prime.lock"),
			Acquire: func() (func() error, bool, error) {
				return func() error { return nil }, true, nil
			},
		},
	}
}

// assertErrContains fails the test unless err is non-nil and its message contains want.
func assertErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil; want an error mentioning %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q; want it to mention %q", err.Error(), want)
	}
}

// lookupEntry returns the registry Constructor called name.
func lookupEntry(t *testing.T, name string) Constructor {
	t.Helper()
	constructor, err := Lookup(name)
	if err != nil {
		t.Fatalf("Lookup(%q) error = %v; want nil", name, err)
	}
	return constructor
}

// callProducer calls producer once and returns its pointer and outcome, failing t on an error.
func callProducer(t *testing.T, producer shedengine.ShedProducer) (shedengine.OutputPointer, shedengine.Outcome) {
	t.Helper()
	outcome, pointer, err := producer.Call(context.Background())
	if err != nil {
		t.Fatalf("Call() error = %v; want nil", err)
	}
	return pointer, outcome
}

// gatesCfg builds a row Config carrying a one-entry "gates" list, the shape every shipped gated row has.
func gatesCfg(name string, attempts int) Config {
	return Config{"gates": []any{map[string]any{"name": name, "attempts": attempts}}}
}

// validLandingDeps returns a landingshed.Deps with a synthetic-but-valid told value in every field NewFinalize requires.
// Every path derives from t.TempDir().
func validLandingDeps(t *testing.T) landingshed.Deps {
	t.Helper()
	dir := t.TempDir()
	return landingshed.Deps{
		WorktreeRoot:     dir,
		TaskBranch:       "task-branch",
		ParentBranch:     "fixture-parent",
		DescriptionPath:  summaryparser.Path(dir),
		StencilsDir:      dir,
		ScratchDir:       dir,
		OpenFabric:       nilFabricOpener,
		OpenParentFabric: nilFabricOpener,
		Shuttle:          &shedfake.MergeShuttle{},
		Lock: landingshed.ParentLockDeps{
			Store: &parentlock.Store{Dir: filepath.Join(dir, "locks")},
			Owner: func() (parentlock.Owner, error) { return parentlock.Owner{Slug: "fixture", RunID: "fixture"}, nil },
		},
		ReadParentTips:  func(bool) (fabriclayout.ParentTips, error) { return fabriclayout.ParentTips{}, nil },
		ChangedPaths:    func(string, string) ([]string, error) { return nil, nil },
		MergeBase:       func(string) (string, error) { return "base", nil },
		TaskHead:        func() (string, error) { return "head", nil },
		MergeRecordPath: landingshed.MergeRecordPath(dir),
	}
}

// writeStencil writes content into baseDir at name's stencilstore path, creating parent directories as needed.
func writeStencil(t *testing.T, baseDir, name, content string) {
	t.Helper()
	path := stencilstore.Path(baseDir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// writeMultiLLMStencils seeds the shipped seat blocks into env's stencils directory.
// It also writes the lead and advisor stencils validMultiLLMConfig names.
func writeMultiLLMStencils(t *testing.T, env Env) {
	t.Helper()
	stencilkit.SeedInto(t, env.StencilsDir)
	writeStencil(t, env.StencilsDir, "multillm-lead", `{{template "seat-directive-chair"}}`+"\n")
	writeStencil(t, env.StencilsDir, "multillm-seat", "Body text with no markers.\n")
}

// judgeSeamShuttle returns a shedfake.Shuttle whose Run writes round 1's CONVERGED verdict and ledger.
// The files go to the spec's declared OutputFiles, and Run reports shuttleengine.OutcomeDone,
// so a bouncerEntry-built producer's judge call harvests and settles within the same Call that produced them.
// It is the harvest vehicle the commit-seam subtests drive.
func judgeSeamShuttle() *shedfake.Shuttle {
	return &shedfake.Shuttle{
		RunFn: func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
			if len(spec.OutputFiles) == 3 {
				verdict := "---\nverdict: CONVERGED\nrationale: \"because reasons\"\n---\n"
				_ = os.WriteFile(spec.OutputFiles[0], []byte(verdict), 0o644)
				ledger := "---\nround: 1\nledger: []\n---\nno open findings\n"
				_ = os.WriteFile(spec.OutputFiles[1], []byte(ledger), 0o644)
			}
			return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, nil
		},
	}
}

// circlingSeamShuttle returns a shedfake.Shuttle whose Run writes round 2's CIRCLING verdict and ledger.
// The files go to the spec's declared OutputFiles,
// so a bouncerEntry-built producer settles on an undecided circling round within one Call.
// The ledger holds the gating key layoutBouncerCirclingRounds left open in round 1, which earns the verdict.
func circlingSeamShuttle() *shedfake.Shuttle {
	return &shedfake.Shuttle{
		RunFn: func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
			if len(spec.OutputFiles) == 3 {
				verdict := "---\nverdict: CIRCLING\nrationale: \"no progress\"\n---\n"
				_ = os.WriteFile(spec.OutputFiles[0], []byte(verdict), 0o644)
				_ = os.WriteFile(spec.OutputFiles[1], []byte(circlingOpenLedger(2)), 0o644)
			}
			return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, nil
		},
	}
}

// continueSeamShuttle returns a shedfake.Shuttle whose Run writes round 2's CONTINUE verdict.
// The verdict goes to the spec's declared OutputFiles.
// It also writes the open ledger that layoutBouncerCirclingRounds expects.
// A bouncerEntry-built producer then settles on a judged CONTINUE within one Call.
func continueSeamShuttle() *shedfake.Shuttle {
	return &shedfake.Shuttle{
		RunFn: func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
			if len(spec.OutputFiles) == 3 {
				_ = os.WriteFile(spec.OutputFiles[0], []byte("---\nverdict: CONTINUE\nrationale: \"findings remain\"\n---\n"), 0o644)
				_ = os.WriteFile(spec.OutputFiles[1], []byte(circlingOpenLedger(2)), 0o644)
			}
			return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, nil
		},
	}
}

// minimalBouncerConfig returns a Config carrying only the required Bouncer keys.
// It names a rubric stencil this function writes into env.StencilsDir.
func minimalBouncerConfig(t *testing.T, env Env) Config {
	t.Helper()
	writeStencil(t, env.StencilsDir, "bouncer-rubric", "BLOCKING: a bug.\n")
	writeStencil(t, env.StencilsDir, "parent-directive-none", "no parent\n")
	writeStencil(t, env.StencilsDir, stencilstore.EngineBlockName("claude", editdirective.EngineBlock), "edit directive\n")
	return Config{
		"run_subdir":     "review-segment",
		"artifact_paths": []string{"artifact.md"},
		"rubric_stencil": "bouncer-rubric",
	}
}

// minimalReviewConfig returns a Config carrying only the required BurlerReview keys:
// a run_subdir and a profile map with a single rubric key, non-empty so it does not count as absent.
func minimalReviewConfig() Config {
	return Config{
		"run_subdir": "review-segment",
		"profile":    map[string]any{"rubric": "a rubric"},
	}
}

// minimalFixConfig returns a Config carrying only the required BurlerFix keys:
// a run_subdir, the review row it answers to and a profile map with a single fix-scope key.
// The map is non-empty so it does not count as absent.
func minimalFixConfig() Config {
	return Config{
		"run_subdir": "review-segment",
		"review_row": "review-row",
		"profile":    map[string]any{"fix-scope": "source"},
	}
}

// darnTestEnv returns newTestEnv(t) with DarnTable and every Darn seam filled.
// The seams point at a decision record and a support log that exist.
func darnTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	dir := t.TempDir()
	recordPath := filepath.Join(dir, "decision-record.md")
	supportLogPath := filepath.Join(dir, "support-log.md")
	for _, path := range []string{recordPath, supportLogPath} {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
		}
	}
	env.DescriptionPath = filepath.Join(dir, "summary.md")
	env.DarnTable = func(loomshed.DarnTold) (seatengine.Table, error) {
		return seatengine.Table{
			RolePrefix: "darn",
			Segment:    segmentcolor.Darn,
			Seats:      []seatengine.Seat{{Stencil: "darn-template-write", Outputs: []string{filepath.Join(dir, "description.md")}}},
		}, nil
	}
	env.Darn = loomshed.DarnDeps{
		RecordPath:      recordPath,
		SupportLogPath:  supportLogPath,
		StopMarkerPath:  filepath.Join(dir, "stop-marker"),
		CommittedRecord: func() (bool, error) { return false, nil },
		Commit:          func() error { return nil },
		LatestOutcome:   func() (loomshed.DarnOutcome, bool, error) { return loomshed.DarnOutcome{}, false, nil },
		BranchCommits:   func() ([]string, error) { return nil, nil },
		ScratchDir:      filepath.Join(dir, "scratch"),
		CheckRecord:     func() ([]discussionparser.Finding, error) { return nil, nil },

		ConditionStopMarkerPath: filepath.Join(dir, "condition-stop-marker"),
	}
	return env
}

// newDescribeTestEnv returns newTestEnv's Env with the Describe fields filled.
func newDescribeTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	dir := t.TempDir()
	env.DescriptionPath = filepath.Join(dir, "summary.md")
	env.DescribeTable = func() (seatengine.Table, error) {
		return seatengine.Table{
			RolePrefix: "describe",
			Segment:    segmentcolor.Describe,
			Seats:      []seatengine.Seat{{Stencil: "landing-template-describe", Outputs: []string{env.DescriptionPath}}},
		}, nil
	}
	env.CommitDescription = func() error { return nil }
	return env
}

// partsWriteTestEnv returns a newTestEnv with the PartsWrite entry's seams filled.
// Its table writes the parts file under the anchor.
func partsWriteTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	output := partsparser.File(env.AnchorPath)
	env.PartsTable = func() (seatengine.Table, error) {
		return seatengine.Table{
			RolePrefix: "parts",
			Segment:    segmentcolor.Plan,
			Seats:      []seatengine.Seat{{Stencil: "loom-template-parts", Outputs: []string{output}}},
		}, nil
	}
	env.CommitParts = func() error { return nil }
	return env
}

// partsPlanWriteTestEnv returns a newTestEnv with the PartsPlanWrite entry's seams filled.
// Its table has a chair writing the join record and one writer seat for the part "whole".
// The returned slice records every PartSeats the table source was handed.
func partsPlanWriteTestEnv(t *testing.T) (Env, *[]PartSeats) {
	t.Helper()
	env := newTestEnv(t)
	handed := new([]PartSeats)
	env.PartsPlanTable = func(seats PartSeats) (seatengine.Table, error) {
		*handed = append(*handed, seats)
		return seatengine.Table{
			RolePrefix: "parts-plan",
			Segment:    segmentcolor.Plan,
			Seats: []seatengine.Seat{
				{Stencil: "loom-template-parts-chair", Outputs: []string{partsparser.JoinRecord(env.AnchorPath)}},
				{Name: "whole", Stencil: "loom-template-part-writer", Outputs: []string{partsparser.PartOverview(env.AnchorPath, "whole")}, Writer: true},
			},
		}, nil
	}
	env.CommitPartsPlan = func() error { return nil }
	return env, handed
}

// hardenTestEnv returns newTestEnv's Env with a test campaign set.
func hardenTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Harden, _ = newTestCampaign(t, env)
	return env
}

// driftTestEnv returns newTestEnv(t) with every Env.Drift seam filled by a no-op.
func driftTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.DescriptionPath = filepath.Join(t.TempDir(), "summary.md")
	env.Drift = driftengine.Deps{
		Config:      func() (driftengine.Config, error) { return driftengine.Config{}, nil },
		Status:      func() (shedengine.Status, error) { return shedengine.Status{}, nil },
		Head:        func() (string, error) { return "head", nil },
		BranchPoint: func() (string, error) { return "branch-point", nil },
		DirtyPaths:  func() ([]string, error) { return nil, nil },
		Commit:      func([]string) error { return nil },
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
		ExpectTable:  func(string) (seatengine.Table, error) { return seatengine.Table{}, nil },
		StartCapture: func() error { return nil },
		JudgeTable:   func(string) (seatengine.Table, error) { return seatengine.Table{}, nil },
		Checkouts: func() (fabriclayout.CheckoutState, fabriclayout.CheckoutState, error) {
			return fabriclayout.CheckoutState{}, fabriclayout.CheckoutState{}, nil
		},
		RecordsChangedSince: func(string) ([]string, error) { return nil, nil },
		RecordsCommitsSince: func(string) ([]driftengine.RecordsCommit, error) { return nil, nil },
		RecordsFileAt:       func(string, string) ([]byte, bool, error) { return nil, false, nil },
		EndRoles:            func([]string) error { return nil },
		CaptureCurrent: func(context.Context) (driftengine.CurrentCapture, error) {
			return driftengine.CurrentCapture{}, nil
		},
		RunCapture: func(context.Context) (driftengine.CaptureRecord, error) {
			return driftengine.CaptureRecord{}, nil
		},
		Sleep: func(context.Context, time.Duration) error { return nil },
		Compare: func(context.Context) (driftengine.CompareResult, error) {
			return driftengine.CompareResult{}, nil
		},
	}
	return env
}

// reworkTestEnv returns newTestEnv(t) with every Rework seam filled.
func reworkTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	dir := t.TempDir()
	env.Rework = loomshed.PRReworkDeps{
		PlanDir:        filepath.Join(dir, "plan"),
		ReworkDir:      filepath.Join(dir, "rework"),
		ReworkDirRel:   "_lym/loom/rework",
		ReviewsDir:     filepath.Join(dir, "reviews"),
		ReadCommitted:  func(string) ([]byte, bool, error) { return nil, false, nil },
		ArchiveWebster: func(string) error { return nil },
	}
	return env
}

// newRecordedCommandTestEnv returns newTestEnv(t) with the Command seams filled for a Command row,
// and a pointer to the timeout the filled Run seam last received.
// ExecutableSetting is left nil, as the entry takes the lookup from the Env field at build time only.
func newRecordedCommandTestEnv(t *testing.T) (Env, *time.Duration) {
	t.Helper()
	env := newTestEnv(t)
	dir := t.TempDir()
	var gotTimeout time.Duration
	env.Setting = fakeSetting(commandTestSettings())
	env.Command.Dir = dir
	env.Command.Lym = "lym"
	env.Command.Slug = "task"
	env.Command.Rerun = "lym batten run task"
	env.Command.LogPath = func(row string) string { return filepath.Join(dir, row+".log") }
	env.Command.Run = func(_ context.Context, _, _, _ string, timeout time.Duration) (shedadapters.CommandResult, error) {
		gotTimeout = timeout
		return shedadapters.CommandResult{}, nil
	}
	return env, &gotTimeout
}

// newCommandTestEnv is newRecordedCommandTestEnv for a caller that reads no timeout.
func newCommandTestEnv(t *testing.T) Env {
	t.Helper()
	env, _ := newRecordedCommandTestEnv(t)
	return env
}

// newImplementerTestEnv returns newTestEnv with a setting lookup answering arras.implementer with webster.
func newImplementerTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Setting = fakeSetting(map[string]any{"arras.implementer": "webster"})
	return env
}

// dependencyAwaitTestEnv returns a filled Env with a landing env.
func dependencyAwaitTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Landing = validLandingDeps(t)
	return env
}

// aheadCheckTestEnv returns a filled Env whose setting lookup answers aheadCheckTestSettings.
func aheadCheckTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Setting = fakeSetting(aheadCheckTestSettings())
	return env
}

// newTestEnvWithSeedChild returns newTestEnv(t) with Env.SeedChild filled with no-op fakes.
func newTestEnvWithSeedChild(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.SeedChild = battenshed.SeedChildDeps{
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
	}
	return env
}
