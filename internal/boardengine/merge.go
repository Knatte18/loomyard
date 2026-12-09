// merge.go — what a merge carries from the entries it removes onto the entry it upserts:
// the outsider mark, the issues, the creation date, the project and each project order naming a removed slug.
// It also holds the refusal of a merge that removes a project a surviving entry still names,
// and the refusal of a merge that drops a decision id of filed parts from every record that survives.

package boardengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/discussionparser"
)

// mergeKeepsFiledDecisions refuses a merge that removes an open, discussed part a raddle run filed.
// It refuses when a decision id of that part's record is in the record of no surviving entry of the same Sketch.
// The survivors are the Sketch's other filed parts that stay on the board and the upserted entry.
// A done part is exempt, since its decisions are built.
// The refusal names the Sketch, the lost ids and the removed parts holding them.
// It also names the way to fold them into the kept record.
// It writes nothing.
func (b *Board) mergeKeepsFiledDecisions(store *Store, removeSlugs []string, upsert map[string]any) error {
	raddle, err := ReadRaddleStore(b.boardPath)
	if err != nil {
		return err
	}
	kept, _ := upsert["slug"].(string)

	var sketches []RaddleStoreEntry
	removedOf := map[string][]string{}
	for _, slug := range removeSlugs {
		if slug == kept {
			continue
		}
		entry, held := raddle.Holds(slug)
		if !held || !slices.Contains(entry.Filed, slug) || slug == entry.Project {
			continue
		}
		task, onBoard := store.GetTask(slug)
		if !onBoard || isDone(task) || !task.Discussed {
			continue
		}
		if _, seen := removedOf[entry.Sketch]; !seen {
			sketches = append(sketches, entry)
		}
		removedOf[entry.Sketch] = append(removedOf[entry.Sketch], slug)
	}

	var refusals []error
	for _, sketch := range sketches {
		survivingIDs, err := b.survivingDecisionIDs(store, sketch, removeSlugs, kept)
		if err != nil {
			return err
		}
		heldBy := map[string][]string{}
		var lost []string
		for _, slug := range removedOf[sketch.Sketch] {
			ids, err := b.recordDecisionIDs(slug)
			if err != nil {
				return err
			}
			for _, id := range ids {
				if survivingIDs[id] {
					continue
				}
				if !slices.Contains(lost, id) {
					lost = append(lost, id)
				}
				heldBy[id] = append(heldBy[id], slug)
			}
		}
		if len(lost) == 0 {
			continue
		}
		var parts []string
		for _, id := range lost {
			for _, slug := range heldBy[id] {
				if !slices.Contains(parts, slug) {
					parts = append(parts, slug)
				}
			}
		}
		refusals = append(refusals, fmt.Errorf("the merge would leave decision %s of Sketch %q in no filed part's record: %s hold them: "+
			"fold those decisions into the kept entry's record, as `lym board get '{\"slug\":\"<kept>\"}' --record` prints it, "+
			"store it with `lym board upsert '{\"slug\":\"<kept>\"}' --record-file <record.md>`, then merge again",
			strings.Join(lost, ", "), sketch.Sketch, strings.Join(parts, ", ")))
	}
	return errors.Join(refusals...)
}

// survivingDecisionIDs returns the set of decision ids the records of the survivors of sketch's merge hold.
// A survivor is a filed part of the Sketch that is on the board and discussed.
// Its project and the removed slugs are not survivors.
// The upserted slug is a survivor whenever it is on the board.
func (b *Board) survivingDecisionIDs(store *Store, sketch RaddleStoreEntry, removeSlugs []string, upserted string) (map[string]bool, error) {
	survivors := []string{}
	for _, slug := range sketch.Filed {
		task, onBoard := store.GetTask(slug)
		if slug == sketch.Project || slug == upserted || slices.Contains(removeSlugs, slug) || !onBoard || !task.Discussed {
			continue
		}
		survivors = append(survivors, slug)
	}
	if _, onBoard := store.GetTask(upserted); onBoard && upserted != "" {
		survivors = append(survivors, upserted)
	}
	ids := map[string]bool{}
	for _, slug := range survivors {
		held, err := b.recordDecisionIDs(slug)
		if err != nil {
			return nil, err
		}
		for _, id := range held {
			ids[id] = true
		}
	}
	return ids, nil
}

