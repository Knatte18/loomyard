// parentpushread.go decides how a landing reads the push its parent target owes.
// It decides whether a landing tip is still owed, which refusal read answers and which failed-push record stands.

package runpusher

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// ParentPushRead is how a landing reads the push its parent target owes.
type ParentPushRead struct {
	// Owed is set while the parent's ledger entry still owes the push of a landing tip.
	Owed bool
	// AnyRefusal is set when a refused push of any class holds the parent back, as it does a beam pair's parent.
	// A landing cannot reach origin past such a refusal.
	// Otherwise the target's own refusal read answers.
	AnyRefusal bool
}

// DecideParentPushRead returns how a landing reads the push of parent, whose ledger entry still owes owedTips.
func DecideParentPushRead(parent Target, owedTips []string) ParentPushRead {
	return ParentPushRead{Owed: len(owedTips) > 0, AnyRefusal: parent.Pair}
}

// StandingFailedPush returns the record among records that stands for a parent target, and whether one does.
// A record stands when it names the parent's code branch in the code repository, codeBranch,
// or its records branch in the records repository, recordsBranch.
// The prime's landing target reads its code branch's record alone, so its caller passes no records branch.
// With owed set it takes a record of a push still owed, and otherwise one of a refused push.
// Of several, the first in records stands.
func StandingFailedPush(records []fabriclayout.FailedPush, codeBranch, recordsBranch string, owed bool) (fabriclayout.FailedPush, bool) {
	for _, record := range records {
		named := record.Repo == fabriclayout.RepoCode && record.Branch == codeBranch ||
			record.Repo == fabriclayout.RepoRecords && record.Branch == recordsBranch
		if named && fabricengine.IsPushOwed(&fabricengine.PushFailedError{Record: record}) == owed {
			return record, true
		}
	}
	return fabriclayout.FailedPush{}, false
}
