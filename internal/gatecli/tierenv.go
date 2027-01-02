// tierenv.go builds the environment a tier's command gets, its test cache flag included.
// It also names the variables that the tier sets to another value than the calling session.

package gatecli

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// tierCommandEnv returns the environment the tier's own command of run gets, on this machine or the farm:
// env, then the tier's own env, with a GOFLAGS that opens with the tier's test cache flag.
// A tier without `gate.tiers.<tier>.test_cache` keeps no test result cache, nor does a run that must start its tests;
// any other run keeps the results under an entry of the tier's own.
func tierCommandEnv(run tierRun, env []string, request testRequest) []string {
	return numberedTierEnv(run.number, run.tier, env, request)
}

// numberedTierEnv returns env, then the own env of tier number.
// Its GOFLAGS opens with the tier's test cache flag.
// A run that must start its tests gets the flag that keeps no cache.
func numberedTierEnv(number int, tier gateslot.Tier, env []string, request testRequest) []string {
	if mustStartTests(number, tier, request) {
		tier.TestCache = false
	}
	return gateslot.TierEnv(slices.Concat(env, renderTierEnv(tier)), number, tier)
}

// mustStartTests reports whether a run of tier number in a call of request starts every test.
// It does so whatever the tier's test_cache says.
func mustStartTests(number int, tier gateslot.Tier, request testRequest) bool {
	return gatecore.StartsTests(gatecore.StartFacts{RunsLive: request.runsLive, Tier: tierDeclaration(number, tier)})
}

// tierDeclaration returns what tier number declares that decides whether its runs start their tests or reuse a pass.
func tierDeclaration(number int, tier gateslot.Tier) gatecore.TierDeclaration {
	return gatecore.TierDeclaration{NoCarry: tier.NoCarry, Manual: tier.Manual, Billed: tier.Billed(number)}
}

// envOverrideLine returns the line naming each entry of tierEnv whose variable session sets to another value.
// tierEnv and session are the tier's own env entries and the environment of the session that started the call.
// A result the tier gives reflects the tier's values, so a session that measures through the gate must know them.
// The line names each variable with the tier's value only, since the session's value may be a secret the tier overrides.
// A variable the session leaves unset is not named, since the session reads no value of its own for it.
// Variable names compare without case on Windows, where the environment does.
// It returns "" when no entry differs.
func envOverrideLine(tier string, tierEnv, session []string) string {
	envName := func(name string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(name)
		}
		return name
	}
	sessionValues := make(map[string]string, len(session))
	for _, entry := range session {
		if name, value, ok := strings.Cut(entry, "="); ok {
			sessionValues[envName(name)] = value
		}
	}
	var differing []string
	for _, entry := range tierEnv {
		name, value, _ := strings.Cut(entry, "=")
		if held, set := sessionValues[envName(name)]; set && held != value {
			differing = append(differing, name+"="+value)
		}
	}
	if len(differing) == 0 {
		return ""
	}
	return fmt.Sprintf("gate test: %s runs with env values that differ from this session's environment: %s; "+
		"a result of %s reflects the tier's values, not the session's; "+
		"way forward: read the result under those values, or change tiers.%s.env with \"lym config gate\" from the prime",
		tier, strings.Join(differing, ", "), tier, tier)
}
