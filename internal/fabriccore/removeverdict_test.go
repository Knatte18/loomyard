package fabriccore_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRemoveVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const goneWayForward = "`lym fabric remove` of the pair removes the pair and clears this record"
	branch := func(repo, slug string, state fabriclayout.BranchState, wayForward string) fabriclayout.BranchOutcome {
		return fabriclayout.BranchOutcome{Branch: repo + "/" + string(state), Repo: repo, Slug: slug, State: state, WayForward: wayForward}
	}
	stopped := fabriclayout.EntryOutcome{Slug: "s", State: fabriclayout.EntryStopped, WayForward: goneWayForward}
	goneCode := branch("code", "s", fabriclayout.BranchGone, goneWayForward)
	divergedRecords := branch("records", "s", fabriclayout.BranchDiverged, "WF-RECORDS")
	divergedBolt := branch("bolt", "", fabriclayout.BranchDiverged, "WF-BOLT")
	busyBolt := branch("bolt", "", fabriclayout.BranchBusy, "WF-BUSY-BOLT")
	busyOwnRecords := branch("records", "s", fabriclayout.BranchBusy, "WF-BUSY-RECORDS")

	// verdict asks RemoveVerdict over the report of one entry and its branches.
	verdict := func(entry fabriclayout.EntryOutcome, branches ...fabriclayout.BranchOutcome) fabriccore.RemoveVerdictFacts {
		return fabriccore.RemoveVerdictFacts{Slug: "s", Report: fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{entry}, Branches: branches}}
	}
	unreachable := func(ownedElsewhere, done bool) fabriccore.RemoveVerdictFacts {
		return fabriccore.RemoveVerdictFacts{Slug: "s", Report: fabriclayout.OriginReport{Unreachable: true}, OwnedElsewhere: ownedElsewhere, Done: done}
	}
	const (
		askVerdict = "RemoveVerdict"
		askRequest = "RemoveRequest"
		askOrigin  = "RemoveOrigin"
	)
	readErr := errors.New("exploded")

	tests := []struct {
		name string
		// asks names the function the row asks.
		asks  string
		facts fabriccore.RemoveVerdictFacts
		want  fabriclayout.EntryState
		// refusal are texts the refusal carries, and omits texts it must not.
		refusal, omits []string

		request fabriccore.RemoveRequestFacts
		choice  fabriccore.RemoveRequestChoice

		origin          fabriccore.RemoveOriginFacts
		wantUnreachable bool
	}{
		{name: "StoppedRefusesNamingTheWayForwardAndTheRerun", asks: askVerdict, facts: verdict(stopped, branch("code", "s", fabriclayout.BranchDiverged, "WF-CODE")), refusal: []string{"WF-CODE", "lym fabric remove s again"}},
		{name: "StoppedOnlyByAGoneCodeBranchIsTheOrdinaryRemoval", asks: askVerdict, facts: verdict(stopped, goneCode)},
		{name: "GoneCodeBranchBesideABusyBoltIsTheOrdinaryRemoval", asks: askVerdict, facts: verdict(stopped, goneCode, busyBolt)},
		{name: "GoneThenDivergedRecordsRefusesNamingTheDivergedBranch", asks: askVerdict, facts: verdict(stopped, goneCode, divergedRecords), refusal: []string{"WF-RECORDS", "lym fabric remove s again"}, omits: []string{"removes the pair and clears this record"}},
		{name: "GoneThenDivergedBoltRefusesNamingTheBoltBranch", asks: askVerdict, facts: verdict(stopped, goneCode, divergedBolt), refusal: []string{"WF-BOLT", "lym fabric remove s again"}, omits: []string{"removes the pair and clears this record"}},
		{name: "GoneThenOwnBusyRecordsThenDivergedBoltRefusesNamingTheBoltBranch", asks: askVerdict, facts: verdict(stopped, goneCode, busyOwnRecords, divergedBolt), refusal: []string{"WF-BOLT", "lym fabric remove s again"}, omits: []string{"WF-BUSY-RECORDS"}},
		{name: "EndedPassesThrough", asks: askVerdict, facts: verdict(fabriclayout.EntryOutcome{Slug: "s", State: fabriclayout.EntryEnded}), want: fabriclayout.EntryEnded},
		{name: "OwnedElsewherePassesThrough", asks: askVerdict, facts: verdict(fabriclayout.EntryOutcome{Slug: "s", State: fabriclayout.EntryOwnedElsewhere}), want: fabriclayout.EntryOwnedElsewhere},
		{name: "ActiveIsTheOrdinaryRemoval", asks: askVerdict, facts: verdict(fabriclayout.EntryOutcome{Slug: "s", State: fabriclayout.EntryActive})},
		{name: "NoEntryIsTheOrdinaryRemoval", asks: askVerdict, facts: fabriccore.RemoveVerdictFacts{Slug: "s"}},
		{name: "ParentPairsEntryIsNotTheSlugs", asks: askVerdict, facts: verdict(fabriclayout.EntryOutcome{Slug: "parent", State: fabriclayout.EntryStopped}, divergedRecords)},
		{name: "UnreachableWithAForeignLocalOwnerIsOwnedElsewhere", asks: askVerdict, facts: unreachable(true, true), want: fabriclayout.EntryOwnedElsewhere},
		{name: "UnreachableWithALocalDoneEntryIsEnded", asks: askVerdict, facts: unreachable(false, true), want: fabriclayout.EntryEnded},
		{name: "UnreachableWithNeitherReadingIsTheOrdinaryRemoval", asks: askVerdict, facts: unreachable(false, false)},
		{name: "AGoneWorktreeAsksNoReconcile", asks: askRequest, request: fabriccore.RemoveRequestFacts{Gone: true}, choice: fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestLocalReading}},
		{name: "APresentWorktreeAsksTheReconcile", asks: askRequest, choice: fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestReconcile}},
		{name: "AnUnreachableReportAsksTheLocalReading", asks: askRequest, request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestReconcile, Unreachable: true}, choice: fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestLocalReading}},
		{name: "AReconcileErrorIsRefusedWithItsRerun", asks: askRequest, request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestReconcile, ReadErr: readErr}, refusal: []string{"lym fabric remove s again"}},
		{name: "ALocalReadingErrorIsRefusedWithItsRerun", asks: askRequest, request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestLocalReading, ReadErr: readErr}, refusal: []string{"read the local board", "lym fabric remove s again"}},
		{
			name:    "AnEndedVerdictAsksALocalRemovalAndDropsRemote",
			asks:    askRequest,
			request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestVerdict, Verdict: fabriclayout.EntryEnded, Remote: true, QuietWait: time.Minute},
			choice: fabriccore.RemoveRequestChoice{
				Step: fabriccore.RemoveRequestTeardown, Local: true, Verdict: fabriclayout.EntryEnded, RefuseWhenBusy: true,
				RemoteSkippedReason: "the origin reconcile read the entry ended, so the removal was local and --remote was dropped",
			},
		},
		{
			name:    "AnyOtherVerdictAsksTheOrdinaryRemoval",
			asks:    askRequest,
			request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestVerdict, Remote: true, QuietWait: time.Minute},
			choice:  fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestTeardown, Remote: true, QuietWait: time.Minute, RefuseWhenBusy: true, QuietAtQuestion: true},
		},
		{
			name:    "APairNotFoundWithRemoteSettles",
			asks:    askRequest,
			request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestTeardown, Remote: true, PairNotFound: true},
			choice:  fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestSettle, Rerun: "lym fabric remove s --remote"},
		},
		{name: "APairNotFoundWithoutRemoteReturns", asks: askRequest, request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestTeardown, PairNotFound: true}, choice: fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestReturn}},
		{name: "AFailedSettlingNamesTheRerun", asks: askRequest, request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestSettle, ReadErr: readErr}, refusal: []string{"lym fabric remove s --remote again"}},
		{name: "ASettledRecordIsTheResult", asks: askRequest, request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestSettle, Settled: true}, choice: fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestSettled}},
		{name: "NothingSettledReturnsTheRemovalsAnswer", asks: askRequest, request: fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestSettle}, choice: fabriccore.RemoveRequestChoice{Step: fabriccore.RemoveRequestReturn}},
		{name: "AReadableOriginGoesOnToTheReconcile", asks: askOrigin},
		{name: "ARemoteNotConfiguredIsUnreachable", asks: askOrigin, origin: fabriccore.RemoveOriginFacts{ReadErr: readErr, NotConfigured: true}, wantUnreachable: true},
		{name: "AnyOtherRemoteErrorIsRefused", asks: askOrigin, origin: fabriccore.RemoveOriginFacts{ReadErr: readErr}, refusal: []string{"read the origin remote"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var refusal string
			switch tt.asks {
			case askVerdict:
				var got string
				got, refusal = fabriccore.RemoveVerdict(tt.facts)
				if got != string(tt.want) {
					t.Errorf("RemoveVerdict() = %q; want %q", got, tt.want)
				}
			case askRequest:
				tt.request.Slug = "s"
				got := fabriccore.RemoveRequest(tt.request)
				if got.Refusal != nil {
					refusal = got.Refusal.Error()
					if !errors.Is(got.Refusal, readErr) {
						t.Errorf("RemoveRequest() refusal %v does not wrap the read's error", got.Refusal)
					}
				} else if got != tt.choice {
					t.Errorf("RemoveRequest() = %+v; want %+v", got, tt.choice)
				}
			case askOrigin:
				unreachable, err := fabriccore.RemoveOrigin(tt.origin)
				if unreachable != tt.wantUnreachable {
					t.Errorf("RemoveOrigin() unreachable = %t; want %t", unreachable, tt.wantUnreachable)
				}
				if err != nil {
					refusal = err.Error()
					if !errors.Is(err, readErr) {
						t.Errorf("RemoveOrigin() refusal %v does not wrap the read's error", err)
					}
				}
			}
			if len(tt.refusal) == 0 && refusal != "" {
				t.Errorf("refusal = %q; want none", refusal)
			}
			for _, text := range tt.refusal {
				if !strings.Contains(refusal, text) {
					t.Errorf("refusal %q lacks %q", refusal, text)
				}
			}
			for _, text := range tt.omits {
				if strings.Contains(refusal, text) {
					t.Errorf("refusal %q carries %q", refusal, text)
				}
			}
		})
	}
}
