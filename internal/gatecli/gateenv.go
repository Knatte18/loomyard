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
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// gateEnv returns the environment a gate call's children start from.
// It is base without the strand name, this process's trace id and an inherited prebuilt `lym`,
// followed by the variables of hubEnv.
// It lacks the mark of a call lym starts itself and that of a call from a tent,
// so a gate that a test starts is taken for neither.
// Its PATH lacks the entries an agent session put there for itself.
// Without the strand name a test driving `lym fabric` never meets a role guard that reads it.
// The trace id is new at every run, and it would change the test cache key of every package that reads it.
// A variable of hubEnv replaces an inherited one of the same name.
// The .NET switches replace a variable of the same name from base or hubEnv.
func gateEnv(base []string, hubEnv envconfig.Config) []string {
	env := slices.DeleteFunc(shuttleengines.WithoutSessionPath(base), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == agentname.StrandNameEnv || name == agentname.DoorEnv || name == logger.TraceIDEnv || name == gateslot.OwnCallEnv
	})
	env = append(gateslot.StripPrebuilt(env), hubEnv.Entries()...)
	return withDotnetSwitches(env)
}

// dotnetSwitches are the variables every .NET build and test a gate call starts gets.
// They are the build-server switches, the switch of the SDK's background workload update check and its output language.
// That check is off, since it is the likely cause of an internal CLR error that aborts `dotnet`.
// The SDK reads its switch as a boolean word and ignores `1`.
// The output is English whatever the machine's locale, since the counts and errors are read from its words.
var dotnetSwitches = append(slices.Clone(proc.BuildServerOffEnv),
	proc.EnvVar{Name: "DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE", Value: "true"},
	proc.EnvVar{Name: "DOTNET_CLI_UI_LANGUAGE", Value: "en"})

// withDotnetSwitches returns env with every .NET switch set to its value,
// replacing any inherited value of the same name.
func withDotnetSwitches(env []string) []string {
	env = slices.DeleteFunc(env, func(entry string) bool {
		return slices.ContainsFunc(dotnetSwitches, func(v proc.EnvVar) bool { return strings.HasPrefix(entry, v.Name+"=") })
	})
	for _, v := range dotnetSwitches {
		env = append(env, v.Name+"="+v.Value)
	}
	return env
}
