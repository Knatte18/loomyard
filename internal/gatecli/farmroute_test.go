// farmroute_test.go covers which tier runs may go to the farm and which farm results are rerun for slice pressure.
// Nothing is spawned.

package gatecli

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmRoute(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cfg := gateslot.Config{Farm: gateslot.FarmConfig{Enabled: true, Listen: "127.0.0.1:1"}}
	goJSON := gateslot.Tier{Counter: counterGoJSON}

	noFarm := gateslot.Tier{Counter: counterGoJSON, NoFarm: true}

	tests := []struct {
		name     string
		args     []string
		checkout string
		tier     gateslot.Tier
		host     string
		hostFlag string
		want     bool
	}{
		{"a go-json tier goes", nil, "", goJSON, "", "", true},
		{"an overlay flag with its file stays local", []string{"-overlay=/tmp/overlay.json", "-run=^(TestA)$"}, "", goJSON, "", "", false},
		{"an overlay flag spelled apart from its file stays local", []string{"--overlay", "/tmp/overlay.json"}, "", goJSON, "", "", false},
		{"a run on a temp checkout stays local", nil, "/tmp/checkout", goJSON, "", "", false},
		{"a vstest tier stays local", nil, "", gateslot.Tier{Counter: counterVSTest}, "", "", false},
		{"a call whose host is local stays local", nil, "", goJSON, beamsetting.GateHostLocal, "", false},
		{"a call whose host is farm goes", nil, "", goJSON, beamsetting.GateHostFarm, "", true},
		{"a tier kept off the farm stays local", nil, "", noFarm, beamsetting.GateHostAuto, "", false},
		{"a tier kept off the farm stays local when the setting names the farm", nil, "", noFarm, beamsetting.GateHostFarm, "", false},
		{"a tier kept off the farm goes when the call's --host names the farm", nil, "", noFarm, beamsetting.GateHostFarm, beamsetting.GateHostFarm, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			exe := &execution{pool: &gateslot.Pool{}, placeOn: tt.host, request: testRequest{args: tt.args, checkoutRoot: tt.checkout, host: tt.hostFlag}}

			if got := farmRoute(cfg, tierRun{tier: tt.tier}, exe); got != tt.want {
				t.Errorf("farmRoute(args %q, counter %q, no farm %v, host %q, --host %q) = %v; want %v", tt.args, tt.tier.Counter, tt.tier.NoFarm, tt.host, tt.hostFlag, got, tt.want)
			}
		})
	}
}

// answeringLease is a farmLease that gives answer as its grant.
type answeringLease struct {
	farmLease
	answer farmwire.LeaseAnswer
}

// Answer implements farmLease.
func (l answeringLease) Answer() farmwire.LeaseAnswer { return l.answer }

func TestFollowUpLeaseAnswersWhatTheEarlierRunLeftOnTheFarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		trees    []string
		sentBase string
		want     []string
	}{
		{"a sent tree is listed first", []string{"b", "c"}, "a", []string{"a", "b", "c"}},
		{"a sent tree already held moves first", []string{"b", "a"}, "a", []string{"a", "b"}},
		{"a whole-tree run leaves the list as it was", []string{"b"}, "", []string{"b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first := farmwire.LeaseAnswer{Machine: "farm", Trees: tt.trees, MissingModules: []farmwire.Module{{Path: "m"}}}

			got := followUpLease{farmLease: answeringLease{answer: first}, sentBase: tt.sentBase}.Answer()

			if !slices.Equal(got.Trees, tt.want) || got.MissingModules != nil || got.Machine != "farm" {
				t.Errorf("Answer() = trees %q, missing modules %v, machine %q; want trees %q, no missing modules, machine farm",
					got.Trees, got.MissingModules, got.Machine, tt.want)
			}
		})
	}
}

func TestFarmRerunCauseOfASlicePressureStop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cause, signal, pressured := farmRerunCause(tierResult{slicePressure: true})

	if !strings.Contains(cause, "memory limit other load filled") || signal != "" || !pressured {
		t.Errorf("farmRerunCause() = %q, %q, %v; want a rerun for slice pressure", cause, signal, pressured)
	}
}
