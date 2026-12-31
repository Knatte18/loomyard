// amend.go implements the parent's amendment of the sealed expectation and the drift records.

package driftengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// Who made an amendment.
const (
	// AmendedByParent marks an amendment the run's parent orch made.
	AmendedByParent = "parent"
	// AmendedByOperator marks an amendment the operator made from an unnamed shell.
	AmendedByOperator = "operator"
)

// recheckRow is the recipe row that checks the code a review perch's fixes committed.
const recheckRow = "Drift-Recheck"

// amendmentKindRestore is the Kind of an amendment that wrote back what failed its check.
const amendmentKindRestore = "restore"

// amendmentKindAccept is the Kind of an amendment that took paths' current state into the judge snapshot.
const amendmentKindAccept = "accept"

// amendmentKindReject is the Kind of an amendment that refuses a drift the code's writer reported as intended.
const amendmentKindReject = "reject"

// amendForms names the forms of an amendment as the verb's flags spell them.
const amendForms = "--entries <file>, --reject <why>, --restore, --discard or --accept <checkout>:<path>"

// amendRows are the rows an amendment is admitted at while blocked:
// Drift-Await and Drift-Expect for Restore alone, the writer rows, Drift-Verify and Drift-Recheck.
var amendRows = []string{captureRowAwait, expectRow, darnWriteRow, weaveRow, verifyRow, recheckRow}

// AmendRequest is one amendment the run's parent asks for.
type AmendRequest struct {
	// By is AmendedByParent or AmendedByOperator.
	By string
	// Entries is the added entries as YAML in expected.yaml's shape.
	Entries string
	// Reject is why the drift is not accepted, for the attempt that then fixes the code.
	Reject string
	// Restore writes back whatever failed its check.
	Restore bool
	// Discard sets the whole expectation aside.
	Discard bool
	// Accept takes the current state of each named path into the judge snapshot.
	// Each is written as `code:<path>`, `records:<path>` or `scratch:<path>`.
	Accept []string
}

// Check returns an error unless the request holds exactly one of Entries, Reject, Restore, Discard and Accept.
// A blank Reject counts as none.
func (r AmendRequest) Check() error {
	held := 0
	for _, form := range []bool{r.Entries != "", strings.TrimSpace(r.Reject) != "", r.Restore, r.Discard, len(r.Accept) > 0} {
		if form {
			held++
		}
	}
	if held != 1 {
		return fmt.Errorf("drift amend refused: the request holds %d of %s; way forward: pass exactly one of them", held, amendForms)
	}
	return nil
}

// Amend records the request as one amendment of the sealed expectation or the records, in one commit.
// No amendment removes one entry, edits the seal commit or is committed over records with a mismatch.
// The run must be blocked at a writer row, Drift-Verify or Drift-Recheck.
// Restore alone is also admitted at a blocked Drift-Await or Drift-Expect.
// Accept is admitted only at Drift-Verify or Drift-Recheck, and Reject only at Weave.
// Reject records its why on one line; it expects nothing and leaves every stored ruling standing.
// Entries add coverage: the stored rulings they cover are dropped so they are judged again,
// under diff command, each case ruling of a case they name; otherwise, each cell ruling they cover.
// Restore writes back the seal commit's expected.yaml when it was edited after the seal,
// and the records when they differ from their newest commit.
// Discard sets the whole expectation aside.
// Accept takes the named paths' current state into the open judge session's snapshot, once committed.
func Amend(d Deps, st VerbStatus, req AmendRequest) error {
	req.Reject = strings.Join(strings.Fields(req.Reject), " ")
	if err := req.Check(); err != nil {
		return err
	}
	if err := admitAmend(st, req); err != nil {
		return err
	}
	records, err := ReadRecords(d)
	if err != nil {
		return err
	}
	switch {
	case !records.ScopeFound:
		return errNoScope
	case records.Scope.Scope == ScopeOff && !req.Restore:
		return fmt.Errorf("drift amend refused: the recorded scope is off, so nothing is checked and nothing needs amending; way forward: lym loom resume")
	}

	amendment := Amendment{By: req.By, At: stamp(d.now())}
	var dropRulings func(judged *JudgedRecord)
	var accepted JudgeSnapshot
	switch {
	case req.Entries != "":
		expectation, err := parseAmendedEntries(d, records, req.Entries)
		if err != nil {
			return err
		}
		amendment.Kind, amendment.Entries = amendmentKindEntries, req.Entries
		dropRulings = func(judged *JudgedRecord) { dropCoveredRulings(judged, expectation, records.Scope.Diff) }
	case req.Reject != "":
		amendment.Kind, amendment.Why = amendmentKindReject, req.Reject
	case req.Restore:
		if err := restoreFailed(d, records); err != nil {
			return err
		}
		amendment.Kind = amendmentKindRestore
	case len(req.Accept) > 0:
		if records.Mismatch {
			return errors.New("drift amend refused: the records differ from their newest drift-records commit, so --accept would record nothing; way forward: lym drift amend <slug> --restore, then run --accept again")
		}
		if accepted, err = acceptedJudgeSnapshot(d, records.Scope.JudgeSession, req.Accept); err != nil {
			return err
		}
		amendment.Kind, amendment.Accepted = amendmentKindAccept, strings.Join(req.Accept, "\n")
	default:
		amendment.Kind = amendmentKindDiscard
	}

	err = WriteRecords(d, func(scope *ScopeRecord, judged *JudgedRecord) error {
		scope.Amendments = append(scope.Amendments, amendment)
		if dropRulings != nil {
			dropRulings(judged)
		}
		return nil
	})
	if err != nil || len(req.Accept) == 0 {
		return err
	}
	return writeAcceptedJudgeSnapshot(d, accepted, req.Accept)
}

