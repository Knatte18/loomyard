// nocode.go finds what a tier has nothing to run over.
// That is a language the repository holds no code of yet, or a run directory where a whole run matches no package.
// It is also a run directory that holds no test file.

package gatecli

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// withoutCode returns sc with noCodeTiers naming each kept tier of request whose own language has no code to test.
// It holds no guard test when the language that takes Go's extras has none.
// A marked scope is returned as it is, since it names tests that must exist.
// A scope of explicit targets names no tier here, and loses only the guard tests of a call that asks for them.
// Nor is the tier of a card scope's share named when that share names targets.
// A tier that counts another language's tests than its own row's is never named.
func withoutCode(cfg gateslot.Config, location *lymcwd.Location, request testRequest, sc scope) scope {
	if sc.form == scopeMarked || sc.form == scopeTargets && !request.guards {
		return sc
	}
	var numbers []int
	var rows []langtable.Row
	for _, number := range keptTiers(cfg, request) {
		tier := cfg.Tiers[tierName(number)]
		if sc.form == scopeTargets || cfg.CountsAnotherLanguage(tier) || sc.form == scopeCard && len(sc.forTier(number).modules) > 0 {
			continue
		}
		numbers, rows = append(numbers, number), append(rows, cfg.LanguageOf(tier))
	}
	extras := cfg.ExtrasView().Language()
	scansGuards := cfg.GoExtras() && (request.guards || sc.guardStep) && !(sc.form == scopeCard && len(sc.modules) > 0)
	if scansGuards {
		rows = append(rows, extras)
	}
	lacking := rowsWithoutCode(rows, location, request)
	for _, number := range numbers {
		if lacking[cfg.LanguageOf(cfg.Tiers[tierName(number)]).Name] {
			sc.noCodeTiers = append(sc.noCodeTiers, number)
		}
	}
	if scansGuards && lacking[extras.Name] {
		sc.guards = map[int]map[string][]string{}
	}
	return sc
}

// rowsWithoutCode returns the names of the rows the repository holds no code file of.
// Neither the working tree nor the commit the change starts from holds one.
// Untracked files count as the working tree's, and ignored ones do not.
// So a row whose last code file the change removes is left out.
// A row that names no source extension is left out too, and so is every row when a listing fails, which is only logged.
func rowsWithoutCode(rows []langtable.Row, location *lymcwd.Location, request testRequest) map[string]bool {
	lacking := map[string]bool{}
	for _, row := range rows {
		if len(row.Files.SourceExtensions) > 0 {
			lacking[row.Name] = true
		}
	}
	dropHeld := func(paths []string) {
		for _, row := range rows {
			if lacking[row.Name] && slices.ContainsFunc(paths, row.IsCodeFile) {
				delete(lacking, row.Name)
			}
		}
	}
	repo := gitrepo.New(request.root)
	for _, query := range []gitrepo.FileQuery{{Tracked: true}, {Untracked: true}} {
		if len(lacking) == 0 {
			return nil
		}
		paths, err := repo.Files(query)
		if err != nil {
			logger.Warn("gate test: could not list the worktree's files, so the tiers run as if it holds code", "root", request.root, "cause", err)
			return nil
		}
		dropHeld(paths)
	}
	if len(lacking) == 0 {
		return nil
	}
	base, err := changeStart(location, request)
	if err != nil {
		logger.Warn("gate test: could not read the commit the change starts from, so the tiers run as if the repository holds code", "cause", err)
		return nil
	}
	files, err := repo.TreeFiles(base)
	if err != nil {
		logger.Warn("gate test: could not list the files the change starts from, so the tiers run as if the repository holds code", "base", base, "cause", err)
		return nil
	}
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = file.Path
	}
	dropHeld(paths)
	return lacking
}

// holdsTestFile reports whether dir, a directory of the worktree at root, holds a file named as a test of a language.
// The language is the one whose test runner the counter of tier reads.
// A file with one of the language's runner extensions counts when its name is that of a test.
// Files git ignores count too, but not those in the language's tool directories.
// A tier whose counter is of no language reports true, and so does a failure to read the tree, which is only logged.
func holdsTestFile(tier gateslot.Tier, root, dir string) bool {
	kind, _ := tier.CounterKind()
	row, owned := langtable.Shipped().CounterOwner(kind)
	if !owned {
		return true
	}
	found := false
	rel, err := filepath.Rel(root, dir)
	if err == nil {
		err = importimpact.WalkFiles(root, rel, row, importimpact.TrackedIn(root), func(string) bool { return false }, func(file string) error {
			if !namesRunnableTestFile(row, filepath.ToSlash(file)) {
				return nil
			}
			found = true
			return fs.SkipAll
		})
	}
	if err != nil && !found {
		logger.Warn("gate test: could not look for test files, so the run is judged as if there are some", "dir", dir, "cause", err)
		return true
	}
	return found
}

