// tiertests.go reads what the test files of a package directory hold:
// which tiers' tests they hold and whether they use the `lym` binary.
// A test's tier is in its opening `tiergate.Require` call, or `tiercheck.Require` in the network module.

package impactset

import (
	"go/ast"
	"go/parser"
	"go/token"
	"hash/maphash"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// TestsUseLymBinary reports whether the tests of the package directly in dir may run the `lym` binary.
// They may when dir is the directory of `internal/testkit/lymbin`,
// or when a `_test.go` file directly in dir imports that package.
// Build constraints are not read, so a file only another platform compiles still counts.
// A directory or test file that cannot be read or parsed counts as using it, so a run that needs the binary keeps it.
func TestsUseLymBinary(dir string) bool {
	if strings.HasSuffix(filepath.ToSlash(filepath.Clean(dir)), "/"+lymbinDir) {
		return true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, entry.Name()), nil, parser.ImportsOnly)
		if err != nil {
			return true
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err == nil && (path == lymbinDir || strings.HasSuffix(path, "/"+lymbinDir)) {
				return true
			}
		}
	}
	return false
}

// testFunctionPrefixes are the name prefixes of the top-level functions `go test` runs, benchmarks, fuzzes or checks.
var testFunctionPrefixes = []string{"Test", "Benchmark", "Fuzz", "Example"}

// HoldsTierTest reports whether a `_test.go` file directly in dir declares a test function that tiers' runs execute.
// A test function is a top-level Test, Benchmark, Fuzz or Example function, TestMain apart.
// A function opening with a Require call for tier N runs in tier N alone, and any other runs in every tier.
// That call is `tiergate.Require(t, N)`, or `tiercheck.Require(t, N)` in the network module.
// Build constraints are not read, so a file only another platform compiles still counts.
// A directory or test file that cannot be read or parsed counts as holding one, so the test run reports it.
func HoldsTierTest(dir string, tiers []int) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		held := readHeldTiers(filepath.Join(dir, entry.Name()))
		if held.every || slices.ContainsFunc(held.tiers, func(tier int) bool { return slices.Contains(tiers, tier) }) {
			return true
		}
	}
	return false
}

// heldTiers is which tiers' runs execute a test function of one test file.
type heldTiers struct {
	// every says a test function of the file runs in every tier, or that the file cannot be read or parsed.
	every bool
	// tiers are those a test function of the file requires, each once.
	tiers []int
}

// keptTiers is the tiers of a test file with the hash of the content they were read from.
type keptTiers struct {
	content uint64
	held    heldTiers
}

// tiersRead holds the tiers last read from each test file, by path.
var tiersRead = struct {
	sync.Mutex
	byPath map[string]keptTiers
}{byPath: map[string]keptTiers{}}

// readHeldTiers returns the tiers of the test file at path.
// The caller changes nothing in the result.
// It parses the file only when its content changed since an earlier read in this process.
func readHeldTiers(path string) heldTiers {
	source, err := os.ReadFile(path)
	if err != nil {
		return heldTiers{every: true}
	}
	content := maphash.Bytes(fingerprintSeed, source)
	tiersRead.Lock()
	kept, found := tiersRead.byPath[path]
	tiersRead.Unlock()
	if found && kept.content == content {
		return kept.held
	}
	held := heldTiersOf(path, source)
	tiersRead.Lock()
	tiersRead.byPath[path] = keptTiers{content: content, held: held}
	tiersRead.Unlock()
	return held
}

// heldTiersOf returns the tiers of a test file named path that holds source.
func heldTiersOf(path string, source []byte) heldTiers {
	file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
	if err != nil {
		return heldTiers{every: true}
	}
	var held heldTiers
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !isTestFunctionName(fn.Name.Name) {
			continue
		}
		tier, required := RequiredTier(file, fn)
		if !required {
			return heldTiers{every: true}
		}
		if !slices.Contains(held.tiers, tier) {
			held.tiers = append(held.tiers, tier)
		}
	}
	return held
}

// isTestFunctionName reports whether name is that of a function `go test` runs, benchmarks, fuzzes or checks:
// one of `Test`, `Benchmark`, `Fuzz` or `Example` followed by nothing or by no lowercase letter, with `TestMain` apart.
func isTestFunctionName(name string) bool {
	if name == "TestMain" {
		return false
	}
	for _, prefix := range testFunctionPrefixes {
		if rest, found := strings.CutPrefix(name, prefix); found {
			first, _ := utf8.DecodeRuneInString(rest)
			return rest == "" || !unicode.IsLower(first)
		}
	}
	return false
}
