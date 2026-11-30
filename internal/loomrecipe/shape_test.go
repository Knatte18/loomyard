// shape_test.go holds the package's one row table and the tests of the list New builds.
// They cover the real Publish/Finalize swap and told-field threading.
// They also cover a missing-Landing-closure construction failure and the routing-graph guard.

package loomrecipe

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/preflightshed"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedcheckkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// wantProducerRow is one expected row of the producer table: its name, engine and concrete producer type.
// The engine is recorded here because a producer definition cannot derive it.
// producerType is the expected concrete Producer type, read via reflect.TypeOf.
type wantProducerRow struct {
	name         string
	engine       string
	producerType reflect.Type
}

// rowEngines maps each expected row's name to its backing engine name.
func rowEngines() map[string]string {
	engines := make(map[string]string, len(wantProducerTable))
	for _, row := range wantProducerTable {
		engines[row.name] = row.engine
	}
	return engines
}

var (
	bouncerType      = reflect.TypeOf(&shedadapters.Bouncer{})
	burlerReviewType = reflect.TypeOf(&shedadapters.BurlerReviewProducer{})
	burlerFixType    = reflect.TypeOf(&shedadapters.BurlerFixProducer{})

	driftBaselineType = reflect.TypeOf(&driftengine.DriftBaseline{})
	driftAwaitType    = reflect.TypeOf(&driftengine.DriftAwait{})
	driftExpectType   = reflect.TypeOf(&driftengine.DriftExpect{})
	driftVerifyType   = reflect.TypeOf(&driftengine.DriftVerify{})

	dependencyAwaitType = reflect.TypeOf(loomshed.NewDependencyAwait("", "", loomshed.DependencyAwaitDeps{}))
)

// blockProducerType returns the concrete type of the Block engine's producer for the Motif and Jacquard rows.
// shedrecipe does not export that type, so the test builds the producer and reads its type.
func blockProducerType() reflect.Type {
	construct, err := shedrecipe.Lookup(shedrecipe.EngineBlock)
	if err != nil {
		panic(err)
	}
	p, err := construct(shedrecipe.RowIdentity{Name: loomshed.NameMotif}, nil, shedrecipe.Env{})
	if err != nil {
		panic(err)
	}
	return reflect.TypeOf(p)
}

// frictionReflectProducerType returns the dynamic type of the producer that loomshed.NewFrictionReflect builds.
func frictionReflectProducerType() reflect.Type {
	p, err := loomshed.NewFrictionReflect("", func() string { return "" })
	if err != nil {
		panic(err)
	}
	return reflect.TypeOf(p)
}

