// typesload.go gives the reference computation caller-uncovered and delete-before-reference share
// its type information:
// the loader seam, its real go list implementation, and the resolved reference lines of the loaded packages.

package planglyph

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"golang.org/x/tools/go/packages"
)

// typesLoader loads the type-checked packages of the directories dirs, worktree-relative, under root.
type typesLoader interface {
	load(root string, dirs []string) ([]*packages.Package, error)
}

// typesLoadTimeout bounds one go list load, counted from the moment its slot is held.
const typesLoadTimeout = 3 * time.Minute

// typesSlotWait bounds the wait for a gate slot of an index that has no bound of its own.
const typesSlotWait = time.Minute

// typesLoadSite names the load in its slot holder record and its wait record.
const typesLoadSite = "plan gate caller-uncovered"

// typesLoadTags is the go command flag that brings the files of the tagged test tiers into a load.
const typesLoadTags = "-tags=tier0,tier1,tier2,tier3"

// goListLoader is the typesLoader that runs go list, offline and bounded by timeout.
// With a slot pool it waits up to what slotWait returns for a slot before the load and notes the wait in waitDir.
// Without a pool it loads at once.
// go list runs in the tent that tent returns, and outside when tent is nil or returns nil.
// It names each stage, the slot wait and the go list subprocess included, to progress.
type goListLoader struct {
	timeout time.Duration
	// tent is read once per load, and its error fails the load.
	// The default stays nil so that reflect.DeepEqual finds two equally built loaders equal.
	tent    func() (*tentrun.Tent, error)
	slots   *gateslot.Pool
	waitDir string
	// slotWait is read once per load, and only by a loader with a pool; nil means typesSlotWait.
	// The default stays nil so that reflect.DeepEqual finds two equally built loaders equal, which no non-nil func is.
	slotWait func() time.Duration
	progress planindex.Progress
}

// scanOnlyCheck is the check ID of the finding that says no type information backed the reference checks.
const scanOnlyCheck = "reference-scan-only"

// errNoTypeInformation is the error of a type load that succeeds and yields no file with type information.
var errNoTypeInformation = errors.New("the type load returned no type information")

// scanOnlyFinding returns the informational finding of a plan gate whose type load failed with err.
// It keeps a plan judged by the weaker scan from reading like one judged by types.
func scanOnlyFinding(err error) Finding {
	wayForward := "run the same check again for the typed answer, and when no gate slot was free, " +
		"wait until lym gate status shows one"
	if errors.Is(err, errNoTypeInformation) {
		wayForward = "check that the packages the plan touches build on this machine, " +
			"since a rerun gives no typed answer while they do not"
	}
	return Finding{
		Check: scanOnlyCheck,
		Detail: fmt.Sprintf("caller-uncovered and delete-before-reference were judged by the weaker import-path scan, "+
			"which resolves no types and matches a method by its name alone, because the type load failed: %v; "+
			"way forward: %s", err, wayForward),
		Severity: SeverityInformational,
	}
}

// referenceChecksStage names the reference walk over the packages a load returned.
const referenceChecksStage = "caller-uncovered and delete-before-reference checks over the loaded packages"

// scanStage names the import-path scan that answers caller-uncovered after the type load failed with err.
func scanStage(err error) string {
	return "caller-uncovered and delete-before-reference checks by import-path scan, the type load having failed: " + err.Error()
}

// load returns the packages of dirs under root, test variants and the tier0 through tier3 build tags included.
// Only the packages of dirs are type-checked from source.
func (l goListLoader) load(root string, dirs []string) ([]*packages.Package, error) {
	patterns := make([]string, len(dirs))
	for i, dir := range dirs {
		patterns[i] = "./" + dir
	}

	var lease *gateslot.Lease
	if l.slots != nil {
		wait := typesSlotWait
		if l.slotWait != nil {
			wait = l.slotWait()
		}
		l.progress.Report(fmt.Sprintf("caller-uncovered type load: waiting up to %s for a gate slot", wait))
		var err error
		lease, err = l.acquireSlot(root, wait)
		if err != nil {
			logger.Warn("planglyph: gate slot for caller-uncovered not acquired", "worktree_root", root, "error", err)
			l.progress.Report(scanStage(err))
			return nil, err
		}
		defer func() {
			if err := lease.Release(); err != nil {
				logger.Warn("planglyph: release gate slot", "worktree_root", root, "error", err)
			}
		}()
	}
	started := time.Now()
	loaded, err := l.loadHolding(root, patterns, lease)
	if err != nil {
		logger.Warn("planglyph: go list for caller-uncovered failed", "worktree_root", root, "elapsed", time.Since(started), "error", err)
		l.progress.Report(scanStage(err))
		return nil, err
	}
	logger.Info("planglyph: go list for caller-uncovered finished", "worktree_root", root, "packages", len(loaded), "elapsed", time.Since(started))
	l.progress.Report(referenceChecksStage)
	return loaded, nil
}

