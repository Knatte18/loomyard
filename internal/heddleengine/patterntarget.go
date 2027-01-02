// patterntarget.go holds the pattern-file target: the repository's PATTERN entries kept in the store.
// It holds their validation, their render into an overview and a file per background,
// and the store edits that import and change them.

package heddleengine

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pattern"
)

// PatternFileTarget is the file target that holds one entry per PATTERN entry.
const PatternFileTarget = "pattern-file"

// PatternLocalFile is the anchor-relative file the pattern-file target renders its overview into:
// the repository's PATTERN rules, read beside a committed PATTERN.md.
const PatternLocalFile = pattern.LocalFileName

// PatternLocalDir is the anchor-relative directory the pattern-file target renders one file per background into.
const PatternLocalDir = pattern.LocalBackgroundDir

// patternOrderStep is the distance between the render orders given to PATTERN entries.
// It leaves room to place an entry between two others.
const patternOrderStep = 10

// PatternChange is one declared change of a PATTERN entry.
// Rule is the entry's new rule text, unused when Remove drops the entry.
// A change with OldBackground set only puts NewBackground in its place in the entry's background, and sets neither.
type PatternChange struct {
	ID            string
	Rule          string
	Remove        bool
	OldBackground string
	NewBackground string
}

// patternSlug returns the slug of the store entry that holds the PATTERN entry id.
func patternSlug(id string) string { return strings.ToLower(id) }

// validatePatternEntry refuses an entry aimed at the pattern-file target that the target cannot render.
// The target must stand alone, the text must be one PATTERN entry, and the slug must be its lower-cased ID.
func validatePatternEntry(e Entry) error {
	if !slices.Contains(e.Targets, PatternFileTarget) {
		return nil
	}
	if len(e.Targets) > 1 {
		return fmt.Errorf("entry %q names %s beside another target; way forward: aim a PATTERN entry at %s alone", e.Slug, PatternFileTarget, PatternFileTarget)
	}
	parsed, err := pattern.ParseLocalEntry(e.Text)
	if err != nil {
		return fmt.Errorf("entry %q: %w", e.Slug, err)
	}
	if want := patternSlug(parsed.ID); e.Slug != want {
		return fmt.Errorf("entry %q holds %s; way forward: use the slug %s", e.Slug, parsed.ID, want)
	}
	return nil
}

// checkPatternOverviewSize refuses entries whose PATTERN overview is over the cap every PATTERN overview answers to.
func checkPatternOverviewSize(entries []Entry) error {
	store := Store{Entries: entries}
	if size := len(pattern.LocalOverview(store.patternEntries())); size > pattern.MaxOverviewBytes {
		return fmt.Errorf("the overview of the PATTERN entries would be %d bytes, over the %d cap; way forward: move rule detail into the entries' backgrounds", size, pattern.MaxOverviewBytes)
	}
	return nil
}

// patternEntries returns the store's PATTERN entries in render order, leaving out one whose text does not parse.
func (s Store) patternEntries() []pattern.LocalEntry {
	var parsed []pattern.LocalEntry
	for _, entry := range s.Ordered() {
		parsed = appendPatternEntry(parsed, entry)
	}
	return parsed
}

// appendPatternEntry appends the PATTERN entry that entry holds to parsed.
// An entry aimed elsewhere adds nothing, and so does one whose text does not parse, which is logged.
func appendPatternEntry(parsed []pattern.LocalEntry, entry Entry) []pattern.LocalEntry {
	if !slices.Contains(entry.Targets, PatternFileTarget) {
		return parsed
	}
	local, err := pattern.ParseLocalEntry(entry.Text)
	if err != nil {
		logger.Warn("heddleengine: a PATTERN entry does not parse and is left out", "slug", entry.Slug, "error", err)
		return parsed
	}
	return append(parsed, local)
}

// patternFiles builds the files of the pattern-file target from the layered entries that name it,
// each opening with the heddle marker.
// The overview comes first, then one file per background.
// It returns none when no entry names the target.
func patternFiles(entries []LayeredEntry) []pattern.LocalFile {
	var parsed []pattern.LocalEntry
	for _, entry := range entries {
		parsed = appendPatternEntry(parsed, entry.Entry)
	}
	if len(parsed) == 0 {
		return nil
	}
	files := pattern.RenderLocal(parsed)
	for i := range files {
		files[i].Text = Marker + "\n\n" + files[i].Text
	}
	return files
}

