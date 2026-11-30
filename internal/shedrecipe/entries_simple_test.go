// entries_simple_test.go is table-driven over the value-only entries simpleEntryCases lists: a happy-path table and an under-filled-Env table, plus the entry-specific subtests entries_simple.go's own doc comments call out.

package shedrecipe

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// nilFabricOpener is a landingshed pair-opener closure fake. It returns a typed-nil
// *fabricengine.Fabric and a nil error, which legally satisfies NewParentAlign/NewFinalize -- both
// construct their resolver from the interface value the fabric handle is stored behind, and a nil
// check on an interface holding a typed-nil pointer still passes -- without ever dereferencing the
// handle.
func nilFabricOpener() (*fabricengine.Fabric, error) {
	return nil, nil
}

// validLandingDeps returns a landingshed.Deps filled with a synthetic-but-valid told value for
// every field NewParentAlign/NewFinalize require, deriving every path from t.TempDir().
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

// zeroEnvField returns a copy of env with the named field set to its Go zero value.
// field is either a top-level Env field name, a dotted WebsterDeps.<Field> name for one of the
// four seams websterEntry validates, or a dotted Pawl.<Field> name for a seam a pawl entry validates.
func zeroEnvField(env Env, field string) Env {
	switch field {
	case "Cwd":
		env.Cwd = ""
	case "AnchorPath":
		env.AnchorPath = ""
	case "ConfigDirs.Anchor":
		env.ConfigDirs.Anchor = ""
	case "WorktreeRoot":
		env.WorktreeRoot = ""
	case "StencilsDir":
		env.StencilsDir = ""
	case "RunRoot":
		env.RunRoot = ""
	case "DecisionRecordPath":
		env.DecisionRecordPath = ""
	case "SupportLogPath":
		env.SupportLogPath = ""
	case "WebsterRun":
		env.WebsterRun = nil
	case "CommitWebster":
		env.CommitWebster = nil
	case "WeaverRun":
		env.WeaverRun = nil
	case "WeaverDeps.Runner":
		env.WeaverDeps.Runner = nil
	case "WeaverDeps.Fixer":
		env.WeaverDeps.Fixer = nil
	case "WeaverDeps.Reed":
		env.WeaverDeps.Reed = nil
	case "WeaverDeps.CommitRecords":
		env.WeaverDeps.CommitRecords = nil
	case "WeaverDeps.RecordsHead":
		env.WeaverDeps.RecordsHead = nil
	case "WebsterDeps.Starter":
		env.WebsterDeps.Starter = nil
	case "WebsterDeps.Stopper":
		env.WebsterDeps.Stopper = nil
	case "WebsterDeps.Engines":
		env.WebsterDeps.Engines = nil
	case "WebsterDeps.RefMatcher":
		env.WebsterDeps.RefMatcher = nil
	case "Pawl.Slug":
		env.Pawl.Slug = ""
	case "Pawl.RunID":
		env.Pawl.RunID = ""
	case "Pawl.Paths.LandRequest":
		env.Pawl.Paths.LandRequest = ""
	case "Pawl.Paths.DobbyStopMarker":
		env.Pawl.Paths.DobbyStopMarker = ""
	case "Pawl.Paths.AwaitMarker":
		env.Pawl.Paths.AwaitMarker = ""
	case "Pawl.Paths.HandOffMarker":
		env.Pawl.Paths.HandOffMarker = ""
	case "Pawl.HandOff":
		env.Pawl.HandOff = nil
	case "Pawl.SetStatus":
		env.Pawl.SetStatus = nil
	case "Pawl.EntryProducer":
		env.Pawl.EntryProducer = nil
	case "Pawl.OwnedElsewhere":
		env.Pawl.OwnedElsewhere = nil
	case "Pawl.MarkBeam":
		env.Pawl.MarkBeam = nil
	case "Pawl.SpawnPush":
		env.Pawl.SpawnPush = nil
	case "Pawl.RegenerateWorkspace":
		env.Pawl.RegenerateWorkspace = nil
	case "Pawl.StopDobby":
		env.Pawl.StopDobby = nil
	case "Pawl.StartDobby":
		env.Pawl.StartDobby = nil
	case "Pawl.DobbyLive":
		env.Pawl.DobbyLive = nil
	case "Pawl.Recheck":
		env.Pawl.Recheck = nil
	case "Pawl.Notify":
		env.Pawl.Notify = nil
	case "Pawl.Paths.DrainMarker":
		env.Pawl.Paths.DrainMarker = ""
	case "Pawl.Autonomous":
		env.Pawl.Autonomous = nil
	case "Pawl.HoldsCommits":
		env.Pawl.HoldsCommits = nil
	case "Pawl.WorkRemains":
		env.Pawl.WorkRemains = nil
	case "Pawl.Down":
		env.Pawl.Down = nil
	case "Pawl.Now":
		env.Pawl.Now = nil
	case "Pawl.Sleep":
		env.Pawl.Sleep = nil
	default:
		panic(fmt.Sprintf("zeroEnvField: unknown field %q", field))
	}
	return env
}

