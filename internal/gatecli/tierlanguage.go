// tierlanguage.go splits a call's tiers by language, derives one scope per language and joins them.
// It also names the tiers whose counter reads another language's tests than their targets would be of.

package gatecli

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// hubKeptTiers returns the kept tiers of request that are of cfg's own language, in ascending order.
// Under a language view they are the tiers whose shares that language's scope kind derives.
// A listed tier the config does not declare is among them.
func hubKeptTiers(cfg gateslot.Config, request testRequest) []int {
	return hubTiersAmong(cfg, keptTiers(cfg, request))
}

// hubTiersAmong returns numbers without the tiers cfg declares in another language than its own.
func hubTiersAmong(cfg gateslot.Config, numbers []int) []int {
	return slices.DeleteFunc(slices.Clone(numbers), func(number int) bool { return isOtherLanguageTier(cfg, number) })
}

// isOtherLanguageTier reports whether cfg declares the tier numbered number in another language than its own.
func isOtherLanguageTier(cfg gateslot.Config, number int) bool {
	tier, err := cfg.Tier(number)
	return err == nil && !cfg.OfViewedLanguage(tier)
}

// lowestHubTier returns the lowest declared tier of cfg's own language, and whether there is one.
func lowestHubTier(cfg gateslot.Config) (gateslot.Tier, bool) {
	for _, number := range cfg.TierNumbers() {
		if tier, err := cfg.Tier(number); err == nil && cfg.OfViewedLanguage(tier) {
			return tier, true
		}
	}
	return gateslot.Tier{}, false
}

// hubModuleTier returns the tier whose directory is the module a call's scope and guard step read.
// It is tier0, or the lowest tier of cfg's own language when tier0 is of another one and such a tier exists.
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

// pathRules returns which changed files of the worktree at root count for no tier of cfg's own language.
func pathRules(cfg gateslot.Config, root string) impactset.PathRules {
	rules := scopeAllPathRules(cfg, root)
	rules.Foreign = func(rel string) bool { return cfg.OtherLanguageFile(cfg.Scoper, rel) }
	return rules
}

// scopeAllPathRules returns which changed files of the worktree at root count for no tier a key of scope all narrows.
// Those are the inert ones alone, so a source file of another language counts.
func scopeAllPathRules(cfg gateslot.Config, root string) impactset.PathRules {
	inert := inertIn(cfg, root)
	return impactset.PathRules{
		Inert:      inert,
		ReadByTest: func(rel string) bool { return cfg.Inert(rel) && !inert(rel) },
	}
}

// languageShares is the scope derived for the tiers of one language.
type languageShares struct {
	tiers []int
	sc    scope
	// goExtras means the language takes Go's extras, so the scope may plan a guard step.
	goExtras bool
}

// deriveTierShares returns the scope of a computed, --base or --card call.
// Each language of the hub derives the shares of its own kept tiers, through its own scope kind.
// A language with no kept tier derives nothing, so a call that keeps no Go tier plans no guard step.
// A --card call reads its cards, and so checks their ids, unless every kept tier's row runs --card as the diff scope.
// A tier whose counter belongs to another language than its targets would be of gets the share miscountedScope gives it.
func deriveTierShares(ctx context.Context, call scopeCall) (scope, error) {
	cfg, kept := call.cfg, keptTiers(call.cfg, call.request)
	if call.form == scopeCard && slices.ContainsFunc(kept, func(number int) bool { return !cfg.LanguageOf(cfg.Tiers[tierName(number)]).Gate.CardAsDiff }) {
		var err error
		if call.plan, call.cards, err = readCards(call.location, cfg.PlanDefault(), call.request.cards); err != nil {
			return scope{}, err
		}
	}
	var parts []languageShares
	for _, name := range cfg.HubLanguages() {
		own := call
		own.cfg = cfg.ViewOf(name)
		tiers := hubKeptTiers(own.cfg, call.request)
		if len(tiers) == 0 {
			continue
		}
		if call.form == scopeCard && own.cfg.Language().Gate.CardAsDiff {
			printLine(call.request.stderr, fmt.Sprintf("gate test: the %s scoper derives no scope from plan cards, so --card runs the diff scope", name))
			own.form, own.request.cards = scopeComputed, nil
		}
		sc, err := scopeKindOf(own.cfg).derive(ctx, own)
		if err != nil {
			return scope{}, err
		}
		parts = append(parts, languageShares{tiers: tiers, sc: sc, goExtras: own.cfg.TakesGoExtras(own.cfg.Tiers[tierName(tiers[0])])})
	}
	if miscounted := slices.DeleteFunc(kept, func(number int) bool { return !cfg.CountsAnotherLanguage(cfg.Tiers[tierName(number)]) }); len(miscounted) > 0 {
		parts = append(parts, languageShares{tiers: miscounted, sc: miscountedScope(ctx, call, miscounted)})
	}
	sc := joinShares(call.form, parts)
	if call.form == scopeCard {
		sc = withCardInputTiers(call, sc)
	}
	return sc, nil
}