// renderPatternTarget renders the PATTERN entries of entries into the overview and the background files at req's anchor.
// It notes the outcome in report, and a file whose text already stands is no written file.
// A background file heddle rendered for an entry that is gone, or has no background now, is removed.
// A render that the exclude list, the staging directory or the background directory refuses writes and removes nothing.
// The overview that stands then keeps the files it links.
// A true blocked means the staging directory is blocked: the files are left unwritten, with no warning of their own.
func renderPatternTarget(report *Report, req RenderRequest, entries []LayeredEntry, blocked bool) error {
	files := patternFiles(entries)
	if len(files) == 0 {
		if err := removeRendered(report, req.Anchor, PatternLocalFile); err != nil {
			return err
		}
		return removeStaleBackgrounds(report, req.Anchor, nil)
	}
	overview, backgrounds := files[0], files[1:]

	warning, refused := stagingRefusal(req, overview.Path, blocked)
	if !refused && len(backgrounds) > 0 {
		var err error
		if warning, refused, err = backgroundsRefusal(req, blocked); err != nil {
			return err
		}
	}
	if refused {
		report.leaveUnwritten(overview.Path, warning)
		if len(backgrounds) > 0 {
			report.leaveUnwritten(PatternLocalDir, "")
		}
		return nil
	}

	// The backgrounds come before the overview, so a reader never meets a link to a file still to be written.
	for _, background := range backgrounds {
		if err := writeChangedPatternFile(report, req.Anchor, background); err != nil {
			return err
		}
	}
	if err := writeChangedPatternFile(report, req.Anchor, overview); err != nil {
		return err
	}
	return removeStaleBackgrounds(report, req.Anchor, backgrounds)
}

// backgroundsRefusal returns the warning that keeps the background files from being written, and whether one does.
// A blocked staging directory refuses with no warning of its own.
func backgroundsRefusal(req RenderRequest, blocked bool) (warning string, refused bool, err error) {
	if warning, refused := stagingRefusal(req, PatternLocalDir, blocked); refused {
		return warning, true, nil
	}
	dir := filepath.Join(req.Anchor, PatternLocalDir)
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("stat %s: %w", dir, err)
	case !info.IsDir():
		return fmt.Sprintf("%s is no directory, so no PATTERN file is written; way forward: move or remove it, then run `%s`", dir, renderVerb), true, nil
	}
	return "", false, nil
}

// writeChangedPatternFile writes file under anchor unless its text already stands there, and notes the outcome in report.
func writeChangedPatternFile(report *Report, anchor string, file pattern.LocalFile) error {
	current, err := os.ReadFile(filepath.Join(anchor, filepath.FromSlash(file.Path)))
	if err == nil && string(current) == file.Text {
		return nil
	}
	return writeMarked(report, anchor, PatternFileTarget, file.Path, file.Text)
}

// removeStaleBackgrounds removes each background file under anchor that heddle rendered and that is not among kept.
// It removes the directory too when that leaves it empty, and notes each removed file in report.
func removeStaleBackgrounds(report *Report, anchor string, kept []pattern.LocalFile) error {
	dir := filepath.Join(anchor, PatternLocalDir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil
	}
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	before := len(report.Removed)
	for _, dirEntry := range dirEntries {
		rel := path.Join(PatternLocalDir, dirEntry.Name())
		if !dirEntry.Type().IsRegular() || slices.ContainsFunc(kept, func(file pattern.LocalFile) bool { return file.Path == rel }) {
			continue
		}
		if err := removeRendered(report, anchor, rel); err != nil {
			return err
		}
	}
	if removed := len(report.Removed) - before; removed == 0 || removed < len(dirEntries) {
		return nil
	}
	if err := os.Remove(dir); err != nil {
		return fmt.Errorf("remove %s: %w", dir, err)
	}
	return nil
}

// slugHeldByAnotherEntryError refuses PATTERN entry id, whose slug the store gives to an entry of another target.
func slugHeldByAnotherEntryError(slug, id string) error {
	return fmt.Errorf("entry %q is no PATTERN entry and holds the slug of %s; way forward: remove it with `lym heddle remove %s`, or set it again under another slug", slug, id, slug)
}

// ImportPatternEntries stores each of entries as a PATTERN entry, in their order.
// An entry the store already holds takes the imported text and place.
func (s *Store) ImportPatternEntries(entries []pattern.LocalEntry) error {
	for _, entry := range entries {
		if held, found := s.Get(patternSlug(entry.ID)); found && !slices.Contains(held.Targets, PatternFileTarget) {
			return slugHeldByAnotherEntryError(held.Slug, entry.ID)
		}
	}
	for i, entry := range entries {
		text, order := entry.Text(), (i+1)*patternOrderStep
		if err := s.Set(patternSlug(entry.ID), Patch{Text: &text, Order: &order, Targets: []string{PatternFileTarget}}); err != nil {
			return err
		}
	}
	return nil
}

