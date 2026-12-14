// cli_test.go covers the refusal of the `lym view` verbs in a run agent's session.

package viewcli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/viewcli"
)

// TestViewVerbs_RefuseARunAgent is not parallel: it sets the strand name the verbs read.
func TestViewVerbs_RefuseARunAgent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv(agentname.StrandNameEnv, "ly:my-task:webster")

	for _, verb := range []string{"serve", "open"} {
		var out bytes.Buffer
		code := clihelp.Execute(viewcli.Command(), &out, []string{verb})
		refusal := envelope.Decode(t, out.String())
		if code == 0 || refusal.OK {
			t.Errorf("lym view %s = exit %d, ok %v; want a refusal", verb, code, refusal.OK)
		}
		for _, fragment := range []string{"cannot run lym view " + verb, "the operator's tool", "lym view open"} {
			if !strings.Contains(refusal.Error, fragment) {
				t.Errorf("lym view %s: error = %q; want it to hold %q", verb, refusal.Error, fragment)
			}
		}
	}
}
