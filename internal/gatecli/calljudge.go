// calljudge.go judges, over a hub's gate config, a `lym gate test` call written into text.

package gatecli

import (
	"sync"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// RunAgentCallJudge returns the judge of a `lym gate test` call, given the words after `test`.
// The judge reports whether the gate of the hub at location refuses a run's agent that call.
// It loads the hub's gate config once, on its first call.
// A config that does not load is logged once and refuses no call, since the board write that asks the judge goes on.
func RunAgentCallJudge(location *lymcwd.Location) func(words []string) bool {
	gateConfig := sync.OnceValues(func() (gateslot.Config, bool) {
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(location))
		if err != nil {
			logger.Warn("gate: the gate config did not load, so no gate call a task body asks is judged", "cause", err)
		}
		return cfg, err == nil
	})
	return func(words []string) bool {
		cfg, loaded := gateConfig()
		return loaded && RefusesRunAgentCall(cfg, words)
	}
}
