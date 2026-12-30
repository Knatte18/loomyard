// renumber.go implements InsertCard and RemoveCard, the plan's write paths that add or drop one card,
// renumber the cards after it and rewrite the card ids and bare card references naming them.
// It also holds the plan scratch paths and the journal that makes an interrupted call restorable.

package planparser

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lazyregexp"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// renumberJournalFileName is the journal's file name under the plan scratch directory.
const renumberJournalFileName = "renumber-journal.json"

// renumberJournalTempSuffix is appended to the journal path to form the journal's temporary name.
const renumberJournalTempSuffix = ".tmp"

// PlanScratchDir returns the absolute path to the plan directory's never-tracked mirror, `<anchor>/.lym/plan`,
// for the worktree anchored at anchorPath.
// anchorPath is the absolute directory lym is anchored at, never the worktree root.
func PlanScratchDir(anchorPath string) string {
	return filepath.Join(anchorPath, lymdirs.DotLymDirName, PlanDirName)
}

// RenumberJournalPath returns the absolute path to the renumber journal
// under the plan scratch directory of the worktree anchored at anchorPath.
func RenumberJournalPath(anchorPath string) string {
	return filepath.Join(PlanScratchDir(anchorPath), renumberJournalFileName)
}

// RenumberIO is the raw file seam the renumber performs every file operation through.
// Each field has the signature of its `os` namesake.
type RenumberIO struct {
	ReadFile  func(name string) ([]byte, error)
	WriteFile func(name string, data []byte, perm os.FileMode) error
	Rename    func(oldpath, newpath string) error
	Remove    func(name string) error
	MkdirAll  func(path string, perm os.FileMode) error
}

// OSRenumberIO returns a RenumberIO backed by the `os` package.
func OSRenumberIO() RenumberIO {
	return RenumberIO{
		ReadFile:  os.ReadFile,
		WriteFile: os.WriteFile,
		Rename:    os.Rename,
		Remove:    os.Remove,
		MkdirAll:  os.MkdirAll,
	}
}

// MovedCard is one card whose number, and so whose file name, a renumber changed.
type MovedCard struct {
	OldNumber int
	NewNumber int
	OldFile   string
	NewFile   string
}

// ProseMention is one plan line a renumber left holding a card reference, or a possible one, that it did not rewrite.
// Text is the line as the renumber leaves it.
type ProseMention struct {
	File string
	Line int
	Text string
}

// RewrittenRef is one reference to a moved card that a renumber rewrote to the card's new number:
// a card id, a bare reference such as `card 3` or `cards 3 to 5`, or the numbers in a cell of a table's card column.
// File is the plan file as the renumber leaves it, and From and To are the reference before and after.
type RewrittenRef struct {
	File string
	Line int
	From string
	To   string
}

// RenumberResult is what a call that inserts or removes one card changed.
// Created holds the inserted card's file name, and Removed the removed card's.
// RewrittenRefs holds the references rewritten to a moved card's new number.
// ProseMentions holds the lines left with a bare reference for a reader to judge,
// and the table rows left with a changed number that may or may not name a card.
// FrozenMentions holds the frozen plan lines the call would otherwise have rewritten or reported.
// A reference there keeps the numbering it was written with, so a line an earlier call left stale can be missing.
// A line in FrozenMentions is in neither of the other two.
type RenumberResult struct {
	Moved          []MovedCard
	Created        []string
	Removed        []string
	RewrittenRefs  []RewrittenRef
	ProseMentions  []ProseMention
	FrozenMentions []ProseMention
}

var (
	// ErrRenumberInput marks a position, slug or intent the renumber refuses.
	ErrRenumberInput = errors.New("planparser: invalid renumber input")
	// ErrRenumberPosition, ErrRenumberOnlyCard, ErrRenumberSlug and ErrRenumberIntent each name which input was refused,
	// and each is an ErrRenumberInput.
	ErrRenumberPosition = fmt.Errorf("%w: position", ErrRenumberInput)
	ErrRenumberOnlyCard = fmt.Errorf("%w: only card", ErrRenumberInput)
	ErrRenumberSlug     = fmt.Errorf("%w: slug", ErrRenumberInput)
	ErrRenumberIntent   = fmt.Errorf("%w: intent", ErrRenumberInput)
	// ErrRenumberPlanInconsistent marks a plan whose Card Index, card files or card headings disagree.
	ErrRenumberPlanInconsistent = errors.New("planparser: plan is inconsistent")
	// ErrRenumberJournalExists marks a journal left by an earlier renumber that was never completed or restored.
	ErrRenumberJournalExists = errors.New("planparser: a renumber journal already exists")
	// ErrRenumberIOFailed marks a file operation that failed;
	// the plan directory is back as it was.
	ErrRenumberIOFailed = errors.New("planparser: renumber file operation failed")
	// ErrRenumberReversalFailed marks a failed renumber whose undo also failed;
	// the journal is kept on disk.
	ErrRenumberReversalFailed = errors.New("planparser: renumber reversal failed")
)

