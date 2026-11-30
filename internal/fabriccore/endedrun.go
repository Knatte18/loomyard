// endedrun.go holds the rules of the runs origin has ended:
// which runs the run ledger on origin ends, and whether this machine's own landing of one has reached its Finalize.

package fabriccore

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The two ways a run ends on origin.
const (
	// EndedDone is a run the ledger holds as ended, a pruned one included whose last held state was ended.
	EndedDone = "done"
	// EndedRemoved is a run pruned or deleted before it ended.
	EndedRemoved = "removed"
)

const (
	// FieldEndedTip is the ledger's runs at origin's Bolt tip.
	FieldEndedTip Field = "ended_tip"
	// FieldEndedHistory is the history of the ledger's file on the first read,
	// and the runs of its next commit on each later one.
	FieldEndedHistory Field = "ended_history"
)

// The rows of a run's status whose names mark how far its landing got.
const (
	finalizeRow         = "Finalize"
	raddleFileRow       = "Raddle-File"
	landRow             = "Land"
	worktreeTeardownRow = "Worktree-Teardown"
)

// runStateDone is the state a status records for a finished run.
const runStateDone = "done"

// EndedSetFacts is what is read for deciding which runs origin has ended.
type EndedSetFacts struct {
	// Slugs are the runs asked about.
	Slugs []string
	// Created maps a slug to the created stamp this machine holds for its run.
	Created map[string]string
	// Tip is origin's Bolt tip.
	Tip string
	// TipRuns are the ledger's runs at Tip, once TipRead is set.
	TipRuns []fabriclayout.LedgerRun
	TipRead bool
	// History are the commits that changed the ledger's file up to Tip, newest first, once HistoryRead is set.
	History     []string
	HistoryRead bool
	// HistoryRuns holds the ledger's runs of each commit of History read so far, in History's order.
	HistoryRuns [][]fabriclayout.LedgerRun
}

// CreatedStampMatches reports whether run carries the created stamp, an RFC 3339 time as the ledger stores it.
// An empty stamp matches every run.
func CreatedStampMatches(run fabriclayout.LedgerRun, stamp string) bool {
	if stamp == "" {
		return true
	}
	parsed, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil && !run.Created.IsZero() && parsed.Equal(run.Created)
}

// JudgeEndedAtTip judges slugs by tip, the ledger's runs at origin's tip.
// A slug tip holds as an ended run with the slug's created stamp of localCreated is EndedDone in ended.
// A slug tip does not hold is returned in absent, in the order of slugs, for the history to decide.
func JudgeEndedAtTip(slugs []string, localCreated map[string]string, tip []fabriclayout.LedgerRun) (ended map[string]string, absent []string) {
	ended = map[string]string{}
	for _, slug := range slugs {
		run, held := ledgerRunOf(tip, slug)
		switch {
		case !held:
			absent = append(absent, slug)
		case run.Ended && CreatedStampMatches(run, localCreated[slug]):
			ended[slug] = EndedDone
		}
	}
	return ended, absent
}

// JudgeEndedInHistory judges the slugs of absent by runs, the ledger's runs at one commit of its history.
// The commits are judged newest first.
// An absent slug that runs holds with its created stamp of localCreated is set in ended:
// EndedDone when that run is ended and EndedRemoved otherwise.
// It returns the slugs still absent.
func JudgeEndedInHistory(absent []string, localCreated map[string]string, runs []fabriclayout.LedgerRun, ended map[string]string) []string {
	var still []string
	for _, slug := range absent {
		run, held := ledgerRunOf(runs, slug)
		if !held || !CreatedStampMatches(run, localCreated[slug]) {
			still = append(still, slug)
			continue
		}
		ended[slug] = EndedRemoved
		if run.Ended {
			ended[slug] = EndedDone
		}
	}
	return still
}

// EndedSetNext names the read that deciding the ended set needs next, given facts.
// It answers done, with the ended set, in either of two cases.
// One is that no slug is absent from every ledger read; the other is that the history holds no further commit.
func EndedSetNext(facts EndedSetFacts) (read Field, ended map[string]string, done bool) {
	if !facts.TipRead {
		return FieldEndedTip, nil, false
	}
	ended, absent := JudgeEndedAtTip(facts.Slugs, facts.Created, facts.TipRuns)
	if len(absent) == 0 {
		return "", ended, true
	}
	if !facts.HistoryRead {
		return FieldEndedHistory, nil, false
	}
	for _, runs := range facts.HistoryRuns {
		absent = JudgeEndedInHistory(absent, facts.Created, runs, ended)
	}
	if len(absent) == 0 || len(facts.HistoryRuns) == len(facts.History) {
		return "", ended, true
	}
	return FieldEndedHistory, nil, false
}

// ledgerRunOf returns the run of slug among runs, and whether runs holds one.
func ledgerRunOf(runs []fabriclayout.LedgerRun, slug string) (fabriclayout.LedgerRun, bool) {
	index := slices.IndexFunc(runs, func(run fabriclayout.LedgerRun) bool { return run.Slug == slug })
	if index < 0 {
		return fabriclayout.LedgerRun{}, false
	}
	return runs[index], true
}

// FinalizeEnteredByPair judges by the status of a run's own pair whether its landing is past its Finalize merge.
// how is the way origin ended the run.
// A history that names Finalize means entered.
// So does a run at Raddle-File when how is EndedDone, since that row ends a raddle run's own entry.
// askParent is set when neither holds and the run is at Finalize.
// A run reads as at Finalize both before and after the merge, so only the parent branch tells.
func FinalizeEnteredByPair(how string, rows fabriclayout.RunStatusRows) (entered, askParent bool) {
	if slices.Contains(rows.HistoryProducers, finalizeRow) || (how == EndedDone && rows.CurrentProducer == raddleFileRow) {
		return true, false
	}
	return false, rows.CurrentProducer == finalizeRow
}

// FinalizeEnteredByPrime reports whether the status the prime holds of a run shows its landing past the Finalize merge:
// the run is done, or it is at or has passed Land or Worktree-Teardown.
func FinalizeEnteredByPrime(rows fabriclayout.RunStatusRows) bool {
	if rows.State == runStateDone {
		return true
	}
	return slices.ContainsFunc(append([]string{rows.CurrentProducer}, rows.HistoryProducers...), func(row string) bool {
		return row == landRow || row == worktreeTeardownRow
	})
}
