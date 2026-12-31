// strandlost_test.go covers a run whose strand leaves reed's strand table before the run ends.
// It drives the real reed engine over a recorded tmux server.

package shuttleengine_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
)

// jumpClock is a clock whose Sleep moves its time forward at once.
type jumpClock struct{ now time.Time }

// Now returns the clock's time.
func (c *jumpClock) Now() time.Time { return c.now }

// Sleep moves the clock's time forward by d.
func (c *jumpClock) Sleep(d time.Duration) { c.now = c.now.Add(d) }

func TestWait_NamesWhyReedLostTheStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		removed = "an operator cleared the table"
		reset   = "reed.json was lost or rebuilt"
	)
	tests := []struct {
		name string
		// lose takes the strand out of reed's table while the run is in flight.
		lose func(session *tmuxrec.Session, guid string) error
		want string
	}{
		{"ARemovedStrand", func(session *tmuxrec.Session, guid string) error {
			_, err := session.Reed.RemoveStrand(guid, false, removed)
			return err
		}, removed},
		{"AStateFileRebuiltWithoutTheStrand", func(session *tmuxrec.Session, _ string) error {
			state, err := reedengine.LoadState(session.StateDir)
			if err != nil {
				return err
			}
			state.Strands = nil
			return reedengine.SaveState(session.StateDir, state)
		}, reset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			session, _ := tmuxrec.PlaySession(t, "session-start-stop")
			session.Runner.SetClock(&jumpClock{now: time.Now()})
			spec := tmuxrec.SessionSpec("")
			spec.Unawaited = false
			spec.OutputFiles = []string{filepath.Join(session.Hub, "review.md")}
			run, err := session.Runner.Start(spec)
			if err != nil {
				t.Fatalf("Start() error = %v", err)
			}
			if err := tt.lose(session, tmuxrec.GUIDPrefix+"1"); err != nil {
				t.Fatalf("take the strand out of reed's table: %v", err)
			}

			result, err := run.Wait()

			if err == nil || result.Outcome != "" {
				t.Fatalf("Wait() = outcome %q, error %v; want no outcome and an error", result.Outcome, err)
			}
			for _, cause := range []string{removed, reset} {
				if named := strings.Contains(err.Error(), cause); named != (cause == tt.want) {
					t.Errorf("Wait() error = %v; names %q = %v, want only %q named", err, cause, named, tt.want)
				}
			}
		})
	}
}
