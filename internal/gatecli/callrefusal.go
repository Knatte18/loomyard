// callrefusal.go holds the refusals of a `lym gate test` call whose flags do not go together,
// or whose --gate key the config cannot run.

package gatecli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// flagShapeRefusal returns the refusal for a malformed combination of flags, or "" when the call is well-formed.
// It needs neither a config nor a hub.
func flagShapeRefusal(request testRequest) string {
	if request.copies < 0 {
		return fmt.Sprintf("gate test: --copies %d names no count; way forward: pass 1 or more copies, or drop --copies, then re-run the same command", request.copies)
	}
	if request.copies > 0 && request.gate == "" {
		return "gate test: --copies runs the copies of one gate key's tier; way forward: name the gate key with --gate, then re-run the same command"
	}
	if request.copies > 0 && len(request.targets) == 0 {
		return "gate test: --copies runs the same explicit targets in every copy; way forward: name the packages to run as targets, then re-run the same command"
	}
	if request.diff && request.gate == "" {
		return fmt.Sprintf("gate test: --%s runs a --gate key of scope all over the diff scope, and the call names no key; way forward: name a key of scope all with --gate, or drop --%s, then re-run the same command", gateslot.DiffFlag, gateslot.DiffFlag)
	}
	if request.tier0Base != "" && request.gate == "" {
		return fmt.Sprintf("gate test: --%s runs tier0 of a --gate key of scope all over the diff from a revision, and the call names no key; way forward: name a key of scope all with --gate, or drop --%s, then re-run the same command", gateslot.Tier0BaseFlag, gateslot.Tier0BaseFlag)
	}
	if request.tier0Base != "" && request.diff {
		return fmt.Sprintf("gate test: --%s and --%s each narrow a key of scope all, and a call takes one; way forward: keep one of --%s and --%s, then re-run the same command", gateslot.DiffFlag, gateslot.Tier0BaseFlag, gateslot.DiffFlag, gateslot.Tier0BaseFlag)
	}
	if request.guardsOnly && request.gate == "" {
		return fmt.Sprintf("gate test: --%s runs the guard tests alone under a --gate key, and the call names no key; way forward: name the key with --gate, or drop --%s, then re-run the same command", gateslot.GuardsOnlyFlag, gateslot.GuardsOnlyFlag)
	}
	if request.guardsOnly && request.diff {
		return fmt.Sprintf("gate test: --%s runs no listed tier, so --%s has none to narrow; way forward: keep one of --%s and --%s, then re-run the same command", gateslot.GuardsOnlyFlag, gateslot.DiffFlag, gateslot.GuardsOnlyFlag, gateslot.DiffFlag)
	}
	if request.tags != "" {
		return fmt.Sprintf("gate test: --tags %q is refused, since a tier's own command sets its build tags; way forward: name the tier that compiles them with --tier, for example --tier 1, and re-run the same command", request.tags)
	}
	if request.gate != "" {
		for _, other := range []struct {
			flag  string
			given bool
		}{{"--tier", len(request.tiers) > 0}, {"--upto", request.uptoGiven}, {"--all", request.all}, {"--base", request.base != ""}} {
			if other.given {
				return fmt.Sprintf("gate test: --gate %q takes its tiers and scope from gate.yaml, so it goes with none of --tier, --upto, --all and --base; way forward: drop %s, then re-run the same command", request.gate, other.flag)
			}
		}
	}
	if request.uptoGiven && request.upto < 0 {
		return fmt.Sprintf("gate test: --upto %d names no tier; way forward: pass the highest tier number to run, 0 or more, then re-run the same command", request.upto)
	}
	forms := 0
	for _, given := range []bool{len(request.targets) > 0, request.all, request.base != "", len(request.cards) > 0, request.guardsOnly} {
		if given {
			forms++
		}
	}
	if request.dir != "" && len(request.targets) == 0 {
		return "gate test: -C goes with explicit targets only; way forward: name the packages to run after -C, or drop -C and let the tier's own dir apply, then re-run the same command"
	}
	if forms > 1 {
		return fmt.Sprintf("gate test: explicit targets, --all, --base, --card and --%s are each one scope form, and a call takes one; way forward: keep one scope form, then re-run the same command", gateslot.GuardsOnlyFlag)
	}
	if request.mainPackages && len(request.cards) == 0 {
		return fmt.Sprintf("gate test: --%s adds to a --card scope, and the call names no card; way forward: pass --card <id> once per card, or drop --%s, then re-run the same command", gateslot.MainPackagesFlag, gateslot.MainPackagesFlag)
	}
	if request.host != "" && !slices.Contains(beamsetting.GateHostValues(), request.host) {
		return fmt.Sprintf("gate test: --%s %q names no host; way forward: pass one of %s, or drop --%s so %s decides, then re-run the same command",
			hostFlag, request.host, strings.Join(beamsetting.GateHostValues(), ", "), hostFlag, gateHostKeyName())
	}
	return ""
}