// recordDecisionIDs returns the decision ids of the entry slug's record file, none when the file is absent.
func (b *Board) recordDecisionIDs(slug string) ([]string, error) {
	record, err := os.ReadFile(filepath.Join(b.boardPath, DecisionFileName(slug)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read decision record %s: %w", DecisionFileName(slug), err)
	}
	return discussionparser.DecisionIDs(record), nil
}

// anyOutsiderText reports whether an entry the store holds under one of slugs carries the outsider mark.
func (s *Store) anyOutsiderText(slugs []string) bool {
	for _, t := range s.tasks {
		if t.OutsiderText && slices.Contains(slugs, t.Slug) {
			return true
		}
	}
	return false
}

// carriedIssues returns own followed by the issues of each removeSlugs entry, in removeSlugs order.
// A number already present is not added again,
// and a slug that matches nothing adds nothing.
func (s *Store) carriedIssues(own []int, removeSlugs []string) []int {
	carried := slices.Clone(own)
	for _, slug := range removeSlugs {
		for _, t := range s.tasks {
			if t.Slug != slug {
				continue
			}
			for _, n := range t.Issues {
				if !slices.Contains(carried, n) {
					carried = append(carried, n)
				}
			}
		}
	}
	return carried
}

// oldestCreated returns the earliest known creation time among own and the removeSlugs entries, zero when none is known.
func (s *Store) oldestCreated(own time.Time, removeSlugs []string) time.Time {
	oldest := own
	for _, t := range s.tasks {
		if !slices.Contains(removeSlugs, t.Slug) || t.Created.IsZero() {
			continue
		}
		if oldest.IsZero() || t.Created.Before(oldest) {
			oldest = t.Created
		}
	}
	return oldest
}

// firstRemovedProject returns the project of the first entry in removeSlugs that the store holds.
// It returns "" when that entry names no project, or when the store holds none of them.
func (s *Store) firstRemovedProject(removeSlugs []string) string {
	for _, slug := range removeSlugs {
		if removed, held := s.GetTask(slug); held {
			return removed.Project
		}
	}
	return ""
}

// checkRemovedProjectsUnnamed refuses a merge that removes a project while a surviving entry still names it in project.
// The upserted entry counts as surviving under its own slug,
// and the error lists the entries that still name the project.
func (s *Store) checkRemovedProjectsUnnamed(projected []Task, incoming Task, removeSlugs []string) error {
	for _, slug := range removeSlugs {
		removed, held := s.GetTask(slug)
		if !held || removed.Kind != KindProject || slug == incoming.Slug {
			continue
		}
		var members []string
		for _, t := range projected {
			if t.Slug != incoming.Slug && t.Project == slug {
				members = append(members, t.Slug)
			}
		}
		if incoming.Project == slug {
			members = append(members, incoming.Slug)
		}
		if len(members) > 0 {
			return fmt.Errorf("cannot remove project %q: %s still name it in project: move them to another project, or drop their project, with `lym board upsert` first", slug, strings.Join(members, ", "))
		}
	}
	return nil
}

// mergeOrders rewrites each order naming a removed slug to name into once, in place of the first removed slug.
// An upserted slug that also appears in removeSlugs is not removed, so an order naming it keeps it.
func (s *Store) mergeOrders(removeSlugs []string, into string) {
	for i := range s.tasks {
		s.tasks[i].Order = mergedOrder(s.tasks[i].Order, removeSlugs, into)
	}
}

// mergedOrder returns the order a merge that removes removeSlugs and keeps into leaves of order.
// An order naming a removed slug names into once, in place of the first removed slug;
// an order naming none is returned as it is.
// A slug of removeSlugs equal to into is not removed.
func mergedOrder(order, removeSlugs []string, into string) []string {
	removed := slices.DeleteFunc(slices.Clone(removeSlugs), func(slug string) bool { return slug == into })
	if !slices.ContainsFunc(order, func(slug string) bool { return slices.Contains(removed, slug) }) {
		return order
	}
	placed := slices.Contains(order, into)
	var merged []string
	for _, slug := range order {
		switch {
		case !slices.Contains(removed, slug):
			merged = append(merged, slug)
		case !placed:
			merged = append(merged, into)
			placed = true
		}
	}
	return merged
}
