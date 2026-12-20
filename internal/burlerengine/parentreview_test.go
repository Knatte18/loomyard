// parentreview_test.go tables the moves of the parent-review ask record and of the assistant's reports.
// It also covers the path of a parent report's copy and the coverage gate over a report.

package burlerengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// parentAskBase is the clock every parent-review ask test judges deadlines against.
var parentAskBase = time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

// recordParentAsks records asks in order into a fresh run's files and returns those files.
func recordParentAsks(t *testing.T, asks ...burlerengine.ParentAsk) burlerengine.ParentReviewFiles {
	t.Helper()
	files := burlerengine.ParentReviewFilesOf(t.TempDir())
	for _, ask := range asks {
		if _, err := burlerengine.RecordParentAsk(files, ask); err != nil {
			t.Fatalf("RecordParentAsk() error = %v", err)
		}
	}
	return files
}

// parentAskStates returns the state of every ask the run's record holds, oldest first.
func parentAskStates(t *testing.T, files burlerengine.ParentReviewFiles) []burlerengine.ParentAskState {
	t.Helper()
	record, _, err := burlerengine.ReadParentAsks(files)
	if err != nil {
		t.Fatalf("ReadParentAsks() error = %v", err)
	}
	states := make([]burlerengine.ParentAskState, len(record.Asks))
	for i, ask := range record.Asks {
		states[i] = ask.State
	}
	return states
}

// expireAt returns a move that runs ExpireParentAsk at now.
func expireAt(now time.Time) func(burlerengine.ParentReviewFiles) error {
	return func(files burlerengine.ParentReviewFiles) error {
		_, _, err := burlerengine.ExpireParentAsk(files, now)
		return err
	}
}

// liveParentAsk is an open ask whose deadline lies a minute past parentAskBase.
var liveParentAsk = burlerengine.ParentAsk{State: burlerengine.ParentAskOpen, Deadline: parentAskBase.Add(time.Minute)}

// twoParentFindings is a parent report's worth of findings, which an answer numbers P1 and P2.
var twoParentFindings = []burlerengine.ParentFinding{
	{Severity: burlerengine.SeverityMedium, Class: burlerengine.ClassDesign, Change: "name the lock in D5"},
	{Change: "drop the duplicated bound"},
}

// answeredParentAsk records one open ask, answers it with findings before its deadline,
// and returns the run's files and the answered ask.
func answeredParentAsk(t *testing.T, findings []burlerengine.ParentFinding) (burlerengine.ParentReviewFiles, burlerengine.ParentAsk) {
	t.Helper()
	files := recordParentAsks(t, liveParentAsk)
	ask, err := burlerengine.AnswerParentAsk(files, 1, parentAskBase, findings)
	if err != nil {
		t.Fatalf("AnswerParentAsk() error = %v", err)
	}
	return files, ask
}

// recordMoveRow is one record move: check writes its records, runs the move and asserts what it leaves.
type recordMoveRow struct {
	name  string
	check func(t *testing.T)
}

// TestParentAskAndAssistRecordMoves proves each move of the parent-ask record and of the assistant's reports.
// Every row asserts the records the move leaves and, where it refuses, the refusal.
func TestParentAskAndAssistRecordMoves(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := slices.Concat(
		askStateRows(),
		clearAndEndRows(),
		answerRows(),
		lookupRows(),
		settleRows(),
		keptCopyRows(),
		assistReportRows(),
	)
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			row.check(t)
		})
	}
}