// simpleEntryCase is one row of the table entries_simple_test.go's three shared tables drive.
type simpleEntryCase struct {
	// registryKey is the name this entry is registered under in registry.go.
	registryKey string
	// entry is the Constructor under test.
	entry Constructor
	// buildEnv returns a fully valid Env for this entry. It defaults to newTestEnv(t); ParentAlign and
	// Finalize override it because newTestEnv(t) leaves Env.Landing zero, which their underlying
	// constructors reject.
	buildEnv func(t *testing.T) Env
	// validatedFields lists every Env field (or WebsterDeps.<Field> seam) this entry validates, in
	// the same spelling zeroEnvField and the entries' own requireAbsRoot/requireSeam calls use.
	validatedFields []string
	// unreadField names one Env field this entry does not read, used to prove that blanking it
	// still lets construction succeed.
	unreadField string
}

func simpleEntryCases() []simpleEntryCase {
	return []simpleEntryCase{
		{
			registryKey:     "Preflight",
			entry:           preflightEntry,
			buildEnv:        newTestEnv,
			validatedFields: []string{"Cwd"},
			unreadField:     "AnchorPath",
		},
		{
			registryKey: "ParentAlign",
			entry:       parentAlignEntry,
			buildEnv: func(t *testing.T) Env {
				env := newTestEnv(t)
				env.Landing = validLandingDeps(t)
				return env
			},
			validatedFields: nil,
			unreadField:     "Cwd",
		},
		{
			registryKey: "Finalize",
			entry:       finalizeEntry,
			buildEnv: func(t *testing.T) Env {
				env := newTestEnv(t)
				env.Landing = validLandingDeps(t)
				return env
			},
			validatedFields: nil,
			unreadField:     "Cwd",
		},
		{
			registryKey:     "FrictionReflect",
			entry:           frictionReflectEntry,
			buildEnv:        newTestEnv,
			validatedFields: nil,
			unreadField:     "Cwd",
		},
		{
			registryKey:     "Stub",
			entry:           stubEntry,
			buildEnv:        newTestEnv,
			validatedFields: nil,
			unreadField:     "Cwd",
		},
		{
			registryKey:     EngineBlock,
			entry:           blockEntry,
			buildEnv:        newTestEnv,
			validatedFields: nil,
			unreadField:     "Cwd",
		},
		{
			registryKey:     "Webster",
			entry:           websterEntry,
			buildEnv:        newTestEnv,
			validatedFields: []string{"ConfigDirs.Anchor", "WebsterRun", "CommitWebster", "WebsterDeps.Starter", "WebsterDeps.Stopper", "WebsterDeps.Engines", "WebsterDeps.RefMatcher"},
			unreadField:     "Cwd",
		},
		{
			registryKey:     "BeamUp",
			entry:           beamUpEntry,
			buildEnv:        newTestEnv,
			validatedFields: []string{"Pawl.Paths.LandRequest", "Pawl.Paths.DobbyStopMarker", "Pawl.Paths.AwaitMarker", "Pawl.MarkBeam", "Pawl.SpawnPush", "Pawl.RegenerateWorkspace", "Pawl.HandOff", "Pawl.Notify", "Pawl.Paths.HandOffMarker"},
			unreadField:     "Pawl.Down",
		},
		{
			registryKey: "BeamAwait",
			entry:       beamAwaitEntry,
			buildEnv:    newTestEnv,
			validatedFields: []string{
				"Pawl.Paths.LandRequest", "Pawl.Paths.DobbyStopMarker", "Pawl.Paths.AwaitMarker", "Pawl.Slug", "Pawl.RunID",
				"Pawl.SetStatus", "Pawl.EntryProducer", "Pawl.OwnedElsewhere", "Pawl.StopDobby", "Pawl.StartDobby", "Pawl.DobbyLive",
				"Pawl.Recheck", "Pawl.Notify", "Pawl.Now", "Pawl.Sleep",
				"Pawl.Autonomous", "Pawl.HoldsCommits", "Pawl.WorkRemains", "Pawl.Paths.DrainMarker",
			},
			unreadField: "Pawl.Down",
		},
		{
			registryKey:     "BeamDown",
			entry:           beamDownEntry,
			buildEnv:        newTestEnv,
			validatedFields: []string{"Pawl.Down"},
			unreadField:     "Pawl.Notify",
		},
	}
}

