// scope.go decides how a diff scope groups the listed tiers by base and which share of the tree each tier runs.
// It also decides when a risk-ranked change widens or narrows a gate key's scope.

package gatecore

import (
	"slices"
	"strconv"
	"strings"
)

// ModuleTargets holds the targets one module runs in a narrower scope.
type ModuleTargets struct {
	// Dir is the module directory relative to the worktree root, "." for the root module.
	Dir string
	// Targets are relative to Dir.
	Targets []string
}

// TierShare is what one tier runs in a diff scope that takes its base per tier.
type TierShare struct {
	// Whole means the tier runs over its all_targets.
	Whole bool
	// Modules are the tier's per-module targets; empty for the empty share.
	Modules []ModuleTargets
	// Skip names the `//lym:watch` tests the tier's diff leaves alone, sorted.
	Skip []string
}

// Derivation is what a derivation of the impacted set of one diff found.
type Derivation struct {
	// Whole means the diff cannot be narrowed to a set, and Fallback says why.
	Whole    bool
	Fallback string
	// Modules are the impacted packages per module.
	Modules []ModuleTargets
	// Skip names the watched tests inside the set that the diff leaves alone, sorted.
	Skip []string
	// Guards maps the directory of each package outside the set to its guard tests.
	Guards map[string][]GuardTest
	// LeftInside maps the directory of each package inside the set to the guard tests its runs leave out.
	LeftInside map[string][]GuardTest
}

// shareOf returns the share a derivation that did not fall back gives its tiers.
func shareOf(derived Derivation) TierShare {
	return TierShare{Modules: derived.Modules, Skip: derived.Skip}
}

// tierName returns the label of tier number.
func tierName(number int) string {
	return "tier" + strconv.Itoa(number)
}

// tierNames returns the labels of the tiers numbers, joined by commas.
func tierNames(numbers []int) string {
	names := make([]string, len(numbers))
	for i, number := range numbers {
		names[i] = tierName(number)
	}
	return strings.Join(names, ", ")
}

// derivationLine returns the line that names a diff scope derived from base for tiers.
func derivationLine(base string, tiers string) string {
	return "gate test: diff scope from " + base + " for " + tiers
}

// inertLine returns the line that names a diff from base of which no file counts for tiers.
func inertLine(base string, tiers string) string {
	return derivationLine(base, tiers) + ": every changed file is inert, of another language or of another tier's folder, so the scope is empty"
}

// fallbackLine returns the line that names why a derivation fell back to whole.
func fallbackLine(reason string) string {
	return "gate test: the scope falls back to whole: " + reason
}

// TierBase is one listed tier and the newest ancestor of HEAD the green record holds whole-green for it.
type TierBase struct {
	// Number is the tier number.
	Number int
	// Green is that ancestor's commit; empty when the tier has none.
	Green string
}

// BaseFacts are the facts that group the listed tiers by base.
type BaseFacts struct {
	// ExplicitBase is the base a --base call gives every tier; empty for the computed form.
	ExplicitBase string
	// Tiers are the listed tiers that no other listed tier covers, in ascending order.
	Tiers []TierBase
	// Parent is the merge base of HEAD with the parent branch.
	Parent string
	// ParentKnown means Parent was read; it is false for no parent branch and for a merge base that cannot be read.
	ParentKnown bool
}

// BaseGroup is the tiers of a call that diff from one base.
type BaseGroup struct {
	// Base is the commit the diff starts from.
	Base string
	// Tiers are the tiers that diff from Base, in the order they were listed.
	Tiers []int
}

// GroupTiersByBase groups the listed tiers by the base their diff starts from, in the order each base first appears.
// The second result holds the tiers with no base, which run whole.
// An explicit base gives every tier its one base.
// Otherwise a tier's base is its green ancestor, and failing that the parent merge base.
// A call that lists no tier makes one group of the parent merge base with no tier, when that base is known.
func GroupTiersByBase(facts BaseFacts) (groups []BaseGroup, wholeTiers []int) {
	if facts.ExplicitBase != "" {
		numbers := make([]int, len(facts.Tiers))
		for i, tier := range facts.Tiers {
			numbers[i] = tier.Number
		}
		return []BaseGroup{{Base: facts.ExplicitBase, Tiers: numbers}}, nil
	}
	if len(facts.Tiers) == 0 {
		if facts.ParentKnown {
			groups = append(groups, BaseGroup{Base: facts.Parent})
		}
		return groups, nil
	}
	for _, tier := range facts.Tiers {
		base := tier.Green
		if base == "" {
			if !facts.ParentKnown {
				wholeTiers = append(wholeTiers, tier.Number)
				continue
			}
			base = facts.Parent
		}
		if index := slices.IndexFunc(groups, func(group BaseGroup) bool { return group.Base == base }); index >= 0 {
			groups[index].Tiers = append(groups[index].Tiers, tier.Number)
		} else {
			groups = append(groups, BaseGroup{Base: base, Tiers: []int{tier.Number}})
		}
	}
	return groups, wholeTiers
}

