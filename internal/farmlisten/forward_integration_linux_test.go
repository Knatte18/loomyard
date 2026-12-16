// forward_integration_linux_test.go covers the SSH sessions a listener keeps to carry its farms' connections.
// A shell command stands in each session's place.

package farmlisten_test

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// holdingScript is a session that prints the ready line and holds while its stdin stays open.
const holdingScript = "echo " + farmwire.ForwardReadyLine + "; exec cat >/dev/null"

// sessionForward returns peer's forward whose farm machine pins port and whose session runs script.
func sessionForward(peer string, port int, script string) farmlisten.Forward {
	return farmlisten.Forward{
		Peer: peer, Destination: "farm.lan",
		Port:    func(context.Context) (int, error) { return port, nil },
		Claim:   func(int) (func(), error) { return func() {}, nil },
		Command: func(ctx context.Context, _ int) *exec.Cmd { return exec.CommandContext(ctx, "sh", "-c", script) },
	}
}

func TestRunKeepsItsForwardSession(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const port = 42100
	tests := []struct {
		name   string
		script string
		// portErr and claimErr are what the farm machine's answer and the claim fail with; nil means they succeed.
		portErr, claimErr error
		// wantUp says the record shows the forward holding, and wantCause is what its cause names; empty means none.
		wantUp    bool
		wantCause string
		// wantPort is the port the record shows.
		wantPort int
	}{
		{"ASessionThatPrintsTheReadyLineHolds", holdingScript, nil, nil, true, "", port},
		{"ASessionThatEndsRecordsItsExitAndWhatItPrinted", "echo 'the last words of the session' >&2; exit 255", nil, nil, false,
			"the SSH session to farm.lan that carries the farm's connection ended: exit status 255: the last words of the session; way forward: ", port},
		{"APortAskThatFailsIsTheCause", holdingScript, errors.New("the farm machine does not answer over SSH"), nil, false,
			"the farm machine does not answer over SSH", 0},
		{"AClaimAnotherHubHoldsIsTheCause", holdingScript, nil, errors.New("port 42100 of peer septim is forwarded by hub-two"), false,
			"forwarded by hub-two", port},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			paths := farmkit.ShortPaths(t)
			forward := sessionForward("septim", port, tt.script)
			if tt.portErr != nil {
				forward.Port = func(context.Context) (int, error) { return 0, tt.portErr }
			}
			if tt.claimErr != nil {
				forward.Claim = func(int) (func(), error) { return nil, tt.claimErr }
			}
			opts, stop := startOnFreePort(t, paths, func(opts *farmlisten.Options) {
				opts.Peers = []string{"septim"}
				opts.Forwards = []farmlisten.Forward{forward}
			})

			record := waitState(t, paths, func(s farmlisten.State) bool {
				return s.Forward != nil && s.Forward.Up == tt.wantUp && (tt.wantCause == "") == (s.Forward.Cause == "")
			})

			got := record.Forward
			if got.Destination != "farm.lan" || !strings.Contains(got.Cause, tt.wantCause) || got.Since.IsZero() == tt.wantUp || got.Port != tt.wantPort {
				t.Errorf("Forward = %+v; want farm.lan, up %v with a time it came up, port %d and a cause naming %q", got, tt.wantUp, tt.wantPort, tt.wantCause)
			}
			if tt.wantUp {
				_, frame := connectFarm(t, opts.Addr, "septim", 1)
				var candidates farmwire.Candidates
				if err := json.Unmarshal(frame.Body, &candidates); err != nil || frame.Type != farmwire.FrameCandidates ||
					!slices.Equal(candidates.Addresses, []string{"127.0.0.1:" + strconv.Itoa(port)}) {
					t.Errorf("first frame = %d %s, %v; want the forward's loopback port alone", frame.Type, frame.Body, err)
				}
			}
			// The listener returns only once its session has ended, so the stop's return shows the session ended with it.
			stop()
		})
	}

	t.Run("TheForwardsOfTwoPeersAreRecordedApart", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		startOnFreePort(t, paths, func(opts *farmlisten.Options) {
			opts.Peers = []string{"septim", "skyrim"}
			opts.Forwards = []farmlisten.Forward{
				sessionForward("septim", port, holdingScript),
				sessionForward("skyrim", port+1, "exit 255"),
			}
		})

		record := waitState(t, paths, func(s farmlisten.State) bool {
			first, second := s.For("septim").Forward, s.For("skyrim").Forward
			return first != nil && first.Up && second != nil && !second.Up && second.Cause != ""
		})

		if first, second := record.For("septim").Forward, record.For("skyrim").Forward; first.Port != port || second.Port != port+1 {
			t.Errorf("forward ports = %d and %d; want %d and %d", first.Port, second.Port, port, port+1)
		}
	})
}
