// intakerules_test.go tables the decisions of the intake verbs over read facts:
// the strand's listing split, the step after an import and the refusal of a close.

package boardcli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// openRead returns the read of the open issue numbered number.
func openRead(number int, untrusted bool) hubissues.IssueRead {
	return hubissues.IssueRead{Issue: hubissues.Issue{Number: number, State: "open"}, Untrusted: untrusted}
}

func TestIntakeRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Listing", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name          string
			open          []hubissues.IssueRead
			listed        map[int]bool
			recorded      map[int][]string
			seenUntrusted map[int]bool
			wantReads     []hubissues.IssueRead
			wantWaiting   []int
			wantVerdicts  map[int]bool
		}{
			{"Unlisted", []hubissues.IssueRead{openRead(1, true)}, nil, nil, nil, nil, []int{}, map[int]bool{}},
			{"ListedAndRecorded", []hubissues.IssueRead{openRead(1, true)}, map[int]bool{1: true},
				map[int][]string{1: {"has-it"}}, nil, nil, []int{}, map[int]bool{1: true}},
			{"UntrustedNow", []hubissues.IssueRead{openRead(1, true)}, map[int]bool{1: true}, nil, nil, nil, []int{1}, map[int]bool{1: true}},
			{"SeenUntrustedBefore", []hubissues.IssueRead{openRead(1, false)}, map[int]bool{1: true}, nil, map[int]bool{1: true},
				nil, []int{1}, map[int]bool{1: false}},
			{"Trusted", []hubissues.IssueRead{openRead(1, false)}, map[int]bool{1: true}, nil, nil,
				[]hubissues.IssueRead{openRead(1, false)}, []int{}, map[int]bool{1: false}},
			{"MixKeepsTheInputOrder",
				[]hubissues.IssueRead{openRead(5, false), openRead(4, true), openRead(3, false), openRead(2, true), openRead(1, false)},
				map[int]bool{5: true, 4: true, 2: true, 1: true}, nil, nil,
				[]hubissues.IssueRead{openRead(5, false), openRead(1, false)}, []int{4, 2},
				map[int]bool{5: false, 4: true, 2: true, 1: false}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				reads, waiting, verdicts := splitStrandListing(tt.open, func(number int) bool { return tt.listed[number] }, tt.recorded, tt.seenUntrusted)
				if !reflect.DeepEqual(reads, tt.wantReads) {
					t.Errorf("reads = %v; want %v", reads, tt.wantReads)
				}
				if !reflect.DeepEqual(waiting, tt.wantWaiting) {
					t.Errorf("waiting = %#v; want %#v", waiting, tt.wantWaiting)
				}
				if !reflect.DeepEqual(verdicts, tt.wantVerdicts) {
					t.Errorf("verdicts = %v; want %v", verdicts, tt.wantVerdicts)
				}
			})
		}
	})

	t.Run("Import", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			recorded int
			tented   bool
			want     importStep
		}{
			{"Recorded", 1, false, importAnswersRecorded},
			{"RecordedAndTented", 2, true, importAnswersRecorded},
			{"Tented", 0, true, importRefusesTented},
			{"Neither", 0, false, importClosesIssue},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := importNextStep(tt.recorded, tt.tented); got != tt.want {
					t.Errorf("importNextStep(%d, %v) = %d; want %d", tt.recorded, tt.tented, got, tt.want)
				}
			})
		}
	})

	t.Run("Close", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			issue hubissues.Issue
			want  string
		}{
			{"PullRequest", hubissues.Issue{State: "open", PullRequest: true},
				"#24 is a pull request, and only an issue can be closed here: pick an issue number"},
			{"Closed", hubissues.Issue{State: "closed", StateReason: "completed"},
				`issue #24 is already closed (state "closed", reason "completed"): nothing to close`},
			{"Open", hubissues.Issue{State: "open"}, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := closeRefusal(24, tt.issue); got != tt.want {
					t.Errorf("closeRefusal(24, %+v) = %q; want %q", tt.issue, got, tt.want)
				}
			})
		}
	})
}