// gateKeyRefusal returns the refusal for a --gate key the config cannot run, or "" for a runnable key or none.
// An unknown key, an empty tier list and an undeclared tier carry the config's own way forward.
// A key of scope card with no --card, no explicit targets and no --guards-only is refused, and the refusal names the key.
// So is --guards-only beside a key of scope marked, which runs the tests marked for it and no guard test.
// So is --copies beside a key of scope marked, whose tests run only in the guard step, which runs no copies.
func gateKeyRefusal(cfg gateslot.Config, request testRequest) string {
	if request.gate == "" {
		return ""
	}
	key, err := cfg.Gate(request.gate)
	if err != nil {
		return fmt.Sprintf("gate test: %v", err)
	}
	if key.Scope == scopeCard && len(request.cards) == 0 && len(request.targets) == 0 && !request.guardsOnly {
		return fmt.Sprintf("gate test: --gate %q has scope card, which runs the packages of the cards named; way forward: pass --card <id> once per card, then re-run the same command", request.gate)
	}
	if request.guardsOnly && key.Scope == gateslot.ScopeMarked {
		return fmt.Sprintf("gate test: --%s runs the guard tests alone, and --gate %q has scope marked, which runs the tests marked for it instead; way forward: drop --%s, or name a key of another scope, then re-run the same command", gateslot.GuardsOnlyFlag, request.gate, gateslot.GuardsOnlyFlag)
	}
	if request.diff && key.Scope != scopeAll {
		return fmt.Sprintf("gate test: --%s runs a key of scope all over the diff scope, and --gate %q has scope %s; way forward: drop --%s, or name a key of scope all, then re-run the same command", gateslot.DiffFlag, request.gate, key.Scope, gateslot.DiffFlag)
	}
	if request.tier0Base != "" && key.Scope != scopeAll {
		return fmt.Sprintf("gate test: --%s runs tier0 of a key of scope all over the diff from a revision, and --gate %q has scope %s; way forward: drop --%s, or name a key of scope all, then re-run the same command", gateslot.Tier0BaseFlag, request.gate, key.Scope, gateslot.Tier0BaseFlag)
	}
	if request.copies > 0 && key.Scope == gateslot.ScopeMarked {
		return fmt.Sprintf("gate test: --copies runs copies of a listed tier's run, and --gate %q has scope marked, whose tests run only in the guard step, which runs no copies; way forward: drop --copies, or name a key of scope diff, own or all, then re-run the same command", request.gate)
	}
	if request.copies > 0 && (len(key.Tiers) > 1 || slices.ContainsFunc(key.Tiers, cfg.BillsTier)) {
		return fmt.Sprintf("gate test: --copies runs one tier that is not billed, and --gate %q names tiers %v; way forward: set the key to one tier that is not billed with lym config gate --set from the prime%s", request.gate, key.Tiers, roleClause)
	}
	return ""
}
