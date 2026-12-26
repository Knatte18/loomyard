// tierlanguage.go tells the tiers of the hub's own language from those of another one.
// It gives each tier of another language its share of a call's scope, which the hub's scope kind cannot derive.

package gatecli

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// hubKeptTiers returns the kept tiers of request that the hub's scope kind derives a share for, in ascending order.
// They are the tiers of the hub's own language.
// A listed tier the config does not declare is among them.
func hubKeptTiers(cfg gateslot.Config, request testRequest) []int {
	return hubTiersAmong(cfg, keptTiers(cfg, request))
}

// hubTiersAmong returns numbers without the tiers cfg declares in another language than the hub's.
func hubTiersAmong(cfg gateslot.Config, numbers []int) []int {
	return slices.DeleteFunc(slices.Clone(numbers), func(number int) bool { return isOtherLanguageTier(cfg, number) })
}

// isOtherLanguageTier reports whether cfg declares the tier numbered number in another language than the hub's.
func isOtherLanguageTier(cfg gateslot.Config, number int) bool {
	tier, err := cfg.Tier(number)
	return err == nil && !cfg.OfHubLanguage(tier)
}

// lowestHubTier returns the lowest declared tier of the hub's own language, and whether there is one.
func lowestHubTier(cfg gateslot.Config) (gateslot.Tier, bool) {
	for _, number := range cfg.TierNumbers() {
		if tier, err := cfg.Tier(number); err == nil && cfg.OfHubLanguage(tier) {
			return tier, true
		}
	}
	return gateslot.Tier{}, false
}

// hubModuleTier returns the tier whose directory is the module a call's scope and guard step read.
// It is tier0, or the lowest tier of the hub's language when tier0 is of another one and such a tier exists.
// Its error is that of a hub that declares no tier0.
func hubModuleTier(cfg gateslot.Config) (gateslot.Tier, error) {
	tier0, err := cfg.Tier(0)
	if err != nil {
		return gateslot.Tier{}, fmt.Errorf("gate test: %w", err)
	}
	if lowest, found := lowestHubTier(cfg); found {
		return lowest, nil
	}
	return tier0, nil
}

// deriveTierShares returns the scope of a computed, --base or --card call.
// The hub's scope kind derives the shares of the kept tiers of the hub's language.
// A call that keeps no such tier derives nothing and plans no guard step, but still checks the ids of its cards.
// Each kept tier of another language gets the share withOtherLanguageTiers gives it.
func deriveTierShares(ctx context.Context, call scopeCall) (scope, error) {
	sc := scope{form: call.form, whole: true}
	var err error
	switch {
	case len(hubKeptTiers(call.cfg, call.request)) > 0:
		sc, err = scopeKindOf(call.cfg).derive(ctx, call)
	case call.form == scopeCard:
		_, _, err = readCards(call.location, call.request.cards)
	}
	if err != nil {
		return scope{}, err
	}
	return withOtherLanguageTiers(ctx, call, sc), nil
}

// withOtherLanguageTiers returns sc with a share for each kept tier of another language than the hub's.
// Such a tier runs whole.
// It runs nothing when its computed or --base diff changes only files gate.inert_paths matches.
func withOtherLanguageTiers(ctx context.Context, call scopeCall, sc scope) scope {
	others := slices.DeleteFunc(keptTiers(call.cfg, call.request), func(number int) bool { return !isOtherLanguageTier(call.cfg, number) })
	if len(others) == 0 {
		return sc
	}
	shares := scope{whole: true}
	if call.form != scopeCard && len(call.cfg.InertPaths) > 0 {
		shares = noneScope(ctx, call.cfg, call.location, call.root, call.request, call.form, call.green, others)
	}
	if sc.whole && shares.whole {
		return sc
	}
	tiers := maps.Clone(sc.tiers)
	if tiers == nil {
		tiers = map[int]tierScope{}
	}
	for _, number := range others {
		tiers[number] = tierScope{whole: shares.forTier(number).whole}
	}
	sc.tiers = tiers
	return sc
}

// withoutHubExtras returns share as a tier of another language than the hub's runs it.
// It names no watched test, no nested Go module and no missing code, which are all of the hub's language.
func withoutHubExtras(share scope) scope {
	share.skip, share.nested, share.unrunNested, share.noCode = nil, nil, nil, false
	return share
}

// readsGoTests reports whether run's target packages' Go test files are read, under a request of the hub's scope kind.
func (run tierRun) readsGoTests(request testRequest) bool {
	return !run.otherLanguage && !request.tierTestsUnread
}

// getsGoNotices reports whether run gets the lines about Go that request asks for.
func (run tierRun) getsGoNotices(request testRequest) bool {
	return !run.otherLanguage && request.goNotices
}

// unrunGuardsLine returns the line that names the guard tests of tier number in the directories dirs as left unrun.
// The tier is of the row named language, so its command cannot run a test of the hub's language.
func unrunGuardsLine(number int, language string, dirs []string) string {
	return fmt.Sprintf("gate test: the guard and marked tests of %s in %s do not run, since that tier is of the %s row, not the hub's; way forward: mark them for the number of a tier of the hub's language",
		tierName(number), strings.Join(dirs, ", "), language)
}