// miscountedScope returns the scope of numbers, tiers that name no scoper and count another language's tests.
// Targets of the hub's one language would select none of their tests, so each runs whole and is named on stderr.
// A tier whose computed or --base diff changes only inert files runs nothing.
func miscountedScope(ctx context.Context, call scopeCall, numbers []int) scope {
	for _, number := range numbers {
		tier := call.cfg.Tiers[tierName(number)]
		language := call.cfg.TestedLanguage(tier)
		printLine(call.request.stderr, fmt.Sprintf("gate test: %s takes no targets of the %s row, since its counter %s reads tests of the %s row; way forward: list %s in %s and set %s to %s, so its scope is derived too",
			tierName(number), call.cfg.Scoper, tier.Counter, language, language, gateslot.LanguagesKeyName(), tierKeyName(tierName(number), scoperKey), language))
	}
	if call.form == scopeCard {
		return scope{form: call.form, whole: true}
	}
	return noneScope(ctx, call, numbers, inertIn(call.cfg, call.root))
}

// joinShares returns one scope of the call form form that gives every tier of parts its own language's share.
// Everything beside the shares, such as the guard step, comes from the part that takes Go's extras.
// The scope of a single part is returned as it is, and a call with no part is whole.
func joinShares(form string, parts []languageShares) scope {
	if len(parts) == 0 {
		return scope{form: form, whole: true}
	}
	joined := parts[max(slices.IndexFunc(parts, func(part languageShares) bool { return part.goExtras }), 0)].sc
	if len(parts) == 1 {
		return joined
	}
	shares := maps.Clone(joined.tiers)
	if shares == nil {
		shares = map[int]tierScope{}
	}
	allWhole := joined.whole
	for _, part := range parts {
		for _, number := range part.tiers {
			own := part.sc.forTier(number)
			shares[number] = tierScope{whole: own.whole, modules: own.modules, noTests: own.noTests, unselected: own.unselected, skip: own.skip}
			allWhole = allWhole && own.whole
		}
	}
	if !allWhole {
		joined.tiers = shares
	}
	return joined
}

// withCardInputTiers returns sc with each kept tier whole whose declared further inputs the cards of call name.
// A target that names a symbol counts for every file of its package directory.
// A target may have files that are unknown.
// Such a target makes every tier with further inputs whole, bar those of the plan's own row.
// Each such tier is named on stderr.
func withCardInputTiers(call scopeCall, sc scope) scope {
	files, unknown := cardTargetFiles(call)
	shares := maps.Clone(sc.tiers)
	inert := inertIn(call.cfg, call.root)
	for _, number := range keptTiers(call.cfg, call.request) {
		tier := call.cfg.Tiers[tierName(number)]
		if touched, ok := call.cfg.InputChange(tier, files, inert); ok {
			printLine(call.request.stderr, inputLine(number, touched))
		} else if unknown != "" && len(tier.InputPaths) > 0 && call.cfg.LanguageOf(tier).Name != planLanguageName(call.plan) {
			printLine(call.request.stderr, fmt.Sprintf("gate test: %s runs whole, since the file of the card target %s is unknown and %s names further inputs",
				tierName(number), unknown, tierKeyName(tierName(number), tierInputPathsLeaf)))
		} else {
			continue
		}
		if shares == nil {
			shares = map[int]tierScope{}
		}
		shares[number] = tierScope{whole: true}
	}
	sc.tiers = shares
	return sc
}