// BaseVerdict is one base group and whether no file of its diff counts for its tiers.
type BaseVerdict struct {
	// Base is the commit the group's diff starts from.
	Base string
	// Tiers are the tiers of the group.
	Tiers []int
	// InertOnly means every changed file of the diff is inert for the tiers:
	// it matches the hub's inert paths, or is source of another language.
	InertOnly bool
}

// NoneScopeResult is the scope of a computed or --base call under a scoper that derives no targets.
type NoneScopeResult struct {
	// Narrowed means some group is inert-only; without it the scope is whole and Shares is nil.
	Narrowed bool
	// Shares maps each tier to its share: the empty share for an inert-only group, whole for every other tier.
	Shares map[int]TierShare
	// Lines are the lines the call prints, one per inert-only group.
	Lines []string
}

// NoneScopeShares returns the shares of a call under a scoper that derives no targets.
// The tiers of an inert-only group get the empty share, and every other tier runs whole.
func NoneScopeShares(groups []BaseVerdict, wholeTiers []int) NoneScopeResult {
	result := NoneScopeResult{Shares: map[int]TierShare{}}
	for _, group := range groups {
		share := TierShare{Whole: true}
		if group.InertOnly {
			result.Lines = append(result.Lines, inertLine(group.Base, tierNames(group.Tiers)))
			share = TierShare{}
			result.Narrowed = true
		}
		for _, number := range group.Tiers {
			result.Shares[number] = share
		}
	}
	if !result.Narrowed {
		result.Shares = nil
		return result
	}
	for _, number := range wholeTiers {
		result.Shares[number] = TierShare{Whole: true}
	}
	return result
}

// AllScopeFacts are the facts that decide whether a --all call of a gate key runs nothing.
type AllScopeFacts struct {
	// Gate is the call's --gate key; empty for no key.
	Gate string
	// InertConfigured means the hub sets gate.inert_paths.
	InertConfigured bool
	// ParentError is why the merge base with the parent branch cannot be read; empty when it can.
	ParentError string
	// ParentKnown means the worktree names a parent branch, and Base is its merge base.
	ParentKnown bool
	// Base is the merge base with the parent branch.
	Base string
	// AllInert means every file changed since Base matches the inert paths.
	AllInert bool
}

// AllScopeDecision is the decision on whether a --all call's scope runs any tier.
type AllScopeDecision struct {
	// Empty means the scope runs no tier.
	Empty bool
	// Line is the line the call prints; empty for none.
	Line string
}

// AllScopeChecksDiff reports whether a --all call reads the diff from the merge base to find an inert-only change.
// Only a call of a gate key on a hub with inert paths does.
func AllScopeChecksDiff(gate string, inertConfigured bool) bool {
	return gate != "" && inertConfigured
}

// DecideAllScope decides whether the scope of a --gate key of scope all is empty rather than whole.
// It is empty when the diff from the parent merge base changes inert files alone.
// A worktree with no parent branch, an unreadable merge base and an explicit --all stay whole.
func DecideAllScope(facts AllScopeFacts) AllScopeDecision {
	switch {
	case !AllScopeChecksDiff(facts.Gate, facts.InertConfigured):
		return AllScopeDecision{}
	case facts.ParentError != "":
		return AllScopeDecision{Line: "gate test: the scope of --gate \"" + facts.Gate +
			"\" stays whole: cannot read the merge base with the parent branch: " + facts.ParentError}
	case !facts.ParentKnown || !facts.AllInert:
		return AllScopeDecision{}
	}
	return AllScopeDecision{Empty: true, Line: "gate test: scope all of --gate \"" + facts.Gate +
		"\": every file changed since " + facts.Base + " is inert, so the scope is empty"}
}