var wantProducerTable = []wantProducerRow{
	{loomshed.NameMotif, shedrecipe.EngineBlock, blockProducerType()},
	{loomshed.NameDiscussionWrite, "DiscussionWrite", reflect.TypeOf(loomshed.NewDiscussionWrite("", nil, nil))},
	{loomshed.NameDiscussionBouncer, "Bouncer", bouncerType},
	{loomshed.NameDiscussionBurlerReview, "BurlerReview", burlerReviewType},
	{loomshed.NameDiscussionBurlerFix, "BurlerFix", burlerFixType},
	{loomshed.NameJacquard, shedrecipe.EngineBlock, blockProducerType()},
	{loomshed.NamePreflight, "Preflight", reflect.TypeOf(preflightshed.NewPreflightWithChecks("", "", preflightshed.Checks{}))},
	{loomshed.NameRecordSeed, shedrecipe.LoomSeedEngine, reflect.TypeOf(loomshed.NewRecordSeed("", loomshed.RecordSeedDeps{}))},
	{loomshed.NameAheadCheck, "AheadCheck", reflect.TypeOf(loomshed.NewAheadCheck("", nil, loomshed.AheadCheckDeps{}))},
	{loomshed.NameAheadAwait, "DependencyAwait", dependencyAwaitType},
	{loomshed.NameDriftBaseline, "DriftBaseline", driftBaselineType},
	{loomshed.NamePartsWrite, "PartsWrite", reflect.TypeOf(loomshed.NewPlanWrite("", nil, nil))},
	{loomshed.NamePartsPlanWrite, "PartsPlanWrite", reflect.TypeOf(loomshed.NewPlanWrite("", nil, nil))},
	{loomshed.NamePlanWrite, "PlanWrite", reflect.TypeOf(loomshed.NewPlanWrite("", nil, nil))},
	{loomshed.NamePlanBouncer, "Bouncer", bouncerType},
	{loomshed.NamePlanBurlerReview, "BurlerReview", burlerReviewType},
	{loomshed.NamePlanBurlerFix, "BurlerFix", burlerFixType},
	{loomshed.NameDependencyAwait, "DependencyAwait", dependencyAwaitType},
	{loomshed.NameDriftAwait, "DriftAwait", driftAwaitType},
	{loomshed.NameDriftExpect, "DriftExpect", driftExpectType},
	{loomshed.NameWebster, "Implementer", reflect.TypeOf(loomshed.NewWebsterProducer("", configengine.Dirs{}, nil, websterengine.RunDeps{}, nil, weaverengine.ActiveDeps{}))},
	{loomshed.NameParentAlign, "ParentAlign", reflect.TypeOf(&landingshed.ParentAlign{})},
	{loomshed.NameDriftVerify, "DriftVerify", driftVerifyType},
	{loomshed.NameCodeBouncer, "Bouncer", bouncerType},
	{loomshed.NameCodeBurlerReview, "BurlerReview", burlerReviewType},
	{loomshed.NameCodeBurlerFix, "BurlerFix", burlerFixType},
	{loomshed.NameDriftRecheck, "DriftVerify", driftVerifyType},
	{loomshed.NameDescribe, "Describe", reflect.TypeOf(loomshed.NewDiscussionWrite("", nil, nil))},
	{loomshed.NamePRReview, "PRReview", reflect.TypeOf(&landingshed.PRReview{})},
	{loomshed.NameFinalize, "Finalize", reflect.TypeOf(&landingshed.Finalize{})},
	{loomshed.NameFrictionReflect, "FrictionReflect", frictionReflectProducerType()},
}

// testEnv builds the shedrecipe.Env and shedbuild.ShedPaths pair from envkit.FullEnv.
// Its path fields are absolute paths under one t.TempDir().
// It seeds the bouncer stencils and replaces the webster run, the shuttle, the seats and the burler with fakes,
// so the discussion and plan paths it points at stay absent on disk.
// ApprovePlan keeps FullEnv's non-nil no-op.
// This file's subject is the constructed producer table and its routing graph.
// No assertion here reads the plan's approval flag.
func testEnv(t *testing.T) (shedrecipe.Env, shedbuild.ShedPaths) {
	t.Helper()

	env := envkit.FullEnv(t)
	dir := filepath.Dir(env.StatusPath)
	stencilkit.SeedInto(t, env.StencilsDir)
	env.WebsterRun = (&fakeWebsterRun{}).run
	env.Shuttle = newLoomShuttle("", false)
	env.Seats = newLoomSeats("", false)
	env.Burler = newLoomBurler(t)
	env.Now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }

	paths := shedbuild.ShedPaths{
		StatusPath:     env.StatusPath,
		LockPath:       filepath.Join(dir, "run.lock"),
		StatusLockPath: env.StatusLockPath,
		MaxBounces:     3,
	}

	return env, paths
}

func TestNew_ToldShedFields(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}

	if shed.StatusPath != paths.StatusPath {
		t.Errorf("shed.StatusPath = %q; want %q", shed.StatusPath, paths.StatusPath)
	}
	if shed.LockPath != paths.LockPath {
		t.Errorf("shed.LockPath = %q; want %q", shed.LockPath, paths.LockPath)
	}
	if shed.StatusLockPath != paths.StatusLockPath {
		t.Errorf("shed.StatusLockPath = %q; want %q", shed.StatusLockPath, paths.StatusLockPath)
	}
	if shed.MaxBounces != paths.MaxBounces {
		t.Errorf("shed.MaxBounces = %d; want %d", shed.MaxBounces, paths.MaxBounces)
	}
}

