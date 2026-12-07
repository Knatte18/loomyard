// keepwarm.go declares KeepWarm, the resolver of the keep-warm caps an agent's blocking wait takes for its role.

package shuttleengines

import (
	"cmp"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// KeepWarmAnswer holds the keep-warm caps resolved for one strand, and the re-run count a long wait is worth.
type KeepWarmAnswer struct {
	// Cap is the longest one keep-warm wait of the strand's role; zero means the engine keeps nothing warm.
	Cap time.Duration
	// LongCap is the cap a long gate wait uses.
	LongCap time.Duration
	// MaxReruns is shuttle.keep_warm_max_reruns, the number of re-runs one long wait is worth; 0 takes no long wait.
	MaxReruns int
	// Fallback is why the answer is the fallback, and nil when the engine answered.
	Fallback error
}

// KeepWarm resolves the keep-warm caps of strand, the full agent name of the caller, over the config layers of dirs.
// The caps are those of the engine shuttle.engine names.
// It answers the fallback, never an error, when the strand does not parse.
// It does the same when the shuttle config, the engine set or the engine's caps cannot be resolved:
// both caps are shuttleengine.DefaultAwaitCap, MaxReruns is 0 and Fallback holds the cause.
// It never logs; the caller logs a fallback at its own level.
func KeepWarm(dirs configengine.Dirs, strand string) KeepWarmAnswer {
	return keepWarmWith(dirs, strand, "", registeredConstructors())
}

// KeepWarmOn resolves the keep-warm caps of strand on the engine named engine, over the config layers of dirs.
// It is for a caller that sizes the wait of a session whose engine its model choice picks.
// It answers the fallback, never an error, when the strand or the caps do not resolve, and never logs.
func KeepWarmOn(dirs configengine.Dirs, strand, engine string) KeepWarmAnswer {
	return keepWarmWith(dirs, strand, engine, registeredConstructors())
}

// keepWarmWith resolves the keep-warm caps of strand from the engines that constructors build.
// An empty engineName takes the engine shuttle.engine names.
// A numbered role such as implementer-2 resolves as its base role.
func keepWarmWith(dirs configengine.Dirs, strand, engineName string, constructors map[string]constructor) KeepWarmAnswer {
	fallback := func(cause error) KeepWarmAnswer {
		return KeepWarmAnswer{Cap: shuttleengine.DefaultAwaitCap, LongCap: shuttleengine.DefaultAwaitCap, Fallback: cause}
	}
	name, err := agentname.Parse(strand)
	if err != nil {
		return fallback(err)
	}
	cfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		return fallback(err)
	}
	set, err := build(cfg, dirs, constructors, LaunchSeams{}, shuttleengine.Worktree{})
	if err != nil {
		return fallback(err)
	}
	engine, err := set.Lookup(cmp.Or(engineName, cfg.Engine))
	if err != nil {
		return fallback(err)
	}
	capWait, longCap, err := engine.KeepWarmCaps(baseRole(name.Role))
	if err != nil {
		return fallback(err)
	}
	return KeepWarmAnswer{Cap: capWait, LongCap: longCap, MaxReruns: cfg.KeepWarmMaxReruns}
}

// baseRole drops the numbered suffix of role.
// A role of the form <base>-<N> that agentname numbers from base answers base; any other role answers itself.
func baseRole(role string) string {
	index := strings.LastIndex(role, "-")
	if index < 0 {
		return role
	}
	if base := role[:index]; agentname.MatchesRole(role, base) {
		return base
	}
	return role
}