// Tier0BaseApplies reports whether a --tier0-base call of a gate key of scope all narrows tier0.
// The scoper of tier0 must narrow the all form, and the kept tiers must hold tier0.
func Tier0BaseApplies(narrowsAllForm bool, keptTiers []int) bool {
	return narrowsAllForm && slices.Contains(keptTiers, 0)
}

// Tier0BaseFacts are the facts that decide tier0's share of a --tier0-base call.
type Tier0BaseFacts struct {
	// Base is the revision the diff starts from.
	Base string
	// KeptTiers are the listed tiers that no other listed tier covers.
	KeptTiers []int
	// Inert means every file changed since Base is inert.
	Inert bool
	// Derived is the derivation of the diff from Base; it is read only when Inert is false.
	Derived Derivation
}

// Tier0BaseResult is the shares of a --tier0-base call.
type Tier0BaseResult struct {
	// Whole means every tier runs whole, and Shares is nil.
	Whole bool
	// Shares maps tier0 to its narrowed or empty share and every other kept tier to whole.
	Shares map[int]TierShare
	// Lines are the lines the call prints.
	Lines []string
}

// Tier0BaseShares returns the shares of a --tier0-base call: tier0 over its diff and every other tier whole.
// An inert-only diff gives tier0 the empty share, and a derivation that falls back gives every tier the whole share.
func Tier0BaseShares(facts Tier0BaseFacts) Tier0BaseResult {
	var result Tier0BaseResult
	share := TierShare{}
	if facts.Inert {
		result.Lines = append(result.Lines, inertLine(facts.Base, tierName(0)))
	} else {
		result.Lines = append(result.Lines, derivationLine(facts.Base, tierName(0)))
		if facts.Derived.Whole {
			result.Lines = append(result.Lines, fallbackLine(facts.Derived.Fallback))
			result.Whole = true
			return result
		}
		share = shareOf(facts.Derived)
	}
	result.Shares = map[int]TierShare{0: share}
	for _, number := range facts.KeptTiers {
		if number != 0 {
			result.Shares[number] = TierShare{Whole: true}
		}
	}
	return result
}

// DiffOnlyTier is one kept tier of a call, as the diff_only narrowing sees it.
type DiffOnlyTier struct {
	// Number is the tier number.
	Number int
	// DiffOnly means the tier sets diff_only.
	DiffOnly bool
	// HoldsTargets means the tier's command takes targets.
	HoldsTargets bool
	// RunsWhole means the tier runs over its all_targets in the scope so far.
	RunsWhole bool
}

// NarrowableTiers returns the kept tiers a --gate call may narrow to the diff from the parent merge base:
// those whose command takes targets and that run whole.
// A call without --gate, a --no-carry call and a scoper that derives no share of a diff narrow none.
func NarrowableTiers(gateSet, noCarry, scoperNarrows bool, kept []DiffOnlyTier) []DiffOnlyTier {
	if !gateSet || noCarry || !scoperNarrows {
		return nil
	}
	var narrowable []DiffOnlyTier
	for _, tier := range kept {
		if tier.HoldsTargets && tier.RunsWhole {
			narrowable = append(narrowable, tier)
		}
	}
	return narrowable
}

// DiffOnlyRisk is how gate.risk ranks the task's change, and the names the lines of the narrowing to the diff cite.
type DiffOnlyRisk struct {
	// High means the change touches a path a gate.risk.high_paths pattern matches.
	High bool
	// Low means a gate.risk.low_paths pattern matches every path of the change, on a key that takes the low-risk move.
	Low bool
	// Gate is the call's --gate key.
	Gate string
	// HighKeyName, LowKeyName and DiffOnlyKeyName are the full names of the config keys the lines cite.
	HighKeyName, LowKeyName, DiffOnlyKeyName string
}

// DiffOnlyTiers returns the numbers of the narrowable tiers a --gate call narrows to the diff, and the line it prints.
// The tiers that set gate.tiers.<tier>.diff_only narrow.
// A high-risk change narrows none, and the line names the tiers with that key that it keeps whole.
// A low-risk change narrows every narrowable tier, and the line names those without that key.
// The line is empty when the ranking moves no tier.
func DiffOnlyTiers(narrowable []DiffOnlyTier, risk DiffOnlyRisk) ([]int, string) {
	var all, diffOnly, added []int
	for _, tier := range narrowable {
		all = append(all, tier.Number)
		if tier.DiffOnly {
			diffOnly = append(diffOnly, tier.Number)
		} else {
			added = append(added, tier.Number)
		}
	}
	switch {
	case risk.High && len(diffOnly) > 0:
		return nil, "gate test: the change touches a path " + risk.HighKeyName + " names, so --gate " + risk.Gate +
			" runs " + tierNames(diffOnly) + " whole although it sets " + risk.DiffOnlyKeyName
	case risk.High:
		return nil, ""
	case risk.Low && len(added) > 0:
		return all, "gate test: the change stays inside the paths " + risk.LowKeyName + " names, so --gate " + risk.Gate +
			" runs " + tierNames(added) + " over the diff from the merge base, as " + risk.DiffOnlyKeyName + " does"
	}
	return diffOnly, ""
}

