// marked.go decides which tests a --gate key holds back or runs from the `//lym:only` markers.
// It also decides which calls of a key of scope marked it refuses.

package gatecore

import (
	"path"
	"slices"
	"strconv"
	"strings"
)

// OneTestCall is the form of the call that runs one test whatever --gate key marks it.
const OneTestCall = "lym gate test --tier <its tier> <its package> -- -run '^<its name>$'"

// OnlyTest is a test marked `//lym:only`: the gate keys whose calls run it, and the tier of the file declaring it.
type OnlyTest struct {
	// Name is the top-level test function's name.
	Name string
	// Tier is the tier of the file declaring the test.
	Tier int
	// Keys are the gate keys the marker names.
	Keys []string
}

// OnlyPackage is the marked tests of one package directory, relative to the module and slash-separated.
type OnlyPackage struct {
	// Dir is the package directory.
	Dir string
	// Tests are the package's marked tests.
	Tests []OnlyTest
}

// OnlyFacts are the facts that decide which tests a --gate call holds back and which it marks.
type OnlyFacts struct {
	// Gate is the call's --gate key.
	Gate string
	// GateKeys are the keys the hub's config holds.
	GateKeys []string
	// GatesKey is the full name of the config key that holds the gate keys.
	GatesKey string
	// Packages are the module's packages that hold a marked test, in directory order.
	Packages []OnlyPackage
	// CallerFilters means the words after `--` carry a filter flag.
	CallerFilters bool
}

// OnlyPartition is the tests a call holds back and the tests it marks.
type OnlyPartition struct {
	// Held names, per package directory, the tests a marker leaves to other keys.
	// It is nil when there is none or the call carries a filter of its own.
	Held map[string][]string
	// Marked groups the tests marked for the call's key by tier and then package directory.
	// It is never nil.
	Marked map[int]map[string][]string
	// Refusal is the refusal text of a marker that names an unknown gate key; empty for none.
	Refusal string
}

// PartitionOnlyTests sorts the marked tests of a module into the tests the call's key holds back and those it marks.
// A test whose marker does not name the key is held back, and one that names it is marked under its tier and package.
// A marker that names a key the config does not hold refuses the call.
// A call with a filter of its own holds no test back.
func PartitionOnlyTests(facts OnlyFacts) OnlyPartition {
	partition := OnlyPartition{Marked: map[int]map[string][]string{}}
	for _, pkg := range facts.Packages {
		for _, test := range pkg.Tests {
			for _, key := range test.Keys {
				if !slices.Contains(facts.GateKeys, key) {
					partition.Refusal = "gate test: the //lym:only marker of " + test.Name + " in " + pkg.Dir +
						" names the gate key " + strconv.Quote(key) + ", which " + facts.GatesKey +
						" does not hold; way forward: name a key " + facts.GatesKey +
						" holds in the marker, then re-run the same command"
					return partition
				}
			}
			if !slices.Contains(test.Keys, facts.Gate) {
				if partition.Held == nil {
					partition.Held = map[string][]string{}
				}
				partition.Held[pkg.Dir] = append(partition.Held[pkg.Dir], test.Name)
				continue
			}
			if partition.Marked[test.Tier] == nil {
				partition.Marked[test.Tier] = map[string][]string{}
			}
			partition.Marked[test.Tier][pkg.Dir] = append(partition.Marked[test.Tier][pkg.Dir], test.Name)
		}
	}
	if facts.CallerFilters {
		partition.Held = nil
	}
	return partition
}

// MarkedLanguageRefusal returns the config refusal text for a key of scope marked in a hub without Go's extras.
// languagesKey is the full name of the config key that lists the hub's languages, and languages are their names.
// It returns the empty string when the hub has them.
func MarkedLanguageRefusal(goExtras bool, gate, languagesKey, languages string) string {
	if goExtras {
		return ""
	}
	return "--gate " + strconv.Quote(gate) + " has scope marked, which needs a tier of the go row to find the //lym:only tests, " +
		"but no tier is of that row and the hub's languages in " + languagesKey + " are " + strconv.Quote(languages) +
		"; set the key's scope to diff or all, or list go in " + languagesKey + " and set gate.tiers.<tier>.scoper to go on a tier of Go tests"
}

// MarkedTier is what a tier's config says about running marked tests.
type MarkedTier struct {
	// Covers are the tiers the tier also runs the tests of.
	Covers []int
	// Manual means the tier runs only when a key lists it or a tier that covers it.
	Manual bool
}

// MarkedFacts are the facts that decide whether a call of a key of scope marked is refused.
type MarkedFacts struct {
	// Gate is the call's --gate key.
	Gate string
	// ModuleDir is the directory of the module the marked tests are scanned in.
	ModuleDir string
	// GoModPresent means ModuleDir holds a go.mod.
	GoModPresent bool
	// Marked groups the tests marked for the key by tier and then package directory.
	Marked map[int]map[string][]string
	// SlashTargets are the call's explicit targets with slashes as separators.
	SlashTargets []string
	// TargetsText is the call's explicit targets as a refusal names them.
	TargetsText string
	// GateTiers are the tiers the key lists.
	GateTiers []int
	// Tiers holds the declared tiers by number.
	Tiers map[int]MarkedTier
	// Tier0DirKey is the full name of the config key of tier0's directory.
	Tier0DirKey string
	// GateKeyPath is the full name of the config key of the gate key's mapping.
	GateKeyPath string
}

// MarkedRefusal is the refusal of a call of a key of scope marked.
type MarkedRefusal struct {
	// Text is the refusal text; empty for no refusal.
	Text string
	// Config means the refusal sends the caller to the hub's config.
	// Text then holds the refusal's body alone.
	Config bool
}

