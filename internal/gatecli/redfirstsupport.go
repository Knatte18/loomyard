// redfirstsupport.go widens a checkout red-first run's test side by the changed source files that serve tests alone.

package gatecli

import (
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// testSideWithSupport returns testSide widened by the files that support finds to serve tests alone in the worktree.
// It asks support only when a changed file could be one.
// It widens nothing when the diff changes no other production code, as the support code is then what the diff fixes.
// Production code is a changed file that is not test-side: a source file that serves more than tests,
// or another file that may hold production data.
func (c checkoutRedFirstCall) testSideWithSupport(testSide func(row langtable.Row, rel string) bool,
	support func(worktree string, row langtable.Row) (map[string]bool, error)) (func(row langtable.Row, rel string) bool, error) {
	row := c.cfg.Language()
	isSource := func(rel string) bool { return slices.Contains(row.Files.SourceExtensions, path.Ext(rel)) }
	production := slices.DeleteFunc(slices.Clone(c.changed), func(rel string) bool { return testSide(row, rel) })
	if !slices.ContainsFunc(production, func(rel string) bool { return isSource(rel) && impactset.NamesTests(rel) }) {
		return testSide, nil
	}
	files, err := support(c.root, row)
	if err != nil {
		return nil, err
	}
	inert := inertIn(c.cfg, c.root)
	changesProduction := slices.ContainsFunc(production, func(rel string) bool {
		if isSource(rel) {
			return !files[rel]
		}
		return c.mayHoldProductionData(inert, rel)
	})
	if !changesProduction {
		return testSide, nil
	}
	return func(row langtable.Row, rel string) bool { return testSide(row, rel) || files[rel] }, nil
}

// mayHoldProductionData reports whether the changed file rel may be data the language's production code reads.
// rel is no source file of the call's language, and inert reports whether a file counts for no test.
// It is not when it is inert, Markdown, or the code or build configuration of another of the hub's languages.
func (c checkoutRedFirstCall) mayHoldProductionData(inert func(rel string) bool, rel string) bool {
	row := c.cfg.Language()
	if inert(rel) || strings.EqualFold(path.Ext(rel), ".md") {
		return false
	}
	return !slices.ContainsFunc(c.cfg.HubLanguageRows(), func(other langtable.Row) bool {
		return other.Name != row.Name && (other.IsCodeFile(rel) || other.IsBuildConfig(rel))
	})
}