func TestSimpleEntries_HappyPath(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range simpleEntryCases() {
		t.Run(tt.registryKey, func(t *testing.T) {
			producer, err := tt.entry(RowIdentity{Name: "row-name"}, Config{}, tt.buildEnv(t))
			if err != nil {
				t.Fatalf("%s() error = %v; want nil", tt.registryKey, err)
			}
			if producer == nil {
				t.Fatalf("%s() = nil producer; want non-nil", tt.registryKey)
			}
		})
	}

	// A block row's producer does no work: it returns Done at once.
	t.Run("Block producer returns Done", func(t *testing.T) {
		producer, err := blockEntry(RowIdentity{Name: "Motif"}, Config{}, Env{})
		if err != nil {
			t.Fatalf("blockEntry() error = %v; want nil", err)
		}
		outcome, output, err := producer.Call(context.Background())
		if outcome != shedengine.Done || !reflect.DeepEqual(output, shedengine.OutputPointer{}) || err != nil {
			t.Errorf("Call() = %q, %+v, %v; want done, an empty pointer, nil", outcome, output, err)
		}
	})

	// The Preflight row hands Env.PreflightStencils to its producer, so a failing check halts the row.
	t.Run("Preflight forwards the stencils check", func(t *testing.T) {
		env := newTestEnv(t)
		env.PreflightStencils = func() error { return errors.New("marker x that no value fills") }
		producer, err := preflightEntry(RowIdentity{Name: "Preflight"}, Config{}, env)
		if err != nil {
			t.Fatalf("preflightEntry() error = %v; want nil", err)
		}
		outcome, pointer, err := producer.Call(context.Background())
		if err != nil || outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, "seat stencils check failed: marker x that no value fills") {
			t.Errorf("Call() = %q, %q, %v; want stuck with the stencils reason, nil", outcome, pointer.Reason, err)
		}
	})

	// The Preflight row hands Env.PreflightDrift to its producer, so a failing check halts the row.
	t.Run("Preflight forwards the drift check", func(t *testing.T) {
		env := newTestEnv(t)
		env.PreflightDrift = func() error { return errors.New("the capture holds a retired placeholder") }
		producer, err := preflightEntry(RowIdentity{Name: "Preflight"}, Config{}, env)
		if err != nil {
			t.Fatalf("preflightEntry() error = %v; want nil", err)
		}
		outcome, pointer, err := producer.Call(context.Background())
		if err != nil || outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, "drift config check failed: the capture holds a retired placeholder") {
			t.Errorf("Call() = %q, %q, %v; want stuck with the drift reason, nil", outcome, pointer.Reason, err)
		}
	})

	// The landing rows run the gate key their config or row name picks, read from the producer's told Deps.
	landingRows := []struct {
		name    string
		entry   func(RowIdentity, Config, Env) (shedengine.ShedProducer, error)
		row     string
		cfg     Config
		wantKey string
		wantErr []string
	}{
		{name: "ParentAlign defaults to its row name", entry: parentAlignEntry, row: "Parent-Align", cfg: Config{}, wantKey: "parent-align"},
		{name: "Finalize defaults to its row name", entry: finalizeEntry, row: "Finalize", cfg: Config{}, wantKey: "finalize"},
		{name: "ParentAlign takes gate_key", entry: parentAlignEntry, row: "Parent-Align", cfg: Config{"gate_key": "custom"}, wantKey: "custom"},
		{name: "Finalize takes gate_key", entry: finalizeEntry, row: "Finalize", cfg: Config{"gate_key": "custom"}, wantKey: "custom"},
		{name: "ParentAlign refuses a non-string gate_key", entry: parentAlignEntry, row: "Parent-Align", cfg: Config{"gate_key": 3}, wantErr: []string{`"Parent-Align"`, `"gate_key"`, "way forward"}},
		{name: "Finalize refuses a non-string gate_key", entry: finalizeEntry, row: "Finalize", cfg: Config{"gate_key": 3}, wantErr: []string{`"Finalize"`, `"gate_key"`, "way forward"}},
	}
	for _, tt := range landingRows {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.Landing = validLandingDeps(t)
			producer, err := tt.entry(RowIdentity{Name: tt.row}, tt.cfg, env)
			if env.Landing.GateKey != "" {
				t.Errorf("Env.Landing.GateKey = %q after the entry; want it untouched, since each row sets its key on its own copy", env.Landing.GateKey)
			}
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("entry error = nil; want one containing %q", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("entry error = %v; want it to contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("entry error = %v; want nil", err)
			}
			deps := reflect.ValueOf(producer).Elem().FieldByName("deps")
			if got := deps.FieldByName("GateKey").String(); got != tt.wantKey {
				t.Errorf("producer gate key = %q; want %q", got, tt.wantKey)
			}
		})
	}
}

