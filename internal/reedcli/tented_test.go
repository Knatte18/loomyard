// tented_test.go pins which reed verbs and remove flags are refused inside a tent.

package reedcli

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTentedRefusals pins refused or allowed for every reed verb and for every remove flag set.
// A verb of the command tree fails it when tentedRefusedVerbs and the literal lists here disagree about it.
// A verb in neither list fails it too, so a new verb needs a decision.
func TestTentedRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	refused := map[string]bool{
		"attach": true, "window": true, "follow": true, "place-window": true, "arm-window": true,
		"retile": true, "switch": true, "detach": true, "up": true, "down": true,
		"add": true, "resume": true, "watchdog": true, "button": true,
	}
	allowed := map[string]bool{"list": true, "status": true, "remove": true, "tent-socket-probe": true}
	for _, sub := range Command().Commands() {
		name := sub.Name()
		if !refused[name] && !allowed[name] {
			t.Errorf("verb %q is in neither list; decide whether it is refused inside a tent", name)
		}
		if got := tentedRefusedVerbs[name]; got != refused[name] {
			t.Errorf("verb %q refused inside a tent = %v; want %v", name, got, refused[name])
		}
		if refused[name] && !errors.Is(tentedRefusal(name), shuttleengine.ErrNoBrokerRequest) {
			t.Errorf("tentedRefusal(%q) does not wrap ErrNoBrokerRequest", name)
		}
	}

	tests := []struct {
		name              string
		recursive, detach bool
		wantRefused       bool
	}{
		{name: "RemoveWithNoFlag"},
		{name: "RemoveRecursive", recursive: true, wantRefused: true},
		{name: "RemoveDetach", detach: true, wantRefused: true},
		{name: "RemoveRecursiveAndDetach", recursive: true, detach: true, wantRefused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tentedRemoveFlagRefusal(tt.recursive, tt.detach)
			if errors.Is(err, shuttleengine.ErrNoBrokerRequest) != tt.wantRefused || (err != nil) != tt.wantRefused {
				t.Errorf("tentedRemoveFlagRefusal(%v, %v) = %v; want refused %v", tt.recursive, tt.detach, err, tt.wantRefused)
			}
		})
	}
}
