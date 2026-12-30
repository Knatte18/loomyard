// tmuxtier.go holds the rule that a run agent's call never starts every tmux test of its scope.
// It also reads from a call's flags and words which tiers and packages it runs.

package gatecli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// tmuxTierRefusal returns the refusal for a run agent's call that would start every tmux test of its scope.
// It returns "" for any other call, an orch's included, and for every call on a hub that names no tmux tier.
// A call that runs a tmux tier and names no package is refused.
// So is one of a gate key that lists the tier, when its targets widen it past the packages it names.
// The key's own scope is not refused, nor is a key of scope marked, whose targets only narrow the marked tests.
// A call that asks for the farm is refused too:
// tests a passing farm run skipped for what the farm lacks still run on this machine.
// The refusal names the parent as the way to a whole run of the tier,
// so an agent that needs one hands it on instead of stalling.
func tmuxTierRefusal(cfg gateslot.Config, request testRequest) string {
	if !request.runAgent || request.orch || namesPackage(request) {
		return ""
	}
	key := cfg.Gates[request.gate]
	keyTakesTargets := len(request.targets) > 0 && key.Scope != gateslot.ScopeMarked
	numbers := cfg.TierNumbers()
	at := slices.IndexFunc(numbers, func(number int) bool {
		return cfg.Tiers[tierName(number)].Tmux && (startsTier(cfg, request, number) || keyTakesTargets && slices.Contains(key.Tiers, number))
	})
	if at < 0 {
		return ""
	}
	return fmt.Sprintf("gate test: a run agent's call of tier%d, the tmux tier, names no package or holds a wildcard, so it would start every tmux test of its scope, and a run agent's call of this form is refused on this machine and the farm alike; way forward: run one test with lym gate test --tier %d <the package that holds the test> -- <a filter selecting one test>, and when a whole run of the tier is needed, ask your parent for it", numbers[at], numbers[at])
}

// startsTier reports whether the call runs tier number of cfg's hub.
// An --upto range passes over a manual tier.
func startsTier(cfg gateslot.Config, request testRequest, number int) bool {
	return slices.Contains(request.tiers, number) || (runsTier(request, number) && !cfg.Tiers[tierName(number)].Manual)
}

// runsTier reports whether the call's flags list tier number, through --tier or an --upto range that reaches it.
func runsTier(request testRequest, number int) bool {
	return slices.Contains(request.tiers, number) || (request.uptoGiven && request.upto >= number)
}

// namesPackage reports whether the call has explicit targets and no wildcard among them or its args' leading words.
func namesPackage(request testRequest) bool {
	return len(request.targets) > 0 && !slices.ContainsFunc(slices.Concat(request.targets, leadingWords(request.args)), isWildcardTarget)
}

// isWildcardTarget reports whether target stands for many packages:
// a pattern such as ./..., or the go command's `all` or `work`.
func isWildcardTarget(target string) bool {
	return target == "all" || target == "work" || strings.Contains(target, "...")
}

// leadingWords returns the words of args before the first one that opens with a dash.
// The go command reads them as further packages when they stand right after its packages.
func leadingWords(args []string) []string {
	if at := slices.IndexFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "-") }); at >= 0 {
		return args[:at]
	}
	return args
}