// MarkedOutcome is how a call of a key of scope marked runs.
type MarkedOutcome struct {
	// Marked groups the tests the call runs, after the explicit targets narrowed them.
	Marked map[int]map[string][]string
	// Refusal is the call's refusal, if any.
	Refusal MarkedRefusal
}

// PlanMarkedScope decides which marked tests a call of a key of scope marked runs, or refuses it.
// Explicit targets narrow the tests to the packages they name.
// The key's tiers limit only the marked tests of a manual tier: every other marked test runs whatever the key lists.
// It refuses a module with no marked test, targets that name no package holding one,
// and a marked test of a manual tier that the key neither lists nor covers through a listed tier.
func PlanMarkedScope(facts MarkedFacts) MarkedOutcome {
	marked := facts.Marked
	if len(marked) == 0 {
		gate := strconv.Quote(facts.Gate)
		if !facts.GoModPresent {
			return MarkedOutcome{Refusal: MarkedRefusal{Config: true, Text: "--gate " + gate +
				" has scope marked and would run no test, since " + facts.ModuleDir +
				" holds no go.mod to scan for marked tests; set " + facts.Tier0DirKey + " to the module that holds them"}}
		}
		return MarkedOutcome{Refusal: MarkedRefusal{Text: "gate test: --gate " + gate +
			" has scope marked and would run no test: no test of the module at " + facts.ModuleDir +
			" is marked //lym:only " + facts.Gate + "; way forward: mark a test of the module `//lym:only " + facts.Gate +
			"`, then re-run the same command"}}
	}
	if len(facts.SlashTargets) > 0 {
		marked = markedInTargets(marked, facts.SlashTargets)
		if len(marked) == 0 {
			return MarkedOutcome{Refusal: MarkedRefusal{Text: "gate test: --gate " + strconv.Quote(facts.Gate) +
				" has scope marked and would run no test: no package that " + facts.TargetsText + " names in the module at " +
				facts.ModuleDir + " holds a test marked //lym:only " + facts.Gate + "; " +
				"way forward: name as targets the packages that hold such a test, " +
				"or drop the targets to run all of them, then re-run the same command; " +
				"a target names a package only by its path relative to the module, " +
				"such as ./internal/x or ./internal/x/..., so name the package that way; " +
				"a test not marked for the key runs through " + OneTestCall + ", which holds no test back"}}
		}
	}
	for _, number := range sortedTiers(marked) {
		named := slices.ContainsFunc(facts.GateTiers, func(listed int) bool {
			return listed == number || slices.Contains(facts.Tiers[listed].Covers, number)
		})
		if named || !facts.Tiers[number].Manual {
			continue
		}
		var names []string
		for _, inDir := range marked[number] {
			names = append(names, inDir...)
		}
		slices.Sort(names)
		return MarkedOutcome{Refusal: MarkedRefusal{Config: true, Text: "--gate " + strconv.Quote(facts.Gate) + " marks " +
			strings.Join(names, ", ") + " in " + tierName(number) + ", which is manual and runs only when the key lists it " +
			"or a tier that covers it; list " + tierName(number) + " in " + facts.GateKeyPath}}
	}
	return MarkedOutcome{Marked: marked}
}

// sortedTiers returns the tier numbers of marked, ascending.
func sortedTiers(marked map[int]map[string][]string) []int {
	numbers := make([]int, 0, len(marked))
	for number := range marked {
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	return numbers
}

// NarrowedMarked is what explicit targets kept of a key's marked tests.
type NarrowedMarked struct {
	// Names are the kept test names, sorted and without repeats.
	Names []string
	// Unmatched are the indexes of the targets that name no package holding a kept test.
	Unmatched []int
}

// SummarizeNarrowed returns the tests marked holds and the targets that name no package of them.
// slashTargets are the call's explicit targets with slashes as separators.
func SummarizeNarrowed(marked map[int]map[string][]string, slashTargets []string) NarrowedMarked {
	var names, dirs []string
	for _, byDir := range marked {
		for dir, inDir := range byDir {
			dirs = append(dirs, dir)
			names = append(names, inDir...)
		}
	}
	slices.Sort(names)
	summary := NarrowedMarked{Names: slices.Compact(names)}
	for index, target := range slashTargets {
		if !slices.ContainsFunc(dirs, func(dir string) bool { return targetNamesDir(target, dir) }) {
			summary.Unmatched = append(summary.Unmatched, index)
		}
	}
	return summary
}

// markedInTargets returns the tests of marked whose package directory one of targets names.
// A tier left with none is dropped.
// marked groups tests by tier, then by module-relative, slash-separated package directory.
// A target names a directory by its path relative to the module, such as `./internal/x` or `.`;
// one ending in `/...` names that directory and every directory below it.
// A target that is no relative path, such as an import path, names none.
func markedInTargets(marked map[int]map[string][]string, targets []string) map[int]map[string][]string {
	kept := map[int]map[string][]string{}
	for number, byDir := range marked {
		for dir, names := range byDir {
			if !slices.ContainsFunc(targets, func(target string) bool { return targetNamesDir(target, dir) }) {
				continue
			}
			if kept[number] == nil {
				kept[number] = map[string][]string{}
			}
			kept[number][dir] = names
		}
	}
	return kept
}

// targetNamesDir reports whether target, a slash-separated package argument relative to a module, names dir.
func targetNamesDir(target, dir string) bool {
	if !strings.HasPrefix(target, ".") {
		return false
	}
	base, below := strings.CutSuffix(target, "/...")
	base = path.Clean(base)
	if !below {
		return base == dir
	}
	return base == "." || base == dir || strings.HasPrefix(dir, base+"/")
}