// cardSlugRe is the slug shape a new card's file name admits, which keeps a path separator and `..` out of the name.
var cardSlugRe = lazyregexp.New(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// renumberJournal records what a renumber is about to change so that the call can be undone.
// Files holds the pre-call bytes of every file the call rewrites, renames or deletes, and Created every file name the call creates that did not exist before it; both are keyed by base name.
type renumberJournal struct {
	Files   map[string][]byte `json:"files"`
	Created []string          `json:"created"`
}

// InsertCard adds an empty card numbered number with the given slug and moves every card from number up one place.
// It adds the card's line to the overview's Card Index.
// number runs from the plan's first card to one past its last; intent is the new card's Card Index text.
// frozen names the plan files whose references stay as written, the overview's outside its Card Index only.
// The caller freezes no card file the call moves.
// journalPath receives the journal for the duration of the call, and a call that fails is undone before it returns.
func InsertCard(ops RenumberIO, planDir, journalPath string, frozen []string, number int, slug, intent string) (*RenumberResult, error) {
	plan, err := renumberPrecheck(ops, planDir, journalPath)
	if err != nil {
		return nil, err
	}

	first, last := cardRange(plan)
	if number < first || number > last+1 {
		return nil, fmt.Errorf("%w: %d is outside the plan's cards %d to %d; choose a position from %d to %d", ErrRenumberPosition, number, first, last, first, last+1)
	}
	if !cardSlugRe().MatchString(slug) {
		return nil, fmt.Errorf("%w: %q must be lowercase letters and digits joined by single hyphens", ErrRenumberSlug, slug)
	}
	intent = strings.TrimSpace(intent)
	if intent == "" || strings.ContainsAny(intent, "\r\n") {
		return nil, fmt.Errorf("%w: the intent must be one non-empty line", ErrRenumberIntent)
	}

	var moved []MovedCard
	for _, c := range sortedCards(plan) {
		if c.Number >= number {
			moved = append(moved, MovedCard{OldNumber: c.Number, NewNumber: c.Number + 1, OldFile: cardFileName(c.Number, c.Slug), NewFile: cardFileName(c.Number+1, c.Slug)})
		}
	}
	sort.Slice(moved, func(i, j int) bool { return moved[i].OldNumber > moved[j].OldNumber })

	return applyRenumber(ops, planDir, journalPath, plan, renumberEdit{
		moved:      moved,
		created:    cardFileName(number, slug),
		createdNew: fmt.Sprintf("# Card %d — %s\n", number, slug),
		indexLine:  fmt.Sprintf("%d — %s — %s", number, slug, intent),
		position:   number,
		frozen:     frozen,
	})
}

// RemoveCard deletes the card numbered number and moves every later card down one place.
// It drops the card's line from the overview's Card Index.
// number runs from the plan's first card to its last, and a plan with one card cannot lose it.
// frozen names the plan files whose references stay as written, the overview's outside its Card Index only.
// The caller freezes no card file the call moves or removes.
// journalPath receives the journal for the duration of the call, and a call that fails is undone before it returns.
func RemoveCard(ops RenumberIO, planDir, journalPath string, frozen []string, number int) (*RenumberResult, error) {
	plan, err := renumberPrecheck(ops, planDir, journalPath)
	if err != nil {
		return nil, err
	}

	first, last := cardRange(plan)
	if len(plan.Cards) == 1 {
		return nil, fmt.Errorf("%w: the plan has one card, and a plan cannot be left without a card; insert the replacement card first, then remove this one", ErrRenumberOnlyCard)
	}
	if number < first || number > last {
		return nil, fmt.Errorf("%w: %d is outside the plan's cards %d to %d; choose a position from %d to %d", ErrRenumberPosition, number, first, last, first, last)
	}

	var removed string
	var moved []MovedCard
	for _, c := range sortedCards(plan) {
		switch {
		case c.Number == number:
			removed = cardFileName(c.Number, c.Slug)
		case c.Number > number:
			moved = append(moved, MovedCard{OldNumber: c.Number, NewNumber: c.Number - 1, OldFile: cardFileName(c.Number, c.Slug), NewFile: cardFileName(c.Number-1, c.Slug)})
		}
	}

	return applyRenumber(ops, planDir, journalPath, plan, renumberEdit{
		moved:    moved,
		removed:  removed,
		position: number,
		frozen:   frozen,
	})
}

// renumberEdit is one renumber computed from the plan before any file is touched.
// A non-empty removed drops that card's file and its Card Index line at position.
// A non-empty created adds the file with createdNew's bytes and indexLine at position.
// frozen names the plan files whose references stay as written.
type renumberEdit struct {
	moved      []MovedCard
	removed    string
	created    string
	createdNew string
	indexLine  string
	position   int
	frozen     []string
}

// cardRange returns the lowest and highest card number of a consistent plan.
func cardRange(plan *Plan) (first, last int) {
	return plan.FirstCard, plan.FirstCard + len(plan.Cards) - 1
}

// sortedCards returns the plan's cards in ascending number order.
func sortedCards(plan *Plan) []Card {
	cards := append([]Card(nil), plan.Cards...)
	sort.Slice(cards, func(i, j int) bool { return cards[i].Number < cards[j].Number })
	return cards
}

// renumberPrecheck refuses a renumber that must not start:
// a journal already on disk, a plan that does not parse,
// or a plan whose Card Index, files and headings disagree.
// It writes nothing.
func renumberPrecheck(ops RenumberIO, planDir, journalPath string) (*Plan, error) {
	if _, err := ops.ReadFile(journalPath); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrRenumberJournalExists, journalPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: read journal %s: %w", ErrRenumberIOFailed, journalPath, err)
	}

	// Only the cards' numbers, slugs and headings are read, which no plan language changes.
	plan, err := ParsePlanFrom(langtable.HubWithLanguages, planDir, func(name string) ([]byte, error) {
		return ops.ReadFile(filepath.Join(planDir, name))
	})
	if err != nil {
		return nil, err
	}

	findings := append(checkIndexFileConsistency(plan), checkCardNumbering(plan)...)
	if len(findings) > 0 {
		details := make([]string, len(findings))
		for i, f := range findings {
			details[i] = f.Error()
		}
		return nil, fmt.Errorf("%w: %s", ErrRenumberPlanInconsistent, strings.Join(details, "; "))
	}
	return plan, nil
}

