// export_test.go exposes the triage start verb to the external tests with its agent's window and orch as test seams.

package boardcli

import (
	"io"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// TriageStartShuttle is the shuttle the triage start verb starts the agent through.
type TriageStartShuttle = triageStartShuttle

// TriageStart runs `lym board triage start` over the worktree of location for the session strand, with payload.
// The agent starts through shuttle, parent names the nearest live orch, and now is the start's time.
func TriageStart(out io.Writer, location *lymcwd.Location, strand, payload string, shuttle TriageStartShuttle, parent string, now time.Time) int {
	return triageStart(out, location, strand, payload, triageStartSeams{
		shuttle: func(*lymcwd.Location) (triageStartShuttle, error) { return shuttle, nil },
		parent:  func(*lymcwd.Location) (string, error) { return parent, nil },
		now:     func() time.Time { return now },
	})
}
