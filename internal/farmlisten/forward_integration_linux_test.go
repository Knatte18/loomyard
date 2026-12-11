// forward_integration_linux_test.go covers the SSH session a listener keeps to carry a farm's connection.
// A shell command stands in the session's place.

package farmlisten_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunKeepsItsForwardSession(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		name   string
		script string
		// wantUp says the record shows the forward holding, and wantCause is what its cause names; empty means none.
		wantUp    bool
		wantCause string
	}{
		{"ASessionThatPrintsTheReadyLineHolds", "echo " + farmlisten.ForwardReadyLine + "; exec cat >/dev/null", true, ""},
		{"ASessionThatEndsRecordsItsExitAndWhatItPrinted", "echo 'the last words of the session' >&2; exit 255", false,
			"the SSH session to farm.lan that carries the farm's connection ended: exit status 255: the last words of the session; way forward: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			paths := farmkit.ShortPaths(t)
			_, stop := startOnFreePort(t, paths, func(opts *farmlisten.Options) {
				opts.Forward = &farmlisten.Forward{
					Destination: "farm.lan",
					Command:     func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "sh", "-c", tt.script) },
				}
			})

			record := waitState(t, paths, func(s farmlisten.State) bool {
				return s.Forward != nil && s.Forward.Up == tt.wantUp && (tt.wantCause == "") == (s.Forward.Cause == "")
			})

			forward := record.Forward
			if forward.Destination != "farm.lan" || !strings.Contains(forward.Cause, tt.wantCause) || forward.Since.IsZero() == tt.wantUp {
				t.Errorf("Forward = %+v; want farm.lan, up %v with a time it came up, and a cause naming %q", forward, tt.wantUp, tt.wantCause)
			}
			// The listener returns only once its session has ended, so the stop's return shows the session ended with it.
			stop()
		})
	}
}