func TestSimpleEntries_UnderfilledEnv(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range simpleEntryCases() {
		t.Run(tt.registryKey, func(t *testing.T) {
			for _, field := range tt.validatedFields {
				t.Run("Blank"+strings.ReplaceAll(field, ".", "_"), func(t *testing.T) {
					env := zeroEnvField(tt.buildEnv(t), field)
					_, err := tt.entry(RowIdentity{Name: "row-name"}, Config{}, env)
					if err == nil {
						t.Fatalf("%s() error = nil; want non-nil when Env.%s is blank", tt.registryKey, field)
					}
					if !strings.Contains(err.Error(), field) {
						t.Errorf("%s() error = %v; want it to name field %q", tt.registryKey, err, field)
					}
				})
			}

			t.Run("BlankUnreadField_"+tt.unreadField, func(t *testing.T) {
				env := zeroEnvField(tt.buildEnv(t), tt.unreadField)
				producer, err := tt.entry(RowIdentity{Name: "row-name"}, Config{}, env)
				if err != nil {
					t.Fatalf("%s() error = %v; want nil when the blanked field (%s) is not one this entry reads", tt.registryKey, err, tt.unreadField)
				}
				if producer == nil {
					t.Fatalf("%s() = nil producer; want non-nil", tt.registryKey)
				}
			})
		})
	}
}

// TestWebsterEntry_SeamFields covers websterEntry's four required WebsterDeps seams beyond the
// shared under-filled-Env table: each nil in turn fails naming that field, and a WebsterDeps with
// Batcher nil (newTestEnv's own default) still constructs successfully.
func TestWebsterEntry_SeamFields(t *testing.T) {
	tiergate.Require(t, 0)
	seamFields := []string{"WebsterDeps.Starter", "WebsterDeps.Stopper", "WebsterDeps.Engines", "WebsterDeps.RefMatcher"}
	for _, field := range seamFields {
		t.Run("Nil"+strings.ReplaceAll(field, ".", "_"), func(t *testing.T) {
			env := zeroEnvField(newTestEnv(t), field)
			_, err := websterEntry(RowIdentity{Name: "Webster"}, Config{}, env)
			if err == nil {
				t.Fatalf("websterEntry() error = nil; want non-nil when %s is nil", field)
			}
			if !strings.Contains(err.Error(), field) {
				t.Errorf("websterEntry() error = %v; want it to name field %q", err, field)
			}
		})
	}

	t.Run("BatcherNil", func(t *testing.T) {
		env := newTestEnv(t)
		if env.WebsterDeps.Batcher != nil {
			t.Fatalf("newTestEnv(t).WebsterDeps.Batcher = %v; want nil by default", env.WebsterDeps.Batcher)
		}
		producer, err := websterEntry(RowIdentity{Name: "Webster"}, Config{}, env)
		if err != nil {
			t.Fatalf("websterEntry() error = %v; want nil", err)
		}
		if producer == nil {
			t.Fatalf("websterEntry() = nil producer; want non-nil")
		}
	})
}

