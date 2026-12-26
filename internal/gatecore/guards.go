// guards.go decides which guard tests a call's guard step runs and which packages its listed runs cover.
// It also holds the refusal texts of a failed guard scan or an unknown card.

package gatecore

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"
)

// GuardTest is a test marked `//lym:guard`: its name and the tier of the file declaring it.
type GuardTest struct {
	// Name is the top-level test function's name.
	Name string
	// Tier is the tier of the file declaring the test.
	Tier int
}

// mergeGuards returns the union of the guard tests of a and b per directory, sorted by name and then tier.
func mergeGuards(a, b map[string][]GuardTest) map[string][]GuardTest {
	merged := map[string][]GuardTest{}
	for _, source := range []map[string][]GuardTest{a, b} {
		for dir, tests := range source {
			combined := slices.Concat(merged[dir], tests)
			slices.SortFunc(combined, func(x, y GuardTest) int {
				return cmp.Or(strings.Compare(x.Name, y.Name), x.Tier-y.Tier)
			})
			merged[dir] = slices.Compact(combined)
		}
	}
	return merged
}

// GuardsByTier groups guard tests by their file's tier, each group keyed by package directory with the test names.
// The result is never nil, so a scope holding it counts as scanned.
func GuardsByTier(guards map[string][]GuardTest) map[int]map[string][]string {
	byTier := map[int]map[string][]string{}
	for dir, tests := range guards {
		for _, test := range tests {
			if byTier[test.Tier] == nil {
				byTier[test.Tier] = map[string][]string{}
			}
			byTier[test.Tier][dir] = append(byTier[test.Tier][dir], test.Name)
		}
	}
	return byTier
}

// TierFacts are the facts of one declared tier for card planning.
type TierFacts struct {
	// Number is the tier number.
	Number int
	// Covers are the tiers whose tests this tier also runs.
	Covers []int
	// NoCarry means the tier sets `carry: false`, so it runs whole.
	NoCarry bool
	// HoldsTargets means the tier's command takes targets.
	HoldsTargets bool
}

// tierByNumber returns the facts of tier number among declared.
func tierByNumber(declared []TierFacts, number int) (TierFacts, bool) {
	index := slices.IndexFunc(declared, func(tier TierFacts) bool { return tier.Number == number })
	if index < 0 {
		return TierFacts{}, false
	}
	return declared[index], true
}

// RunTiers returns numbers followed by every tier one of them covers: the tiers whose tests the runs of numbers run.
// A number among no declared tier covers nothing.
func RunTiers(declared []TierFacts, numbers []int) []int {
	run := slices.Clone(numbers)
	for _, number := range numbers {
		if tier, ok := tierByNumber(declared, number); ok {
			run = append(run, tier.Covers...)
		}
	}
	return run
}

// SkippedInside returns the guard tests of inside whose tier is not among run.
// The runs leave such a test out although its package is in their set, so the guard step takes it.
func SkippedInside(run []int, inside map[string][]GuardTest) map[string][]GuardTest {
	left := map[string][]GuardTest{}
	for dir, tests := range inside {
		for _, test := range tests {
			if !slices.Contains(run, test.Tier) {
				left[dir] = append(left[dir], test)
			}
		}
	}
	return left
}

// OwnPackageTiers returns the kept tiers of a call of the batch key that run the cards' packages alone, ascending.
// dependentsTier is the number of the tier that runs the packages that depend on the cards.
// The result holds neither that tier nor one that covers it.
// It also holds no tier that runs whole:
// a `carry: false` tier, every tier of a --no-carry call, and one whose command takes no targets.
// A call of any other key returns none.
func OwnPackageTiers(batchKey, noCarryCall bool, dependentsTier int, kept []TierFacts) []int {
	if !batchKey {
		return nil
	}
	var numbers []int
	for _, tier := range kept {
		if tier.Number == dependentsTier || slices.Contains(tier.Covers, dependentsTier) {
			continue
		}
		if !tier.NoCarry && !noCarryCall && tier.HoldsTargets {
			numbers = append(numbers, tier.Number)
		}
	}
	return numbers
}

// ListedRun is one listed run of a --card scope and the packages it runs over.
type ListedRun struct {
	// Number is the tier number.
	Number int
	// Covers are the tiers the tier also runs the tests of.
	Covers []int
	// Modules are the modules the run's share holds.
	Modules []ModuleTargets
}

