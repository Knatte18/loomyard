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
	noStatus := func(f *fabriccore.CodeTipSettleFacts) { f.StatusFound = false }

	rewind := fabriccore.Action{Kind: fabriccore.ActionSeamCall, Seam: fabriccore.SeamStatusRewind, Slug: "run", SHA: "previous", Content: []byte("status")}
	commit := fabriccore.Action{
		Kind: fabriccore.ActionCommit, Store: fabriccore.StoreRecords, Paths: []string{"_lym/status.json"},
		Message: "run: return to the previous transition\n\nWarp-SHA: tip1\nRun-Transition: run",
	}
	committed := ranActions(false, rewind, commit)
	committed[1].Produced.Committed = true
	unsupplied := fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhasePreLock}}

	type verdict struct {
		returned bool
		stop     string
	}
	verdictOf := func(snapshot fabriccore.Snapshot) verdict {
		returned, stop := fabriccore.CodeTipSettleVerdict(snapshot)
		return verdict{returned, stop}
	}
	done := fabriccore.Answer{}
	checkFlowEnds(t, fabriccore.CodeTipSettleRule, verdictOf, []flowEndRow[verdict]{
		{"AnUnsuppliedSeamIsRefused", unsupplied, fabriccore.Answer{Refusal: fabriccore.RefuseUnsupplied(
			unsupplied, fabriccore.SeamRunRecordPaths, fabriccore.SeamRunLocks, fabriccore.SeamStatusCodec)}, verdict{}},
		{"NoUpstream", with(noUpstream, nil), done, verdict{}},
		{"OneTransition", with(oneTransition, nil), done, verdict{}},
		{"NoCodeTip", with(noCodeTip, nil), done, verdict{stop: `the previous transition previous of "run" names no code tip`}},
		{"NoStatus", with(noStatus, nil), done, verdict{stop: `the previous transition previous of "run" holds no status record`}},
		{"TheRewindThenTheCommit", with(nil, nil), fabriccore.Answer{Actions: []fabriccore.Action{rewind, commit}}, verdict{}},
		{"FailedCommit", with(nil, ranActions(true, rewind, commit)), done, verdict{}},
		{"NothingCommitted", with(nil, ranActions(false, rewind, commit)), done,
			verdict{stop: `the status of "run" already equals the previous transition's, so the return committed nothing`}},
		{"DoneCommit", with(nil, committed), done, verdict{returned: true}},
	})
}
