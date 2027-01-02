// green.go decides when a call reads the green record, may reuse a tier's earlier pass, and records a new pass.

package gatecore

// UsesGreen reports whether a call of copies copies reads and writes the green record.
// A copies call runs its copies live, so no record carries them.
func UsesGreen(copies int) bool {
	return copies == 0
}

// ReuseFacts are what decides whether a tier run may be carried on an earlier pass.
type ReuseFacts struct {
	Tier TierDeclaration
	// NoReuse is set for a call whose gate key opts out of reuse.
	NoReuse bool
}

// Reuses reports whether a tier run may be carried on an earlier pass.
// A tier that is never carried does not, nor does any tier of a call whose gate key opts out.
// Neither does a manual tier or the billed tier, since a call that names one wants it run.
func Reuses(facts ReuseFacts) bool {
	return !facts.NoReuse && !facts.Tier.NoCarry && !facts.Tier.Manual && !facts.Tier.Billed
}

// OpenFacts are what decides whether a call opens the green record and how.
type OpenFacts struct {
	// Dirty is set when the worktree has uncommitted paths.
	Dirty bool
	// InHub is set for a call in a hub, which also reads and writes the hub's record.
	InHub bool
	// GateKeySet is set when the call names a gate key.
	GateKeySet bool
	// KeyReuses is whether the named gate key lets its runs reuse earlier passes;
	// it matters only with a key set.
	KeyReuses bool
	// FinalizeKey is set when the call's gate key is the one that lands a change.
	FinalizeKey bool
}

// GreenOpening is how a call uses the green record.
type GreenOpening struct {
	// Open is set when the call reads and writes the record;
	// it is not for a dirty worktree.
	Open bool
	// ReadsHub is set when the record also holds the hub record's entries for the call's tree.
	ReadsHub bool
	// NoReuse is set when the call carries nothing yet still records its passes.
	NoReuse bool
	// ExactTreeOnly is set when the call reuses on its own tree only passes run on that tree, formatting differences aside.
	// It carries over inert-only history only from an ancestor's pass that ran on the ancestor's tree.
	ExactTreeOnly bool
}

// OpenGreen returns how a call uses the green record.
// A dirty worktree opens none, so every tier runs.
// A gate key that opts out of reuse carries nothing.
// The key that lands a change reuses on its own tree only passes run on that tree, formatting differences aside.
// It carries over inert-only history only from an ancestor's pass that ran on the ancestor's tree.
func OpenGreen(facts OpenFacts) GreenOpening {
	if facts.Dirty {
		return GreenOpening{}
	}
	return GreenOpening{
		Open:          true,
		ReadsHub:      facts.InHub,
		NoReuse:       facts.GateKeySet && !facts.KeyReuses,
		ExactTreeOnly: facts.FinalizeKey,
	}
}

// InertCarryFacts are what decides whether an invocation may be carried over an inert-only diff.
type InertCarryFacts struct {
	// InertConfigured is set when the hub sets gate.inert_paths.
	InertConfigured bool
	// HasArgs is set when the run carries args that the green record keys on, other than a skip of watched tests alone.
	HasArgs bool
	// GuardStep is set for the guard step of a tier.
	GuardStep bool
	// VetStep is set for a vet run.
	VetStep bool
	// Partial is set for an invocation narrowed to a selected project and its classes.
	Partial bool
	// HoldsTargets is set when the tier's command takes targets.
	HoldsTargets bool
	// InTierModule is set when the invocation's module is one the tier covers.
	InTierModule bool
	// RanAllTargets is set when the run's invocations in that module together run exactly a whole run's targets there.
	RanAllTargets bool
}

// CarriesOverInert reports whether an invocation of a tier's own run may stand on an ancestor's whole entry.
// The caller then still has to find that ancestor and check that its diff to the working tree is inert.
// The guard or vet step, a run with args and a partial invocation never qualify.
// A hub with no inert paths carries nothing this way.
// A command that takes targets qualifies only when the run makes a whole run's targets in a module the tier covers.
func CarriesOverInert(facts InertCarryFacts) bool {
	if !facts.InertConfigured || facts.HasArgs || facts.GuardStep || facts.VetStep || facts.Partial {
		return false
	}
	return !facts.HoldsTargets || (facts.InTierModule && facts.RanAllTargets)
}

