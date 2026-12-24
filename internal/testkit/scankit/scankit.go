// Package scankit is the shared harness for source-scan invariant tests.
// It locates the module root and walks source files under the shared skip set.
// A walk over the module root reads each directory and file once for the life of the test binary,
// and every such walk yields the same File values, so a parse in one mode serves every caller that asks for it;
// callers that pass SharedMode share one parse of each file, and the walks can run in parallel tests.
// It matches findings against allowlists that report their own stale entries.
// It guards a scan against running vacuously and checks a package's imports.
// It reads the module's own import edges, those of production and test files, and follows them.
// It caps a package's test-file call sites into the repository fixture builders.
// It refuses go statements in a package's production files.
// It imports the standard library only.
package scankit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// The nested network module.
const (
	// NetworkModuleDir is the module's directory, relative to the module root.
	NetworkModuleDir = "lymnet"
	// NetworkModulePath is the module's path.
	NetworkModulePath = "github.com/Knatte18/lymnet"
)

// SourceRoots returns the directories that hold the repository's Go source, then more.
// The paths are relative to the module root.
// They cover the network module's files as well as the root module's.
func SourceRoots(more ...string) []string {
	return append([]string{"internal", "cmd", NetworkModuleDir}, more...)
}

// SharedMode is the parse mode to share, so one parse of each file serves every caller that passes it.
// It keeps comments and skips object resolution.
const SharedMode = parser.ParseComments | parser.SkipObjectResolution

// FileFilter selects which files a walk yields by their test-file suffix.
type FileFilter int

const (
	// Prod yields files that do not end in `_test.go`.
	Prod FileFilter = iota
	// Test yields only files that end in `_test.go`.
	Test
	// All yields every file with a matching extension.
	All
)

// skipDirNames are directories no walk enters.
var skipDirNames = map[string]bool{
	".git":     true,
	"_lym":     true,
	".lym":     true,
	"_mill":    true,
	".scratch": true,
	".wiki":    true,
	"_raddle":  true,
}

// skipDir reports whether no walk enters a directory of this name:
// one the shared skip set names, or one whose name contains "testdata".
func skipDir(name string) bool {
	return skipDirNames[name] || strings.Contains(name, "testdata")
}

// Options selects the directories and files a source walk visits.
type Options struct {
	// Roots are directories to scan, relative to Base.
	// Empty means Base itself.
	Roots []string
	// Base is the absolute directory Roots resolve against.
	// Empty means the module root.
	Base string
	// Filter selects prod, test or all files; the zero value is Prod.
	Filter FileFilter
	// Exts are the file extensions to yield; empty means `.go`.
	Exts []string
	// Shallow scans only the files directly inside each root.
	Shallow bool
}

// File is one scanned file.
// A file of a walk over the module root is shared by every test of the binary, which may run in parallel:
// a caller only reads Data and the syntax trees AST returns, and never changes them.
// File is safe for concurrent use under that rule.
type File struct {
	// Rel is the slash-separated path relative to the walk's base.
	Rel  string
	Abs  string
	Data []byte

	fset   *token.FileSet
	mu     sync.Mutex
	parses map[parser.Mode]*parsedFile
}

// parsedFile is the outcome of parsing a file in one mode, computed once.
type parsedFile struct {
	once sync.Once
	ast  *ast.File
	err  error
}

// newFile returns an unparsed File with the given paths and contents; rel is slash-separated.
func newFile(rel, abs string, data []byte) *File {
	return &File{Rel: rel, Abs: abs, Data: data, fset: token.NewFileSet(), parses: map[parser.Mode]*parsedFile{}}
}

// AST returns the file's syntax tree for mode, the same tree on every call with that mode.
func (f *File) AST(t testing.TB, mode parser.Mode) *ast.File {
	t.Helper()
	f.mu.Lock()
	parsed := f.parses[mode]
	if parsed == nil {
		parsed = &parsedFile{}
		f.parses[mode] = parsed
	}
	f.mu.Unlock()
	parsed.once.Do(func() {
		parsed.ast, parsed.err = parser.ParseFile(f.fset, f.Abs, f.Data, mode)
	})
	if parsed.err != nil {
		t.Fatalf("parse %s: %v", f.Rel, parsed.err)
	}
	return parsed.ast
}

// FileSet returns the file set that holds the positions of every tree AST returned for the file.
func (f *File) FileSet() *token.FileSet { return f.fset }

// startDir is the test binary's working directory at package init, before any test changes it.
// go test starts every test binary in its package's directory, which lies inside the module.
// The kit cannot use `runtime.Caller` for its source location:
// under `-trimpath`, which gate runs set, it reports a module-relative path.
// The kit imports the standard library only,
// so it reads the directory with os.Getwd, never through a repository package.
var startDir, startDirErr = os.Getwd()

