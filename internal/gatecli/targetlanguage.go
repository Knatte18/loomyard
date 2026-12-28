// targetlanguage.go reads which languages a call's explicit targets hold code of.
// By that it holds back the tiers of other languages, and tells a bare package directory from an import path.

package gatecli

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// withDotSlashTargets returns request with each bare target that names a package directory in its `./` form.
// The go command reads the bare form as an import path of the standard library.
// Only a directory holding code of the language that takes Go's extras counts, so cfg without one changes nothing.
// A line on request.stderr names each target it rewrites.
func withDotSlashTargets(cfg gateslot.Config, request testRequest) testRequest {
	if !cfg.GoExtras() || !slices.ContainsFunc(request.targets, isBareTarget) {
		return request
	}
	files, ok := worktreeFiles(request.root)
	if !ok {
		return request
	}
	row := cfg.ExtrasView().Language()
	targets := slices.Clone(request.targets)
	for i, target := range targets {
		if !isBareTarget(target) {
			continue
		}
		for _, base := range targetBases(cfg, request) {
			dir, found := targetPath(request.root, base, target)
			if info, err := os.Stat(filepath.Join(request.root, dir)); !found || err != nil || !info.IsDir() || !holdsCode(files, dir, row, nil) {
				continue
			}
			targets[i] = "./" + filepath.ToSlash(target)
			printLine(request.stderr, fmt.Sprintf("gate test: %s names a directory, so it is read as %s and not as an import path", target, targets[i]))
			break
		}
	}
	request.targets = targets
	return request
}

// isBareTarget reports whether target could be a relative path typed without its leading `./`.
func isBareTarget(target string) bool {
	first, _, _ := strings.Cut(filepath.ToSlash(target), "/")
	return !filepath.IsAbs(target) && !optionWord.MatchString(target) && first != "" && first != "." && first != ".." && first != "..."
}

// targetBases returns the directories a target of request may be typed from:
// its -C directory, or else the run directory of each tier it keeps and then the worktree root.
func targetBases(cfg gateslot.Config, request testRequest) []string {
	if request.dir != "" {
		return []string{request.dir}
	}
	var bases []string
	for _, number := range keptTiers(cfg, request) {
		if dir := resolveRunDir(request.root, cfg.Tiers[tierName(number)].Dir); !slices.Contains(bases, dir) {
			bases = append(bases, dir)
		}
	}
	return append(bases, request.root)
}

