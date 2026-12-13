// boltsquash_test.go tests the flow of the board's daily squash and its verdict on how an attempt ended.

package fabriccore_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBoltSquashRule(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		boardPath = "/hub/bolt"
		switchKey = "fabric.bolt_squash"
	)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c := squashChains{t}
	failure := errors.New("boom")
	withTree := func(commit fabriccore.ChainCommit, tree string) fabriccore.ChainCommit {
		commit.Tree = tree
		return commit
	}

	// chain folds its first two commits into a baseline and keeps the third.
	chain := []fabriccore.ChainCommit{
		withTree(c.plain("2026-11-01T10:00:00Z"), "t1"), withTree(c.plain("2026-11-02T10:00:00Z"), "t2"),
		withTree(c.plain("2026-12-08T10:00:00Z"), "t3"),
	}
	rebuilt := fabriccore.SquashedChain(chain, fabriccore.PlanBoltSquash(chain, now))
	// skewed folds its first two commits into a baseline that would take an earlier day than the second has.
	skewed := []fabriccore.ChainCommit{
		withTree(c.plain("2026-12-02T10:00:00Z"), "t1"), withTree(c.plain("2026-12-01T10:00:00Z"), "t2"),
		withTree(c.plain("2026-12-08T10:00:00Z"), "t3"),
	}
	skewedRebuilt := fabriccore.SquashedChain(skewed, fabriccore.PlanBoltSquash(skewed, now))
	wrongTip := slices.Clone(rebuilt)
	wrongTip[len(wrongTip)-1].Tree = "other"

	baselineCommit := fabriccore.ChainCommit{
		Tree: "t2", Committed: chain[1].Committed, Message: "Fold the board history (2 commits)\n\nLym-Bolt-Squash: baseline\n",
	}
	keptRest := chain[2]
	keptRest.SHA = ""

	owedPush := fabriccore.Action{Kind: fabriccore.ActionBoltSquashOwedPush, Path: boardPath}
	boardPull := fabriccore.Action{Kind: fabriccore.ActionBoardPull, Path: boardPath}
	importOfChain := fabriccore.Action{
		Kind: fabriccore.ActionBoltSquashImport, Path: boardPath, Chain: []fabriccore.ChainCommit{baselineCommit, keptRest},
	}
	leasedPush := fabriccore.Action{Kind: fabriccore.ActionBoltSquashPush, Path: boardPath, SHA: "new", Expect: "tip"}

	done := func(kind fabriccore.ActionKind) fabriccore.Outcome {
		return fabriccore.Outcome{Action: fabriccore.Action{Kind: kind, Path: boardPath}, Class: fabriccore.OutcomeDone}
	}
	failed := func(kind fabriccore.ActionKind, class fabriccore.OutcomeClass) fabriccore.Outcome {
		return fabriccore.Outcome{Action: fabriccore.Action{Kind: kind, Path: boardPath}, Class: class, Err: failure}
	}
	pulled := func(pull fabriccore.HubSidePull) fabriccore.Outcome {
		outcome := done(fabriccore.ActionBoardPull)
		outcome.Produced.Pulled = &pull
		return outcome
	}
	// ran returns the outcomes of an attempt that got as far as the last one given.
	ran := func(outcomes ...fabriccore.Outcome) []fabriccore.Outcome { return outcomes }
	pushed := ran(done(fabriccore.ActionBoltSquashOwedPush), pulled(fabriccore.HubSidePull{}), done(fabriccore.ActionBoltSquashImport),
		done(fabriccore.ActionBoltSquashPush))
	beforePush := pushed[:3]
	beforeImport := pushed[:2]
	snapshotOf := func(change func(*fabriccore.BoltSquashFacts), outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.BoltSquashFacts{
			BoardPath: boardPath, SwitchKey: switchKey, Now: now,
			TipsRead: true, LocalTip: "tip", UpstreamTip: "tip",
			ChainRead: true, Chain: chain,
			NewTipRead: true, NewTip: "new",
			RebuiltRead: true, Rebuilt: rebuilt,
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{BoltSquash: facts, Outcomes: outcomes}
	}

	tests := []struct {
		name        string
		snapshot    fabriccore.Snapshot
		wantActions []fabriccore.Action
		wantOutcome string
		wantErr     string
	}{
		{"AHeldSkipSwitchFailsNamingTheSwitch",
			snapshotOf(func(f *fabriccore.BoltSquashFacts) { f.SkipGit = true }, nil),
			nil, fabriccore.BoltSquashFailed,
			"skip-git is set, so the board squash read nothing and pushed nothing; unset it to let the squash run"},
		{"TheOwedPushIsListedFirst", snapshotOf(nil, nil), []fabriccore.Action{owedPush}, "", ""},
		{"AFailedOwedPushFails",
			snapshotOf(nil, ran(failed(fabriccore.ActionBoltSquashOwedPush, fabriccore.OutcomeFailed))),
			nil, fabriccore.BoltSquashFailed, "boom"},
		{"ASkippedPullFails",
			snapshotOf(nil, ran(done(fabriccore.ActionBoltSquashOwedPush), pulled(fabriccore.HubSidePull{
				Skip: fabriclayout.BoltSkipDirty, SkipDetail: "commit it",
			}))),
			nil, fabriccore.BoltSquashFailed, "commit it"},
		{"DifferentTipsFail",
			snapshotOf(func(f *fabriccore.BoltSquashFacts) { f.UpstreamTip = "up" }, beforeImport),
			nil, fabriccore.BoltSquashFailed,
			"the board branch holds tip but its upstream holds up, so nothing was squashed; a later attempt pushes and pulls again"},
		{"NothingToFoldEndsTheAttempt",
			snapshotOf(func(f *fabriccore.BoltSquashFacts) { f.Chain = chain[2:] }, beforeImport),
			nil, fabriccore.BoltSquashNothingToFold, ""},
		{"TheImportOfTheFoldedChainIsListedAfterThePull",
			snapshotOf(nil, beforeImport), []fabriccore.Action{importOfChain}, "", ""},
		{"AFailedImportFails",
			snapshotOf(nil, append(slices.Clone(beforeImport), failed(fabriccore.ActionBoltSquashImport, fabriccore.OutcomeFailed))),
			nil, fabriccore.BoltSquashFailed, "boom"},
		{"ARebuildTheCheckRefusesFailsWithTheSwitchOffWayForward",
			snapshotOf(func(f *fabriccore.BoltSquashFacts) { f.Rebuilt = wrongTip }, beforePush),
			nil, fabriccore.BoltSquashFailed,
			`the rebuilt board history does not match the one read (the rebuilt tip holds tree "other"; want "t3"); ` +
				"nothing was pushed; turn fabric.bolt_squash off to stop the attempts, and report this as a bug"},
		{"ABaselineSkewFailsWithItsOwnWayForward",
			snapshotOf(func(f *fabriccore.BoltSquashFacts) { f.Chain, f.Rebuilt = skewed, skewedRebuilt }, beforePush),
			nil, fabriccore.BoltSquashFailed,
			"the baseline's day 2026-12-01 is before its last commit's day 2026-12-02: " +
				"a baseline would take an earlier day than its last commit; " +
				"nothing was pushed, and the squash holds until a commit newer than the skewed one ages past the cutoff"},
		{"TheLeasedPushIsListedAfterTheCheck",
			snapshotOf(nil, beforePush), []fabriccore.Action{leasedPush}, "", ""},
		{"ALeaseRejectedPushIsLeaseRefused",
			snapshotOf(nil, append(slices.Clone(beforePush), failed(fabriccore.ActionBoltSquashPush, fabriccore.OutcomeLeaseRejected))),
			nil, fabriccore.BoltSquashLeaseRefused,
			"origin rejected the lease of the squash's push (boom); the board branch moved on origin, so a later attempt pulls and squashes again"},
		{"APushOfAnyOtherFailedClassIsRefused",
			snapshotOf(nil, append(slices.Clone(beforePush), failed(fabriccore.ActionBoltSquashPush, fabriccore.OutcomeRejected))),
			nil, fabriccore.BoltSquashRefused,
			"origin refused the squash's push (boom); let origin accept a leased force-push of the board ref, or turn fabric.bolt_squash off"},
		{"AClosingPullIsListedOnlyAfterTheLandedPush",
			snapshotOf(nil, pushed), []fabriccore.Action{boardPull}, "", ""},
		{"ALandedPushIsSquashedWhateverTheClosingPullAnswers",
			snapshotOf(nil, append(slices.Clone(pushed), pulled(fabriccore.HubSidePull{Err: failure}))),
			nil, fabriccore.BoltSquashSquashed,
			"the squash is pushed, but the board checkout has not realigned onto it (boom); a later board pull tries again"},
		{"ALandedPushWithACleanClosingPullIsSquashed",
			snapshotOf(nil, append(slices.Clone(pushed), pulled(fabriccore.HubSidePull{}))),
			nil, fabriccore.BoltSquashSquashed, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.BoltSquashRule(tt.snapshot); !reflect.DeepEqual(got, fabriccore.Answer{Actions: tt.wantActions}) {
				t.Errorf("BoltSquashRule() = %+v; want actions %+v", got, tt.wantActions)
			}
			end := fabriccore.BoltSquashVerdict(tt.snapshot)
			gotErr := ""
			if end.Err != nil {
				gotErr = end.Err.Error()
			}
			if end.Outcome != tt.wantOutcome || gotErr != tt.wantErr {
				t.Errorf("BoltSquashVerdict() = (%q, %q); want (%q, %q)", end.Outcome, gotErr, tt.wantOutcome, tt.wantErr)
			}
		})
	}
}
