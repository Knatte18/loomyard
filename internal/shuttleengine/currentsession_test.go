// currentsession_test.go covers the rewrite of a strand's resume line over a run record and its events.

package shuttleengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCurrentSessionRevival_ResumesTheSessionTheRunHasNow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		launched = "11111111-2222-3333-4444-555555555555"
		renamed  = "66666666-7777-8888-9999-000000000000"
	)
	tests := []struct {
		name string
		// events is the run's events file.
		events string
		// noRun leaves the strand without a run record.
		noRun bool
		want  string
	}{
		{name: "ANewIDReplacesTheStoredOne", events: "END@2026-11-23T08:10:00Z|" + renamed + "\n", want: "filtered claude --resume " + renamed},
		{name: "AnIDAFileEditNamesIsUsedBeforeItsFirstTurnEnds", events: "EDIT@2026-11-23T08:10:00Z|" + renamed + "\n", want: "filtered claude --resume " + renamed},
		{name: "AnIDOnlyASessionStartNamesIsNotUsed", events: "SESSION@2026-11-23T08:10:00Z|" + renamed + "\n", want: "filtered claude --resume " + launched},
		{name: "AnIDThatIsNoPlainIDIsNotUsed", events: "END@2026-11-23T08:10:00Z|x; rm y\n", want: "filtered claude --resume " + launched},
		{name: "AStrandWithNoRunKeepsItsSession", noRun: true, want: "filtered claude --resume " + launched},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			engine := &resumeSignalsEngine{&resumeFakeEngine{fakeEngine: &fakeEngine{}}}
			fx := newFixture(t, &fakeReed{}, engine)
			if !tt.noRun {
				seedPredecessor(t, fx, RunState{RunID: "run-1", SessionID: launched}, tt.events)
			}
			load := func() (Config, EngineSet, error) { return fx.Runner.cfg, singleEngineSet(engine), nil }
			rewrite := CurrentSessionRevival(load, fx.Anchor, func(line string) string { return "filtered " + line })

			if got := rewrite(reedengine.Strand{GUID: "strand-run-1", SessionID: launched}, "claude --resume "+launched); got != tt.want {
				t.Errorf("rewritten line = %q; want %q", got, tt.want)
			}
		})
	}
}
