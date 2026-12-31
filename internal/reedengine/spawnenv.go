// spawnenv.go strips a spawning process's own identity from the environment of a tmux server it boots.

package reedengine

import (
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// spawnIdentityScrub names what a spawning process is: its trace, its strand and the marks on its process.
// The server is a long-lived singleton reattached by unrelated invocations, so it must not keep one invocation's trace.
// A server booted from inside a strand would otherwise hand that strand's name and parent to every pane it later creates,
// and a pane told no parent exports none of its own, so it would escalate to the booting strand's parent.
// A server booted by a run's own process would otherwise mark every pane's processes as a run's own,
// so a pause would hold an orch's verbs.
// A server booted by a call from inside a tent would otherwise refuse every pane's gates all but that tent's worktree.
var spawnIdentityScrub = EnvScrub{Names: []string{
	logger.TraceIDEnv, agentname.StrandNameEnv, agentname.ParentEnv, pauserecord.RunProcessEnv, agentname.DoorEnv,
}}

// StripSpawnIdentity returns env without the calling process's identity and marks, for a tmux server to inherit.
func StripSpawnIdentity(env []string) []string {
	clean, _ := spawnIdentityScrub.Apply(env)
	return clean
}