// DiffOnlyParentLine returns the line that says why the diff_only tiers numbers run whole for want of a parent base.
// It returns the empty string when the parent merge base is known.
// key names the diff_only key, and parentError is why the merge base cannot be read, empty when it can.
func DiffOnlyParentLine(numbers []int, key, parentError string, parentKnown bool) string {
	prefix := "gate test: " + tierNames(numbers) + " runs whole although it sets " + key + ": "
	switch {
	case parentError != "":
		return prefix + "cannot read the merge base with the parent branch: " + parentError
	case !parentKnown:
		return prefix + "the worktree names no parent branch to diff from"
	}
	return ""
}

// DiffOnlyResult is the share of the diff_only tiers of one call.
type DiffOnlyResult struct {
	// Whole means the derivation fell back, so the tiers stay whole.
	Whole bool
	// Share is the narrowed share of the tiers; the zero share when Whole.
	Share TierShare
	// Lines are the lines the call prints.
	Lines []string
}

// DiffOnlyShare returns the share the diff_only tiers numbers take from the derivation of the diff from base.
func DiffOnlyShare(base string, numbers []int, derived Derivation) DiffOnlyResult {
	result := DiffOnlyResult{Lines: []string{derivationLine(base, tierNames(numbers))}}
	if derived.Whole {
		result.Lines = append(result.Lines, fallbackLine(derived.Fallback))
		result.Whole = true
		return result
	}
	result.Share = shareOf(derived)
	return result
}

// GroupKind is what became of one base group of a diff scope over the Go packages.
type GroupKind int

// The kinds of base group.
const (
	// GroupNarrowed is a group whose impacted set narrows its tiers.
	GroupNarrowed GroupKind = iota
	// GroupInert is a group whose diff is inert-only, so its tiers get the empty share.
	GroupInert
	// GroupWhole is a group whose derivation fell back to whole.
	GroupWhole
)

// GroupFacts are the facts that decide the share of one base group of a diff scope over the Go packages.
type GroupFacts struct {
	// Base is the commit the group's diff starts from.
	Base string
	// Tiers are the tiers of the group.
	Tiers []int
	// InertOnly means every changed file of the diff is inert; Derived is then not read.
	InertOnly bool
	// Derived is the derivation of the group's diff.
	Derived Derivation
	// Gate is the call's --gate key.
	Gate string
	// OwnScope means the call runs the changed packages and those whose tests name a changed embedded file's variable.
	// It says so once.
	OwnScope bool
	// OwnLinePending means no earlier group printed that line yet.
	OwnLinePending bool
}

// GroupOutcome is the share of one base group, and what the group adds to the scope's guard step.
type GroupOutcome struct {
	// Kind is what became of the group.
	Kind GroupKind
	// Tiers are the tiers of the group.
	Tiers []int
	// Share is the share every tier of the group takes.
	Share TierShare
	// Guards are the guard tests the group leaves to the guard step, per package directory.
	Guards map[string][]GuardTest
	// Lines are the lines the call prints.
	Lines []string
	// OwnLinePrinted means Lines holds the line a scope own call prints once.
	OwnLinePrinted bool
}