// ListedPackages returns, per tier number, the packages of the module at guardDir in which the listed runs run its tests.
// Each run covers its own tier and every tier it covers, over the targets of its share in that module.
// The packages are module-relative directories.
func ListedPackages(guardDir string, runs []ListedRun) map[int]map[string]bool {
	byTier := map[int]map[string]bool{}
	for _, run := range runs {
		covered := append([]int{run.Number}, run.Covers...)
		for _, module := range run.Modules {
			if path.Clean(module.Dir) != path.Clean(guardDir) {
				continue
			}
			for _, target := range module.Targets {
				dir := strings.TrimPrefix(path.Clean(target), "./")
				for _, number := range covered {
					if byTier[number] == nil {
						byTier[number] = map[string]bool{}
					}
					byTier[number][dir] = true
				}
			}
		}
	}
	return byTier
}

// GuardsLeftOut returns the guard tests of all that no listed run covers.
// A test is covered when its package is among listed under its tier.
// A test of a tier outside guardTiers is dropped, when guardTiers is not nil.
func GuardsLeftOut(guardTiers []int, listed map[int]map[string]bool, all map[string][]GuardTest) map[string][]GuardTest {
	left := map[string][]GuardTest{}
	for dir, tests := range all {
		for _, test := range tests {
			if guardTiers != nil && !slices.Contains(guardTiers, test.Tier) {
				continue
			}
			if !listed[test.Tier][path.Clean(dir)] {
				left[dir] = append(left[dir], test)
			}
		}
	}
	return left
}

// ScanErrorKind is what kind of failure a guard or watch scan reported.
type ScanErrorKind int

// The kinds of scan failure.
const (
	// ScanFailed is a failure that is no error of a test file's content, such as an unreadable directory.
	ScanFailed ScanErrorKind = iota
	// ScanMarker is a marker that sits in the wrong place or names nothing valid;
	// its message carries the way forward.
	ScanMarker
	// ScanWrongTier is a guard marker in a file of a tier above tier1.
	ScanWrongTier
	// ScanUnparsed is a file that does not parse.
	ScanUnparsed
)

// ScanFacts are the facts of a failed guard or watch scan.
type ScanFacts struct {
	// Kind is the kind of failure.
	Kind ScanErrorKind
	// File is the worktree-relative path of the test file the failure sits in.
	File string
	// Line is the failure's line; 0 for none.
	Line int
	// Message is the scan error's own text.
	Message string
	// ModuleDir is the directory of the module the scan ran in.
	ModuleDir string
}

// GuardScanRefusal returns the refusal text for a failed guard scan.
// A failure in a test file names the file, and its line when it has one, with the way forward its kind gives.
// Any other failure names the module directory.
func GuardScanRefusal(facts ScanFacts) string {
	if facts.Kind == ScanFailed {
		return "gate test: the guard step cannot list the packages of " + facts.ModuleDir + ": " + facts.Message +
			"; way forward: make the directory readable or fix the module until \"go list ./...\" succeeds there," +
			" then re-run the same command"
	}
	location := facts.File
	if facts.Line != 0 {
		location += ":" + strconv.Itoa(facts.Line)
	}
	switch facts.Kind {
	case ScanMarker:
		return "gate test: the guard step cannot use the marker at " + location + ": " + facts.Message +
			"; then re-run the same command"
	case ScanWrongTier:
		return "gate test: the guard step found a //lym:guard marker at " + location +
			" in a file of a tier above tier1; way forward: move the marked test into a tier0 or tier1 file," +
			" then re-run the same command"
	}
	return "gate test: the guard step cannot parse " + location + ": " + facts.Message +
		"; way forward: make the file readable or fix it until it parses, then re-run the same command"
}

// CardMatches reports whether id names the card with number and slug.
// An id is the card's number alone, or its number and slug as `N-slug`, with leading zeros ignored.
func CardMatches(number int, slug, id string) bool {
	idNumber, idSlug, hasSlug := strings.Cut(id, "-")
	parsed, err := strconv.Atoi(idNumber)
	if err != nil || parsed != number {
		return false
	}
	return !hasSlug || idSlug == slug
}

// UnknownCardRefusal returns the refusal text for a --card id that names no card of the plan.
// known are the ids of the plan's cards.
func UnknownCardRefusal(id string, known []string) string {
	return "gate test: --card " + strconv.Quote(id) + " names no card of the plan; way forward: pass one of " +
		strings.Join(known, ", ") + ", then re-run the same command"
}