// TestWebsterEntry_GateKeys covers the "gates" key websterEntry resolves through resolveGateSpec:
// an absent "gates" constructs, a `drift` entry reaches the run-level gate Merriam's run is handed, and a name outside the closed vocabulary is rejected, since no Webster validator exists to name.
func TestWebsterEntry_GateKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("AbsentGateConstructs", func(t *testing.T) {
		producer, err := websterEntry(RowIdentity{Name: "Webster"}, Config{}, newTestEnv(t))
		if err != nil {
			t.Fatalf("websterEntry() error = %v; want nil", err)
		}
		if producer == nil {
			t.Fatalf("websterEntry() = nil producer; want non-nil")
		}
	})

	t.Run("DriftGateReachesTheRunLevelGate", func(t *testing.T) {
		env := newTestEnv(t)
		env.ImplementerSeam = weaverengine.ActiveDeps{AnchorRoot: t.TempDir()}
		var received []websterengine.RunDeps
		env.WebsterRun = func(deps websterengine.RunDeps, _ websterengine.RunOptions) (websterengine.RunResult, error) {
			received = append(received, deps)
			return websterengine.RunResult{Outcome: "done"}, nil
		}
		producer, err := websterEntry(RowIdentity{Name: "Webster"}, gatesCfg("drift", 3), env)
		if err != nil {
			t.Fatalf("websterEntry() error = %v; want nil", err)
		}
		shedfake.RequireOutcome(t, producer, shedengine.Done)
		if len(received) != 1 || len(received[0].Gate) != 1 || received[0].Gate[0].Name != "drift" || received[0].Gate[0].Attempts != 3 || received[0].Gate[0].Gate == nil {
			t.Errorf("Webster run was handed gates %+v; want the one drift entry with 3 attempts and its closure", received)
		}
	})

	t.Run("UnknownValidatorRejected", func(t *testing.T) {
		_, err := websterEntry(RowIdentity{Name: "Webster"}, gatesCfg("webster", 3), newTestEnv(t))
		if err == nil {
			t.Fatalf("websterEntry() error = nil; want non-nil for an unregistered validator name")
		}
		if !strings.Contains(err.Error(), "Webster") {
			t.Errorf("websterEntry() error = %v; want it to name the row", err)
		}
	})
}

// TestFinalizeEntry_LandingRejected asserts finalizeEntry surfaces landingshed.NewFinalize's own
// rejection of a zero Deps wrapped with this package's own error-text prefix, not passed through
// raw.
func TestFinalizeEntry_LandingRejected(t *testing.T) {
	tiergate.Require(t, 0)
	env := newTestEnv(t)
	_, err := finalizeEntry(RowIdentity{Name: "row-name"}, Config{}, env)
	if err == nil {
		t.Fatalf("finalizeEntry() error = nil; want non-nil for a zero Env.Landing")
	}
	if !strings.HasPrefix(err.Error(), "shedrecipe: Finalize: ") {
		t.Errorf("finalizeEntry() error = %v; want it to carry this package's own %q prefix, not a raw pass-through", err, "shedrecipe: Finalize: ")
	}
}

func TestFrictionReflectEntry_NilClosureRejected(t *testing.T) {
	tiergate.Require(t, 0)
	env := newTestEnv(t)
	env.ReflectFriction = nil
	producer, err := frictionReflectEntry(RowIdentity{Name: "Friction-Reflect"}, Config{}, env)
	if err == nil {
		t.Fatal("frictionReflectEntry(nil closure) error = nil; want non-nil")
	}
	if !strings.Contains(err.Error(), "FrictionReflect") {
		t.Errorf("frictionReflectEntry(nil closure) error = %v; want it to name %q", err, "FrictionReflect")
	}
	if producer != nil {
		t.Errorf("frictionReflectEntry(nil closure) producer = %v; want nil", producer)
	}
}
