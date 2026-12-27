// `writergate_test.go` — a tier 0 test of what a writer's drift gate asks of the writer over several checks.

package driftengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWriterDriftGateHandsValuesTheWriterLeftToTheParent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	f := newCheckFixture(t)
	f.seed(countedScope(), map[string]string{"a.txt": "x=1\ny=2\nz=3\n"})
	gate := NewWriterDriftGate(f.deps)

	const (
		amend  = "lym drift amend <slug> --entries <file>"
		askFor = "unexpected cell: "
	)
	steps := []struct {
		name    string
		current string
		// newSession starts another writer session before the check.
		newSession bool
		// reprompt delivers the failure to the writer after the check.
		reprompt     bool
		wantTerminal bool
		want         []string
		wantNot      []string
	}{
		{name: "a first failure asks for a fix", current: "x=1\ny=7\nz=3\n", want: []string{askFor, `key "y"`}, wantNot: []string{amend}},
		{name: "a failure whose re-prompt was not delivered asks again", current: "x=1\ny=7\nz=3\n", reprompt: true, want: []string{askFor, `key "y"`}, wantNot: []string{amend}},
		{
			name:     "a new value beside a left one is the only one to fix",
			current:  "x=1\ny=7\nz=8\n",
			reprompt: true,
			want:     []string{askFor + `changed in case "a.txt" at key "z"`, "do not fix these", `key "y"`},
			wantNot:  []string{askFor + `changed in case "a.txt" at key "y"`},
		},
		{name: "a told cell with another value is asked for again", current: "x=1\ny=7\nz=9\n", reprompt: true, want: []string{askFor + `changed in case "a.txt" at key "z"`}},
		{
			name:         "only left values end the session for the parent",
			current:      "x=1\ny=7\nz=3\n",
			wantTerminal: true,
			want:         []string{`key "y"`, `old "2"`, `new "7"`, amend},
			wantNot:      []string{askFor, `key "z"`},
		},
		{name: "a new session is asked for a fix first", current: "x=1\ny=7\nz=3\n", newSession: true, want: []string{askFor, `key "y"`}, wantNot: []string{amend}},
	}
	for _, step := range steps {
		if step.newSession {
			gate.Forget()
		}
		f.current = map[string]string{"a.txt": step.current}
		result, err := gate.Check()
		if err != nil {
			t.Fatalf("%s: Check() = _, %v; want nil", step.name, err)
		}
		if result.Passed || result.Terminal != step.wantTerminal {
			t.Errorf("%s: Check() = %+v; want a failure with terminal %v", step.name, result, step.wantTerminal)
		}
		for _, want := range step.want {
			if !strings.Contains(result.Findings, want) {
				t.Errorf("%s: Check() findings = %q; want %q in them", step.name, result.Findings, want)
			}
		}
		for _, unwanted := range step.wantNot {
			if strings.Contains(result.Findings, unwanted) {
				t.Errorf("%s: Check() findings = %q; want no %q", step.name, result.Findings, unwanted)
			}
		}
		if step.reprompt && result.Reprompted != nil {
			result.Reprompted.RecordReprompt()
		}
	}
}
