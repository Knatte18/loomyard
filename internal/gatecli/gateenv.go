// gateenv.go builds the environment a gate call's children start from.

package gatecli

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// gateEnv returns the environment a gate call's children start from.
// It is base without the strand name, this process's trace id, an inherited prebuilt `lym` and the session's git shim.
// The shim goes because those children run the worktree's code.
// The hub env module's variables follow, then the build-server switches.
// Without the strand name a test driving `lym fabric` never meets a role guard that reads it.
// The trace id is new at every run, and it would change the test cache key of every package that reads it.
// The module's variables replace inherited ones of the same name.
// A tier's or a build's own env, appended later, replaces them.
// The build-server switches come last, so a variable of the module never undoes them.
func gateEnv(base []string, hubEnv envconfig.Config) []string {
	env := slices.DeleteFunc(slices.Clone(base), func(entry string) bool {
		return strings.HasPrefix(entry, agentname.StrandNameEnv+"=") || strings.HasPrefix(entry, logger.TraceIDEnv+"=")
	})
	env = tenting.StripGitShimEnv(gateslot.StripPrebuilt(env))
	env = append(env, hubEnv.Entries()...)
	return withBuildServerOff(env)
}

// withBuildServerOff returns env with every proc.BuildServerOffEnv variable set to its value.
// It replaces any inherited value of the same name.
// This keeps any .NET build a run starts from leaving MSBuild servers behind.
func withBuildServerOff(env []string) []string {
	env = slices.DeleteFunc(env, func(entry string) bool {
		return slices.ContainsFunc(proc.BuildServerOffEnv, func(v proc.EnvVar) bool { return strings.HasPrefix(entry, v.Name+"=") })
	})
	for _, v := range proc.BuildServerOffEnv {
		env = append(env, v.Name+"="+v.Value)
	}
	return env
}