// targetPath returns the slash path under root that target names when it is typed from the directory base.
// It reports false when nothing exists there, or when that path lies outside root.
func targetPath(root, base, target string) (string, bool) {
	named := strings.TrimSuffix(filepath.ToSlash(target), "/...")
	if named == "..." {
		named = "."
	}
	full := resolveRunDir(base, filepath.FromSlash(named))
	rel, err := filepath.Rel(root, full)
	if err != nil || !filepath.IsLocal(rel) || !pathExists(full) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// worktreeFiles returns the slash paths of the files of the worktree at root, untracked ones included.
// It reports false when they cannot be listed, which is only logged.
func worktreeFiles(root string) ([]string, bool) {
	var files []string
	for _, query := range []gitrepo.FileQuery{{Tracked: true}, {Untracked: true}} {
		paths, err := gitrepo.New(root).Files(query)
		if err != nil {
			logger.Warn("gate test: could not list the worktree's files, so the languages of the targets stay unknown", "root", root, "cause", err)
			return nil, false
		}
		files = append(files, paths...)
	}
	return files, true
}

// holdsCode reports whether files hold a code or build configuration file of row at or under target.
// A file below target in a directory named in fixtures does not count.
func holdsCode(files []string, target string, row langtable.Row, fixtures []string) bool {
	return slices.ContainsFunc(files, func(file string) bool {
		below := path.Base(file)
		if file != target {
			below = file
			if target != "." {
				var under bool
				if below, under = strings.CutPrefix(file, target+"/"); !under {
					return false
				}
			}
		}
		inFixture := slices.ContainsFunc(strings.Split(path.Dir(below), "/"), func(dir string) bool { return slices.Contains(fixtures, dir) })
		return !inFixture && (row.IsCodeFile(below) || row.IsBuildConfig(below))
	})
}

// withoutOtherLanguages returns sc with otherLanguageTiers naming the kept tiers that explicit targets do not concern.
// Such a tier is one whose language the targets hold no code of, while they hold code of another declared tier's.
// So is one whose language the worktree holds no code of.
// A target that names no existing path counts as the whole worktree.
// A line on request.stderr names each tier held back.
// A call left with no tier is refused, since it would pass without a test.
func withoutOtherLanguages(cfg gateslot.Config, request testRequest, sc scope) (scope, error) {
	rows := testedRows(cfg)
	if sc.form != scopeTargets || len(rows) < 2 {
		return sc, nil
	}
	files, ok := worktreeFiles(request.root)
	if !ok {
		return sc, nil
	}
	var fixtures []string
	for _, row := range rows {
		fixtures = append(fixtures, row.Files.FixtureDirs...)
	}
	holds := func(paths []string, row langtable.Row) bool {
		return slices.ContainsFunc(paths, func(target string) bool { return holdsCode(files, target, row, fixtures) })
	}
	kept, everyBase := keptTiers(cfg, request), targetBases(cfg, request)
	tierPaths := make(map[int][]string, len(kept))
	var named []string
	for _, number := range kept {
		bases := []string{resolveRunDir(request.root, cfg.Tiers[tierName(number)].Dir), request.root}
		if request.dir != "" {
			bases = everyBase
		}
		tierPaths[number] = targetPaths(request, bases, everyBase)
		named = append(named, tierPaths[number]...)
	}
	var held []string
	for _, row := range rows {
		if holds(named, row) {
			held = append(held, row.Name)
		}
	}
	var lines []string
	for _, number := range kept {
		row, _ := cfg.Languages.Lookup(cfg.TestedLanguage(cfg.Tiers[tierName(number)]))
		if len(row.Files.SourceExtensions) == 0 {
			continue
		}
		others := slices.DeleteFunc(slices.Clone(held), func(name string) bool { return name == row.Name })
		var reason string
		switch {
		case !holds([]string{"."}, row):
			reason = "the worktree holds no code of that language"
		case len(others) > 0 && !holds(tierPaths[number], row):
			reason = "the targets hold " + strings.Join(others, " and ") + " code and none of that"
		default:
			continue
		}
		sc.otherLanguageTiers = append(sc.otherLanguageTiers, number)
		lines = append(lines, fmt.Sprintf("gate test: %s is skipped: it tests %s code, and %s", tierName(number), row.Name, reason))
	}
	if len(kept) > 0 && len(sc.otherLanguageTiers) == len(kept) {
		if len(held) == 0 {
			var present []string
			for _, row := range rows {
				if holds([]string{"."}, row) {
					present = append(present, row.Name)
				}
			}
			wayForward := "add code of a language a tier tests, or re-run the command without targets"
			if len(present) > 0 {
				wayForward = "name with --tier a tier of a language the worktree holds" + tiersTesting(cfg, present) + ", then re-run the same command"
			}
			return scope{}, fmt.Errorf("gate test: the worktree holds no code of a language that %s, all this call lists, tests; way forward: %s", tierNames(kept), wayForward)
		}
		return scope{}, fmt.Errorf("gate test: the targets %s hold %s code, and %s, all this call lists, test none of it; way forward: name with --tier a tier that does%s, or name targets of the listed tiers, then re-run the same command",
			renderTargetList(request.targets, " ", "targets"), strings.Join(held, " and "), tierNames(kept), tiersTesting(cfg, held))
	}
	printLines(request.stderr, lines)
	return sc, nil
}

// testedRows returns the language rows cfg's tiers test, each once and sorted by name.
// A row with no source extension is left out.
func testedRows(cfg gateslot.Config) []langtable.Row {
	byName := map[string]langtable.Row{}
	for _, tier := range cfg.Tiers {
		if row, known := cfg.Languages.Lookup(cfg.TestedLanguage(tier)); known && len(row.Files.SourceExtensions) > 0 {
			byName[row.Name] = row
		}
	}
	rows := make([]langtable.Row, 0, len(byName))
	for _, row := range byName {
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b langtable.Row) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

// targetPaths returns the paths under the root of request that its targets name.
// Each target is read from the first of bases that has it.
// A target found in none of bases is left out.
// One found in none of everyBase counts as the root itself.
func targetPaths(request testRequest, bases, everyBase []string) []string {
	var paths []string
	for _, target := range request.targets {
		names := func(base string) bool {
			_, found := targetPath(request.root, base, target)
			return found
		}
		if at := slices.IndexFunc(bases, names); at >= 0 {
			named, _ := targetPath(request.root, bases[at], target)
			paths = append(paths, named)
		} else if !slices.ContainsFunc(everyBase, names) {
			paths = append(paths, ".")
		}
	}
	return paths
}

// tiersTesting returns a clause naming the declared tiers that test one of languages, or "" when there is none.
func tiersTesting(cfg gateslot.Config, languages []string) string {
	var numbers []int
	for _, number := range notRunTiers(cfg, nil) {
		if slices.Contains(languages, cfg.TestedLanguage(cfg.Tiers[tierName(number)])) {
			numbers = append(numbers, number)
		}
	}
	if len(numbers) == 0 {
		return ""
	}
	return " (" + tierNames(numbers) + ")"
}
