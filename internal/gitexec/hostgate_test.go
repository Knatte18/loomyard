// hostgate_test.go covers how a remote command's outcome starts, leaves or clears the machine's wait on its host.

package gitexec_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var hostEpoch = time.Date(2026, 12, 1, 13, 15, 0, 0, time.UTC)

const testHost = "github.com"

func TestNoteHostOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type outcome struct {
		stderr string
		exit   int
	}
	push := []string{"push", "origin", "main"}
	tests := []struct {
		name     string
		outcomes []outcome
		want     time.Duration
	}{
		{
			name:     "ARefusalFromARemoteThatAnsweredLeavesTheWait",
			outcomes: []outcome{{" ! [rejected] main -> main (fetch first)\nerror: failed to push some refs", 1}},
			want:     0,
		},
		{
			name:     "AResetConnectionStartsTheWait",
			outcomes: []outcome{{"fatal: read error: Connection reset by peer", 128}},
			want:     2 * time.Minute,
		},
		{
			name:     "ASuccessClearsTheWait",
			outcomes: []outcome{{"fatal: read error: Connection reset by peer", 128}, {"", 0}},
			want:     0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			now := hostEpoch
			gate := hostwait.Gate{
				Dir:   t.TempDir(),
				Now:   func() time.Time { return now },
				Sleep: func(d time.Duration) { now = now.Add(d) },
			}

			for _, o := range tt.outcomes {
				gitexec.NoteHostOutcomeForTest(gate, testHost, hostEpoch, push, o.stderr, o.exit)
			}

			if waited, _, err := gate.Wait(testHost, nil, nil); err != nil || waited != tt.want {
				t.Errorf("Wait() = %v, %v; want %v, nil", waited, err, tt.want)
			}
		})
	}
}