// namesRunnableTestFile reports whether file, a slash-separated path, names a test file the test runner of row runs.
// A file with a runner extension is one when the same name with a source extension is a test file's.
func namesRunnableTestFile(row langtable.Row, file string) bool {
	if row.NamesTestFile(file) {
		return true
	}
	extension := path.Ext(file)
	if !slices.Contains(row.Files.RunnerExtensions, extension) {
		return false
	}
	stem := strings.TrimSuffix(file, extension)
	return slices.ContainsFunc(row.Files.SourceExtensions, func(source string) bool { return row.NamesTestFile(stem + source) })
}

// changeStart returns the revision the change under test starts from:
// the call's own base, else the merge base with the parent branch, else HEAD for a worktree with no parent branch.
func changeStart(location *lymcwd.Location, request testRequest) (string, error) {
	if request.base != "" {
		return request.base, nil
	}
	base, ok, err := parentMergeBase(location)
	if err != nil {
		return "", err
	}
	if !ok {
		return "HEAD", nil
	}
	return base, nil
}

// withoutPackages returns sc with packagelessDirs naming run directories where a whole run has no package to run.
// It names them per tier of request that takes Go's extras and targets.
// A directory is named only when the change since its starting commit took no package from it.
// Explicit targets and a marked scope are returned as they are.
func withoutPackages(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, request testRequest, sc scope) scope {
	if sc.form == scopeTargets || sc.form == scopeMarked {
		return sc
	}
	sc.packagelessDirs = map[int][]string{}
	for _, number := range slices.Concat(keptTiers(cfg, request), sc.editedTiers) {
		tier, err := cfg.Tier(number)
		// The plan reports a tier that cannot be read.
		if err != nil || !cfg.TakesGoExtras(tier) || !gateslot.HoldsTargets(tier.Command) {
			continue
		}
		invocations, _ := scopeInvocations(cfg, tier, request, sc.forTier(number))
		for _, inv := range invocations {
			if isWholeRunOfAllPackages(inv) && hasNoPackageToRun(ctx, location, request, tier, inv.dir) {
				sc.packagelessDirs[number] = append(sc.packagelessDirs[number], inv.dir)
			}
		}
	}
	return sc
}

// isWholeRunOfAllPackages reports whether inv runs `./...` alone, as no narrowed share does.
func isWholeRunOfAllPackages(inv invocation) bool {
	return !inv.share && slices.Equal(inv.targets, []string{nestedAllTargets})
}

// hasNoPackageToRun reports whether `./...` in dir matches no package of tier,
// and the change under test neither removed nor altered one there.
// A failure to tell either is logged and reports false.
// So does a call whose own words set build tags, which the listing does not run under.
func hasNoPackageToRun(ctx context.Context, location *lymcwd.Location, request testRequest, tier gateslot.Tier, dir string) bool {
	if slices.ContainsFunc(request.args, setsBuildTags) {
		return false
	}
	packages, err := expandPackages(ctx, request.goBinary, resolveRunDir(request.root, dir), tier, []string{nestedAllTargets}, request.sessionEnv)
	if err != nil {
		logger.Warn("gate test: could not list the packages of a run directory, so its command runs", "dir", dir, "cause", err)
		return false
	}
	if len(packages) > 0 {
		return false
	}
	base, err := changeStart(location, request)
	if err != nil {
		logger.Warn("gate test: could not read the commit the change starts from, so the command runs", "dir", dir, "cause", err)
		return false
	}
	touched, err := impactset.PackagesTouchedSince(ctx, request.root, moduleKey(request.root, dir), base)
	if err != nil {
		logger.Warn("gate test: could not compare a run directory with the commit the change starts from, so its command runs", "dir", dir, "base", base, "cause", err)
		return false
	}
	return !touched
}

// setsBuildTags reports whether the go command word arg adds build tags, by name or through a sanitizer.
func setsBuildTags(arg string) bool {
	flag, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
	return strings.HasPrefix(arg, "-") && slices.Contains([]string{"tags", "race", "msan", "asan"}, flag)
}

// noPackagesLine returns the line saying that tier number runs no command in dir, where `./...` matches no package.
func noPackagesLine(number int, dir string) string {
	return fmt.Sprintf("gate test: %s matches no package in %s, so %s runs no command there", nestedAllTargets, dir, tierName(number))
}

// noCodeLine returns the line saying that tier number has nothing to run in a repository with no code of row.
func noCodeLine(row langtable.Row, number int) string {
	extensions := strings.Join(slices.Concat(row.Files.SourceExtensions, row.Files.RunnerExtensions), ", ")
	return fmt.Sprintf("gate test: the repository holds no %s code (%s), so %s has nothing to run", row.Name, extensions, tierName(number))
}