// applyRenumber applies edit to the plan in planDir and returns what it changed.
// journalPath holds the journal while the edit is applied, and keeps it when the undo of a failed edit fails.
// A failure after the journal is written is undone and returns ErrRenumberIOFailed,
// or ErrRenumberReversalFailed when the undo itself fails.
func applyRenumber(ops RenumberIO, planDir, journalPath string, plan *Plan, edit renumberEdit) (*RenumberResult, error) {
	overviewPath := filepath.Join(planDir, overviewFileName)
	read := func(name string) ([]byte, error) {
		data, err := ops.ReadFile(filepath.Join(planDir, name))
		if err != nil {
			return nil, fmt.Errorf("%w: read %s: %w", ErrRenumberIOFailed, name, err)
		}
		return data, nil
	}

	refEdit := referenceEdit{
		moves:    movedSlugs(plan, edit.moved),
		slugs:    make(map[int]string, len(plan.Cards)),
		position: edit.position,
		removing: edit.removed != "",
	}
	for _, c := range plan.Cards {
		refEdit.slugs[c.Number] = c.Slug
	}
	headingLine := func(i int, _ string) bool { return i == 0 }
	unreported := func(string) bool { return false }

	var rewritten []RewrittenRef
	var kept, stale []ProseMention
	journal := renumberJournal{Files: map[string][]byte{}}
	newBytes := make(map[string][]byte, len(edit.moved))
	for _, m := range edit.moved {
		data, err := read(m.OldFile)
		if err != nil {
			return nil, err
		}
		journal.Files[m.OldFile] = data
		moved, refs, left := renumberReferences(string(moveCardBytes(data, m.OldNumber, m.NewNumber)), m.NewFile, refEdit, headingLine, unreported)
		newBytes[m.NewFile] = []byte(moved)
		rewritten = append(rewritten, refs...)
		kept = append(kept, left...)
		journal.Created = append(journal.Created, m.NewFile)
	}

	// A card that keeps its number is rewritten in place, and journaled only when a reference in it changes.
	var stayed []string
	for _, c := range sortedCards(plan) {
		name := cardFileName(c.Number, c.Slug)
		if _, moving := refEdit.moves[c.Number]; moving || name == edit.removed {
			continue
		}
		data, err := read(name)
		if err != nil {
			return nil, err
		}
		after, refs, left := renumberReferences(string(data), name, refEdit, headingLine, unreported)
		if slices.Contains(edit.frozen, name) {
			var held []ProseMention
			_, refs, left, held = keepFrozenLines(string(data), after, name, refs, left, func(int) bool { return true })
			stale = append(stale, held...)
		}
		kept = append(kept, left...)
		if len(refs) == 0 {
			continue
		}
		journal.Files[name] = data
		newBytes[name] = []byte(after)
		rewritten = append(rewritten, refs...)
		stayed = append(stayed, name)
	}
	if edit.removed != "" {
		data, err := read(edit.removed)
		if err != nil {
			return nil, err
		}
		journal.Files[edit.removed] = data
	}
	if edit.created != "" {
		journal.Created = append(journal.Created, edit.created)
	}

	overview, err := read(overviewFileName)
	if err != nil {
		return nil, err
	}
	journal.Files[overviewFileName] = overview
	reindexed, err := renumberCardIndex(string(overview), edit)
	if err != nil {
		return nil, err
	}
	writtenBefore := func(line string) bool { return line != edit.indexLine }
	newOverview, overviewRefs, overviewLeft := renumberReferences(reindexed, overviewFileName, refEdit, cardIndexLines(reindexed), writtenBefore)
	if slices.Contains(edit.frozen, overviewFileName) {
		first, end := cardIndexSpan(reindexed)
		var held []ProseMention
		newOverview, overviewRefs, overviewLeft, held = keepFrozenLines(reindexed, newOverview, overviewFileName, overviewRefs, overviewLeft, func(i int) bool { return i < first || i >= end })
		stale = append(stale, held...)
	}
	rewritten = append(rewritten, overviewRefs...)
	kept = append(kept, overviewLeft...)
	sort.SliceStable(rewritten, func(i, j int) bool {
		if rewritten[i].File != rewritten[j].File {
			return rewritten[i].File < rewritten[j].File
		}
		return rewritten[i].Line < rewritten[j].Line
	})
	sortMentions(kept)
	sortMentions(stale)

	if err := writeRenumberJournal(ops, journalPath, journal); err != nil {
		return nil, err
	}

	result := &RenumberResult{Moved: edit.moved, RewrittenRefs: rewritten, ProseMentions: kept, FrozenMentions: stale}
	var steps []func() error
	if edit.removed != "" {
		steps = append(steps, func() error { return ops.Remove(filepath.Join(planDir, edit.removed)) })
		result.Removed = []string{edit.removed}
	}
	for _, m := range edit.moved {
		steps = append(steps,
			func() error { return ops.WriteFile(filepath.Join(planDir, m.NewFile), newBytes[m.NewFile], 0o644) },
			func() error { return ops.Remove(filepath.Join(planDir, m.OldFile)) },
		)
	}
	for _, name := range stayed {
		steps = append(steps, func() error { return ops.WriteFile(filepath.Join(planDir, name), newBytes[name], 0o644) })
	}
	if edit.created != "" {
		steps = append(steps, func() error {
			return ops.WriteFile(filepath.Join(planDir, edit.created), []byte(edit.createdNew), 0o644)
		})
		result.Created = []string{edit.created}
	}
	steps = append(steps,
		func() error { return ops.WriteFile(overviewPath, []byte(newOverview), 0o644) },
		func() error { return ops.Remove(journalPath) },
	)

	for _, step := range steps {
		if err := step(); err != nil {
			if reverseErr := reverseRenumber(ops, planDir, journal); reverseErr != nil {
				return nil, fmt.Errorf("%w: %w; the apply failed first: %w", ErrRenumberReversalFailed, reverseErr, err)
			}
			if err := ops.Remove(journalPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("%w: %w", ErrRenumberReversalFailed, err)
			}
			return nil, fmt.Errorf("%w: %w", ErrRenumberIOFailed, err)
		}
	}
	return result, nil
}

