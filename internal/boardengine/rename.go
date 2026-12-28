// rename.go implements renaming an entry's slug in one write.
// The entry keeps its other fields, dependents follow the new slug,
// and prose mentions of the old slug are reported.

package boardengine

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RenameResult is the outcome of a rename: Task is the renamed entry and From its old slug.
// Mentions lists, in store order, the entries whose body or brief still name the old slug after the write.
// The renamed entry is included when it does.
// Mentions is empty but not nil when none does.
type RenameResult struct {
	Task     Task
	From     string
	Mentions []string
	// RenderWarning is set when the rename is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
}

// Rename changes the slug of the entry that selector names to the slug to, under the write lock.
// selector is a slug string, a numeric id or a Handle.
// It replaces the old slug with to wherever another entry names it:
// in depends_on, holds, ahead_of, project, chore, followup and order.
// The entry keeps its id, handle, position and every other field, and no entry's dates are revised by the rename.
// It refuses an absent entry, an entry a run holds, a running action, a front task and a beam.
// It refuses an entry whose pair exists too.
// It also refuses a target that is empty, longer than MaxSlugLength, or already an entry's slug.
// So it does a target holding a path separator or "..", and one too long for the recurring note it renames.
// Body and brief text is never rewritten; the result names the entries that still mention the old slug.
// Every refusal still comes before the save.
// The entry's decision record file follows it.
// A record that cannot be moved is returned as a *DecisionRecordError.
// So is an orphan at the new slug's name that cannot be removed.
// That error comes after the entry is saved under the new slug, and the result accompanies it.
// Any other error returns an empty result.
func (b *Board) Rename(selector any, to string) (RenameResult, error) {
	result, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		return store.Rename(selector, to)
	}, nil)
	var recordErr *DecisionRecordError
	if err != nil && !errors.As(err, &recordErr) {
		return RenameResult{}, err
	}
	renamed := result.(RenameResult)
	renamed.RenderWarning = renderWarning
	return renamed, err
}

// Rename changes the slug of the entry that selector names to the slug to.
// It rewrites every other entry's depends_on, holds, ahead_of, project, chore, followup and order to match.
// It refuses an absent entry, an entry a run holds, a running action, a front task and a beam.
// It refuses an entry whose pair exists too.
// It also refuses a target that is empty, longer than MaxSlugLength, or already an entry's slug.
// So it does a target holding a path separator or "..", and one too long for the recurring note it renames.
// The run-held refusal is a *RunLockedError.
func (s *Store) Rename(selector any, to string) (RenameResult, error) {
	current, found := s.GetTask(selector)
	if !found {
		return RenameResult{}, fmt.Errorf("task not found: %v: check the slug, id or handle with lym board list", selector)
	}
	if IsRunStatus(current.Status) {
		return RenameResult{}, &RunLockedError{Slug: current.Slug, Status: *current.Status}
	}
	if isRunningAction(current) {
		return RenameResult{}, runningActionGoneRefusal(current.Slug)
	}
	if current.Front {
		return RenameResult{}, frontFixedRefusal(current.Slug)
	}
	if current.Kind == KindProject && current.Beam {
		return RenameResult{}, fmt.Errorf("entry %q is a beam, and a beam's slug stays fixed while it lives: change its title with `lym board upsert` instead", current.Slug)
	}
	if s.pairExists != nil && s.pairExists(current.Slug) {
		return RenameResult{}, fmt.Errorf("entry %q has a pair, and its slug names that pair: end the pair first with `lym batten cancel %s --remove`, then rename", current.Slug, current.Slug)
	}
	if to == "" {
		return RenameResult{}, fmt.Errorf("rename target must be a non-empty slug: pass the new slug in \"to\"")
	}
	if err := validateSlugLength(to); err != nil {
		return RenameResult{}, fmt.Errorf("%w: pick a shorter target slug", err)
	}
	if limit := MaxSlugLength - recurSuffixLength; current.Recur != "" && len(to) > limit {
		return RenameResult{}, fmt.Errorf("entry %q recurs, and a recurring note's slug holds at most %d characters, leaving room for the period a task it files appends: pick a shorter target slug",
			current.Slug, limit)
	}
	if err := validateSlugIsFileName(to); err != nil {
		return RenameResult{}, err
	}
	if err := validateSlugNotReserved(to); err != nil {
		return RenameResult{}, err
	}
	if _, taken := s.GetTask(to); taken {
		return RenameResult{}, fmt.Errorf("slug %q already names an entry: pick another target slug, or fold the two entries with \"lym board merge\"", to)
	}

	renameSlug(s.tasks, current.Slug, to)
	task, _ := s.GetTask(to)
	mentions := []string{}
	for _, t := range s.tasks {
		if mentionsSlug(t.Body, current.Slug) || mentionsSlug(t.Brief, current.Slug) {
			mentions = append(mentions, t.Slug)
		}
	}
	return RenameResult{Task: task, From: current.Slug, Mentions: mentions}, nil
}

// renameSlug replaces from with to in place in every entry.
// It covers the slug, project, chore, followup, depends_on, holds, ahead_of and order fields.
func renameSlug(tasks []Task, from, to string) {
	for i := range tasks {
		if tasks[i].Slug == from {
			tasks[i].Slug = to
		}
		if tasks[i].Project == from {
			tasks[i].Project = to
		}
		if tasks[i].Chore == from {
			tasks[i].Chore = to
		}
		if tasks[i].Followup == from {
			tasks[i].Followup = to
		}
		for _, slugs := range [][]string{tasks[i].DependsOn, tasks[i].Holds, tasks[i].AheadOf, tasks[i].Order} {
			for j, slug := range slugs {
				if slug == from {
					slugs[j] = to
				}
			}
		}
	}
}

// mentionsSlug reports whether text holds slug as a whole slug:
// an occurrence with no letter, digit, '-' or '_' directly on either side.
func mentionsSlug(text, slug string) bool {
	for offset := 0; ; {
		index := strings.Index(text[offset:], slug)
		if index < 0 {
			return false
		}
		start := offset + index
		end := start + len(slug)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if !isSlugRune(before) && !isSlugRune(after) {
			return true
		}
		offset = start + 1
	}
}

// isSlugRune reports whether r can continue a slug: a letter, a digit, '-' or '_'.
func isSlugRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_'
}
