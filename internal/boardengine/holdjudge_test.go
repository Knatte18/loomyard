// holdjudge_test.go covers the judgement a plain hold write makes over the holds that stand.

package boardengine

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJudgeHoldWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	sameMachine := func(a, b string) bool {
		canonical := map[string]string{"oldname": "neve"}
		if current, ok := canonical[a]; ok {
			a = current
		}
		if current, ok := canonical[b]; ok {
			b = current
		}
		return a == b
	}
	alpha := []HoldSubject{{Subject: "alpha"}}
	mine := Hold{Kind: "adopt", Machine: "neve", Subjects: alpha}
	theirs := Hold{Kind: "adopt", Machine: "septim", Subjects: alpha}

	tests := []struct {
		name         string
		holds        []Hold
		wantStanding *Hold
		wantRepeated bool
	}{
		{name: "NoHoldStands"},
		{name: "AnotherMachinesHoldStands", holds: []Hold{theirs}, wantStanding: &theirs},
		{
			name:         "AFormerNameReadsAsTheSameMachine",
			holds:        []Hold{{Kind: "adopt", Machine: "oldname", Subjects: alpha}},
			wantRepeated: true,
		},
		{name: "TheSameKindAndSubjectsRepeat", holds: []Hold{mine}, wantRepeated: true},
		{name: "AnotherKindIsAppended", holds: []Hold{{Kind: "adopt-fix", Machine: "neve", Subjects: alpha}}},
		{
			name:  "OtherSubjectsAreAppended",
			holds: []Hold{{Kind: "adopt", Machine: "neve", Subjects: []HoldSubject{{Subject: "beta"}}}},
		},
		{name: "AnotherMachinesHoldAfterOneOfThisMachinesStillStands", holds: []Hold{mine, theirs}, wantStanding: &theirs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			standing, repeated := judgeHoldWrite(tt.holds, sameMachine, mine)
			if !reflect.DeepEqual(standing, tt.wantStanding) || repeated != tt.wantRepeated {
				t.Errorf("judgeHoldWrite() = %+v, %v; want %+v, %v", standing, repeated, tt.wantStanding, tt.wantRepeated)
			}
		})
	}
}
