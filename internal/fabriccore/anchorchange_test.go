// anchorchange_test.go tests the rules of an anchor change: its kind, landed verdict, refusals, steps and undo.

package fabriccore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnchorChangeFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	move := fabriccore.AnchorChangeFacts{
		Slug: "run", WeftPath: "/weft", MarkerName: ".marker", LymDirName: ".dot",
		Target: "sub", From: ".", To: "sub", Marker: ".", MarkerFound: true,
	}
	with := func(base fabriccore.AnchorChangeFacts, change func(*fabriccore.AnchorChangeFacts)) fabriccore.AnchorChangeFacts {
		change(&base)
		return base
	}
	integration := with(move, func(f *fabriccore.AnchorChangeFacts) {
		f.UpstreamAdds, f.HeadAnchor, f.UpstreamAnchor, f.Upstream = true, ".", "sub", "tip"
	})
	standing := func(kind, marker, upstream string, inHead bool) fabriccore.AnchorChangeFacts {
		return with(move, func(f *fabriccore.AnchorChangeFacts) {
			f.RecordStanding, f.Record = true, fabriclayout.MoveRecord{A: ".", B: "sub", Kind: kind, U: upstream}
			f.Marker, f.Upstream, f.UpstreamInHead = marker, upstream, inHead
		})
	}
	landedMove := standing(fabriclayout.MoveKindMove, "sub", "", false)

	t.Run("Kind", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts fabriccore.AnchorChangeFacts
			want  string
		}{
			{"UpstreamWithAnotherAnchorIntegrates", integration, fabriclayout.MoveKindIntegrate},
			{"UpstreamWithTheSameAnchorMoves", with(integration, func(f *fabriccore.AnchorChangeFacts) { f.UpstreamAnchor = "." }), fabriclayout.MoveKindMove},
			{"AnchorsThatDifferMove", move, fabriclayout.MoveKindMove},
			{"EqualAnchorsAreNone", with(move, func(f *fabriccore.AnchorChangeFacts) { f.To = "./" }), ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.AnchorChangeKind(tt.facts); got != tt.want {
					t.Errorf("AnchorChangeKind() = %q; want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("Landed", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts fabriccore.AnchorChangeFacts
			want  bool
		}{
			{"MoveWithTheNewMarker", landedMove, true},
			{"MoveWithTheOldMarker", standing(fabriclayout.MoveKindMove, ".", "", false), false},
			{"IntegrationHoldingTheTip", standing(fabriclayout.MoveKindIntegrate, "sub", "tip", true), true},
			{"IntegrationLackingTheTip", standing(fabriclayout.MoveKindIntegrate, "sub", "tip", false), false},
			{"IntegrationWithNoRecordedTip", standing(fabriclayout.MoveKindIntegrate, "sub", "", true), false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.AnchorChangeLanded(tt.facts); got != tt.want {
					t.Errorf("AnchorChangeLanded() = %v; want %v", got, tt.want)
				}
			})
		}
	})

	t.Run("Refusals", func(t *testing.T) {
		t.Parallel()
		both := with(move, func(f *fabriccore.AnchorChangeFacts) { f.OldLym, f.NewLym = true, true })
		tests := []struct {
			name   string
			refuse func(fabriccore.AnchorChangeFacts) string
			facts  fabriccore.AnchorChangeFacts
			want   string
		}{
			{"AnotherTargetThanTheRecords", fabriccore.AnchorChangeRefusal,
				with(landedMove, func(f *fabriccore.AnchorChangeFacts) { f.Target = "other" }),
				"a change of the anchor of run from . to sub was interrupted, so a change to other is refused; run `lym fabric anchor run --set sub` to finish it"},
			{"NoCommittedMarker", fabriccore.AnchorChangeRefusal,
				with(move, func(f *fabriccore.AnchorChangeFacts) { f.MarkerFound = false }),
				"the weft of run has no committed .marker, so its anchor is not recorded; run `lym fabric reconcile` to record it, then run the verb again"},
			{"NewAnchorAlreadyHoldsTheDirectory", fabriccore.AnchorChangeRefusal,
				with(move, func(f *fabriccore.AnchorChangeFacts) { f.NewLym = true }),
				"the weft of run already holds sub/.dot; move it out of the way, then run the verb again"},
			{"NothingToRefuse", fabriccore.AnchorChangeRefusal, move, ""},
			{"StandingRecordOfTheTarget", fabriccore.AnchorChangeRefusal, landedMove, ""},
			{"RecoveryOverBothDirectories", fabriccore.AnchorRecoveryRefusal, both,
				"the weft of run holds both /weft/.dot and /weft/sub/.dot; merge sub/.dot into .dot by hand and remove it, then run `lym fabric anchor run --set sub` again"},
			{"RecoveryOverOneDirectory", fabriccore.AnchorRecoveryRefusal,
				with(both, func(f *fabriccore.AnchorChangeFacts) { f.OldLym = false }), ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := tt.refuse(tt.facts); got != tt.want {
					t.Errorf("refusal = %q; want %q", got, tt.want)
				}
			})
		}
	})

	underLock := []fabriccore.Phase{fabriccore.PhaseUnderLock}
	at := func(facts fabriccore.AnchorChangeFacts, outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		return fabriccore.Snapshot{Phases: underLock, AnchorChange: facts, Outcomes: outcomes}
	}
	run := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }

	unwire := fabriccore.Action{Kind: fabriccore.ActionAnchorUnwire, Path: "."}
	content := fabriccore.Action{Kind: fabriccore.ActionWeftContentMove}
	record := fabriccore.Action{Kind: fabriccore.ActionMoveRecordWrite, SHA: "tip"}
	integrate := fabriccore.Action{Kind: fabriccore.ActionWeftIntegrate, SHA: "tip"}
	lymForward := fabriccore.Action{Kind: fabriccore.ActionLymDirMove, Paths: []string{".", "sub"}}
	restore := fabriccore.Action{Kind: fabriccore.ActionMovePathsRestore}
	lymBack := fabriccore.Action{Kind: fabriccore.ActionLymDirMove, Paths: []string{"sub", "."}}
	rewire := fabriccore.Action{Kind: fabriccore.ActionJunctionWire, Path: "."}
	removeRecord := fabriccore.Action{Kind: fabriccore.ActionMoveRecordRemove, Path: "/weft"}
	undo := func(cause string) fabriccore.Answer {
		first := restore
		first.Message = cause
		return run(first, rewire, removeRecord)
	}

	moved := with(move, func(f *fabriccore.AnchorChangeFacts) { f.NewLym = true })
	committed := with(moved, func(f *fabriccore.AnchorChangeFacts) { f.Committed = true })
	unknownTip := with(integration, func(f *fabriccore.AnchorChangeFacts) { f.Upstream = "" })
	unreadable := with(unknownTip, func(f *fabriccore.AnchorChangeFacts) {
		f.UpstreamFetchRead, f.FetchedUpstreamErr = true, errors.New("boom")
	})
	noUpstream := with(unknownTip, func(f *fabriccore.AnchorChangeFacts) { f.UpstreamFetchRead = true })
	fetched := with(noUpstream, func(f *fabriccore.AnchorChangeFacts) { f.FetchedUpstream = "tip" })
	integrated := with(integration, func(f *fabriccore.AnchorChangeFacts) { f.Committed, f.OldLym = true, true })
	unsettled := with(landedMove, func(f *fabriccore.AnchorChangeFacts) { f.OldLym = true })
	unseen := with(landedMove, func(f *fabriccore.AnchorChangeFacts) { f.LymErr = errors.New("boom") })

	checkFlow(t, fabriccore.AnchorApplyRule, []flowRow{
		{"AMoveAsksTheLockBeforeTheUnwire", fabriccore.Snapshot{AnchorChange: move}, fabriccore.Answer{Phase: fabriccore.PhaseUnderLock}},
		{"AMoveUnwiresThenMovesTheContent", at(move, nil), run(unwire, content)},
		{"ADoneMoveEndsTheFlow", at(committed, ranActions(false, unwire, content)), fabriccore.Answer{}},
		{"AnIntegrationWritesTheTipBeforeTheBranchMoves", at(integration, nil), run(unwire, record, integrate)},
		{"ADoneIntegrationMovesTheDirectory", at(integrated, ranActions(false, unwire, record, integrate)), run(lymForward)},
		{"AnUnknownTipUnwiresFirst", at(unknownTip, nil), run(unwire)},
		{"AnUnknownTipIsReadAfterTheUnwire", at(unknownTip, ranActions(false, unwire)),
			read(fabriccore.PhaseUnderLock, fabriccore.FieldAnchorUpstream)},
		{"AReadTipIntegrates", at(fetched, ranActions(false, unwire)), run(record, integrate)},
		{"AFailedTipReadUndoes", at(unreadable, ranActions(false, unwire)), undo("boom")},
		{"AMissingUpstreamUndoes", at(noUpstream, ranActions(false, unwire)),
			undo("the weft of run has no fetched upstream to integrate")},
		{"ALandedRerunOnlyMovesTheDirectoryWithNoLock", fabriccore.Snapshot{AnchorChange: unsettled}, run(lymForward)},
		{"ALandedRerunWithTheDirectoryInPlaceIsDone", fabriccore.Snapshot{AnchorChange: landedMove}, fabriccore.Answer{}},
		{"ALandedRerunListsTheMoveToReportAFailedLook", fabriccore.Snapshot{AnchorChange: unseen}, run(lymForward)},
		{"AFailureBeforeTheCommitUndoesInFull", at(moved, ranActions(true, unwire, content)), run(restore, lymBack, rewire, removeRecord)},
		{"AFailedUndoStepEndsTheFlow", at(moved, append(ranActions(true, unwire, content), ranActions(true, restore)...)), fabriccore.Answer{}},
		{"AFailureAfterTheCommitUndoesNothing", at(committed, ranActions(true, unwire, content)), fabriccore.Answer{}},
	})

	wire := []fabriccore.Action{{Kind: fabriccore.ActionJunctionWire, Path: "sub"}, {Kind: fabriccore.ActionWorkspaceRegenerate}}
	checkFlow(t, fabriccore.AnchorWireRule, []flowRow{
		{"TheWiringComesBeforeTheWorkspaceFiles", fabriccore.Snapshot{AnchorChange: move}, run(wire...)},
		{"AFailedWiringEndsTheFlow", fabriccore.Snapshot{AnchorChange: move, Outcomes: ranActions(true, wire[0])}, fabriccore.Answer{}},
	})

	t.Run("Rollback", func(t *testing.T) {
		t.Parallel()
		unmoved := []fabriccore.Action{restore, rewire, removeRecord}
		tests := []struct {
			name  string
			facts fabriccore.AnchorChangeFacts
			want  []fabriccore.Action
		}{
			{"AnUnmovedDirectoryIsLeftAlone", move, unmoved},
			{"AFailedLookUnderTheNewAnchorMovesTheDirectoryBack",
				with(move, func(f *fabriccore.AnchorChangeFacts) { f.LymErr, f.NewLymErr = errors.New("boom"), errors.New("boom") }),
				[]fabriccore.Action{restore, lymBack, rewire, removeRecord}},
			{"AFailedLookUnderTheOldAnchorAloneDoesNot",
				with(move, func(f *fabriccore.AnchorChangeFacts) { f.LymErr = errors.New("boom") }), unmoved},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got := fabriccore.AnchorRollback(at(tt.facts, nil))
				if !slices.EqualFunc(got, tt.want, func(a, b fabriccore.Action) bool {
					return a.Kind == b.Kind && a.Path == b.Path && slices.Equal(a.Paths, b.Paths)
				}) {
					t.Errorf("AnchorRollback() = %+v; want %+v", got, tt.want)
				}
			})
		}
	})
}