// Root returns the module root:
// the nearest directory holding go.mod at or above the test binary's starting directory.
func Root(t testing.TB) string {
	t.Helper()
	root, err := ModuleRoot()
	if err != nil {
		t.Fatalf("scankit: %v", err)
	}
	return root
}

// ModuleRoot returns the module root:
// the nearest directory holding go.mod at or above the test binary's starting directory.
func ModuleRoot() (string, error) {
	if startDirErr != nil {
		return "", fmt.Errorf("read the test binary's starting directory: %w", startDirErr)
	}
	return findModuleRoot(startDir)
}

// findModuleRoot returns the nearest directory holding go.mod at or above start.
func findModuleRoot(start string) (string, error) {
	dir := start
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod at or above %s", start)
		}
		dir = parent
	}
}

// Walk visits every file the options select, in lexical order, and returns how many it visited.
// A walk whose base is the module root yields the binary's shared File values;
// any other base is read afresh on each call.
func Walk(t testing.TB, opts Options, fn func(f *File)) int {
	t.Helper()
	base := Root(t)
	var source fileSource = module
	if opts.Base != "" && filepath.Clean(opts.Base) != base {
		base = opts.Base
		source = diskSource{}
	}
	files, err := collect(opts, base, source)
	if err != nil {
		t.Fatalf("scankit: %v", err)
	}
	for _, f := range files {
		fn(f)
	}
	return len(files)
}

// fileSource supplies a walk's directory listings and files.
type fileSource interface {
	readDir(dir string) ([]fs.DirEntry, error)
	file(base, abs string) (*File, error)
}

// diskSource reads every listing and file afresh.
type diskSource struct{}

func (diskSource) readDir(dir string) ([]fs.DirEntry, error) { return os.ReadDir(dir) }

func (diskSource) file(base, abs string) (*File, error) { return readFile(base, abs) }

// readFile returns a new File for the file at abs, with its Rel relative to base.
func readFile(base, abs string) (*File, error) {
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		return nil, err
	}
	return newFile(filepath.ToSlash(rel), abs, data), nil
}

// moduleTree holds the module root's directory listings and files, each read once for the life of the test binary.
// Each file is parsed once per mode.
type moduleTree struct {
	mu    sync.Mutex
	dirs  map[string]*cachedListing
	files map[string]*cachedFile
}

// cachedListing is the outcome of listing a directory, computed once.
type cachedListing struct {
	once    sync.Once
	entries []fs.DirEntry
	err     error
}

// cachedFile is the outcome of reading a file, computed once.
type cachedFile struct {
	once sync.Once
	file *File
	err  error
}

var module = &moduleTree{dirs: map[string]*cachedListing{}, files: map[string]*cachedFile{}}

func (m *moduleTree) readDir(dir string) ([]fs.DirEntry, error) {
	m.mu.Lock()
	listing := m.dirs[dir]
	if listing == nil {
		listing = &cachedListing{}
		m.dirs[dir] = listing
	}
	m.mu.Unlock()
	listing.once.Do(func() { listing.entries, listing.err = os.ReadDir(dir) })
	return listing.entries, listing.err
}

func (m *moduleTree) file(base, abs string) (*File, error) {
	m.mu.Lock()
	cached := m.files[abs]
	if cached == nil {
		cached = &cachedFile{}
		m.files[abs] = cached
	}
	m.mu.Unlock()
	cached.once.Do(func() { cached.file, cached.err = readFile(base, abs) })
	return cached.file, cached.err
}