// sortMentions sorts mentions by file, then by line.
func sortMentions(mentions []ProseMention) {
	sort.SliceStable(mentions, func(i, j int) bool {
		if mentions[i].File != mentions[j].File {
			return mentions[i].File < mentions[j].File
		}
		return mentions[i].Line < mentions[j].Line
	})
}

// keepFrozenLines puts each line of after that frozen reports back as it stands in before.
// after is before with its references rewritten line by line, so both hold the same number of lines.
// refs and kept are the references rewritten and the mentions kept in after.
// They come back without those on a frozen line.
// held is one mention per frozen line that had any, located in file.
func keepFrozenLines(before, after, file string, refs []RewrittenRef, kept []ProseMention, frozen func(i int) bool) (text string, thawedRefs []RewrittenRef, thawedKept, held []ProseMention) {
	beforeLines, afterLines := strings.Split(before, "\n"), strings.Split(after, "\n")
	heldLines := map[int]bool{}
	for _, ref := range refs {
		if frozen(ref.Line - 1) {
			heldLines[ref.Line] = true
			continue
		}
		thawedRefs = append(thawedRefs, ref)
	}
	for _, mention := range kept {
		if frozen(mention.Line - 1) {
			heldLines[mention.Line] = true
			continue
		}
		thawedKept = append(thawedKept, mention)
	}
	for number := range heldLines {
		line := beforeLines[number-1]
		afterLines[number-1] = line
		held = append(held, ProseMention{File: file, Line: number, Text: strings.TrimSpace(line)})
	}
	return strings.Join(afterLines, "\n"), thawedRefs, thawedKept, held
}

// cardIDMove is the slug of a moved card and the number it moves to, keyed by its old number.
type cardIDMove struct {
	slug string
	to   int
}

// movedSlugs indexes every moved card of plan by its old number.
func movedSlugs(plan *Plan, moved []MovedCard) map[int]cardIDMove {
	newNumbers := make(map[int]int, len(moved))
	for _, m := range moved {
		newNumbers[m.OldNumber] = m.NewNumber
	}
	moves := make(map[int]cardIDMove, len(moved))
	for _, c := range plan.Cards {
		if to, ok := newNumbers[c.Number]; ok {
			moves[c.Number] = cardIDMove{slug: c.Slug, to: to}
		}
	}
	return moves
}

// cardIDNumberRe matches the number and hyphen a card-id token opens with.
var cardIDNumberRe = lazyregexp.New(`\d+-`)

