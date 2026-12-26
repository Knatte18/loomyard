// scopekind.go holds the gate's code behind each scope kind a language row names, one registry entry per kind.

package gatecli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/pythonimpact"
	"github.com/Knatte18/loomyard/internal/typescriptimpact"
)

// scopeCall is one computed, --base or --card call whose scope a scope kind derives.
type scopeCall struct {
	cfg      gateslot.Config
	location *lymcwd.Location
	root     string
	request  testRequest
	// form is the call's scope form;
	// scopeCard when the call names cards the kind reads.
	form string
	// green is the call's green record: the worktree's, joined in a hub by the hub record's entries for HEAD's tree;
	// nil for a dirty worktree.
	green *greenRun
}

// scopeKind is the gate's code for one scope kind.
type scopeKind struct {
	// derive returns the scope of a computed, --base or --card call;
	// a --card call's cards come from the plan.
	derive func(ctx context.Context, call scopeCall) (scope, error)
	// narrowsAllForm means a --gate key of scope all narrows the tiers it runs whole from the Go import graph:
	// tier0 under --tier0-base, and each tier that sets diff_only.
	narrowsAllForm bool
	// diffShare returns the share of the tiers that run in dir, from the diff from base to the working tree;
	// a --gate key of scope all narrows each gate.tiers.<tier>.diff_only tier through it;
	// nil for a kind that derives no such share.
	diffShare func(ctx context.Context, cfg gateslot.Config, root, dir, base string) (derivedShare, error)
	// wholeAcrossProjects means a change that diffShare finds in several test projects counts as one to a shared type.
	// That narrowing then keeps its tiers whole.
	wholeAcrossProjects bool
	// oneTargetPerInvocation means the language's test command takes one target,
	// so each explicit target of a call, and each target of a whole run, gets an invocation of its own.
	oneTargetPerInvocation bool
	// guardsWayForwardSetsScoper means a refusal of --guards names setting the scoper to go as a way forward.
	// It is set for a kind that derives no targets of its own.
	guardsWayForwardSetsScoper bool
	// vetsCardTagTiers means a --card call adds one vet run per tier whose build tag a card's files carry.
	vetsCardTagTiers bool
	// readsTierTests means a tier run reads its target packages' Go test files:
	// a command's {test_targets} keeps the packages holding a test the run executes,
	// and a tier asking for a prebuilt `lym` builds it only when a targeted package's tests may use it.
	// Without it {test_targets} takes every target and such a tier always builds the binary.
	readsTierTests bool
	// namesUnrunNestedModules means a tier run names on stderr each nested Go module it reaches and runs none of.
	namesUnrunNestedModules bool
	// closingLines returns the lines a call prints after its report of runs;
	// nil when the call prints none.
	closingLines func(cfg gateslot.Config, runs []tierRun, sc scope) []string
}

// scopeKinds holds the gate's code for each scope kind the language table declares.
var scopeKinds = map[langtable.ScopeKind]scopeKind{
	langtable.ScopeWhole:               {derive: deriveWholeScope, guardsWayForwardSetsScoper: true, namesUnrunNestedModules: true},
	langtable.ScopeGoPackages:          {derive: deriveGoPackagesScope, narrowsAllForm: true, vetsCardTagTiers: true, readsTierTests: true},
	langtable.ScopeDotnetProjects:      {derive: deriveDotnetScope, diffShare: dotnetDiffShare, wholeAcrossProjects: true, oneTargetPerInvocation: true, closingLines: unrunProjectLines},
	langtable.ScopePythonTestFiles:     importScopeKind(importDerivations{cards: pythonimpact.DeriveCards, diff: pythonimpact.DeriveDiff}),
	langtable.ScopeTypeScriptTestFiles: importScopeKind(importDerivations{cards: typescriptimpact.DeriveCards, diff: typescriptimpact.DeriveDiff}),
	langtable.ScopeRustCrates:          {derive: deriveRustScope, diffShare: rustDiffShare},
}