// collect returns the files under base that opts selects, depth first in lexical order.
// A root that is not a directory is yielded itself when it matches.
func collect(opts Options, base string, source fileSource) ([]*File, error) {
	exts := opts.Exts
	if len(exts) == 0 {
		exts = []string{".go"}
	}
	roots := opts.Roots
	if len(roots) == 0 {
		roots = []string{"."}
	}
	var files []*File
	for _, r := range roots {
		start := filepath.Join(base, filepath.FromSlash(r))
		info, err := os.Lstat(start)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			files, err = collectDir(opts, exts, base, start, source, files)
		} else if matches(info.Name(), exts, opts.Filter) {
			var f *File
			f, err = source.file(base, start)
			files = append(files, f)
		}
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// collectDir appends the files under dir that opts selects to files.
// It enters no subdirectory of a shallow walk, nor one the shared skip set names.
func collectDir(opts Options, exts []string, base, dir string, source fileSource, files []*File) ([]*File, error) {
	entries, err := source.readDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		p := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			if opts.Shallow || skipDir(entry.Name()) {
				continue
			}
			if files, err = collectDir(opts, exts, base, p, source, files); err != nil {
				return nil, err
			}
			continue
		}
		if !matches(entry.Name(), exts, opts.Filter) {
			continue
		}
		f, err := source.file(base, p)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// matches reports whether the file name ends in one of exts and passes filter.
func matches(name string, exts []string, filter FileFilter) bool {
	ok := false
	for _, e := range exts {
		if strings.HasSuffix(name, e) {
			ok = true
			break
		}
	}
	if !ok {
		return false
	}
	isTest := strings.HasSuffix(name, "_test.go")
	switch filter {
	case Prod:
		return !isTest
	case Test:
		return isTest
	}
	return true
}

// Entry is one allowlist row: a key and the reason it is allowed.
type Entry struct {
	Key string
	Why string
}

// Allowlist matches keys against its entries and records which entries matched.
// An entry key ending in "/" matches every key under that path prefix; any other entry matches exactly.
type Allowlist struct {
	entries []Entry
	hit     map[string]bool
}

// NewAllowlist builds an allowlist from entries.
func NewAllowlist(entries []Entry) *Allowlist {
	return &Allowlist{entries: entries, hit: map[string]bool{}}
}

// Allowed reports whether key matches an entry, recording the match.
func (a *Allowlist) Allowed(key string) bool {
	found := false
	for _, e := range a.entries {
		if e.Key == key || (strings.HasSuffix(e.Key, "/") && strings.HasPrefix(key, e.Key)) {
			a.hit[e.Key] = true
			found = true
		}
	}
	return found
}

// Stale returns the keys of entries that matched nothing, sorted.
func (a *Allowlist) Stale() []string {
	var stale []string
	for _, e := range a.entries {
		if !a.hit[e.Key] {
			stale = append(stale, e.Key)
		}
	}
	sort.Strings(stale)
	return stale
}

// RequireNoStale fails the test for every entry that matched nothing.
func (a *Allowlist) RequireNoStale(t testing.TB) {
	t.Helper()
	for _, k := range a.Stale() {
		t.Errorf("stale allowlist entry %q matched nothing; remove it", k)
	}
}

// floorError returns an error naming the scan what when scanned is below min, and nil otherwise.
func floorError(scanned, min int, what string) error {
	if scanned < min {
		return fmt.Errorf("%s: scanned %d file(s), want at least %d; the scan is vacuous", what, scanned, min)
	}
	return nil
}

// RequireFloor fails the test when a scan visited fewer than min files.
func RequireFloor(t testing.TB, scanned, min int, what string) {
	t.Helper()
	if err := floorError(scanned, min, what); err != nil {
		t.Error(err)
	}
}

// ImportGraph maps each package directory under internal/ and cmd/ to the module's packages its production files import.
// Packages are named by slash paths relative to the module root.
// Build constraints are not evaluated, so a package's imports are the union over its files.
func ImportGraph(t testing.TB) map[string][]string {
	t.Helper()
	prefix := modulePrefix(t)
	sets := map[string]map[string]bool{}
	Walk(t, Options{Roots: []string{"internal", "cmd"}}, func(f *File) {
		pkg := path.Dir(f.Rel)
		if sets[pkg] == nil {
			sets[pkg] = map[string]bool{}
		}
		for _, imported := range moduleImports(t, f, prefix) {
			sets[pkg][imported] = true
		}
	})
	graph := map[string][]string{}
	for pkg, set := range sets {
		graph[pkg] = slices.Sorted(maps.Keys(set))
	}
	return graph
}

// TestFileImports maps each `_test.go` file of the package in pkgDir to the module's packages it imports.
// pkgDir, the files and the packages are slash paths relative to the module root.
func TestFileImports(t testing.TB, pkgDir string) map[string][]string {
	t.Helper()
	prefix := modulePrefix(t)
	imports := map[string][]string{}
	Walk(t, Options{Roots: []string{pkgDir}, Filter: Test, Shallow: true}, func(f *File) {
		imports[f.Rel] = moduleImports(t, f, prefix)
	})
	return imports
}

// Closure returns the roots and every package graph reaches from them.
func Closure(graph map[string][]string, roots ...string) map[string]bool {
	reached := map[string]bool{}
	pending := slices.Clone(roots)
	for len(pending) > 0 {
		pkg := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if reached[pkg] {
			continue
		}
		reached[pkg] = true
		pending = append(pending, graph[pkg]...)
	}
	return reached
}

// modulePrefix returns the module path go.mod declares, with the slash that precedes a package's directory.
func modulePrefix(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(Root(t), "go.mod"))
	if err != nil {
		t.Fatalf("scankit: %v", err)
	}
	for line := range strings.Lines(string(data)) {
		if module, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(module) + "/"
		}
	}
	t.Fatalf("scankit: go.mod declares no module path")
	return ""
}