// cardIDToken is one card-id token of a line: its byte span and the number it names.
// width is the minimum width a rewritten number is zero-padded to, or zero for none.
type cardIDToken struct {
	start, end int
	number     int
	width      int
}

// cardIDTokens returns every token of line that spells a card id `<N>-<slug>` for a card slugOf knows.
// The number may or may not be zero-padded.
// A token must be bounded on both sides.
// A number inside a longer word is no token, and neither is a slug that runs on into a longer one.
func cardIDTokens(line string, slugOf func(number int) (string, bool)) []cardIDToken {
	var tokens []cardIDToken
	for _, m := range cardIDNumberRe().FindAllStringIndex(line, -1) {
		if m[0] > 0 && isCardIDByte(line[m[0]-1]) {
			continue
		}
		digits := line[m[0] : m[1]-1]
		number, err := strconv.Atoi(digits)
		if err != nil {
			continue
		}
		slug, ok := slugOf(number)
		if !ok || !strings.HasPrefix(line[m[1]:], slug) {
			continue
		}
		end := m[1] + len(slug)
		if end < len(line) && isCardIDByte(line[end]) && !(line[end] == '-' && (end+1 == len(line) || !isCardIDByte(line[end+1]))) {
			continue
		}
		// A leading zero keeps its width;
		// a card file name is the zero-padded file form whatever its number.
		width := 0
		switch {
		case len(digits) > 1 && digits[0] == '0':
			width = len(digits)
		case strings.HasPrefix(line[end:], ".md"):
			width = 2
		}
		tokens = append(tokens, cardIDToken{start: m[0], end: end, number: number, width: width})
	}
	return tokens
}

// isCardIDByte reports whether b can continue a card number or slug, which a card-id token may not touch.
func isCardIDByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_'
}

// rewriteCardIDs rewrites each card-id token in text that names a moved card to the card's new number.
// The new number is zero-padded to the width the token carries.
// Every token is read against the pre-renumber numbering, so a reference is never moved twice.
// It returns the rewritten text and one RewrittenRef per token, located in file.
func rewriteCardIDs(text, file string, moves map[int]cardIDMove) (string, []RewrittenRef) {
	slugOf := func(number int) (string, bool) {
		m, ok := moves[number]
		return m.slug, ok
	}
	lines := strings.Split(text, "\n")
	var refs []RewrittenRef
	for i, line := range lines {
		tokens := cardIDTokens(line, slugOf)
		if len(tokens) == 0 {
			continue
		}
		var b strings.Builder
		last := 0
		for _, tok := range tokens {
			m := moves[tok.number]
			to := fmt.Sprintf("%0*d-%s", tok.width, m.to, m.slug)
			b.WriteString(line[last:tok.start])
			b.WriteString(to)
			last = tok.end
			refs = append(refs, RewrittenRef{File: file, Line: i + 1, From: line[tok.start:tok.end], To: to})
		}
		b.WriteString(line[last:])
		lines[i] = b.String()
	}
	return strings.Join(lines, "\n"), refs
}

// writeRenumberJournal puts j at journalPath,
// so a journal on disk is always complete.
func writeRenumberJournal(ops RenumberIO, journalPath string, j renumberJournal) error {
	data, err := json.Marshal(j)
	if err != nil {
		return fmt.Errorf("%w: encode journal: %w", ErrRenumberIOFailed, err)
	}
	if err := ops.MkdirAll(filepath.Dir(journalPath), 0o755); err != nil {
		return fmt.Errorf("%w: create journal directory: %w", ErrRenumberIOFailed, err)
	}

	temp := journalPath + renumberJournalTempSuffix
	if err := ops.WriteFile(temp, data, 0o644); err != nil {
		_ = ops.Remove(temp)
		return fmt.Errorf("%w: write journal: %w", ErrRenumberIOFailed, err)
	}
	if err := ops.Rename(temp, journalPath); err != nil {
		_ = ops.Remove(temp)
		return fmt.Errorf("%w: place journal: %w", ErrRenumberIOFailed, err)
	}
	return nil
}

