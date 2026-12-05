// merge.go — what a merge carries from the entries it removes onto the entry it upserts:
// the outsider mark, the issues, the creation date, the project and each project order naming a removed slug.
// It also holds the refusal of a merge that removes a project a surviving entry still names.

package boardengine

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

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