// moduleImports returns the imports of f that start with prefix, with prefix trimmed.
func moduleImports(t testing.TB, f *File, prefix string) []string {
	t.Helper()
	var imports []string
	for _, spec := range f.AST(t, parser.ImportsOnly).Imports {
		if rel, ok := strings.CutPrefix(strings.Trim(spec.Path.Value, `"`), prefix); ok {
			imports = append(imports, rel)
		}
	}
	return imports
}

// importReport is what an import scan of one package directory found.
type importReport struct {
	// violations are the imports that are neither standard library nor allowed, as `file: import` lines.
	violations []string
	// unused are the allowed import paths no production file imports, sorted.
	unused []string
	parsed int
}

// bannedImports scans the production files of the package in dir for the banned import paths.
// A banned entry is an exact import path, or a path ending in "/...".
// The latter bans every import under that path but not the path itself.
// It returns one `file: import` violation per banned import, in directory order, and the count of files it parsed.
func bannedImports(dir string, banned []string) (violations []string, parsed int, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.ImportsOnly)
		if err != nil {
			return nil, 0, err
		}
		parsed++
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if slices.ContainsFunc(banned, func(entry string) bool { return bans(entry, path) }) {
				violations = append(violations, name+": "+path)
			}
		}
	}
	return violations, parsed, nil
}

// bans reports whether the banned entry covers the import path.
func bans(entry, path string) bool {
	if under, ok := strings.CutSuffix(entry, "..."); ok && strings.HasSuffix(under, "/") {
		return strings.HasPrefix(path, under)
	}
	return entry == path
}

// AssertNoImports fails the test when a production file in pkgDir imports a banned path, the standard library included.
// A banned entry is an exact import path, or a path ending in "/...".
// The latter bans every import under that path but not the path itself.
// It also fails when pkgDir holds no production file, so a ban cannot pass vacuously.
// pkgDir is a slash path relative to the module root, or absolute.
func AssertNoImports(t testing.TB, pkgDir string, banned ...string) {
	t.Helper()
	dir := pkgDir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(Root(t), filepath.FromSlash(pkgDir))
	}
	violations, parsed, err := bannedImports(dir, banned)
	if err != nil {
		t.Fatalf("scankit: %v", err)
		return
	}
	RequireFloor(t, parsed, 1, "banned-import scan of "+pkgDir)
	for _, v := range violations {
		t.Errorf("%s imports a banned package: %s", pkgDir, v)
	}
}

// importViolations scans the production files of the package in dir against allowed.
func importViolations(dir string, allowed []string) (importReport, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return importReport{}, err
	}
	used := map[string]bool{}
	for _, a := range allowed {
		used[a] = false
	}
	var r importReport
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.ImportsOnly)
		if err != nil {
			return importReport{}, err
		}
		r.parsed++
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if _, ok := used[path]; ok {
				used[path] = true
				continue
			}
			if !isStdlib(path) {
				r.violations = append(r.violations, name+": "+path)
			}
		}
	}
	for path, hit := range used {
		if !hit {
			r.unused = append(r.unused, path)
		}
	}
	sort.Strings(r.unused)
	return r, nil
}

// isStdlib reports whether the import path's first element has no dot, which marks a standard-library path.
func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// AssertImportAllowlist fails the test when a production file in pkgDir imports outside its allowlist:
// anything that is neither standard library nor one of the allowed import paths.
// pkgDir is a slash path relative to the module root, or absolute.
func AssertImportAllowlist(t testing.TB, pkgDir string, allowed ...string) {
	t.Helper()
	assertImports(t, pkgDir, allowed, false)
}

// AssertImportAllowlistNoStale fails the test for every import outside the standard library and the allowed paths.
// It also fails for every allowed path that no production file in pkgDir imports.
func AssertImportAllowlistNoStale(t testing.TB, pkgDir string, allowed ...string) {
	t.Helper()
	assertImports(t, pkgDir, allowed, true)
}

// assertImports fails the test when a production file in pkgDir imports
// anything that is neither standard library nor one of the allowed import paths.
// With noStale it also fails for every allowed path that no production file in pkgDir imports.
// It also fails when pkgDir holds no production file.
// pkgDir is a slash path relative to the module root, or absolute.
func assertImports(t testing.TB, pkgDir string, allowed []string, noStale bool) {
	t.Helper()
	dir := pkgDir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(Root(t), filepath.FromSlash(pkgDir))
	}
	r, err := importViolations(dir, allowed)
	if err != nil {
		t.Fatalf("scankit: %v", err)
	}
	RequireFloor(t, r.parsed, 1, "import scan of "+pkgDir)
	for _, v := range r.violations {
		t.Errorf("%s imports outside its allowlist: %s", pkgDir, v)
	}
	if noStale {
		for _, p := range r.unused {
			t.Errorf("%s: stale import allowlist entry %q is imported by no production file; remove it", pkgDir, p)
		}
	}
}
