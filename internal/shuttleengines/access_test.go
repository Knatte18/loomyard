// access_test.go tests Access, the seam that chooses the broker inside a tent and the in-process reed engine outside.

package shuttleengines

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stubBroker is a broker whose every request panics, since Access only builds over it.
type stubBroker struct {
	shuttleengine.Broker
}

// TestInProcessReed verifies that the in-process reed builder refuses inside a tent, naming the host shell.
// Outside a tent it builds the engine.
// It sets the tent mark, so it is not parallel.
func TestInProcessReed(t *testing.T) {
	tiergate.Require(t, 0)
	anchor := t.TempDir()
	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: anchor}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig reed: %v", err)
	}
	geometry := reedengine.Geometry{AnchorPath: anchor, WorktreeRoot: anchor}

	tests := []struct {
		name        string
		mark        string
		wantRefusal string
	}{
		{name: "OutsideTentBuildsEngine"},
		{
			name: "InsideTentRefusesNamingHostShell",
			mark: "1",
			wantRefusal: "shuttle: no broker request covers this operation: " +
				"lym example reaches reed's tmux server; run the verb from a host shell, outside the tent",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tenting.InsideEnv, tt.mark)
			engine, err := InProcessReed(reedCfg, geometry, "lym example")
			if tt.wantRefusal == "" {
				if err != nil || engine == nil {
					t.Errorf("InProcessReed() = %v, %v; want an engine and no error", engine, err)
				}
				return
			}
			if engine != nil {
				t.Errorf("InProcessReed() engine = %v; want nil", engine)
			}
			if !errors.Is(err, shuttleengine.ErrNoBrokerRequest) || err.Error() != tt.wantRefusal {
				t.Errorf("InProcessReed() error = %v; want %q wrapping ErrNoBrokerRequest", err, tt.wantRefusal)
			}
		})
	}
}

// TestAccess verifies the seam's choice by the tent mark.
// It sets the tent mark, so it is not parallel.
func TestAccess(t *testing.T) {
	tiergate.Require(t, 0)
	anchor := t.TempDir()
	dirs := configengine.Dirs{Anchor: anchor}
	shuttleCfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		t.Fatalf("LoadConfig shuttle: %v", err)
	}
	reedCfg, err := reedengine.LoadConfig(dirs, "reed")
	if err != nil {
		t.Fatalf("LoadConfig reed: %v", err)
	}
	dialError := errors.New("broker unreachable")

	tests := []struct {
		name         string
		tented       bool
		dial         func() (shuttleengine.Broker, error)
		wantErr      error
		wantAnyErr   bool
		wantBrokered bool
		wantDials    int
	}{
		{name: "OutsideTentTakesEngineAndNeverDials", wantDials: 0},
		{name: "InsideTentTakesBrokerAndDialsOnce", tented: true, wantBrokered: true, wantDials: 1},
		{name: "InsideTentReturnsDialError", tented: true, wantErr: dialError, wantDials: 1},
		{name: "InsideTentRefusesMissingDial", tented: true, wantAnyErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.tented {
				t.Setenv(tenting.InsideEnv, "1")
			} else {
				t.Setenv(tenting.InsideEnv, "")
			}
			dials := 0
			spec := AccessSpec{
				ReedConfig:    reedCfg,
				ReedGeometry:  reedengine.Geometry{AnchorPath: anchor, WorktreeRoot: anchor},
				ShuttleConfig: shuttleCfg,
				Dirs:          dirs,
			}
			if tt.name != "InsideTentRefusesMissingDial" {
				spec.Broker = func() (shuttleengine.Broker, error) {
					dials++
					if tt.wantErr != nil {
						return nil, tt.wantErr
					}
					return stubBroker{}, nil
				}
			}
			access, err := Access(spec)
			if dials != tt.wantDials {
				t.Errorf("Access dialled %d times; want %d", dials, tt.wantDials)
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Access error = %v; want %v", err, tt.wantErr)
				}
				return
			}
			if tt.wantAnyErr {
				if err == nil {
					t.Fatal("Access error = nil; want a refusal of the missing dial")
				}
				return
			}
			if err != nil {
				t.Fatalf("Access: %v", err)
			}
			if got := access.Runner.Brokered(); got != tt.wantBrokered {
				t.Errorf("Runner.Brokered() = %v; want %v", got, tt.wantBrokered)
			}
			_, isBrokerReed := access.Reed.(*shuttleengine.BrokerReed)
			if isBrokerReed != tt.wantBrokered {
				t.Errorf("Reed is a *BrokerReed = %v; want %v", isBrokerReed, tt.wantBrokered)
			}
			if gotNil := access.Engine == nil; gotNil != tt.wantBrokered {
				t.Errorf("Engine == nil is %v; want %v", gotNil, tt.wantBrokered)
			}
		})
	}
}