// cardTargetFiles returns the worktree-relative files the targets of call's cards may lie in.
// A target that names no file counts for every regular file directly in its directory.
// unknown is a target that has no directory, or one that cannot be read, and is empty when there is none.
// A C# or Python symbol has no directory.
func cardTargetFiles(call scopeCall) (files []string, unknown string) {
	for _, card := range call.cards {
		for _, group := range card.TargetGroups {
			for _, ref := range group.Refs {
				if file, ok := planparser.RefFile(call.plan, ref); ok {
					files = append(files, file)
					continue
				}
				dir, _, ok := planparser.RefScope(call.plan, ref)
				if !ok {
					unknown = ref
					continue
				}
				full := filepath.Join(call.root, filepath.FromSlash(dir))
				// A file with no extension is spelled as a unit, so its scope is the file itself.
				if info, err := os.Stat(full); err == nil && !info.IsDir() {
					files = append(files, dir)
					continue
				}
				entries, err := os.ReadDir(full)
				if err != nil {
					unknown = ref
					continue
				}
				for _, entry := range entries {
					if entry.Type().IsRegular() {
						files = append(files, path.Join(dir, entry.Name()))
					}
				}
			}
		}
	}
	return files, unknown
}

// inputLine returns the line saying that tier number runs whole, since the change touches its declared input touched.
func inputLine(number int, touched string) string {
	return fmt.Sprintf("gate test: %s runs whole, since the change touches %s, which %s matches", tierName(number), touched, tierKeyName(tierName(number), tierInputPathsLeaf))
}

// languageClosingLines returns the closing lines of each of the hub's languages for a call of request over sc.
// planned are the runs the call was to make, and reached those of them it got to.
func languageClosingLines(cfg gateslot.Config, request testRequest, planned, reached []tierRun, sc scope) []string {
	var lines []string
	for _, name := range cfg.HubLanguages() {
		view := cfg.ViewOf(name)
		if closingLines := scopeKindOf(view).closingLines; closingLines != nil {
			lines = append(lines, closingLines(view, request.root, planned, sc)...)
		}
		lines = append(lines, unreachedTestLines(view, request, reached, sc)...)
	}
	return lines
}

// withoutGoExtras returns share as a tier whose row takes no Go extras runs it.
// It names no watched test and no nested Go module.
func withoutGoExtras(share scope) scope {
	share.skip, share.skipPackages, share.nested = nil, nil, nil
	return share
}

// readsGoTests reports whether run's target packages' Go test files are read, under a request that has them read.
func (run tierRun) readsGoTests(request testRequest) bool {
	return !run.noGoExtras && !request.tierTestsUnread
}

// getsGoNotices reports whether run gets the lines about Go that request asks for.
func (run tierRun) getsGoNotices(request testRequest) bool {
	return !run.noGoExtras && request.goNotices
}

// unrunGuardsLine returns the line that names the guard tests of tier number in the directories dirs as left unrun.
// The tier runs tests of the row named language, so its command cannot run a Go test.
func unrunGuardsLine(number int, language string, dirs []string) string {
	return fmt.Sprintf("gate test: the guard and marked tests of %s in %s do not run, since that tier is of the %s row; way forward: mark them for the number of a Go tier",
		tierName(number), strings.Join(dirs, ", "), language)
}
