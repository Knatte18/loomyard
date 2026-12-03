// commit_test.go tests the flow of a commit, the weft message it composes and the verdict it ends in.

package fabriccore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCommitFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("failed")
	// snapshot is that of a commit of both sides that has read its paths and secrets, as change leaves its facts.
	snapshot := func(change func(*fabriccore.CommitFacts)) fabriccore.Snapshot {
		facts := fabriccore.CommitFacts{
			Message: "msg", WarpFiles: []string{"code"}, WeftFiles: []string{"rec"}, SecretKey: "secret_paths",
			Read: map[fabriccore.Field]bool{fabriccore.FieldCommitPaths: true, fabriccore.FieldCommitSecrets: true},
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhasePreLock}, Commit: facts}
	}
	// locked is snapshot under the lock, with the warp HEAD read.
	locked := func(change func(*fabriccore.CommitFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		s := snapshot(func(f *fabriccore.CommitFacts) {
			f.Read[fabriccore.FieldCommitWarpHead] = true
			f.WarpHead = "head"
			if change != nil {
				change(f)
			}
		})
		s.Phases = append(s.Phases, fabriccore.PhaseUnderLock)
		s.Outcomes = outcomes
		return s
	}
	refusal := func(reason, wayForward string) fabriccore.Answer {
		return fabriccore.Answer{Refusal: &fabriccore.Refusal{Reason: reason, WayForward: wayForward}}
	}
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	done := fabriccore.Answer{}

	noWarp := func(f *fabriccore.CommitFacts) { f.WarpFiles = nil }
	noWeft := func(f *fabriccore.CommitFacts) { f.WeftFiles = nil }
	unborn := func(f *fabriccore.CommitFacts) { f.WarpHead, f.WarpUnborn = "", true }
	tagged := func(f *fabriccore.CommitFacts) {
		f.Tags = []string{"tag"}
		f.Trailers = []fabriclayout.Trailer{{Key: "Key", Value: "v"}}
	}
	badTag := func(f *fabriccore.CommitFacts) { f.Tags = []string{"bad tag"} }
	// landed marks the done outcomes of kinds as commits made, the code commit at "head" and the records one at "weft".
	landed := func(outcomes []fabriccore.Outcome, kinds ...fabriccore.ActionKind) []fabriccore.Outcome {
		shas := map[fabriccore.ActionKind]string{fabriccore.ActionCommit: "head", fabriccore.ActionWeftCommit: "weft"}
		for i, outcome := range outcomes {
			if outcome.Class == fabriccore.OutcomeDone && slices.Contains(kinds, outcome.Action.Kind) {
				outcomes[i].Produced = fabriccore.Produced{Commit: shas[outcome.Action.Kind], Committed: true}
			}
		}
		return outcomes
	}
	both := []fabriccore.ActionKind{fabriccore.ActionCommit, fabriccore.ActionWeftCommit}

	warpCommit := fabriccore.Action{Kind: fabriccore.ActionCommit, Store: fabriccore.StoreCode, Paths: []string{"code"}, Message: "msg"}
	weftCommit := func(message string, allowEmpty bool) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionWeftCommit, Paths: []string{"rec"}, Message: message, AllowEmpty: allowEmpty}
	}
	plainWeft := weftCommit("msg\n\nWarp-SHA: head", false)
	record := fabriccore.Action{Kind: fabriccore.ActionCorrespondenceWrite, SHA: "head", RecordsSHA: "weft"}

	bothSides := list(warpCommit)
	bothSides.Reread = []fabriccore.Field{fabriccore.FieldCommitWarpHead}

	checkFlow(t, fabriccore.CommitRule, []flowRow{
		{"AsksThePaths", fabriccore.Snapshot{}, read(fabriccore.PhasePreLock, fabriccore.FieldCommitPaths)},
		{"PathsReadFailed", snapshot(func(f *fabriccore.CommitFacts) { f.PathsErr = failure }), done},
		{"NeverCommittedPath", snapshot(func(f *fabriccore.CommitFacts) { f.NeverCommitted = []string{".lym/a", ".lym/b"} }),
			refusal(`fabricengine: refusing to commit ".lym/a": paths under .lym are never committed`, "")},
		{"AsksTheSecrets", snapshot(func(f *fabriccore.CommitFacts) { delete(f.Read, fabriccore.FieldCommitSecrets) }),
			read(fabriccore.PhasePreLock, fabriccore.FieldCommitSecrets)},
		{"SecretsReadFailed", snapshot(func(f *fabriccore.CommitFacts) { f.SecretsErr = failure }), done},
		// The refusal asks for no phase, so a refused commit takes no lock and reads nothing more.
		{"SecretFiles", snapshot(func(f *fabriccore.CommitFacts) {
			f.SecretHits = []fabriccore.SecretHit{{Path: "id_rsa", Pattern: "id_rsa"}, {Path: "a/x.key", Pattern: "*.key"}}
		}), refusal("fabricengine: refusing to commit id_rsa (pattern id_rsa), a/x.key (pattern *.key): "+
			"each matches a secret-file pattern lym ships or fabric.yaml's secret_paths adds",
			"way forward: delete each named file or move it out of the repository, then commit again")},
		{"NothingToCommit", snapshot(func(f *fabriccore.CommitFacts) { noWarp(f); noWeft(f) }), done},
		{"SkippedWeftSideAlone", snapshot(func(f *fabriccore.CommitFacts) { noWarp(f); f.SkipGit = true }), done},
		{"TagsAloneMakeAWeftSide", snapshot(func(f *fabriccore.CommitFacts) { noWarp(f); noWeft(f); f.Tags = []string{"tag"} }),
			read(fabriccore.PhaseUnderLock, fabriccore.FieldCommitWarpHead)},
		{"BothSidesLock", snapshot(nil), fabriccore.Answer{Phase: fabriccore.PhaseUnderLock}},

		{"WarpOnlyReadsNoHead", locked(noWeft), list(warpCommit)},
		{"WarpOnlyDone", locked(noWeft, ranActions(false, warpCommit)...), done},
		{"BothSidesCommitWarpAlone", locked(nil), bothSides},
		{"WeftNamesTheRereadHead", locked(nil, landed(ranActions(false, warpCommit), both...)...), list(plainWeft)},
		{"WarpCommitFailed", locked(nil, ranActions(true, warpCommit)...), done},
		{"WarpHeadReadFailed", locked(func(f *fabriccore.CommitFacts) { f.WarpHeadErr = failure }, ranActions(false, warpCommit)...), done},
		{"BornWarpMessage", locked(func(f *fabriccore.CommitFacts) { noWarp(f); tagged(f) }),
			list(weftCommit("msg\n\nWarp-SHA: head\nSnapshot: tag\nKey: v", true))},
		{"UnbornWarpMessage", locked(func(f *fabriccore.CommitFacts) { noWarp(f); tagged(f); unborn(f) }),
			list(weftCommit("msg\n\nKey: v", false))},
		{"InvalidTag", locked(badTag, ranActions(false, warpCommit)...), done},
		{"WeftCommitRecorded", locked(nil, landed(ranActions(false, warpCommit, plainWeft), both...)...), list(record)},
		{"UnbornWarpRecordsNothing", locked(func(f *fabriccore.CommitFacts) { noWarp(f); unborn(f) },
			landed(ranActions(false, weftCommit("msg", false)), both...)...), done},
		{"WeftNoOpRecordsNothing", locked(nil, landed(ranActions(false, warpCommit, plainWeft), fabriccore.ActionCommit)...), done},
	})

	bothResult := fabriclayout.CommitResult{WarpSHA: "head", WarpCommitted: true, WeftSHA: "weft", WeftCommitted: true}
	warpResult := fabriclayout.CommitResult{WarpSHA: "head", WarpCommitted: true}
	checkVerdicts(t, "Verdict", fabriccore.CommitVerdict, []flowVerdictRow[fabriccore.CommitOutcome]{
		{"BothLanded", locked(nil, landed(ranActions(false, warpCommit, plainWeft, record), both...)...),
			fabriccore.CommitOutcome{Result: bothResult, Landed: true}},
		{"CorrespondenceFailed", locked(nil, landed(ranActions(true, warpCommit, plainWeft, record), both...)...),
			fabriccore.CommitOutcome{Result: bothResult, Landed: true, WeftFailed: true, WeftLanded: true}},
		{"WeftCommitFailed", locked(nil, landed(ranActions(true, warpCommit, plainWeft), both...)...),
			fabriccore.CommitOutcome{Result: warpResult, Landed: true, WeftFailed: true}},
		{"WarpHeadReadFailed", locked(func(f *fabriccore.CommitFacts) { f.WarpHeadErr = failure }, landed(ranActions(false, warpCommit), both...)...),
			fabriccore.CommitOutcome{Result: warpResult, Landed: true, WeftFailed: true}},
		{"InvalidTag", locked(badTag, landed(ranActions(false, warpCommit), both...)...), fabriccore.CommitOutcome{
			Result: warpResult, Landed: true, WeftFailed: true, InvalidTag: &fabriccore.ErrInvalidSnapshotTag{Tag: "bad tag"},
		}},
		{"WarpCommitFailed", locked(func(f *fabriccore.CommitFacts) { f.WarpHeadErr = failure }, ranActions(true, warpCommit)...),
			fabriccore.CommitOutcome{WarpFailed: true}},
		{"NothingLanded", snapshot(func(f *fabriccore.CommitFacts) { noWarp(f); noWeft(f) }), fabriccore.CommitOutcome{}},
	})
}