// askStateRows covers recording, posting and expiring asks, which are numbered in order and move only forward.
func askStateRows() []recordMoveRow {
	open := burlerengine.ParentAsk{State: burlerengine.ParentAskPendingPost, Deadline: parentAskBase.Add(time.Minute)}
	post := func(files burlerengine.ParentReviewFiles) error { return burlerengine.MarkParentAskPosted(files, 1) }
	tests := []struct {
		name string
		asks []burlerengine.ParentAsk
		move func(burlerengine.ParentReviewFiles) error
		want []burlerengine.ParentAskState
	}{
		{
			name: "posting opens a pending-post ask",
			asks: []burlerengine.ParentAsk{open},
			move: post,
			want: []burlerengine.ParentAskState{burlerengine.ParentAskOpen},
		},
		{
			name: "posting leaves an ended ask ended",
			asks: []burlerengine.ParentAsk{{State: burlerengine.ParentAskTimeout}},
			move: post,
			want: []burlerengine.ParentAskState{burlerengine.ParentAskTimeout},
		},
		{
			name: "expiry before the deadline leaves the ask active",
			asks: []burlerengine.ParentAsk{open},
			move: expireAt(parentAskBase),
			want: []burlerengine.ParentAskState{burlerengine.ParentAskPendingPost},
		},
		{
			name: "expiry at the deadline sets the latest ask timeout",
			asks: []burlerengine.ParentAsk{{State: burlerengine.ParentAskDone}, open},
			move: expireAt(parentAskBase.Add(time.Minute)),
			want: []burlerengine.ParentAskState{burlerengine.ParentAskDone, burlerengine.ParentAskTimeout},
		},
		{
			name: "expiry past the deadline leaves a done ask done",
			asks: []burlerengine.ParentAsk{{State: burlerengine.ParentAskDone, Deadline: parentAskBase}},
			move: expireAt(parentAskBase.Add(time.Hour)),
			want: []burlerengine.ParentAskState{burlerengine.ParentAskDone},
		},
		{
			name: "expiry past the deadline leaves an ask in an unknown state unmoved",
			asks: []burlerengine.ParentAsk{{State: "future-state", Deadline: parentAskBase}},
			move: expireAt(parentAskBase.Add(time.Hour)),
			want: []burlerengine.ParentAskState{"future-state"},
		},
		{
			name: "expiry of a run with no ask writes nothing",
			move: expireAt(parentAskBase),
			want: []burlerengine.ParentAskState{},
		},
	}
	var rows []recordMoveRow
	for _, tt := range tests {
		rows = append(rows, recordMoveRow{name: tt.name, check: func(t *testing.T) {
			files := recordParentAsks(t, tt.asks...)
			if err := tt.move(files); err != nil {
				t.Fatalf("move error = %v", err)
			}
			if got := parentAskStates(t, files); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ask states = %v; want %v", got, tt.want)
			}
			record, found, _ := burlerengine.ReadParentAsks(files)
			if found != (len(tt.asks) > 0) {
				t.Errorf("ReadParentAsks() found = %v; want %v", found, len(tt.asks) > 0)
			}
			for i, ask := range record.Asks {
				if ask.Number != i+1 {
					t.Errorf("ask %d Number = %d; want %d", i, ask.Number, i+1)
				}
			}
		}})
	}
	return rows
}

// clearAndEndRows covers ending an active ask with a reason and clearing an ended one.
func clearAndEndRows() []recordMoveRow {
	rows := []recordMoveRow{{name: "clearing an ended ask twice keeps its end state and reason", check: func(t *testing.T) {
		files := recordParentAsks(t, burlerengine.ParentAsk{State: burlerengine.ParentAskTimeout, Reason: "no answer"})
		for clearing := 1; clearing <= 2; clearing++ {
			if err := burlerengine.ClearParentAsk(files, 1); err != nil {
				t.Fatalf("ClearParentAsk() call %d error = %v; want nil", clearing, err)
			}
			record, _, err := burlerengine.ReadParentAsks(files)
			if err != nil {
				t.Fatalf("ReadParentAsks() error = %v", err)
			}
			ask, found := record.Ask(1)
			if !found || !ask.Cleared || ask.State != burlerengine.ParentAskTimeout || ask.Reason != "no answer" {
				t.Errorf("ask 1 after clear %d = %+v, %v; want cleared, state %q, reason %q", clearing, ask, found, burlerengine.ParentAskTimeout, "no answer")
			}
		}
	}}}

	tests := []struct {
		name       string
		asks       []burlerengine.ParentAsk
		number     int
		wantFound  bool
		wantState  burlerengine.ParentAskState
		wantReason string
		wantStates []burlerengine.ParentAskState
	}{
		{
			name:       "ending moves a pending-post ask to the end state with the reason",
			asks:       []burlerengine.ParentAsk{{State: burlerengine.ParentAskPendingPost}},
			number:     1,
			wantFound:  true,
			wantState:  burlerengine.ParentAskNotSent,
			wantReason: "no room",
			wantStates: []burlerengine.ParentAskState{burlerengine.ParentAskNotSent},
		},
		{
			name:       "ending moves an open ask to the end state with the reason",
			asks:       []burlerengine.ParentAsk{liveParentAsk},
			number:     1,
			wantFound:  true,
			wantState:  burlerengine.ParentAskNotSent,
			wantReason: "no room",
			wantStates: []burlerengine.ParentAskState{burlerengine.ParentAskNotSent},
		},
		{
			name:       "ending leaves an ended ask as it stands and reports it",
			asks:       []burlerengine.ParentAsk{{State: burlerengine.ParentAskDone}},
			number:     1,
			wantFound:  true,
			wantState:  burlerengine.ParentAskDone,
			wantStates: []burlerengine.ParentAskState{burlerengine.ParentAskDone},
		},
		{
			name:       "ending an unknown number of a run with no ask writes nothing",
			number:     2,
			wantStates: []burlerengine.ParentAskState{},
		},
		{
			name:       "ending an unknown number leaves the asks it does not name",
			asks:       []burlerengine.ParentAsk{liveParentAsk},
			number:     2,
			wantStates: []burlerengine.ParentAskState{burlerengine.ParentAskOpen},
		},
	}
	for _, tt := range tests {
		rows = append(rows, recordMoveRow{name: tt.name, check: func(t *testing.T) {
			files := recordParentAsks(t, tt.asks...)

			ask, found, err := burlerengine.EndParentAsk(files, tt.number, burlerengine.ParentAskNotSent, "no room")

			if err != nil {
				t.Fatalf("EndParentAsk() error = %v", err)
			}
			if found != tt.wantFound || ask.State != tt.wantState || ask.Reason != tt.wantReason {
				t.Errorf("EndParentAsk() = state %q reason %q found %v; want %q, %q, %v", ask.State, ask.Reason, found, tt.wantState, tt.wantReason, tt.wantFound)
			}
			if got := parentAskStates(t, files); !reflect.DeepEqual(got, tt.wantStates) {
				t.Errorf("ask states = %v; want %v", got, tt.wantStates)
			}
			if _, recorded, _ := burlerengine.ReadParentAsks(files); recorded != (len(tt.asks) > 0) {
				t.Errorf("ReadParentAsks() found = %v; want %v, so nothing is written for an unknown number", recorded, len(tt.asks) > 0)
			}
		}})
	}
	return rows
}

