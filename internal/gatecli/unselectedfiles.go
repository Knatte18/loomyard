// unselectedfiles.go names the changed files a narrowed tier runs no test for, and the call that runs the tier whole.

package gatecli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/importimpact"
)

// changesWithoutTests returns the changed files of changes that select none of the targets of modules, in their order.
func changesWithoutTests(changes []importimpact.Change, modules []moduleTargets) []string {
	runs := map[string]bool{}
	for _, module := range modules {
		for _, target := range module.targets {
			runs[target] = true
		}
	}
	var without []string
	for _, change := range changes {
		if !slices.ContainsFunc(change.Tests, func(test string) bool { return runs[test] }) {
			without = append(without, change.File)
		}
	}
	return without
}

// unselectedFilesLine returns the stderr line that names the changed files for which tier number runs no test.
// share is the tier's scope, and invocations are those the tier makes over it.
// It is empty when every changed file selects a test, when the tier runs whole and when it has no code to test.
func unselectedFilesLine(cfg gateslot.Config, number int, request testRequest, share scope, invocations []invocation) string {
	runsWhole := slices.ContainsFunc(invocations, func(inv invocation) bool { return !inv.share })
	if len(share.unselected) == 0 || share.noCode || runsWhole {
		return ""
	}
	named, more := share.unselected, ""
	if len(named) > touchedFilesListed {
		named, more = named[:touchedFilesListed], fmt.Sprintf(" and %d more", len(named)-touchedFilesListed)
	}
	call, asksParent := wholeRunCall(cfg, number, request), ""
	// A run's agent is refused the tier's own whole run of a tmux tier and of a `tier3` that is not billed.
	if call == tierAloneCall(number) && (cfg.Tiers[tierName(number)].Tmux || oneTestCallFor(cfg, number) != "") {
		asksParent = ", a call a run's agent asks its parent for"
	}
	return fmt.Sprintf("gate test: %s runs no test for %s%s, since the scope found none that reaches the change there, so a pass says nothing about it; \"%s\" runs the tests of %s whole%s",
		tierName(number), strings.Join(named, ", "), more, call, tierName(number), asksParent)
}

// tierAloneCall returns the call that runs every test of tier number and no other tier.
func tierAloneCall(number int) string {
	return fmt.Sprintf("lym gate test --tier %d --all", number)
}

// wholeRunCall returns the call that runs every test of tier number.
// It is the landing gate's own call when that gate runs the tier whole on every change.
// Otherwise, and for a request that is that call, it is the one that runs the tier alone.
func wholeRunCall(cfg gateslot.Config, number int, request testRequest) string {
	alone := tierAloneCall(number)
	key := cfg.Gates[gateslot.FinalizeGateKey]
	if !key.RunsWhole() || request.gate == gateslot.FinalizeGateKey || len(cfg.Risk.LowPaths) > 0 {
		return alone
	}
	runsTier := slices.ContainsFunc(key.Tiers, func(listed int) bool {
		tier, err := cfg.Tier(listed)
		return err == nil && !tier.DiffOnly && (listed == number || slices.Contains(tier.Covers, number))
	})
	call, err := cfg.AgentGateCall(gateslot.FinalizeGateKey)
	if !runsTier || err != nil {
		return alone
	}
	return call
}