// FoldGroup returns the outcome of one base group of a diff scope over the Go packages.
func FoldGroup(facts GroupFacts) GroupOutcome {
	names := tierNames(facts.Tiers)
	if facts.InertOnly {
		return GroupOutcome{Kind: GroupInert, Tiers: facts.Tiers, Lines: []string{inertLine(facts.Base, names)}}
	}
	outcome := GroupOutcome{Tiers: facts.Tiers, Lines: []string{derivationLine(facts.Base, names)}}
	if facts.Derived.Whole {
		outcome.Kind = GroupWhole
		outcome.Share = TierShare{Whole: true}
		outcome.Lines = append(outcome.Lines, fallbackLine(facts.Derived.Fallback))
		return outcome
	}
	outcome.Kind = GroupNarrowed
	if facts.OwnScope && facts.OwnLinePending {
		outcome.OwnLinePrinted = true
		outcome.Lines = append(outcome.Lines, "gate test: --gate "+facts.Gate+
			" has scope own, so it runs the changed packages alone, with each package whose tests name a changed embedded file's variable;"+
			" a key of scope all runs the packages that depend on them")
	}
	outcome.Share = shareOf(facts.Derived)
	outcome.Guards = mergeGuards(facts.Derived.Guards, facts.Derived.LeftInside)
	return outcome
}

// GoScopeFold is the scope of a computed or --base call over the Go packages, once each group is folded.
type GoScopeFold struct {
	// Whole means every listed tier runs whole, and Shares is nil.
	Whole bool
	// Shares maps each listed tier to its share.
	Shares map[int]TierShare
	// GuardDir is the run directory of the guard step, relative to the worktree root.
	GuardDir string
	// Guards groups the guard step's tests by tier and package directory; nil when the guard step scans the module.
	Guards map[int]map[string][]string
}

// FoldGoScope joins the outcomes of every base group and the tiers with no base into one scope.
// A tier that runs whole or has the empty share leaves the guard tests outside the scope to the module scan.
// That scan runs in tier0's directory.
// Otherwise the guard step takes the merged guard tests from the worktree root.
// A call where no group narrowed is whole.
func FoldGoScope(tier0Dir string, outcomes []GroupOutcome, wholeTiers []int) GoScopeFold {
	shares := map[int]TierShare{}
	var guards map[string][]GuardTest
	narrowed := false
	anyWhole := len(wholeTiers) > 0
	for _, outcome := range outcomes {
		switch outcome.Kind {
		case GroupInert:
			narrowed, anyWhole = true, true
		case GroupWhole:
			anyWhole = true
		case GroupNarrowed:
			narrowed = true
			guards = mergeGuards(guards, outcome.Guards)
		}
		for _, number := range outcome.Tiers {
			shares[number] = outcome.Share
		}
	}
	for _, number := range wholeTiers {
		shares[number] = TierShare{Whole: true}
	}
	switch {
	case !narrowed:
		return GoScopeFold{Whole: true, GuardDir: tier0Dir}
	case anyWhole:
		return GoScopeFold{Shares: shares, GuardDir: tier0Dir}
	}
	return GoScopeFold{Shares: shares, GuardDir: ".", Guards: GuardsByTier(guards)}
}

// RiskFacts are the facts that decide whether a change ranked by gate.risk paths moves a gate key's scope.
type RiskFacts struct {
	// Applies means the call's gate key is one the ranking can move.
	Applies bool
	// Patterns means the hub sets paths of the ranking's kind.
	Patterns bool
	// ChangeRead means the paths of the task's change were read.
	ChangeRead bool
	// Ranked means the change ranks at the level that moves the scope.
	Ranked bool
	// Gate is the call's --gate key.
	Gate string
	// KeyName is the full name of the config key that holds the patterns.
	KeyName string
}

// NeedsChange reports whether the decision needs the paths of the task's change.
func (facts RiskFacts) NeedsChange() bool {
	return facts.Applies && facts.Patterns
}

// WidenOwnScope reports whether a change widens a --gate key of scope own to the dependents of its changed packages.
// It does when the change was read and touches a gate.risk.high_paths pattern's path.
// It returns the warning the call prints.
func WidenOwnScope(facts RiskFacts) (bool, string) {
	if !facts.NeedsChange() || !facts.ChangeRead || !facts.Ranked {
		return false, ""
	}
	return true, "gate test: the change touches a path " + facts.KeyName + " names, so --gate " + facts.Gate +
		" runs the packages that depend on the changed packages too"
}

// NarrowDiffScope reports whether a change narrows a --gate key of scope diff to its changed packages alone.
// It does when the change was read and every file of it matches a gate.risk.low_paths pattern.
// It returns the line the call prints.
func NarrowDiffScope(facts RiskFacts) (bool, string) {
	if !facts.NeedsChange() || !facts.ChangeRead || !facts.Ranked {
		return false, ""
	}
	return true, "gate test: the change stays inside the paths " + facts.KeyName + " names, so --gate " + facts.Gate +
		" runs the changed packages alone, with each package whose tests name a changed embedded file's variable"
}
