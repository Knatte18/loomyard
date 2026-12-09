// raddlemerge.go holds the merge rule for parts filed from a Sketch:
// a merge keeps every decision of the parts it removes in a filed part's decision record.

package boardengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/discussionparser"
)

// refuseRaddleDecisionLoss refuses a merge that would leave a decision of a Sketch in no filed part's record.
// It returns nil when the merge leaves none.
// removeSlugs are the entries the merge removes and kept the slug of the entry it upserts.
// A removed entry counts when it is a discussed part filed from a Sketch.
// Each decision id its record holds must be held by a record that outlives the merge:
// the kept entry's when the store holds it discussed,
// or that of another discussed entry filed from the same Sketch that the merge does not remove.
func refuseRaddleDecisionLoss(boardPath string, store *Store, removeSlugs []string, kept string) error {
	_, keptHeld := store.GetTask(kept)
	for _, slug := range removeSlugs {
		removed, found := store.GetTask(slug)
		if !found {
			continue
		}
		sketch, filed := raddleSketchOf(removed)
		if !filed {
			continue
		}
		ids, err := recordDecisionIDs(boardPath, slug)
		if err != nil {
			return err
		}
		held := map[string]bool{}
		for _, task := range store.tasks {
			survives := task.Slug == kept || (!slices.Contains(removeSlugs, task.Slug) && isRaddleFiledFrom(task, sketch))
			if !task.Discussed || !survives {
				continue
			}
			surviving, err := recordDecisionIDs(boardPath, task.Slug)
			if err != nil {
				return err
			}
			for _, id := range surviving {
				held[id] = true
			}
		}
		var lost []string
		for _, id := range ids {
			if !held[id] {
				lost = append(lost, id)
			}
		}
		if len(lost) > 0 {
			target := kept
			if !keptHeld {
				target = slug
			}
			return fmt.Errorf("merge refused: it removes %q, filed from the Sketch %q, and would leave its decisions %s in no filed part's decision record; "+
				"way forward: store a record that holds them on %q with `lym board upsert '{\"slug\":\"%s\"}' --record-file <record.md>`, then merge into %q",
				slug, sketch, strings.Join(lost, ", "), target, target, target)
		}
	}
	return nil
}

// raddleSketchOf returns the slug of the Sketch task was filed from as a part, and whether it is a discussed filed part.
func raddleSketchOf(task Task) (string, bool) {
	prefix := strings.TrimSuffix(RaddlePartBodyPrefix(""), "`")
	if !task.Discussed || !strings.HasPrefix(task.Body, prefix) {
		return "", false
	}
	sketch, _, closed := strings.Cut(task.Body[len(prefix):], "`")
	return sketch, closed && sketch != ""
}

// recordDecisionIDs returns the decision ids of the decision record of the entry slug, none when it has no record file.
func recordDecisionIDs(boardPath, slug string) ([]string, error) {
	record, err := os.ReadFile(filepath.Join(boardPath, DecisionFileName(slug)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the decision record of %q: %w", slug, err)
	}
	return discussionparser.DecisionIDs(record), nil
}
