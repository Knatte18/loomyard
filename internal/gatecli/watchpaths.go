// watchpaths.go gives each tier that sets gate.tiers.<tier>.watch_paths its share of a task gate's call.

package gatecli

import (
	"context"
	"maps"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// withWatchPathTiers returns sc with the share of each kept tier of request that sets gate.tiers.<tier>.watch_paths.
// A --gate call of a key of scope card, diff or own runs such a tier whole for a change that touches a matched file.
// It runs none of the tier otherwise,
// and a line on request.stderr says which.
// Under --no-carry or a tier's carry false the tier runs whole on any change.
// It runs whole too on a change to a file its gate.tiers.<tier>.input_paths names.
// The change is the diff from the merge base with the parent branch to the working tree, untracked files included,
// and a change that cannot be read runs the tier whole.
// Explicit targets, a call without --gate and a key of any other scope leave sc as it is.
func withWatchPathTiers(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, sc scope) scope {
	facts := gatecore.WatchPathsFacts{
		Gate:       request.gate,
		KeyScope:   cfg.Gates[request.gate].Scope,
		HasTargets: len(request.targets) > 0,
		KeyName:    tierKeyName("<tier>", tierWatchPathsLeaf),
	}
	watching := map[int]gateslot.Tier{}
	for _, number := range keptTiers(cfg, request) {
		if tier, err := cfg.Tier(number); err == nil && len(tier.WatchPaths) > 0 {
			watching[number] = tier
		}
	}
	if !facts.Narrows() || len(watching) == 0 {
		return sc
	}
	paths, read := taskChangePaths(ctx, location, root, request, facts.KeyName, "runs its watch_paths tiers whole")
	facts.ChangeRead = read
	tiers := maps.Clone(sc.tiers)
	if tiers == nil {
		tiers = map[int]tierScope{}
	}
	inert := inertIn(cfg, root)
	for _, number := range keptTiers(cfg, request) {
		tier, ok := watching[number]
		if !ok {
			continue
		}
		if input, isInput := cfg.InputChange(tier, paths, inert); isInput {
			printLine(request.stderr, inputLine(number, input))
			tiers[number] = tierScope{whole: true}
			continue
		}
		touched, _ := tier.WatchedChange(paths)
		facts.Tiers = append(facts.Tiers, gatecore.WatchPathsTier{Number: number, Touched: touched, NoCarry: request.noCarry || tier.NoCarry})
	}
	shares, lines := gatecore.WatchPathsShares(facts)
	printLines(request.stderr, lines)
	for number, share := range shares {
		tiers[number] = scopeShare(share)
	}
	sc.tiers = tiers
	return sc
}