// reverseRenumber puts the plan directory back as j found it,
// after a renumber that was applied in whole or in part.
func reverseRenumber(ops RenumberIO, planDir string, j renumberJournal) error {
	var errs []error
	for _, name := range j.Created {
		if err := ops.Remove(filepath.Join(planDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s: %w", name, err))
		}
	}

	names := make([]string, 0, len(j.Files))
	for name := range j.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := ops.WriteFile(filepath.Join(planDir, name), j.Files[name], 0o644); err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// moveCardBytes rewrites a card's number from `from` to `to` in its heading.
// It also rewrites the `from: ` prefix of an explicit `**Commit:**` value, inside its backticks when it has them.
// A `**Commit:**` label in a fenced code block is left alone.
// Every other byte is kept.
func moveCardBytes(data []byte, from, to int) []byte {
	lines := strings.Split(string(data), "\n")

	trimmed := strings.TrimSpace(lines[0])
	if m := cardHeadingRe().FindStringSubmatchIndex(trimmed); m != nil {
		offset := strings.Index(lines[0], trimmed)
		lines[0] = lines[0][:offset+m[2]] + strconv.Itoa(to) + lines[0][offset+m[3]:]
	}

	oldPrefix := strconv.Itoa(from) + ": "
	fenced := codefence.Lines(lines)
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if fenced[i] || !strings.HasPrefix(t, commitLabel) {
			continue
		}
		valueStart := strings.Index(line, commitLabel) + len(commitLabel)
		rest := line[valueStart:]
		value := strings.TrimLeft(rest, " \t")
		skipped := len(rest) - len(value)
		quote := 0
		if strings.HasPrefix(value, "`") {
			quote = 1
		}
		if strings.HasPrefix(value[quote:], oldPrefix) {
			at := valueStart + skipped + quote
			lines[i] = line[:at] + strconv.Itoa(to) + ": " + line[at+len(oldPrefix):]
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// indexNumberRe captures a Card Index line's leading bullet marker and its number.
var indexNumberRe = lazyregexp.New(`^(\s*(?:-\s+)?)(\d+)`)

// renumberCardIndex rewrites the overview's Card Index section for edit and keeps every other byte.
// It replaces the number on each index line of a moved card, and drops the line of the removed card.
// The new card's line goes before the first line numbered at or above its position;
// when there is none, it goes after the last index line.
func renumberCardIndex(overview string, edit renumberEdit) (string, error) {
	_, body, _, err := splitFrontmatter(overview)
	if err != nil {
		return "", fmt.Errorf("planparser: plan overview: %w", err)
	}
	prefix := overview[:len(overview)-len(body)]

	lines := strings.Split(body, "\n")
	headingIdx, end, err := cardIndexBounds(lines)
	if err != nil {
		return "", fmt.Errorf("planparser: plan overview: %w", err)
	}

	newNumbers := make(map[int]int, len(edit.moved))
	for _, m := range edit.moved {
		newNumbers[m.OldNumber] = m.NewNumber
	}

	var section []string
	inserted := edit.indexLine == ""
	lastIndexLine := -1
	for _, line := range lines[headingIdx+1 : end] {
		entry := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if !cardIndexLineRe().MatchString(entry) {
			section = append(section, line)
			continue
		}

		m := indexNumberRe().FindStringSubmatch(line)
		number, _ := strconv.Atoi(m[2])
		if edit.removed != "" && number == edit.position {
			continue
		}
		if !inserted && number >= edit.position {
			section = append(section, edit.indexLine)
			inserted = true
		}
		if to, ok := newNumbers[number]; ok {
			line = m[1] + strconv.Itoa(to) + line[len(m[0]):]
		}
		section = append(section, line)
		lastIndexLine = len(section) - 1
	}
	if !inserted {
		section = append(section[:lastIndexLine+1], append([]string{edit.indexLine}, section[lastIndexLine+1:]...)...)
	}

	kept := append(append(append([]string(nil), lines[:headingIdx+1]...), section...), lines[end:]...)
	return prefix + strings.Join(kept, "\n"), nil
}

// numberListPattern matches one number, or a list of numbers and ranges such as `1, 4 to 9 and 12`.
// A range dash must sit on the line of the number before it,
// so a list bullet such as `- 3 rows` opening the next line extends no list.
const numberListPattern = `\d+(?:(?:\s*,\s*(?:(?:and/or|and|or|&)\s+)?|\s+(?:and/or|and|or|&|to|through|thru)\s+|\s*/\s*|[ \t]*[–—-]\s*)\d+)*`

// cardMentionRe matches a `card` or `cards` reference followed by a number list.
var cardMentionRe = lazyregexp.New(`\b[Cc]ards?\s+` + numberListPattern)

// mentionNumberRe splits a card reference into its numbers and range marks, a dash or a word.
var mentionNumberRe = lazyregexp.New(`\d+|[–—-]|\b(?:to|through|thru)\b`)

// unjoinedTailRe matches a joiner that no number list holds, with the number after it, at the start of a text.
// A `+` must sit on the line of the number before it, since it also opens a list bullet.
var unjoinedTailRe = lazyregexp.New(`^(?:[ \t]*,)?(?:[ \t]*\+[ \t]*|\s*(?:\.\.+|…|(?:until|till|up\s+to|then|plus)\b)\s*)\d+`)

// singularWordRangeRe captures the first range word of a reference that opens with the singular `card`.
var singularWordRangeRe = lazyregexp.New(`(?s)^[Cc]ard\s.*?\b(to|through|thru)\b`)

// joinedEnd returns where the reference ending at end of text ends once an unjoined tail after it is counted.
func joinedEnd(text string, end int) int {
	if tail := unjoinedTailRe().FindStringIndex(text[end:]); tail != nil {
		return end + tail[1]
	}
	return end
}

// singularWordRangeStart returns where the first range word of a ref opening with the singular `card` starts.
// It returns -1 for any other ref.
// What follows such a word may be a count, as in `card 5 to 3 files`.
func singularWordRangeStart(ref string) int {
	if m := singularWordRangeRe().FindStringSubmatchIndex(ref); m != nil {
		return m[2]
	}
	return -1
}

// referenceEdit is what a renumber does to the references that plan text makes to cards.
// Each reference is read against the numbering before the renumber.
type referenceEdit struct {
	// moves holds each moved card's slug and new number by its old number.
	moves map[int]cardIDMove
	// slugs holds every card's slug by its number before the renumber, so a card id is never read as a bare reference.
	slugs map[int]string
	// position is the number a card is inserted at, or removed from when removing is set; zero for neither.
	position int
	removing bool
	// ofPart is set when the text is one part's, so a number outside slugs may name a card of another part.
	ofPart bool
}

// renumberReferences rewrites the bare card references and card ids in text that name a moved card by its old number.
// Each one takes the card's new number.
// skip reports the lines that hold no prose, such as a card's heading or a Card Index line.
// Bare references on those lines are left alone; their card ids are still rewritten.
// reports reports the skipped lines whose bare references are listed when they hold a changed number.
// It returns the rewritten text and one RewrittenRef per rewritten reference;
// it returns one ProseMention per line that keeps a reference for a reader to judge:
// one with no faithful rewrite;
// one that may name a card outside the part, when the text is one part's;
// one that wraps across a line break;
// one on a reported skipped line;
// or a table cell that may or may not name a card.
// Both are located in file.
func renumberReferences(text, file string, edit referenceEdit, skip func(i int, line string) bool, reports func(line string) bool) (string, []RewrittenRef, []ProseMention) {
	slugOf := func(number int) (string, bool) {
		slug, ok := edit.slugs[number]
		return slug, ok
	}
	lines := strings.Split(text, "\n")
	masked := make([]string, len(lines))
	for i, line := range lines {
		if skip(i, line) {
			// No reference runs across a full stop, so none wraps into or out of a skipped line.
			masked[i] = "."
			continue
		}
		masked[i] = blankPrefix(maskCardIDs(line, slugOf), blockquoteMarkerRe())
	}
	masked, keptAt := edit.blankWrappedMentions(masked)

	cells := tableCells(lines)
	var refs []RewrittenRef
	for i, line := range lines {
		if skip(i, line) {
			if reports(line) && edit.holdsChangedMention(maskCardIDs(line, slugOf)) {
				keptAt[i] = true
			}
			continue
		}
		rewritten, pairs, kept := rewriteCardMentions(line, masked[i], cells[i], edit)
		lines[i] = rewritten
		for _, pair := range pairs {
			refs = append(refs, RewrittenRef{File: file, Line: i + 1, From: pair[0], To: pair[1]})
		}
		if kept {
			keptAt[i] = true
		}
	}

	after, idRefs := rewriteCardIDs(strings.Join(lines, "\n"), file, edit.moves)
	var mentions []ProseMention
	for i, line := range strings.Split(after, "\n") {
		if keptAt[i] {
			mentions = append(mentions, ProseMention{File: file, Line: i + 1, Text: strings.TrimSpace(line)})
		}
	}
	return after, append(refs, idRefs...), mentions
}

// blankWrappedMentions blanks each wrapped bare card reference that holds a changed number or may leave its part.
// A reference wraps when it runs across a line break, and a changed number is one e changes.
// masked holds the lines with their card ids blanked.
// It returns the lines at the same lengths, and the indexes of the lines those references stand on.
func (e referenceEdit) blankWrappedMentions(masked []string) (blanked []string, wrappedAt map[int]bool) {
	text := strings.Join(masked, "\n")
	after := []byte(text)
	wrappedAt = map[int]bool{}
	for _, span := range cardMentionSpans(text) {
		end := joinedEnd(text, span[1])
		ref := text[span[0]:end]
		breaks := strings.Count(ref, "\n")
		if breaks == 0 || !e.changesNumberIn(ref) && !e.mayLeavePart(text, span[0], end) {
			continue
		}
		first := strings.Count(text[:span[0]], "\n")
		for i := first; i <= first+breaks; i++ {
			wrappedAt[i] = true
		}
		for i := span[0]; i < end; i++ {
			if after[i] != '\n' {
				after[i] = ' '
			}
		}
	}
	return strings.Split(string(after), "\n"), wrappedAt
}

// changesNumberIn reports whether text holds the number of a moved card or of the removed one.
func (e referenceEdit) changesNumberIn(text string) bool {
	return slices.ContainsFunc(bareNumberRe().FindAllString(text, -1), func(digits string) bool {
		number, err := strconv.Atoi(digits)
		if err != nil {
			return false
		}
		_, moved := e.moves[number]
		return moved || e.removing && number == e.position
	})
}

// holdsChangedMention reports whether a bare card reference of masked, with any unjoined tail, holds a number e changes.
// masked is a line with its card ids blanked.
func (e referenceEdit) holdsChangedMention(masked string) bool {
	return slices.ContainsFunc(cardMentionSpans(masked), func(span []int) bool {
		return e.changesNumberIn(masked[span[0]:joinedEnd(masked, span[1])])
	})
}

// cardMentionSpans returns the byte span of every bare card reference that opens with the word `card` or `cards`.
// masked is the text with its card ids blanked.
// A match glued to a preceding hyphen is part of a word such as `insert-card 3`, not a reference.
func cardMentionSpans(masked string) [][]int {
	return slices.DeleteFunc(cardMentionRe().FindAllStringIndex(masked, -1), func(span []int) bool {
		return span[0] > 0 && masked[span[0]-1] == '-'
	})
}

// rewriteCardMentions rewrites every bare card reference of line so each number naming a moved card names its new number.
// masked is line with its card ids blanked to the same length, and is where the references are found.
// cells are line's cells when it is a row of a table, whose card columns hold references with no `card` word.
// A reference with no faithful rewrite, or one that may run past or stop short of what was read, is kept whole.
// In one part's text, so is a reference that may name a card outside the part.
// kept reports whether line holds one, or a table cell whose changed number may or may not name a card.
// It returns the rewritten line and each rewritten reference as its text before and after.
func rewriteCardMentions(line, masked string, cells []tableCell, edit referenceEdit) (rewritten string, pairs [][2]string, kept bool) {
	inCells, kept := cellReferences(masked, cells, edit)
	spans := append(cardMentionSpans(masked), inCells...)
	slices.SortFunc(spans, func(a, b []int) int { return a[0] - b[0] })

	var b strings.Builder
	last := 0
	for _, span := range spans {
		ref := line[span[0]:span[1]]
		tokens := mentionNumberRe().FindAllStringIndex(ref, -1)
		// A rewrite of a reference read only in part, or past its end, could change one number and not its partner.
		whole := masked[span[0]:joinedEnd(masked, span[1])]
		uncertain := len(whole) > len(ref) || singularWordRangeStart(ref) >= 0
		if uncertain && edit.changesNumberIn(whole) || !edit.mapsFaithfully(ref, tokens) || edit.mayLeavePart(masked, span[0], span[0]+len(whole)) {
			kept = true
			continue
		}

		var to strings.Builder
		at := 0
		for _, tok := range tokens {
			number, err := strconv.Atoi(ref[tok[0]:tok[1]])
			if err != nil {
				continue
			}
			if m, ok := edit.moves[number]; ok {
				to.WriteString(ref[at:tok[0]])
				to.WriteString(strconv.Itoa(m.to))
				at = tok[1]
			}
		}
		to.WriteString(ref[at:])
		if to.String() == ref {
			continue
		}
		b.WriteString(line[last:span[0]])
		b.WriteString(to.String())
		last = span[1]
		pairs = append(pairs, [2]string{ref, to.String()})
	}
	b.WriteString(line[last:])
	return b.String(), pairs, kept
}

// mapsFaithfully reports whether the bare card reference ref keeps its meaning after its moved numbers change.
// tokens holds the byte spans of its numbers and range marks.
// A reference that names the removed card does not map faithfully.
// Neither does one whose range spans the position a card is inserted at or removed from:
// the range would gain or lose a card.
func (e referenceEdit) mapsFaithfully(ref string, tokens [][]int) bool {
	previous, inRange := 0, false
	for _, tok := range tokens {
		number, err := strconv.Atoi(ref[tok[0]:tok[1]])
		if err != nil {
			inRange = true
			continue
		}
		if e.removing && number == e.position {
			return false
		}
		if inRange && previous < e.position && e.position <= number {
			return false
		}
		previous, inRange = number, false
	}
	return true
}

// cardIndexLines returns a skip test that holds for each Card Index line of overview.
// overview must have a Card Index section.
func cardIndexLines(overview string) func(i int, line string) bool {
	heading, end := cardIndexSpan(overview)
	return func(i int, line string) bool {
		return i > heading && i < end && cardIndexLineRe().MatchString(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")))
	}
}

// cardIndexSpan returns the zero-based line of overview's Card Index heading and the line its section ends before.
// overview must have a Card Index section.
func cardIndexSpan(overview string) (heading, end int) {
	_, body, _, _ := splitFrontmatter(overview)
	bodyLines := strings.Split(body, "\n")
	heading, end, _ = cardIndexBounds(bodyLines)
	shift := len(strings.Split(overview, "\n")) - len(bodyLines)
	return shift + heading, shift + end
}

// maskCardIDs blanks every card-id token of line for a card slugOf knows,
// so a card id is never read as a bare card number.
func maskCardIDs(line string, slugOf func(number int) (string, bool)) string {
	tokens := cardIDTokens(line, slugOf)
	if len(tokens) == 0 {
		return line
	}
	masked := []byte(line)
	for _, tok := range tokens {
		for i := tok.start; i < tok.end; i++ {
			masked[i] = ' '
		}
	}
	return string(masked)
}
