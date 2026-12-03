// codetipsettle_test.go tests the flow that returns a run to its previous transition and its verdict.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCodeTipSettle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	supplied := map[fabriccore.RequiredSeam]bool{
		fabriccore.SeamRunRecordPaths: true, fabriccore.SeamRunLocks: true, fabriccore.SeamStatusCodec: true,
	}
	facts := fabriccore.CodeTipSettleFacts{
		Slug: "run", HasUpstream: true,
		Transitions: []fabriccore.CodeTipTransition{{SHA: "newest", WarpSHA: "tip2"}, {SHA: "previous", WarpSHA: "tip1"}},
		StatusRead:  true, StatusFound: true, StatusRel: "_lym/status.json", Status: []byte("status"),
	}
	with := func(change func(*fabriccore.CodeTipSettleFacts), outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		changed := facts
		if change != nil {
			change(&changed)
		}
		return fabriccore.Snapshot{
			Phases: []fabriccore.Phase{fabriccore.PhasePreLock, fabriccore.PhaseOrigin},
			Seams:  supplied, CodeTipSettle: changed, Outcomes: outcomes,
		}
	}
	noUpstream := func(f *fabriccore.CodeTipSettleFacts) { f.HasUpstream, f.Transitions, f.StatusRead = false, nil, false }
	oneTransition := func(f *fabriccore.CodeTipSettleFacts) { f.Transitions, f.StatusRead = f.Transitions[:1], false }
	noCodeTip := func(f *fabriccore.CodeTipSettleFacts) {
		f.Transitions, f.StatusRead = []fabriccore.CodeTipTransition{{SHA: "newest", WarpSHA: "tip2"}, {SHA: "previous"}}, false
	}
	unread := func(f *fabriccore.CodeTipSettleFacts) { f.StatusRead, f.StatusFound = false, false }
	noStatus := func(f *fabriccore.CodeTipSettleFacts) { f.StatusFound = false }

	rewind := fabriccore.Action{Kind: fabriccore.ActionSeamCall, Seam: fabriccore.SeamStatusRewind, Slug: "run", SHA: "previous", Content: []byte("status")}
	commit := fabriccore.Action{
		Kind: fabriccore.ActionCommit, Store: fabriccore.StoreRecords, Paths: []string{"_lym/status.json"},
		Message: "run: return to the previous transition\n\nWarp-SHA: tip1\nRun-Transition: run",
	}
	committed := ranActions(false, rewind, commit)
	committed[1].Produced.Committed = true
	unsupplied := fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhasePreLock}}
	seamsRead := fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhasePreLock}, Seams: supplied}

	checkFlow(t, fabriccore.CodeTipSettleRule, []flowRow{
		{"TheSeamsAreReadFirst", fabriccore.Snapshot{}, read(fabriccore.PhasePreLock, fabriccore.FieldSeams)},
		{"AnUnsuppliedSeamIsRefused", unsupplied, fabriccore.Answer{Refusal: fabriccore.RefuseUnsupplied(
			unsupplied, fabriccore.SeamRunRecordPaths, fabriccore.SeamRunLocks, fabriccore.SeamStatusCodec)}},
		{"TheTransitionsAreAskedNext", seamsRead, read(fabriccore.PhaseOrigin, fabriccore.FieldCodeTipTransitions)},
		{"NoUpstreamEndsTheFlow", with(noUpstream, nil), fabriccore.Answer{}},
		{"OneTransitionEndsTheFlow", with(oneTransition, nil), fabriccore.Answer{}},
		{"APreviousTransitionWithNoCodeTipEndsTheFlow", with(noCodeTip, nil), fabriccore.Answer{}},
		{"TheStatusIsAskedNext", with(unread, nil), read(fabriccore.PhaseOrigin, fabriccore.FieldCodeTipStatus)},
		{"NoStatusEndsTheFlow", with(noStatus, nil), fabriccore.Answer{}},
		{"TheRewindThenTheCommit", with(nil, nil), fabriccore.Answer{Actions: []fabriccore.Action{rewind, commit}}},
		{"AFailedRewindEndsTheFlow", with(nil, ranActions(true, rewind)), fabriccore.Answer{}},
		{"ADoneCommitEndsTheFlow", with(nil, ranActions(false, rewind, commit)), fabriccore.Answer{}},
	})

	verdicts := []struct {
		name         string
		snapshot     fabriccore.Snapshot
		wantReturned bool
		wantStop     string
	}{
		{"NoUpstream", with(noUpstream, nil), false, ""},
		{"OneTransition", with(oneTransition, nil), false, ""},
		{"NoCodeTip", with(noCodeTip, nil), false, `the previous transition previous of "run" names no code tip`},
		{"NoStatus", with(noStatus, nil), false, `the previous transition previous of "run" holds no status record`},
		{"FailedRewind", with(nil, ranActions(true, rewind)), false, ""},
		{"FailedCommit", with(nil, ranActions(true, rewind, commit)), false, ""},
		{"NothingCommitted", with(nil, ranActions(false, rewind, commit)), false,
			`the status of "run" already equals the previous transition's, so the return committed nothing`},
		{"DoneCommit", with(nil, committed), true, ""},
	}
	for _, tt := range verdicts {
		t.Run("Verdict_"+tt.name, func(t *testing.T) {
			t.Parallel()
			returned, stop := fabriccore.CodeTipSettleVerdict(tt.snapshot)
			if returned != tt.wantReturned || stop != tt.wantStop {
				t.Errorf("CodeTipSettleVerdict() = %v, %q; want %v, %q", returned, stop, tt.wantReturned, tt.wantStop)
			}
		})
	}
}