// TestNew_MergeInAndFinalizeAreRealProducers asserts that the Parent-Align and Finalize rows have real producers.
// Each row's producer is the real landingshed type, not a stub.
// It also asserts that both rows keep their escalate-on-stuck setting.
func TestNew_MergeInAndFinalizeAreRealProducers(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}

	var mergeInRow, finalizeRow *shedengine.ProducerDef
	for i := range shed.Producers {
		switch shed.Producers[i].Name {
		case loomshed.NameParentAlign:
			mergeInRow = &shed.Producers[i]
		case loomshed.NameFinalize:
			finalizeRow = &shed.Producers[i]
		}
	}
	if mergeInRow == nil {
		t.Fatalf("New() producer list has no row named %q", loomshed.NameParentAlign)
	}
	if finalizeRow == nil {
		t.Fatalf("New() producer list has no row named %q", loomshed.NameFinalize)
	}

	if _, ok := mergeInRow.Producer.(*landingshed.ParentAlign); !ok {
		t.Errorf("row %q Producer = %T; want *landingshed.ParentAlign, not the stub", loomshed.NameParentAlign, mergeInRow.Producer)
	}
	if _, ok := finalizeRow.Producer.(*landingshed.Finalize); !ok {
		t.Errorf("row %q Producer = %T; want *landingshed.Finalize, not the stub", loomshed.NameFinalize, finalizeRow.Producer)
	}
	if mergeInRow.OnStuck != "" {
		t.Errorf("row %q OnStuck = %q; want \"\" (escalate, never bounce)", loomshed.NameParentAlign, mergeInRow.OnStuck)
	}
	if finalizeRow.OnStuck != "" {
		t.Errorf("row %q OnStuck = %q; want \"\" (escalate, never bounce)", loomshed.NameFinalize, finalizeRow.OnStuck)
	}
}

// TestNew_MissingLandingClosureReturnsError asserts that New returns an error when a landing closure is missing.
// Without that check, New would return a list that panics at call time.
// New surfaces the construction failure of landingshed.NewParentAlign instead of discarding it.
func TestNew_MissingLandingClosureReturnsError(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	env.Landing.MergeBase = nil

	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err == nil {
		t.Fatalf("New() error = nil; want non-nil error for an Env.Landing missing a required closure")
	}
	if shed != nil {
		t.Errorf("New() shed = %+v; want nil alongside a non-nil error", shed)
	}
	if !strings.Contains(err.Error(), "ParentAlign") {
		t.Errorf("New() error = %q; want it to name the offending row %q", err.Error(), "ParentAlign")
	}
}

func TestNew_PassesShedValidation(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	shed.Producers[0].Producer = fakeAlwaysDoneProducer{}

	if err := loomshed.Seed(paths.StatusPath, paths.StatusLockPath, "validation-slug", "validation-parent"); err != nil {
		t.Fatalf("Seed(): %v", err)
	}

	// Run exercises (*Shed).validate() indirectly, since validate is unexported.
	// A validation error surfaces as a non-nil error from Run before the status file is read.
	// Its causes include a typo'd OnStuck, a duplicate name, and two lock paths naming one file.
	// The fake seat runner writes nothing, because env.Seats is a non-writing newLoomSeats.
	// So the Discussion-Write gate fails on its first evaluation.
	// It reads exactly the two files the fake did not write.
	// Every test fake evaluates a gate once, so this is its only evaluation.
	// Discussion-Write carries no on_stuck, so the failed gate blocks the run with no bounce budget in play.
	// The run ends blocked, an ordinary outcome rather than a validation failure, which is what this test expects.
	result, err := shed.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v; want nil (no shedengine.validate() failure)", err)
	}
	if result.Outcome != shedengine.RunBlocked {
		t.Errorf("Run() outcome = %q; want %q (Discussion-Write's own gate failed with no on_stuck to bounce to)", result.Outcome, shedengine.RunBlocked)
	}
}

// TestNew_RoutingGraphIsClean guards the Bouncer/Burler ring of the constructed producer table.
//
// It catches a Burler row left with OnDone: "" (reported as unexpected-terminal).
// It catches a Bouncer whose OnDone never exits its segment (reported as unreachable downstream).
// It catches a Bouncer whose OnStuck never routes back to it (reported as blind-gate).
//
// It does not catch a Burler row that hands back via OnDone instead of OnStuck.
// Both wirings produce the identical routing graph.
// The difference is a verdict returned inside Call, which shedcheckkit.Check never inspects.
func TestNew_RoutingGraphIsClean(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}

	findings := shedcheckkit.Check(shed.Producers, loomshed.NameMotif, []string{loomshed.NameFrictionReflect})
	for _, f := range findings {
		t.Errorf("%s", f.String())
	}
}
