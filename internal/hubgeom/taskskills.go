// taskskills.go narrows a hub's language skills to the languages of the task a worktree works on.

package hubgeom

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// pathPattern matches each run of characters in a text that may be a path.
var pathPattern = regexp.MustCompile(`[\w@./-]+`)

// TaskSkills returns the function that narrows skills to those that serve the task in l's worktree.
// It leaves out the skills table gives only to languages the task does not touch.
// The task touches the languages of its committed change and of the paths its decision record and plan name.
// A word of those two names a path when it holds a slash, or is the base name of a file the worktree holds:
// one it tracks, or one at its root or anchor.
// It also touches the plan's own language.
// Every skill is kept when none of them serves a language the task touches, and when the task cannot be read.
// Each call reads the task as it stands.
func TaskSkills(l *lymcwd.Location, table langtable.Table) func(skills []string) []string {
	return func(skills []string) []string {
		languages, err := taskLanguages(l, table)
		if err != nil {
			logger.Warn("hubgeom: could not read which languages the task touches; the session loads the skills of every language of the hub", "worktree", l.WorktreePath(), "error", err)
			return skills
		}
		return table.SkillsOf(skills, languages)
	}
}

// taskLanguages returns the names of the rows of table whose language the task in l's worktree touches.
func taskLanguages(l *lymcwd.Location, table langtable.Table) ([]string, error) {
	paths, err := committedPaths(l)
	if err != nil {
		return nil, err
	}
	record, err := os.ReadFile(loomengine.DiscussionDecisionRecord(l))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read the decision record: %w", err)
	}
	texts := []string{string(record)}
	plan, found, err := taskPlan(l)
	if err != nil {
		return nil, err
	}
	if found {
		texts = append(texts, plan.Framing)
		for _, card := range plan.Cards {
			texts = append(texts, card.Text)
		}
	}
	for _, text := range texts {
		named, err := pathsNamedIn(l, table, text)
		if err != nil {
			return nil, err
		}
		paths = append(paths, named...)
	}
	languages := table.LanguagesOf(paths)
	if !found {
		return languages, nil
	}
	// A symbol ref may name no file, so the plan's own language counts beside its paths.
	if row, ok := plan.Row(); ok && !slices.Contains(languages, row.Name) {
		languages = append(languages, row.Name)
	}
	return languages, nil
}

// committedPaths returns the paths the task branch of l's worktree changes against its parent branch.
// It leaves out those a recorded merge of the parent brought in.
// A worktree that records no parent branch has none.
func committedPaths(l *lymcwd.Location) ([]string, error) {
	origin, found, err := fabricengine.ReadOrigin(l)
	if err != nil {
		return nil, err
	}
	if !found || origin.ParentBranch == "" {
		return nil, nil
	}
	parent := origin.ParentBranch
	if origin.Review {
		if parent, err = fabricengine.OriginDefaultRef(l); err != nil {
			return nil, err
		}
	} else if tip := mergedParentTip(l); tip != "" {
		// The local parent branch can lag a tip the task merged.
		parent = tip
	}
	fabric, err := fabricengine.Open(l)
	if err != nil {
		return nil, err
	}
	base, err := fabric.MergeBase(parent)
	if err != nil {
		return nil, fmt.Errorf("merge base with %s: %w", parent, err)
	}
	return fabric.ChangedPathsBothSides(base, "HEAD")
}

// mergedParentTip returns the parent tip the merge record of l's worktree names, or "" when no record names one.
// An unreadable record counts as absent and is logged.
func mergedParentTip(l *lymcwd.Location) string {
	path := landingshed.MergeRecordPath(loomengine.LoomScratchDir(l))
	record, _, err := landingshed.ReadMergeRecord(path)
	if err != nil {
		logger.Warn("hubgeom: could not read the merge record; the task's change is read from the merge base with the parent branch", "path", path, "error", err)
	}
	return record.MergedTip
}

// taskPlan returns the plan in l's worktree and whether there is one.
func taskPlan(l *lymcwd.Location) (*planparser.Plan, bool, error) {
	anchor := l.AnchorPath()
	if _, err := os.Stat(planparser.PlanOverview(anchor)); errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	plan, err := planparser.ParsePlan(planDefaultOrWarn(l), planparser.PlanDir(anchor))
	return plan, err == nil, err
}

// pathsNamedIn returns each word of text that names a path, without the full stop that ends a sentence.
// Such a word holds a slash, or is the base name of a file of one of table's languages that l's worktree holds.
func pathsNamedIn(l *lymcwd.Location, table langtable.Table, text string) ([]string, error) {
	var paths []string
	for _, word := range pathPattern.FindAllString(text, -1) {
		word = strings.TrimRight(word, ".")
		if !strings.Contains(word, "/") {
			held, err := holdsLanguageFile(l, table, word)
			if err != nil {
				return nil, err
			}
			if !held {
				continue
			}
		}
		paths = append(paths, word)
	}
	return paths, nil
}

// holdsLanguageFile reports whether name, a base name, is that of a file of one of table's languages in l's worktree.
// The worktree holds it when it tracks it in any directory, or when it stands at the root or the anchor.
func holdsLanguageFile(l *lymcwd.Location, table langtable.Table, name string) (bool, error) {
	// The name alone settles most words, before anything is looked up.
	if len(table.LanguagesOf([]string{name})) == 0 {
		return false, nil
	}
	atTop := func(dir string) bool {
		info, err := os.Stat(filepath.Join(dir, name))
		return err == nil && !info.IsDir()
	}
	if slices.ContainsFunc([]string{l.WorktreePath(), l.AnchorPath()}, atTop) {
		return true, nil
	}
	return fabricengine.TracksMatching(l.WorktreePath(), "*/"+name)
}