// answerRows covers answering an ask: the report it writes, its refusals, a failed write and a race with the expiry.
func answerRows() []recordMoveRow {
	active := burlerengine.ParentAsk{State: burlerengine.ParentAskOpen, Deadline: parentAskBase.Add(time.Minute)}
	tests := []struct {
		name        string
		asks        []burlerengine.ParentAsk
		number      int
		now         time.Time
		findings    []burlerengine.ParentFinding
		wantRefusal burlerengine.ParentAnswerRefusalKind
		wantStates  []burlerengine.ParentAskState
		wantReport  burlerengine.ParentReport
	}{
		{
			name:        "a no-parent ask is refused as ended",
			asks:        []burlerengine.ParentAsk{{Tag: "[code-review request]", State: burlerengine.ParentAskNoParent}},
			number:      1,
			now:         parentAskBase,
			wantRefusal: burlerengine.ParentAnswerEnded,
			wantStates:  []burlerengine.ParentAskState{burlerengine.ParentAskNoParent},
		},
		{
			name:        "an undelivered ask past its deadline is refused as ended",
			asks:        []burlerengine.ParentAsk{{State: burlerengine.ParentAskUndelivered, Deadline: parentAskBase}},
			number:      1,
			now:         parentAskBase.Add(time.Hour),
			wantRefusal: burlerengine.ParentAnswerEnded,
			wantStates:  []burlerengine.ParentAskState{burlerengine.ParentAskUndelivered},
		},
		{
			name:       "no findings make a satisfied report",
			asks:       []burlerengine.ParentAsk{active},
			number:     1,
			now:        parentAskBase,
			wantStates: []burlerengine.ParentAskState{burlerengine.ParentAskDone},
			wantReport: burlerengine.ParentReport{Ask: 1, Satisfied: true, Findings: []burlerengine.ParentFinding{}},
		},
		{
			name:       "findings are numbered in order and keep their severity and class",
			asks:       []burlerengine.ParentAsk{{State: burlerengine.ParentAskTimeout}, {State: burlerengine.ParentAskPendingPost, Deadline: parentAskBase.Add(time.Minute)}},
			number:     2,
			now:        parentAskBase,
			findings:   twoParentFindings,
			wantStates: []burlerengine.ParentAskState{burlerengine.ParentAskTimeout, burlerengine.ParentAskDone},
			wantReport: burlerengine.ParentReport{Ask: 2, Findings: []burlerengine.ParentFinding{
				{ID: "P1", Severity: burlerengine.SeverityMedium, Class: burlerengine.ClassDesign, Change: "name the lock in D5"},
				{ID: "P2", Change: "drop the duplicated bound"},
			}},
		},
		{
			name:        "answering a run with no ask is refused",
			number:      1,
			now:         parentAskBase,
			wantRefusal: burlerengine.ParentAnswerNoAsk,
			wantStates:  []burlerengine.ParentAskState{},
		},
		{
			name:        "an ask other than the latest is refused",
			asks:        []burlerengine.ParentAsk{{State: burlerengine.ParentAskTimeout}, active},
			number:      1,
			now:         parentAskBase,
			wantRefusal: burlerengine.ParentAnswerNotLatest,
			wantStates:  []burlerengine.ParentAskState{burlerengine.ParentAskTimeout, burlerengine.ParentAskOpen},
		},
		{
			name:        "an ended ask is refused",
			asks:        []burlerengine.ParentAsk{{State: burlerengine.ParentAskNotSent}},
			number:      1,
			now:         parentAskBase,
			wantRefusal: burlerengine.ParentAnswerEnded,
			wantStates:  []burlerengine.ParentAskState{burlerengine.ParentAskNotSent},
		},
		{
			name:        "an ask in an unknown state past its deadline is refused as ended and left unmoved",
			asks:        []burlerengine.ParentAsk{{State: "future-state", Deadline: parentAskBase}},
			number:      1,
			now:         parentAskBase.Add(time.Minute),
			wantRefusal: burlerengine.ParentAnswerEnded,
			wantStates:  []burlerengine.ParentAskState{"future-state"},
		},
		{
			name:        "an ask at its deadline is set timeout and the answer refused",
			asks:        []burlerengine.ParentAsk{active},
			number:      1,
			now:         parentAskBase.Add(time.Minute),
			wantRefusal: burlerengine.ParentAnswerPastDeadline,
			wantStates:  []burlerengine.ParentAskState{burlerengine.ParentAskTimeout},
		},
	}
	rows := []recordMoveRow{
		{name: "a failed record write at the deadline is no refusal and leaves the ask open", check: checkFailedWriteAtDeadline},
		{name: "an answer racing the deadline leaves exactly one end state", check: checkAnswerRacingDeadline},
	}
	for _, tt := range tests {
		rows = append(rows, recordMoveRow{name: tt.name, check: func(t *testing.T) {
			files := recordParentAsks(t, tt.asks...)
			ask, err := burlerengine.AnswerParentAsk(files, tt.number, tt.now, tt.findings)
			if got := parentAskStates(t, files); !reflect.DeepEqual(got, tt.wantStates) {
				t.Errorf("ask states = %v; want %v", got, tt.wantStates)
			}
			if tt.wantRefusal != "" {
				var refusal *burlerengine.ParentAnswerRefusal
				if !errors.As(err, &refusal) || refusal.Kind != tt.wantRefusal {
					t.Fatalf("AnswerParentAsk() error = %v; want a %s refusal", err, tt.wantRefusal)
				}
				if _, statErr := os.Stat(files.ReportPath(tt.number)); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("report at %s stat error = %v; want no report", files.ReportPath(tt.number), statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("AnswerParentAsk() error = %v", err)
			}
			if ask.State != burlerengine.ParentAskDone || ask.Report != files.ReportPath(tt.number) || !ask.AnsweredAt.Equal(tt.now) {
				t.Errorf("AnswerParentAsk() = %+v; want done with report %s answered at %s", ask, files.ReportPath(tt.number), tt.now)
			}
			report, err := burlerengine.ReadParentReport(ask.Report)
			if err != nil {
				t.Fatalf("ReadParentReport() error = %v", err)
			}
			if len(report.Findings) == 0 {
				report.Findings = []burlerengine.ParentFinding{}
			}
			if !reflect.DeepEqual(report, tt.wantReport) {
				t.Errorf("report = %+v; want %+v", report, tt.wantReport)
			}
		}})
	}
	return rows
}

// checkFailedWriteAtDeadline asserts that an answer whose record write fails returns a plain error.
// The ask at its deadline stays open on disk.
func checkFailedWriteAtDeadline(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not block writes on Windows or for root")
	}
	files := recordParentAsks(t, burlerengine.ParentAsk{State: burlerengine.ParentAskOpen, Deadline: parentAskBase})
	permkit.Chmod(t, files.Dir, 0o500)

	_, err := burlerengine.AnswerParentAsk(files, 1, parentAskBase.Add(time.Minute), nil)
	if err == nil {
		t.Fatal("AnswerParentAsk() error = nil; want the failed record write")
	}
	var refusal *burlerengine.ParentAnswerRefusal
	if errors.As(err, &refusal) {
		t.Errorf("AnswerParentAsk() error = %v; want a write error, not a refusal", err)
	}
	if got, want := parentAskStates(t, files), []burlerengine.ParentAskState{burlerengine.ParentAskOpen}; !reflect.DeepEqual(got, want) {
		t.Errorf("ask states = %v; want %v", got, want)
	}
}