// admitAmend returns an error unless the run's current row admits the amendment and the run is blocked there.
// At Drift-Await and Drift-Expect only Restore is admitted, since no expectation is sealed yet.
// Accept is admitted only at Drift-Verify and Drift-Recheck, and Reject only at Weave.
func admitAmend(st VerbStatus, req AmendRequest) error {
	row, runState := st.Status.CurrentProducer, st.Status.State
	switch {
	case !slices.Contains(amendRows, row):
		return fmt.Errorf("drift amend refused: the run is at %s (%s), and amend is admitted only at a blocked %s; way forward: lym loom status shows where the run is", orNone(row), runState, strings.Join(amendRows, ", "))
	case runState != shedengine.StateBlocked:
		return fmt.Errorf("drift amend refused: %s is %s, and amend is admitted only at its halt; way forward: wait for the row's halt, which lym loom status shows, then run lym drift amend again", row, runState)
	case (row == captureRowAwait || row == expectRow) && !req.Restore:
		return fmt.Errorf("drift amend refused: at %s only --restore is admitted, since no expectation is sealed yet; way forward: lym loom status shows the halt's own ways forward", row)
	case len(req.Accept) > 0 && row != verifyRow && row != recheckRow:
		return fmt.Errorf("drift amend refused: at %s --accept is not admitted, since only %s and %s run the judge guard; way forward: lym loom status shows the halt's own ways forward", row, verifyRow, recheckRow)
	case req.Reject != "" && row != weaveRow:
		return fmt.Errorf("drift amend refused: at %s --reject is not admitted, since only a batch of %s is told the why; way forward: record what the code must do with lym loom decision add, or, once the task's scope is closed, with lym loom decision rule, then take the route to the code that the halt names, which lym loom status shows", row, weaveRow)
	}
	return nil
}

// parseAmendedEntries returns the expectation the entries make under the scope's recorded diff mode.
// Under line diffs, the entries are read against the baseline's listing.
func parseAmendedEntries(d Deps, records Records, entries string) (Expectation, error) {
	mode := records.Scope.Diff
	if mode == "" {
		return Expectation{}, fmt.Errorf("drift amend refused: the scope record holds no diff mode yet; way forward: lym loom resume records it, then run lym drift amend again")
	}
	var baseline []CaseListing
	if mode == DiffLines {
		patterns, err := CompileKeyPatterns(records.Scope.KeyPatterns)
		if err != nil {
			return Expectation{}, fmt.Errorf("drift: %w", err)
		}
		if baseline, err = ListCaptures(d.Paths.BaselineDir, patterns); err != nil {
			return Expectation{}, err
		}
	}
	expectation, err := ParseExpectation([]byte(entries), mode, baseline)
	if err != nil {
		return Expectation{}, fmt.Errorf("drift amend refused: %w; way forward: correct the entry in the --entries file and run lym drift amend <slug> again", err)
	}
	return expectation, nil
}

// dropCoveredRulings drops from judged the stored rulings the amended expectation reopens:
// under diff command, each case ruling of a case the expectation names;
// otherwise, each cell ruling the expectation covers.
func dropCoveredRulings(judged *JudgedRecord, expectation Expectation, mode string) {
	if mode == DiffCommand {
		judged.Cases = slices.DeleteFunc(judged.Cases, func(ruled JudgedCase) bool {
			_, named := expectation.Cases[ruled.Case]
			return named
		})
		return
	}
	judged.Tuples = slices.DeleteFunc(judged.Tuples, func(ruled JudgedTuple) bool {
		_, covered := expectation.Cover(Cell{Case: ruled.Case, Identity: ruled.Identity, Kind: ruled.Kind, Old: ruled.Old, New: ruled.New})
		return covered
	})
}

// restoreFailed writes back whatever failed its check:
// the records from their newest commit when they differ from it;
// the seal commit's copy over an expected.yaml edited after the seal.
// Something must have failed its check.
func restoreFailed(d Deps, records Records) error {
	restored := false
	if records.Mismatch || records.Interrupted {
		if err := RestoreRecords(d); err != nil {
			return err
		}
		restored = true
	}
	head, err := baselineHead(d)
	if err != nil {
		return err
	}
	seal, err := CheckSeal(d, records, head)
	if err != nil {
		return err
	}
	if seal.Fault != "" && seal.Sealed != nil {
		lock, err := recordLock(d.Paths, expectedFileName)
		if err != nil {
			return err
		}
		if err := state.WriteFile(d.Paths.Expected, lock, seal.Sealed); err != nil {
			return fmt.Errorf("drift: restore %s: %w", expectedFileName, err)
		}
		restored = true
	}
	if !restored {
		return fmt.Errorf("drift amend refused: --restore found nothing to restore, since the records match their commit and the sealed expectation is unedited; way forward: lym loom status shows the halt's own ways forward")
	}
	return nil
}

// amendmentsText renders the parent's amendments in order.
// Each amendment is a comment line naming its kind, caller and time, followed by its entries,
// or its why as a second comment line, if it has any.
// It is empty when there are no amendments.
func amendmentsText(amendments []Amendment) string {
	var text strings.Builder
	for _, amendment := range amendments {
		fmt.Fprintf(&text, "# amendment %s by %s at %s\n", amendment.Kind, amendment.By, amendment.At)
		if amendment.Why != "" {
			fmt.Fprintf(&text, "# why: %s\n", amendment.Why)
		}
		if amendment.Entries == "" {
			continue
		}
		text.WriteString(amendment.Entries)
		if !strings.HasSuffix(amendment.Entries, "\n") {
			text.WriteString("\n")
		}
	}
	return text.String()
}
