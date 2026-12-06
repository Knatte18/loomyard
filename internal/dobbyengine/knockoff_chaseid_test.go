// knockoff_chaseid_test.go pins that a question stall's chase line carries the question id QuestionChaseID reads back.

package dobbyengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestQuestionChaseID_ReadsAQuestionStallsChaseLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	d := &daemon{}
	question := d.chaseLine(now, "slug-a", knockOffStop{}, StallState{
		Kind: stallKindQuestion, Key: "q42", QuestionID: 42, Asker: "tst:slug-a:worker", Since: now.Add(-time.Hour),
	})
	driver := d.chaseLine(now, "slug-a", knockOffStop{}, StallState{
		Kind: stallKindDriver, Key: "drv", Row: "weave", Since: now.Add(-time.Hour),
	})

	tests := []struct {
		name   string
		line   string
		wantID int64
		wantOK bool
	}{
		{"QuestionStallChaseLine", question, 42, true},
		{"DriverStallChaseLine", driver, 0, false},
		{"RunNoticeLine", "[dobby notice] slug-a: the question #42 from the worker is unanswered", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			id, ok := QuestionChaseID(tt.line)
			if id != tt.wantID || ok != tt.wantOK {
				t.Errorf("QuestionChaseID(%q) = (%d, %v); want (%d, %v)", tt.line, id, ok, tt.wantID, tt.wantOK)
			}
		})
	}
}