// PassFacts are what decides whether a finished run's pass is recorded in the green record.
type PassFacts struct {
	// ExitCode is the run's exit code.
	ExitCode int
	// Halted is set when the run halted the call.
	Halted bool
	// ToolSkipped is set when a test of the run skipped for a program or host capability its host lacks.
	ToolSkipped bool
	// BudgetUnconfirmed is set when the run's budget re-run confirmed nothing.
	BudgetUnconfirmed bool
	// NothingSelected is set when the call's own targets and words selected no test of the run.
	NothingSelected bool
	// GreenOpen is set when the call holds a green record.
	GreenOpen bool
}

// RecordsPass reports whether a finished run's pass goes to the green record.
func RecordsPass(facts PassFacts) bool {
	return facts.ExitCode == 0 && !facts.Halted && !facts.ToolSkipped && !facts.BudgetUnconfirmed && !facts.NothingSelected && facts.GreenOpen
}

// StillOnTree reports whether the worktree still holds the clean tree the call started on:
// HEAD's tree is the same and no path is dirty.
// A worktree that cannot be read does not.
func StillOnTree(startTree, headTree string, unreadable, dirty bool) bool {
	return !unreadable && !dirty && headTree == startTree
}

// EntryKind says which green entry a pass writes.
type EntryKind int

// The entries a pass can write.
const (
	// EntrySkipped writes nothing.
	EntrySkipped EntryKind = iota
	// EntryWhole writes a whole entry: the tier passed over every target it can run.
	EntryWhole
	// EntryGuardPackages writes the packages the guard step ran.
	EntryGuardPackages
	// EntryListedPackages writes the packages the run's targets expand to, which the caller lists.
	EntryListedPackages
)

// EntryFacts are what decides which entry one invocation's pass writes.
type EntryFacts struct {
	// NoCarry is set for a tier that is never carried.
	NoCarry bool
	// Partial is set for an invocation narrowed to a selected project and its classes.
	Partial bool
	// GuardStep is set for the guard step of a tier.
	GuardStep bool
	// HoldsTargets is set when the tier's command takes targets.
	HoldsTargets bool
	// CarriedPackages is how many packages of the invocation's module the record already held green.
	CarriedPackages int
	// RanAllTargets is set when the run's invocations in the module together ran exactly a whole run's targets there.
	RanAllTargets bool
	// InTierModule is set when the invocation's module is one the tier covers.
	InTierModule bool
	// ScoperGo is set when the tier's scoper takes Go's extras, so an entry may carry packages.
	ScoperGo bool
}

// PassEntry is the entry one invocation's pass writes.
type PassEntry struct {
	Kind EntryKind
	// CheckWhole is set for EntryListedPackages when the ran and carried packages may cover a whole run's targets.
	// Covering every one of those targets in the module makes the entry whole.
	CheckWhole bool
}

// EntryForPass returns the entry the pass of one invocation writes.
// A partial invocation is never recorded, so a filtered pass never stands in for a whole run.
// The entry is whole in two cases.
// The tier's command takes no targets, or the run made every target of a whole run in a module the tier covers.
// Under a scoper that is not Go's, any other pass is not recorded.
func EntryForPass(facts EntryFacts) PassEntry {
	switch {
	case facts.NoCarry, facts.Partial:
		return PassEntry{Kind: EntrySkipped}
	case facts.GuardStep:
		return PassEntry{Kind: EntryGuardPackages}
	case !facts.HoldsTargets:
		return PassEntry{Kind: EntryWhole}
	case facts.CarriedPackages == 0 && facts.RanAllTargets && facts.InTierModule:
		return PassEntry{Kind: EntryWhole}
	case !facts.ScoperGo:
		return PassEntry{Kind: EntrySkipped}
	}
	return PassEntry{Kind: EntryListedPackages, CheckWhole: facts.CarriedPackages > 0 && facts.InTierModule}
}