// checkAnswerRacingDeadline asserts that an answer and an expiry run at once leave exactly one end state.
// When the expiry wins the answer is refused; when the answer wins the expiry reads it done.
func checkAnswerRacingDeadline(t *testing.T) {
	t.Helper()
	for range 20 {
		files := recordParentAsks(t, burlerengine.ParentAsk{State: burlerengine.ParentAskOpen, Deadline: parentAskBase})
		var answerErr, expireErr error
		var expired burlerengine.ParentAsk
		var wg sync.WaitGroup
		wg.Go(func() {
			_, answerErr = burlerengine.AnswerParentAsk(files, 1, parentAskBase.Add(-time.Second), nil)
		})
		wg.Go(func() { expired, _, expireErr = burlerengine.ExpireParentAsk(files, parentAskBase) })
		wg.Wait()
		if expireErr != nil {
			t.Fatalf("ExpireParentAsk() error = %v", expireErr)
		}
		switch states := parentAskStates(t, files); {
		case reflect.DeepEqual(states, []burlerengine.ParentAskState{burlerengine.ParentAskDone}):
			if answerErr != nil || expired.State != burlerengine.ParentAskDone {
				t.Errorf("done ask: answer error = %v, expiry read %s; want no error and done", answerErr, expired.State)
			}
		case reflect.DeepEqual(states, []burlerengine.ParentAskState{burlerengine.ParentAskTimeout}):
			var refusal *burlerengine.ParentAnswerRefusal
			if !errors.As(answerErr, &refusal) || refusal.Kind != burlerengine.ParentAnswerEnded {
				t.Errorf("timed-out ask: answer error = %v; want an ended refusal", answerErr)
			}
		default:
			t.Fatalf("ask states = %v; want exactly one of done or timeout", states)
		}
	}
}

