// `prune.go` removes the done entries from the board, except those `Prune` keeps,
// and the stored files that no entry left on the board needs.

package boardengine

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// settledActionKept is how long a done action is kept after it settled.
const settledActionKept = 7 * 24 * time.Hour

// Prune removes every done entry except the survivors described here, and returns the removed slugs in store order.
// It strips the removed slugs from the depends_on, holds, ahead_of and order of the surviving entries.
// An abandoned entry survives, and so does a done project that a surviving entry names as its project.
// A done action survives for a week after it settled, counted back from now.
func (s *Store) Prune(now time.Time) []string {
	gone := make(map[string]bool)
	for _, t := range s.tasks {
		if isDone(t) && !(t.Kind == KindAction && now.Before(t.ActionSettled.Add(settledActionKept))) {
			gone[t.Slug] = true
		}
	}
	// A done project stays while a surviving entry names it,
	// and a kept project can in turn keep the done project it is a member of.
	for changed := true; changed; {
		changed = false
		for _, t := range s.tasks {
			if !gone[t.Slug] && t.Project != "" && gone[t.Project] {
				delete(gone, t.Project)
				changed = true
			}
		}
	}

	removed := []string{}
	kept := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		if gone[t.Slug] {
			removed = append(removed, t.Slug)
			continue
		}
		kept = append(kept, t)
	}

	isGone := func(slug string) bool { return gone[slug] }
	stripReferences(kept, isGone)
	for i := range kept {
		kept[i].Order = slices.DeleteFunc(slices.Clone(kept[i].Order), isGone)
	}

	s.tasks = kept
	return removed
}

// PruneResult is what a prune removed or, in a dry run, would remove.
type PruneResult struct {
	// Removed holds the slugs of the removed entries.
	Removed []string
	// RaddleStores holds the Sketch slug of each removed raddle store directory.
	RaddleStores []string
	// DossierReports holds the dossier slug of each removed stored report.
	DossierReports []string
	// RenderWarning is set when the prune is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
}

// Prune removes every done entry under the write lock, except an abandoned entry and a project a kept entry names.
// It also keeps an action for a week after it settled.
// It then removes the raddle store directory of every Sketch whose own entry and filed entries are all off the board.
// That store's done marker and slug guard then guard nothing.
// It also removes the stored report of every dossier that is off the board and that no entry left on it names.
// The render that follows drops the removed entries' design docs.
// Raddle stores or reports that cannot be read are logged and all kept, so the entries still prune.
// A store or report that cannot be removed is logged with its path, left out of the result, and the prune goes on.
// With apply false it is a dry run:
// the entries, stores and reports a pruning run would remove are reported, and nothing is saved, removed or rendered.
// A dry run still takes the board write lock, creating the board directory and the lock file when they are absent.
func (b *Board) Prune(apply bool) (PruneResult, error) {
	var result PruneResult
	_, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		result.Removed = store.Prune(b.now())
		raddleStore, err := ReadRaddleStore(b.boardPath)
		if err != nil {
			logger.Warn("boardengine: prune keeps every raddle store, since the store cannot be read", "cause", err)
		}
		result.RaddleStores = raddleStore.offBoard(store.Tasks())
		if result.DossierReports, err = b.unnamedDossierReports(store.Tasks()); err != nil {
			logger.Warn("boardengine: prune keeps every dossier report", "cause", err)
		}
		if !apply {
			return noWrite{}, nil
		}
		return nil, nil
	}, func() error {
		// A failed removal fails nothing: board.json is saved by now,
		// and the decision records, render and sync of the pruned entries must still run.
		result.RaddleStores = removeStored(result.RaddleStores, func(sketch string) string { return RaddleStoreDir(b.boardPath, sketch) })
		result.DossierReports = removeStored(result.DossierReports, func(dossier string) string {
			return filepath.Join(b.boardPath, DossierReportRel(dossier))
		})
		return nil
	})
	if err != nil {
		return PruneResult{}, err
	}
	result.RenderWarning = renderWarning
	return result, nil
}

// removeStored removes the file or directory pathOf gives for each of slugs, and returns the slugs whose path is gone.
// A path that cannot be removed is logged.
func removeStored(slugs []string, pathOf func(slug string) string) []string {
	removed := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		path := pathOf(slug)
		if err := os.RemoveAll(path); err != nil {
			logger.Warn("boardengine: prune left a stored path it could not remove; remove it by hand", "slug", slug, "path", path, "cause", err)
			continue
		}
		removed = append(removed, slug)
	}
	return removed
}