// importScopeKind returns the gate's code for a scope kind that narrows by import closure through derivations.
func importScopeKind(derivations importDerivations) scopeKind {
	return scopeKind{derive: deriveImportScope(derivations), diffShare: importDiffShare(derivations.diff)}
}

// scopeKindOf returns the gate's code for the scope kind of cfg's language row.
func scopeKindOf(cfg gateslot.Config) scopeKind {
	return scopeKinds[cfg.Language().Gate.Scope]
}

// tierScopeKind returns the gate's code for the scope kind of tier's own language row.
func tierScopeKind(cfg gateslot.Config, tier gateslot.Tier) scopeKind {
	return scopeKinds[cfg.LanguageOf(tier).Gate.Scope]
}

// deriveWholeScope returns a scope that runs every tier whole.
// A hub with gate.inert_paths gives the empty share to the tiers of a computed or --base group whose diff is inert-only.
// A --card call still reads its cards.
func deriveWholeScope(ctx context.Context, call scopeCall) (scope, error) {
	if call.form == scopeCard {
		if _, _, err := readCards(call.location, call.request.cards); err != nil {
			return scope{}, err
		}
		return scope{form: call.form, whole: true}, nil
	}
	if len(call.cfg.InertPaths) > 0 {
		return noneScope(ctx, call.cfg, call.location, call.root, call.request, call.form, call.green, hubKeptTiers(call.cfg, call.request)), nil
	}
	return scope{form: call.form, whole: true}, nil
}

// deriveGoPackagesScope returns the scope over the Go packages a change reaches, or a --card call's cards name.
func deriveGoPackagesScope(ctx context.Context, call scopeCall) (scope, error) {
	var cardModules []planparser.ModulePackages
	if call.form == scopeCard {
		var err error
		if cardModules, err = cardPackages(call.location, call.root, call.request.cards); err != nil {
			return scope{}, err
		}
	}
	return goPackagesScope(ctx, call.cfg, call.location, call.root, call.request, call.form, call.green, cardModules)
}

// deriveDotnetScope returns the scope over the .NET test projects and classes a change, or a --card call's cards, reach.
// A --card call whose plan seeds nothing on the hub's row runs whole and names the reason.
// An empty seed list would run no test.
func deriveDotnetScope(ctx context.Context, call scopeCall) (scope, error) {
	seeds, whole, err := cardSeeds(call)
	if err != nil {
		return scope{}, err
	}
	if whole {
		return scope{form: call.form, whole: true}, nil
	}
	return dotnetScope(ctx, call.cfg, call.location, call.root, call.request, call.form, seeds, call.green)
}

// cardSeeds returns the seeds a --card call's cards give the hub's row, and nil for a call of another form.
// whole reports that the plan seeds nothing on the hub's row, so the call runs whole;
// cardSeeds then prints that reason on the call's stderr.
func cardSeeds(call scopeCall) (seeds []planparser.Seed, whole bool, err error) {
	if call.form != scopeCard {
		return nil, false, nil
	}
	plan, cards, err := readCards(call.location, call.request.cards)
	if err != nil {
		return nil, false, err
	}
	hub := call.cfg.Language()
	seeds, seeded := planparser.CardSeeds(plan, cards, hub)
	if !seeded {
		printLine(call.request.stderr, fmt.Sprintf("gate test: the scope falls back to whole: the plan's language %q seeds no targets of the %s row from its cards", planLanguageName(plan), hub.Name))
		return nil, true, nil
	}
	return seeds, false, nil
}

// planLanguageName returns the name of the language row the plan resolves to,
// so a plan with no language names its absent-language row;
// a language that names no row is returned as written.
func planLanguageName(plan *planparser.Plan) string {
	if row, ok := plan.Row(); ok {
		return row.Name
	}
	return plan.Language
}