// lookupRows covers the record's searches by seed and round, by seat tag and by seed, each answering the latest match.
func lookupRows() []recordMoveRow {
	record := burlerengine.ParentAskRecord{Asks: []burlerengine.ParentAsk{
		{Number: 1, Seed: "a", Tag: "[x]", Round: 1},
		{Number: 2, Seed: "b", Tag: "[y]", Round: 1},
		{Number: 3, Seed: "a", Tag: "[x]", Round: 2},
		{Number: 4, Seed: "b", Tag: "[y]", Round: 2},
		{Number: 5, Seed: "a", Tag: "[x]", Round: 1},
	}}
	round := func(seed string, number int) func() (burlerengine.ParentAsk, bool) {
		return func() (burlerengine.ParentAsk, bool) { return record.RoundAsk(seed, number) }
	}
	tagged := func(tag string) func() (burlerengine.ParentAsk, bool) {
		return func() (burlerengine.ParentAsk, bool) { return record.LatestTagged(tag) }
	}
	ofSeed := func(seed string) func() (burlerengine.ParentAsk, bool) {
		return func() (burlerengine.ParentAsk, bool) { return record.LatestOfSeed(seed) }
	}
	tests := []struct {
		name       string
		lookup     func() (burlerengine.ParentAsk, bool)
		wantNumber int
	}{
		{name: "the latest ask of the seed and round", lookup: round("a", 1), wantNumber: 5},
		{name: "the same round of another seed", lookup: round("b", 1), wantNumber: 2},
		{name: "another round of the seed", lookup: round("a", 2), wantNumber: 3},
		{name: "a seed the run never asked a round under", lookup: round("c", 1)},
		{name: "a round the seed never asked for", lookup: round("a", 3)},
		{name: "the latest ask by tag", lookup: tagged("[x]"), wantNumber: 5},
		{name: "the latest ask by tag after another tag", lookup: tagged("[y]"), wantNumber: 4},
		{name: "a tag no ask carries", lookup: tagged("[z]")},
		{name: "the latest ask by seed after another seed", lookup: ofSeed("b"), wantNumber: 4},
		{name: "a seed no ask carries", lookup: ofSeed("c")},
	}
	var rows []recordMoveRow
	for _, tt := range tests {
		rows = append(rows, recordMoveRow{name: tt.name, check: func(t *testing.T) {
			ask, found := tt.lookup()
			if found != (tt.wantNumber != 0) || ask.Number != tt.wantNumber {
				t.Errorf("lookup = ask %d, found %v; want ask %d", ask.Number, found, tt.wantNumber)
			}
		}})
	}
	return rows
}

// settleRows covers settling an accepted round's ask, which copies a done ask's report beside the review once.
func settleRows() []recordMoveRow {
	tests := []struct {
		name      string
		ask       burlerengine.ParentAsk
		answer    bool
		wantCopy  bool
		wantState burlerengine.ParentAskState
	}{
		{name: "settling an open ask sets it timeout and copies nothing", ask: liveParentAsk, wantState: burlerengine.ParentAskTimeout},
		{name: "settling a done ask copies its report once", ask: liveParentAsk, answer: true, wantCopy: true, wantState: burlerengine.ParentAskDone},
		{name: "settling a timeout ask copies nothing", ask: burlerengine.ParentAsk{State: burlerengine.ParentAskTimeout}, wantState: burlerengine.ParentAskTimeout},
		{name: "settling a no-parent ask copies nothing", ask: burlerengine.ParentAsk{State: burlerengine.ParentAskNoParent}, wantState: burlerengine.ParentAskNoParent},
	}
	var rows []recordMoveRow
	for _, tt := range tests {
		rows = append(rows, recordMoveRow{name: tt.name, check: func(t *testing.T) {
			files := recordParentAsks(t, tt.ask)
			var report string
			if tt.answer {
				answered, err := burlerengine.AnswerParentAsk(files, 1, parentAskBase, twoParentFindings)
				if err != nil {
					t.Fatalf("AnswerParentAsk() error = %v", err)
				}
				report = answered.Report
			}
			reviewPath := filepath.Join(t.TempDir(), "round-1-review.md")
			copyPath := burlerengine.ParentCopyPath(reviewPath)

			first, err := burlerengine.SettleParentAsk(files, 1, reviewPath)
			if err != nil {
				t.Fatalf("SettleParentAsk() error = %v", err)
			}
			second, err := burlerengine.SettleParentAsk(files, 1, reviewPath)
			if err != nil {
				t.Fatalf("SettleParentAsk() second call error = %v", err)
			}

			if second != "" {
				t.Errorf("second SettleParentAsk() = %q; want nothing copied", second)
			}
			if got := parentAskStates(t, files); !reflect.DeepEqual(got, []burlerengine.ParentAskState{tt.wantState}) {
				t.Errorf("ask states = %v; want [%s]", got, tt.wantState)
			}
			if !tt.wantCopy {
				if _, statErr := os.Stat(copyPath); first != "" || !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("SettleParentAsk() = %q, copy stat error = %v; want nothing copied", first, statErr)
				}
				return
			}
			if first != copyPath {
				t.Errorf("SettleParentAsk() = %q; want %q", first, copyPath)
			}
			want, err := os.ReadFile(report)
			if err != nil {
				t.Fatalf("read the report: %v", err)
			}
			if got, err := os.ReadFile(copyPath); err != nil || string(got) != string(want) {
				t.Errorf("copy = %q, %v; want the report's bytes %q", got, err, want)
			}
		}})
	}
	return rows
}