// ApplyPatternChanges applies a task's declared PATTERN changes to the store's PATTERN entries.
// It reports whether the store changed, so a repeated call reports false.
// An entry whose rule changes keeps its topic and background, and one whose background is edited keeps its rule.
// An entry the store does not hold belongs to the committed form and is passed over.
// The exception is a repository with no committed form, as committed says, whose store holds PATTERN entries:
// there the entry is added after them, and an edit of its background is an error.
// An entry aimed at no PATTERN target is no PATTERN entry.
// A change for its slug is passed over where it removes, or where the store would pass any change over.
func (s *Store) ApplyPatternChanges(changes []PatternChange, committed bool) (changed bool, err error) {
	adds := !committed && len(s.patternEntries()) > 0
	for _, change := range changes {
		slug := patternSlug(change.ID)
		held, found := s.Get(slug)
		if found && !slices.Contains(held.Targets, PatternFileTarget) {
			if change.Remove || !adds {
				continue
			}
			return false, slugHeldByAnotherEntryError(slug, change.ID)
		}
		switch {
		case !found && (change.Remove || !adds):
			continue
		case change.OldBackground != "":
			edited, err := s.applyBackgroundEdit(change)
			if err != nil {
				return false, err
			}
			changed = changed || edited
			continue
		case change.Remove:
			if err := s.Remove(slug); err != nil {
				return false, err
			}
			changed = true
			continue
		}
		local := pattern.LocalEntry{ID: change.ID}
		patch := Patch{}
		if found {
			if local, err = pattern.ParseLocalEntry(held.Text); err != nil {
				return false, fmt.Errorf("entry %q: %w", slug, err)
			}
		} else {
			order := s.lastPatternOrder() + patternOrderStep
			patch.Order, patch.Targets = &order, []string{PatternFileTarget}
		}
		updated := local.WithRule(change.Rule)
		if found && updated == local {
			continue
		}
		text := updated.Text()
		patch.Text = &text
		if err := s.Set(slug, patch); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// applyBackgroundEdit makes the background edit of change, and reports false when the background already holds it.
func (s *Store) applyBackgroundEdit(change PatternChange) (edited bool, err error) {
	local, err := s.patternEntry(change.ID)
	if err != nil {
		return false, err
	}
	if local.HoldsBackgroundEdit(change.OldBackground, change.NewBackground) {
		return false, nil
	}
	err = s.EditPatternBackground(change.ID, change.OldBackground, change.NewBackground)
	if err != nil && strings.Contains(local.Background, change.NewBackground) {
		return false, fmt.Errorf("%w; the background holds the new text, so nothing is left to do when this edit was made before", err)
	}
	return err == nil, err
}

// EditPatternBackground puts newText in place of oldText in the background of the PATTERN entry id.
// Neither text may be blank.
// The store is unchanged on an error.
func (s *Store) EditPatternBackground(id, oldText, newText string) error {
	local, err := s.patternEntry(id)
	if err != nil {
		return err
	}
	edited, err := local.WithBackgroundEdit(oldText, newText)
	if err != nil {
		return err
	}
	text := edited.Text()
	return s.Set(patternSlug(id), Patch{Text: &text})
}

// patternEntry returns the store's PATTERN entry id.
func (s Store) patternEntry(id string) (pattern.LocalEntry, error) {
	slug := patternSlug(id)
	held, found := s.Get(slug)
	if !found || !slices.Contains(held.Targets, PatternFileTarget) {
		return pattern.LocalEntry{}, fmt.Errorf("heddle holds no PATTERN entry %s; way forward: name an entry %s holds", id, PatternLocalFile)
	}
	local, err := pattern.ParseLocalEntry(held.Text)
	if err != nil {
		return pattern.LocalEntry{}, fmt.Errorf("entry %q: %w", slug, err)
	}
	return local, nil
}

// lastPatternOrder returns the highest render order of the store's PATTERN entries.
func (s Store) lastPatternOrder() int {
	last := 0
	for _, entry := range s.Entries {
		if slices.Contains(entry.Targets, PatternFileTarget) {
			last = max(last, entry.Order)
		}
	}
	return last
}
