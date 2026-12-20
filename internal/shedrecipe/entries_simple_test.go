// entries_simple_test.go covers what the value-only entries of entries_simple.go hand their producers:
// the block row's outcome, the preflight checks, the landing gate key and Webster's drift gate.

package shedrecipe

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// nilFabricOpener is a landingshed pair-opener closure fake. It returns a typed-nil
// *fabricengine.Fabric and a nil error, which legally satisfies NewFinalize -- it
// constructs its resolver from the interface value the fabric handle is stored behind, and a nil
// check on an interface holding a typed-nil pointer still passes -- without ever dereferencing the
// handle.
func nilFabricOpener() (*fabricengine.Fabric, error) {
	return nil, nil
}

// zeroEnvField returns a copy of env with the named field set to its Go zero value.
// field is either a top-level Env field name or a dotted name of a nested seam or value.
func zeroEnvField(env Env, field string) Env {
	switch field {
	case "Cwd":
		env.Cwd = ""
	case "ConfigDirs.Anchor":
		env.ConfigDirs.Anchor = ""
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

func TestSimpleEntries_HappyPath(t *testing.T) {
	tiergate.Require(t, 0)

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
		{name: "Finalize defaults to its row name", entry: finalizeEntry, row: "Finalize", cfg: Config{}, wantKey: "finalize"},
		{name: "Finalize takes gate_key", entry: finalizeEntry, row: "Finalize", cfg: Config{"gate_key": "custom"}, wantKey: "custom"},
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

// TestWebsterEntry_GateKeys covers the "gates" key of websterEntry:
// a `drift` entry reaches the run-level gate Merriam's run is handed,
// and the run is handed the parent merge over the landing deps.
func TestWebsterEntry_GateKeys(t *testing.T) {
	tiergate.Require(t, 0)
	env := newTestEnv(t)
	env.Landing = validLandingDeps(t)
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
	if len(received) == 1 && received[0].MergeParent == nil {
		t.Error("Webster run was handed no parent merge; want the one over the landing deps")
	}
}
