// spawnenv.go strips a spawning process's own identity from the environment of a tmux server it boots.

package reedengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// StripSpawnIdentity returns env without the trace identity, the strand identity and the run-process mark,
// for a tmux server to inherit.
func StripSpawnIdentity(env []string) []string {
	return stripIdentityEnv(stripTraceID(env))
}

// stripTraceID returns env without LYM_TRACE_ID, for the tmux server to inherit.
// The server is a long-lived singleton reattached by unrelated invocations.
func stripTraceID(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.SplitN(entry, "=", 2)[0] == logger.TraceIDEnv {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// stripIdentityEnv returns env without LYM_STRAND_NAME, LYM_PARENT and the run-process mark,
// for the tmux server to inherit.
// A server booted from inside a strand would otherwise hand that strand's name and parent to every pane it later creates,
// and a pane told no parent exports none of its own, so it would escalate to the booting strand's parent.
// A server booted by a run's own process would otherwise mark every pane's processes as a run's own,
// so a pause would hold an orch's verbs.
func stripIdentityEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key := strings.SplitN(entry, "=", 2)[0]
		if key == agentname.StrandNameEnv || key == agentname.ParentEnv || key == pauserecord.RunProcessEnv {
			continue
		}
		out = append(out, entry)
	}
	return out
}
