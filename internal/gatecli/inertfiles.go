// inertfiles.go tells the changed files that count for no test: those the hub calls inert and no test may read.

package gatecli

import (
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// inertIn returns a function that reports whether a file of the worktree at root counts for no test.
// It takes a worktree-relative slash path.
// Such a file matches gate.inert_paths, and no code file of the hub's languages names it.
// A pattern without a slash says nothing of where a file lies, so it makes no file in a test directory inert.
// A directory is one when a word of its path opens with `test`.
// When the code cannot be read, which is logged at Warn, no file is inert.
func inertIn(cfg gateslot.Config, root string) func(rel string) bool {
	placed := gateslot.Config{InertPaths: slices.DeleteFunc(slices.Clone(cfg.InertPaths), func(pattern string) bool { return !strings.Contains(pattern, "/") })}
	rows := cfg.HubLanguageRows()
	named := impactset.NamedInSource(root, func(rel string) bool {
		return slices.ContainsFunc(rows, func(row langtable.Row) bool {
			return row.IsCodeFile(rel) || slices.Contains(row.Files.ComponentExtensions, path.Ext(rel))
		})
	})
	return func(rel string) bool {
		if !cfg.Inert(rel) || !placed.Inert(rel) && impactset.NamesTests(path.Dir(rel)) {
			return false
		}
		isNamed, err := named(rel)
		if err != nil {
			logger.Warn("gate test: could not read which files the code names; a changed inert file counts", "file", rel, "cause", err)
			return false
		}
		return !isNamed
	}
}
