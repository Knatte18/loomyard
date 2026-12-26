// nocode.go finds the languages of a hub that the repository holds no code of yet, whose tiers have nothing to run.

package gatecli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// withoutCode returns sc with noCodeTiers naming each kept tier of request whose own language has no code to test.
// It holds no guard test when the language that takes Go's extras has none.
// A scope of explicit targets and a marked scope are returned as they are, since each names tests that must exist.
// So is the share of a card scope that names targets.
// A tier that counts another language's tests than its own row's is never named.
func withoutCode(cfg gateslot.Config, location *lymcwd.Location, request testRequest, sc scope) scope {
	if sc.form == scopeTargets || sc.form == scopeMarked {
		return sc
	}
	var numbers []int
	var rows []langtable.Row
	for _, number := range keptTiers(cfg, request) {
		tier := cfg.Tiers[tierName(number)]
		if cfg.CountsAnotherLanguage(tier) || sc.form == scopeCard && len(sc.forTier(number).modules) > 0 {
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

// noCodeLine returns the line saying that tier number has nothing to run in a repository with no code of row.
func noCodeLine(row langtable.Row, number int) string {
	extensions := strings.Join(slices.Concat(row.Files.SourceExtensions, row.Files.RunnerExtensions), ", ")
	return fmt.Sprintf("gate test: the repository holds no %s code (%s), so %s has nothing to run", row.Name, extensions, tierName(number))
}