// keptCopyRows covers the tracked copies of the ask record and its reports.
// A deleted live record is seeded from the copy.
// A blocked report copy fails before the record copy names the ask done.
func keptCopyRows() []recordMoveRow {
	return []recordMoveRow{
		{name: "a deleted live record is seeded from the copy and asks number on", check: func(t *testing.T) {
			files, answered := answeredParentAsk(t, twoParentFindings)
			reportCopy := filepath.Join(files.Kept, "ask-1.report.yaml")
			want, err := os.ReadFile(answered.Report)
			if err != nil {
				t.Fatalf("read the report: %v", err)
			}
			if err := os.Remove(files.Record); err != nil {
				t.Fatalf("remove the live record: %v", err)
			}

			record, found, err := burlerengine.ReadParentAsks(files)
			if err != nil || !found || len(record.Asks) != 1 || record.Asks[0].State != burlerengine.ParentAskDone || record.Asks[0].Report != files.ReportPath(1) {
				t.Fatalf("ReadParentAsks() = %+v, %v, %v; want the done ask 1 with report %s", record, found, err, files.ReportPath(1))
			}
			next, err := burlerengine.RecordParentAsk(files, liveParentAsk)
			if err != nil || next.Number != 2 {
				t.Errorf("RecordParentAsk() = number %d, %v; want number 2", next.Number, err)
			}
			if got, err := os.ReadFile(reportCopy); err != nil || string(got) != string(want) {
				t.Errorf("report copy = %q, %v; want it unchanged %q", got, err, want)
			}
		}},
		{name: "a settle after the live record and report are deleted copies the report from the copy", check: func(t *testing.T) {
			files, answered := answeredParentAsk(t, twoParentFindings)
			want, err := os.ReadFile(answered.Report)
			if err != nil {
				t.Fatalf("read the report: %v", err)
			}
			for _, path := range []string{files.Record, answered.Report} {
				if err := os.Remove(path); err != nil {
					t.Fatalf("remove %s: %v", path, err)
				}
			}
			reviewPath := filepath.Join(t.TempDir(), "round-1-review.md")

			copied, err := burlerengine.SettleParentAsk(files, 1, reviewPath)
			if err != nil {
				t.Fatalf("SettleParentAsk() error = %v", err)
			}
			if copied != burlerengine.ParentCopyPath(reviewPath) {
				t.Errorf("SettleParentAsk() = %q; want %q", copied, burlerengine.ParentCopyPath(reviewPath))
			}
			if got, err := os.ReadFile(copied); err != nil || string(got) != string(want) {
				t.Errorf("copy beside the review = %q, %v; want the report %q", got, err, want)
			}
		}},
		{name: "a blocked report copy fails the answer and leaves the record copy as it stood", check: func(t *testing.T) {
			files := recordParentAsks(t, liveParentAsk)
			blocked := filepath.Join(files.Kept, "ask-1.report.yaml")
			if err := os.MkdirAll(blocked, 0o755); err != nil {
				t.Fatalf("block the report copy: %v", err)
			}

			_, err := burlerengine.AnswerParentAsk(files, 1, parentAskBase, twoParentFindings)

			if err == nil || !strings.Contains(err.Error(), blocked) {
				t.Fatalf("AnswerParentAsk() error = %v; want an error naming %s", err, blocked)
			}
			data, readErr := os.ReadFile(filepath.Join(files.Kept, "asks.json"))
			if readErr != nil {
				t.Fatalf("read the record copy: %v", readErr)
			}
			var kept burlerengine.ParentAskRecord
			if err := json.Unmarshal(data, &kept); err != nil {
				t.Fatalf("decode the record copy: %v", err)
			}
			if len(kept.Asks) != 1 || kept.Asks[0].State != burlerengine.ParentAskOpen {
				t.Errorf("record copy = %+v; want ask 1 still open", kept)
			}
		}},
	}
}

