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
		// invocations is the number of invocations the tier run has.
		invocations int
		host        string
		hostFlag    string
		want        bool
	}{
		{"a go-json tier goes", nil, "", goJSON, 1, "", "", true},
		{"an overlay flag with its file stays local", []string{"-overlay=/tmp/overlay.json", "-run=^(TestA)$"}, "", goJSON, 1, "", "", false},
		{"an overlay flag spelled apart from its file stays local", []string{"--overlay", "/tmp/overlay.json"}, "", goJSON, 1, "", "", false},
		{"a run on a temp checkout stays local", nil, "/tmp/checkout", goJSON, 1, "", "", false},
		{"a vstest tier with no results file goes", nil, "", gateslot.Tier{Counter: counterVSTest}, 1, "", "", true},
		{"a vstest tier with two invocations stays local", nil, "", gateslot.Tier{Counter: counterVSTest}, 2, "", "", false},
		{"a go-json tier with two invocations goes", nil, "", goJSON, 2, "", "", true},
		{"a vstest tier with a TRX results file stays local", nil, "", gateslot.Tier{Counter: counterVSTest, Results: gateslot.ResultsTRX}, 1, "", "", false},
		{"a call whose host is local stays local", nil, "", goJSON, 1, beamsetting.GateHostLocal, "", false},
		{"a call whose host is farm goes", nil, "", goJSON, 1, beamsetting.GateHostFarm, "", true},
		{"a tier kept off the farm stays local", nil, "", noFarm, 1, beamsetting.GateHostAuto, "", false},
		{"a tier kept off the farm stays local when the setting names the farm", nil, "", noFarm, 1, beamsetting.GateHostFarm, "", false},
		{"a tier kept off the farm goes when the call's --host names the farm", nil, "", noFarm, 1, beamsetting.GateHostFarm, beamsetting.GateHostFarm, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			exe := &execution{pool: &gateslot.Pool{}, placeOn: tt.host, request: testRequest{args: tt.args, checkoutRoot: tt.checkout, host: tt.hostFlag}}
			run := tierRun{tier: tt.tier, invocations: make([]invocation, tt.invocations)}

			if got := farmRoute(cfg, run, exe); got != tt.want {
				t.Errorf("farmRoute(args %q, counter %q, %d invocations, no farm %v, host %q, --host %q) = %v; want %v",
					tt.args, tt.tier.Counter, tt.invocations, tt.tier.NoFarm, tt.host, tt.hostFlag, got, tt.want)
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
			first := farmwire.LeaseAnswer{Machine: "farm", Trees: tt.trees, MissingDependencies: []farmwire.Dependency{{Name: "m"}}}

			got := followUpLease{farmLease: answeringLease{answer: first}, sentBase: tt.sentBase}.Answer()

			if !slices.Equal(got.Trees, tt.want) || got.MissingDependencies != nil || got.Machine != "farm" {
				t.Errorf("Answer() = trees %q, missing dependencies %v, machine %q; want trees %q, no missing dependencies, machine farm",
					got.Trees, got.MissingDependencies, got.Machine, tt.want)
			}
		})
	}
}

func TestFarmRerunCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failed := func(exit int) gateslot.RunRecord { return gateslot.RunRecord{ExitCode: exit} }
	tests := []struct {
		name         string
		result       tierResult
		wantCause    string
		wantSignal   string
		wantPressure bool
	}{
		{"a slice-pressure stop is rerun", tierResult{slicePressure: true}, "memory limit other load filled", "", true},
		{"an attempt with no verdict is rerun", tierResult{noVerdict: "no result"}, "had no verdict on the farm", "", false},
		{"a failing run holding a shortage marker is rerun", tierResult{record: failed(1), log: []byte("fork: Resource temporarily unavailable\n")}, "resource shortage", "", false},
		{"a timed-out run holding a shortage marker stands", tierResult{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, log: []byte("cannot fork\n")}, "", "", false},
		{"a 134 exit with no failing test is rerun as a crash", tierResult{record: failed(134)}, "crashed its test runner", "SIGABRT", false},
		{"a 134 exit with a failing test stands", tierResult{record: gateslot.RunRecord{ExitCode: 134, Failed: 1}}, "", "", false},
		{"a passing run stands", tierResult{}, "", "", false},
		{"a failing run with no marker stands", tierResult{record: failed(1), log: []byte("FAIL\n")}, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cause, signal, pressured := farmRerunCause(tt.result)

			if (tt.wantCause == "") != (cause == "") || !strings.Contains(cause, tt.wantCause) || signal != tt.wantSignal || pressured != tt.wantPressure {
				t.Errorf("farmRerunCause() = %q, %q, %v; want a cause holding %q, signal %q, pressure %v", cause, signal, pressured, tt.wantCause, tt.wantSignal, tt.wantPressure)
			}
		})
	}
}
