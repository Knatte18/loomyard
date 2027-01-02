// localpattern.go applies a landed run's declared changes of PATTERN entries kept in heddle.
// It also reads such a change from a decision call, and checks an edit of a background before it is declared.

package loomcli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/heddlecli"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// errLocalPatternUnchanged ends a store write that would change no PATTERN entry, so nothing is saved or rendered.
var errLocalPatternUnchanged = errors.New("loomcli: no local PATTERN entry changes")

// localPatternApplier returns the seam that writes the local PATTERN changes the run of l declared.
// A pawl run writes none: each member's own landing wrote those of its record.
// It writes only the changes of entries the store holds, and new entries where the worktree of l commits no PATTERN.
// A failed render or sync start after the save is logged, since the entries are saved.
func localPatternApplier(l *lymcwd.Location, recipe string) func() error {
	return func() error {
		if recipe == shedrun.RecipePawl {
			return nil
		}
		changes, committed, err := declaredLocalPatternChanges(l, runRecordOf(l, recipe).path)
		if err != nil || len(changes) == 0 {
			return err
		}
		warnings, err := heddlecli.ChangeStoreAndRender(l.AnchorPath(), func(store *heddleengine.Store) error {
			changed, err := store.ApplyPatternChanges(changes, committed)
			if err == nil && !changed {
				return errLocalPatternUnchanged
			}
			return err
		})
		if errors.Is(err, errLocalPatternUnchanged) {
			return nil
		}
		for _, warning := range warnings {
			logger.Warn("loomcli: the landed local PATTERN entries are saved, but a later step failed", "worktree", l.WorktreeName, "warning", warning)
		}
		return err
	}
}

// declaredLocalPatternChanges returns the PATTERN changes the decision record at recordPath declares for the store.
// It also reports whether the worktree of l commits a PATTERN overview.
// It returns no change for an absent record and for a record that declares none.
// A worktree that commits a PATTERN overview and holds no local form declares none either.
// No declared change can then reach the store.
// A malformed PATTERN changes section is an error.
func declaredLocalPatternChanges(l *lymcwd.Location, recordPath string) (changes []heddleengine.PatternChange, committed bool, err error) {
	record, err := os.ReadFile(recordPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	declared, findings := discussionparser.ParsePatternChanges(record)
	if len(findings) > 0 {
		return nil, false, fmt.Errorf("%w: %s", discussionparser.ErrPatternChangesInvalid, findings[0].Detail)
	}
	if len(declared) == 0 {
		return nil, false, nil
	}
	overview, err := pattern.ReadOverview(l.AnchorPath(), l.WorktreePath())
	if err != nil {
		return nil, false, err
	}
	committed = strings.TrimSpace(string(overview)) != ""
	if committed {
		local, err := pattern.ReadLocalOverview(l.AnchorPath(), l.WorktreePath())
		if err != nil {
			return nil, false, err
		}
		if local == nil {
			return nil, true, nil
		}
	}
	changes = make([]heddleengine.PatternChange, 0, len(declared))
	for _, change := range declared {
		if oldText, newText, edits := change.BackgroundEdit(); edits {
			changes = append(changes, heddleengine.PatternChange{ID: change.ID, OldBackground: oldText, NewBackground: newText})
			continue
		}
		changes = append(changes, heddleengine.PatternChange{ID: change.ID, Rule: change.Text, Remove: change.Text == ""})
	}
	return changes, committed, nil
}

// enteredPatternChange returns the change that the PATTERN fields of entry declare.
// The entry must name a PATTERN entry and an action other than a withdrawal.
func enteredPatternChange(entry loomcore.DecisionEntry) discussionparser.PatternChange {
	id, action := strings.TrimSpace(entry.PatternEntry), strings.TrimSpace(entry.PatternAction)
	if action == discussionparser.PatternActionBackground {
		return discussionparser.BackgroundChange(id, entry.PatternOld, entry.PatternNew)
	}
	return discussionparser.PatternChange{ID: id, Action: action, Text: strings.TrimSpace(entry.PatternText)}
}

// backgroundEditRefusal returns why an edit of a PATTERN background among ds may not be declared, empty when all may.
// Each is judged against the committed files of l, the hub's store and the record at recordPath.
func backgroundEditRefusal(l *lymcwd.Location, recordPath string, ds []discussionparser.AddedDecision) (string, error) {
	var edits []discussionparser.PatternChange
	for _, d := range ds {
		if d.PatternChange != nil && d.PatternChange.Action == discussionparser.PatternActionBackground {
			edits = append(edits, *d.PatternChange)
		}
	}
	if len(edits) == 0 {
		return "", nil
	}
	overview, err := pattern.ReadOverview(l.AnchorPath(), l.WorktreePath())
	if err != nil {
		return "", err
	}
	store, err := heddleengine.Load(fabriclayout.BoltDir(l.HubPath))
	if err != nil {
		return "", err
	}
	record, err := os.ReadFile(recordPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	declared, _ := discussionparser.ParsePatternChanges(record)
	for _, edit := range edits {
		facts, err := backgroundEditFacts(overview, store, declared, edit)
		if err != nil {
			return "", err
		}
		if refusal := loomcore.BackgroundEditRefusal(facts); refusal != "" {
			return refusal, nil
		}
	}
	return "", nil
}

// backgroundEditFacts returns what overview, store and the declared changes hold for the background edit.
// A stored PATTERN entry that does not parse is an error.
func backgroundEditFacts(overview []byte, store heddleengine.Store, declared []discussionparser.PatternChange, edit discussionparser.PatternChange) (loomcore.BackgroundEditFacts, error) {
	oldText, newText, _ := edit.BackgroundEdit()
	facts := loomcore.BackgroundEditFacts{ID: edit.ID, Edit: loomcore.BackgroundTextEdit{Old: oldText, New: newText}}
	for _, change := range declared {
		if declaredOld, declaredNew, edits := change.BackgroundEdit(); edits && change.ID == edit.ID {
			facts.Declared = append(facts.Declared, loomcore.BackgroundTextEdit{Old: declaredOld, New: declaredNew})
		}
	}
	if _, committed := pattern.EntryBullet(overview, edit.ID); committed {
		facts.Committed = true
		return facts, nil
	}
	slug := strings.ToLower(edit.ID)
	held, found := store.Get(slug)
	if !found || !slices.Contains(held.Targets, heddleengine.PatternFileTarget) {
		return facts, nil
	}
	local, err := pattern.ParseLocalEntry(held.Text)
	if err != nil {
		return facts, fmt.Errorf("entry %q: %w", slug, err)
	}
	facts.Held, facts.Background = true, local.Background
	return facts, nil
}

// entriesChangePattern reports whether any entry carries the PATTERN-change form.
func entriesChangePattern(entries []loomcore.DecisionEntry) bool {
	for _, entry := range entries {
		if strings.TrimSpace(entry.PatternEntry) != "" {
			return true
		}
	}
	return false
}