// assistReportRows covers what is kept of an assistant's run once the chair has ended.
// Only a seat whose end marker reads done has its report copied beside the review.
// Only such a seat names the fan lenses that returned no report, in fan order.
func assistReportRows() []recordMoveRow {
	const reported = "```yaml\nlens: x\noutcome: reported\n```\n\nThe message.\n"
	const noReport = "```yaml\nlens: x\noutcome: no report\n```\n"
	fan := []string{"a", "b"}
	tests := []struct {
		name        string
		ending      string
		noMarker    bool
		lensNames   []string
		lensReports map[string]string
		wantCopy    bool
		wantMissing []string
	}{
		{name: "a done assistant's report is copied", ending: seatengine.EndingDone, wantCopy: true},
		{name: "a gate-failed assistant copies nothing", ending: seatengine.EndingGateFailed},
		{name: "a stopped assistant copies nothing and names no missing lens", ending: seatengine.EndingStopped, lensNames: fan},
		{name: "an assistant that never started copies nothing", ending: "not started: no budget"},
		{name: "an assistant that was not found copies nothing", ending: seatengine.EndingNotFound},
		{name: "an assistant with no end marker copies nothing", noMarker: true},
		{name: "every lens returned", ending: seatengine.EndingDone, lensNames: fan, lensReports: map[string]string{"a": reported, "b": reported}, wantCopy: true},
		{name: "a fanned seat that ran solo misses every lens", ending: seatengine.EndingDone, lensNames: fan, wantCopy: true, wantMissing: []string{"a", "b"}},
		{name: "one lens file absent", ending: seatengine.EndingDone, lensNames: fan, lensReports: map[string]string{"b": reported}, wantCopy: true, wantMissing: []string{"a"}},
		{name: "one lens returned nothing", ending: seatengine.EndingDone, lensNames: fan, lensReports: map[string]string{"a": reported, "b": noReport}, wantCopy: true, wantMissing: []string{"b"}},
	}
	var rows []recordMoveRow
	for _, tt := range tests {
		rows = append(rows, recordMoveRow{name: tt.name, check: func(t *testing.T) {
			dir := t.TempDir()
			reviewPath := filepath.Join(dir, "review.md")
			report, marker := filepath.Join(dir, "report.md"), filepath.Join(dir, "report.end")
			written := map[string]string{report: "the report"}
			if !tt.noMarker {
				written[marker] = tt.ending + "\n"
			}
			for lens, content := range tt.lensReports {
				written[lensreport.Path(report, lens)] = content
			}
			for path, content := range written {
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
				}
			}
			seats := []seatengine.SeatResult{
				{Name: "advisor", Outputs: []string{report}, EndMarker: marker},
				{Name: burlerengine.AssistSeatName, Assistant: true, Outputs: []string{report}, EndMarker: marker},
			}

			got := burlerengine.KeepAssistReports(reviewPath, seats, tt.lensNames)

			if len(got) != 1 || got[0].Seat != burlerengine.AssistSeatName || got[0].Report != report || got[0].Ending != tt.ending {
				t.Fatalf("KeepAssistReports() = %+v; want one outcome of %q with report %q and ending %q", got, burlerengine.AssistSeatName, report, tt.ending)
			}
			if !slices.Equal(got[0].MissingLenses, tt.wantMissing) {
				t.Errorf("KeepAssistReports() missing lenses %v; want %v", got[0].MissingLenses, tt.wantMissing)
			}
			copyPath := filepath.Join(dir, "review.assist-assist.md")
			content, err := os.ReadFile(copyPath)
			if tt.wantCopy {
				if got[0].Copy != copyPath || err != nil || string(content) != "the report" {
					t.Errorf("KeepAssistReports() copy %q, file %q, %v; want %q holding the report", got[0].Copy, content, err, copyPath)
				}
				return
			}
			if got[0].Copy != "" || !errors.Is(err, os.ErrNotExist) {
				t.Errorf("KeepAssistReports() copy %q, copy file read error %v; want nothing copied", got[0].Copy, err)
			}
		}})
	}
	return rows
}

// TestParentCopyPath verifies the copy of a parent report is named by the review's stem beside it.
//
//testtiming:keep pins the .parent.yaml suffix, which TestParentAskAndAssistRecordMoves' settle rows derive from the function
func TestParentCopyPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := filepath.Join("some", "dir")
	if got, want := burlerengine.ParentCopyPath(filepath.Join(dir, "round-1-review.md")), filepath.Join(dir, "round-1-review.parent.yaml"); got != want {
		t.Errorf("ParentCopyPath() = %q; want %q", got, want)
	}
}

