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
)

// gateEnv returns the environment a gate call's children start from.
// It is base without the strand name, this process's trace id and an inherited prebuilt `lym`,
// followed by the variables of hubEnv.
// Without the strand name a test driving `lym fabric` never meets a role guard that reads it.
// The trace id is new at every run, and it would change the test cache key of every package that reads it.
// A variable of hubEnv replaces an inherited one of the same name.
// The build-server switches replace a variable of the same name from base or hubEnv.
func gateEnv(base []string, hubEnv envconfig.Config) []string {
	env := slices.DeleteFunc(slices.Clone(base), func(entry string) bool {
		return strings.HasPrefix(entry, agentname.StrandNameEnv+"=") || strings.HasPrefix(entry, logger.TraceIDEnv+"=")
	})
	env = append(gateslot.StripPrebuilt(env), hubEnv.Entries()...)
	return withBuildServerOff(env)
}

// withBuildServerOff returns env with every build-server switch set to its value,
// replacing any inherited value of the same name.
func withBuildServerOff(env []string) []string {
	env = slices.DeleteFunc(env, func(entry string) bool {
		return slices.ContainsFunc(proc.BuildServerOffEnv, func(v proc.EnvVar) bool { return strings.HasPrefix(entry, v.Name+"=") })
	})
	for _, v := range proc.BuildServerOffEnv {
		env = append(env, v.Name+"="+v.Value)
	}
	return env
}
