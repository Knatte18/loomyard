// spawnenv.go strips a spawning process's own identity from the environment of a tmux server it boots.

package reedengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// StripSpawnIdentity removes the trace identity and the strand identity from env before a tmux server inherits it.
// It applies the trace strip, then the identity strip.
func StripSpawnIdentity(env []string) []string {
	return stripIdentityEnv(stripTraceID(env))
}

// stripTraceID removes LYM_TRACE_ID from env before the tmux server inherits it.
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

// stripIdentityEnv removes LYM_STRAND_NAME, LYM_PARENT and the run-process mark from env.
// It runs before the tmux server inherits them.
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