// parentReviewFinding returns the review-file frontmatter entry of one finding tagged origin with parentIDs.
func parentReviewFinding(id, origin, parentIDs string) string {
	return "  - id: " + id + "\n    severity: LOW\n    class: design\n    location: a.go:1\n    summary: s\n    fix: f\n" +
		"    origin: " + origin + "\n    parent_ids: " + parentIDs + "\n"
}

// parentReview returns an approved review file holding the finding entries.
func parentReview(entries ...string) string {
	return "---\nverdict: APPROVED\nfindings:\n" + strings.Join(entries, "") + "---\n"
}

// TestParentCoverageGateEntry_Gate verifies the gate closes an unanswered ask and holds the review to the report.
// An open ask is set timeout and passes; a satisfied report passes.
// A review fails naming each report id that no finding tagged origin parent lists in its parent_ids,
// and an unparseable or missing review fails with findings, not an error.
// A done ask whose report file is missing is a gate error.
func TestParentCoverageGateEntry_Gate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		findings     []burlerengine.ParentFinding
		answer       bool
		review       string
		dropReport   bool
		wantErr      bool
		wantPassed   bool
		wantState    burlerengine.ParentAskState
		wantFindings string
	}{
		{name: "an open ask is set timeout and passes", wantPassed: true, wantState: burlerengine.ParentAskTimeout},
		{name: "a satisfied report passes", answer: true, wantPassed: true, wantState: burlerengine.ParentAskDone},
		{
			name:         "a review covering one report id fails naming the other",
			findings:     twoParentFindings,
			answer:       true,
			review:       parentReview(parentReviewFinding("F1", "parent", "[P1]")),
			wantState:    burlerengine.ParentAskDone,
			wantFindings: "findings P2 that no finding",
		},
		{
			name:       "one merged finding listing both report ids covers them",
			findings:   twoParentFindings,
			answer:     true,
			review:     parentReview(parentReviewFinding("F1", "parent", "[P1, P2]")),
			wantPassed: true,
			wantState:  burlerengine.ParentAskDone,
		},
		{
			name:         "a finding with another origin does not cover its listed id",
			findings:     twoParentFindings,
			answer:       true,
			review:       parentReview(parentReviewFinding("F1", "parent", "[P1]"), parentReviewFinding("F2", "lens:style", "[P2]")),
			wantState:    burlerengine.ParentAskDone,
			wantFindings: "findings P2 that no finding",
		},
		{
			name:         "an unparseable review fails",
			findings:     twoParentFindings,
			answer:       true,
			review:       "not frontmatter at all\n",
			wantState:    burlerengine.ParentAskDone,
			wantFindings: "Rewrite the review file",
		},
		{
			name:         "a missing review fails",
			findings:     twoParentFindings,
			answer:       true,
			wantState:    burlerengine.ParentAskDone,
			wantFindings: "read review file",
		},
		{
			name:       "a done ask whose report is missing is a gate error",
			findings:   twoParentFindings,
			answer:     true,
			dropReport: true,
			wantErr:    true,
			wantState:  burlerengine.ParentAskDone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := recordParentAsks(t, liveParentAsk)
			if tt.answer {
				if _, err := burlerengine.AnswerParentAsk(files, 1, parentAskBase, tt.findings); err != nil {
					t.Fatalf("AnswerParentAsk() error = %v", err)
				}
			}
			if tt.dropReport {
				if err := os.Remove(files.ReportPath(1)); err != nil {
					t.Fatalf("remove the report: %v", err)
				}
			}
			reviewPath := filepath.Join(t.TempDir(), "review.md")
			if tt.review != "" {
				if err := os.WriteFile(reviewPath, []byte(tt.review), 0o644); err != nil {
					t.Fatalf("write the review: %v", err)
				}
			}

			result, err := burlerengine.ParentCoverageGateEntry(files, 1, reviewPath).Gate()

			if tt.wantErr {
				if err == nil {
					t.Error("Gate() error = nil; want an error for the missing report")
				}
				if got := parentAskStates(t, files); !reflect.DeepEqual(got, []burlerengine.ParentAskState{tt.wantState}) {
					t.Errorf("ask states = %v; want [%s]", got, tt.wantState)
				}
				return
			}
			if err != nil {
				t.Fatalf("Gate() error = %v; want a failed result, not an error", err)
			}
			if result.Passed != tt.wantPassed {
				t.Errorf("Gate() passed = %v; want %v (findings %q)", result.Passed, tt.wantPassed, result.Findings)
			}
			if tt.wantFindings != "" && !strings.Contains(result.Findings, tt.wantFindings) {
				t.Errorf("Gate() findings = %q; want them to contain %q", result.Findings, tt.wantFindings)
			}
			if got := parentAskStates(t, files); !reflect.DeepEqual(got, []burlerengine.ParentAskState{tt.wantState}) {
				t.Errorf("ask states = %v; want [%s]", got, tt.wantState)
			}
		})
	}
}
