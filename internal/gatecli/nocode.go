// nocode.go finds a repository that holds no code of the hub's language yet, whose tiers have nothing to run.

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

// withoutCode returns sc with noCode set and no guard test when the repository of request holds no code to test.
// A scope of explicit targets and a marked scope are returned as they are, since each names tests that must exist.
// So is a card scope that names packages.
// The code is that of the hub's own language, so noCode says nothing about a tier of another one.
func withoutCode(cfg gateslot.Config, location *lymcwd.Location, request testRequest, sc scope) scope {
	namesTests := sc.form == scopeTargets || sc.form == scopeMarked || sc.form == scopeCard && len(sc.modules) > 0
	if namesTests || !lacksCode(cfg.Language(), location, request) {
		return sc
	}
	sc.noCode = true
	sc.guards = map[int]map[string][]string{}
	return sc
}

// lacksCode reports whether neither the working tree nor the commit the change starts from holds a code file of row.
// Untracked files count as the working tree's, and ignored ones do not.
// So a change that removes the last code file reports false.
// A row that names no source extension reports false.
// A listing whose failure is only logged reports false too.
func lacksCode(row langtable.Row, location *lymcwd.Location, request testRequest) bool {
	if len(row.Files.SourceExtensions) == 0 {
		return false
	}
	repo := gitrepo.New(request.root)
	for _, query := range []gitrepo.FileQuery{{Tracked: true}, {Untracked: true}} {
		paths, err := repo.Files(query)
		if err != nil {
			logger.Warn("gate test: could not list the worktree's files, so the tiers run as if it holds code", "root", request.root, "cause", err)
			return false
		}
		if slices.ContainsFunc(paths, row.IsCodeFile) {
			return false
		}
	}
	base, err := changeStart(location, request)
	if err != nil {
		logger.Warn("gate test: could not read the commit the change starts from, so the tiers run as if the repository holds code", "cause", err)
		return false
	}
	files, err := repo.TreeFiles(base)
	if err != nil {
		logger.Warn("gate test: could not list the files the change starts from, so the tiers run as if the repository holds code", "base", base, "cause", err)
		return false
	}
	return !slices.ContainsFunc(files, func(file gitrepo.TreeFile) bool { return row.IsCodeFile(file.Path) })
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
