// intakerules_test.go tables the pure conclusions of the intake step and the triage agent.

package dobbyengine

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIntakeTriageRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("concludeIntakeAt", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			level      AutonomyLevel
			moduleRuns bool
		}{
			{"WithAutoOnWhileTheModuleRuns", AutonomyOn, true},
			{"WithAutoOffWhileTheModuleRuns", AutonomyOff, true},
			{"WithAutoOnWhileTheModuleDoesNotRun", AutonomyOn, false},
			{"WithAutoOffWhileTheModuleDoesNotRun", AutonomyOff, false},
		}
		for _, tt := range tests {
			got := concludeIntakeAt([]int{2, 7}, []int{7, 9}, tt.level, tt.moduleRuns)
			if !slices.Equal(got.waiting, []int{2}) || got.toModule != tt.moduleRuns || got.level != tt.level {
				t.Errorf("%s: concludeIntakeAt() = %+v; want waiting [2], to the module %t, at %s", tt.name, got, tt.moduleRuns, tt.level)
			}
		}
	})

	t.Run("judgeTriageAgent", func(t *testing.T) {
		t.Parallel()
		deadline := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
		before, after := deadline.Add(-time.Minute), deadline.Add(time.Minute)
		settled := TriageAgentReport{Verdict: "settled"}
		tests := []struct {
			name                string
			report              TriageAgentReport
			written, unreadable bool
			now                 time.Time
			want                triageAgentVerdict
		}{
			{"SettledReport", settled, true, false, before, triageVerdictSettle},
			{"SettledReportPastTheDeadline", settled, true, false, after, triageVerdictSettle},
			{"Escalate", TriageAgentReport{Verdict: "escalate"}, true, false, before, triageVerdictEscalate},
			{"NoReportYet", TriageAgentReport{}, false, false, before, triageVerdictRestart},
			{"UnreadableBeforeTheDeadline", TriageAgentReport{}, true, true, before, triageVerdictWait},
			{"UnreadableAtTheDeadline", TriageAgentReport{}, true, true, deadline, triageVerdictUnreadable},
			{"NoReportByTheDeadline", TriageAgentReport{}, false, false, after, triageVerdictNoReport},
		}
		for _, tt := range tests {
			if got := judgeTriageAgent(tt.report, tt.written, tt.unreadable, tt.now, deadline); got != tt.want {
				t.Errorf("%s: judgeTriageAgent() = %d; want %d", tt.name, got, tt.want)
			}
		}
	})
}