// loadHolding returns the packages patterns match under root, under lease, which is nil without a slot pool.
func (l goListLoader) loadHolding(root string, patterns []string, lease *gateslot.Lease) ([]*packages.Package, error) {
	var tent *tentrun.Tent
	if l.tent != nil {
		var err error
		if tent, err = l.tent(); err != nil {
			return nil, fmt.Errorf("read the gate tent: %w", err)
		}
	}
	env, err := l.loadEnv(tent.Environ(), lease)
	if err != nil {
		return nil, fmt.Errorf("read the gate limits: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
	defer cancel()
	logger.Info("planglyph: starting go list for caller-uncovered", "worktree_root", root, "dirs", len(patterns), "timeout", l.timeout)
	l.progress.Report(fmt.Sprintf("caller-uncovered type load: go list subprocess over %d package directories, bounded at %s", len(patterns), l.timeout))
	var loaded []*packages.Package
	if tent == nil {
		loaded, err = packages.Load(&packages.Config{
			Context:    ctx,
			Dir:        root,
			Env:        env,
			Tests:      true,
			BuildFlags: []string{typesLoadTags},
			Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports |
				packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo,
		}, patterns...)
	} else {
		loaded, err = loadInTent(ctx, tent, root, env, typesLoadTags, patterns)
	}
	if err == nil {
		err = ctx.Err()
	}
	return loaded, err
}

// loadEnv returns the environment of one go list load: base with the proxy off and `-mod=readonly` in GOFLAGS.
// With a slot pool it applies the flags of a non-tier slot holder:
// `-count=1` ahead of `-mod=readonly`, then `-p` from the pool's tier0 parallel and `-trimpath` after it.
// It also names lease as the slot the load inherits, and gives the load the pool's directory for temporary files.
func (l goListLoader) loadEnv(base []string, lease *gateslot.Lease) ([]string, error) {
	env := append(base, "GOPROXY=off", "GOFLAGS=-mod=readonly")
	if l.slots == nil {
		return env, nil
	}
	limits, err := l.slots.Limits()
	if err != nil {
		return nil, err
	}
	return gateslot.HolderEnv(env, lease, limits.Tier0Parallel), nil
}

// acquireSlot waits up to bound for a slot for a load over root.
// It keeps a wait record in the loader's waitDir until the acquire returns, held or failed.
// A failure to write the wait record is only logged, since the record only feeds the status display.
func (l goListLoader) acquireSlot(root string, bound time.Duration) (*gateslot.Lease, error) {
	if l.waitDir != "" {
		waitPath, err := gateslot.WriteWait(l.waitDir, gateslot.Wait{Site: typesLoadSite, PID: os.Getpid(), Started: time.Now()})
		if err != nil {
			logger.Warn("planglyph: write gate wait record", "worktree_root", root, "error", err)
		} else {
			defer os.Remove(waitPath)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	lease, err := l.slots.Acquire(ctx, gateslot.Holder{Worktree: root, Site: typesLoadSite})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("no gate slot held within %s: %w", bound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("acquire a gate slot: %w", err)
	}
	return lease, nil
}

// loadTypedReferences loads the packages that can hold a subject's references and returns, from them,
// the checked files and the typed and unresolved references per subject.
// The load covers the directories of candidates plus each subject's declaring directory,
// less every directory inside a nested module.
// It is skipped when loader is nil, root holds no go.mod or no directory is left.
// A failed load leaves everything empty;
// loadErr is its error, nil for a skipped load.
// A load that yields no file with type information has failed too.
func loadTypedReferences(plan *planparser.Plan, root string, subjects []coverageSubject, candidates []string, loader typesLoader) (checked map[string]bool, typed, unresolved []map[string][]int, loadErr error) {
	checked, typed, unresolved = typedReferences(nil, root, subjects)
	if loader == nil {
		return checked, typed, unresolved, nil
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return checked, typed, unresolved, nil
	}

	modules := planparser.NestedModules(plan, 0, root)
	wanted := make(map[string]bool)
	for _, file := range candidates {
		wanted[path.Dir(file)] = true
	}
	for _, subject := range subjects {
		wanted[subject.dir] = true
	}
	var dirs []string
	for dir := range wanted {
		if planparser.ModuleOf(modules, dir) == "." {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		return checked, typed, unresolved, nil
	}
	sort.Strings(dirs)

	loaded, err := loader.load(root, dirs)
	if err != nil {
		return checked, typed, unresolved, err
	}
	checked, typed, unresolved = typedReferences(loaded, root, subjects)
	if len(checked) == 0 {
		err = errNoTypeInformation
		logger.Warn("planglyph: go list for caller-uncovered checked no file", "worktree_root", root, "packages", len(loaded), "error", err)
	}
	return checked, typed, unresolved, err
}

// typedReferences walks the syntax of every loaded package that carries types info.
// checked holds the worktree-relative files so walked; a file with a parse error is not walked, since its syntax lacks what the parser dropped, so the scan decides it whole.
// references holds, per subject, the lines of each checked file where an identifier's used object is the subject, deduplicated across a package and its test variant.
// unresolved holds, per subject, the lines of a checked file where an identifier named like the subject has neither a used nor a defined object, so the scan must decide it.
func typedReferences(pkgs []*packages.Package, root string, subjects []coverageSubject) (checked map[string]bool, references []map[string][]int, unresolved []map[string][]int) {
	checked = make(map[string]bool)
	references = make([]map[string][]int, len(subjects))
	unresolved = make([]map[string][]int, len(subjects))
	for i := range subjects {
		references[i] = make(map[string][]int)
		unresolved[i] = make(map[string][]int)
	}

	for _, pkg := range pkgs {
		if pkg.TypesInfo == nil {
			continue
		}
		for _, syntax := range pkg.Syntax {
			filename := pkg.Fset.Position(syntax.Package).Filename
			if hasParseError(pkg, filename) {
				continue
			}
			relative, err := filepath.Rel(root, filename)
			if err != nil || strings.HasPrefix(relative, "..") {
				continue
			}
			relative = filepath.ToSlash(relative)
			checked[relative] = true

			ast.Inspect(syntax, func(n ast.Node) bool {
				ident, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				for i, subject := range subjects {
					if ident.Name != subject.name {
						continue
					}
					line := pkg.Fset.Position(ident.Pos()).Line
					switch obj := pkg.TypesInfo.Uses[ident]; {
					case obj != nil:
						if isSubjectObject(subject, obj) && !insideOwnSpan(subject, relative, line) {
							references[i][relative] = append(references[i][relative], line)
						}
					case pkg.TypesInfo.Defs[ident] == nil:
						unresolved[i][relative] = append(unresolved[i][relative], line)
					}
				}
				return true
			})
		}
	}

	for i := range subjects {
		for file, lines := range references[i] {
			slices.Sort(lines)
			references[i][file] = slices.Compact(lines)
		}
		for file, lines := range unresolved[i] {
			slices.Sort(lines)
			unresolved[i][file] = slices.Compact(lines)
		}
	}
	return checked, references, unresolved
}

// hasParseError reports whether pkg records a parse error in filename.
func hasParseError(pkg *packages.Package, filename string) bool {
	return slices.ContainsFunc(pkg.Errors, func(e packages.Error) bool {
		return e.Kind == packages.ParseError && strings.HasPrefix(e.Pos, filename+":")
	})
}

// isSubjectObject reports whether obj is the member subject names.
// A package-level subject is an object of the subject's package scope with its name.
// A method subject is a method of that name on the subject's receiver type in the subject's package,
// reached through a pointer, a generic instantiation, a promotion or a method value alike;
// a method of an interface or of another type is not.
func isSubjectObject(subject coverageSubject, obj types.Object) bool {
	if obj.Name() != subject.name || obj.Pkg() == nil || obj.Pkg().Path() != subject.importPath {
		return false
	}
	if !subject.isMethod {
		return obj.Parent() == obj.Pkg().Scope()
	}

	method, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	signature, ok := method.Origin().Type().(*types.Signature)
	if !ok || signature.Recv() == nil {
		return false
	}
	receiver := signature.Recv().Type()
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	named, ok := receiver.(*types.Named)
	return ok && named.Origin().Obj().Name() == subject.receiver
}
